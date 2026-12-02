package verify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBackupWorkerRevisionDetectsPreviousRelease(t *testing.T) {
	b := Backup{MinRevision: 1, ImageRevision: 3}
	if got := revision(Check{}, 2, b, "revision 2"); got.Status != Problem || len(got.Do) == 0 {
		t.Fatalf("revision 2 reported as %+v", got)
	}
	if got := revision(Check{}, 3, b, "revision 3"); got.Status != OK {
		t.Fatalf("revision 3 reported as %+v", got)
	}
}

func TestReportCodesAndAttention(t *testing.T) {
	ok := Check{Section: SectionHost, Name: "a", Status: OK, Found: "fine"}
	bad := Check{Section: SectionBackups, Name: "b", Status: Problem, Found: "broken", Expected: "whole", Do: []string{"mend it", "or replace it (this replaces it)"}}
	skip := Check{Section: SectionDiscord, Name: "c", Status: Unchecked, Found: "no answer", Do: []string{"try later"}}
	for _, c := range []struct {
		checks []Check
		code   int
	}{{[]Check{ok}, 0}, {[]Check{ok, skip}, 3}, {[]Check{ok, skip, bad}, 1}} {
		r := Report{Target: "https://dash.club.example", Checks: c.checks}
		if r.Code() != c.code {
			t.Errorf("%d checks: code %d, want %d", len(c.checks), r.Code(), c.code)
		}
	}
	r := Report{Target: "https://dash.club.example", Checks: []Check{ok, bad, skip}}
	var b strings.Builder
	if err := r.Write(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	att := out[strings.Index(out, "Needs your attention (2):"):]
	for _, want := range []string{"  - problem: Backups: b\n      Found: broken\n      Expected: whole\n      What to do: mend it\n      Or: or replace it (this replaces it)\n",
		"  - could not check: Discord: c\n      Found: no answer\n      What to do: try later\n"} {
		if !strings.Contains(att, want) {
			t.Errorf("attention lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(att, "Host files: a") {
		t.Error("an ok check is in Needs your attention")
	}
	if !strings.HasSuffix(out, "1 ok, 1 problem, 1 could not be checked.\n") {
		t.Errorf("counts:\n%s", out)
	}
}

func TestReportHidesSecrets(t *testing.T) {
	secret := "s3cr3t-" + time.Now().Format("150405.000000")
	r := Report{Target: "x", Checks: []Check{{Section: SectionHost, Name: "n", Status: Problem, Found: "saw " + secret, Do: []string{secret}}}}
	var b strings.Builder
	_ = r.Write(&b, secret)
	if strings.Contains(b.String(), secret) || !strings.Contains(b.String(), "[redacted]") {
		t.Fatalf("the secret is shown:\n%s", b.String())
	}
}

// The bearer goes only to the backup hostname: a redirect is never followed, so a Worker
// (or anything in front of it) cannot send it elsewhere.
func TestBackupStoreNeverFollowsARedirectWithTheBearer(t *testing.T) {
	var elsewhere []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere = append(elsewhere, r.Header.Get("Authorization"))
	}))
	defer other.Close()
	sink := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("CF-Access-Client-Id") == "" {
			w.Header().Set("Location", "https://club.cloudflareaccess.com/cdn-cgi/access/login")
			w.WriteHeader(http.StatusFound)
			return
		}
		if r.Header.Get("Authorization") == "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer sink.Close()
	checks := BackupStore(context.Background(), sink.Client(), Backup{SinkURL: sink.URL, AccessID: "id.access", AccessSecret: "a-secret", Bearer: "the-bearer-value",
		MinRevision: 1, ImageRevision: 2, Now: time.Now(), MaxAge: time.Hour})
	if len(elsewhere) != 0 {
		t.Fatalf("a request was carried to another host: %v", elsewhere)
	}
	if got := checks[len(checks)-1]; got.Status == OK {
		t.Errorf("a redirect counted as a good answer: %+v", got)
	}
}

func TestBackupStoreJSONAccessDenial(t *testing.T) {
	const accessBody = `{"aud":"placeholder-audience","domain":"backups.example.test","account_id":"placeholder-account","message":"Forbidden"}`
	for _, tc := range []struct {
		name   string
		status int
		domain string
		aud    string
		body   string
		want   Status
	}{
		{"Access 403 with both headers", http.StatusForbidden, "backups.example.test", "placeholder-audience", accessBody, OK},
		{"Access 403 with domain only", http.StatusForbidden, "backups.example.test", "", accessBody, OK},
		{"Access 401 with audience only", http.StatusUnauthorized, "", "placeholder-audience", accessBody, OK},
		{"app 403 without Access headers", http.StatusForbidden, "", "", `{"error":"forbidden"}`, Problem},
		{"app 401 without Access headers", http.StatusUnauthorized, "", "", `{"error":"unauthorized"}`, Problem},
		{"JSON array without Access headers", http.StatusForbidden, "", "", `["forbidden"]`, Problem},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sink := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Accept"); got != "application/json" {
					t.Errorf("Accept = %q, want application/json", got)
				}
				w.Header().Set("Content-Type", "application/json")
				if tc.domain != "" {
					w.Header().Set("cf-access-domain", tc.domain)
				}
				if tc.aud != "" {
					w.Header().Set("cf-access-aud", tc.aud)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer sink.Close()

			checks := BackupStore(context.Background(), sink.Client(), Backup{SinkURL: sink.URL})
			if got := checks[0]; got.Status != tc.want {
				t.Errorf("backup gate status = %v, want %v (%s)", got.Status, tc.want, got.Found)
			}
		})
	}
}

// Review N-1 of #134: "stopped by Access" is a redirect to an Access sign-in or a plain
// 401/403 from it; a Cloudflare challenge or firewall page, or a redirect to another
// host's /cdn-cgi/access/ path, is not.
func TestAccessStoppedIsOnlyAccess(t *testing.T) {
	const host = "officers.example.org"
	for _, c := range []struct {
		name       string
		a          answer
		access, cf bool
	}{
		{"team sign-in", answer{status: 302, location: "https://club.cloudflareaccess.com/cdn-cgi/access/login/officers.example.org", host: host}, true, false},
		{"own access path", answer{status: 302, location: "/cdn-cgi/access/login/officers.example.org", host: host}, true, false},
		{"own access path, absolute", answer{status: 302, location: "https://officers.example.org/cdn-cgi/access/login", host: host}, true, false},
		{"another host's access path", answer{status: 302, location: "https://evil.example/cdn-cgi/access/login", host: host}, false, false},
		{"lookalike host", answer{status: 302, location: "https://cloudflareaccess.com.evil.example/x", host: host}, false, false},
		{"service auth 401", answer{status: 401, body: []byte("<title>Unauthorized</title>"), host: host}, true, false},
		{"managed challenge", answer{status: 403, mitigated: "challenge", body: []byte("<title>Just a moment...</title>"), host: host}, false, true},
		{"WAF block", answer{status: 403, body: []byte("<title>Attention Required! | Cloudflare</title> Sorry, you have been blocked"), host: host}, false, true},
		{"app JSON 401", answer{status: 401, body: []byte(`{"error":"unauthorized"}`), json: map[string]any{"error": "unauthorized"}, host: host}, false, false},
	} {
		if got := c.a.accessStopped(); got != c.access {
			t.Errorf("%s: accessStopped = %v, want %v", c.name, got, c.access)
		}
		if got := c.a.challenged(); got != c.cf {
			t.Errorf("%s: challenged = %v, want %v", c.name, got, c.cf)
		}
	}
}
