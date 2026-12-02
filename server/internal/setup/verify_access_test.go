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
