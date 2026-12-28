package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	testDobby = "https://dobby.example.org"
	testState = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNO-_"
)

func testDobbyPage(t testing.TB, address, appURL string) *DobbyPage {
	t.Helper()
	d, err := NewDobbyPage(address, appURL, bytes.Repeat([]byte("k"), 32))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// signIn asks for a code and returns the query that goes to Dobby, after checking what every such
// answer has in common.
func (e *testEnv) signIn(state string, who actor) url.Values {
	e.t.Helper()
	r := e.get(dobbySignInPath+"?state="+url.QueryEscape(state), who)
	to, err := url.Parse(r.Header.Get("Location"))
	if err != nil || r.Status != http.StatusFound || to.Scheme+"://"+to.Host+to.Path != testDobby+"/sign-in" {
		e.t.Fatalf("status %d to %q, want a redirect to Dobby's sign-in: %s", r.Status, r.Header.Get("Location"), r.Raw)
	}
	if len(r.Raw) != 0 || r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("Referrer-Policy") != "no-referrer" {
		e.t.Fatalf("a redirect with body %q and headers %v", r.Raw, r.Header)
	}
	q := to.Query()
	if len(q) != 2 || q.Get("state") != state || q.Has("code") == q.Has("error") {
		e.t.Fatalf("the query is %v, want the state and either a code or an error", q)
	}
	return q
}

// readCode checks a code as Dobby does, with nothing but the key from the route.
func readCode(t *testing.T, publicKey, code string) map[string]any {
	t.Helper()
	payload, signature, _ := strings.Cut(code, ".")
	key, err := base64.RawURLEncoding.DecodeString(publicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		t.Fatalf("public key %q: %v", publicKey, err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || !ed25519.Verify(key, []byte("dobby-sign-in-v1."+payload), sig) {
		t.Fatalf("the signature of %q doesn't fit the key (%v)", code, err)
	}
	if ed25519.Verify(key, []byte(payload), sig) {
		t.Error("the signature is of the payload alone, without its purpose")
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatal(err)
	}
	return claims
}

func (e *testEnv) dobbyPublicKey() string {
	e.t.Helper()
	_, token := e.dobbyToken("dobby:read")
	r := e.mustOK(e.get(dobbyBase+"/sign-in-key", bearer(token)))
	if len(r.Body) != 1 {
		e.t.Errorf("the key's answer has more than the key: %s", r.Raw)
	}
	return r.str("publicKey")
}

func TestDobbySignInCode(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	key := e.dobbyPublicKey()
	seen := map[any]bool{}
	for i, c := range []struct {
		user, discordID string
		admin           bool
	}{{"user-priya", discordPriya, false}, {"user-priya", discordPriya, false}, {"user-leadership", discordOwner, true}} {
		claims := readCode(t, key, e.signIn(testState, e.as(c.user)).Get("code"))
		jti, _ := claims["jti"].(string)
		if len(jti) < 16 || len(jti) > 128 || seen[jti] {
			t.Errorf("code %d: jti %q is short, long or used before", i, jti)
		}
		seen[jti] = true
		delete(claims, "jti")
		want := map[string]any{"aud": testDobby, "iat": float64(testNow.Unix()), "exp": float64(testNow.Unix() + 60),
			"state": testState, "discordId": c.discordID, "admin": c.admin}
		if len(claims) != len(want) {
			t.Errorf("code %d has the fields %v", i, claims)
		}
		for name, value := range want {
			if claims[name] != value {
				t.Errorf("code %d: %s is %v, want %v", i, name, claims[name], value)
			}
		}
	}
	// Not even part of a second makes a code last longer than Dobby takes.
	e.clock = testNow.Add(999 * time.Millisecond)
	claims := readCode(t, key, e.signIn(testState, e.officer()).Get("code"))
	if life := claims["exp"].(float64) - claims["iat"].(float64); life != 60 {
		t.Errorf("a code lasts %v s", life)
	}
}

// What a code says is read when it is made, not when the person signed in to the dashboard.
func TestDobbySignInReadsTheOfficerAnew(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	key := e.dobbyPublicKey()
	admin := func(who actor) any { return readCode(t, key, e.signIn(testState, who).Get("code"))["admin"] }
	reason := func(who actor) string { return e.signIn(testState, who).Get("error") }

	ava, owner := e.as("user-ava"), e.owner()
	if admin(ava) != false {
		t.Error("an officer without Admin is an admin")
	}
	e.exec(`INSERT INTO subteams(id, name) VALUES('admins', 'Admins')`)
	e.exec(`INSERT INTO team_permissions(subteam_id, permission) VALUES('admins', 'admin')`)
	e.exec(`INSERT INTO officer_subteams(user_id, subteam_id) VALUES('user-ava', 'admins')`)
	if admin(ava) != true {
		t.Error("an officer whose team got Admin is no admin")
	}
	e.exec(`DELETE FROM team_permissions WHERE subteam_id = 'admins'`)
	if admin(ava) != false {
		t.Error("an officer whose team lost Admin is still an admin")
	}
	e.exec(`UPDATE users SET discord_id = '100000000000000777' WHERE id = 'user-ava'`)
	if got := readCode(t, key, e.signIn(testState, ava).Get("code"))["discordId"]; got != "100000000000000777" {
		t.Errorf("the code has the Discord ID from before: %v", got)
	}

	// Deactivated, with the session still in the database.
	e.exec(`UPDATE users SET active = 0 WHERE id = 'user-ava'`)
	if got := reason(ava); got != "signed_out" {
		t.Errorf("a former officer gets %q", got)
	}
	if admin(owner) != true {
		t.Error("the owner is no admin")
	}
}

func TestDobbySignInRefusals(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	priya := e.officer()
	_, token := e.dobbyToken(dobbyScopes...)
	_, grant := connectAgent(t, e, "user-leadership", "An agent")
	e.exec(`INSERT INTO users(id, discord_id, name) VALUES('no-discord', 'none', 'No Discord')`)
	invited := e.mustOK(e.post("/api/invites", map[string]any{"name": "New Officer", "discordId": "100000000000000901", "subteamIds": []string{"team-events"},
		"method": "link", "schoolEmail": "new.officer@example.org"}, e.owner()))
	newcomer := invited.str("invite", "userId")
	if newcomer == "" {
		newcomer = "invited"
		e.exec(`INSERT INTO users(id, discord_id, name) VALUES('invited', '100000000000000901', 'New Officer')`)
		e.exec(`UPDATE invites SET user_id = 'invited', accepted_at = ? WHERE discord_id = '100000000000000901'`, e.clock.UnixMilli())
	}
	expired := e.officer()
	e.exec(`UPDATE sessions SET expires_at = ? WHERE id = (SELECT id FROM sessions ORDER BY rowid DESC LIMIT 1)`, e.clock.UnixMilli()-1)

	for name, c := range map[string]struct {
		who  actor
		want string
	}{
		"nobody": {anon, "signed_out"}, "an unknown session": {actor{cookie: &http.Cookie{Name: priya.cookie.Name, Value: "unknown"}}, "signed_out"},
		"an expired session": {expired, "signed_out"}, "a portal session": {e.portalLogin("lp-account-alex"), "signed_out"},
		// Neither is somebody's browser, so neither is signed in here.
		"Dobby's own token": {dobby(token, discordOwner, ""), "signed_out"}, "an agent's token": {bearer(grant.str("access_token")), "signed_out"},
		"no Discord ID": {e.as("no-discord"), "no_discord"}, "unfinished onboarding": {e.as(newcomer), "not_officer"},
	} {
		if got := e.signIn(testState, c.who).Get("error"); got != c.want {
			t.Errorf("%s: error %q, want %q", name, got, c.want)
		}
	}

	// Everything else stays here, as JSON that no page can frame.
	refused := func(name string, r reply, status int) {
		t.Helper()
		expectStatus(t, name, r, status)
		if r.Header.Get("Location") != "" || r.str("error", "code") == "" || r.Header.Get("X-Frame-Options") != "DENY" ||
			!strings.Contains(r.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s: headers %v, body %s", name, r.Header, r.Raw)
		}
	}
	for _, query := range []string{"", "?state=", "?state=" + testState[1:], "?state=" + testState + "a", "?state=" + testState[1:] + "%2B", "?state=" + testState[1:] + "=",
		"?state=" + testState + "%0A", "?state=" + testState + "&state=" + testState, "?State=" + testState} {
		refused("state "+query, e.get(dobbySignInPath+query, priya), 400)
	}
	ownerUser, err := e.db.Read().UserByID(context.Background(), "user-leadership")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "http://localhost:8090"+dobbySignInPath+"?state="+testState, nil)
	req = req.WithContext(context.WithValue(req.Context(), agentPrincipalKey{}, principal{user: ownerUser, agentID: "grant-1"}))
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != 403 || rec.Header().Get("Location") != "" {
		t.Errorf("an agent acting for the owner: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	expectStatus(t, "a write", e.post(dobbySignInPath+"?state="+testState, nil, priya), 404)
}

// Nothing in a request says where the code goes.
func TestDobbySignInIsNoOpenRedirect(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	const evil = "https://evil.example"
	who := withHeaders(e.officer(), map[string]string{"Origin": evil, "Referer": evil + "/sign-in", "X-Forwarded-Host": "evil.example", "Forwarded": "host=evil.example"})
	extra := ""
	for _, name := range []string{"next", "redirect", "redirect_uri", "return", "aud", "origin", "url", "code", "error"} {
		extra += "&" + name + "=" + url.QueryEscape(evil)
	}
	r := e.get(dobbySignInPath+"?state="+testState+extra, who)
	if to := r.Header.Get("Location"); r.Status != 302 || !strings.HasPrefix(to, testDobby+"/sign-in?") || strings.Contains(to, "evil") {
		t.Errorf("%d to %q", r.Status, to)
	}
}

func TestDobbySignInLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.officer()
	for range dobbySignInsPerMinute {
		e.signIn(testState, who)
	}
	r := e.get(dobbySignInPath+"?state="+testState, who)
	if r.Status != 429 || r.Header.Get("Location") != "" || r.Header.Get("Retry-After") == "" || r.Header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("one too many: %d %v", r.Status, r.Header)
	}
	if r := e.get("/auth/login", anon); r.Status == 429 {
		t.Error("Dobby's page used up the dashboard's own sign-ins")
	}
}

// A code is a credential for a minute: only the redirect has it.
func TestDobbySignInLeavesNoCodeBehind(t *testing.T) {
	t.Parallel()
	var logged bytes.Buffer
	e := newEnv(t, func(c *Config) {
		c.Log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	who := e.officer()
	before := e.scalar(`SELECT count(*) FROM audit_log`)
	code := e.signIn(testState, who).Get("code")
	payload, signature, _ := strings.Cut(code, ".")
	for _, secret := range []string{payload, signature, testState} {
		if strings.Contains(logged.String(), secret) {
			t.Errorf("the log has %q", secret)
		}
	}
	if after := e.scalar(`SELECT count(*) FROM audit_log`); after != before {
		t.Errorf("the audit log grew from %v to %v", before, after)
	}
}

func TestNoDobbyPageUnlessSet(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config) { c.Dobby = nil })
	_, token := e.dobbyToken("dobby:read")
	expectStatus(t, "sign-in", e.get(dobbySignInPath+"?state="+testState, e.officer()), 404)
	expectStatus(t, "key", e.get(dobbyBase+"/sign-in-key", bearer(token)), 404)
	me := e.mustOK(e.get("/api/me", e.officer()))
	if url, ok := me.Body["dobbyUrl"]; !ok || url != nil {
		t.Errorf("dobbyUrl is %v (%t), want null", url, ok)
	}
	on := newEnv(t)
	if got := on.mustOK(on.get("/api/me", on.officer())).at("dobbyUrl"); got != testDobby {
		t.Errorf("dobbyUrl is %v, want %s", got, testDobby)
	}
}

func TestDobbyPageKey(t *testing.T) {
	t.Parallel()
	sealing := bytes.Repeat([]byte("k"), 32)
	first := testDobbyPage(t, testDobby, "https://officers.example.org")
	// The same after a restart or a restored backup, and whatever Dobby's address is.
	if again := testDobbyPage(t, "https://other.example.org", "https://officers.example.org"); again.PublicKey() != first.PublicKey() {
		t.Error("the same sealing key gave another sign-in key")
	}
	other, err := NewDobbyPage(testDobby, "https://officers.example.org", bytes.Repeat([]byte("x"), 32))
	if err != nil || other.PublicKey() == first.PublicKey() {
		t.Errorf("another sealing key gave the same sign-in key (%v)", err)
	}
	if bytes.Equal(first.key.Seed(), sealing) {
		t.Error("the sealing key itself signs")
	}
	if slices.Equal(first.key.Public().(ed25519.PublicKey), first.key.Seed()) {
		t.Error("the public key is the private one")
	}
}

func TestDobbyAddress(t *testing.T) {
	t.Parallel()
	const app = "https://officers.example.org"
	key := []byte("a key")
	if d, err := NewDobbyPage("", app, nil); d != nil || err != nil {
		t.Errorf("unset: %v %v", d, err)
	}
	if _, err := NewDobbyPage(testDobby, app, nil); err == nil || !strings.Contains(err.Error(), "TOKEN_SEALING_KEY_FILE") {
		t.Errorf("without a sealing key: %v", err)
	}
	for _, c := range []struct{ address, app, want string }{
		{testDobby, app, testDobby}, {testDobby + "/", app, testDobby}, {"HTTPS://Dobby.Example.ORG:443", app, testDobby},
		{"https://dobby.example.org:8443", app, "https://dobby.example.org:8443"}, {testDobby, "http://localhost:8090", testDobby},
		{"http://localhost:3100", "http://localhost:8090", "http://localhost:3100"}, {"http://127.0.0.1:3100/", "http://localhost:8090", "http://127.0.0.1:3100"},
		// http is only for this computer, and not from a dashboard elsewhere.
		{"http://dobby.example.org", app, ""}, {"http://dobby.example.org", "http://localhost:8090", ""}, {"http://localhost:3100", app, ""},
		{"http://localhost.example.org", "http://localhost:8090", ""},
		// An origin has nothing after the host, and nothing before it.
		{testDobby + "/page", app, ""}, {testDobby + "//", app, ""}, {testDobby + "?a=b", app, ""}, {testDobby + "/?", app, ""}, {testDobby + "#a", app, ""},
		{"https://user@dobby.example.org", app, ""}, {"dobby.example.org", app, ""}, {"//dobby.example.org", app, ""}, {"javascript:alert(1)", app, ""}, {"https://", app, ""},
		{"https://dobby.example.org:0", app, ""}, {"https://dobby.example.org:99999", app, ""},
		// Nor anything that a Content-Security-Policy would read as more than a host.
		{"https://*.example.org", app, ""}, {"https://dobby.example.org;script-src", app, ""}, {"https://dobby.example.org *", app, ""}, {"https://a,b.example.org", app, ""},
		{app, app, ""}, {"https://OFFICERS.example.org:443/", app, ""},
	} {
		d, err := NewDobbyPage(c.address, c.app, key)
		got := ""
		if d != nil {
			got = d.Origin
		}
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%q from %s: %q, %v; want %q", c.address, c.app, got, err, c.want)
		}
	}
}

func TestDobbySameSite(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		dobby, app string
		want       bool
	}{
		{testDobby, "https://officers.example.org", true}, {testDobby, "https://example.org", true}, {testDobby, "https://OFFICERS.Example.ORG:8443", true},
		{"https://dobby.bots.example.org", "https://officers.example.org", true},
		{testDobby, "https://officers.example.com", false}, {testDobby, "https://officers.badexample.org", false},
		{testDobby, "https://officers.example.org.", true}, {testDobby, "https://officers.example.net", false},
		{"https://dobby.club.co.uk", "https://officers.club.co.uk", true},
		// Known and accepted: two sites under one public suffix get no warning.
		{"https://dobby.one.co.uk", "https://officers.two.co.uk", true},
		{"http://localhost:3100", "http://localhost:8090", true}, {"http://127.0.0.1:3100", "http://127.0.0.1:8090", true}, {"http://127.0.0.1:3100", "http://localhost:8090", false},
		// The last two numbers of an address are no domain.
		{"https://10.0.0.1", "https://10.1.0.1", false}, {"https://10.0.0.1", "https://10.0.0.1:8443", true},
	} {
		d, err := NewDobbyPage(c.dobby, c.app, []byte("a key"))
		if err != nil {
			t.Fatal(err)
		}
		if got := d.SameSite(c.app); got != c.want {
			t.Errorf("%s in %s: %v", c.dobby, c.app, got)
		}
	}
}
