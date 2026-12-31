package api

import (
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
)

// Agent and service-token requests are refused when a trusted proxy says they came over plain
// http, and only then.
func TestAgentRequestsNeedHTTPS(t *testing.T) {
	t.Parallel()
	_, proxies, _ := net.ParseCIDR("172.31.250.0/28")
	secure := newEnv(t, func(c *Config) { c.AppURL, c.TrustedProxies = "https://officers.example.org", []*net.IPNet{proxies} })
	local := newEnv(t) // APP_URL is http://localhost:8090, and loopback is trusted
	const proxy, stranger = "172.31.250.3", "192.0.2.1"
	send := func(e *testEnv, method, path, peer string, headers map[string]string) reply {
		return e.do(method, path, map[string]any{}, actor{remote: peer + ":41000", headers: headers})
	}
	http1 := map[string]string{"X-Forwarded-Proto": "http", "X-Forwarded-For": "203.0.113.9"}
	routes := []struct{ method, path string }{
		{"POST", "/mcp"}, {"POST", "/mcp/"}, {"GET", "/mcp"}, {"POST", "/oauth/token"}, {"POST", "/oauth/register"},
		{"GET", "/api/agent/jobs"}, {"POST", "/api/ingest/luma"}, {"POST", "/api/ingest/buildspace-launchpad"}, {"POST", "/api/bot/settings/current"},
	}
	refused := func(r reply) bool {
		return r.Status == http.StatusBadRequest && strings.Contains(string(r.Raw), "https only")
	}
	for _, rt := range routes {
		if r := send(secure, rt.method, rt.path, proxy, http1); !refused(r) || r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s over http: %d %s", rt.method, rt.path, r.Status, r.Raw)
		}
		for name, r := range map[string]reply{
			"over https":             send(secure, rt.method, rt.path, proxy, map[string]string{"X-Forwarded-Proto": "https"}),
			"no header":              send(secure, rt.method, rt.path, proxy, nil),
			"https then an http hop": send(secure, rt.method, rt.path, proxy, map[string]string{"X-Forwarded-Proto": "http", "Cf-Visitor": `{"scheme":"https"}`}),
			"not a trusted proxy":    send(secure, rt.method, rt.path, stranger, http1),
			"local server":           send(local, rt.method, rt.path, "127.0.0.1", http1),
		} {
			if refused(r) {
				t.Errorf("%s %s, %s: refused", rt.method, rt.path, name)
			}
		}
	}
	if r := send(secure, "POST", "/mcp", proxy, map[string]string{"X-Forwarded-Proto": "http", "Cf-Visitor": `{"scheme":"http"}`}); !refused(r) {
		t.Errorf("Cf-Visitor http: %d %s", r.Status, r.Raw)
	}
	// Every route that only a service token opens, those added later too; without one it gives nothing over https.
	tokenRoutes := 0
	for pattern, n := range secure.srv.routes(http.NewServeMux()) {
		if n.by != byToken {
			continue
		}
		tokenRoutes++
		method, path, _ := strings.Cut(pattern, " ")
		if r := send(secure, method, path, proxy, http1); !refused(r) {
			t.Errorf("%s over http: %d %s", pattern, r.Status, r.Raw)
		}
		if r := send(secure, method, path, proxy, map[string]string{"X-Forwarded-Proto": "https"}); r.Status != http.StatusUnauthorized {
			t.Errorf("%s over https without a token: %d %s", pattern, r.Status, r.Raw)
		}
	}
	if tokenRoutes < 20 {
		t.Errorf("only %d service token routes", tokenRoutes)
	}
	// Discovery, health and pages carry no token.
	for _, path := range []string{"/api/health", "/.well-known/oauth-protected-resource", "/robots.txt"} {
		if r := secure.get(path, actor{remote: proxy + ":41000", headers: http1}); r.Status != http.StatusOK {
			t.Errorf("GET %s over http: %d %s", path, r.Status, r.Raw)
		}
	}
}

// A batch stops when its connection is revoked while it runs.
func TestMCPBatchStopsWhenDisconnected(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, tok := connectAgent(t, e, "user-priya", "Agent")
	add := func(id int) map[string]any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": map[string]any{"name": "create_contact",
			"arguments": map[string]any{"body": map[string]any{"name": "Batch Contact", "types": []string{"speaker"}}}}}
	}
	before := e.scalar("SELECT count(*) FROM contacts").(int64)
	e.exec("CREATE TRIGGER disconnect AFTER INSERT ON contacts BEGIN UPDATE oauth_grants SET revoked_at = 1; END")
	r := e.post("/mcp", []any{add(1), add(2), map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/list"}}, bearer(tok.str("access_token")))
	if n := e.scalar("SELECT count(*) FROM contacts").(int64); n != before+1 {
		t.Fatalf("%d contacts added, want 1: %s", n-before, r.Raw)
	}
	if !strings.Contains(string(r.Raw), "no longer connected") || !strings.Contains(string(r.Raw), `"tools":[]`) {
		t.Fatalf("answers after the disconnect: %s", r.Raw)
	}
}

// Tools that email people, or can make the server do so, say so in openWorldHint.
func TestMCPToolsThatEmailAreOpenWorld(t *testing.T) {
	t.Parallel()
	emails := map[string]bool{"orgcal_create": true, "orgcal_update": true, "orgcal_delete": true, "create_event": true, "update_event": true,
		"delete_event": true, "import_event_csv": true, "invite_launchpad_builders": true, "invite_launchpad_mentor": true, "resend_launchpad_invite": true}
	for _, tool := range mcpTools {
		if got := strings.Contains(string(tool.Annotations), `"openWorldHint": true`); got != emails[tool.Name] {
			t.Errorf("%s: openWorldHint %v", tool.Name, got)
		}
		if emails[tool.Name] != strings.Contains(tool.Description, "outside the club") {
			t.Errorf("%s: %q", tool.Name, tool.Description)
		}
		delete(emails, tool.Name)
	}
	if len(emails) != 0 {
		t.Errorf("no such tools: %v", emails)
	}
}

// A refusal leaves one line per route in ten seconds, without the headers' text or the caller.
func TestPlainHTTPRefusalIsLogged(t *testing.T) {
	t.Parallel()
	var logs syncBuffer
	e := newEnv(t, func(c *Config) {
		c.AppURL, c.Log = "https://officers.example.org", slog.New(slog.NewTextHandler(&logs, nil))
	})
	send := func(path, visitor string) {
		t.Helper()
		headers := map[string]string{"X-Forwarded-Proto": "http", "X-Forwarded-For": "203.0.113.9", "Authorization": "Bearer sample-token"}
		if visitor != "" {
			headers["Cf-Visitor"] = visitor
		}
		expectStatus(t, path, e.do("POST", path, map[string]any{}, actor{remote: "127.0.0.1:41000", headers: headers}), 400)
	}
	lines := func() int { return strings.Count(logs.String(), "came over plain http") }
	send("/mcp", `{"scheme":"http"}`)
	send("/mcp", "")
	send("/api/agent/one", "sample-text")
	send("/api/agent/two", "")
	if lines() != 2 {
		t.Fatalf("%d lines, want 2:\n%s", lines(), logs.String())
	}
	e.clock = e.clock.Add(refusalLogEvery)
	send("/mcp", "")
	for _, want := range []string{"path=/mcp forwarded_proto=http cf_visitor=http suppressed=0", "path=/api/agent/one forwarded_proto=http cf_visitor=other suppressed=0", "path=/mcp forwarded_proto=http cf_visitor=none suppressed=1"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("no %q:\n%s", want, logs.String())
		}
	}
	for _, secret := range []string{"sample-token", "sample-text", "203.0.113.9"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("the log holds %q", secret)
		}
	}
}
