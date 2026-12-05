package setup

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/setup/verify"
)

// Before a restart, verify compares CLOUDFLARE_ACCESS_AUD and the team domain with the
// application Cloudflare's own sign-in redirect for APP_URL names (its kid parameter is
// the application's audience tag). A mismatch is the "every browser request refused"
// outage, found before the restart instead of after it.
func TestVerifyComparesTheSiteAudienceWithCloudflaresSignIn(t *testing.T) {
	const (
		site     = "6f0c2b1e9a7d4c3b8e5f1a2d3c4b5a69788796a5b4c3d2e1f0a1b2c3d4e5f607"
		services = "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f809"
		other    = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	)
	dir := t.TempDir()
	config := envAccessTeam + "=club.cloudflareaccess.com\n" + envAccessAUD + "=" + site + "\n" + envAccessSvcAUD + "=" + services + "\n"
	if err := os.WriteFile(filepath.Join(dir, "dashboard.env"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("APP_URL=https://dash.club.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	signIn := func(status int, location string) *http.Client {
		return &http.Client{Transport: signingKeyTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != "https://dash.club.example/" || r.Header.Get("Cookie") != "" || r.Header.Get("CF-Access-Client-Id") != "" {
				t.Errorf("unexpected sign-in probe %s", r.URL)
			}
			h := http.Header{}
			if location != "" {
				h.Set("Location", location)
			}
			return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}
	}
	login := func(team, kid string) string {
		return "https://" + team + "/cdn-cgi/access/login/dash.club.example?kid=" + kid + "&redirect_url=%2F&meta=eyJ"
	}
	for _, tc := range []struct {
		name     string
		status   int
		location string
		want     verify.Status
		found    string
	}{
		{"same application", http.StatusFound, login("club.cloudflareaccess.com", site), verify.OK, "names the same application (" + site + ")"},
		{"tag in upper case", http.StatusFound, login("club.cloudflareaccess.com", strings.ToUpper(site)), verify.OK, "names the same application"},
		{"another application", http.StatusFound, login("club.cloudflareaccess.com", other), verify.Problem, "to the application with audience " + other + ", but CLOUDFLARE_ACCESS_AUD is " + site},
		{"audiences swapped", http.StatusFound, login("club.cloudflareaccess.com", services), verify.Problem, "are swapped"},
		{"another team", http.StatusFound, login("other.cloudflareaccess.com", site), verify.Problem, "to the team other.cloudflareaccess.com"},
		{"no Access in front", http.StatusOK, "", verify.OK, "was not compared"},
		{"a redirect elsewhere", http.StatusFound, "https://dash.club.example/login", verify.OK, "was not compared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := verifyRun{dir: dir, deps: Deps{HTTPClient: withFakeSigningKeys(t, signIn(tc.status, tc.location), 0)}}
			v.accessSettings(t.Context())
			c := v.report.Checks[0]
			if c.Status != tc.want || !strings.Contains(c.Found, tc.found) {
				t.Fatalf("%s: %s", c.Status, c.Found)
			}
			if c.Status == verify.Problem && len(c.Do) == 0 {
				t.Fatal("a problem with nothing to do")
			}
		})
	}
}

// Verify states the Access mode: enforce (or unset) is ok, report is pending (switch to
// enforce later), off is for information, neither changes the exit code, and a value the
// dashboard refuses is a problem. With off, a partial or stale set of the three settings is
// still named (for information), because switching back would fail.
func TestVerifyReportsTheAccessMode(t *testing.T) {
	const set = envAccessTeam + "=club.cloudflareaccess.com\n" + envAccessAUD + "=aud-site\n" + envAccessSvcAUD + "=aud-services\n"
	for name, tc := range map[string]struct {
		config   string
		settings verify.Status
		mode     verify.Status // "" when verify says nothing of the mode
		found    string
		code     int
	}{
		"unset":                      {set, verify.OK, verify.OK, "enforce: a request without a valid assertion is refused (401), and each refusal is logged with mode=enforce (CLOUDFLARE_ACCESS_MODE is not set", 0},
		"enforce":                    {set + "CLOUDFLARE_ACCESS_MODE=enforce\n", verify.OK, verify.OK, "enforce:", 0},
		"report":                     {set + "CLOUDFLARE_ACCESS_MODE=report\n", verify.OK, verify.Pending, "report mode: switch to enforce after 24h with zero refusals", 0},
		"off":                        {set + "CLOUDFLARE_ACCESS_MODE=off\n", verify.OK, verify.Info, "off: the dashboard checks no assertion", 0},
		"off with a partial set":     {envAccessAUD + "=aud-site\nCLOUDFLARE_ACCESS_MODE=off\n", verify.Info, verify.Info, "set CLOUDFLARE_ACCESS_MODE=report first", 0},
		"off with a stale set":       {envAccessTeam + "=club.example\n" + envAccessAUD + "=aud-site\n" + envAccessSvcAUD + "=aud-services\nCLOUDFLARE_ACCESS_MODE=off\n", verify.Info, verify.Info, "off: the dashboard checks no assertion", 0},
		"report with nothing set":    {"CLOUDFLARE_ACCESS_MODE=report\n", verify.OK, verify.Info, "verification is off whatever the mode", 0},
		"nothing set":                {"", verify.OK, "", "", 0},
		"a value it does not accept": {set + "CLOUDFLARE_ACCESS_MODE=on\n", verify.OK, verify.Problem, "CLOUDFLARE_ACCESS_MODE must be enforce, report or off", 1},
		// A partial or invalid set stops the dashboard in report as in enforce: the settings
		// line is that problem, and no mode line claims verification is off or pending.
		"report with a partial set":   {envAccessAUD + "=aud-site\nCLOUDFLARE_ACCESS_MODE=report\n", verify.Problem, "", "", 1},
		"report with an invalid team": {envAccessTeam + "=club.example\n" + envAccessAUD + "=aud-site\n" + envAccessSvcAUD + "=aud-services\nCLOUDFLARE_ACCESS_MODE=report\n", verify.Problem, "", "", 1},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "dashboard.env"), []byte(tc.config), 0o600); err != nil {
				t.Fatal(err)
			}
			v := verifyRun{dir: dir, deps: Deps{HTTPClient: withFakeSigningKeys(t, nil, 0)}}
			v.accessSettings(t.Context())
			if c := v.report.Checks[0]; c.Status != tc.settings {
				t.Fatalf("settings check: %s: %s", c.Status, c.Found)
			} else if c.Status == verify.Info && !strings.Contains(c.Found, "ignored while CLOUDFLARE_ACCESS_MODE=off, but switching to report or enforce would fail: ") {
				t.Fatalf("settings check under off: %s", c.Found)
			}
			var mode *verify.Check
			for i, c := range v.report.Checks {
				if c.Name == "Access verification mode" {
					mode = &v.report.Checks[i]
				}
			}
			switch {
			case tc.mode == "" && mode != nil:
				t.Fatalf("a mode line with nothing configured: %+v", *mode)
			case tc.mode == "":
			case mode == nil:
				t.Fatalf("no mode line: %+v", v.report.Checks)
			case mode.Status != tc.mode || !strings.Contains(mode.Found, tc.found):
				t.Fatalf("mode check: %s: %s", mode.Status, mode.Found)
			case mode.Status == verify.Problem && len(mode.Do) == 0:
				t.Fatal("a problem with nothing to do")
			}
			if v.report.Code() != tc.code {
				t.Fatalf("exit code %d, want %d: %+v", v.report.Code(), tc.code, v.report.Checks)
			}
			var out strings.Builder
			if err := v.report.Write(&out); err != nil {
				t.Fatal(err)
			}
			switch text := out.String(); {
			case tc.mode == verify.Pending && (!strings.Contains(text, "Needs your attention (1):") || !strings.Contains(text, "- pending: Access sync: Access verification mode") ||
				!strings.Contains(text, "logs --since 24h dashboard | grep 'Cloudflare Access assertion refused'") || !strings.Contains(text, ", 1 pending.") || strings.Contains(text, "nothing to do")):
				t.Fatalf("report mode is not listed as a step still to take:\n%s", text)
			case tc.mode == verify.Info && (!strings.Contains(text, "For information (") || !strings.Contains(text, " for information.")):
				t.Fatalf("an info line is not listed for information:\n%s", text)
			case tc.settings == verify.Info && !strings.Contains(text, "; what to do: "):
				t.Fatalf("settings ignored while off lost what to do about them:\n%s", text)
			}
		})
	}
}

// In report mode a site audience that does not match is still a problem (enforce would
// refuse every browser request), but verify does not claim the dashboard refuses them now.
func TestVerifySiteAudienceMismatchUnderReportMode(t *testing.T) {
	const (
		site  = "6f0c2b1e9a7d4c3b8e5f1a2d3c4b5a69788796a5b4c3d2e1f0a1b2c3d4e5f607"
		other = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	)
	dir := t.TempDir()
	config := envAccessTeam + "=club.cloudflareaccess.com\n" + envAccessAUD + "=" + site + "\n" + envAccessSvcAUD + "=svc\nCLOUDFLARE_ACCESS_MODE=report\n"
	if err := os.WriteFile(filepath.Join(dir, "dashboard.env"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("APP_URL=https://dash.club.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	signIn := &http.Client{Transport: signingKeyTransport(func(r *http.Request) (*http.Response, error) {
		h := http.Header{}
		h.Set("Location", "https://club.cloudflareaccess.com/cdn-cgi/access/login/dash.club.example?kid="+other+"&redirect_url=%2F")
		return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	v := verifyRun{dir: dir, deps: Deps{HTTPClient: withFakeSigningKeys(t, signIn, 0)}}
	v.accessSettings(t.Context())
	c := v.report.Checks[0]
	if c.Status != verify.Problem || !strings.Contains(c.Found, "logs every browser request as refused (mode=report) and would refuse them all once CLOUDFLARE_ACCESS_MODE=enforce") ||
		strings.Contains(c.Found, "the dashboard refuses every") {
		t.Fatalf("%s: %s", c.Status, c.Found)
	}
}
