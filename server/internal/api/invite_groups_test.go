package api

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/accesssync"
	"officerdashboard/internal/accesssync/accessfake"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// groupEnv is an install where group invites work: Access verification, a sealing key, Discord.
type groupEnv struct {
	*testEnv
	signer *accessSigner
	log    *lockedBuffer
	fake   *accessfake.Fake // with groupSync
	svc    *accesssync.Service
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newGroupEnv(t *testing.T, mutate ...func(*Config)) *groupEnv {
	t.Helper()
	g := &groupEnv{signer: newAccessSigner(t), log: &lockedBuffer{}}
	// The code Discord sends back is the Discord ID that signs in.
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer"}`, r.PostForm.Get("code"))
	})
	mux.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"id":%q,"username":"someone"}`, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	})
	d := httptest.NewServer(mux)
	t.Cleanup(d.Close)
	base := func(c *Config) {
		cl := auth.NewDiscord("cid", "secret", "http://localhost:8090/auth/callback")
		cl.TokenURL, cl.ProfileURL = d.URL+"/token", d.URL+"/me"
		c.Discord, c.Access, c.SealingKey = cl, g.signer.verifier, connKey
		c.Log = slog.New(slog.NewTextHandler(g.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	g.testEnv = newEnv(t, append([]func(*Config){base}, mutate...)...)
	g.h = AccessLog(g.srv.Handler(), g.cfg.Log)
	return g
}

// groupSync adds a started Access sync over the fake Cloudflare.
func newGroupSyncEnv(t *testing.T) *groupEnv {
	t.Helper()
	const token = "test-token"
	fake := accessfake.New(apiSyncAccount, apiSyncGroup, token)
	t.Cleanup(fake.Close)
	var svc *accesssync.Service
	g := newGroupEnv(t, func(c *Config) {
		svc = accesssync.New(accesssync.Config{Token: token, AccountID: apiSyncAccount, GroupID: apiSyncGroup}, c.DB, c.Log, nil)
		svc.Client.BaseURL = fake.URL
		c.AccessSync = svc
	})
	svc.Now = g.cfg.Now
	g.fake, g.svc = fake, svc
	g.mustOK(g.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "owner@example.org"}, g.boss()))
	g.pass()
	g.approve()
	if got := g.fake.Emails(); len(got) != 1 {
		t.Fatalf("setup: the sync did not start: %v", got)
	}
	return g
}

func (g *groupEnv) pass() { g.t.Helper(); _ = g.svc.RunPass(context.Background()) }

// approve approves whatever is held, and runs the pass.
func (g *groupEnv) approve() {
	g.t.Helper()
	fp := g.mustOK(g.get("/api/admin/access-sync", g.boss())).str("held", "fingerprint")
	g.mustOK(g.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": fp}, g.boss()))
	g.pass()
}

// via is an officer whose browser went through Cloudflare Access.
func (g *groupEnv) via(id string) actor {
	return through(g.as(id), g.signer.person(id+"@access.example"))
}
func (g *groupEnv) boss() actor { return through(g.owner(), g.signer.person("owner@example.org")) }

func person(name, email string) map[string]any { return map[string]any{"name": name, "email": email} }

func several(prefix string, n int) []map[string]any {
	out := []map[string]any{}
	for i := range n {
		out = append(out, person(fmt.Sprintf("%s %d", prefix, i), fmt.Sprintf("%s%d@example.edu", strings.ToLower(prefix), i)))
	}
	return out
}

func groupBody(people []map[string]any, kv ...any) map[string]any {
	return with(map[string]any{"people": people, "subteamIds": []string{"team-events"}, "expiresInDays": 7}, kv...)
}

// invite makes a group and returns its id and its link's token.
func (g *groupEnv) invite(people ...map[string]any) (id, token string) {
	g.t.Helper()
	r := g.mustOK(g.post("/api/invite-groups", groupBody(people), g.boss()))
	return r.str("group", "id"), tokenOf(g.t, r.str("link"))
}

func tokenOf(t testing.TB, link string) string {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil || u.Path != "/join" || len(u.Query().Get("invite")) < 43 {
		t.Fatalf("link = %q", link)
	}
	return u.Query().Get("invite")
}

// joinWith opens the link and signs in to Discord as discordID. headers are what the callback
// itself carries: its verified email counts, not the one the sign-in started with.
func (g *groupEnv) joinWith(token, discordID string, headers map[string]string) reply {
	g.t.Helper()
	r := g.get("/auth/login?group="+token, actor{headers: map[string]string{"Cf-Access-Jwt-Assertion": g.signer.person("start@example.edu")}})
	loc, _ := url.Parse(r.Header.Get("Location"))
	if r.Status != 302 || loc.Query().Get("state") == "" {
		g.t.Fatalf("login: %d %s", r.Status, r.Raw)
	}
	return g.get("/auth/callback?code="+discordID+"&state="+loc.Query().Get("state"), actor{cookies: setCookies(r), headers: headers})
}

func (g *groupEnv) join(token, discordID, email string) reply {
	g.t.Helper()
	return g.joinWith(token, discordID, map[string]string{"Cf-Access-Jwt-Assertion": g.signer.person(email)})
}

func wantRedirect(t *testing.T, label string, r reply, want string) {
	t.Helper()
	if r.Status != 302 || r.Header.Get("Location") != want {
		t.Errorf("%s: %d to %q, want %q", label, r.Status, r.Header.Get("Location"), want)
	}
}

func skippedReasons(r reply) map[string]string {
	out := map[string]string{}
	for i := range r.list("skipped") {
		out[r.str("skipped", i, "email")] = r.str("skipped", i, "reason")
	}
	return out
}

const (
	newDiscord1 = "200000000000000001"
	newDiscord2 = "200000000000000002"
)

func TestInviteGroupFromLinkToOfficer(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	id, token := g.invite(person("Alex Chen", "Alex@Example.edu "), person("Blair Ortiz", "blair@example.edu"))

	pre := g.mustOK(g.get("/api/join?token="+token, actor{headers: map[string]string{"Cf-Access-Jwt-Assertion": g.signer.person("alex@example.edu")}}))
	if pre.at("valid") != true || pre.str("email") != "alex@example.edu" {
		t.Fatalf("preview: %s", pre.Raw)
	}
	r := g.join(token, newDiscord1, "alex@example.edu")
	wantRedirect(t, "join", r, "/onboarding")
	session := cookieNamed(setCookies(r), g.srv.sessionCookieName())
	if session == nil {
		t.Fatal("no session")
	}
	joined := actor{cookie: session, headers: map[string]string{"Cf-Access-Jwt-Assertion": g.signer.person("alex@example.edu")}}
	me := g.mustOK(g.get("/api/me", joined))
	if me.str("user", "name") != "Alex Chen" || me.at("onboarding") == nil {
		t.Fatalf("me: %s", me.Raw)
	}
	expectStatus(t, "the setup gate", g.get("/api/officers", joined), 403)
	uid := me.str("user", "id")
	if got := g.scalar(`SELECT access_email||' '||school_email||' '||role||' '||is_owner FROM users WHERE id=?`, uid); got != "alex@example.edu alex@example.edu officer 0" {
		t.Errorf("account = %v", got)
	}
	if got := g.scalar(`SELECT group_concat(subteam_id) FROM invite_subteams s JOIN invites i ON i.id=s.invite_id WHERE i.user_id=? AND i.accepted_at IS NOT NULL AND i.invited_by='user-leadership'`, uid); got != "team-events" {
		t.Errorf("teams = %v", got)
	}

	list := g.mustOK(g.get("/api/invite-groups", g.boss()))
	if list.at("available") != true || len(list.list("groups")) != 1 || strings.Contains(string(list.Raw), token) {
		t.Fatalf("list: %s", list.Raw)
	}
	people := list.at("groups", 0, "people").([]any)
	if first := people[0].(map[string]any); first["userId"] != uid || first["joinedAt"] == nil || first["email"] != nil || first["name"] != "Alex Chen" {
		t.Errorf("joined row: %v", first)
	}
	if second := people[1].(map[string]any); second["email"] != "blair@example.edu" || second["joinedAt"] != nil {
		t.Errorf("waiting row: %v", second)
	}
	if n := g.scalar(`SELECT count(*) FROM audit_log WHERE action='invite_group.joined' AND actor_user_id=? AND entity_id=?`, uid, id); n != int64(1) {
		t.Errorf("joining audited %v times", n)
	}
	// Opening the link again, signed in and mid-setup, works.
	expectStatus(t, "preview after joining", g.get("/api/join?token="+token, joined), 200)
	// Signing in again is an ordinary sign-in.
	wantRedirect(t, "again", g.join(token, newDiscord1, "alex@example.edu"), "/onboarding")
	if n := g.scalar(`SELECT count(*) FROM invite_group_people WHERE joined_at IS NULL`); n != int64(1) {
		t.Errorf("%v people wait, want 1", n)
	}
}

func TestInviteGroupTokenIsKeptOutOfEverything(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	id, token := g.invite(person("Alex Chen", "alex@example.edu"))
	link := g.mustOK(g.get("/api/invite-groups/"+id+"/link", g.boss()))
	if tokenOf(t, link.str("link")) != token {
		t.Fatalf("the link shown again differs: %s", link.Raw)
	}
	if got := g.scalar(`SELECT sealed_token FROM invite_groups`).(string); got == "" || strings.Contains(got, token) {
		t.Fatalf("stored token: %q", got)
	}
	if g.scalar(`SELECT token_hash FROM invite_groups`) != auth.SHA256Hex(token) {
		t.Error("not stored by its hash")
	}
	g.join(token, newDiscord1, "nobody@example.edu")
	g.join(token, newDiscord1, "alex@example.edu")
	for _, path := range []string{"/api/invite-groups", "/api/search?q=" + token[:12], "/api/admin/audit", "/api/invites"} {
		if r := g.get(path, g.boss()); strings.Contains(string(r.Raw), token) {
			t.Errorf("%s has the token", path)
		}
	}
	if n := g.scalar(`SELECT count(*) FROM audit_log WHERE instr(coalesce(after_json,'')||coalesce(before_json,''),?)>0`, token); n != int64(0) {
		t.Errorf("%v audit entries have the token", n)
	}
	if strings.Contains(g.log.String(), token) {
		t.Error("the log has the token")
	}
	g.mustOK(g.do("DELETE", "/api/invite-groups/"+id, nil, g.boss()))
	if g.scalar(`SELECT sealed_token IS NULL FROM invite_groups`) != int64(1) {
		t.Error("the token outlived the group")
	}
	expectStatus(t, "link of an ended group", g.get("/api/invite-groups/"+id+"/link", g.boss()), 409)
}

func TestInviteGroupSkipsAndSaysWhy(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	boss := g.boss()
	for id, email := range map[string]string{"user-ava": "ava@example.edu", "user-riley": "riley@example.edu", "user-marcus": "marcus@example.edu"} {
		g.mustOK(g.do("PATCH", "/api/admin/users/"+id, map[string]any{"schoolEmail": email}, boss))
	}
	g.exec(`UPDATE users SET personal_email='ava.home@example.com' WHERE id='user-ava'`)
	g.exec(`UPDATE users SET active=0 WHERE id IN ('user-riley','user-marcus')`)
	g.mustOK(g.post("/api/invites", map[string]any{"name": "Sam Lee", "discordId": newDiscord1, "subteamIds": []string{"team-events"}, "schoolEmail": "sam@example.edu"}, boss))
	g.invite(person("Other Group", "other@example.edu"))

	r := g.mustOK(g.post("/api/invite-groups", groupBody([]map[string]any{
		person("New", "new@example.edu"), person("New Again", "NEW@example.edu"), person("Ava", "ava@example.edu"), person("Ava Home", "ava.home@example.com"),
		person("Riley", "riley@example.edu"), person("Sam", "sam@example.edu"), person("Other", "other@example.edu"),
	}), boss))
	if n := len(r.at("group", "people").([]any)); n != 1 {
		t.Fatalf("%d people added: %s", n, r.Raw)
	}
	got := map[string]string{}
	for i := range r.list("skipped") {
		got[r.str("skipped", i, "name")] = r.str("skipped", i, "reason")
	}
	want := map[string]string{"New Again": "repeated", "Ava": "officer", "Ava Home": "officer", "Riley": "account_off", "Sam": "invited", "Other": "in_group"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("skipped = %v\nwant %v", got, want)
	}
	// Adding someone of the same group says so.
	add := g.mustOK(g.post("/api/invite-groups/"+r.str("group", "id")+"/people", map[string]any{"people": []map[string]any{person("New", "new@example.edu")}}, boss))
	if skippedReasons(add)["new@example.edu"] != "in_this_group" || add.at("access") != nil {
		t.Errorf("adding again: %s", add.Raw)
	}
	// With nobody left, no group is made.
	none := g.mustOK(g.post("/api/invite-groups", groupBody([]map[string]any{person("Ava", "ava@example.edu")}), boss))
	if none.at("group") != nil || none.at("link") != nil || len(none.list("skipped")) != 1 {
		t.Errorf("all skipped: %s", none.Raw)
	}
	if n := g.scalar(`SELECT count(*) FROM invite_groups`); n != int64(2) {
		t.Errorf("%v groups, want 2", n)
	}
}

func TestInviteGroupInput(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	boss := g.boss()
	one := []map[string]any{person("Alex", "alex@example.edu")}
	at := func(d time.Duration) string { return testNow.Add(d).Format(time.RFC3339) }
	for label, c := range map[string]struct {
		body  map[string]any
		field string
	}{
		"nobody":            {groupBody([]map[string]any{}), "people"},
		"51 people":         {groupBody(several("P", 51)), "people"},
		"no name":           {groupBody([]map[string]any{person("Alex", "alex@example.edu"), person(" ", "b@example.edu")}), "people.1.name"},
		"no email":          {groupBody([]map[string]any{person("Alex", "")}), "people.0.email"},
		"not an email":      {groupBody([]map[string]any{person("Alex", "alex")}), "people.0.email"},
		"no team":           {groupBody(one, "subteamIds", []string{}), "subteamIds"},
		"unknown team":      {groupBody(one, "subteamIds", []string{"team-none"}), "subteamIds"},
		"two days":          {groupBody(one, "expiresInDays", 2), "expiresInDays"},
		"both expiries":     {groupBody(one, "expiresAt", at(time.Hour)), "expiresAt"},
		"in the past":       {map[string]any{"people": one, "subteamIds": []string{"team-events"}, "expiresAt": at(0)}, "expiresAt"},
		"more than 30 days": {map[string]any{"people": one, "subteamIds": []string{"team-events"}, "expiresAt": at(30*24*time.Hour + time.Second)}, "expiresAt"},
	} {
		r := g.post("/api/invite-groups", c.body, boss)
		if r.Status != 400 || r.at("error", "details", "fieldErrors", c.field) == nil {
			t.Errorf("%s: %d %s", label, r.Status, r.Raw)
		}
	}
	if n := g.scalar(`SELECT count(*) FROM invite_groups`); n != int64(0) {
		t.Fatalf("%v groups made", n)
	}
	r := g.mustOK(g.post("/api/invite-groups", map[string]any{"people": several("Full", 50), "subteamIds": []string{"team-events", "team-build"}, "expiresAt": at(30 * 24 * time.Hour)}, boss))
	id := r.str("group", "id")
	expectStatus(t, "a 51st person", g.post("/api/invite-groups/"+id+"/people", map[string]any{"people": one}, boss), 409)
}

func TestInviteGroupChangesKeepTheLink(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	boss := g.boss()
	id, token := g.invite(person("Alxe", "alxe@example.edu"), person("Blair", "blair@example.edu"))
	path := "/api/invite-groups/" + id
	pid := func(i int) string {
		return g.mustOK(g.get("/api/invite-groups", boss)).str("groups", 0, "people", i, "id")
	}
	g.mustOK(g.do("PATCH", path+"/people/"+pid(0), map[string]any{"name": "Alex", "email": "alex@example.edu"}, boss))
	if r := g.do("PATCH", path+"/people/"+pid(0), map[string]any{"email": "blair@example.edu"}, boss); r.Status != 400 || r.at("error", "details", "fieldErrors", "email") == nil {
		t.Errorf("taken email: %d %s", r.Status, r.Raw)
	}
	g.mustOK(g.do("DELETE", path+"/people/"+pid(1), nil, boss))
	g.mustOK(g.post(path+"/people", map[string]any{"people": []map[string]any{person("Casey", "casey@example.edu")}}, boss))
	r := g.mustOK(g.do("PATCH", path, map[string]any{"expiresInDays": 30}, boss))
	if r.str("group", "expiresAt") != isoMs(testNow.Add(30*24*time.Hour).UnixMilli()) {
		t.Errorf("expiry: %s", r.Raw)
	}
	if again := g.mustOK(g.get(path+"/link", boss)); tokenOf(t, again.str("link")) != token {
		t.Error("the link changed")
	}
	wantRedirect(t, "the old spelling", g.join(token, newDiscord1, "alxe@example.edu"), "/join?error=unavailable")
	wantRedirect(t, "someone removed", g.join(token, newDiscord1, "blair@example.edu"), "/join?error=unavailable")
	wantRedirect(t, "fixed", g.join(token, newDiscord1, "alex@example.edu"), "/onboarding")
	wantRedirect(t, "added later", g.join(token, newDiscord2, "casey@example.edu"), "/onboarding")
	expectStatus(t, "editing someone who joined", g.do("PATCH", path+"/people/"+pid(0), map[string]any{"name": "X"}, boss), 409)
	expectStatus(t, "removing someone who joined", g.do("DELETE", path+"/people/"+pid(0), nil, boss), 409)
	expectStatus(t, "an unknown person", g.do("DELETE", path+"/people/none", nil, boss), 404)
	expectStatus(t, "an unknown group", g.do("DELETE", "/api/invite-groups/none", nil, boss), 404)
	for _, action := range []string{"created", "person_updated", "person_removed", "people_added", "expiry_changed"} {
		if n := g.scalar(`SELECT count(*) FROM audit_log WHERE action=? AND entity_type='invite_group' AND entity_id=? AND actor_user_id='user-leadership'`, "invite_group."+action, id); n != int64(1) {
			t.Errorf("%s audited %v times", action, n)
		}
	}
}

func TestInviteGroupEnds(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"expired", "turned_off"} {
		g := newGroupEnv(t)
		id, token := g.invite(person("Alex", "alex@example.edu"), person("Blair", "blair@example.edu"))
		wantRedirect(t, "join", g.join(token, newDiscord1, "alex@example.edu"), "/onboarding")
		if how == "expired" {
			g.clock = g.clock.Add(7*24*time.Hour - time.Second)
			g.srv.EndInviteGroups(context.Background())
			if n := g.scalar(`SELECT count(*) FROM invite_groups WHERE ended_at IS NULL`); n != int64(1) {
				t.Fatal("ended too early")
			}
			g.clock = g.clock.Add(time.Second)
			// The link stops at its time, also before the job runs.
			if groupPersonValid(g, token, "blair@example.edu") {
				t.Error("the link works past its time")
			}
			expectStatus(t, "adding past its time", g.post("/api/invite-groups/"+id+"/people", map[string]any{"people": []map[string]any{person("C", "c@example.edu")}}, g.ownerNow()), 409)
			g.srv.EndInviteGroups(context.Background())
			g.srv.EndInviteGroups(context.Background()) // once is enough
		} else {
			g.mustOK(g.do("DELETE", "/api/invite-groups/"+id, nil, g.boss()))
			expectStatus(t, "turning it off again", g.do("DELETE", "/api/invite-groups/"+id, nil, g.boss()), 409)
			wantRedirect(t, "the link", g.join(token, newDiscord2, "blair@example.edu"), "/join?error=unavailable")
		}
		list := g.mustOK(g.get("/api/invite-groups", g.ownerNow()))
		if list.str("groups", 0, "status") != how || list.num("groups", 0, "neverJoined") != 1 || len(list.at("groups", 0, "people").([]any)) != 1 {
			t.Errorf("%s: %s", how, list.Raw)
		}
		if n := g.scalar(`SELECT count(*) FROM users WHERE discord_id=? AND active=1 AND access_email='alex@example.edu'`, newDiscord1); n != int64(1) {
			t.Errorf("%s: the officer who joined changed", how)
		}
		if n := g.scalar(`SELECT count(*) FROM audit_log WHERE action=? AND json_extract(after_json,'$.joined')=1 AND json_extract(after_json,'$.removed')=1 AND json_array_length(after_json,'$.personIds')=1`, "invite_group."+how); n != int64(1) {
			t.Errorf("%s audited %v times", how, n)
		}
		g.clock = g.clock.Add(inviteGroupShown + time.Second)
		if list := g.mustOK(g.get("/api/invite-groups", g.ownerNow())); len(list.list("groups")) != 0 {
			t.Errorf("%s: still listed a week later", how)
		}
	}
}

// ownerNow is the owner with an assertion that is valid at the test's moved clock.
func (g *groupEnv) ownerNow() actor { return through(g.owner(), g.personNow("owner@example.org")) }
func (g *groupEnv) personNow(email string) string {
	now := g.clock.Unix()
	return g.signer.sign(captureAud, map[string]any{"email": email, "sub": "0d7a5d6e-6a0c-4f0e-9d0a-000000000001", "exp": now + 3600, "iat": now - 10, "nbf": now - 10})
}

func groupPersonValid(g *groupEnv, token, email string) bool {
	return g.mustOK(g.get("/api/join?token="+token, actor{headers: map[string]string{"Cf-Access-Jwt-Assertion": g.personNow(email)}})).at("valid") == true
}

func TestInviteGroupJoinNeedsTheVerifiedEmail(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	g.signer.verifier.mode = "report" // refused assertions go on, without an email
	_, token := g.invite(person("Alex", "alex@example.edu"))
	claimed := map[string]string{"Cf-Access-Authenticated-User-Email": "alex@example.edu", "X-Forwarded-Email": "alex@example.edu"}
	good := g.signer.person("alex@example.edu")
	parts := strings.Split(good, ".")
	expired := g.signer.sign(captureAud, map[string]any{"email": "alex@example.edu", "sub": "x", "exp": testNow.Unix() - 3600})
	for label, h := range map[string]map[string]string{
		"no assertion, only claims": claimed,
		"a changed signature":       merged(claimed, parts[0]+"."+parts[1]+"."+strings.Repeat("A", len(parts[2]))),
		"an expired assertion":      merged(claimed, expired),
		"another application":       merged(claimed, g.signer.sign(captureSvcAud, map[string]any{"email": "alex@example.edu", "sub": "x"})),
		"a service token":           merged(claimed, g.signer.sign(captureAud, map[string]any{"email": "alex@example.edu", "common_name": "bot"})),
		"another person":            merged(claimed, g.signer.person("mallory@example.edu")),
	} {
		wantRedirect(t, label, g.joinWith(token, newDiscord1, h), "/join?error=unavailable")
	}
	// The email may not come in as a parameter either.
	r := g.get("/api/join?token="+token+"&email=alex@example.edu", actor{headers: claimed})
	if r.at("valid") != false || r.at("email") != nil {
		t.Errorf("preview trusts a parameter: %s", r.Raw)
	}
	if n := g.scalar(`SELECT count(*) FROM users WHERE discord_id=?`, newDiscord1); n != int64(0) {
		t.Fatal("an unverified email joined")
	}
	// In report mode an assertion that did verify counts.
	wantRedirect(t, "verified", g.join(token, newDiscord1, "alex@example.edu"), "/onboarding")
}

func merged(h map[string]string, assertion string) map[string]string {
	out := map[string]string{"Cf-Access-Jwt-Assertion": assertion}
	for k, v := range h {
		out[k] = v
	}
	return out
}

func TestInviteGroupRefusalsLookTheSame(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	_, open := g.invite(person("Alex", "alex@example.edu"))
	offID, off := g.invite(person("Blair", "blair@example.edu"))
	g.mustOK(g.do("DELETE", "/api/invite-groups/"+offID, nil, g.boss()))
	who := actor{headers: map[string]string{"Cf-Access-Jwt-Assertion": g.signer.person("blair@example.edu")}}
	want := `{"email":"blair@example.edu","valid":false}`
	for label, token := range map[string]string{"unlisted": open, "turned off": off, "wrong": auth.RandomToken(32)} {
		if r := g.mustOK(g.get("/api/join?token="+token, who)); strings.TrimSpace(string(r.Raw)) != want {
			t.Errorf("%s: %s", label, r.Raw)
		}
		wantRedirect(t, label, g.join(token, newDiscord1, "blair@example.edu"), "/join?error=unavailable")
	}
	expectStatus(t, "no token", g.get("/api/join", who), 400)
}

func TestInviteGroupOneEmailJoinsOnce(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	_, token := g.invite(person("Alex", "alex@example.edu"))
	var wg sync.WaitGroup
	got := make([]string, 8)
	for i := range got {
		wg.Go(func() {
			got[i] = g.join(token, fmt.Sprintf("20000000000000001%d", i), "alex@example.edu").Header.Get("Location")
		})
	}
	wg.Wait()
	in := 0
	for _, loc := range got {
		if loc == "/onboarding" {
			in++
		} else if loc != "/join?error=unavailable" {
			t.Errorf("redirected to %q", loc)
		}
	}
	if in != 1 || g.scalar(`SELECT count(*) FROM users WHERE access_email='alex@example.edu'`) != int64(1) {
		t.Fatalf("%d joined with one email", in)
	}
}

func TestInviteGroupDiscordAccounts(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	boss := g.boss()
	_, token := g.invite(person("Alex", "alex@example.edu"))
	waiting := func(label string) {
		t.Helper()
		if n := g.scalar(`SELECT count(*) FROM invite_group_people WHERE joined_at IS NULL`); n != int64(1) {
			t.Errorf("%s used up a place", label)
		}
	}
	wantRedirect(t, "an officer", g.join(token, "100000000000000004", "alex@example.edu"), "/")
	waiting("an officer")
	g.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
	wantRedirect(t, "an account that is off", g.join(token, "100000000000000006", "alex@example.edu"), "/login?error=inactive")
	waiting("an account that is off")
	inv := g.mustOK(g.post("/api/invites", map[string]any{"name": "Sam", "discordId": newDiscord1, "subteamIds": []string{"team-build"}, "schoolEmail": "sam@example.edu"}, boss))
	wantRedirect(t, "their own invite", g.join(token, newDiscord1, "alex@example.edu"), "/join?error=own_invite")
	waiting("someone with their own invite")
	if n := g.scalar(`SELECT count(*) FROM invites WHERE id=? AND accepted_at IS NULL`, inv.str("invite", "id")); n != int64(1) {
		t.Error("their own invite changed")
	}
	// Someone who isn't on the list isn't told about the invite.
	wantRedirect(t, "unlisted with an invite", g.join(token, newDiscord1, "nobody@example.edu"), "/join?error=unavailable")
	g.exec(`UPDATE invites SET expires_at=1 WHERE id=?`, inv.str("invite", "id"))
	wantRedirect(t, "their own invite, expired", g.join(token, newDiscord1, "alex@example.edu"), "/onboarding")
	if got := g.scalar(`SELECT access_email FROM users WHERE discord_id=?`, newDiscord1); got != "alex@example.edu" {
		t.Errorf("joined with %v", got)
	}
}

func TestInviteGroupTeamRule(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	// Priya can invite, and hold nothing else.
	g.exec(`INSERT INTO subteams(id,name) VALUES('team-inviters','Inviters'),('team-stage','Stage')`)
	g.grant("team-inviters", "invite_officers")
	g.exec(`INSERT INTO officer_subteams(user_id,subteam_id) VALUES('user-priya','team-inviters')`)
	priya := g.via("user-priya")
	alex := []map[string]any{person("Alex", "alex@example.edu")}
	expectStatus(t, "a team with more permissions", g.post("/api/invite-groups", groupBody(alex, "subteamIds", []string{"team-coordination"}), priya), 403)
	r := g.mustOK(g.post("/api/invite-groups", groupBody(alex, "subteamIds", []string{"team-stage"}), priya))
	path, token := "/api/invite-groups/"+r.str("group", "id"), tokenOf(t, r.str("link"))
	pid := r.str("group", "people", 0, "id")

	// The team gains a permission Priya lacks: Priya can take away, not add.
	g.grant("team-stage", "edit_officers")
	expectStatus(t, "adding", g.post(path+"/people", map[string]any{"people": []map[string]any{person("B", "b@example.edu")}}, priya), 403)
	expectStatus(t, "another email", g.do("PATCH", path+"/people/"+pid, map[string]any{"email": "b@example.edu"}, priya), 403)
	expectStatus(t, "a later end", g.do("PATCH", path, map[string]any{"expiresInDays": 30}, priya), 403)
	// As with a single invite, whoever was invited before still gets in, also once Priya left.
	g.exec(`DELETE FROM officer_subteams WHERE user_id='user-priya'`)
	g.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	wantRedirect(t, "join", g.join(token, newDiscord1, "alex@example.edu"), "/onboarding")

	// A deleted team: the usual move takes the group along, and it can't go without one.
	id2, token2 := g.invite(person("Casey", "casey@example.edu"))
	expectStatus(t, "deleting a team a group gives", g.do("DELETE", "/api/subteams/team-events", nil, g.boss()), 409)
	expectStatus(t, "moving it to another team", g.do("DELETE", "/api/subteams/team-events?reassignTo=team-build", nil, g.boss()), 204)
	if got := g.scalar(`SELECT group_concat(subteam_id) FROM invite_group_subteams WHERE group_id=?`, id2); got != "team-build" {
		t.Errorf("group's teams = %v", got)
	}
	g.exec(`DELETE FROM invite_group_subteams WHERE group_id=?`, id2)
	wantRedirect(t, "no team left", g.join(token2, newDiscord2, "casey@example.edu"), "/join?error=unavailable")
}

func (e *testEnv) grant(team, permission string) {
	e.t.Helper()
	e.exec(`INSERT OR IGNORE INTO team_permissions(subteam_id,permission) VALUES(?,?)`, team, permission)
}

func TestInviteGroupWhoMayUseIt(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	id, _ := g.invite(person("Alex", "alex@example.edu"))
	pid := g.scalar(`SELECT id FROM invite_group_people`).(string)
	path := "/api/invite-groups/" + id
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/invite-groups", nil}, {"POST", "/api/invite-groups", groupBody(several("X", 1))}, {"GET", path + "/link", nil},
		{"PATCH", path, map[string]any{"expiresInDays": 1}}, {"DELETE", path, nil}, {"POST", path + "/people", map[string]any{"people": several("X", 1)}},
		{"PATCH", path + "/people/" + pid, map[string]any{"name": "X"}}, {"DELETE", path + "/people/" + pid, nil},
	} {
		refused(t, c.method+" "+c.path, g.do(c.method, c.path, c.body, g.via("user-ava")), "invite_officers")
	}
	if n := g.scalar(`SELECT count(*) FROM invite_groups WHERE ended_at IS NULL`); n != int64(1) {
		t.Fatal("something changed")
	}
}

func TestInviteGroupUnavailable(t *testing.T) {
	t.Parallel()
	bare := newEnv(t)
	r := bare.mustOK(bare.get("/api/invite-groups", bare.owner()))
	if r.at("available") != false || fmt.Sprint(r.list("missing")) != "[verification sealing_key]" {
		t.Errorf("nothing set up: %s", r.Raw)
	}
	r = bare.post("/api/invite-groups", groupBody(several("X", 1)), bare.owner())
	if r.Status != 409 || r.str("error", "code") != "not_configured" {
		t.Errorf("create: %d %s", r.Status, r.Raw)
	}
	g := newGroupEnv(t)
	g.signer.verifier.mode = "report"
	r = g.mustOK(g.get("/api/invite-groups", g.owner()))
	if r.at("available") != false || fmt.Sprint(r.list("missing")) != "[verified_email]" {
		t.Errorf("an unverified request: %s", r.Raw)
	}
	expectStatus(t, "create without a verified email", g.post("/api/invite-groups", groupBody(several("X", 1)), g.owner()), 409)
}

func TestInviteGroupEmailsAreUnique(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	boss := g.boss()
	g.mustOK(g.do("PATCH", "/api/admin/users/user-ava", map[string]any{"schoolEmail": "ava@example.edu"}, boss))
	g.invite(person("Alex Chen", "alex@example.edu"))
	conflictNaming := func(label string, r reply) {
		t.Helper()
		if r.Status != 409 || !strings.Contains(string(r.Raw), "group invite") {
			t.Errorf("%s: %d %s", label, r.Status, r.Raw)
		}
	}
	single := map[string]any{"name": "Sam", "discordId": newDiscord1, "subteamIds": []string{"team-events"}}
	conflictNaming("a single invite", g.post("/api/invites", with(single, "schoolEmail", "alex@example.edu"), boss))
	conflictNaming("adding an officer", g.post("/api/admin/users", with(single, "schoolEmail", "alex@example.edu"), boss))
	conflictNaming("an officer's new email", g.do("PATCH", "/api/admin/users/user-ava", map[string]any{"schoolEmail": "alex@example.edu"}, boss))
	inv := g.mustOK(g.post("/api/invites", with(single, "schoolEmail", "sam@example.edu"), boss))
	conflictNaming("an invite's new email", g.do("PATCH", "/api/invites/"+inv.str("invite", "id"), map[string]any{"schoolEmail": "alex@example.edu"}, boss))

	// Signing in with it as somebody else is a conflict to settle, never a capture.
	g.mustOK(g.get("/api/me", through(g.officer(), g.signer.person("alex@example.edu"))))
	if got := accessEmailOf(g.testEnv, "user-priya"); got != nil {
		t.Errorf("captured %v", got)
	}
	users := g.mustOK(g.get("/api/officers", boss))
	if !strings.Contains(string(users.Raw), `"heldBy":"group"`) {
		t.Errorf("the conflict isn't shown: %s", users.Raw)
	}
	// The schema refuses it as well, both ways.
	for _, q := range []string{
		`UPDATE users SET access_email='alex@example.edu',school_email='alex@example.edu' WHERE id='user-ava'`,
		`UPDATE invites SET access_email='alex@example.edu',school_email='alex@example.edu' WHERE discord_id='` + newDiscord1 + `'`,
		`UPDATE invite_group_people SET email='ava@example.edu'`,
		`UPDATE invite_group_people SET email='sam@example.edu'`,
	} {
		err := g.db.Write(context.Background(), func(w *store.Queries) error { return w.Exec(context.Background(), q) })
		if err == nil || !strings.Contains(err.Error(), "access email belongs") {
			t.Errorf("%s: %v", q, err)
		}
	}
}

func TestInviteGroupThroughTheAccessSync(t *testing.T) {
	t.Parallel()
	g := newGroupSyncEnv(t)
	// Ten at once is what a pass adds on its own.
	r := g.mustOK(g.post("/api/invite-groups", groupBody(several("Ten", 10)), g.boss()))
	if r.str("access") != "adding" {
		t.Fatalf("ten: %s", r.Raw)
	}
	g.pass()
	if n := len(g.fake.Emails()); n != 11 {
		t.Fatalf("%d emails in the group, want 11", n)
	}
	// More than ten, by someone who may approve: exactly these are approved.
	path, token := "/api/invite-groups/"+r.str("group", "id"), tokenOf(t, r.str("link"))
	r = g.mustOK(g.post(path+"/people", map[string]any{"people": several("More", 12)}, g.boss()))
	if r.str("access") != "approved" {
		t.Fatalf("twelve more: %s", r.Raw)
	}
	g.pass()
	if n := len(g.fake.Emails()); n != 23 {
		t.Fatalf("%d emails, want 23", n)
	}
	if n := g.scalar(`SELECT count(*) FROM audit_log WHERE action='access.approved' AND actor_user_id='user-leadership' AND json_extract(after_json,'$.inviteGroupId')=? AND json_array_length(after_json,'$.groupAdds')=12 AND json_array_length(after_json,'$.adds')=0`, r.str("group", "id")); n != int64(1) {
		t.Errorf("the approval is audited %v times", n)
	}
	grants := g.mustOK(g.get("/api/admin/access-sync", g.boss()))
	if len(grants.list("inviteGrants")) != 22 || grants.str("inviteGrants", 0, "groupId") != r.str("group", "id") {
		t.Errorf("grants: %s", grants.Raw)
	}

	// Joining keeps the email in the group and makes it an account's.
	wantRedirect(t, "join", g.join(token, newDiscord1, "ten0@example.edu"), "/onboarding")
	g.pass()
	if n := len(g.fake.Emails()); n != 23 {
		t.Errorf("%d emails after one joined", n)
	}
	if got := g.scalar(`SELECT source FROM access_sync_members WHERE email='ten0@example.edu'`); got != "account" {
		t.Errorf("source = %v", got)
	}
	// Turning the link off takes everyone else out, and only them.
	g.mustOK(g.do("DELETE", path, nil, g.boss()))
	g.pass()
	if got := strings.Join(g.fake.Emails(), " "); got != "owner@example.org ten0@example.edu" {
		t.Errorf("left in the group: %s", got)
	}
}

func TestInviteGroupExpiryLeavesTheAccessGroup(t *testing.T) {
	t.Parallel()
	g := newGroupSyncEnv(t)
	g.mustOK(g.post("/api/invite-groups", groupBody(several("P", 3), "expiresInDays", 1), g.boss()))
	g.pass()
	g.clock = g.clock.Add(24 * time.Hour)
	g.srv.EndInviteGroups(context.Background())
	g.pass()
	if got := g.fake.Emails(); len(got) != 1 {
		t.Errorf("left in the group: %v", got)
	}
}

// Only this group's additions, held only for their number, are approved for the caller.
func TestInviteGroupApprovesNothingElse(t *testing.T) {
	t.Parallel()
	many := groupBody(several("Many", 11))
	stays := func(label string, g *groupEnv, who actor, want string) {
		t.Helper()
		r := g.mustOK(g.post("/api/invite-groups", many, who))
		if r.str("access") != want {
			t.Errorf("%s: access %q, want %q", label, r.str("access"), want)
		}
		if g.scalar(`SELECT approved_fingerprint IS NULL FROM access_sync_state`) != int64(1) {
			t.Errorf("%s: approved", label)
		}
		g.pass()
		// Only the people of the group wait: a single invite or a removal next to them goes on.
		if got := strings.Join(g.fake.Emails(), " "); strings.Contains(got, "many") {
			t.Errorf("%s: people of the group were added: %s", label, got)
		}
	}

	g := newGroupSyncEnv(t)
	g.exec(`INSERT INTO subteams(id,name) VALUES('team-inviters','Inviters')`)
	g.grant("team-inviters", "invite_officers")
	g.exec(`INSERT INTO officer_subteams(user_id,subteam_id) VALUES('user-priya','team-inviters')`)
	g.mustOK(g.get("/api/invite-groups", g.via("user-priya"))) // records the email Priya signs in with
	g.pass()
	stays("no Approve sign-in changes", g, g.via("user-priya"), "held")
	// Each person's row says it too, and an approver can still approve it by hand.
	list := g.mustOK(g.get("/api/invite-groups", g.boss()))
	if list.str("groups", 0, "people", 0, "access", "state") != "held" {
		t.Errorf("row: %s", list.Raw)
	}
	g.approve()
	if n := len(g.fake.Emails()); n != 13 {
		t.Errorf("%d emails after the approval by hand", n)
	}

	g = newGroupSyncEnv(t)
	g.mustOK(g.post("/api/invites", map[string]any{"name": "Sam", "discordId": newDiscord1, "subteamIds": []string{"team-events"}, "schoolEmail": "sam@example.edu"}, g.boss()))
	stays("a single invite waits too", g, g.boss(), "held")

	g = newGroupSyncEnv(t)
	inv := g.mustOK(g.post("/api/invites", map[string]any{"name": "Sam", "discordId": newDiscord1, "subteamIds": []string{"team-events"}, "schoolEmail": "sam@example.edu"}, g.boss()))
	g.pass()
	g.mustOK(g.do("DELETE", "/api/invites/"+inv.str("invite", "id"), nil, g.boss()))
	stays("a removal waits too", g, g.boss(), "held")

	g = newGroupSyncEnv(t)
	g.fake.HandAdd(`{"email":{"email":"stranger@example.net"}}`)
	stays("the group changed by hand", g, g.boss(), "held")

	g = newGroupSyncEnv(t)
	g.mustOK(g.post("/api/admin/access-sync/pause", nil, g.boss()))
	stays("paused", g, g.boss(), "paused")

	g = newGroupSyncEnv(t)
	g.fake.Fail(accessfake.Failure{Op: "get", Status: 500, Times: 9})
	stays("Cloudflare is down", g, g.boss(), "unknown")
}

func TestInviteGroupRefusesAgents(t *testing.T) {
	t.Parallel()
	g := newEnv(t)
	_, tokens := connectAgent(t, g, "user-leadership", "Group agent")
	for tool := range toolNames(mcpRPC(g, tokens.str("access_token"), "tools/list", nil)) {
		if strings.Contains(tool, "invite_group") || strings.Contains(tool, "group_invite") {
			t.Errorf("a tool for groups: %s", tool)
		}
	}
	c := &Ctx{S: g.srv, Agent: "Group agent", W: httptest.NewRecorder(), R: httptest.NewRequest("GET", "/api/invite-groups/any/link", nil)}
	u, err := g.db.Read().UserByID(context.Background(), "user-leadership")
	if err != nil {
		t.Fatal(err)
	}
	c.User = u
	for name, fn := range map[string]func() error{"list": c.inviteGroupsList, "link": c.inviteGroupLink, "create": c.inviteGroupCreate, "add": c.inviteGroupAddPeople,
		"update": c.inviteGroupUpdate, "edit": c.inviteGroupPersonUpdate, "remove": c.inviteGroupPersonRemove, "end": c.inviteGroupEnd} {
		if ae, ok := fn().(*APIError); !ok || ae.Status != 403 {
			t.Errorf("%s as an agent: %v", name, ae)
		}
	}
}
