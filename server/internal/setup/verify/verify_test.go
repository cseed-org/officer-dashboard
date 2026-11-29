package verify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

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
