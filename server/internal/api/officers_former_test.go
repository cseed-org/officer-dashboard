package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"officerdashboard/internal/auth"
)

const priyaToFormer, priyaToOfficer = "/api/officers/user-priya/make-former", "/api/officers/user-priya/make-officer"

func sawTeams(active bool, teams ...string) map[string]any {
	return map[string]any{"active": active, "isOwner": false, "subteamIds": append([]string{}, teams...)}
}

func giveTeams(teams ...string) map[string]any { return map[string]any{"subteamIds": teams} }

func (e *testEnv) giveSchoolEmail(id string) {
	e.t.Helper()
	e.mustOK(e.do("PATCH", "/api/admin/users/"+id, map[string]any{"schoolEmail": id + "@signin.example"}, e.owner()))
}

// account is what decides whether someone is in: active, owner, teams, former.
func (e *testEnv) account(id string) string {
	e.t.Helper()
	return e.scalar(`SELECT 'active='||active||' owner='||is_owner||' teams='||(SELECT count(*) FROM officer_subteams WHERE user_id=u.id)||' former='||(SELECT count(*) FROM former_officers WHERE user_id=u.id) FROM users u WHERE id=?`, id).(string)
}

func wantAccount(t *testing.T, e *testEnv, what, id, want string) {
	t.Helper()
	if got := e.account(id); got != want {
		t.Fatalf("%s: %s, want %s", what, got, want)
	}
}

const (
	isOfficer = "active=1 owner=0 teams=1 former=0"
	isFormer  = "active=0 owner=0 teams=0 former=1"
)

func TestMakeFormerOfficerAndOfficerAgain(t *testing.T) {
	t.Parallel()
	dm := &fakeDM{}
	e := newEnv(t, func(c *Config) { c.DM = dm })
	e.giveSchoolEmail("user-priya")
	priya, director := e.officer(), e.director()
	_, grant := connectAgent(t, e, "user-priya", "Priya's agent")
	e.exec(`INSERT INTO service_tokens(id,name,prefix,token_hash,scopes,created_by,created_at) VALUES('tok-priya','Priya''s token','cs_priya','hash-priya','["ingest:luma"]','user-priya',1)`)
	work := func() any {
		return e.scalar(`SELECT (SELECT count(*) FROM design_requests WHERE requester_id='user-priya')||'/'||(SELECT count(*) FROM purchase_requests WHERE requester_id='user-priya')||'/'||(SELECT count(*) FROM event_host_officers WHERE user_id='user-priya')`)
	}
	had := work()
	generation := e.scalar(`SELECT generation FROM access_sync_state`)

	expectStatus(t, "an empty team list on the officer edit", e.do("PATCH", "/api/officers/user-priya", giveTeams(), director), 400)
	expectStatus(t, "no account state", e.post(priyaToFormer, giveTeams("team-events"), director), 400)
	expectStatus(t, "no owner state", e.post(priyaToFormer, map[string]any{"active": true, "subteamIds": []string{"team-events"}}, director), 400)
	expectStatus(t, "teams that changed since", e.post(priyaToFormer, sawTeams(true, "team-build"), director), 409)
	expectStatus(t, "a team added since", e.post(priyaToFormer, sawTeams(true), director), 409)
	expectStatus(t, "an account turned on since", e.post(priyaToFormer, sawTeams(false, "team-events"), director), 409)
	expectStatus(t, "nobody", e.post("/api/officers/nope/make-former", sawTeams(true), director), 404)
	wantAccount(t, e, "after refusals", "user-priya", isOfficer)

	r := e.mustOK(e.post(priyaToFormer, sawTeams(true, "team-events"), director))
	if r.at("officer", "active") != false || len(r.list("officer", "subteams")) != 0 || teamIDs(r, "officer", "former", "subteams") != "team-events" || r.str("officer", "former", "by", "id") != "user-director" || r.str("officer", "former", "since") != isoMs(e.clock.UnixMilli()) {
		t.Fatalf("former: %s", r.Raw)
	}
	wantAccount(t, e, "former", "user-priya", isFormer)
	expectStatus(t, "their session", e.get("/api/me", priya), 401)
	if n := e.scalar(`SELECT count(*) FROM oauth_grants WHERE user_id='user-priya' AND revoked_at IS NULL`); n != int64(0) {
		t.Errorf("%v agents still connected (%s)", n, grant.Raw)
	}
	if n := e.scalar(`SELECT count(*) FROM service_tokens WHERE id='tok-priya' AND revoked_at IS NOT NULL`); n != int64(1) {
		t.Error("their service token still works")
	}
	if got := work(); got != had {
		t.Errorf("their work changed from %v to %v", had, got)
	}
	if e.scalar(`SELECT generation FROM access_sync_state`) == generation {
		t.Error("no Access change is queued")
	}
	e.srv.bg.Wait()
	if len(dm.sent) != 0 {
		t.Errorf("told on Discord: %+v", dm.sent)
	}
	expectStatus(t, "twice", e.post(priyaToFormer, sawTeams(false), director), 409)

	// Who sees it.
	if list := e.mustOK(e.get("/api/officers", e.as("user-ava"))); strings.Contains(string(list.Raw), "user-priya") {
		t.Error("an officer sees a former officer")
	}
	users := e.mustOK(e.get("/api/admin/users", director))
	if n := strings.Count(string(users.Raw), `"former":true`); n != 1 {
		t.Errorf("%d former accounts in the list", n)
	}

	// Nothing else brings them back.
	for name, r := range map[string]reply{
		"reactivating":       e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": true}, e.owner()),
		"teams":              e.do("PATCH", "/api/officers/user-priya", giveTeams("team-build"), director),
		"inviting them anew": e.post("/api/invites", map[string]any{"name": "Priya", "discordId": "100000000000000002", "schoolEmail": "other@signin.example", "subteamIds": []string{"team-build"}}, director),
	} {
		if r.Status != 409 || !strings.Contains(r.str("error", "message"), "Make officer again") {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
	e.mustOK(e.do("PATCH", "/api/officers/user-priya", map[string]any{"title": "Alum"}, director))
	wantAccount(t, e, "still former", "user-priya", isFormer)

	expectStatus(t, "back without a team", e.post(priyaToOfficer, giveTeams(), director), 400)
	expectStatus(t, "back with a team that is gone", e.post(priyaToOfficer, giveTeams("nope"), director), 400)
	back := e.mustOK(e.post(priyaToOfficer, giveTeams("team-build"), director))
	if back.at("officer", "active") != true || teamIDs(back, "officer", "subteams") != "team-build" || back.at("officer", "former") != nil {
		t.Fatalf("again: %s", back.Raw)
	}
	wantAccount(t, e, "again", "user-priya", isOfficer)
	expectStatus(t, "the old session", e.get("/api/me", priya), 401)
	expectStatus(t, "again twice", e.post(priyaToOfficer, giveTeams("team-build"), director), 409)
	for _, action := range []string{"officer.made_former", "officer.made_again"} {
		if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action=? AND entity_id='user-priya' AND actor_user_id='user-director'`, action); n != int64(1) {
			t.Errorf("%s: %v audit entries", action, n)
		}
	}
}

func TestFormerOfficerPermissions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.giveSchoolEmail("user-priya")
	seen := sawTeams(true, "team-events")
	expectStatus(t, "an officer", e.post(priyaToFormer, seen, e.as("user-ava")), 403)
	expectStatus(t, "only Edit officers", e.post(priyaToFormer, seen, grant(t, e, auth.EditOfficers)), 403)
	e.exec(`DELETE FROM team_permissions WHERE subteam_id='team-operations'`)
	expectStatus(t, "only Deactivate accounts", e.post(priyaToFormer, seen, grant(t, e, auth.DeactivateAccounts)), 403)
	both := grant(t, e, auth.EditOfficers)
	expectStatus(t, "an owner, by someone who isn't one", e.post("/api/officers/user-leadership/make-former", sawTeams(true, "team-operations"), both), 403)
	expectStatus(t, "themself", e.post("/api/officers/user-marcus/make-former", sawTeams(true, "team-operations"), both), 409)
	e.mustOK(e.post(priyaToFormer, seen, both))

	// Each team is a new grant, also one they had.
	e.exec(`INSERT INTO team_permissions(subteam_id, permission) VALUES('team-events', ?)`, auth.ManageLaunchpad)
	expectStatus(t, "a team with a permission the caller lacks", e.post(priyaToOfficer, giveTeams("team-events"), both), 403)
	e.exec(`DELETE FROM team_permissions WHERE subteam_id='team-operations' AND permission=?`, auth.DeactivateAccounts)
	expectStatus(t, "back with only Edit officers", e.post(priyaToOfficer, giveTeams("team-build"), both), 403)
	wantAccount(t, e, "after refusals", "user-priya", isFormer)

	// A school email nobody confirmed gets no one-time code (store.AccessEmailOf), and one is needed at all.
	e.exec(`UPDATE users SET access_email=NULL WHERE id='user-priya'`)
	if r := e.post(priyaToOfficer, giveTeams("team-build"), e.director()); r.Status != 400 || !strings.Contains(r.str("error", "message"), "Confirm") {
		t.Fatalf("no confirmed sign-in email: %d %s", r.Status, r.Raw)
	}
	e.exec(`UPDATE users SET school_email=NULL, access_email=NULL WHERE id='user-priya'`)
	if r := e.post(priyaToOfficer, giveTeams("team-build"), e.director()); r.Status != 400 || !strings.Contains(r.str("error", "message"), "school email") {
		t.Fatalf("no school email: %d %s", r.Status, r.Raw)
	}
}

func TestFormerOwnerIsNoOwnerAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.owner()
	e.giveSchoolEmail("user-leadership")
	e.mustOK(e.post("/api/admin/owners/user-ava", nil, owner))
	ava := e.as("user-ava")
	expectStatus(t, "made an owner since", e.post("/api/officers/user-leadership/make-former", sawTeams(true, "team-operations"), ava), 409)
	wantAccount(t, e, "after the refusal", "user-leadership", "active=1 owner=1 teams=1 former=0")
	saw := sawTeams(true, "team-operations")
	saw["isOwner"] = true
	e.mustOK(e.post("/api/officers/user-leadership/make-former", saw, ava))
	wantAccount(t, e, "former owner", "user-leadership", isFormer)
	e.mustOK(e.post("/api/officers/user-leadership/make-officer", giveTeams("team-operations"), ava))
	wantAccount(t, e, "again", "user-leadership", isOfficer)
	expectStatus(t, "the only owner themself", e.post("/api/officers/user-ava/make-former", sawTeams(true, "team-build", "team-events"), ava), 409)
	wantAccount(t, e, "the last owner", "user-ava", "active=1 owner=1 teams=2 former=0")
}

// The caller loses Edit officers, or the account changes hands, between the click and the commit.
func TestMakeFormerReloadsAuthority(t *testing.T) {
	e := newEnv(t)
	r := pausedDirectorRequest(t, e, http.MethodPost, priyaToFormer, sawTeams(true, "team-events"), func() { demoteDirector(e) })
	expectStatus(t, "a demoted caller", r, 403)
	wantAccount(t, e, "nothing written", "user-priya", isOfficer)
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='officer.made_former'`); n != int64(0) {
		t.Fatalf("%v audit entries", n)
	}
}

// A failure at the end leaves teams, account and record as they were.
func TestMakeFormerIsOneTransaction(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.exec(`CREATE TRIGGER no_audit BEFORE INSERT ON audit_log WHEN NEW.action='officer.made_former' BEGIN SELECT RAISE(ABORT,'refused'); END`)
	priya := e.officer()
	if r := e.post(priyaToFormer, sawTeams(true, "team-events"), e.director()); r.Status < 400 {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	wantAccount(t, e, "rolled back", "user-priya", isOfficer)
	e.mustOK(e.get("/api/me", priya))
}

// A profile save that was let in before they became a former officer gives nothing back.
func TestProfileSaveUnderWayDoesNotRestoreTeams(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.exec(`UPDATE officer_profiles SET phone='+1 206 555 0100' WHERE user_id='user-priya'`)
	director := e.director()
	body, typing := io.Pipe()
	req := httptest.NewRequest(http.MethodPut, "http://localhost:8090/api/me/profile", body)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(e.officer().cookie)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); e.h.ServeHTTP(rec, req) }()
	// This returns once the handler reads the body, so it knows the session by then.
	if _, err := io.WriteString(typing, `{"phone":"+1 206 555 0199",`); err != nil {
		t.Fatal(err)
	}
	e.mustOK(e.post(priyaToFormer, sawTeams(true, "team-events"), director))
	if _, err := io.WriteString(typing, `"birthday":"01-15","subteamIds":["team-events"]}`); err != nil {
		t.Fatal(err)
	}
	_ = typing.Close()
	<-done
	if rec.Code != 403 {
		t.Fatalf("the save answered %d %s", rec.Code, rec.Body)
	}
	wantAccount(t, e, "after the save", "user-priya", isFormer)
	if got := e.scalar(`SELECT phone FROM officer_profiles WHERE user_id='user-priya'`); got != "+1 206 555 0100" {
		t.Fatalf("the save wrote %v", got)
	}
}

// Before setup is finished the invite holds the teams, with or without a saved profile.
func TestFormerOfficerWithUnfinishedOnboarding(t *testing.T) {
	t.Parallel()
	for _, profile := range []bool{false, true} {
		e := newEnv(t)
		director := e.director()
		id := e.mustOK(e.post("/api/admin/users", map[string]any{"name": "Alex Chen", "discordId": inviteeID, "schoolEmail": inviteeEmail, "subteamIds": []string{"team-events"}}, director)).str("user", "id")
		save := func() reply {
			return e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0100", "birthday": "02-29"}, e.as(id))
		}
		teams := int64(0) // an account gets them with its first profile
		if profile {
			e.mustOK(save())
			teams = 1
		}
		path := "/api/officers/" + id
		r := e.mustOK(e.post(path+"/make-former", sawTeams(true, "team-events"), director))
		if teamIDs(r, "officer", "former", "subteams") != "team-events" || len(r.list("officer", "subteams")) != 0 {
			t.Fatalf("profile %t: %s", profile, r.Raw)
		}
		wantAccount(t, e, "former", id, isFormer)
		invite := e.scalar(`SELECT id FROM invites WHERE user_id=?`, id).(string)
		if n := e.scalar(`SELECT count(*) FROM invite_subteams WHERE invite_id=?`, invite); n != int64(0) {
			t.Fatalf("the invite keeps %v teams", n)
		}
		expectStatus(t, "the invite's teams", e.do("PATCH", "/api/invites/"+invite, giveTeams("team-build"), director), 409)
		e.mustOK(e.do("PATCH", "/api/invites/"+invite, map[string]any{"name": "Alex C"}, director))

		back := e.mustOK(e.post(path+"/make-officer", giveTeams("team-build"), director))
		if teamIDs(back, "officer", "subteams") != "team-build" || back.at("officer", "active") != true {
			t.Fatalf("profile %t, again: %s", profile, back.Raw)
		}
		if n := e.scalar(`SELECT count(*) FROM officer_subteams WHERE user_id=?`, id); n != teams {
			t.Fatalf("profile %t: %v memberships, want %d", profile, n, teams)
		}
		// Setup goes on with the new team.
		if p := e.mustOK(save()); teamIDs(p, "profile", "subteams") != "team-build" {
			t.Fatalf("profile after: %s", p.Raw)
		}
		e.mustOK(e.post("/api/me/onboarding/complete", nil, e.as(id)))
		wantAccount(t, e, "set up", id, isOfficer)
	}
}

// An account that is only off stays what it was, can be turned on as before, and can be made former.
func TestDeactivatedIsNotFormer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.giveSchoolEmail("user-priya")
	director := e.director()
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": false}, director))
	wantAccount(t, e, "deactivated", "user-priya", "active=0 owner=0 teams=1 former=0")
	expectStatus(t, "“again” for someone who isn't former", e.post(priyaToOfficer, giveTeams("team-build"), director), 409)
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": true}, director))
	wantAccount(t, e, "reactivated", "user-priya", isOfficer)
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": false}, director))
	e.mustOK(e.post(priyaToFormer, sawTeams(false, "team-events"), director))
	wantAccount(t, e, "made former while off", "user-priya", isFormer)
}

// Deleting a team moves its people as before, leaves former officers without one, and the deleted
// team is no longer offered.
func TestDeletingATeamAndFormerOfficers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.owner()
	e.mustOK(e.post(priyaToFormer, sawTeams(true, "team-events"), owner))
	expectStatus(t, "deleting the team", e.do("DELETE", "/api/subteams/team-events?reassignTo=team-build", nil, owner), 204)
	wantAccount(t, e, "the former officer", "user-priya", isFormer)
	wantAccount(t, e, "someone still on it", "user-ava", isOfficer)
	if r := e.mustOK(e.get("/api/officers/user-priya", owner)); len(r.list("officer", "former", "subteams")) != 0 {
		t.Fatalf("offers a team that is gone: %s", r.Raw)
	}
}

// Undo of a member's removal restores the member and leaves a former officer's account off, without
// ownership, and says so. An ordinary removal is undone as before (TestMemberRemoveAndUndoWithAccessSync).
func TestMemberUndoLeavesAFormerOfficerOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.owner()
	withD1(t, e)
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya@uw.example"}, owner))
	e.mustOK(e.post("/api/admin/owners/user-priya", nil, owner))
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post(priyaToFormer, sawTeams(false, "team-events"), owner))
	detail := e.mustOK(e.get("/api/members/m-priya", owner))
	if detail.str("removal", "accounts", 0, "state") != "left_off" || !strings.Contains(detail.str("removal", "access", "message"), "Undo leaves Priya Shah’s officer account off") {
		t.Fatalf("doesn't say so: %s", detail.Raw)
	}
	if r := e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner)); r.str("accountsLeftOff", 0) != "Priya Shah" {
		t.Fatalf("the Undo doesn't say so: %s", r.Raw)
	}
	if n := e.scalar(`SELECT count(*) FROM members_mirror WHERE person_id='m-priya'`); n != int64(1) {
		t.Fatal("the member isn't back")
	}
	wantAccount(t, e, "after Undo", "user-priya", isFormer)
}

// Google meetings through a team or the person drop them; an address typed in by hand stays, as
// docs/api.md says.
func TestFormerOfficerLeavesCalendarInvitations(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	guests := func(id string) string {
		g, _ := f.event("internal", e.orgGoogleID(id))
		out := []string{}
		for _, a := range g.Attendees {
			out = append(out, a.Email)
		}
		return strings.Join(out, ",")
	}
	meeting := func(kind, ref string) string {
		return e.meeting(map[string]any{"calendarKey": "internal", "title": "Sync " + kind, "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z",
			"invitees": []any{map[string]any{"kind": kind, "ref": ref}}})
	}
	const priya = "priya@example.org"
	team, person, typed := meeting("subteam", "team-events"), meeting("user", "user-priya"), meeting("email", priya)
	for _, id := range []string{team, person, typed} {
		if !strings.Contains(guests(id), priya) {
			t.Fatalf("not invited to begin with: %q", guests(id))
		}
	}
	e.mustOK(e.post(priyaToFormer, sawTeams(true, "team-events"), e.director()))
	e.syncOrg(0)
	if strings.Contains(guests(team), priya) || strings.Contains(guests(person), priya) {
		t.Errorf("still invited: team %q, person %q", guests(team), guests(person))
	}
	if !strings.Contains(guests(typed), priya) {
		t.Errorf("the typed address went: %q", guests(typed))
	}
}

// Making someone former ends what an older Undo may do with the account for good, not only while
// they are former. The member comes back all the same.
func TestOldMemberUndoAfterFormerOfficerWasMadeAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.owner()
	withD1(t, e)
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya@uw.example"}, owner))
	e.mustOK(e.post("/api/admin/owners/user-priya", nil, owner))
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post(priyaToFormer, sawTeams(false, "team-events"), owner))
	e.mustOK(e.post(priyaToOfficer, giveTeams("team-events"), owner))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": false}, owner))
	r := e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if r.str("accountsLeftOff", 0) != "Priya Shah" || e.scalar(`SELECT count(*) FROM members_mirror WHERE person_id='m-priya'`) != int64(1) {
		t.Fatalf("Undo: %s", r.Raw)
	}
	wantAccount(t, e, "after the old Undo", "user-priya", "active=0 owner=0 teams=1 former=0")
}

// Accounts tells only Edit officers who is a former officer, also when it refuses.
func TestFormerStatusNeedsEditOfficers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustOK(e.post(priyaToFormer, sawTeams(true, "team-events"), e.director()))
	e.exec(`DELETE FROM team_permissions WHERE subteam_id='team-operations'`)
	only := grant(t, e, auth.DeactivateAccounts)
	if r := e.mustOK(e.get("/api/admin/users", only)); strings.Contains(string(r.Raw), "former") {
		t.Errorf("says who is former: %s", r.Raw)
	}
	r := e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": true}, only)
	if r.Status != 409 || strings.Contains(strings.ToLower(string(r.Raw)), "former") || !strings.Contains(string(r.Raw), "can't be turned on here") {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
}

// Somebody becomes a former officer while Cloudflare still works on a Delete it then refuses. What
// the refusal puts back must not give the Undo its power over the account again.
func TestRefusedDeleteKeepsFormerOfficersOutOfUndo(t *testing.T) {
	t.Parallel()
	for _, again := range []bool{false, true} {
		e := newEnv(t)
		owner := e.owner()
		d1 := withD1(t, e)
		p := proxyD1(t, e, d1)
		e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya@uw.example"}, owner))
		e.mustOK(e.post("/api/admin/owners/user-priya", nil, owner))
		e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		d1.exec(priyaAgain) // so that there is something to delete in D1
		preview := e.mustOK(e.get("/api/members/m-priya/delete-preview", owner))
		var made reply
		p.on(func(w http.ResponseWriter, body string, pass func()) bool {
			if !strings.Contains(body, deletePeople) {
				return false
			}
			made = e.post(priyaToFormer, sawTeams(false, "team-events"), owner)
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"success":false,"result":null,"errors":[{"code":7500,"message":"refused"}]}`)
			return true
		})
		r := e.post("/api/members/m-priya/delete", map[string]any{"confirmName": "Priya Member", "fingerprint": preview.str("fingerprint"), "registeredAgain": true}, owner)
		p.on(nil)
		if r.Status != 502 || !strings.Contains(r.str("error", "message"), "refused") || made.Status != 200 {
			t.Fatalf("setup: delete %d %s, former %d %s", r.Status, r.Raw, made.Status, made.Raw)
		}
		want := isFormer
		if again {
			e.mustOK(e.post(priyaToOfficer, giveTeams("team-events"), owner))
			e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": false}, owner))
			want = "active=0 owner=0 teams=1 former=0"
		}
		undone := e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{"registeredAgain": true}, owner))
		if undone.str("accountsLeftOff", 0) != "Priya Shah" {
			t.Errorf("again %t: Undo says %s", again, undone.Raw)
		}
		wantAccount(t, e, "after Undo", "user-priya", want)
	}
}

// Who is a former officer is for Edit officers: not for someone who can only invite, and not for
// an Admin who opens the removed member.
func TestFormerStatusElsewhereNeedsEditOfficers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.owner()
	withD1(t, e)
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya@uw.example"}, owner))
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.exec(`DELETE FROM team_permissions WHERE subteam_id='team-operations'`)
	invite := func(who actor) reply {
		return e.post("/api/invites", map[string]any{"name": "Priya", "discordId": "100000000000000002", "schoolEmail": "other@signin.example", "subteamIds": []string{"team-build"}}, who)
	}
	inviter := grant(t, e, auth.InviteOfficers)
	off := invite(inviter)
	e.mustOK(e.post(priyaToFormer, sawTeams(false, "team-events"), owner))
	if r := invite(inviter); r.Status != 409 || string(r.Raw) != string(off.Raw) || !strings.Contains(r.str("error", "message"), "Edit officers and Deactivate accounts") {
		t.Errorf("an invite tells a former officer (%s) from an account that is off (%s)", r.Raw, off.Raw)
	}
	e.exec(`DELETE FROM team_permissions WHERE subteam_id='team-operations'`)
	admin := grant(t, e, auth.Admin)
	for _, path := range []string{"/api/members/m-priya", "/api/members?removed=yes"} {
		r := e.mustOK(e.get(path, admin))
		if strings.Contains(string(r.Raw), "left_off") || strings.Contains(string(r.Raw), "former officer") || !strings.Contains(string(r.Raw), `"state":"off"`) {
			t.Errorf("%s: %s", path, r.Raw)
		}
	}
}

// The link says who someone is, so it stays. The officer's place in the Members list goes with the
// account and comes back with it.
func TestFormerOfficerKeepsTheMemberLink(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.giveSchoolEmail("user-priya")
	withD1(t, e)
	director := e.director()
	e.linkOfficer("user-priya", "m-plain")
	badge := func() string {
		r := e.mustOK(e.get("/api/members", director))
		for i := range r.list("officers") {
			if r.str("officers", i, "id") == "user-priya" {
				return r.str("officers", i, "memberId")
			}
		}
		return "none"
	}
	if got := badge(); got != "m-plain" {
		t.Fatalf("setup: badge on %s", got)
	}
	e.mustOK(e.post(priyaToFormer, sawTeams(true, "team-events"), director))
	e.wantLinked("former", "user-priya", "m-plain")
	if got := badge(); got != "none" {
		t.Errorf("former: badge on %s", got)
	}
	e.mustOK(e.post(priyaToOfficer, giveTeams("team-events"), director))
	e.wantLinked("again", "user-priya", "m-plain")
	if got := badge(); got != "m-plain" {
		t.Errorf("again: badge on %s", got)
	}
}
