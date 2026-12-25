package api

import (
	"context"
	"slices"
	"testing"

	"officerdashboard/internal/store"
)

// Every permission change applies on the very next request of
// an already signed-in person, and the X-Perm-Version header tells their open tab.

func permOf(t *testing.T, r reply) string {
	t.Helper()
	v := r.Header.Get(permVersionHeader)
	if v == "" {
		t.Fatalf("no %s header on a signed-in response (status %d)", permVersionHeader, r.Status)
	}
	return v
}

func TestTeamPermissionChangesApplyOnTheNextRequestWithoutSigningOut(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.owner()
	officer := e.officer()
	base := e.mustOK(e.get("/api/me", officer))
	v0 := permOf(t, base)
	path := "/api/admin/audit"
	expectStatus(t, "before grant", e.get(path, officer), 403)

	// The legacy rank must have no effect on the same active session.
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		return q.Exec(context.Background(), "UPDATE users SET role='leadership' WHERE id='user-priya'")
	}); err != nil {
		t.Fatal(err)
	}
	denied := e.get(path, officer)
	expectStatus(t, "legacy rank is inert", denied, 403)
	if permOf(t, denied) != v0 {
		t.Fatal("legacy rank changed permission version")
	}

	team := "team-events"
	grant := "/api/subteams/" + team + "/permissions/audit_log_and_tokens"
	e.mustOK(e.do("PUT", grant, nil, owner))
	allowed := e.mustOK(e.get(path, officer))
	if permOf(t, allowed) == v0 {
		t.Fatal("grant did not change the permission version")
	}
	if got := e.mustOK(e.get("/api/me", officer)).list("permissions"); len(got) == 0 {
		t.Fatal("/api/me omitted granted permissions")
	}
	expectStatus(t, "revoke", e.do("DELETE", grant, nil, owner), 204)
	denied = e.get(path, officer)
	expectStatus(t, "after revoke", denied, 403)
	if permOf(t, denied) == permOf(t, allowed) {
		t.Fatal("revoke did not change the permission version")
	}
}

func TestTeamPermissionEscalationIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.owner()
	director := e.director()
	created := e.post("/api/subteams", map[string]any{"name": "Restricted test"}, owner)
	expectStatus(t, "create team", created, 201)
	team := created.str("subteam", "id")
	grant := "/api/subteams/" + team + "/permissions/admin"
	expectStatus(t, "grant needs Admin", e.do("PUT", grant, nil, director), 403)
	e.mustOK(e.do("PUT", grant, nil, owner))
	e.mustOK(e.do("PUT", "/api/subteams/team-coordination/permissions/admin", nil, owner))
	expectStatus(t, "Admin cannot grant a permission they lack",
		e.do("PUT", "/api/subteams/team-events/permissions/manage_connections", nil, director), 403)
	expectStatus(t, "remove temporary Admin", e.do("DELETE", "/api/subteams/team-coordination/permissions/admin", nil, owner), 204)
	expectStatus(t, "cannot add someone else to a team with permissions you lack",
		e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": []string{team}}, director), 403)
	expectStatus(t, "cannot add yourself to a team with permissions you lack",
		e.do("PATCH", "/api/officers/user-director", map[string]any{"subteamIds": []string{team}}, director), 403)
}

func TestDeactivationEndsTheSessionOnTheNextRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ava := e.as("user-ava")
	e.mustOK(e.get("/api/me", ava))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"active": false}, e.director()))
	expectStatus(t, "deactivated", e.get("/api/me", ava), 401)
	expectStatus(t, "deactivated, any page", e.get("/api/events", ava), 401)
}

func TestOwnerAndSubteamChangesBumpThePermissionVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.owner()
	ava := e.as("user-ava")
	v0 := permOf(t, e.mustOK(e.get("/api/me", ava)))

	e.mustOK(e.post("/api/admin/owners/user-ava", nil, owner))
	me := e.mustOK(e.get("/api/me", ava))
	if me.at("user", "isOwner") != true {
		t.Error("owner flag not visible on the next request")
	}
	v1 := permOf(t, me)
	if v1 == v0 {
		t.Error("owner flag did not change the permission version")
	}
	e.mustOK(e.do("DELETE", "/api/admin/owners/user-ava", nil, owner))
	if v := permOf(t, e.mustOK(e.get("/api/me", ava))); v != v0 {
		t.Error("removing ownership should restore the earlier version")
	}

	priya := e.officer()
	p0 := permOf(t, e.mustOK(e.get("/api/me", priya)))
	e.mustOK(e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": []string{"team-design"}}, owner))
	r := e.mustOK(e.get("/api/design-requests", priya))
	if permOf(t, r) == p0 {
		t.Error("joining Design did not change the permission version")
	}
	if r.at("viewer", "isDesigner") != true {
		t.Error("Design membership not applied on the next request")
	}
}

func TestPermissionVersionOnlyForSignedInResponses(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if v := e.get("/api/health", anon).Header.Get(permVersionHeader); v != "" {
		t.Errorf("anonymous response carries %s=%q", permVersionHeader, v)
	}
	if permOf(t, e.get("/api/admin/users", e.officer())) == permOf(t, e.get("/api/admin/users", e.director())) {
		t.Error("officer and director share a version")
	}
}

func TestMCPAgentFollowsGrantedAndRevokedTeamPermissions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, tokens := connectAgent(t, e, "user-priya", "Permissions test")
	token := tokens.str("access_token")
	owner := e.owner()
	path := "/api/subteams/team-events/permissions/approve_purchases"
	const tool = "list_fiscal_periods"
	check := func(want bool) {
		t.Helper()
		listed := toolNames(mcpRPC(e, token, "tools/list", nil))[tool]
		_, failed := toolCall(e, token, tool, nil)
		if listed != want || failed == want {
			t.Fatalf("listed=%t, callable=%t, want %t", listed, !failed, want)
		}
	}
	check(false)
	e.mustOK(e.do("PUT", path, nil, owner))
	check(true)
	expectStatus(t, "revoke", e.do("DELETE", path, nil, owner), 204)
	check(false)
}

func TestTeamPermissionsAreAUnionAcrossMemberships(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner, ava := e.owner(), e.as("user-ava")
	for _, path := range []string{
		"/api/subteams/team-build/permissions/edit_officers",
		"/api/subteams/team-events/permissions/audit_log_and_tokens",
		"/api/subteams/team-events/permissions/edit_officers",
	} {
		e.mustOK(e.do("PUT", path, nil, owner))
	}
	permissions := e.mustOK(e.get("/api/me", ava)).list("permissions")
	if !slices.Equal(permissions, []any{"audit_log_and_tokens", "edit_officers"}) {
		t.Fatalf("effective permissions = %v", permissions)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='subteam.permissions_updated' AND entity_id='team-build'
		AND json_extract(after_json,'$.name')=(SELECT name FROM subteams WHERE id='team-build') AND json_extract(after_json,'$.permissions[0]') IS NOT NULL`); n != int64(1) {
		t.Fatalf("expected one audit entry with the team's name and permissions, got %v", n)
	}
	e.mustOK(e.get("/api/admin/users", ava))
	e.mustOK(e.get("/api/admin/audit", ava))
}
