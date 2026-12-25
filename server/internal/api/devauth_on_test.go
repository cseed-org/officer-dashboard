//go:build dev

package api

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/auth"
)

// devPost signs in through the dev login form.
func (e *testEnv) devPost(form url.Values, who actor) reply {
	e.t.Helper()
	return e.do("POST", "/auth/dev", form, who)
}

func sessionFrom(e *testEnv, r reply) actor {
	return actor{cookie: cookieNamed(setCookies(r), e.srv.sessionCookieName())}
}

func TestDevLoginNeedsTheDevBuildAndDEV_AUTH(t *testing.T) {
	t.Parallel()
	if !DevBuild {
		t.Fatal("DevBuild must be true with -tags dev")
	}
	off := newEnv(t, func(c *Config) { c.DevAuth = false })
	expectStatus(t, "DEV_AUTH unset", off.get("/auth/dev?as=director", anon), 404)
	expectStatus(t, "DEV_AUTH unset POST", off.devPost(url.Values{"as": {"director"}}, anon), 404)

	e := newEnv(t, func(c *Config) { c.DevAuth = true })
	expectStatus(t, "bad role", e.devPost(url.Values{"as": {"root"}}, anon), 400)
	r := e.devPost(url.Values{"as": {"coordinator"}, "next": {"/finance"}}, anon)
	if r.Status != 303 || r.Header.Get("Location") != "/finance" {
		t.Fatalf("dev login → %d %s", r.Status, r.Header.Get("Location"))
	}
	me := e.get("/api/me", sessionFrom(e, r))
	if len(me.list("permissions")) == 0 || me.str("user", "id") != "user-director" {
		t.Errorf("me %s", me.Raw)
	}
	if r := e.devPost(url.Values{"as": {"officer"}, "next": {"//evil.example"}}, anon); r.Header.Get("Location") != "/" {
		t.Errorf("open redirect: %s", r.Header.Get("Location"))
	}
	r = e.devPost(url.Values{"as": {"officer"}, "user": {"user-riley"}}, anon)
	if me := e.get("/api/me", sessionFrom(e, r)); me.str("user", "id") != "user-riley" {
		t.Errorf("dev login as a chosen user: %s", me.Raw)
	}
	expectStatus(t, "chosen user by ID", e.devPost(url.Values{"user": {"user-riley"}}, anon), 303)
}

// A GET never signs anyone in: a link (or an <img> on another site) only shows a
// confirmation page whose button posts the form.
func TestDevLoginGETOnlyConfirms(t *testing.T) {
	t.Parallel()
	e := newEnv(t, keyed)
	r := e.get("/auth/dev?as=officer&key="+testDevKey+"&next=/events", anon)
	if r.Status != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("confirm page → %d %s", r.Status, r.Header.Get("Content-Type"))
	}
	if len(setCookies(r)) != 0 || e.scalar(`SELECT count(*) FROM sessions`) != int64(0) {
		t.Fatal("a GET created a session or set cookies")
	}
	if csp := r.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "form-action 'self'") || strings.Contains(csp, "script-src") {
		t.Errorf("confirm page CSP %q", csp)
	}
	body := string(r.Raw)
	for _, want := range []string{`method="post"`, `action="/auth/dev"`, `name="as" value="officer"`, `name="next" value="/events"`, `name="key"`} {
		if !strings.Contains(body, want) {
			t.Errorf("confirm page lacks %s:\n%s", want, body)
		}
	}
	// Values are escaped, never reflected raw.
	r = e.get("/auth/dev?as=officer&key="+testDevKey+"&next=/%22%3E%3Cscript%3Ealert(1)%3C/script%3E", anon)
	if strings.Contains(string(r.Raw), "<script>alert(1)") {
		t.Errorf("reflected markup: %s", r.Raw)
	}
	expectStatus(t, "confirm without the key", e.get("/auth/dev?as=officer", anon), 404)
}

const testDevKey = "test-dev-key-0123456789abcdef"

func keyed(c *Config) { c.DevAuth, c.DevAuthKey = true, testDevKey }

// With DEV_AUTH_KEY set, every dev login must carry the key: a missing or wrong key looks
// exactly like a release build (no cookies, no session, no hint), and there is no
// remembered-key cookie any more.
func TestDevLoginKeyRequiredEveryTime(t *testing.T) {
	t.Parallel()
	e := newEnv(t, keyed)
	for _, f := range []url.Values{
		{"as": {"director"}},
		{"as": {"director"}, "key": {""}},
		{"as": {"director"}, "key": {"wrong"}},
		{"as": {"director"}, "key": {testDevKey + "x"}},
		{"discord": {"000000000000000001"}},
	} {
		r := e.devPost(f, anon)
		if r.Status != 404 || len(setCookies(r)) != 0 {
			t.Errorf("POST %v → %d cookies %v, want the release build's 404", f, r.Status, setCookies(r))
		}
		if strings.Contains(string(r.Raw), "DEV_AUTH") || strings.Contains(strings.ToLower(string(r.Raw)), "key") {
			t.Errorf("POST %v leaks a hint: %s", f, r.Raw)
		}
	}
	// The old remembered-key cookie no longer authorizes anything.
	old := actor{cookies: []*http.Cookie{{Name: "dev_key", Value: auth.SHA256Hex(testDevKey)}}}
	expectStatus(t, "dev_key cookie", e.devPost(url.Values{"as": {"director"}}, old), 404)
	if n := e.scalar(`SELECT count(*) FROM sessions`); n != int64(0) {
		t.Fatalf("%v sessions created without the key", n)
	}

	r := e.devPost(url.Values{"as": {"officer"}, "key": {testDevKey}, "next": {"/events"}}, anon)
	if r.Status != 303 || r.Header.Get("Location") != "/events" {
		t.Fatalf("keyed dev login → %d %s", r.Status, r.Header.Get("Location"))
	}
	for _, c := range setCookies(r) {
		if strings.Contains(c.Name, "dev_key") {
			t.Errorf("dev login set %s", c.Name)
		}
	}
	if me := e.get("/api/me", sessionFrom(e, r)); me.str("user", "role") != "officer" {
		t.Errorf("me %s", me.Raw)
	}
}

// Login CSRF: another site cannot post the form to sign a visitor in as someone else.
func TestDevLoginRefusesCrossSitePosts(t *testing.T) {
	t.Parallel()
	e := newEnv(t, keyed)
	form := url.Values{"as": {"director"}, "key": {testDevKey}}
	for _, h := range []map[string]string{
		{"Origin": "https://evil.example"},
		{"Sec-Fetch-Site": "cross-site"},
	} {
		r := e.devPost(form, actor{headers: h})
		expectStatus(t, "cross-site "+strings.Join(mapKeys(h), ","), r, 403)
		if len(setCookies(r)) != 0 {
			t.Errorf("cross-site post set cookies")
		}
	}
	expectStatus(t, "same-origin", e.devPost(form, actor{headers: map[string]string{"Origin": "http://localhost:8090", "Sec-Fetch-Site": "same-origin"}}), 303)
}

func mapKeys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// ?discord= signs in as a Discord account the way /auth/callback would, but never as an
// owner: that keeps needing real Discord sign-in.
func TestDevLoginByDiscordCannotTargetLeadership(t *testing.T) {
	t.Parallel()
	e := newEnv(t, keyed)
	for _, id := range []string{"100000000000000005"} { // user-leadership, the owner
		r := e.devPost(url.Values{"discord": {id}, "key": {testDevKey}}, anon)
		expectStatus(t, "discord= leadership", r, 403)
		if len(setCookies(r)) != 0 {
			t.Error("refused discord= login set cookies")
		}
	}
	r := e.devPost(url.Values{"discord": {"100000000000000002"}, "key": {testDevKey}}, anon)
	if r.Status != 303 {
		t.Fatalf("discord= officer → %d %s", r.Status, r.Raw)
	}
	if me := e.get("/api/me", sessionFrom(e, r)); me.str("user", "id") != "user-priya" {
		t.Errorf("me %s", me.Raw)
	}
}

func TestDevCookieSecureOverHTTPS(t *testing.T) {
	t.Parallel()
	e := newEnv(t, keyed, func(c *Config) { c.AppURL = "https://dash.example.org" })
	r := e.do("POST", "/auth/dev", url.Values{"as": {"officer"}, "key": {testDevKey}}, actor{headers: map[string]string{"Origin": "https://dash.example.org"}})
	s := cookieNamed(setCookies(r), "__Host-cseed_session")
	if r.Status != 303 || s == nil || !s.Secure {
		t.Fatalf("https dev login → %d cookie %+v", r.Status, s)
	}
}

func TestDevInfo(t *testing.T) {
	t.Parallel()
	type info struct{ enabled, keyRequired, authorized bool }
	read := func(r reply) info {
		b := func(k string) bool { v, _ := r.at(k).(bool); return v }
		return info{b("enabled"), b("keyRequired"), b("authorized")}
	}
	off := newEnv(t, func(c *Config) { c.DevAuth = false })
	if r := off.get("/auth/dev/info", anon); r.Status != 404 {
		t.Errorf("DEV_AUTH off: info → %d", r.Status)
	}

	open := newEnv(t, func(c *Config) { c.DevAuth = true })
	if r := open.get("/auth/dev/info", anon); r.Status != 200 || read(r) != (info{true, false, true}) {
		t.Errorf("no key: %d %s", r.Status, r.Raw)
	}

	e := newEnv(t, keyed)
	if r := e.get("/auth/dev/info", anon); r.Status != 200 || read(r) != (info{true, true, false}) || len(setCookies(r)) != 0 {
		t.Errorf("keyed, no key: %d %s", r.Status, r.Raw)
	}
	if r := e.get("/auth/dev/info?key=wrong", anon); read(r) != (info{true, true, false}) || len(setCookies(r)) != 0 {
		t.Errorf("keyed, wrong key: %s", r.Raw)
	}
	r := e.get("/auth/dev/info?key="+testDevKey, anon)
	if read(r) != (info{true, true, true}) || len(setCookies(r)) != 0 {
		t.Errorf("keyed, right key: %s cookies %v", r.Raw, setCookies(r))
	}
	if strings.Contains(string(r.Raw), testDevKey) {
		t.Error("info echoes the key")
	}
}

// The coordinator fixture selects a non-owner with team permissions and cannot target an owner.
func TestDevLoginNeverSignsInAsAnOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t, keyed)
	form := url.Values{"as": {"coordinator"}, "key": {testDevKey}}
	first := e.devPost(form, anon)
	expectStatus(t, "coordinator", first, 303)
	firstUser := e.mustOK(e.get("/api/me", sessionFrom(e, first)))
	if firstUser.at("user", "isOwner") != false || len(firstUser.list("permissions")) == 0 {
		t.Fatal("coordinator is not a non-owner with team permissions")
	}
	second := e.devPost(form, anon)
	expectStatus(t, "repeat sign in", second, 303)
	secondUser := e.mustOK(e.get("/api/me", sessionFrom(e, second)))
	if secondUser.str("user", "id") != firstUser.str("user", "id") {
		t.Fatal("coordinator did not select the same account")
	}
	form.Set("user", "user-leadership")
	refused := e.devPost(form, anon)
	expectStatus(t, "owner via user selector", refused, 403)
	if len(setCookies(refused)) != 0 {
		t.Fatal("refused owner login set cookies")
	}
}

// Owner controls still need e2e coverage, so a local dev server (no DEV_AUTH_KEY, which the
// startup check confines to loopback) may sign in with as=owner. A keyed, shared test
// deployment never can.
func TestDevLoginAsOwnerOnlyOnALocalUnkeyedServer(t *testing.T) {
	t.Parallel()
	local := newEnv(t, func(c *Config) { c.DevAuth = true })
	r := local.devPost(url.Values{"as": {"owner"}}, anon)
	if r.Status != 303 {
		t.Fatalf("local as=owner → %d %s", r.Status, r.Raw)
	}
	if me := local.get("/api/me", sessionFrom(local, r)); me.at("user", "isOwner") != true {
		t.Errorf("as=owner signed in as %s", me.Raw)
	}
	shared := newEnv(t, keyed)
	r = shared.devPost(url.Values{"as": {"owner"}, "key": {testDevKey}}, anon)
	expectStatus(t, "keyed as=owner", r, 403)
	if len(setCookies(r)) != 0 {
		t.Error("refused owner login set cookies")
	}
}

// orgsetup=reset replays organization setup for the e2e spec: the install needs it again,
// has no name, and its owner lands on /org-setup. Like
// as=owner itself, it is refused on a keyed (shared) server, and nobody else can ask for it.
func TestDevLoginCanReplayOrgSetupLocallyOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config) { c.DevAuth = true })
	if r := e.devPost(url.Values{"as": {"coordinator"}, "orgsetup": {"reset"}}, anon); r.Header.Get("Location") != "/" {
		t.Fatalf("coordinator reset setup: → %s", r.Header.Get("Location"))
	}
	if e.scalar(`SELECT org_setup_completed_at IS NULL FROM club_settings`) != int64(0) {
		t.Fatal("only as=owner may reset organization setup")
	}
	r := e.devPost(url.Values{"as": {"owner"}, "orgsetup": {"reset"}, "next": {"/events"}}, anon)
	if r.Status != 303 || r.Header.Get("Location") != "/org-setup" {
		t.Fatalf("owner after reset → %d %s", r.Status, r.Header.Get("Location"))
	}
	me := e.mustOK(e.get("/api/me", sessionFrom(e, r)))
	if me.at("orgSetupRequired") != true || e.scalar(`SELECT org_name FROM club_settings`) != "" {
		t.Fatalf("setup was not reset: %s", me.Raw)
	}
	if r := e.devPost(url.Values{"as": {"owner"}}, anon); r.Header.Get("Location") != "/org-setup" {
		t.Errorf("owner during setup → %s", r.Header.Get("Location"))
	}
	if r := e.devPost(url.Values{"as": {"director"}}, anon); r.Header.Get("Location") != "/" {
		t.Errorf("a director during setup → %s", r.Header.Get("Location"))
	}

	shared := newEnv(t, keyed)
	expectStatus(t, "keyed reset", shared.devPost(url.Values{"as": {"owner"}, "orgsetup": {"reset"}, "key": {testDevKey}}, anon), 403)
	if shared.scalar(`SELECT org_setup_completed_at IS NULL FROM club_settings`) != int64(0) {
		t.Fatal("a keyed server reset organization setup")
	}
}

// With the developer sign-in on, each of its routes answers by the key, and its need says so.
func TestRouteAuthorizationMatrixNeedsOfTheDevSignIn(t *testing.T) {
	t.Parallel()
	e := newEnv(t, keyed)
	for key, right := range map[string]bool{testDevKey: true, "wrong": false} {
		page := e.get("/auth/dev?as=officer&key="+key, anon)
		signIn := e.devPost(url.Values{"as": {"officer"}, "next": {"/events"}, "key": {key}}, anon)
		if right {
			expectStatus(t, "the page with the key", page, 200)
			if !strings.Contains(string(page.Raw), `<form method="post" action="/auth/dev">`) {
				t.Errorf("the page with the key has no form: %s", page.Raw)
			}
			expectStatus(t, "signing in with the key", signIn, 303)
			if to := signIn.Header.Get("Location"); to != "/events" || len(setCookies(signIn)) == 0 {
				t.Errorf("signing in with the key goes to %q with %d cookies", to, len(setCookies(signIn)))
			}
		} else {
			expectStatus(t, "the page with a wrong key", page, 404)
			expectStatus(t, "signing in with a wrong key", signIn, 404)
			if len(setCookies(signIn)) != 0 {
				t.Error("signing in with a wrong key sets a cookie")
			}
		}
		info := e.get("/auth/dev/info?key="+key, anon)
		expectStatus(t, "the info", info, 200)
		if info.at("authorized") != right {
			t.Errorf("the right key %t: info says authorized %v", right, info.at("authorized"))
		}
	}

	needs := e.srv.routes(http.NewServeMux())
	tried := []string{"GET /auth/dev", "GET /auth/dev/info", "POST /auth/dev"}
	for pattern := range needs {
		if devRoute(pattern) && !slices.Contains(tried, pattern) {
			t.Errorf("%s is not tried here", pattern)
		}
	}
	for _, pattern := range tried {
		if n := needs[pattern]; n.auth != "public" || n.by != byNothing || !n.varies {
			t.Errorf("%s is recorded as %+v", pattern, n)
		}
	}
}
