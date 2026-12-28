package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
)

const botStatusPath, botsPath = "/api/bot/status", "/api/settings/bots"

// alive is a whole status with every check fine.
const alive = `{"version":"1.0.0","startedAt":"2026-10-31T17:00:00Z","practiceMode":false,"checks":[{"name":"discord","ok":true}]}`

// token makes a service token as an owner.
func (e *testEnv) token(name string, scopes ...string) (id string, bot actor) {
	e.t.Helper()
	r := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": name, "scopes": scopes, "expiresInDays": nil}, e.owner()))
	return r.str("token", "id"), bearer(r.str("plaintext"))
}

// bot reads one bot from Settings > Bots.
func (e *testEnv) bot(name string) BotDTO {
	e.t.Helper()
	var out struct{ Bots []BotDTO }
	if err := json.Unmarshal(e.mustOK(e.get(botsPath, e.owner())).Raw, &out); err != nil {
		e.t.Fatal(err)
	}
	if len(out.Bots) != 2 {
		e.t.Fatalf("%d bots, want both, always", len(out.Bots))
	}
	return out.Bots[slices.IndexFunc(out.Bots, func(b BotDTO) bool { return b.Bot == name })]
}

func (e *testEnv) wantState(when, bot, want string) {
	e.t.Helper()
	if got := e.bot(bot).State; got != want {
		e.t.Errorf("%s: %s is %q, want %q", when, bot, got, want)
	}
}

func TestBotOf(t *testing.T) {
	t.Parallel()
	for scopes, want := range map[string]struct {
		bot   string
		mixed bool
	}{
		"":                                      {"", false},
		"dobby:read":                            {"dobby", false},
		"dobby:read dobby:write dobby:requests": {"dobby", false},
		"bot:launchpad-roles":                   {"public", false},
		"bot:launchpad-roles bot:other":         {"public", false},
		"ingest:luma agent:jobs":                {"", false},
		"dobby:read ingest:luma":                {"", true},
		"ingest:luma dobby:read":                {"", true},
		"dobby:read bot:launchpad-roles":        {"", true},
		"calendar:read bot:launchpad-roles":     {"", true},
	} {
		list := strings.Fields(scopes)
		if got := botOf(list); got != want.bot {
			t.Errorf("botOf(%q) = %q, want %q", scopes, got, want.bot)
		}
		if got := mixesBots(list); got != want.mixed {
			t.Errorf("mixesBots(%q) = %t", scopes, got)
		}
	}
}

func TestBotStatusAnswerAndPanel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.wantState("before the first call", "dobby", "never")
	if b := e.bot("dobby"); b.LastSeenAt != nil || b.Version != nil || b.Checks == nil || b.Keys == nil {
		t.Errorf("a bot that never called: %+v", b)
	}
	id, dobby := e.token("Dobby", "dobby:read", "dobby:write")
	_, public := e.token("Discord bot", "bot:launchpad-roles")

	got := strings.TrimSpace(string(e.mustOK(e.post(botStatusPath, alive, dobby)).Raw))
	want := `{"apiVersion":1,"clubTimezone":"America/Los_Angeles","features":["launchpad-roles","dobby","settings","officers-check","meeting-guests","meeting-notes"],"key":{"expiresAt":null},"now":"2026-10-31T18:00:00.000Z"}`
	if got != want {
		t.Errorf("answer\n got %s\nwant %s", got, want)
	}
	b := e.bot("dobby")
	if b.State != "ok" || *b.Version != "1.0.0" || *b.StartedAt != "2026-10-31T17:00:00.000Z" || *b.LastSeenAt != "2026-10-31T18:00:00.000Z" || *b.PracticeMode || *b.KeyID != id ||
		len(b.Keys) != 1 || b.Keys[0].LastUsedAt == nil || !b.Keys[0].CreatorActive || !b.Keys[0].CreatorAllowed {
		t.Errorf("Dobby in Settings: %+v", b)
	}
	e.wantState("only Dobby called", "public", "never")
	// The other bot, with no practice mode and one check that fails.
	e.mustOK(e.post(botStatusPath, `{"version":"2","startedAt":"2026-10-31T10:00:00-07:00","practiceMode":null,"checks":[{"name":"discord","ok":true},{"name":"roles","ok":false}]}`, public))
	if b := e.bot("public"); b.State != "degraded" || b.PracticeMode != nil || *b.StartedAt != "2026-10-31T17:00:00.000Z" || len(b.Checks) != 2 {
		t.Errorf("the Discord bot in Settings: %+v", b)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action LIKE '%bot%'`); n != int64(0) {
		t.Errorf("a status is in the audit log: %v", n)
	}
	r := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "Dobby 2", "scopes": []string{"dobby:read"}, "expiresInDays": 30}, e.owner()))
	if got := e.mustOK(e.post(botStatusPath, alive, bearer(r.str("plaintext")))).str("key", "expiresAt"); got != "2026-11-30T18:00:00.000Z" {
		t.Errorf("the key ends %q", got)
	}
}

func TestBotStatusIgnoresWhatItDoesNotKnow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, dobby := e.token("Dobby", "dobby:read")
	e.mustOK(e.post(botStatusPath, `{"version":"9","startedAt":"2026-10-31T17:00:00Z","bot":"public","secretNote":"zebra","checks":[{"name":"new-thing","ok":true,"message":"zebra"}]}`, dobby))
	row := fmt.Sprint(e.scalar(`SELECT bot || token_id || version || checks_json FROM bot_status`))
	if strings.Contains(row, "zebra") || !strings.HasPrefix(row, "dobby") || !strings.HasSuffix(row, `[{"name":"new-thing","ok":true}]`) {
		t.Errorf("stored %s", row)
	}
}

func TestBotStatusBody(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.srv.bots.limit = newRateLimiter(-1, e.cfg.Now)
	_, dobby := e.token("Dobby", "dobby:read")
	body := func(field, value string) string {
		all := map[string]string{"version": `"1"`, "startedAt": `"2026-10-31T17:00:00Z"`, "checks": `[]`}
		all[field] = value
		var parts []string
		for k, v := range all {
			if v != "" {
				parts = append(parts, `"`+k+`":`+v)
			}
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	check := `{"name":"discord","ok":true}`
	for _, tc := range []struct {
		field, value string
		want         int
	}{
		{"version", `"` + strings.Repeat("v", 50) + `"`, 200}, {"version", `"` + strings.Repeat("v", 51) + `"`, 400}, {"version", `""`, 400}, {"version", "", 400}, {"version", "1", 400},
		{"startedAt", "", 400}, {"startedAt", `"yesterday"`, 400}, {"startedAt", `"2026-10-31T17:00:00"`, 400}, {"startedAt", "null", 400},
		{"practiceMode", "true", 200}, {"practiceMode", "null", 200}, {"practiceMode", `"on"`, 400},
		{"checks", "", 400}, {"checks", "null", 400}, {"checks", "{}", 400},
		{"checks", "[" + strings.Repeat(check+",", 9) + check + "]", 200}, {"checks", "[" + strings.Repeat(check+",", 10) + check + "]", 400},
		{"checks", `[{"name":"a` + strings.Repeat("b", 31) + `","ok":false}]`, 200}, {"checks", `[{"name":"a` + strings.Repeat("b", 32) + `","ok":false}]`, 400},
		{"checks", `[{"name":"Not a name","ok":true}]`, 400}, {"checks", `[{"ok":true}]`, 400}, {"checks", `[{"name":"model"}]`, 400}, {"checks", `[{"name":"model","ok":null}]`, 400}, {"checks", `["model"]`, 400},
		{"newer", `{"a":1}`, 200}, {"newer", `"` + strings.Repeat("x", 17<<10) + `"`, 413},
	} {
		expectStatus(t, tc.field+" "+tc.value[:min(len(tc.value), 60)], e.post(botStatusPath, body(tc.field, tc.value), dobby), tc.want)
	}
	expectStatus(t, "no JSON", e.post(botStatusPath, "nope", dobby), 400)
}

func TestBotStatusRefusals(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	call := func(who actor) reply { return e.post(botStatusPath, alive, who) }
	_, agent := connectAgent(t, e, "user-leadership", "Claude")
	for name, who := range map[string]actor{"no token": anon, "an unknown token": bearer("cseed_unknown"), "an owner's session": e.owner(), "a connected agent": bearer(agent.str("access_token"))} {
		expectStatus(t, name, call(who), 401)
	}
	_, luma := e.token("Luma", "ingest:luma")
	expectStatus(t, "a token that is no bot's", call(luma), 403)

	// Tokens from before the rule keep what they could do, but nobody can tell which bot they are.
	ctx := context.Background()
	if err := e.db.Write(ctx, func(w *store.Queries) error {
		return w.InsertToken(ctx, store.ServiceToken{ID: "old-mix", Name: "Old", TokenHash: auth.SHA256Hex("old-mix"), Prefix: "old", Scopes: []string{"bot:launchpad-roles", "ingest:luma"}, CreatedBy: "user-leadership", CreatedAt: 1})
	}); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, "an old mixed token", call(bearer("old-mix")), 403)
	expectStatus(t, "an old mixed token on its own route", e.get(rolesPath, bearer("old-mix")), 200)
	for _, scopes := range [][]string{{"dobby:read", "bot:launchpad-roles"}, {"dobby:read", "ingest:luma"}, {"calendar:read", "bot:launchpad-roles"}} {
		expectStatus(t, "creating "+strings.Join(scopes, "+"), e.post("/api/admin/tokens", map[string]any{"name": "Mixed", "scopes": scopes}, e.owner()), 400)
	}
	e.token("Not a bot's", "ingest:luma", "calendar:read")

	id, revoked := e.token("Dobby", "dobby:read")
	expectStatus(t, "before it is revoked", call(revoked), 200)
	e.mustOK(e.do("DELETE", "/api/admin/tokens/"+id, nil, e.owner()))
	expectStatus(t, "a revoked token", call(revoked), 401)
	if b := e.bot("dobby"); len(b.Keys) != 1 || *b.KeyID != id || b.Keys[0].RevokedAt == nil {
		t.Errorf("after revoking the only key: %+v", b)
	}
	short := bearer(e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "Short", "scopes": []string{"dobby:read"}, "expiresInDays": 1}, e.owner())).str("plaintext"))
	e.clock = e.clock.Add(24*time.Hour + time.Second)
	expectStatus(t, "an expired token", call(short), 401)

	_, roles := rolesToken(e)
	e.exec(`UPDATE users SET active=0 WHERE id='user-director'`)
	expectStatus(t, "its creator left", call(roles), 401)
	if k := e.bot("public").Keys; len(k) != 1 || k[0].CreatorActive || k[0].CreatorAllowed {
		t.Errorf("the key of someone who left: %+v", k)
	}
}

// A creator who lost what a scope needs: the bot can still say so, and the panel does too.
func TestBotStatusCreatorLostPermission(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, bot := rolesToken(e)
	expectStatus(t, "take Manage Launchpad away", e.do("DELETE", "/api/subteams/team-coordination/permissions/manage_launchpad", nil, e.owner()), 204)
	expectStatus(t, "the role list", e.get(rolesPath, bot), 403)
	expectStatus(t, "the status", e.post(botStatusPath, alive, bot), 200)
	if k := e.bot("public").Keys; len(k) != 1 || !k[0].CreatorActive || k[0].CreatorAllowed {
		t.Errorf("keys: %+v", k)
	}
}

func TestBotStatusRateLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, dobby := e.token("Dobby", "dobby:read")
	_, other := e.token("Discord bot", "bot:launchpad-roles")
	for i := range 10 {
		expectStatus(t, fmt.Sprintf("call %d", i+1), e.post(botStatusPath, alive, dobby), 200)
	}
	r := e.post(botStatusPath, alive, dobby)
	if r.Status != 429 || r.str("error", "code") != "rate_limited" || r.Header.Get("Retry-After") == "" {
		t.Errorf("the 11th call: %d %s", r.Status, r.Raw)
	}
	expectStatus(t, "the other bot", e.post(botStatusPath, alive, other), 200)
	e.clock = e.clock.Add(time.Minute)
	expectStatus(t, "a minute later", e.post(botStatusPath, alive, dobby), 200)
}

func TestBotStatusRechecksTokenAtCommit(t *testing.T) {
	t.Parallel()
	for _, change := range []string{
		`UPDATE service_tokens SET revoked_at=1`,
		`DELETE FROM team_permissions WHERE permission='audit_log_and_tokens'`,
	} {
		e := newEnv(t)
		_, bot := rolesToken(e)
		r := changedAtCommit(t, e, change, func() reply { return e.post(botStatusPath, alive, bot) })
		expectStatus(t, change, r, 401)
		if e.scalar(`SELECT count(*) FROM bot_status`) != int64(0) {
			t.Error("stored a report after access ended")
		}
	}
}

func TestBotsPanelRechecksAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u, err := e.db.Read().UserByID(t.Context(), "user-director")
	if err != nil {
		t.Fatal(err)
	}
	c := &Ctx{S: e.srv, User: u, R: httptest.NewRequest("GET", botsPath, nil), W: httptest.NewRecorder()}
	refused := func(who string) {
		t.Helper()
		if err, ok := c.settingsBots().(*APIError); !ok || err.Status != 403 {
			t.Errorf("%s: want forbidden, got %v", who, err)
		}
	}
	c.Agent = "grant-1"
	refused("agent")
	c.Agent, c.Token = "", &store.ServiceToken{}
	refused("token")
	c.Token = nil
	e.exec(`DELETE FROM team_permissions WHERE permission='audit_log_and_tokens'`)
	refused("permission lost before the read")
}

func TestBotsPanelAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	expectStatus(t, "signed out", e.get(botsPath, anon), 401)
	expectStatus(t, "an officer without the permission", e.get(botsPath, e.officer()), 403)
	expectStatus(t, "an officer with it", e.get(botsPath, e.director()), 200)
	_, dobby := e.token("Dobby", "dobby:read")
	expectStatus(t, "a bot", e.get(botsPath, dobby), 401)
	owner, err := e.db.Read().UserByID(context.Background(), "user-leadership")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "http://localhost:8090"+botsPath, nil)
	req = req.WithContext(context.WithValue(req.Context(), agentPrincipalKey{}, principal{user: owner, agentID: "grant-1"}))
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("an owner's agent: %d %s", rec.Code, rec.Body)
	}
}

// Who sees that turning an account off stops a bot, and for which keys.
func TestActivityNamesTheBotsThatStop(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	const path = "/api/officers/user-leadership/activity"
	stops := func(want string) {
		t.Helper()
		if got := fmt.Sprint(e.mustOK(e.get(path, e.director())).at("stopsBots")); got != want {
			t.Errorf("stops %s, want %s", got, want)
		}
	}
	id, dobby := e.token("Dobby", "dobby:read")
	_, public := e.token("Discord bot", "bot:launchpad-roles")
	stops("[]") // nobody uses them yet
	// A bot too old to report: the key used last.
	if err := e.db.Write(ctx, func(w *store.Queries) error { return w.TouchToken(ctx, id, e.clock.UnixMilli()) }); err != nil {
		t.Fatal(err)
	}
	stops("[dobby]")
	e.mustOK(e.post(botStatusPath, alive, public))
	stops("[dobby public]")
	u, err := e.db.Read().UserByID(ctx, "user-director")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", path, nil)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req.WithContext(context.WithValue(ctx, agentPrincipalKey{}, principal{user: u, agentID: "grant-1"})))
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "stopsBots") {
		t.Errorf("agent activity: %d %s", rec.Code, rec.Body)
	}
	// Gone over to another person's key.
	_, theirs := rolesToken(e)
	e.mustOK(e.post(botStatusPath, alive, theirs))
	stops("[dobby]")
	e.mustOK(e.post(botStatusPath, alive, dobby))
	e.mustOK(e.do("DELETE", "/api/admin/tokens/"+id, nil, e.owner()))
	stops("[]")
	if r := e.mustOK(e.get(path, e.officer())); r.at("stopsBots") != nil {
		t.Errorf("an officer who can't turn accounts off sees it: %s", r.Raw)
	}
}

func TestBotWarningRequiresBothPermissions(t *testing.T) {
	t.Parallel()
	for _, permission := range []string{"edit_officers", "deactivate_accounts"} {
		e := newEnv(t)
		_, bot := e.token("Dobby", "dobby:read")
		e.mustOK(e.post(botStatusPath, alive, bot))
		e.exec(`DELETE FROM team_permissions WHERE permission=?`, permission)
		r := e.mustOK(e.get("/api/officers/user-leadership/activity", e.director()))
		if _, shown := r.Body["stopsBots"]; shown {
			t.Errorf("bot names shown without %s", permission)
		}
	}
}

// Stored at a change and at most every five minutes, with the use of the token it came with.
func TestBotStatusStoredSparingly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	oldID, oldKey := e.token("Old key", "dobby:read")
	stored := func() int64 { return e.scalar(`SELECT last_seen_at FROM bot_status WHERE bot='dobby'`).(int64) }
	used := func(id string) any { return e.scalar(`SELECT last_used_at FROM service_tokens WHERE id=?`, id) }
	start := e.clock
	e.mustOK(e.post(botStatusPath, alive, oldKey))
	e.clock = start.Add(4 * time.Minute)
	e.mustOK(e.post(botStatusPath, alive, oldKey))
	if stored() != start.UnixMilli() || used(oldID) != start.UnixMilli() {
		t.Errorf("an unchanged status was stored after 4 minutes")
	}
	if got := *e.bot("dobby").LastSeenAt; got != isoMs(e.clock.UnixMilli()) {
		t.Errorf("the page says last seen %s", got)
	}
	e.clock = start.Add(5 * time.Minute)
	e.mustOK(e.post(botStatusPath, alive, oldKey))
	if stored() != e.clock.UnixMilli() || used(oldID) != e.clock.UnixMilli() {
		t.Errorf("not stored after 5 minutes")
	}
	e.clock = start.Add(6 * time.Minute)
	e.mustOK(e.post(botStatusPath, strings.Replace(alive, "1.0.0", "1.0.1", 1), oldKey))
	if stored() != e.clock.UnixMilli() {
		t.Errorf("a new version was not stored at once")
	}
	// Old and new key at once, while one replaces the other.
	newID, newKey := e.token("New key", "dobby:read")
	e.clock = start.Add(7 * time.Minute)
	e.mustOK(e.post(botStatusPath, alive, newKey))
	if used(newID) != e.clock.UnixMilli() || *e.bot("dobby").KeyID != newID {
		t.Errorf("the new key is not shown in use")
	}
	e.mustOK(e.post(botStatusPath, alive, oldKey))
	if used(oldID) != e.clock.UnixMilli() || *e.bot("dobby").KeyID != oldID || len(e.bot("dobby").Keys) != 2 {
		t.Errorf("the old key stopped working beside the new one")
	}
}

// botAlertEnv is an env whose alerts are recorded.
func botAlertEnv(t *testing.T) (*testEnv, func() []string) {
	hooks := &webhookLog{}
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &m)
		hooks.add(m)
		w.WriteHeader(204)
	}))
	t.Cleanup(hook.Close)
	e := newEnv(t, func(c *Config) {
		c.Alerts = notify.NewAlerter(hook.URL, nil)
		c.Alerts.Now = c.Now
	})
	return e, func() (out []string) {
		for _, m := range hooks.all() {
			out = append(out, fmt.Sprint(m["content"]))
		}
		return out
	}
}

// restart is the dashboard starting again on the same database, now.
func (e *testEnv) restart() {
	e.srv = New(e.cfg)
	e.h = e.srv.Handler()
}

func TestBotOfflineAlerts(t *testing.T) {
	t.Parallel()
	e, sent := botAlertEnv(t)
	ctx := context.Background()
	_, dobby := e.token("Dobby", "dobby:read")
	// after moves the clock, checks, and compares how many messages went out in all.
	after := func(d time.Duration, state string, want int) {
		t.Helper()
		e.clock = e.clock.Add(d)
		e.srv.CheckBots(ctx)
		e.srv.CheckBots(ctx)
		e.wantState(fmt.Sprintf("message %d", want), "dobby", state)
		if got := sent(); len(got) != want {
			t.Fatalf("%d messages, want %d: %q", len(got), want, got)
		}
	}
	after(time.Hour, "never", 0) // it never called
	e.mustOK(e.post(botStatusPath, alive, dobby))
	after(5*time.Minute-time.Second, "ok", 0)
	after(time.Second, "offline", 0)
	after(10*time.Minute-time.Second, "offline", 0)
	after(time.Second, "offline", 1)
	if m := sent()[0]; !strings.HasPrefix(m, "Dobby hasn't reported") || !strings.Contains(m, fmt.Sprintf("<t:%d:f>", e.clock.Add(-15*time.Minute).Unix())) {
		t.Errorf("message: %s", m)
	}
	after(3*time.Hour, "offline", 1)

	// A restart in between: not told again, and the return is told once the new process judges.
	e.restart()
	e.wantState("known to be off before the restart", "dobby", "offline")
	after(6*time.Minute, "offline", 1)
	e.mustOK(e.post(botStatusPath, alive, dobby))
	after(0, "ok", 2)
	if m := sent()[1]; m != "Dobby is reporting to the dashboard again." {
		t.Errorf("message: %s", m)
	}

	// Silent again within the hour: the alerter holds it back until the hour is over, then sends it once. Its
	// end is told at once.
	e.exec(`UPDATE bot_status SET alerted_at=NULL`)
	after(16*time.Minute, "offline", 3)
	e.mustOK(e.post(botStatusPath, alive, dobby))
	after(0, "ok", 4)
	after(20*time.Minute, "offline", 4)
	after(41*time.Minute, "offline", 5)
	e.mustOK(e.post(botStatusPath, alive, dobby))
	after(0, "ok", 6)
}

// After a start the silence may be the dashboard's own.
func TestBotAlertsWaitAfterAStart(t *testing.T) {
	t.Parallel()
	e, sent := botAlertEnv(t)
	ctx := context.Background()
	_, dobby := e.token("Dobby", "dobby:read")
	e.mustOK(e.post(botStatusPath, alive, dobby))
	e.clock = e.clock.Add(2 * time.Hour)
	e.restart()
	e.clock = e.clock.Add(5*time.Minute - time.Second)
	e.srv.CheckBots(ctx)
	e.wantState("just started", "dobby", "waiting")
	if len(sent()) != 0 {
		t.Fatalf("told in the first five minutes: %q", sent())
	}
	e.mustOK(e.post(botStatusPath, alive, dobby))
	e.clock = e.clock.Add(time.Minute)
	e.srv.CheckBots(ctx)
	e.wantState("it called", "dobby", "ok")
	e.clock = e.clock.Add(time.Hour)
	e.restart()
	e.clock = e.clock.Add(5 * time.Minute)
	e.srv.CheckBots(ctx)
	e.wantState("it didn't", "dobby", "offline")
	e.clock = e.clock.Add(10*time.Minute - time.Second)
	e.srv.CheckBots(ctx)
	if len(sent()) != 0 {
		t.Fatalf("counted dashboard downtime: %q", sent())
	}
	e.clock = e.clock.Add(time.Second)
	e.srv.CheckBots(ctx)
	if len(sent()) != 1 {
		t.Fatalf("messages: %q", sent())
	}
}

func TestBotAfterRestore(t *testing.T) {
	t.Parallel()
	for name, age := range map[string]time.Duration{
		"old backup":       30 * 24 * time.Hour,
		"future timestamp": -time.Hour,
		"late boot":        time.Hour,
		"another process":  time.Hour,
	} {
		t.Run(name, func(t *testing.T) {
			e, sent := botAlertEnv(t)
			_, bot := e.token("Dobby", "dobby:read")
			e.mustOK(e.post(botStatusPath, alive, bot))
			e.exec(`UPDATE bot_status SET last_seen_at=?`, e.clock.Add(-age).UnixMilli())
			e.restart()
			e.clock = e.clock.Add(14 * time.Minute)
			e.srv.CheckBots(t.Context())
			e.wantState(name, "dobby", "offline")
			if len(sent()) != 0 {
				t.Fatalf("early message: %q", sent())
			}
			want := 1
			switch name {
			case "late boot":
				e.mustOK(e.post(botStatusPath, alive, bot))
				want = 0
			case "another process":
				e.exec(`UPDATE bot_status SET last_seen_at=?`, e.clock.UnixMilli())
				want = 0
			}
			e.clock = e.clock.Add(time.Minute)
			e.srv.CheckBots(t.Context())
			if len(sent()) != want {
				t.Fatalf("want %d messages, got %q", want, sent())
			}
		})
	}
}

func TestBotRecoveryRequiresLocalReport(t *testing.T) {
	t.Parallel()
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart=%t", restart), func(t *testing.T) {
			e, sent := botAlertEnv(t)
			_, bot := e.token("Dobby", "dobby:read")
			e.mustOK(e.post(botStatusPath, alive, bot))
			start := e.clock
			e.exec(`UPDATE bot_status SET last_seen_at=?`, start.Add(time.Hour).UnixMilli())
			e.restart()
			for _, minute := range []int{15, 59, 60, 61, 75, 76} {
				e.clock = start.Add(time.Duration(minute) * time.Minute)
				e.srv.CheckBots(t.Context())
				e.wantState(fmt.Sprintf("minute %d", minute), "dobby", "offline")
				if got := sent(); len(got) != 1 || !strings.HasPrefix(got[0], "Dobby hasn't reported") {
					t.Errorf("minute %d: want just the offline message, got %q", minute, got)
				}
			}
			if restart {
				e.restart()
				e.clock = e.clock.Add(botGrace)
			}
			// A fresh row written elsewhere is still not a report to this process.
			e.exec(`UPDATE bot_status SET last_seen_at=?`, e.clock.UnixMilli())
			e.srv.CheckBots(t.Context())
			if len(sent()) != 1 {
				t.Errorf("recovery without a local report: %q", sent())
			}
			e.mustOK(e.post(botStatusPath, alive, bot))
			e.srv.CheckBots(t.Context())
			e.srv.CheckBots(t.Context())
			e.wantState("reported here", "dobby", "ok")
			if got := sent(); len(got) != 2 || got[1] != "Dobby is reporting to the dashboard again." {
				t.Errorf("want one recovery after the offline message, got %q", got)
			}
		})
	}
}

func TestBotAlertTurnedOff(t *testing.T) {
	t.Parallel()
	e, sent := botAlertEnv(t)
	ctx := context.Background()
	turn := func(on bool) {
		e.mustOK(e.do("PUT", "/api/settings/discord-messages", map[string]any{"messages": map[string]bool{discordBotOffline: on}}, e.owner()))
	}
	turn(false)
	_, dobby := e.token("Dobby", "dobby:read")
	_, public := e.token("Discord bot", "bot:launchpad-roles")
	e.mustOK(e.post(botStatusPath, alive, dobby))
	e.mustOK(e.post(botStatusPath, alive, public))
	e.clock = e.clock.Add(16 * time.Minute)
	e.srv.CheckBots(ctx)
	if n := e.scalar(`SELECT count(*) FROM bot_status WHERE alerted_at IS NOT NULL`); n != int64(2) {
		t.Errorf("%v bots noted as silent, want both", n)
	}
	turn(true)
	e.srv.CheckBots(ctx)
	if len(sent()) != 0 {
		t.Errorf("an old silence was told after turning it on: %q", sent())
	}
	e.restart()
	e.clock = e.clock.Add(botGrace)
	e.mustOK(e.post(botStatusPath, alive, dobby))
	e.srv.CheckBots(ctx)
	if len(sent()) != 0 || e.scalar(`SELECT alerted_at FROM bot_status WHERE bot='dobby'`) != nil {
		t.Errorf("return after a muted silence should clear quietly: %q", sent())
	}
}
