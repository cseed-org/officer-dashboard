package api

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
)

func (e *testEnv) addUser(id, discordID, role string) actor {
	e.t.Helper()
	err := e.db.Write(context.Background(), func(w *store.Queries) error {
		now := store.Ms(e.clock.UnixMilli())
		return w.InsertUser(context.Background(), store.User{ID: id, DiscordID: discordID, Name: "Test " + role, Role: role, Active: true, CreatedAt: now, UpdatedAt: now})
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return e.as(id)
}

func expectCode(t *testing.T, label string, r reply, status int, code string) {
	t.Helper()
	if r.Status != status || r.str("error", "code") != code {
		t.Fatalf("%s: got %d %s, want %d %s", label, r.Status, r.Raw, status, code)
	}
}

// A new production install: the bootstrap owner has no invite, no profile and no team to
// choose from. Organization setup is what lets them through.
func TestOrgSetupOnANewInstall(t *testing.T) {
	e, ownerID := newBareEnv(t)
	owner := e.as(ownerID)
	invite := map[string]any{"name": "Sam Lee", "discordId": "100000000000000777", "accessEmail": "sam.lee@signin.example", "subteamIds": []string{"team-none"}}
	account := map[string]any{"name": "Noor Ali", "discordId": "100000000000000778", "accessEmail": "noor.ali@signin.example", "subteamIds": []string{"team-none"}}
	if teams := e.mustOK(e.get("/api/subteams", owner)).list("subteams"); len(teams) != 0 {
		t.Fatalf("a new install has no preset team: %v", teams)
	}

	me := e.mustOK(e.get("/api/me", owner))
	if me.at("orgSetupRequired") != true || me.at("onboarding") == nil {
		t.Fatalf("a new install needs setup and the owner still has onboarding ahead: %s", me.Raw)
	}
	if got := e.mustOK(e.get("/api/club/settings", owner)).at("orgName"); got != "" {
		t.Fatalf("a new install has no organization name, got %v", got)
	}

	// Nobody is added before setup is finished.
	expectCode(t, "invite before setup", e.post("/api/invites", invite, owner), 409, "org_setup_required")
	expectCode(t, "add officer before setup", e.post("/api/admin/users", account, owner), 409, "org_setup_required")
	if n := e.scalar(`SELECT (SELECT count(*) FROM invites) + (SELECT count(*) FROM users)`); n != int64(1) {
		t.Fatalf("a refused invite or account left rows behind: %v", n)
	}

	// Only leadership finishes setup or changes teams.
	director := e.addUser("u-director", "100000000000000002", auth.RoleDirector)
	officer := e.addUser("u-officer", "100000000000000003", auth.RoleOfficer)
	for name, who := range map[string]actor{"director": director, "officer": officer} {
		expectStatus(t, name+" completes setup", e.post("/api/org-setup/complete", nil, who), 403)
		expectStatus(t, name+" creates a team", e.post("/api/subteams", map[string]any{"name": "Rogue"}, who), 403)
		expectStatus(t, name+" renames a team", e.do("PATCH", "/api/subteams/team-any", map[string]any{"name": "Rogue", "handlesDesign": true}, who), 403)
		expectStatus(t, name+" deletes a team", e.do("DELETE", "/api/subteams/team-any", nil, who), 403)
		expectStatus(t, name+" names the organization", e.do("PUT", "/api/club/settings", map[string]any{"orgName": "Rogue", "clubTimezone": "America/Chicago", "location": "Austin, TX"}, who), 403)
		e.mustOK(e.get("/api/subteams", who))
	}
	expectStatus(t, "signed out", e.get("/api/subteams", anon), 401)

	// Completion says what is missing, one thing at a time.
	r := e.post("/api/org-setup/complete", nil, owner)
	expectCode(t, "complete with nothing set", r, 409, "org_setup_incomplete")
	if got := r.list("error", "details", "missing"); len(got) != 3 || got[0] != "orgName" || got[1] != "teams" || got[2] != "signInEmail" {
		t.Fatalf("missing = %v", got)
	}
	// The bootstrap owner has no sign-in email, and this server does not verify Cloudflare
	// Access, so the owner types their own. Only leadership reaches the field.
	for name, who := range map[string]actor{"director": director, "officer": officer} {
		expectStatus(t, name+" reads the sign-in email field", e.get("/api/org-setup/sign-in-email", who), 403)
		expectStatus(t, name+" sets the sign-in email field", e.do("PUT", "/api/org-setup/sign-in-email", map[string]any{"accessEmail": "x@example.org"}, who), 403)
	}
	if got := e.mustOK(e.get("/api/org-setup/sign-in-email", owner)); got.at("email") != nil || got.at("verified") != false {
		t.Fatalf("sign-in email before it is set: %s", got.Raw)
	}
	for name, body := range map[string]map[string]any{"missing": {}, "null": {"accessEmail": nil}, "blank": {"accessEmail": "  "}, "not an email": {"accessEmail": "owner"}} {
		expectStatus(t, "sign-in email "+name, e.do("PUT", "/api/org-setup/sign-in-email", body, owner), 400)
	}
	if got := e.mustOK(e.do("PUT", "/api/org-setup/sign-in-email", map[string]any{"accessEmail": " Owner@Example.org "}, owner)); got.str("email") != "owner@example.org" {
		t.Fatalf("sign-in email saved as %s", got.Raw)
	}
	if got := e.scalar(`SELECT access_email FROM users WHERE is_owner=1`); got != "owner@example.org" {
		t.Fatalf("owner access email = %v", got)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='user.updated' AND after_json LIKE '%owner@example.org%'`).(int64); n != 1 {
		t.Fatalf("setting the owner's sign-in email wrote %d audit rows", n)
	}
	expectStatus(t, "blank organization name", e.do("PUT", "/api/club/settings", map[string]any{"orgName": "   ", "clubTimezone": "America/Chicago", "location": "Austin, TX"}, owner), 400)
	expectStatus(t, "81-character organization name", e.do("PUT", "/api/club/settings", map[string]any{"orgName": strings.Repeat("x", 81), "clubTimezone": "America/Chicago", "location": "Austin, TX"}, owner), 400)
	saved := e.mustOK(e.do("PUT", "/api/club/settings", map[string]any{"orgName": "  Longhorn Builders  ", "clubTimezone": "America/Chicago", "location": "Austin, TX"}, owner))
	if saved.str("orgName") != "Longhorn Builders" || saved.str("clubTimezone") != "America/Chicago" {
		t.Fatalf("settings %s", saved.Raw)
	}
	// A save that leaves the name out (the Settings time zone and links forms) keeps it.
	if kept := e.mustOK(e.do("PUT", "/api/club/settings", map[string]any{"clubTimezone": "America/Chicago", "location": "Austin, Texas"}, owner)); kept.str("orgName") != "Longhorn Builders" {
		t.Fatalf("a save without orgName dropped it: %s", kept.Raw)
	}
	r = e.post("/api/org-setup/complete", nil, owner)
	expectCode(t, "complete with no team", r, 409, "org_setup_incomplete")
	if got := r.list("error", "details", "missing"); len(got) != 1 || got[0] != "teams" {
		t.Fatalf("missing = %v", got)
	}

	// Teams. No name is reserved, and any team can be renamed or removed.
	created := e.post("/api/subteams", map[string]any{"name": " Operations "}, owner)
	if created.Status != 201 || created.str("subteam", "name") != "Operations" || created.num("subteam", "members") != 0 || created.at("subteam", "handlesDesign") != false {
		t.Fatalf("create team: %d %s", created.Status, created.Raw)
	}
	ops := created.str("subteam", "id")
	expectCode(t, "same name, other case", e.post("/api/subteams", map[string]any{"name": "OPERATIONS"}, owner), 409, "team_name_taken")
	expectStatus(t, "empty team name", e.post("/api/subteams", map[string]any{"name": "  "}, owner), 400)
	expectStatus(t, "61-character team name", e.post("/api/subteams", map[string]any{"name": strings.Repeat("x", 61)}, owner), 400)
	expectStatus(t, "rename unknown", e.do("PATCH", "/api/subteams/nope", map[string]any{"name": "Anything"}, owner), 404)
	expectStatus(t, "a change with nothing in it", e.do("PATCH", "/api/subteams/"+ops, map[string]any{}, owner), 400)
	if renamed := e.mustOK(e.do("PATCH", "/api/subteams/"+ops, map[string]any{"name": "Ops"}, owner)); renamed.str("subteam", "name") != "Ops" {
		t.Fatalf("rename: %s", renamed.Raw)
	}
	// A team called Design is a team like any other: the name gives nothing until the switch is on.
	made := e.post("/api/subteams", map[string]any{"name": "design"}, owner)
	if made.Status != 201 || made.at("subteam", "handlesDesign") != false {
		t.Fatalf("a team named design: %d %s", made.Status, made.Raw)
	}
	design := made.str("subteam", "id")
	if on := e.mustOK(e.do("PATCH", "/api/subteams/"+design, map[string]any{"handlesDesign": true}, owner)); on.at("subteam", "handlesDesign") != true || on.str("subteam", "name") != "design" {
		t.Fatalf("switch on: %s", on.Raw)
	}
	if both := e.mustOK(e.do("PATCH", "/api/subteams/"+design, map[string]any{"name": "Creative", "handlesDesign": true}, owner)); both.str("subteam", "name") != "Creative" || both.at("subteam", "handlesDesign") != true {
		t.Fatalf("rename the design team: %s", both.Raw)
	}
	expectStatus(t, "a switch that is not a boolean", e.do("PATCH", "/api/subteams/"+design, map[string]any{"handlesDesign": "yes"}, owner), 400)
	listed := e.mustOK(e.get("/api/subteams", officer))
	if listed.str("subteams", 0, "name") != "Creative" || listed.at("subteams", 0, "handlesDesign") != true || listed.at("subteams", 1, "handlesDesign") != false {
		t.Fatalf("list: %s", listed.Raw)
	}
	// Several teams may have the switch.
	if second := e.post("/api/subteams", map[string]any{"name": "Media", "handlesDesign": true}, owner); second.Status != 201 || second.at("subteam", "handlesDesign") != true {
		t.Fatalf("a second design team: %d %s", second.Status, second.Raw)
	} else if gone := e.do("DELETE", "/api/subteams/"+second.str("subteam", "id"), nil, owner); gone.Status != 204 {
		t.Fatalf("delete a design team: %d %s", gone.Status, gone.Raw)
	}

	// Finish. A second call changes nothing.
	done := e.mustOK(e.post("/api/org-setup/complete", nil, owner))
	if done.at("orgSetupRequired") != false {
		t.Fatalf("complete: %s", done.Raw)
	}
	at := e.scalar(`SELECT org_setup_completed_at FROM club_settings WHERE id=1`)
	if at != e.clock.UnixMilli() {
		t.Fatalf("completed at %v", at)
	}
	e.clock = e.clock.Add(5 * 60e9)
	again := e.mustOK(e.post("/api/org-setup/complete", nil, owner))
	if again.at("orgSetupRequired") != false || e.scalar(`SELECT org_setup_completed_at FROM club_settings WHERE id=1`) != at {
		t.Fatalf("a second completion changed something: %s", again.Raw)
	}
	if n := e.auditCount("org_setup.completed", "1"); n != 1 {
		t.Fatalf("org_setup.completed audited %d times", n)
	}
	for action, n := range map[string]int64{"subteam.created": 1, "subteam.renamed": 1} {
		if got := e.auditCount(action, ops); got != n {
			t.Errorf("%s audited %d times, want %d", action, got, n)
		}
	}
	if got := e.auditCount("subteam.updated", design); got != 1 {
		t.Errorf("the switch change was audited %d times", got)
	}
	if e.mustOK(e.get("/api/me", owner)).at("orgSetupRequired") != false {
		t.Fatal("/api/me still asks for setup")
	}

	// The owner can now finish their own onboarding: there are teams to pick, and they take
	// two, one of which handles design requests. Nobody without leadership adds themselves
	// to such a team.
	base := map[string]any{"phone": "2065550100", "birthday": "01-15"}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	expectStatus(t, "officer picks a design team", e.do("PUT", "/api/me/profile", with(map[string]any{"subteamIds": []string{design}}), officer), 403)
	expectStatus(t, "officer picks a design team among others", e.do("PUT", "/api/me/profile", with(map[string]any{"subteamIds": []string{ops, design}}), officer), 403)
	expectStatus(t, "officer picks no team", e.do("PUT", "/api/me/profile", base, officer), 400)
	expectStatus(t, "officer picks an empty list", e.do("PUT", "/api/me/profile", with(map[string]any{"subteamIds": []string{}}), officer), 400)
	expectStatus(t, "officer picks an unknown team", e.do("PUT", "/api/me/profile", with(map[string]any{"subteamIds": []string{"nope"}}), officer), 400)
	if got := e.scalar(`SELECT count(*) FROM officer_profiles`); got != int64(0) {
		t.Fatalf("a refused save left a profile: %v", got)
	}
	if picked := e.mustOK(e.do("PUT", "/api/me/profile", with(map[string]any{"subteamIds": []string{ops}}), officer)); picked.str("profile", "subteams", 0, "name") != "Ops" || picked.at("subteamLocked") != true {
		t.Fatalf("officer's pick: %s", picked.Raw)
	}
	// Once they have teams, only a director changes them.
	expectStatus(t, "officer adds a design team later", e.do("PUT", "/api/me/profile", with(map[string]any{"subteamIds": []string{ops, design}}), officer), 403)
	if before := e.mustOK(e.get("/api/me/profile", owner)); before.at("subteamLocked") != false || len(before.list("subteams")) != 2 {
		t.Fatalf("the owner chooses their own teams: %s", before.Raw)
	}
	// The single subteamId older clients send still works, as a list of one.
	if one := e.mustOK(e.do("PUT", "/api/me/profile", with(map[string]any{"subteamId": ops}), owner)); len(one.list("profile", "subteams")) != 1 || one.str("profile", "subteams", 0, "name") != "Ops" {
		t.Fatalf("owner with one team: %s", one.Raw)
	}
	two := e.mustOK(e.do("PUT", "/api/me/profile", with(map[string]any{"subteamIds": []string{ops, design, ops}}), owner))
	if len(two.list("profile", "subteams")) != 2 || two.str("profile", "subteams", 0, "name") != "Creative" || two.str("profile", "subteams", 1, "name") != "Ops" || two.at("subteamLocked") != false {
		t.Fatalf("owner with two teams: %s", two.Raw)
	}
	// A save that leaves the teams out keeps them.
	if kept := e.mustOK(e.do("PUT", "/api/me/profile", base, owner)); len(kept.list("profile", "subteams")) != 2 {
		t.Fatalf("a save without teams dropped them: %s", kept.Raw)
	}
	finished := e.mustOK(e.post("/api/me/onboarding/complete", nil, owner))
	if finished.at("onboarding") != nil || e.mustOK(e.get("/api/me", owner)).at("onboarding") != nil {
		t.Fatalf("the owner's onboarding did not finish: %s", finished.Raw)
	}
	if board := e.mustOK(e.get("/api/design-requests", owner)); board.at("viewer", "isDesigner") != true {
		t.Fatalf("the owner is on a team that handles design requests: %s", board.Raw)
	}
	e.mustOK(e.post("/api/me/onboarding/complete", nil, officer))
	if board := e.mustOK(e.get("/api/design-requests", officer)); board.at("viewer", "isDesigner") != false {
		t.Fatalf("the officer is not a designer: %s", board.Raw)
	}

	// And people can be added, on one team or several.
	expectStatus(t, "invite with no team", e.post("/api/invites", map[string]any{"name": "Sam Lee", "discordId": "100000000000000777", "accessEmail": "u100000000000000777@signin.example"}, owner), 400)
	expectStatus(t, "invite with an unknown team", e.post("/api/invites", invite, owner), 400)
	invite["subteamIds"], account["subteamIds"] = []string{ops, design}, []string{ops}
	sent := e.mustOK(e.post("/api/invites", invite, owner))
	if len(sent.list("invite", "subteams")) != 2 || sent.str("invite", "subteams", 0, "name") != "Creative" || sent.str("invite", "subteams", 1, "name") != "Ops" {
		t.Fatalf("invite: %s", sent.Raw)
	}
	e.mustOK(e.post("/api/admin/users", account, owner))

	// A team in use says so with counts. Removing it gives its target to whoever would be
	// left with no team; anyone with another team just loses this one.
	second := e.post("/api/subteams", map[string]any{"name": "Events"}, owner)
	events := second.str("subteam", "id")
	list := e.mustOK(e.get("/api/subteams", owner)).list("subteams")
	if len(list) != 3 {
		t.Fatalf("teams: %v", list)
	}
	inUse := e.do("DELETE", "/api/subteams/"+ops, nil, owner)
	expectCode(t, "delete a team in use", inUse, 409, "team_in_use")
	// The owner's and the officer's profiles; Sam's invite and the invite row behind Noor's account.
	if inUse.num("error", "details", "profiles") != 2 || inUse.num("error", "details", "invites") != 2 {
		t.Fatalf("usage: %s", inUse.Raw)
	}
	expectStatus(t, "reassign to itself", e.do("DELETE", "/api/subteams/"+ops+"?reassignTo="+ops, nil, owner), 400)
	expectStatus(t, "reassign to nowhere", e.do("DELETE", "/api/subteams/"+ops+"?reassignTo=nope", nil, owner), 400)
	if gone := e.do("DELETE", "/api/subteams/"+ops+"?reassignTo="+url.QueryEscape(events), nil, owner); gone.Status != 204 || len(gone.Raw) != 0 {
		t.Fatalf("delete with reassign: %d %s", gone.Status, gone.Raw)
	}
	// The owner had Creative too and keeps only that; the officer had nothing else and moves.
	if mine := e.mustOK(e.get("/api/me/profile", owner)); len(mine.list("profile", "subteams")) != 1 || mine.str("profile", "subteams", 0, "name") != "Creative" {
		t.Fatalf("the owner's teams after the removal: %s", mine.Raw)
	}
	if theirs := e.mustOK(e.get("/api/me/profile", officer)); len(theirs.list("profile", "subteams")) != 1 || theirs.str("profile", "subteams", 0, "name") != "Events" {
		t.Fatalf("the officer's teams after the removal: %s", theirs.Raw)
	}
	invites := e.mustOK(e.get("/api/invites", owner))
	for i := range invites.list("invites") {
		want := "Events" // the invite behind Noor's account had only the removed team
		if invites.str("invites", i, "name") == "Sam Lee" {
			want = "Creative"
		}
		if got := invites.list("invites", i, "subteams"); len(got) != 1 || invites.str("invites", i, "subteams", 0, "name") != want {
			t.Errorf("invite %s teams = %v, want %s", invites.str("invites", i, "name"), got, want)
		}
	}
	if n := e.auditCount("subteam.deleted", ops); n != 1 {
		t.Fatalf("subteam.deleted audited %d times", n)
	}
	expectStatus(t, "delete unknown", e.do("DELETE", "/api/subteams/"+ops, nil, owner), 404)
	// The former design team goes like any other; the last remaining team stays.
	if gone := e.do("DELETE", "/api/subteams/"+design+"?reassignTo="+url.QueryEscape(events), nil, owner); gone.Status != 204 {
		t.Fatalf("delete the design team: %d %s", gone.Status, gone.Raw)
	}
	expectCode(t, "delete the last team", e.do("DELETE", "/api/subteams/"+events+"?reassignTo="+url.QueryEscape(events), nil, owner), 409, "last_team")
	expectCode(t, "delete the last team", e.do("DELETE", "/api/subteams/"+events, nil, owner), 409, "last_team")
}

// Before organization setup is complete even the only team can be removed.
func TestOnlyTeamCanBeRemovedBeforeSetupCompletes(t *testing.T) {
	e, ownerID := newBareEnv(t)
	owner := e.as(ownerID)
	made := e.post("/api/subteams", map[string]any{"name": "Typo"}, owner)
	if made.Status != 201 {
		t.Fatalf("create: %s", made.Raw)
	}
	if gone := e.do("DELETE", "/api/subteams/"+made.str("subteam", "id"), nil, owner); gone.Status != 204 {
		t.Fatalf("delete the only team before setup: %d %s", gone.Status, gone.Raw)
	}
	e.mustOK(e.do("PUT", "/api/club/settings", map[string]any{"orgName": "Club", "clubTimezone": "America/Chicago", "location": "Austin, TX"}, owner))
	expectCode(t, "complete with no team", e.post("/api/org-setup/complete", nil, owner), 409, "org_setup_incomplete")
}

// An install that was already in use (the seeded one) is never sent through setup.
func TestSeededInstallNeedsNoOrgSetup(t *testing.T) {
	e := newEnv(t)
	lead := e.as("user-leadership")
	me := e.mustOK(e.get("/api/me", lead))
	if me.at("orgSetupRequired") != false {
		t.Fatalf("a seeded install asked for setup: %s", me.Raw)
	}
	if got := e.mustOK(e.get("/api/club/settings", e.officer())).str("orgName"); got != "CSEED" {
		t.Fatalf("orgName = %q", got)
	}
	if e.srv.landing(context.Background(), "user-leadership", "/events") != "/events" {
		t.Fatal("a seeded install redirected leadership to setup")
	}
	e.mustOK(e.post("/api/org-setup/complete", nil, lead))
	if n := e.auditCount("org_setup.completed", "1"); n != 0 {
		t.Fatalf("completing a finished setup wrote %d audit rows", n)
	}
}

// After sign-in, leadership of a new install lands on organization setup; nobody else does.
func TestSignInLandsLeadershipOnOrgSetup(t *testing.T) {
	e, ownerID := newBareEnv(t)
	ctx := context.Background()
	if got := e.srv.landing(ctx, ownerID, "/events"); got != "/org-setup" {
		t.Fatalf("owner lands on %s", got)
	}
	e.addUser("u-officer", "100000000000000003", auth.RoleOfficer)
	if got := e.srv.landing(ctx, "u-officer", "/events"); got != "/onboarding" {
		t.Fatalf("an officer lands on %s", got)
	}
	if auth.SafeNext("/org-setup") != "/org-setup" {
		t.Fatal("/org-setup is not an allowed post-login target")
	}
	owner := e.as(ownerID)
	e.mustOK(e.do("PUT", "/api/club/settings", map[string]any{"orgName": "Longhorn Builders", "clubTimezone": "America/Chicago", "location": "Austin, TX"}, owner))
	if r := e.post("/api/subteams", map[string]any{"name": "Operations"}, owner); r.Status != 201 {
		t.Fatalf("create team: %s", r.Raw)
	}
	expectCode(t, "complete without a sign-in email", e.post("/api/org-setup/complete", nil, owner), 409, "org_setup_incomplete")
	e.mustOK(e.do("PUT", "/api/org-setup/sign-in-email", map[string]any{"accessEmail": "owner@example.org"}, owner))
	e.mustOK(e.post("/api/org-setup/complete", nil, owner))
	// Setup is done; the owner's own intro and intake come next.
	if got := e.srv.landing(ctx, ownerID, "/events"); got != "/onboarding" {
		t.Fatalf("after setup the owner lands on %s", got)
	}
}

type dmLog struct{ sent []string }

func (d *dmLog) SendDM(_ context.Context, _ string, content string) error {
	d.sent = append(d.sent, content)
	return nil
}

var _ notify.DirectMessenger = (*dmLog)(nil)

// The invite DM names the organization, or just "the officer team" when it has no name.
func TestInviteDMNamesTheOrganization(t *testing.T) {
	dms := &dmLog{}
	e := newEnv(t, func(c *Config) { c.DM = dms })
	d := e.director()
	e.mustOK(e.post("/api/invites", map[string]any{"name": "Sam Lee", "discordId": "100000000000000777", "accessEmail": "u100000000000000777@signin.example", "subteamId": "team-events", "method": "dm"}, d))
	e.exec(`UPDATE club_settings SET org_name='' WHERE id=1`)
	e.mustOK(e.post("/api/invites", map[string]any{"name": "Kai Ito", "discordId": "100000000000000779", "accessEmail": "u100000000000000779@signin.example", "subteamId": "team-events", "method": "dm"}, d))
	if len(dms.sent) != 2 || !strings.Contains(dms.sent[0], "added you to the CSEED officer team (Events)") || !strings.Contains(dms.sent[1], "added you to the officer team (Events)") {
		t.Fatalf("DMs: %q", dms.sent)
	}
}
