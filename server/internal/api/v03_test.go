package api

import (
	"fmt"
	"strings"
	"testing"
)

func TestInviteAndGrantPermissionsAreIndependent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, tc := range []struct {
		user         string
		invite, role int
	}{{"user-priya", 403, 403}, {"user-director", 200, 403}, {"user-leadership", 200, 200}} {
		t.Run(tc.user, func(t *testing.T) {
			invite := map[string]any{"name": "Invitee", "discordId": fmt.Sprintf("10000000000000%04d", tc.invite+tc.role), "subteamIds": []string{"team-events"}, "method": "link", "schoolEmail": fmt.Sprintf("invitee%d@signin.example", tc.invite+tc.role)}
			expectStatus(t, "invite", e.post("/api/invites", invite, e.as(tc.user)), tc.invite)
			expectStatus(t, "grant permission", e.do("PUT", "/api/subteams/team-build/permissions/admin", nil, e.as(tc.user)), tc.role)
		})
	}
	expectStatus(t, "legacy rank assignment rejected", e.post("/api/admin/users", map[string]any{"name": "Boss", "discordId": "100000000000000099", "schoolEmail": "u100000000000000099@signin.example", "role": "leadership", "subteamIds": []string{"team-events"}}, e.director()), 400)
	expectStatus(t, "leadership admin", e.get("/api/admin/users", e.as("user-leadership")), 200)
	expectStatus(t, "leadership finance", e.get("/api/finance/reports/trial-balance", e.as("user-leadership")), 200)
	var hash string
	if err := e.db.R.QueryRow(`SELECT token_hash FROM invites LIMIT 1`).Scan(&hash); err != nil || len(hash) != 64 {
		t.Fatalf("stored hash %q: %v", hash, err)
	}
}

func TestV03WidgetPrefsArePrivateValidatedAndAudited(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	body := map[string]any{"widgetLayout": []map[string]any{{"id": "budget", "size": "S"}}}
	e.mustOK(e.do("PUT", "/api/me/prefs", body, e.officer()))
	got := e.mustOK(e.get("/api/me/prefs", e.officer()))
	if !strings.Contains(string(got.Raw), `"budget"`) {
		t.Fatal(string(got.Raw))
	}
	other := e.mustOK(e.get("/api/me/prefs", e.director()))
	if strings.Contains(string(other.Raw), `"size":"S"`) {
		t.Fatal("leaked preferences")
	}
	expectStatus(t, "invalid size", e.do("PUT", "/api/me/prefs", map[string]any{"widgetLayout": []any{map[string]any{"id": "budget", "size": "XL"}}}, e.officer()), 400)
	expectStatus(t, "duplicate", e.do("PUT", "/api/me/prefs", map[string]any{"widgetLayout": []any{map[string]any{"id": "a", "size": "S"}, map[string]any{"id": "a", "size": "M"}}}, e.officer()), 400)
	e.mustOK(e.do("PUT", "/api/me/prefs", map[string]any{"widgetLayout": []any{}}, e.officer()))
	var count int
	if err := e.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action='prefs.updated' AND actor_user_id='user-priya'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("audit %d %v", count, err)
	}
}

func TestLastOwnerCannotBeStrandedAndEditRemainsAvailable(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	expectStatus(t, "last owner removal", e.do("DELETE", "/api/admin/owners/user-leadership", nil, e.as("user-leadership")), 409)
	expectStatus(t, "last owner deactivation", e.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"active": false}, e.as("user-leadership")), 409)
	expectStatus(t, "edit with permission", e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"title": "Events"}, e.director()), 200)
	expectStatus(t, "unknown subteam", e.post("/api/invites", map[string]any{"name": "Unknown", "discordId": "100000000000000099", "schoolEmail": "u100000000000000099@signin.example", "subteamIds": []string{"missing"}}, e.director()), 400)
}
