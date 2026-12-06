package api

import (
	"net/url"
	"strings"
	"testing"

	"officerdashboard/internal/calendar"
)

func TestGoogleStatusRedirectURI(t *testing.T) {
	for _, configured := range []bool{false, true} {
		// "" is local dev without APP_URL: the origin is the request's own host (the harness
		// sends every request to http://localhost:8090), never a relative path.
		for _, appURL := range []string{"https://officers.cseed.co", "https://officers.cseed.co/", "http://localhost:3580/", ""} {
			e := newEnv(t, func(c *Config) {
				c.AppURL = appURL
				if configured {
					c.Google = calendar.NewGoogle("test-client", "test-secret", "https://unused.example/auth/google/callback")
				}
			})
			owner := e.as("user-leadership")
			for _, integration := range []string{"drive", "org"} {
				prefix := "/api/settings/drive"
				callback := "/auth/drive-google/callback"
				if integration == "org" {
					prefix, callback = "/api/settings/org-google", "/auth/org-google/callback"
				}
				want := strings.TrimSuffix(appURL, "/")
				if want == "" {
					want = "http://localhost:8090"
				}
				want += callback
				status := e.get(prefix+"/status", owner)
				e.mustOK(status)
				if status.Body["redirectUri"] != want {
					t.Errorf("%s configured=%v APP_URL=%s: status redirectUri=%v, want %s", integration, configured, appURL, status.Body["redirectUri"], want)
				}
				if configured {
					connect := e.get(prefix+"/connect", owner)
					consent, err := url.Parse(connect.Header.Get("Location"))
					if err != nil || connect.Status != 302 || consent.Query().Get("redirect_uri") != want {
						t.Fatalf("%s consent disagrees with status: %v", integration, connect.Header)
					}
				}
			}
		}
	}
}
