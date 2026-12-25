package api

import (
	"strings"
	"testing"
)

// The invite editor checks the design team rule against the actor and the invite's account. Over
// HTTP the onboarding gate already stops a person editing their own unfinished invite, so
// this builds the state the gate does not cover: someone with Invite and add officers whose latest invite finished
// setup and who still has an older, unfinished accepted invite on their account.
func TestInviteEditorRefusesADesignTeamForTheEditorThemself(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d := e.director()
	e.exec(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,created_at,accepted_at,user_id) VALUES
 ('i-old','Jordan Lee','100000000000000801','user-leadership','link','h-old',1,2,'user-director'),
 ('i-new','Jordan Lee','100000000000000802','user-leadership','link','h-new',3,4,'user-director')`)
	e.exec(`UPDATE invites SET onboarded_at=5 WHERE id='i-new'`)
	e.exec(`INSERT INTO invite_subteams(invite_id,subteam_id) VALUES('i-old','team-operations'),('i-new','team-operations')`)
	expectStatus(t, "director adds a design team to their own invite", e.do("PATCH", "/api/invites/i-old", map[string]any{"subteamIds": []string{"team-operations", "team-design"}}, d), 403)
	if n := e.scalar(`SELECT count(*) FROM officer_subteams WHERE user_id='user-director' AND subteam_id='team-design'`); n != int64(0) {
		t.Fatalf("the director is on the design team: %v", n)
	}
	// A name fix on the same invite is fine.
	e.mustOK(e.do("PATCH", "/api/invites/i-old", map[string]any{"name": "Jordan Lee"}, d))
}

// A PATCH without teams and a re-invite without teams keep the invite's current teams, so a
// page loaded before another person's change cannot put a removed team back.
func TestInviteEditsWithoutTeamsKeepTheCurrentTeams(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d := e.director()
	inv := e.mustOK(e.post("/api/invites", map[string]any{"name": "Sam", "discordId": "100000000000000911", "subteamIds": []string{"team-events", "team-design"}, "schoolEmail": "sam911@school.example"}, e.as("user-leadership")))
	id := inv.str("invite", "id")
	e.mustOK(e.do("PATCH", "/api/invites/"+id, map[string]any{"subteamIds": []string{"team-events"}}, e.as("user-leadership")))
	if got := teamIDs(e.mustOK(e.do("PATCH", "/api/invites/"+id, map[string]any{"name": "Sam Park"}, d)), "invite", "subteams"); got != "team-events" {
		t.Fatalf("a name fix changed the teams: %q", got)
	}
	again := e.mustOK(e.post("/api/invites", map[string]any{"name": "Sam Park", "discordId": "100000000000000911", "method": "link"}, d))
	if again.at("reinvited") != true || teamIDs(again, "invite", "subteams") != "team-events" || again.str("token") == inv.str("token") {
		t.Fatalf("a re-invite without teams: %s", again.Raw)
	}
	// A new invite still needs its teams.
	if r := e.post("/api/invites", map[string]any{"name": "New", "discordId": "100000000000000912", "schoolEmail": "new912@school.example"}, d); r.Status != 400 || !strings.Contains(string(r.Raw), "subteamIds") {
		t.Fatalf("a new invite without teams → %d %s", r.Status, r.Raw)
	}
}

// The invite editor also moves a saved profile, so a design team the older invite still
// lists but the profile no longer has counts as an addition: it would restore design powers
// that someone took away on the officer page.
func TestInviteEditorRefusesADesignTeamTheProfileNoLongerHas(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d := e.director()
	e.exec(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,created_at,accepted_at,user_id) VALUES
 ('i-old','Jordan Lee','100000000000000801','user-leadership','link','h-old',1,2,'user-director'),
 ('i-new','Jordan Lee','100000000000000802','user-leadership','link','h-new',3,4,'user-director')`)
	e.exec(`UPDATE invites SET onboarded_at=5 WHERE id='i-new'`)
	e.exec(`INSERT INTO invite_subteams(invite_id,subteam_id) VALUES('i-old','team-operations'),('i-old','team-design'),('i-new','team-operations')`)
	if got := teamIDs(e.mustOK(e.get("/api/officers/user-director", d)), "officer", "subteams"); got != "team-coordination,team-operations" {
		t.Fatalf("starting profile teams = %q", got)
	}
	expectStatus(t, "director restores a design team through their older invite", e.do("PATCH", "/api/invites/i-old", map[string]any{"subteamIds": []string{"team-operations", "team-design"}}, d), 403)
	if n := e.scalar(`SELECT count(*) FROM officer_subteams WHERE user_id='user-director' AND subteam_id='team-design'`); n != int64(0) {
		t.Fatalf("the director is on the design team: %v", n)
	}
}

// A re-invite that leaves the teams out must still end with at least one team: a pending
// invite with no team rows (inconsistent data) is not reissued with none.
func TestReinviteWithoutTeamsRefusesAnInviteThatHasNone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d := e.director()
	inv := e.mustOK(e.post("/api/invites", map[string]any{"name": "Sam", "discordId": "100000000000000913", "subteamIds": []string{"team-events"}, "schoolEmail": "sam913@school.example"}, d))
	e.exec(`DELETE FROM invite_subteams WHERE invite_id=?`, inv.str("invite", "id"))
	if r := e.post("/api/invites", map[string]any{"name": "Sam", "discordId": "100000000000000913"}, d); r.Status != 400 || !strings.Contains(string(r.Raw), "subteamIds") {
		t.Fatalf("a re-invite of a teamless invite → %d %s", r.Status, r.Raw)
	}
	if h := e.scalar(`SELECT token_hash FROM invites WHERE id=?`, inv.str("invite", "id")); h == nil {
		t.Fatal("invite gone")
	}
}
