package api

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestAdminAgentConnections(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cid, tok := connectAgent(t, e, "user-priya", "Claude Code")
	id := e.mustOK(e.get("/api/me/agents", e.officer())).str("agents", 0, "id")
	for _, who := range []actor{e.officer(), e.director()} {
		expectStatus(t, "list requires manage_connections", e.get("/api/admin/agents", who), 403)
		expectStatus(t, "revoke requires manage_connections", e.do("DELETE", "/api/admin/agents/"+id, nil, who), 403)
	}
	e.mustOK(e.do("PUT", "/api/subteams/team-coordination/permissions/manage_connections", nil, e.owner()))
	_, adminTok := connectAgent(t, e, "user-director", "Admin agent")
	if r := mcpRPC(e, adminTok.str("access_token"), "tools/call", map[string]any{"name": "list_all_agent_connections"}); r.Error == nil {
		t.Fatal("admin agent management exposed to MCP")
	}
	for _, who := range []actor{e.director(), e.owner()} {
		list := e.mustOK(e.get("/api/admin/agents", who))
		var found bool
		for _, item := range list.list("agents") {
			a := item.(map[string]any)
			if a["id"] != id {
				continue
			}
			found = true
			if a["user"].(map[string]any)["id"] != "user-priya" || a["clientName"] != "Claude Code" || a["scopes"].([]any)[0] != "dashboard" || a["connectedAt"] == nil || a["lastUsedAt"] != nil {
				t.Fatalf("admin metadata: %s", list.Raw)
			}
		}
		if !found {
			t.Fatalf("other user's grant missing: %s", list.Raw)
		}
		if strings.Contains(string(list.Raw), "accessHash") || strings.Contains(string(list.Raw), "refreshHash") {
			t.Fatal("token hashes leaked")
		}
	}
	expectStatus(t, "personal disconnect remains owner only", e.do("DELETE", "/api/me/agents/"+id, nil, e.director()), 404)
	e.mustOK(e.do("DELETE", "/api/admin/agents/"+id, nil, e.director()))
	var actorID, before string
	if err := e.db.R.QueryRow(`SELECT actor_user_id, before_json FROM audit_log WHERE action = 'agent.revoked' AND entity_id = ?`, id).Scan(&actorID, &before); err != nil {
		t.Fatal(err)
	}
	var target map[string]any
	if err := json.Unmarshal([]byte(before), &target); err != nil {
		t.Fatal(err)
	}
	if actorID != "user-director" || target["userId"] != "user-priya" || target["userName"] == "" || target["client"] != "Claude Code" {
		t.Fatalf("audit: %s %s", actorID, before)
	}
	expectStatus(t, "revoked access", e.get("/api/me", bearer(tok.str("access_token"))), 401)
	expectStatus(t, "revoked refresh", e.do("POST", "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok.str("refresh_token")}, "client_id": {cid}}, loopback(anon)), 400)
	expectStatus(t, "already revoked", e.do("DELETE", "/api/admin/agents/"+id, nil, e.director()), 404)
	expectStatus(t, "unknown", e.do("DELETE", "/api/admin/agents/missing", nil, e.director()), 404)
	if len(e.mustOK(e.get("/api/me/agents", e.officer())).list("agents")) != 0 {
		t.Fatal("revoked grant still listed")
	}
}

func TestAdminAgentRevokeReloadsPermissionAtCommit(t *testing.T) {
	e := newEnv(t)
	e.mustOK(e.do("PUT", "/api/subteams/team-coordination/permissions/manage_connections", nil, e.owner()))
	connectAgent(t, e, "user-priya", "Keep this agent")
	id := e.mustOK(e.get("/api/me/agents", e.officer())).str("agents", 0, "id")
	r := pausedDirectorRequest(t, e, "DELETE", "/api/admin/agents/"+id, nil, func() {
		e.exec(`DELETE FROM team_permissions WHERE subteam_id='team-coordination' AND permission='manage_connections'`)
	})
	expectStatus(t, "permission removed before commit", r, 403)
	if n := len(e.mustOK(e.get("/api/me/agents", e.officer())).list("agents")); n != 1 {
		t.Fatal("stale permission revoked grant")
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='agent.revoked' AND entity_id=?`, id); n != int64(0) {
		t.Fatal("stale permission wrote success audit")
	}
}

func TestAdminAgentsExcludeExpiredAndRevoked(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustOK(e.do("PUT", "/api/subteams/team-coordination/permissions/manage_connections", nil, e.owner()))
	connectAgent(t, e, "user-priya", "Expired")
	id := e.mustOK(e.get("/api/me/agents", e.officer())).str("agents", 0, "id")
	if _, err := e.db.W.Exec(`UPDATE oauth_grants SET refresh_expires_at = ? WHERE id = ?`, e.clock.UnixMilli(), id); err != nil {
		t.Fatal(err)
	}
	connectAgent(t, e, "user-priya", "Revoked")
	revoked := e.mustOK(e.get("/api/me/agents", e.officer())).str("agents", 0, "id")
	e.mustOK(e.do("DELETE", "/api/me/agents/"+revoked, nil, e.officer()))
	list := e.mustOK(e.get("/api/admin/agents", e.director()))
	if len(list.list("agents")) != 0 {
		t.Fatalf("inactive grants: %s", list.Raw)
	}
}
