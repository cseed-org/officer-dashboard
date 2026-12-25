package api

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRegistrationRetryResponse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := actor{remote: "203.0.113.1:4000"}
	body := map[string]any{"redirect_uris": []string{testRedirect}}
	for range 5 {
		expectStatus(t, "register", e.post("/oauth/register", body, a), 201)
	}
	r := e.post("/oauth/register", body, a)
	expectStatus(t, "limited", r, 429)
	if r.str("error") != "temporarily_unavailable" || r.Header.Get("Retry-After") == "" || !strings.Contains(r.Header.Get("Access-Control-Expose-Headers"), "Retry-After") {
		t.Fatalf("retry response: %s %s", r.Raw, r.Header.Get("Access-Control-Expose-Headers"))
	}
	expectStatus(t, "another address", e.post("/oauth/register", body, actor{remote: "203.0.113.2:4000"}), 201)
	expectStatus(t, "sign-in keeps its own budget", e.post("/oauth/token", url.Values{"grant_type": {"authorization_code"}}, a), 400)
}

func TestRegistrationSize(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for name, uris := range map[string][]string{
		"total":   {"https://a.example/" + strings.Repeat("x", 1100), "https://b.example/" + strings.Repeat("x", 1100)},
		"escaped": {"https://a.example/?" + strings.Repeat("&", 400)}, // stored as \u0026
	} {
		r := e.post("/oauth/register", map[string]any{"redirect_uris": uris}, loopback(anon))
		if r.Status != 400 || r.str("error") != "invalid_redirect_uri" {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
}

func TestAgentDatabaseErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, table string
		call        func(e *testEnv, client, access, refresh, rotated string) reply
	}{
		{"access token", "users", func(e *testEnv, _, access, _, _ string) reply {
			return e.post("/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}, bearer(access))
		}},
		{"refresh token", "users", func(e *testEnv, _, _, refresh, _ string) reply {
			return e.post("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}, loopback(anon))
		}},
		{"rotated token", "oauth_refresh_history", func(e *testEnv, _, _, _, rotated string) reply {
			return e.post("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rotated}}, loopback(anon))
		}},
		{"authorize", "oauth_clients", func(e *testEnv, client, _, _, _ string) reply {
			return e.get("/oauth/authorize?client_id="+client, e.as("user-priya"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			client, first := connectAgent(t, e, "user-priya", "Agent")
			next := e.mustOK(e.post("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {first.str("refresh_token")}}, loopback(anon)))
			e.exec("ALTER TABLE " + tc.table + " RENAME TO unavailable")
			expectStatus(t, tc.name, tc.call(e, client, next.str("access_token"), next.str("refresh_token"), first.str("refresh_token")), 500)
		})
	}
	e := newEnv(t)
	_, tok := connectAgent(t, e, "user-priya", "Agent")
	e.exec("ALTER TABLE team_permissions RENAME TO unavailable")
	for method, params := range map[string]any{"tools/list": nil, "tools/call": map[string]any{"name": "whoami"}} {
		if r := mcpRPC(e, tok.str("access_token"), method, params); r.Error["code"] != float64(-32603) {
			t.Errorf("%s: %d %s", method, r.Status, r.Raw)
		}
	}
}

func TestIssuerMetadata(t *testing.T) {
	t.Parallel()
	r := newEnv(t).get("/.well-known/oauth-authorization-server", anon)
	if r.at("authorization_response_iss_parameter_supported") != true {
		t.Fatal("issuer support missing")
	}
}

func TestAgentLifetime(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, tok := connectAgent(t, e, "user-priya", "Agent")
	e.exec("UPDATE oauth_grants SET created_at = ?", e.clock.Add(-180*24*time.Hour+time.Minute).UnixMilli())
	refresh := func(r reply) reply {
		return e.post("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {r.str("refresh_token")}}, loopback(anon))
	}
	last := e.mustOK(refresh(tok))
	if got := last.num("expires_in"); got != 60 {
		t.Errorf("last token lasts %d seconds", got)
	}
	e.clock = e.clock.Add(time.Minute)
	if got := mcpRPC(e, last.str("access_token"), "ping", nil).Status; got != 401 {
		t.Errorf("access at deadline: %d", got)
	}
	if r := refresh(last); r.Status != 400 || r.str("error") != "invalid_grant" {
		t.Errorf("refresh at deadline: %d", r.Status)
	}
}
