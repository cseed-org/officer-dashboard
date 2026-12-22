package api

import (
	"strings"
	"testing"
)

// teamIDs lists the ids under a `subteams` array in a reply.
func teamIDs(r reply, path ...any) string {
	ids := []string{}
	for i := range r.list(path...) {
		ids = append(ids, r.str(append(append([]any{}, path...), i, "id")...))
	}
	return strings.Join(ids, ",")
}

// An invite carries several teams; they are the invitee's through sign-in, the profile
// save and the end of onboarding, and the invitee cannot change them.
func TestInviteWithTwoTeamsLandsBothOnTheProfile(t *testing.T) {
	dm := &fakeDM{}
	e := discordEnv(t, `{"id":"`+inviteeID+`","username":"alex","global_name":"Alex"}`, nil)
	e.cfg.DM = dm
	e.srv = New(e.cfg)
	e.h = e.srv.Handler()
	d := e.director()
	body := map[string]any{"name": "Alex Chen", "discordId": inviteeID, "accessEmail": inviteeEmail, "subteamIds": []string{"team-events", "team-build", "team-events"}, "method": "both"}
	inv := e.mustOK(e.post("/api/invites", body, d))
	if got := teamIDs(inv, "invite", "subteams"); got != "team-build,team-events" {
		t.Fatalf("invite teams = %q: %s", got, inv.Raw)
	}
	if len(dm.sent) != 1 || !strings.Contains(dm.sent[0].content, "(Build, Events)") {
		t.Fatalf("the DM names both teams: %+v", dm.sent)
	}
	expectStatus(t, "an empty team list", e.post("/api/invites", map[string]any{"name": "X", "discordId": "100000000000000901", "accessEmail": "u100000000000000901@signin.example", "subteamIds": []string{}}, d), 400)
	expectStatus(t, "one unknown team among known ones", e.post("/api/invites", map[string]any{"name": "X", "discordId": "100000000000000901", "accessEmail": "u100000000000000901@signin.example", "subteamIds": []string{"team-events", "nope"}}, d), 400)
	// When both spellings are sent, the list wins over the old single id.
	both := e.mustOK(e.post("/api/invites", map[string]any{"name": "Kim", "discordId": "100000000000000902", "accessEmail": "u100000000000000902@signin.example", "subteamIds": []string{"team-build"}, "subteamId": "team-events"}, d))
	if got := teamIDs(both, "invite", "subteams"); got != "team-build" {
		t.Fatalf("subteamIds must win over subteamId: %q", got)
	}
	// The old single id alone still works, as a list of one.
	old := e.mustOK(e.post("/api/invites", map[string]any{"name": "Lee", "discordId": "100000000000000903", "accessEmail": "u100000000000000903@signin.example", "subteamId": "team-events"}, d))
	if got := teamIDs(old, "invite", "subteams"); got != "team-events" {
		t.Fatalf("old subteamId: %q", got)
	}

	cb := signInAsInvitee(t, e, "invite="+inv.str("token"))
	alex := actor{cookie: cookieNamed(setCookies(cb), e.srv.sessionCookieName())}
	me := e.mustOK(e.get("/api/me", alex))
	if got := teamIDs(me, "onboarding", "subteams"); got != "team-build,team-events" {
		t.Fatalf("onboarding teams = %q", got)
	}
	before := e.mustOK(e.get("/api/me/profile", alex))
	if before.at("subteamLocked") != true || teamIDs(before, "defaultSubteams") != "team-build,team-events" || before.at("profile") != nil {
		t.Fatalf("profile before the first save: %s", before.Raw)
	}
	with := func(teams []string) map[string]any {
		return map[string]any{"phone": "+1 206 555 0100", "birthday": "04-21", "subteamIds": teams}
	}
	expectStatus(t, "invitee drops a team", e.do("PUT", "/api/me/profile", with([]string{"team-events"}), alex), 403)
	expectStatus(t, "invitee adds a team", e.do("PUT", "/api/me/profile", with([]string{"team-events", "team-build", "team-operations"}), alex), 403)
	// The same teams in another order are no change.
	p := e.mustOK(e.do("PUT", "/api/me/profile", with([]string{"team-events", "team-build"}), alex))
	if got := teamIDs(p, "profile", "subteams"); got != "team-build,team-events" {
		t.Fatalf("profile teams = %q: %s", got, p.Raw)
	}
	e.mustOK(e.post("/api/me/onboarding/complete", nil, alex))
	id := me.str("user", "id")
	if got := teamIDs(e.mustOK(e.get("/api/officers/"+id, d)), "officer", "subteams"); got != "team-build,team-events" {
		t.Fatalf("directory teams = %q", got)
	}
	if got := teamIDs(e.mustOK(e.get("/api/me/profile", alex)), "profile", "subteams"); got != "team-build,team-events" {
		t.Fatalf("profile teams after onboarding = %q", got)
	}
	// Onboarded: still not theirs to change.
	expectStatus(t, "officer changes own teams", e.do("PUT", "/api/me/profile", with([]string{"team-events"}), alex), 403)
	if n := e.scalar(`SELECT count(*) FROM officer_subteams WHERE user_id=?`, id); n != int64(2) {
		t.Fatalf("memberships = %v", n)
	}
}

// An inviter's fix to an unfinished invite's teams reaches the saved profile too.
func TestEditingAnInvitesTeamsMovesTheSavedProfile(t *testing.T) {
	e, alex, id := newInvitee(t, nil)
	e.mustOK(e.do("PUT", "/api/me/profile", validProfile, alex))
	r := e.mustOK(e.do("PATCH", "/api/invites/"+id, map[string]any{"subteamIds": []string{"team-design", "team-build"}}, e.as("user-leadership")))
	if got := teamIDs(r, "invite", "subteams"); got != "team-build,team-design" {
		t.Fatalf("invite teams = %q", got)
	}
	if got := teamIDs(e.mustOK(e.get("/api/me/profile", alex)), "profile", "subteams"); got != "team-build,team-design" {
		t.Fatalf("profile teams = %q", got)
	}
	// The next setup save keeps them.
	if got := teamIDs(e.mustOK(e.do("PUT", "/api/me/profile", validProfile, alex)), "profile", "subteams"); got != "team-build,team-design" {
		t.Fatalf("profile teams after a save = %q", got)
	}
	expectStatus(t, "an empty list", e.do("PATCH", "/api/invites/"+id, map[string]any{"subteamIds": []string{}}, e.director()), 400)
}

// Directors set anyone's teams; leadership and owners also set their own, design teams
// included; an officer never adds themselves to a team.
func TestWhoSetsTeams(t *testing.T) {
	e := newEnv(t)
	d, lead, priya := e.director(), e.as("user-leadership"), e.officer()
	base := func(extra map[string]any) map[string]any {
		out := map[string]any{"phone": "+1 206 555 0100", "birthday": "01-15"}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	// The seed puts one officer on two teams.
	if got := teamIDs(e.mustOK(e.get("/api/officers/user-ava", priya)), "officer", "subteams"); got != "team-build,team-events" {
		t.Fatalf("seeded two-team officer = %q", got)
	}
	expectStatus(t, "officer adds a design team to themself", e.do("PUT", "/api/me/profile", base(map[string]any{"subteamIds": []string{"team-events", "team-design"}}), priya), 403)
	expectStatus(t, "officer adds an ordinary team to themself", e.do("PUT", "/api/me/profile", base(map[string]any{"subteamIds": []string{"team-events", "team-build"}}), priya), 403)
	expectStatus(t, "officer edits another officer", e.do("PATCH", "/api/officers/user-marcus", map[string]any{"subteamIds": []string{"team-build"}}, priya), 403)
	if got := e.mustOK(e.get("/api/me/profile", priya)); got.at("subteamLocked") != true || teamIDs(got, "profile", "subteams") != "team-events" {
		t.Fatalf("officer's own profile: %s", got.Raw)
	}

	up := e.mustOK(e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": []string{"team-events", "team-design", "team-build"}}, e.as("user-leadership")))
	if got := teamIDs(up, "officer", "subteams"); got != "team-build,team-design,team-events" {
		t.Fatalf("director sets three teams: %q", got)
	}
	expectStatus(t, "an empty list", e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": []string{}}, d), 400)
	expectStatus(t, "an unknown team", e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": []string{"team-events", "nope"}}, d), 400)
	expectStatus(t, "director edits leadership's teams", e.do("PATCH", "/api/officers/user-leadership", map[string]any{"subteamIds": []string{"team-build"}}, d), 403)
	if after := e.scalar(`SELECT after_json FROM audit_log WHERE action='officer.updated' ORDER BY created_at DESC, rowid DESC LIMIT 1`).(string); !strings.Contains(after, `"subteamIds":["team-build","team-design","team-events"]`) {
		t.Errorf("audit: %s", after)
	}
	// A title-only edit leaves the teams alone.
	if kept := e.mustOK(e.do("PATCH", "/api/officers/user-priya", map[string]any{"title": "Events lead"}, e.as("user-leadership"))); teamIDs(kept, "officer", "subteams") != "team-build,team-design,team-events" {
		t.Fatalf("a title edit changed teams: %s", kept.Raw)
	}
	list := e.mustOK(e.get("/api/officers", priya))
	found := false
	for i := range list.list("officers") {
		if list.str("officers", i, "id") == "user-priya" {
			found = teamIDs(list, "officers", i, "subteams") == "team-build,team-design,team-events"
		}
	}
	if !found {
		t.Errorf("the directory lists every team: %s", list.Raw)
	}
	foundDesign := false
	for i := range list.list("subteams") {
		if list.str("subteams", i, "id") == "team-design" {
			foundDesign = list.at("subteams", i, "handlesDesign") == true
		}
	}
	if !foundDesign {
		t.Error("directory omitted the design team's permission")
	}

	// Leadership chooses their own teams, a design team included.
	mine := e.mustOK(e.get("/api/me/profile", lead))
	if mine.at("subteamLocked") != false {
		t.Fatalf("leadership's teams are theirs to change: %s", mine.Raw)
	}
	two := e.mustOK(e.do("PUT", "/api/me/profile", base(map[string]any{"subteamIds": []string{"team-operations", "team-design"}}), lead))
	if got := teamIDs(two, "profile", "subteams"); got != "team-design,team-operations" {
		t.Fatalf("leadership's own teams = %q", got)
	}
	if board := e.mustOK(e.get("/api/design-requests", lead)); board.at("viewer", "isDesigner") != true {
		t.Fatal("leadership on a design team is a designer")
	}
	// A director is not leadership: their own teams are a director's or leadership's to change.
	expectStatus(t, "director adds a team to themself by profile", e.do("PUT", "/api/me/profile", base(map[string]any{"subteamIds": []string{"team-operations", "team-design"}}), d), 403)

	// The Members page names every team of an officer.
	members := e.mustOK(e.get("/api/members", d))
	seen := false
	for i := range members.list("officers") {
		if members.str("officers", i, "id") == "user-ava" {
			names := members.list("officers", i, "subteams")
			seen = len(names) == 2 && names[0] == "Build" && names[1] == "Events"
		}
	}
	if !seen {
		t.Errorf("members officers: %v", members.at("officers"))
	}
}

// Nobody without leadership adds themself to a team that handles design requests, by any
// route: a director's own officer drawer (subteamIds or the old single subteamId) refuses
// it like their own profile does. Another director may add them; leadership adds itself.
func TestDirectorCannotAddThemselfToADesignTeam(t *testing.T) {
	e := newEnv(t)
	d, lead := e.director(), e.as("user-leadership")
	expectStatus(t, "director adds a design team to themself", e.do("PATCH", "/api/officers/user-director", map[string]any{"subteamIds": []string{"team-operations", "team-design"}}, d), 403)
	expectStatus(t, "director moves themself to a design team by the old subteamId", e.do("PATCH", "/api/officers/user-director", map[string]any{"subteamId": "team-design"}, d), 403)
	if n := e.scalar(`SELECT count(*) FROM officer_subteams WHERE user_id='user-director' AND subteam_id='team-design'`); n != int64(0) {
		t.Fatalf("the director is on the design team: %v", n)
	}
	// An ordinary team of their own is theirs to change, as before.
	e.mustOK(e.do("PATCH", "/api/officers/user-director", map[string]any{"subteamIds": []string{"team-operations", "team-build", "team-coordination"}}, d))
	// Leadership adds itself, and the director once someone else put them there may keep it.
	e.mustOK(e.do("PATCH", "/api/officers/user-leadership", map[string]any{"subteamIds": []string{"team-operations", "team-design"}}, lead))
	e.mustOK(e.do("PATCH", "/api/officers/user-director", map[string]any{"subteamIds": []string{"team-operations", "team-design", "team-coordination"}}, lead))
	e.mustOK(e.do("PATCH", "/api/officers/user-director", map[string]any{"subteamIds": []string{"team-design", "team-coordination"}, "title": "Director"}, d))
	// Another director adds a third person to the design team.
	e.mustOK(e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": []string{"team-events", "team-design"}}, d))
}

// The permission version follows memberships and every team's design switch, so an open
// page refetches what it may do.
func TestMembershipAndSwitchChangesBumpThePermissionVersion(t *testing.T) {
	e := newEnv(t)
	d, lead := e.director(), e.as("user-leadership")
	priya, marcus := e.officer(), e.as("user-marcus")
	version := func(who actor) string { return permOf(t, e.mustOK(e.get("/api/me", who))) }
	p0, m0 := version(priya), version(marcus)
	if version(priya) != p0 {
		t.Fatal("the version changed with nothing changing")
	}
	// A second team that gives no powers still changes the version of the person it is added to.
	e.mustOK(e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": []string{"team-events", "team-build"}}, d))
	p1 := version(priya)
	if p1 == p0 {
		t.Error("adding a team did not change the permission version")
	}
	if version(marcus) != m0 {
		t.Error("someone else's membership changed an unrelated person's version")
	}
	// Turning a team's switch on makes its members designers on their next request.
	e.mustOK(e.do("PATCH", "/api/subteams/team-build", map[string]any{"handlesDesign": true}, lead))
	r := e.mustOK(e.get("/api/design-requests", priya))
	if permOf(t, r) == p1 || r.at("viewer", "isDesigner") != true {
		t.Errorf("switching a team on: version changed=%v designer=%v", permOf(t, r) != p1, r.at("viewer", "isDesigner"))
	}
	// Any team's switch changes everyone's version, members or not.
	if version(marcus) == m0 {
		t.Error("a team's switch did not change a non-member's permission version")
	}
	e.mustOK(e.do("PATCH", "/api/subteams/team-build", map[string]any{"handlesDesign": false}, lead))
	if got := version(priya); got != p1 {
		t.Error("switching back should restore the earlier version")
	}
	if e.mustOK(e.get("/api/design-requests", priya)).at("viewer", "isDesigner") != false {
		t.Error("switching a team off left its member a designer")
	}
	// Renaming a team changes nobody's permissions.
	e.mustOK(e.do("PATCH", "/api/subteams/team-build", map[string]any{"name": "Makers"}, lead))
	if version(priya) != p1 {
		t.Error("a rename changed the permission version")
	}
	// Losing a team through its removal changes the version too.
	if gone := e.do("DELETE", "/api/subteams/team-build?reassignTo=team-operations", nil, lead); gone.Status != 204 {
		t.Fatalf("delete: %d %s", gone.Status, gone.Raw)
	}
	if version(priya) != p0 {
		t.Error("back on Events only should restore the first version")
	}
}

// The Design team of an install that had one is an ordinary team now.
func TestFormerDesignTeamIsAnOrdinaryTeam(t *testing.T) {
	e := newEnv(t)
	lead := e.as("user-leadership")
	renamed := e.mustOK(e.do("PATCH", "/api/subteams/team-design", map[string]any{"name": "Creative"}, lead))
	if renamed.str("subteam", "name") != "Creative" || renamed.at("subteam", "handlesDesign") != true {
		t.Fatalf("rename: %s", renamed.Raw)
	}
	riley := e.as("user-riley")
	if e.mustOK(e.get("/api/design-requests", riley)).at("viewer", "isDesigner") != true {
		t.Fatal("renaming the team took its members' design powers")
	}
	// Another team may take the name; it gives nothing.
	if made := e.post("/api/subteams", map[string]any{"name": "Design"}, lead); made.Status != 201 || made.at("subteam", "handlesDesign") != false {
		t.Fatalf("a new team named Design: %d %s", made.Status, made.Raw)
	}
	inUse := e.do("DELETE", "/api/subteams/team-design", nil, lead)
	expectCode(t, "delete with members", inUse, 409, "team_in_use")
	if gone := e.do("DELETE", "/api/subteams/team-design?reassignTo=team-events", nil, lead); gone.Status != 204 {
		t.Fatalf("delete: %d %s", gone.Status, gone.Raw)
	}
	board := e.mustOK(e.get("/api/design-requests", riley))
	if board.at("viewer", "isDesigner") != false || len(board.list("designers")) != 0 {
		t.Fatalf("no team handles design requests now: viewer=%v designers=%v", board.at("viewer"), board.at("designers"))
	}
	if got := teamIDs(e.mustOK(e.get("/api/me/profile", riley)), "profile", "subteams"); got != "team-events" {
		t.Fatalf("the one-team member moved to %q", got)
	}
}

// Teams grant permissions and an agent never manages access, so no tool changes teams, by
// either field name. Titles and start terms stay editable.
func TestAgentsDoNotChangeTeams(t *testing.T) {
	e := newEnv(t)
	lead := e.as("user-leadership")
	_, tokens := connectAgent(t, e, "user-leadership", "Agent")
	agent := tokens.str("access_token")
	own := teamIDs(e.mustOK(e.get("/api/me/profile", lead)), "profile", "subteams")
	profile := func(teams map[string]any) map[string]any {
		body := map[string]any{"phone": "+1 206 555 0100", "birthday": "01-15"}
		for k, v := range teams {
			body[k] = v
		}
		return map[string]any{"body": body}
	}
	for name, args := range map[string]map[string]any{
		"update_officer subteamIds":    {"id": "user-priya", "body": map[string]any{"subteamIds": []string{"team-events", "team-build"}}},
		"update_officer subteamId":     {"id": "user-priya", "body": map[string]any{"subteamId": "team-build"}},
		"update_my_profile subteamIds": profile(map[string]any{"subteamIds": []string{"team-operations", "team-design"}}),
		"update_my_profile subteamId":  profile(map[string]any{"subteamId": "team-design"}),
	} {
		if text, isErr := toolCall(e, agent, strings.Fields(name)[0], args); !isErr {
			t.Errorf("%s: %s", name, text)
		}
	}
	if got := teamIDs(e.mustOK(e.get("/api/officers/user-priya", lead)), "officer", "subteams"); got != "team-events" {
		t.Errorf("officer's teams = %q", got)
	}
	if got := teamIDs(e.mustOK(e.get("/api/me/profile", lead)), "profile", "subteams"); got != own {
		t.Errorf("own teams = %q, were %q", got, own)
	}
	if text, isErr := toolCall(e, agent, "update_officer", map[string]any{"id": "user-priya", "body": map[string]any{"title": "Events lead", "startTerm": "Fall 2026", "subteamIds": []string{"team-events"}}}); isErr {
		t.Errorf("title and start term: %s", text)
	}
	if text, isErr := toolCall(e, agent, "update_my_profile", profile(map[string]any{"title": "President"})); isErr {
		t.Errorf("own title: %s", text)
	}
}
