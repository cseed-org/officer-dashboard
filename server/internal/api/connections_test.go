package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/files"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
)

// Synthetic values in the real shapes. Each carries SENTINEL so a leak is easy to find.
// They are assembled from pieces so that secret scanners do not take them for real keys.
const (
	connBot       = "MTIzNDU2Nzg5MDEyMzQ1Njc4" + "." + "GsYn3T" + "." + "SENTINELbotTokenSignature0123456789abcd"
	connBotOther  = "MTIzNDU2Nzg5MDEyMzQ1Njc4" + "." + "GsYn3T" + "." + "SENTINELotherBotSignature0123456789abc"
	connHookPath  = "/api/web" + "hooks/123456789012345678/" + "SENTINELwebhookToken0123456789abcdefghijklmnopqrstuvwxyzABCDEFGH"
	connHook      = "https://discord.com" + connHookPath
	connHostPath  = "/api/web" + "hooks/223456789012345678/" + "SENTINELhostWebhook00123456789abcdefghijklmnopqrstuvwxyzABCDEFGH"
	connClientID  = "123456789012-" + "abcdefghijklmnopqrstuvwx" + ".apps.google" + "usercontent.com"
	connSecret    = "GOC" + "SPX-" + "SENTINELnewClientSecret01234"
	connOldSecret = "GOC" + "SPX-" + "SENTINELoldClientSecret01234"
	connRoot      = "0AEl1ClubRootFolder9PVA"
)

// connFake stands in for Discord and Google: every outbound call of the connections
// code goes through it, whatever host it names.
type connFake struct {
	mu          sync.Mutex
	calls       []string
	posts       []string // webhook paths that received a POST
	goodBots    map[string]bool
	goodHooks   map[string]bool
	tokenStatus int
}

func (f *connFake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Host+r.URL.Path)
	answer := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
	switch {
	case r.URL.Host == "discord.com" && r.URL.Path == "/api/v10/users/@me":
		if f.goodBots[strings.TrimPrefix(r.Header.Get("Authorization"), "Bot ")] {
			return answer(200, `{"id":"1","username":"club-bot"}`)
		}
		return answer(401, `{"message":"401: Unauthorized"}`)
	case r.URL.Host == "discord.com" && strings.HasPrefix(r.URL.Path, "/api/webhooks/"):
		if r.Method == http.MethodPost {
			f.posts = append(f.posts, r.URL.Path)
			return answer(204, "")
		}
		if f.goodHooks[r.URL.Path] {
			return answer(200, `{"id":"1"}`)
		}
		return answer(404, `{"message":"Unknown Webhook"}`)
	case r.URL.Host == "oauth2.googleapis.com" && r.URL.Path == "/token":
		if f.tokenStatus != 0 && f.tokenStatus != 200 {
			return answer(f.tokenStatus, `{"error":"invalid_grant"}`)
		}
		return answer(200, `{"access_token":"sa-access","expires_in":3600}`)
	}
	return answer(500, `{}`)
}

func (f *connFake) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

type connEnv struct {
	*testEnv
	fake  *connFake
	dir   string
	logs  *bytes.Buffer
	owner actor
}

// newConnEnv is a server whose managed directory is a temporary directory and whose host
// values are `host`. The clients start as main.go would build them from those values.
func newConnEnv(t *testing.T, host map[string]string, mutate ...func(*Config)) *connEnv {
	t.Helper()
	ce := &connEnv{fake: &connFake{goodBots: map[string]bool{connBot: true}, goodHooks: map[string]bool{connHookPath: true}}, dir: t.TempDir(), logs: &bytes.Buffer{}}
	if host == nil {
		host = map[string]string{}
	}
	ce.testEnv = newEnv(t, append([]func(*Config){func(c *Config) {
		c.Log = slog.New(slog.NewTextHandler(ce.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		c.Notifier = notify.Console{Log: c.Log}
		c.Connections = &Connections{Dir: managed.Dir{Path: ce.dir}, Host: host, BaseFiles: c.Files, HTTP: &http.Client{Transport: ce.fake}}
		if id, secret := host[managed.GoogleClientID], host[managed.GoogleClientSecret]; id != "" && secret != "" {
			c.Google = calendar.NewGoogle(id, secret, "http://localhost:8090/auth/google/callback")
		}
		if token := host[managed.DiscordBotToken]; token != "" {
			c.DM = notify.NewDiscordBot(token)
		}
	}}, mutate...)...)
	ce.h = AccessLog(ce.h, ce.cfg.Log) // as serve wraps it, so the access log is searched too
	ce.owner = ce.as("user-leadership")
	return ce
}

func (ce *connEnv) put(name string, values map[string]any, extra ...any) reply {
	body := map[string]any{"values": values}
	for i := 0; i+1 < len(extra); i += 2 {
		body[extra[i].(string)] = extra[i+1]
	}
	return ce.do("PUT", "/api/settings/connections/"+name, body, ce.owner)
}

func (ce *connEnv) conn(name string) map[string]any {
	ce.t.Helper()
	r := ce.mustOK(ce.get("/api/settings/connections", ce.owner))
	for _, c := range r.list("connections") {
		if m := c.(map[string]any); m["name"] == name {
			return m
		}
	}
	ce.t.Fatalf("connection %s is not listed", name)
	return nil
}

func serviceAccountJSON(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	raw, _ := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "sentinel-sa@club-project.iam.gserviceaccount.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "token_uri": "https://oauth2.googleapis.com/token",
	})
	return string(raw)
}

func TestConnectionsAreOwnerOnlyAndClosedToAgentsAndServices(t *testing.T) {
	ce := newConnEnv(t, nil)
	ce.mustOK(ce.do("PATCH", "/api/admin/users/user-ava", map[string]any{"role": "leadership"}, ce.owner))
	service := bearer(ce.mustOK(ce.post("/api/admin/tokens", map[string]any{"name": "conn-test", "scopes": []string{"agent:jobs"}}, ce.owner)).str("plaintext"))
	calls := []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/settings/connections", nil},
		{"PUT", "/api/settings/connections/discord-bot", map[string]any{"values": map[string]any{"token": connBot}}},
		{"DELETE", "/api/settings/connections/discord-bot", nil},
		{"POST", "/api/settings/connections/discord-bot/test", map[string]any{"values": map[string]any{"token": connBot}}},
	}
	for _, call := range calls {
		for label, who := range map[string]actor{"leadership who is not an owner": ce.as("user-ava"), "director": ce.director(), "officer": ce.officer()} {
			expectStatus(t, label+" "+call.method+" "+call.path, ce.do(call.method, call.path, call.body, who), 403)
		}
		expectStatus(t, "service token "+call.method+" "+call.path, ce.do(call.method, call.path, call.body, service), 401)
		expectStatus(t, "anonymous "+call.method+" "+call.path, ce.do(call.method, call.path, call.body, anon), 401)
	}
	// An agent acting for the owner reaches handlers with the owner as its user: refused.
	mux := http.NewServeMux()
	ce.srv.routes(mux)
	owner, err := ce.db.Read().UserByID(context.Background(), "user-leadership")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range calls {
		var body io.Reader
		if call.body != nil {
			raw, _ := json.Marshal(call.body)
			body = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(call.method, "http://localhost:8090"+call.path, body)
		req = req.WithContext(context.WithValue(req.Context(), principalKey{}, principal{user: owner, agentID: "grant-1"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), "agent") {
			t.Errorf("agent %s %s: %d %s", call.method, call.path, rec.Code, rec.Body)
		}
	}
	if got, _ := os.ReadDir(ce.dir); len(got) != 0 {
		t.Fatalf("a refused caller wrote %v", got)
	}
	if n := ce.fake.count(""); n != 0 {
		t.Fatalf("a refused caller made the dashboard call out %d times", n)
	}
	if n := ce.scalar(`SELECT count(*) FROM audit_log WHERE entity_type='connection'`); n != int64(0) {
		t.Fatalf("audit rows for refused callers: %v", n)
	}
	// None of the routes is an MCP tool.
	raw, err := os.ReadFile("mcp_tools.json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "settings/connections") {
		t.Fatal("a connections route is exposed as an MCP tool")
	}
	expectStatus(t, "unknown connection", ce.put("discord-login", map[string]any{"clientSecret": "x"}), 404)
}

// A saved secret is in no response, no log line, no audit row and no error message; the
// only place it exists is its 0400 file.
func TestConnectionSecretsNeverLeave(t *testing.T) {
	sa := serviceAccountJSON(t)
	ce := newConnEnv(t, nil)
	var seen bytes.Buffer
	note := func(r reply) reply { seen.Write(r.Raw); return r }

	ce.mustOK(note(ce.put("discord-bot", map[string]any{"token": connBot})))
	ce.mustOK(note(ce.put("discord-webhook", map[string]any{"url": connHook})))
	ce.mustOK(note(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret})))
	ce.mustOK(note(ce.put("google-service-account", map[string]any{"key": sa, "driveRootFolderId": connRoot})))
	// Refusals and failures carry the value in the request, and must not echo it.
	expectStatus(t, "malformed token", note(ce.put("discord-bot", map[string]any{"token": "SENTINEL not a token"})), 400)
	expectStatus(t, "rejected token", note(ce.put("discord-bot", map[string]any{"token": connBotOther})), 409)
	expectStatus(t, "webhook on another host", note(ce.put("discord-webhook", map[string]any{"url": "https://evil.example" + connHookPath})), 400)
	expectStatus(t, "not json", note(ce.do("PUT", "/api/settings/connections/discord-bot", `{"values":{"token":"`+connBot+`"`, ce.owner)), 400)
	expectStatus(t, "unknown field", note(ce.put("discord-bot", map[string]any{"token": connBot, "extra": "SENTINEL-extra"})), 400)
	note(ce.mustOK(ce.post("/api/settings/connections/discord-bot/test", map[string]any{"values": map[string]any{"token": connBotOther}}, ce.owner)))
	note(ce.mustOK(ce.post("/api/settings/connections/discord-webhook/test", nil, ce.owner)))
	note(ce.mustOK(ce.get("/api/settings/connections", ce.owner)))
	note(ce.mustOK(ce.get("/api/setup/status", ce.owner)))
	note(ce.mustOK(ce.get("/api/admin/audit?limit=100", ce.owner)))
	note(ce.mustOK(ce.do("DELETE", "/api/settings/connections/discord-bot", nil, ce.owner)))

	var audit bytes.Buffer
	rows, err := ce.db.R.Query(`SELECT action, coalesce(entity_id,''), coalesce(before_json,''), coalesce(after_json,'') FROM audit_log`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a, b, c, d string
		if err := rows.Scan(&a, &b, &c, &d); err != nil {
			t.Fatal(err)
		}
		audit.WriteString(a + b + c + d + "\n")
	}
	for where, text := range map[string]string{"a response": seen.String(), "the log": ce.logs.String(), "the audit log": audit.String()} {
		for _, secret := range []string{"SENTINEL", "PRIVATE KEY", "GOCSPX", connHookPath} {
			if i := strings.Index(text, secret); i >= 0 {
				t.Errorf("%s contains %q: …%s…", where, secret, text[max(0, i-80):min(len(text), i+40)])
			}
		}
	}
	// The log did record the requests and the changes, by name.
	for _, want := range []string{"path=/api/settings/connections/discord-bot", "connection=google-oauth", "connection.updated"} {
		if !strings.Contains(ce.logs.String(), want) {
			t.Errorf("the log lacks %q", want)
		}
	}
	// What is not secret is shown in full.
	if got := ce.conn("google-oauth")["fields"].([]any)[0].(map[string]any); got["value"] != connClientID {
		t.Errorf("client ID field: %v", got)
	}
	if got := ce.conn("google-oauth")["fields"].([]any)[1].(map[string]any); got["value"] != nil || got["set"] != true || got["secret"] != true {
		t.Errorf("client secret field: %v", got)
	}
	if n := ce.scalar(`SELECT count(*) FROM audit_log WHERE action='connection.updated'`); n != int64(4) {
		t.Errorf("connection.updated rows: %v", n)
	}
	if n := ce.scalar(`SELECT count(*) FROM audit_log WHERE action='connection.cleared' AND entity_id='discord-bot' AND actor_user_id='user-leadership'`); n != int64(1) {
		t.Errorf("connection.cleared rows: %v", n)
	}
	// On disk: the fixed names, mode 0400, and the values.
	for name, want := range map[string]string{"discord-webhook-url": connHook, "google-oauth-client-secret": connSecret, "google-oauth-client-id": connClientID, "drive-root-folder-id": connRoot} {
		info, err := os.Lstat(filepath.Join(ce.dir, name))
		if err != nil || info.Mode().Perm() != 0o400 {
			t.Fatalf("%s: %v %v", name, info, err)
		}
		if raw, _ := os.ReadFile(filepath.Join(ce.dir, name)); strings.TrimSpace(string(raw)) != want {
			t.Errorf("%s holds something else", name)
		}
	}
	if entries, _ := os.ReadDir(ce.dir); len(entries) != 5 { // the bot token was removed
		t.Errorf("managed directory holds %d files, want 5", len(entries))
	}
}

func TestConnectionPrecedenceFallbackAndReload(t *testing.T) {
	ce := newConnEnv(t, map[string]string{managed.DiscordBotToken: connBotOther, managed.DiscordWebhookURL: "https://discord.com" + connHostPath})
	ce.srv.applyConnection(connDiscordWebhook, map[string]string{managed.DiscordWebhookURL: "https://discord.com" + connHostPath}, nil) // as built at startup
	notifyOnce := func() string {
		before := len(ce.fake.posts)
		ce.srv.notifier().Notify(context.Background(), notify.Event{Type: "request.submitted", Number: "PR-1", Title: "Pizza"}, "http://localhost/requests/1")
		ce.fake.mu.Lock()
		defer ce.fake.mu.Unlock()
		if len(ce.fake.posts) != before+1 {
			t.Fatalf("the notifier posted %d times", len(ce.fake.posts)-before)
		}
		return ce.fake.posts[len(ce.fake.posts)-1]
	}
	bot := func() string { return ce.srv.dm().(*notify.DiscordBot).Token }

	// Host values in effect, shown as such.
	if c := ce.conn("discord-bot"); c["source"] != "host" || c["state"] != "active" || c["updatedAt"] != nil || c["updatedBy"] != nil {
		t.Fatalf("before: %v", c)
	}
	if bot() != connBotOther || notifyOnce() != connHostPath {
		t.Fatal("the host values are not in effect at the start")
	}

	// A saved value wins at once, with no restart: the next call uses it.
	saved := ce.mustOK(ce.put("discord-bot", map[string]any{"token": connBot}))
	if saved.str("connection", "source") != "dashboard" || saved.at("test", "ok") != true || saved.str("connection", "updatedBy") != "Leadership Lee" && saved.str("connection", "updatedBy") == "" {
		t.Fatalf("saved: %s", saved.Raw)
	}
	if saved.str("connection", "updatedAt") == "" {
		t.Fatalf("no updatedAt: %s", saved.Raw)
	}
	if bot() != connBot {
		t.Fatal("the saved bot token is not in use")
	}
	if r := ce.mustOK(ce.get("/api/invites", ce.owner)); r.at("dmConfigured") != true {
		t.Fatalf("invites do not see the bot: %s", r.Raw)
	}
	ce.mustOK(ce.put("discord-webhook", map[string]any{"url": connHook}))
	if notifyOnce() != connHookPath {
		t.Fatal("notifications still go to the host's webhook")
	}
	if !ce.srv.Alerts().Alert(context.Background(), "conn-test", "test alert") || ce.fake.posts[len(ce.fake.posts)-1] != connHookPath {
		t.Fatal("alerts did not follow the saved webhook")
	}

	// A new server over the same directory starts with the saved values (main.go resolves
	// them the same way: managed file first).
	values, fromDashboard := ce.srv.connValues()
	if values[managed.DiscordBotToken] != connBot || fromDashboard[managed.DiscordBotToken].IsZero() {
		t.Fatal("the saved value does not win over the host's")
	}

	// Removing falls back to the host value, again at once.
	cleared := ce.mustOK(ce.do("DELETE", "/api/settings/connections/discord-bot", nil, ce.owner))
	if cleared.str("connection", "source") != "host" || bot() != connBotOther {
		t.Fatalf("after remove: %s, bot in use is the saved one: %v", cleared.Raw, bot() == connBot)
	}
	ce.mustOK(ce.do("DELETE", "/api/settings/connections/discord-webhook", nil, ce.owner))
	if notifyOnce() != connHostPath {
		t.Fatal("after remove, notifications do not use the host's webhook")
	}
	// Removing again is harmless.
	ce.mustOK(ce.do("DELETE", "/api/settings/connections/discord-bot", nil, ce.owner))

	// With no host value, removing turns the client off.
	bare := newConnEnv(t, nil)
	if bare.srv.dm() != nil || bare.conn("discord-bot")["source"] != "none" || bare.conn("discord-bot")["state"] != "unset" {
		t.Fatal("a bot is configured from nothing")
	}
	bare.mustOK(bare.put("discord-bot", map[string]any{"token": connBot}))
	if bare.srv.dm() == nil {
		t.Fatal("saving did not turn invite DMs on")
	}
	bare.mustOK(bare.do("DELETE", "/api/settings/connections/discord-bot", nil, bare.owner))
	if bare.srv.dm() != nil {
		t.Fatal("removing did not turn invite DMs off")
	}
	if r := bare.mustOK(bare.get("/api/invites", bare.owner)); r.at("dmConfigured") != false {
		t.Fatalf("invites still see a bot: %s", r.Raw)
	}
}

func TestConnectionTestsAndSaveAnyway(t *testing.T) {
	ce := newConnEnv(t, nil)
	test := func(name string, values map[string]any) reply {
		var body any
		if values != nil {
			body = map[string]any{"values": values}
		}
		return ce.mustOK(ce.post("/api/settings/connections/"+name+"/test", body, ce.owner))
	}
	if r := test("discord-bot", map[string]any{"token": connBot}); r.at("ok") != true {
		t.Fatalf("good bot: %s", r.Raw)
	}
	if r := test("discord-bot", map[string]any{"token": connBotOther}); r.at("ok") != false || !strings.Contains(r.str("message"), "rejected") {
		t.Fatalf("bad bot: %s", r.Raw)
	}
	if r := test("discord-bot", nil); r.at("ok") != false || !strings.Contains(r.str("message"), "not set") {
		t.Fatalf("active bot when unset: %s", r.Raw)
	}
	// The webhook test reads the webhook and never posts to it.
	if r := test("discord-webhook", map[string]any{"url": connHook}); r.at("ok") != true {
		t.Fatalf("good webhook: %s", r.Raw)
	}
	if ce.fake.count("GET discord.com"+connHookPath) != 1 || len(ce.fake.posts) != 0 {
		t.Fatalf("webhook test calls: %v, posts %v", ce.fake.calls, ce.fake.posts)
	}
	if r := test("discord-webhook", map[string]any{"url": "https://discord.com" + connHostPath}); r.at("ok") != false {
		t.Fatalf("unknown webhook: %s", r.Raw)
	}
	// The OAuth client is checked for shape only, and says so; nothing is called.
	before := ce.fake.count("")
	if r := test("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}); r.at("ok") != true || !strings.Contains(r.str("message"), "reconnect a Google account") {
		t.Fatalf("oauth: %s", r.Raw)
	}
	if ce.fake.count("") != before {
		t.Fatal("the OAuth client test called out")
	}
	sa := serviceAccountJSON(t)
	if r := test("google-service-account", map[string]any{"key": sa, "driveRootFolderId": connRoot}); r.at("ok") != true || ce.fake.count("POST oauth2.googleapis.com/token") != 1 {
		t.Fatalf("service account: %s", r.Raw)
	}
	ce.fake.tokenStatus = 400
	if r := test("google-service-account", map[string]any{"key": sa, "driveRootFolderId": connRoot}); r.at("ok") != false || !strings.Contains(r.str("message"), "rejected") {
		t.Fatalf("rejected service account: %s", r.Raw)
	}

	ce.clock = ce.clock.Add(time.Minute) // a new rate-limit window
	// Shapes are strict, and "save anyway" does not bypass them.
	for label, c := range map[string]struct {
		name   string
		values map[string]any
	}{
		"webhook over http":           {"discord-webhook", map[string]any{"url": "http://discord.com" + connHookPath}},
		"webhook on a lookalike":      {"discord-webhook", map[string]any{"url": "https://discord.com.evil.example" + connHookPath}},
		"webhook with credentials":    {"discord-webhook", map[string]any{"url": "https://user@discord.com" + connHookPath}},
		"webhook with a port":         {"discord-webhook", map[string]any{"url": "https://discord.com:8443" + connHookPath}},
		"webhook path traversal":      {"discord-webhook", map[string]any{"url": "https://discord.com/api/webhooks/../users/@me"}},
		"a user account key":          {"google-service-account", map[string]any{"key": `{"type":"authorized_user","client_id":"x"}`, "driveRootFolderId": connRoot}},
		"a key with another token":    {"google-service-account", map[string]any{"key": strings.Replace(sa, "https://oauth2.googleapis.com/token", "https://evil.example/token", 1), "driveRootFolderId": connRoot}},
		"a key without a private key": {"google-service-account", map[string]any{"key": `{"type":"service_account","client_email":"a@b.iam.gserviceaccount.com","private_key":"nope"}`, "driveRootFolderId": connRoot}},
		"a folder address":            {"google-service-account", map[string]any{"key": sa, "driveRootFolderId": "https://drive.google.com/drive/folders/abc"}},
		"a client id from elsewhere":  {"google-oauth", map[string]any{"clientId": "my-client", "clientSecret": connSecret}},
		"a missing secret":            {"google-oauth", map[string]any{"clientId": connClientID}},
	} {
		expectStatus(t, label, ce.put(c.name, c.values, "force", true), 400)
	}

	ce.clock = ce.clock.Add(time.Minute)
	// A failed test refuses the save and changes nothing, unless the owner confirms.
	refused := ce.put("discord-bot", map[string]any{"token": connBotOther})
	expectStatus(t, "failed test", refused, 409)
	if refused.str("error", "details", "reason") != "test_failed" || refused.at("error", "details", "test", "ok") != false {
		t.Fatalf("refusal: %s", refused.Raw)
	}
	if entries, _ := os.ReadDir(ce.dir); len(entries) != 0 || ce.srv.dm() != nil {
		t.Fatal("a refused save changed something")
	}
	forced := ce.mustOK(ce.put("discord-bot", map[string]any{"token": connBotOther}, "force", true))
	if forced.at("test", "ok") != false || forced.str("connection", "source") != "dashboard" || ce.srv.dm() == nil {
		t.Fatalf("save anyway: %s", forced.Raw)
	}
	if n := ce.scalar(`SELECT count(*) FROM audit_log WHERE action='connection.updated' AND after_json LIKE '%savedAfterFailedTest%'`); n != int64(1) {
		t.Fatalf("the forced save is not marked in the audit log: %v", n)
	}
	// The saved one can be tested afterwards.
	if r := test("discord-bot", nil); r.at("ok") != false {
		t.Fatalf("active bad bot: %s", r.Raw)
	}
}

func TestConnectionTestsAreRateLimited(t *testing.T) {
	ce := newConnEnv(t, nil)
	body := map[string]any{"values": map[string]any{"token": connBot}}
	for i := 0; i < connectionTestsPerMinute; i++ {
		ce.mustOK(ce.post("/api/settings/connections/discord-bot/test", body, ce.owner))
	}
	limited := ce.post("/api/settings/connections/discord-bot/test", body, ce.owner)
	expectStatus(t, "over the limit", limited, 429)
	if limited.Header.Get("Retry-After") == "" || limited.str("error", "code") != "rate_limited" {
		t.Fatalf("429 without Retry-After: %s", limited.Raw)
	}
	expectStatus(t, "saving draws on the same budget", ce.put("discord-bot", map[string]any{"token": connBot}), 429)
	if n := ce.fake.count("GET discord.com/api/v10/users/@me"); n != connectionTestsPerMinute {
		t.Fatalf("Discord was called %d times", n)
	}
	ce.clock = ce.clock.Add(time.Minute)
	ce.mustOK(ce.post("/api/settings/connections/discord-bot/test", body, ce.owner))
}

// An install without the writable directory (made before it existed, or not started with
// compose.cloudflare.yml): the server runs, the page is read-only and names the commands.
func TestConnectionsWithoutAWritableDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "not-mounted")
	cases := map[string]*Connections{
		"no connections config": nil,
		"directory not set":     {Host: map[string]string{managed.DiscordBotToken: connBot}},
		"directory missing":     {Dir: managed.Dir{Path: missing}, Host: map[string]string{managed.DiscordBotToken: connBot}},
	}
	if os.Getuid() != 0 {
		ro := t.TempDir()
		if err := os.Chmod(ro, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(ro, 0o700) })
		cases["directory owned by someone else"] = &Connections{Dir: managed.Dir{Path: ro}, Host: map[string]string{managed.DiscordBotToken: connBot}}
	}
	for label, cn := range cases {
		e := newEnv(t, func(c *Config) {
			c.Connections = cn
			if cn != nil {
				c.DM = notify.NewDiscordBot(cn.Host[managed.DiscordBotToken])
			}
		})
		owner := e.as("user-leadership")
		list := e.mustOK(e.get("/api/settings/connections", owner))
		if list.at("writable") != false || !strings.Contains(list.str("readOnlyReason"), "cannot save keys") {
			t.Fatalf("%s: %s", label, list.Raw)
		}
		commands := list.list("enableCommands")
		if len(commands) != 3 || !strings.Contains(commands[1].(string), "scripts/setup host --yes") || !strings.Contains(commands[2].(string), "compose.cloudflare.yml up -d dashboard") {
			t.Fatalf("%s: commands %v", label, commands)
		}
		if len(list.list("connections")) != 4 {
			t.Fatalf("%s: %d connections listed", label, len(list.list("connections")))
		}
		if cn != nil {
			if first := list.list("connections")[0].(map[string]any); first["source"] != "host" || first["state"] != "active" {
				t.Errorf("%s: the host's bot token is not shown: %v", label, first)
			}
		}
		for _, r := range []reply{
			e.do("PUT", "/api/settings/connections/discord-bot", map[string]any{"values": map[string]any{"token": connBot}, "force": true}, owner),
			e.do("DELETE", "/api/settings/connections/discord-bot", nil, owner),
		} {
			expectStatus(t, label+": write", r, 503)
			if r.str("error", "code") != "not_configured" || !strings.Contains(r.str("error", "message"), "On the host") || len(r.list("error", "details", "enableCommands")) != 3 {
				t.Fatalf("%s: %s", label, r.Raw)
			}
		}
		if _, err := os.Stat(missing); !os.IsNotExist(err) {
			t.Fatalf("%s: the server created the directory", label)
		}
	}
}

// Stored Google tokens are sealed with a key derived from the OAuth client secret.
// Replacing the secret seals every stored token again in the same transaction, so the
// accounts stay connected, now and after a restart; a failed save changes nothing.
func TestReplacingTheGoogleClientSecretKeepsStoredTokens(t *testing.T) {
	saved := resealGrace
	resealGrace = time.Hour // the later sweep is exercised by hand below
	t.Cleanup(func() { resealGrace = saved })
	ce := newConnEnv(t, map[string]string{managed.GoogleClientID: connClientID, managed.GoogleClientSecret: connOldSecret})
	ctx := context.Background()
	old := calendar.NewSealer(connOldSecret)
	access, expires := old.Seal("user-access"), ce.clock.Add(time.Hour).UnixMilli()
	err := ce.db.Write(ctx, func(q *store.Queries) error {
		if err := q.SaveGoogleToken(ctx, store.GoogleToken{UserID: "user-priya", SealedRefresh: old.Seal("user-refresh"), SealedAccess: &access, AccessExpires: &expires, ConnectedAt: ce.clock.UnixMilli()}); err != nil {
			return err
		}
		// A connected account without a cached access token.
		if err := q.SaveGoogleToken(ctx, store.GoogleToken{UserID: "user-marcus", SealedRefresh: old.Seal("marcus-refresh"), ConnectedAt: ce.clock.UnixMilli()}); err != nil {
			return err
		}
		if err := q.SaveOrgGoogleAccount(ctx, store.OrgGoogleAccount{Subject: "org", Email: "org@example.org", SealedRefresh: old.Seal("org-refresh"), SealedAccess: old.Seal("org-access"), ExpiresAt: expires}); err != nil {
			return err
		}
		return q.ConnectDriveGoogle(ctx, store.DriveGoogleAccount{Subject: "drive", Email: "drive@example.org", SealedRefresh: old.Seal("drive-refresh"), SealedAccess: old.Seal("drive-access"), ExpiresAt: expires, ConnectedAt: ce.clock.UnixMilli()})
	})
	if err != nil {
		t.Fatal(err)
	}
	type sealed struct{ label, value, plain string }
	stored := func() []sealed {
		t.Helper()
		q := ce.db.Read()
		u, err := q.GoogleTokenFor(ctx, "user-priya")
		if err != nil {
			t.Fatal(err)
		}
		m, err := q.GoogleTokenFor(ctx, "user-marcus")
		if err != nil {
			t.Fatal(err)
		}
		org, err := q.OrgGoogleAccount(ctx)
		if err != nil {
			t.Fatal(err)
		}
		drive, err := q.DriveGoogleAccount(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if m.SealedAccess != nil && *m.SealedAccess != "" {
			t.Fatalf("an absent access token became %q", *m.SealedAccess)
		}
		return []sealed{
			{"officer refresh", u.SealedRefresh, "user-refresh"}, {"officer access", *u.SealedAccess, "user-access"},
			{"second officer refresh", m.SealedRefresh, "marcus-refresh"},
			{"org refresh", org.SealedRefresh, "org-refresh"}, {"org access", org.SealedAccess, "org-access"},
			{"drive refresh", drive.SealedRefresh, "drive-refresh"}, {"drive access", drive.SealedAccess, "drive-access"},
		}
	}
	opens := func(s *calendar.Sealer, want bool) {
		t.Helper()
		for _, v := range stored() {
			plain, err := s.Open(v.value)
			if want && (err != nil || plain != v.plain) {
				t.Errorf("%s does not open: %v", v.label, err)
			}
			if !want && err == nil {
				t.Errorf("%s still opens under the other secret", v.label)
			}
		}
	}
	before := stored()

	// A save that fails changes nothing: not the tokens, not the files, not the client.
	if _, err := ce.db.W.Exec(`CREATE TRIGGER fail_conn_audit BEFORE INSERT ON audit_log WHEN NEW.action='connection.updated' BEGIN SELECT RAISE(ABORT,'constraint: test audit failure'); END;`); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, "failed audit", ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}), 409)
	if _, err := ce.db.W.Exec(`DROP TRIGGER fail_conn_audit`); err != nil {
		t.Fatal(err)
	}
	// The file cannot be written: the re-sealing already done in the transaction rolls back.
	if err := os.Mkdir(filepath.Join(ce.dir, "google-oauth-client-secret"), 0o700); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, "failed file write", ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}), 500)
	if err := os.Remove(filepath.Join(ce.dir, "google-oauth-client-secret")); err != nil {
		t.Fatal(err)
	}
	for i, v := range stored() {
		if v.value != before[i].value {
			t.Fatalf("%s changed although the save failed", v.label)
		}
	}
	if entries, _ := os.ReadDir(ce.dir); len(entries) != 0 {
		t.Fatalf("a failed save left files: %v", entries)
	}
	if ce.srv.google().ClientSecret != connOldSecret {
		t.Fatal("a failed save changed the client in use")
	}
	opens(ce.srv.sealer(), true)

	// The real replacement.
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}))
	if ce.srv.google().ClientSecret != connSecret {
		t.Fatal("the new secret is not in use")
	}
	opens(ce.srv.sealer(), true)                // the running server
	opens(calendar.NewSealer(connSecret), true) // a server started afterwards, which knows only the new secret
	opens(old, false)
	if c := ce.conn("google-oauth"); c["source"] != "dashboard" || c["state"] != "active" {
		t.Fatalf("after replace: %v", c)
	}
	// The calendar status still reports the officer as connected.
	if r := ce.mustOK(ce.get("/api/me/calendar", ce.officer())); r.at("google", "configured") != true {
		t.Fatalf("calendar status: %s", r.Raw)
	}

	// A token refresh that started under the old secret and is written after the change is
	// still readable by the running server, and the later sweep seals it under the new key.
	late := old.Seal("late-access")
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		return q.UpdateGoogleAccess(ctx, "user-priya", late, expires)
	}); err != nil {
		t.Fatal(err)
	}
	if plain, err := ce.srv.sealer().Open(late); err != nil || plain != "late-access" {
		t.Fatalf("a token written under the old secret after the change is unreadable: %v", err)
	}
	ce.srv.resealSweep(ce.srv.sealer())
	u, _ := ce.db.Read().GoogleTokenFor(ctx, "user-priya")
	if plain, err := calendar.NewSealer(connSecret).Open(*u.SealedAccess); err != nil || plain != "late-access" {
		t.Fatalf("the sweep did not seal the late token under the new secret: %v", err)
	}

	// Removing the saved client falls back to the host's secret, and seals back to it.
	ce.mustOK(ce.do("DELETE", "/api/settings/connections/google-oauth", nil, ce.owner))
	if ce.srv.google().ClientSecret != connOldSecret {
		t.Fatal("the host secret is not back in use")
	}
	u, _ = ce.db.Read().GoogleTokenFor(ctx, "user-priya")
	if plain, err := old.Open(u.SealedRefresh); err != nil || plain != "user-refresh" {
		t.Fatalf("after falling back, the token is not sealed under the host secret: %v", err)
	}
}

func TestServiceAccountConnectionSwitchesTheFileStore(t *testing.T) {
	ce := newConnEnv(t, nil)
	ctx := context.Background()
	if _, err := ce.srv.Drive(ctx); err == nil {
		t.Fatal("a Drive exists before any key is saved")
	}
	if kind := ce.srv.storageKind(ctx); kind != "local" {
		t.Fatalf("store before: %q", kind)
	}
	sa := serviceAccountJSON(t)
	saved := ce.mustOK(ce.put("google-service-account", map[string]any{"key": sa, "driveRootFolderId": connRoot}))
	fields := saved.list("connection", "fields")
	if key := fields[0].(map[string]any); key["value"] != nil || key["set"] != true {
		t.Fatalf("the key field shows a value: %v", key)
	}
	if root := fields[1].(map[string]any); root["value"] != connRoot {
		t.Fatalf("the root folder is not shown: %v", root)
	}
	d, err := ce.srv.Drive(ctx)
	if err != nil || d.RootID() != connRoot {
		t.Fatalf("Drive after save: %v %v", d, err)
	}
	if kind := ce.srv.storageKind(ctx); kind != "drive" || ce.srv.driveRootEnv() != connRoot {
		t.Fatalf("store after save: %q, root %q", kind, ce.srv.driveRootEnv())
	}
	ce.mustOK(ce.do("DELETE", "/api/settings/connections/google-service-account", nil, ce.owner))
	if _, err := ce.srv.Drive(ctx); err != files.ErrNotConnected {
		t.Fatalf("Drive after remove: %v", err)
	}
	if kind := ce.srv.storageKind(ctx); kind != "local" || ce.srv.driveRootEnv() != "" {
		t.Fatalf("store after remove: %q, root %q", kind, ce.srv.driveRootEnv())
	}
}
