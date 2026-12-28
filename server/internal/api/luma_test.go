package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/lumasync"
	"officerdashboard/internal/lumasync/lumamock"
	"officerdashboard/internal/managed"
)

type lumaFake struct{ reg int }

func (f *lumaFake) Publish(_ context.Context, e lumasync.Event) (lumasync.Link, error) {
	return lumasync.Link{EventID: e.ID, URL: e.LumaURL}, nil
}
func (f *lumaFake) Update(context.Context, lumasync.Link, lumasync.Event) error { return nil }
func (f *lumaFake) Status(context.Context, lumasync.Link) (*lumasync.Snapshot, error) {
	f.reg += 10
	reg, capacity := f.reg, 40
	return &lumasync.Snapshot{Registered: &reg, Capacity: &capacity, Registration: lumasync.RegOpen}, nil
}
func (f *lumaFake) Guests(context.Context, lumasync.Link) ([]lumasync.Guest, error) {
	return nil, lumasync.ErrOff
}
func (f *lumaFake) SetGuest(context.Context, lumasync.Link, string, string) error {
	return lumasync.ErrOff
}

func lumaEnv(t *testing.T, mutate ...func(*Config)) (*testEnv, *lumamock.Server, string) {
	mock := lumamock.New(t, "secret-key-1")
	dir := t.TempDir()
	e := newEnv(t, append([]func(*Config){func(c *Config) {
		c.Connections = &Connections{Dir: managed.Dir{Path: dir}, Host: map[string]string{managed.LumaWebhookSecret: mock.Secret}}
		c.LumaPlusBase, c.LumaHTTP = mock.URL, mock.Server.Client()
	}}, mutate...)...)
	return e, mock, dir
}

const lumaSettingsPath = "/api/settings/luma"

// Settings → Luma needs Manage connections; the key is saved as a file and
// never sent back or written to the audit log.
func TestLumaSettingsAndKey(t *testing.T) {
	t.Parallel()
	e, _, dir := lumaEnv(t)
	owner := e.owner()
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{"GET", lumaSettingsPath, nil},
		{"PUT", lumaSettingsPath, map[string]any{"plan": "free"}},
		{"PUT", lumaSettingsPath + "/key", map[string]any{"apiKey": "secret-key-1"}},
		{"POST", lumaSettingsPath + "/test", nil},
	} {
		expectStatus(t, "officer", e.do(call.method, call.path, call.body, e.officer()), 403)
		expectStatus(t, "anonymous", e.do(call.method, call.path, call.body, anon), 401)
	}
	got := e.mustOK(e.get(lumaSettingsPath, owner))
	if got.str("settings", "plan") != "none" || got.at("settings", "keySaved") != false || got.at("settings", "canSaveKey") != true {
		t.Fatalf("defaults %s", got.Raw)
	}
	expectStatus(t, "unknown plan", e.do("PUT", lumaSettingsPath, map[string]any{"plan": "pro"}, owner), 400)
	got = e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
	if got.str("settings", "plan") != "plus" || e.scalar(`SELECT after_json FROM audit_log WHERE action='luma.plan'`) != `{"plan":"plus"}` {
		t.Fatalf("plan %s", got.Raw)
	}
	// Plus without a key runs as Free; saving the key brings Plus with no further step.
	if got.str("settings", "effectivePlan") != "free" || got.str("settings", "planReason") != "no_key" {
		t.Fatalf("plus without a key %s", got.Raw)
	}
	if l := e.mustOK(e.get("/api/lookups", e.officer())); l.str("lumaPlan") != "free" {
		t.Fatalf("lookups plan %q", l.str("lumaPlan"))
	}
	expectStatus(t, "key with spaces", e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "two words"}, owner), 400)
	saved := e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
	if saved.str("settings", "effectivePlan") != "plus" || saved.str("settings", "planReason") != "chosen" {
		t.Fatalf("plus with a key %s", saved.Raw)
	}
	if l := e.mustOK(e.get("/api/lookups", e.officer())); l.str("lumaPlan") != "plus" {
		t.Fatalf("lookups plan %q", l.str("lumaPlan"))
	}
	test := e.mustOK(e.post(lumaSettingsPath+"/test", nil, owner))
	again := e.mustOK(e.get(lumaSettingsPath, owner))
	for _, r := range []reply{saved, test, again} {
		if strings.Contains(string(r.Raw), "secret-key-1") {
			t.Fatalf("the key came back: %s", r.Raw)
		}
	}
	if again.at("settings", "keySaved") != true || test.at("ok") != true || !strings.Contains(test.str("message"), "CSEED") {
		t.Fatalf("saved %s test %s", again.Raw, test.Raw)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "luma-api-key"))
	if err != nil || strings.TrimSpace(string(raw)) != "secret-key-1" {
		t.Fatalf("key file %q %v", raw, err)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE coalesce(after_json,'') || coalesce(before_json,'') LIKE '%secret-key-1%'`); n != int64(0) {
		t.Fatal("the key is in the audit log")
	}
	// A webhook needs a public https address.
	if r := e.post(lumaSettingsPath+"/webhook", nil, owner); r.Status != 400 || !strings.Contains(string(r.Raw), "https") {
		t.Fatalf("webhook on http %d %s", r.Status, r.Raw)
	}
	e.mustOK(e.do("DELETE", lumaSettingsPath+"/key", nil, owner))
	if _, err := os.Stat(filepath.Join(dir, "luma-api-key")); !os.IsNotExist(err) {
		t.Fatal("key file kept")
	}
}

// A new install where no owner has chosen a plan runs Luma Free: a new event needs its
// link unless it chooses No Luma.
func TestLumaDefaultsToFree(t *testing.T) {
	t.Parallel()
	e, ownerID := newBareEnv(t)
	owner := e.as(ownerID)
	got := e.mustOK(e.get(lumaSettingsPath, owner))
	if got.str("settings", "plan") != "free" || got.str("settings", "effectivePlan") != "free" || got.str("settings", "planReason") != "default" {
		t.Fatalf("defaults %s", got.Raw)
	}
	if l := e.mustOK(e.get("/api/lookups", owner)); l.str("lumaPlan") != "free" {
		t.Fatalf("lookups plan %q", l.str("lumaPlan"))
	}
	starts := testNow.Add(72 * time.Hour).UTC().Format(time.RFC3339)
	// Every event needs a host team, and a bare install has none yet.
	made := e.post("/api/subteams", map[string]any{"name": "Events"}, owner)
	expectStatus(t, "create a team", made, 201)
	team := made.str("subteam", "id")
	if r := e.post("/api/events", map[string]any{"hostTeamIds": []string{team}, "name": "No link", "startsAt": starts}, owner); r.Status != 400 || !strings.Contains(string(r.Raw), "lumaUrl") {
		t.Fatalf("no link: %d %s", r.Status, r.Raw)
	}
	e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{team}, "name": "Offline", "startsAt": starts, "noLuma": true}, owner))
	// An explicit No Luma is kept.
	got = e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "none"}, owner))
	if got.str("settings", "effectivePlan") != "none" || got.str("settings", "planReason") != "chosen" {
		t.Fatalf("explicit none %s", got.Raw)
	}
	e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{team}, "name": "No link", "startsAt": starts}, owner))
}

// Every template can choose No Luma; on Free a new event otherwise needs its link; the
// event page shows the status and Refresh reads it again.
func TestLumaFreeTemplateAndRefresh(t *testing.T) {
	t.Parallel()
	fake := &lumaFake{}
	e, _, _ := lumaEnv(t, func(c *Config) {
		c.LumaProvider = func(plan string) lumasync.Provider { return fake }
	})
	owner, officer := e.owner(), e.officer()
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "free"}, owner))
	starts := testNow.Add(72 * time.Hour).UTC().Format(time.RFC3339)
	r := e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Free event", "startsAt": starts}, officer)
	if r.Status != 400 || !strings.Contains(string(r.Raw), "lumaUrl") {
		t.Fatalf("no link: %d %s", r.Status, r.Raw)
	}
	none := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Offline event", "startsAt": starts, "noLuma": true}, officer)).str("event", "id")
	if d := e.mustOK(e.get("/api/events/"+none, officer)); d.at("event", "luma", "noLuma") != true || d.at("event", "luma", "registered") != nil {
		t.Fatalf("no luma detail %s", d.Raw)
	}
	e.mustOK(e.do("PATCH", "/api/events/"+none, map[string]any{"noLuma": false}, officer)) // only a new event needs its link
	id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Free event", "startsAt": starts, "lumaUrl": "https://lu.ma/free-event"}, officer)).str("event", "id")
	r = e.mustOK(e.post("/api/events/"+id+"/luma/refresh", nil, officer))
	if r.num("luma", "registered") != 10 || r.num("luma", "capacity") != 40 || r.str("luma", "registration") != "open" || r.str("luma", "phase") != "upcoming" {
		t.Fatalf("refresh %s", r.Raw)
	}
	expectStatus(t, "refresh again within a minute", e.post("/api/events/"+id+"/luma/refresh", nil, officer), 429)
	d := e.mustOK(e.get("/api/events/"+id, officer))
	if d.str("event", "luma", "plan") != "free" || d.num("event", "luma", "registered") != 10 || d.str("event", "luma", "url") != "https://lu.ma/free-event" {
		t.Fatalf("detail %s", d.Raw)
	}
	expectStatus(t, "guests need Plus", e.get("/api/events/"+id+"/luma/guests", officer), 409)
	expectStatus(t, "anonymous refresh", e.post("/api/events/"+id+"/luma/refresh", nil, anon), 401)
	// Turning Luma off leaves the event as it was.
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "none"}, owner))
	if d := e.mustOK(e.get("/api/events/"+id, officer)); d.str("event", "name") != "Free event" || d.str("event", "luma", "plan") != "none" || d.at("event", "luma", "registered") != nil {
		t.Fatalf("after off %s", d.Raw)
	}
}

// Plus: publishing creates the Luma event; guests come from the API; officers approve and
// decline; the webhook is public but signed.
func TestLumaPlusGuestsAndWebhook(t *testing.T) {
	t.Parallel()
	e, mock, _ := lumaEnv(t)
	owner, officer := e.owner(), e.officer()
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
	starts := testNow.Add(72 * time.Hour).UTC().Format(time.RFC3339)
	id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Plus event", "startsAt": starts, "status": "published", "description": "Internal budget", "lumaDescription": "**Snacks**"}, officer)).str("event", "id")
	e.srv.luma.Pass(context.Background())
	if b := mock.Last("POST /v1/events/create"); b == nil || b["name"] != "Plus event" || b["description_md"] != "**Snacks**" {
		t.Fatalf("create %v", b)
	}
	d := e.mustOK(e.get("/api/events/"+id, officer))
	lumaID := d.str("event", "luma", "lumaEventId")
	if !strings.HasPrefix(lumaID, "evt-") {
		t.Fatalf("detail %s", d.Raw)
	}
	mock.AddGuest(lumaID, lumamock.Guest{ID: "gst-1", Email: "pat@example.org", Name: "Pat", Status: "pending_approval", RegisteredAt: "2026-11-20T10:00:00Z"})
	e.clock = e.clock.Add(2 * time.Minute)
	e.mustOK(e.post("/api/events/"+id+"/luma/refresh", nil, officer))
	g := e.mustOK(e.get("/api/events/"+id+"/luma/guests", officer))
	if len(g.list("guests")) != 1 || g.num("counts", "pending") != 1 {
		t.Fatalf("guests %s", g.Raw)
	}
	expectStatus(t, "bad status", e.post("/api/events/"+id+"/luma/guests/gst-1", map[string]any{"status": "maybe"}, officer), 400)
	expectStatus(t, "unknown guest", e.post("/api/events/"+id+"/luma/guests/gst-404", map[string]any{"status": "approved"}, officer), 404)
	g = e.mustOK(e.post("/api/events/"+id+"/luma/guests/gst-1", map[string]any{"status": "approved"}, officer))
	if g.num("counts", "approved") != 1 || mock.Last("POST /v1/events/guests/update-status")["status"] != "approved" {
		t.Fatalf("approve %s", g.Raw)
	}
	// The webhook path needs no session, only Luma's signature.
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+lumasync.HookPath, strings.NewReader(`{"type":"event.updated","data":{}}`))
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
		t.Fatalf("unsigned hook %v %v", res, err)
	}
	data := mock.EventJSON(lumaID)
	data["name"] = "Renamed on Luma"
	res, err := mock.Hook(srv.URL+lumasync.HookPath, "msg-1", "event.updated", data, e.clock.Add(time.Minute))
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("signed hook %v %v", res, err)
	}
	if d := e.mustOK(e.get("/api/events/"+id, officer)); d.str("event", "name") != "Renamed on Luma" {
		t.Fatalf("not applied %s", d.Raw)
	}
}

// Shutdown waits for the Luma worker: a create already sent gets its answer saved before the
// database closes.
func TestShutdownWaitsForALumaCreate(t *testing.T) {
	t.Parallel()
	e, mock, _ := lumaEnv(t)
	owner, officer := e.owner(), e.officer()
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
	starts := testNow.Add(72 * time.Hour).UTC().Format(time.RFC3339)
	id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Late answer", "startsAt": starts, "status": "published"}, officer)).str("event", "id")
	e.srv.WaitBackground()
	sent, answer := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(answer) })
	defer release()
	mock.After = func(op string) int {
		if op == "POST /v1/events/create" {
			close(sent)
			<-answer
		}
		return 0
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	e.srv.StartLuma(ctx)
	select {
	case <-sent:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker did not create the event")
	}
	stop()
	if e.srv.WaitBackgroundFor(100 * time.Millisecond) {
		t.Error("shutdown did not wait for the create")
	}
	release()
	if !e.srv.WaitBackgroundFor(10 * time.Second) {
		t.Fatal("the worker did not stop")
	}
	if got, _ := e.scalar(`SELECT luma_event_id FROM luma_links WHERE event_id = ?`, id).(string); !strings.HasPrefix(got, "evt-") {
		t.Fatalf("the new Luma id was not saved: %q", got)
	}
}

// An empty Luma id or link, as a form may send it, is no Luma event: one is created, once.
func TestLumaPlusEmptyReferenceCreatesOnce(t *testing.T) {
	t.Parallel()
	e, mock, _ := lumaEnv(t)
	owner, officer := e.owner(), e.officer()
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
	starts := testNow.Add(72 * time.Hour).UTC().Format(time.RFC3339)
	id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Empty id", "startsAt": starts, "status": "published", "lumaId": ""}, officer)).str("event", "id")
	if got := e.scalar(`SELECT luma_id FROM events WHERE id = ?`, id); got != "" {
		t.Fatalf("stored id %v", got)
	}
	for range 2 {
		e.srv.luma.Pass(context.Background())
		e.clock = e.clock.Add(11 * time.Minute)
	}
	if n := mock.Called("POST /v1/events/create"); n != 1 {
		t.Fatalf("created %d Luma events", n)
	}
}

// connectionsDirector is the coordinator, granted Manage connections through the team.
func connectionsDirector(e *testEnv) actor {
	e.t.Helper()
	e.mustOK(e.do("PUT", "/api/subteams/team-coordination/permissions/manage_connections", nil, e.owner()))
	return e.director()
}

// changedAtCommit starts call while a write transaction that applies change is open, and
// commits it once call waits for the writer: call's first permission check saw the old state.
func changedAtCommit(t *testing.T, e *testEnv, change string, call func() reply) reply {
	t.Helper()
	tx, err := e.db.W.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(change); err != nil {
		t.Fatal(err)
	}
	waits := e.db.W.Stats().WaitCount
	done := make(chan reply, 1)
	go func() { done <- call() }()
	for deadline := time.Now().Add(10 * time.Second); e.db.W.Stats().WaitCount == waits; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the request never reached its write")
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return <-done
}

// The Luma key changes only while the caller is still an owner, and only together with its
// audit row.
func TestLumaKeyChangesRecheckPermissionAtCommit(t *testing.T) {
	t.Parallel()
	for change, sql := range map[string]string{
		"demote":     `UPDATE users SET is_owner=0 WHERE id='user-director'`,
		"deactivate": `UPDATE users SET is_owner=0, active=0 WHERE id='user-director'`,
	} {
		t.Run(change, func(t *testing.T) {
			e, _, dir := lumaEnv(t)
			path := filepath.Join(dir, "luma-api-key")
			director := connectionsDirector(e)
			e.exec(`UPDATE users SET role='leadership', is_owner=1 WHERE id='user-director'`)
			status := pausedMutation(t, e, "PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "stale-key"}, director, func() { e.exec(sql) })
			if _, err := os.Stat(path); status != 403 || !os.IsNotExist(err) {
				t.Errorf("key save after the permission was taken: %d, file %v", status, err)
			}
		})
		t.Run(change+"/remove", func(t *testing.T) {
			e, _, dir := lumaEnv(t)
			e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, e.owner()))
			director := connectionsDirector(e)
			e.exec(`UPDATE users SET role='leadership', is_owner=1 WHERE id='user-director'`)
			e.mustOK(e.get(lumaSettingsPath, director)) // renews the session, so the next write is the removal's
			r := changedAtCommit(t, e, sql, func() reply { return e.do("DELETE", lumaSettingsPath+"/key", nil, director) })
			if _, err := os.Stat(filepath.Join(dir, "luma-api-key")); r.Status != 403 || err != nil {
				t.Errorf("key removal after the permission was taken: %d, file %v", r.Status, err)
			}
			if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='luma.key_removed'`); n != int64(0) {
				t.Error("a refused removal was audited as done")
			}
		})
	}
	e, _, dir := lumaEnv(t)
	e.exec(`CREATE TRIGGER no_audit BEFORE INSERT ON audit_log WHEN NEW.action='luma.key_saved' BEGIN SELECT RAISE(ABORT,'no audit'); END`)
	r := e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, e.owner())
	if _, err := os.Stat(filepath.Join(dir, "luma-api-key")); r.Status == 200 || !os.IsNotExist(err) {
		t.Errorf("key save without its audit row: %d, file %v", r.Status, err)
	}
}

// Registering the webhook checks the permission before it changes anything at Luma and again
// at commit, and takes back a webhook it may not keep. The dashboard then has what Luma has.
func TestLumaWebhookRechecksPermission(t *testing.T) {
	t.Parallel()
	for during, wantHooks := range map[string]int{"GET /v1/webhooks/list": 1, "POST /v2/webhooks/create": 0} {
		t.Run(during, func(t *testing.T) {
			e, mock, dir := lumaEnv(t, func(c *Config) { c.AppURL = "https://dash.example.org" })
			e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, e.owner()))
			e.mustOK(e.post(lumaSettingsPath+"/webhook", nil, e.owner()))
			old := e.scalar(`SELECT webhook_id FROM luma_settings`).(string)
			secret, err := os.ReadFile(filepath.Join(dir, "luma-webhook-secret"))
			if err != nil {
				t.Fatal(err)
			}
			director := connectionsDirector(e)
			mock.After = func(op string) int {
				if op == during {
					demoteDirector(e)
				}
				return 0
			}
			expectStatus(t, "webhook after the permission was taken", e.post(lumaSettingsPath+"/webhook", nil, director), 403)
			if len(mock.Webhooks) != wantHooks || (wantHooks == 1) != (mock.Webhooks[old] != nil) {
				t.Errorf("webhooks left at Luma: %v", mock.Webhooks)
			}
			if now, err := os.ReadFile(filepath.Join(dir, "luma-webhook-secret")); (wantHooks == 1) != (err == nil && string(now) == string(secret)) || (wantHooks == 0) != os.IsNotExist(err) {
				t.Errorf("signing secret with %d webhooks at Luma: %v", wantHooks, err)
			}
			if got := e.mustOK(e.get(lumaSettingsPath, e.owner())).at("settings", "webhookRegistered"); got != (wantHooks == 1) {
				t.Errorf("Settings says registered: %v, webhooks at Luma: %d", got, len(mock.Webhooks))
			}
			if wantHooks == 1 && e.scalar(`SELECT webhook_id FROM luma_settings`) != old {
				t.Error("the kept webhook is no longer recorded")
			}
			if e.scalar(`SELECT count(*) FROM audit_log WHERE action='luma.webhook'`) != int64(1) {
				t.Error("the refused webhook was audited")
			}
			if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='luma.webhook_replacing'`); n != int64(1-wantHooks) {
				t.Errorf("%v removals of the old webhook audited, want %d", n, 1-wantHooks)
			}
			// It can be registered again from here.
			mock.After = nil
			if r := e.mustOK(e.post(lumaSettingsPath+"/webhook", nil, e.owner())); r.at("settings", "webhookRegistered") != true || len(mock.Webhooks) != 1 {
				t.Errorf("registering again: %s, webhooks at Luma: %v", r.Raw, mock.Webhooks)
			}
		})
	}
	e, mock, dir := lumaEnv(t, func(c *Config) { c.AppURL = "https://dash.example.org" })
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, e.owner()))
	e.mustOK(e.post(lumaSettingsPath+"/webhook", nil, connectionsDirector(e)))
	if _, err := os.Stat(filepath.Join(dir, "luma-webhook-secret")); err != nil || len(mock.Webhooks) != 1 || e.scalar(`SELECT count(*) FROM audit_log WHERE action='luma.webhook'`) != int64(1) {
		t.Errorf("webhook not registered: %v %v", mock.Webhooks, err)
	}
	// Of two webhooks here the first is deleted, and Luma refuses to delete the saved one:
	// it stays saved with its secret. The order varies, so the one left is made the saved one.
	mock.Webhooks["whk-extra"] = map[string]any{"id": "whk-extra", "url": mock.HookURL}
	var saved string
	mock.After = func(op string) int {
		if op != "POST /v1/webhooks/delete" {
			return 0
		}
		if saved != "" {
			return 400
		}
		for id := range mock.Webhooks {
			saved = id
		}
		e.exec(`UPDATE luma_settings SET webhook_id = ?`, saved)
		return 0
	}
	expectStatus(t, "saved webhook not deleted", e.post(lumaSettingsPath+"/webhook", nil, e.owner()), 502)
	if _, err := os.Stat(filepath.Join(dir, "luma-webhook-secret")); err != nil || saved == "" || e.scalar(`SELECT webhook_id FROM luma_settings`) != saved {
		t.Errorf("the saved webhook %q lost its id or secret: %v", saved, err)
	}
	// A server fault is a 5xx without its details, and the new webhook is taken back.
	e, mock, _ = lumaEnv(t, func(c *Config) { c.AppURL = "https://dash.example.org" })
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, e.owner()))
	e.exec(`DROP TABLE audit_log`)
	if r := e.post(lumaSettingsPath+"/webhook", nil, e.owner()); r.Status != 500 || strings.Contains(string(r.Raw), "audit_log") || len(mock.Webhooks) != 0 {
		t.Errorf("webhook without its audit row: %d %s, webhooks at Luma: %v", r.Status, r.Raw, mock.Webhooks)
	}
}

// Without a directory it can write to, the dashboard offers to save no key, and refuses to
// change the key or the webhook before anything is deleted at Luma.
func TestLumaKeepsAWorkingWebhookWhenKeysCannotBeSaved(t *testing.T) {
	t.Parallel()
	e, mock, dir := lumaEnv(t, func(c *Config) {
		c.AppURL = "https://dash.example.org"
		c.Connections.Host[managed.LumaAPIKey] = "secret-key-1"
	})
	e.mustOK(e.post(lumaSettingsPath+"/webhook", nil, e.owner()))
	old := e.scalar(`SELECT webhook_id FROM luma_settings`).(string)
	if err := os.Rename(dir, dir+"-gone"); err != nil {
		t.Fatal(err)
	}
	if got := e.mustOK(e.get(lumaSettingsPath, e.owner())); got.at("settings", "canSaveKey") != false {
		t.Errorf("offers to save a key: %s", got.Raw)
	}
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/key", map[string]any{"apiKey": "secret-key-2"}},
		{"DELETE", "/key", nil},
		{"POST", "/webhook", nil},
	} {
		if r := e.do(call.method, lumaSettingsPath+call.path, call.body, e.owner()); r.Status != 409 || !strings.Contains(string(r.Raw), "Settings > Connections") {
			t.Errorf("%s %s: %d %s", call.method, call.path, r.Status, r.Raw)
		}
	}
	if len(mock.Webhooks) != 1 || mock.Webhooks[old] == nil || e.scalar(`SELECT webhook_id FROM luma_settings`) != old {
		t.Errorf("the working webhook %s was replaced: %v", old, mock.Webhooks)
	}
}

// Luma emails a guest who is approved or declined, so an officer deactivated while the body
// was read sends nothing, and neither does a change whose request can't be audited.
func TestLumaGuestChangeRechecksTheOfficer(t *testing.T) {
	t.Parallel()
	e, mock, _ := lumaEnv(t)
	owner, officer := e.owner(), e.officer()
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
	starts := testNow.Add(72 * time.Hour).UTC().Format(time.RFC3339)
	id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Guests", "startsAt": starts, "status": "published"}, officer)).str("event", "id")
	e.srv.luma.Pass(context.Background())
	lumaID := e.mustOK(e.get("/api/events/"+id, officer)).str("event", "luma", "lumaEventId")
	mock.AddGuest(lumaID, lumamock.Guest{ID: "gst-1", Email: "pat@example.org", Name: "Pat", Status: "pending_approval", RegisteredAt: "2026-11-20T10:00:00Z"})
	e.clock = e.clock.Add(2 * time.Minute)
	e.mustOK(e.post("/api/events/"+id+"/luma/refresh", nil, officer))
	e.exec(`CREATE TRIGGER no_audit BEFORE INSERT ON audit_log WHEN NEW.action='event.luma_guest' BEGIN SELECT RAISE(ABORT,'no audit'); END`)
	const update = "POST /v1/events/guests/update-status"
	r := e.post("/api/events/"+id+"/luma/guests/gst-1", map[string]any{"status": "approved"}, officer)
	if n := mock.Called(update); r.Status == 200 || n != 0 {
		t.Errorf("guest change without its audit row: %d, %d guest updates sent to Luma", r.Status, n)
	}
	if got := e.scalar(`SELECT status FROM luma_guests WHERE guest_id='gst-1'`); got != "pending_approval" {
		t.Errorf("status after the failed audit: %v", got)
	}
	e.exec(`DROP TRIGGER no_audit`)
	status := pausedMutation(t, e, "POST", "/api/events/"+id+"/luma/guests/gst-1", map[string]any{"status": "approved"}, officer, func() {
		e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	})
	if n := mock.Called(update); status != 403 || n != 0 {
		t.Errorf("deactivated officer: %d, %d guest updates sent to Luma", status, n)
	}
	// Luma refuses: the request stays on record, the status does not change.
	mock.After = func(op string) int {
		if op == update {
			return 400
		}
		return 0
	}
	expectStatus(t, "refused by Luma", e.post("/api/events/"+id+"/luma/guests/gst-1", map[string]any{"status": "approved"}, owner), 502)
	if got := e.scalar(`SELECT status FROM luma_guests WHERE guest_id='gst-1'`); got != "pending_approval" {
		t.Errorf("status after Luma refused: %v", got)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='event.luma_guest' AND after_json LIKE '%"requested":"approved"%'`); n != int64(1) {
		t.Errorf("%v requests audited, want 1", n)
	}
}

// A link corrected after an edit links the other Luma event and sends it nothing.
func TestACorrectedLumaLinkSendsNoEdit(t *testing.T) {
	t.Parallel()
	e, mock, _ := lumaEnv(t)
	owner, officer := e.owner(), e.officer()
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
	starts := testNow.Add(72 * time.Hour).UTC()
	mock.AddEvent(lumamock.Event{ID: "evt-right", Name: "On Luma", StartAt: starts.Format(time.RFC3339), EndAt: starts.Add(time.Hour).Format(time.RFC3339)}, "right")
	id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Here", "startsAt": starts.Format(time.RFC3339), "status": "published", "lumaUrl": "https://lu.ma/wrong"}, officer)).str("event", "id")
	pass := func() {
		e.srv.luma.Pass(context.Background())
		e.clock = e.clock.Add(11 * time.Minute)
	}
	pass()
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"name": "Edited here"}, officer))
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"lumaUrl": "https://lu.ma/right"}, officer))
	pass()
	pass()
	if got := e.scalar(`SELECT luma_event_id FROM luma_links WHERE event_id = ?`, id); got != "evt-right" || mock.Called("POST /v1/events/update") != 0 {
		t.Fatalf("linked to %v, %d updates", got, mock.Called("POST /v1/events/update"))
	}
}
