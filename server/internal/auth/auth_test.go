package auth

import (
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestPermissionKeys(t *testing.T) {
	keys := map[Permission]bool{}
	for _, permission := range Permissions() {
		if !permission.Valid() || keys[permission] {
			t.Fatalf("invalid or repeated permission %q", permission)
		}
		keys[permission] = true
	}
	if len(keys) != 12 {
		t.Fatalf("got %d permission keys", len(keys))
	}
	for _, legacy := range []Permission{"leadership", "director", "officer", "manage_members"} {
		if legacy.Valid() {
			t.Fatalf("unexpected permission %q", legacy)
		}
	}
}

func TestRequiresOfficerSession(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"/api/admin/users", true}, {"/api/events", true}, {"/api/health", false},
		{"/api/ingest/luma", false}, {"/api/agent/jobs", false}, {"/api/orgcal/events", false},
		{"/api/portal/me", false}, {"/api/portalized", true},
		{"/api/hooks/google-calendar", false}, {"/api/hooks/google-calendar-x", true}, {"/api/hooks", true},
	} {
		if got := RequiresOfficerSession(tc.path); got != tc.want {
			t.Errorf("RequiresOfficerSession(%q) = %t, want %t", tc.path, got, tc.want)
		}
	}
}

func TestDecideLogin(t *testing.T) {
	officer := &KnownUser{ID: "u1", Active: true}
	if d := DecideLogin(officer); d.Kind != SignIn || d.UserID != "u1" {
		t.Errorf("active user: %+v", d)
	}
	if d := DecideLogin(&KnownUser{ID: "u1", Active: false}); d.Kind != Deny || d.Reason != "inactive" {
		t.Errorf("inactive: %+v", d)
	}
	if d := DecideLogin(nil); d.Kind != Deny || d.Reason != "not_allowlisted" {
		t.Errorf("unknown: %+v", d)
	}
}

func TestSafeNextKeepsAppPaths(t *testing.T) {
	for _, in := range []string{"/", "/buildspace-launchpad?person=bs-person-01", "/requests", "/requests/new?event=e1#form", "/events/a%20b"} {
		if got := SafeNext(in); got != in {
			t.Errorf("SafeNext(%q) = %q", in, got)
		}
	}
}

// A page left out of RedirectSections sends whoever signs in from it to Home.
func TestEveryPageIsARedirectSection(t *testing.T) {
	pages, err := os.ReadDir("../../../web/src/pages")
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range pages {
		section := strings.TrimSuffix(page.Name(), ".astro")
		if !slices.Contains([]string{"index", "login", "404"}, section) && !slices.Contains(RedirectSections, section) {
			t.Errorf("web/src/pages/%s is not in RedirectSections", page.Name())
		}
	}
}

func TestSafeNextFallsBack(t *testing.T) {
	bad := []string{
		"//example.com", "/\\example.com", "/\\/example.com", "/\t/example.com", "/\n/example.com", "/\r/example.com",
		" /requests", "/\x00/example.com", "/\x7f/x", "https://example.com/", "javascript:alert(1)", "requests", "",
		"/.//example.com", "/a/..//example.com", "/%2e//example.com", "/%2E//example.com", "/a/%2e%2e//example.com",
		"//app.invalid//example.com", "https://app.invalid//example.com",
		"/evil", "/api/admin/users", "/auth/dev?as=director", "/eventsfoo",
	}
	for _, in := range bad {
		if got := SafeNext(in); got != "/" {
			t.Errorf("SafeNext(%q) = %q, want /", in, got)
		}
	}
}

func TestSafeNextNeverLeavesTheHost(t *testing.T) {
	for _, in := range []string{"/.//x.com", "/./\\x.com", "/..//x.com", "/%2f/x.com", "/%2F%2Fx.com", "/.%2f/x.com", "///x.com"} {
		out := SafeNext(in)
		u, err := url.Parse("https://officers.cseed.co" + out)
		if err != nil || u.Host != "officers.cseed.co" || strings.HasPrefix(out, "//") || strings.HasPrefix(out, "/\\") {
			t.Errorf("%q → %q leaves the host (%v)", in, out, err)
		}
	}
	if got := SafeNext("/a/../../requests"); got != "/requests" {
		t.Errorf("dot segments: %q", got)
	}
}

func TestTokensAndIDs(t *testing.T) {
	if SHA256Hex("abc") != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Error("sha256 mismatch")
	}
	a, b := RandomToken(32), RandomToken(32)
	if a == b || len(a) != 43 {
		t.Errorf("tokens %q %q", a, b)
	}
	id := UUID()
	if len(id) != 36 || id[14] != '4' {
		t.Errorf("uuid %q", id)
	}
}
