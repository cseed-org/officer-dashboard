package api

import (
	"fmt"
	"strings"
	"testing"
)

func TestClubSettingsKeepWhatASaveLeavesOut(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.as("user-leadership")
	e.mustOK(e.do("PUT", "/api/club/settings", map[string]any{"location": "Austin, TX", "clubTimezone": "America/Chicago", "notionUrl": "https://notion.example/club"}, owner))
	links := e.mustOK(e.do("PUT", "/api/club/settings", map[string]any{"driveUrl": "https://drive.example/club"}, owner))
	if links.str("location") != "Austin, TX" || links.str("clubTimezone") != "America/Chicago" || links.str("notionUrl") != "https://notion.example/club" || links.str("driveUrl") != "https://drive.example/club" {
		t.Fatal(string(links.Raw))
	}
	place := e.mustOK(e.do("PUT", "/api/club/settings", map[string]any{"location": "Dallas, TX"}, owner))
	if place.str("location") != "Dallas, TX" || place.str("clubTimezone") != "America/Chicago" {
		t.Fatal(string(place.Raw))
	}
	for _, body := range []map[string]any{{"location": " "}, {"clubTimezone": ""}, {"clubTimezone": "Local"}} {
		expectStatus(t, fmt.Sprint(body), e.do("PUT", "/api/club/settings", body, owner), 400)
	}
}

func TestAdminChangesSayADatabaseFaultIsNotAMissingRecord(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	director := e.director()
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "unreadable", "scopes": []string{"ingest:luma"}}, director)).str("token", "id")
	// Text where a time belongs: the row is there, and reading it fails.
	e.exec(`UPDATE service_tokens SET created_at='unreadable' WHERE id=?`, token)
	expectStatus(t, "unreadable token", e.do("DELETE", "/api/admin/tokens/"+token, nil, director), 500)
	expectStatus(t, "unknown token", e.do("DELETE", "/api/admin/tokens/none", nil, director), 404)
	e.exec(`UPDATE users SET created_at='unreadable' WHERE id='user-priya'`)
	expectStatus(t, "unreadable account", e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"name": "Priya"}, director), 500)
	expectStatus(t, "unknown account", e.do("PATCH", "/api/admin/users/none", map[string]any{"name": "Nobody"}, director), 404)
}

func TestTokenAuditSaysWhenItExpires(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, days := range []any{30, nil} {
		made := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "audited", "scopes": []string{"ingest:luma"}, "expiresInDays": days}, e.director()))
		want := `"expiresAt":null`
		if days != nil {
			want = `"expiresAt":"` + made.str("token", "expiresAt") + `"`
		}
		after := e.scalar(`SELECT after_json FROM audit_log WHERE action='token.created' AND entity_id=?`, made.str("token", "id")).(string)
		if !strings.Contains(after, want) {
			t.Errorf("expires in %v days: %s has no %s", days, after, want)
		}
	}
}

func TestAuditListsSeveralEntityTypes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, kind := range []string{"member", "members", "invite"} {
		e.exec(`INSERT INTO audit_log(id,action,entity_type) VALUES(?,'x.y',?)`, "kinds-"+kind, kind)
	}
	got := string(e.mustOK(e.get("/api/admin/audit?entityType=member,members", e.director())).Raw)
	if !strings.Contains(got, `"kinds-member"`) || !strings.Contains(got, `"kinds-members"`) || strings.Contains(got, `"kinds-invite"`) {
		t.Fatal(got)
	}
}
