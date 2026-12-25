package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// fakeDiscord answers the token and profile endpoints for one Discord account.
func fakeDiscord(t *testing.T, profileJSON string, gotVerifier *string) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if gotVerifier != nil {
			*gotVerifier = r.PostForm.Get("code_verifier")
		}
		if r.PostForm.Get("code") != "good-code" {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"tok","token_type":"Bearer"}`))
	})
	mux.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(profileJSON)) })
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func discordEnv(t *testing.T, profileJSON string, verifier *string) *testEnv {
	d := fakeDiscord(t, profileJSON, verifier)
	return newEnv(t, func(c *Config) {
		cl := auth.NewDiscord("cid", "secret", "http://localhost:8090/auth/callback")
		cl.TokenURL, cl.ProfileURL = d.URL+"/token", d.URL+"/me"
		c.Discord = cl
	})
}

func setCookies(r reply) []*http.Cookie {
	return (&http.Response{Header: r.Header}).Cookies()
}

func cookieNamed(cs []*http.Cookie, name string) *http.Cookie {
	for _, c := range cs {
		if c.Name == name && c.MaxAge >= 0 {
			return c
		}
	}
	return nil
}

// startLogin runs /auth/login and returns the cookies to carry plus the state sent to Discord.
func startLogin(t *testing.T, e *testEnv, next string) ([]*http.Cookie, string) {
	r := e.get("/auth/login?next="+url.QueryEscape(next), anon)
	if r.Status != 302 {
		t.Fatalf("login → %d %s", r.Status, r.Raw)
	}
	loc, _ := url.Parse(r.Header.Get("Location"))
	q := loc.Query()
	if loc.Host != "discord.com" || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "cid" || q.Get("scope") != "identify" {
		t.Errorf("authorize URL %s", loc)
	}
	cs := setCookies(r)
	state, verifier := cookieNamed(cs, e.srv.hostPrefixed(oauthStateName)), cookieNamed(cs, e.srv.hostPrefixed(oauthVerifier))
	if state == nil || verifier == nil || state.Value != q.Get("state") || !state.HttpOnly || !verifier.HttpOnly {
		t.Fatalf("oauth cookies %v", cs)
	}
	if q.Get("code_challenge") != auth.Challenge(verifier.Value) {
		t.Error("challenge does not match the verifier cookie")
	}
	if n := cookieNamed(cs, e.srv.hostPrefixed(nextCookieName)); n == nil || n.Value != auth.SafeNext(next) {
		t.Errorf("next cookie %v", n)
	}
	return cs, q.Get("state")
}

func TestDiscordSignInForAnAllowlistedUser(t *testing.T) {
	t.Parallel()
	var verifier string
	e := discordEnv(t, `{"id":"100000000000000002","username":"priya","global_name":"Priya S.","avatar":"abc123"}`, &verifier)
	cs, state := startLogin(t, e, "/requests/new?event=e1")
	cb := e.get("/auth/callback?code=good-code&state="+state, actor{cookies: cs})
	if cb.Status != 302 || cb.Header.Get("Location") != "/requests/new?event=e1" {
		t.Fatalf("callback → %d %s", cb.Status, cb.Header.Get("Location"))
	}
	if verifier != cookieNamed(cs, oauthVerifier).Value {
		t.Error("the PKCE verifier was not sent to Discord")
	}
	session := cookieNamed(setCookies(cb), e.srv.sessionCookieName())
	if session == nil || !session.HttpOnly || session.SameSite != http.SameSiteLaxMode || len(session.Value) < 40 {
		t.Fatalf("session cookie %+v", session)
	}
	// The temporary cookies are cleared.
	for _, c := range setCookies(cb) {
		if (c.Name == oauthStateName || c.Name == oauthVerifier || c.Name == nextCookieName) && c.MaxAge >= 0 {
			t.Errorf("cookie %s not cleared", c.Name)
		}
	}
	me := e.get("/api/me", actor{cookie: session})
	if me.Status != 200 || me.str("user", "id") != "user-priya" || me.str("user", "role") != "officer" {
		t.Errorf("me %d %s", me.Status, me.Raw)
	}
	if e.scalar(`SELECT avatar_url FROM users WHERE id = 'user-priya'`) != "https://cdn.discordapp.com/avatars/100000000000000002/abc123.png?size=128" {
		t.Error("avatar not refreshed")
	}
	if e.scalar(`SELECT id FROM sessions WHERE id = ?`, auth.SHA256Hex(session.Value)) == nil {
		t.Error("only the sha256 of the token is stored")
	}
	// Logout deletes the session and redirects.
	out := e.do("POST", "/auth/logout", nil, actor{cookie: session})
	if out.Status != 303 || out.Header.Get("Location") != "/login" {
		t.Errorf("logout → %d %s", out.Status, out.Header.Get("Location"))
	}
	expectStatus(t, "after logout", e.get("/api/me", actor{cookie: session}), 401)
}

func TestDiscordSignInRefusals(t *testing.T) {
	t.Parallel()
	e := discordEnv(t, `{"id":"999999999999999999","username":"stranger"}`, nil)
	cs, state := startLogin(t, e, "/")
	cb := e.get("/auth/callback?code=good-code&state="+state, actor{cookies: cs})
	if cb.Status != 302 || cb.Header.Get("Location") != "/login?error=not_allowlisted" {
		t.Errorf("stranger → %d %s", cb.Status, cb.Header.Get("Location"))
	}
	if cookieNamed(setCookies(cb), e.srv.sessionCookieName()) != nil {
		t.Error("a refused login must not get a session")
	}
	// A wrong state, a missing verifier and a failed code exchange.
	cs, state = startLogin(t, e, "/")
	if cb := e.get("/auth/callback?code=good-code&state=tampered", actor{cookies: cs}); cb.Header.Get("Location") != "/login?error=state" {
		t.Errorf("tampered state → %s", cb.Header.Get("Location"))
	}
	if cb := e.get("/auth/callback?code=good-code&state="+state, anon); cb.Header.Get("Location") != "/login?error=state" {
		t.Errorf("no cookies → %s", cb.Header.Get("Location"))
	}
	cs, state = startLogin(t, e, "/")
	if cb := e.get("/auth/callback?code=bad-code&state="+state, actor{cookies: cs}); cb.Header.Get("Location") != "/login?error=discord" {
		t.Errorf("bad code → %s", cb.Header.Get("Location"))
	}
	// A deactivated user is refused as such.
	e2 := discordEnv(t, `{"id":"100000000000000004","username":"ava"}`, nil)
	if err := e2.db.Write(context.Background(), func(w *store.Queries) error {
		return w.Exec(context.Background(), `UPDATE users SET active = 0 WHERE id = 'user-ava'`)
	}); err != nil {
		t.Fatal(err)
	}
	cs, state = startLogin(t, e2, "/")
	if cb := e2.get("/auth/callback?code=good-code&state="+state, actor{cookies: cs}); cb.Header.Get("Location") != "/login?error=inactive" {
		t.Errorf("inactive → %s", cb.Header.Get("Location"))
	}
}

func TestProvisionedOwnerCanSignInWithoutLoginTimeBootstrap(t *testing.T) {
	t.Parallel()
	e := discordEnv(t, `{"id":"123456789012345678","username":"boss","global_name":null}`, nil)
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		if err := q.InsertUser(context.Background(), store.User{ID: "provisioned", DiscordID: "123456789012345678", Name: "Configured owner", Role: "leadership", Active: true, IsOwner: true}); err != nil {
			return err
		}
		return q.SetOnboardingVersion(context.Background(), "provisioned", OnboardingVersion) // past the first-login flow
	}); err != nil {
		t.Fatal(err)
	}
	cs, state := startLogin(t, e, "/admin/users")
	cb := e.get("/auth/callback?code=good-code&state="+state, actor{cookies: cs})
	if cb.Status != 302 || cb.Header.Get("Location") != "/admin/users" {
		t.Fatalf("callback → %d %s", cb.Status, cb.Header.Get("Location"))
	}
	session := cookieNamed(setCookies(cb), e.srv.sessionCookieName())
	me := e.get("/api/me", actor{cookie: session})
	if me.str("user", "role") != "leadership" || me.str("user", "name") != "Configured owner" || me.at("user", "isOwner") != true {
		t.Errorf("provisioned owner %s", me.Raw)
	}
}

func TestLoginWithoutDiscordConfiguredIs503(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	expectStatus(t, "login", e.get("/auth/login", anon), 503)
	cb := e.get("/auth/callback?code=x&state=y", anon)
	if cb.Header.Get("Location") != "/login?error=state" {
		t.Errorf("callback → %s", cb.Header.Get("Location"))
	}
}

func TestSecureCookiesAndHostPrefixOverHTTPS(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config) { c.AppURL = "https://officers.example" })
	if e.srv.sessionCookieName() != "__Host-cseed_session" {
		t.Errorf("cookie name %s", e.srv.sessionCookieName())
	}
	rec := httptest.NewRecorder()
	e.srv.setCookie(rec, "x", "y", time.Now().Add(time.Hour), 0)
	if c := rec.Result().Cookies()[0]; !c.Secure || !c.HttpOnly {
		t.Errorf("cookie %+v", c)
	}
	if h := e.get("/api/health", anon).Header.Get("Strict-Transport-Security"); h == "" {
		t.Error("HSTS missing over https")
	}
	if e2 := newEnv(t); e2.srv.sessionCookieName() != "cseed_session" {
		t.Errorf("http cookie name %s", e2.srv.sessionCookieName())
	}
}

func TestCrossOriginWritesWithASessionAreRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.officer()
	evil := who
	evil.headers = map[string]string{"Origin": "https://evil.example"}
	expectStatus(t, "cross-origin POST", e.post("/api/requests", purchase, evil), 403)
	same := who
	same.headers = map[string]string{"Origin": "http://localhost:8090"}
	expectStatus(t, "same-origin POST", e.post("/api/requests", purchase, same), 200)
	expectStatus(t, "no Origin header", e.post("/api/requests", purchase, who), 200)
	expectStatus(t, "cross-origin GET is a read", e.get("/api/me", evil), 200)
	nul := who
	nul.headers = map[string]string{"Origin": "null"}
	expectStatus(t, "opaque origin", e.post("/api/requests", purchase, nul), 403)
	// Service tokens carry no cookie, so they are not subject to the check.
	tok := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "t", "scopes": []string{"agent:jobs"}}, e.director())).str("plaintext")
	agent := bearer(tok)
	agent.headers = map[string]string{"Origin": "https://evil.example"}
	expectStatus(t, "token with foreign Origin", e.get("/api/agent/jobs", agent), 200)
}

// The Astro proxy's proxyReq callback rewrites Origin to its API_ORIGIN.
// astro-config.test.mjs also verifies that callback and its agreement with compose.
func TestDevelopmentProxyRewrittenOriginCanWrite(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config) { c.AppURL = "http://localhost:8090" })
	who := e.officer()
	who.headers = map[string]string{"Origin": "http://localhost:8090", "Sec-Fetch-Site": "same-origin"}
	expectStatus(t, "proxied save", e.do("PUT", "/api/me/prefs", map[string]any{"sidebarWidth": 101}, who), 200)
	_, challenge := pkcePair()
	expectStatus(t, "proxied consent", e.post("/oauth/authorize", authorizeForm(registerClient(t, e, "Development proxy"), challenge, "allow"), who), 302)
	expectStatus(t, "proxied logout", e.post("/auth/logout", nil, who), 303)
	who.headers["Origin"] = "http://127.0.0.1:8090"
	expectStatus(t, "noncanonical origin remains refused", e.post("/auth/logout", nil, who), 403)
}

func TestSessionsSlideWhenHalfExpired(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	token := auth.RandomToken(32)
	soon := e.clock.Add(10 * 24 * time.Hour).UnixMilli()
	if err := e.db.Write(context.Background(), func(w *store.Queries) error {
		return w.InsertSession(context.Background(), auth.SHA256Hex(token), "user-priya", soon, "t", e.clock.UnixMilli())
	}); err != nil {
		t.Fatal(err)
	}
	r := e.get("/api/me", actor{cookie: &http.Cookie{Name: e.srv.sessionCookieName(), Value: token}})
	if r.Status != 200 {
		t.Fatal(r.Status)
	}
	renewed := cookieNamed(setCookies(r), e.srv.sessionCookieName())
	if renewed == nil || renewed.Value != token {
		t.Fatalf("expected a refreshed cookie, got %v", setCookies(r))
	}
	exp := e.scalar(`SELECT expires_at FROM sessions WHERE id = ?`, auth.SHA256Hex(token)).(int64)
	if got := time.UnixMilli(exp).Sub(e.clock); got < 29*24*time.Hour {
		t.Errorf("expiry extended to only %s", got)
	}
	// A session with plenty of life left is not rewritten on every request.
	freshToken := auth.RandomToken(32)
	if err := e.db.Write(context.Background(), func(w *store.Queries) error {
		return w.InsertSession(context.Background(), auth.SHA256Hex(freshToken), "user-priya", e.clock.Add(29*24*time.Hour).UnixMilli(), "t", e.clock.UnixMilli())
	}); err != nil {
		t.Fatal(err)
	}
	fresh := actor{cookie: &http.Cookie{Name: e.srv.sessionCookieName(), Value: freshToken}}
	if r := e.get("/api/me", fresh); r.Status != 200 || cookieNamed(setCookies(r), e.srv.sessionCookieName()) != nil {
		t.Errorf("a 29-day session should not be rewritten (status %d)", r.Status)
	}
	// An unknown or expired cookie is cleared.
	r = e.get("/api/me", actor{cookie: &http.Cookie{Name: e.srv.sessionCookieName(), Value: "garbage"}})
	if r.Status != 401 {
		t.Errorf("garbage cookie → %d", r.Status)
	}
	cleared := false
	for _, c := range setCookies(r) {
		if c.Name == e.srv.sessionCookieName() && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("stale cookie should be cleared")
	}
}

// A session that cannot be read is a server fault, not a sign-out; what needs no officer session goes on.
func TestSessionLookupFailureIsAServerError(t *testing.T) {
	t.Parallel()
	e := discordEnv(t, `{"id":"100000000000000002","username":"priya"}`, nil)
	e.cfg.Static = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	e.srv = New(e.cfg)
	e.h = e.srv.Handler()
	who := e.officer()
	e.exec(`ALTER TABLE team_permissions RENAME TO team_permissions_away`)
	for _, path := range []string{"/api/me", "/api//events"} {
		r := e.get(path, who)
		expectStatus(t, path, r, 500)
		if len(setCookies(r)) != 0 {
			t.Errorf("%s changed the session cookie", path)
		}
	}
	for path, want := range map[string]int{"/api/health": 200, "/": 200, "/login": 200, "/auth/login": 302, "/api/portal/me": 401, "/api/agent/jobs": 401} {
		expectStatus(t, path, e.get(path, who), want)
	}
	expectStatus(t, "no session at all", e.get("/api/me", anon), 401)
	cs, state := startLogin(t, e, "/")
	cb := e.get("/auth/callback?code=good-code&state="+state, actor{cookie: who.cookie, cookies: cs})
	if cookieNamed(setCookies(cb), e.srv.sessionCookieName()) == nil {
		t.Errorf("callback → %d %s, no session", cb.Status, cb.Header.Get("Location"))
	}
	e.exec(`ALTER TABLE team_permissions_away RENAME TO team_permissions`)
	expectStatus(t, "the session outlives the failure", e.get("/api/me", who), 200)
}

func TestLogoutReportsASessionItCouldNotDelete(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ fail, mend string }{
		"delete fails":           {`CREATE TRIGGER keep BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT,'kept'); END`, `DROP TRIGGER keep`},
		"lookup and delete fail": {`ALTER TABLE sessions RENAME TO sessions_away`, `ALTER TABLE sessions_away RENAME TO sessions`},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			who := e.officer()
			e.exec(c.fail)
			r := e.post("/auth/logout", nil, who)
			cleared := slices.ContainsFunc(setCookies(r), func(c *http.Cookie) bool { return c.MaxAge < 0 })
			if r.Status != 500 || cleared || !strings.Contains(string(r.Raw), "Sign-out did not work, so you are still signed in.") {
				t.Errorf("failed logout → %d %s, cookie cleared: %v", r.Status, r.Raw, cleared)
			}
			e.exec(c.mend)
			expectStatus(t, "still signed in", e.get("/api/me", who), 200)
			expectStatus(t, "logout", e.post("/auth/logout", nil, who), 303)
			expectStatus(t, "signed out", e.get("/api/me", who), 401)
		})
	}
	// The session goes even when it could not be read first.
	e := newEnv(t)
	who := e.officer()
	e.exec(`ALTER TABLE team_permissions RENAME TO team_permissions_away`)
	expectStatus(t, "logout", e.post("/auth/logout", nil, who), 303)
	if n := e.scalar(`SELECT count(*) FROM sessions WHERE id = ?`, auth.SHA256Hex(who.cookie.Value)); n != int64(0) {
		t.Error("the session was left behind")
	}
}

// An invite sign-in is completed only with the token from the link.
func TestInviteSignInNeedsTheLinkToken(t *testing.T) {
	t.Parallel()
	signIn := func(e *testEnv, query, cookie, value string) string {
		r := e.get("/auth/login?"+query, anon)
		loc, _ := url.Parse(r.Header.Get("Location"))
		cs := setCookies(r)
		for _, c := range cs {
			if c.Name == cookie {
				c.Value = value
			}
		}
		return e.get("/auth/callback?code=good-code&state="+loc.Query().Get("state"), actor{cookies: cs}).Header.Get("Location")
	}
	e := discordEnv(t, `{"id":"300000000000000001","username":"newbie"}`, nil)
	token := linkInvite(t, e, "cohort-fall-2026", "newbie@uw.example")
	if to := signIn(e, "launchpad="+token, lpInviteCookieName, auth.SHA256Hex(token)); to != "/launchpad/join?error=invalid" {
		t.Errorf("Launchpad, another value → %s", to)
	}
	if to := signIn(e, "launchpad="+token, lpInviteCookieName, token); to != "/launchpad" {
		t.Errorf("Launchpad, the token → %s", to)
	}
	e = discordEnv(t, `{"id":"`+inviteeID+`","username":"alex"}`, nil)
	token = e.mustOK(e.post("/api/invites", inviteBody("link"), e.director())).str("token")
	if to := signIn(e, "invite="+token, inviteCookieName, auth.SHA256Hex(token)); to != "/onboarding?unavailable=1" {
		t.Errorf("officer, another value → %s", to)
	}
	if to := signIn(e, "invite="+token, inviteCookieName, token); to != "/onboarding" {
		t.Errorf("officer, the token → %s", to)
	}
}
