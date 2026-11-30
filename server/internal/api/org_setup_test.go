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

// A new production install: the bootstrap owner has no invite, no profile and only the
// Design team to choose from. Organization setup is what lets them through.
func TestOrgSetupOnANewInstall(t *testing.T) {
	e, ownerID := newBareEnv(t)
	owner := e.as(ownerID)
	invite := map[string]any{"name": "Sam Lee", "discordId": "100000000000000777", "subteamId": "team-design"}
	account := map[string]any{"name": "Noor Ali", "discordId": "100000000000000778", "subteamId": "team-design"}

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
		expectStatus(t, name+" renames a team", e.do("PATCH", "/api/subteams/team-design", map[string]any{"name": "Rogue"}, who), 403)
		expectStatus(t, name+" deletes a team", e.do("DELETE", "/api/subteams/team-design", nil, who), 403)
		expectStatus(t, name+" names the organization", e.do("PUT", "/api/club/settings", map[string]any{"orgName": "Rogue", "clubTimezone": "America/Chicago", "location": "Austin, TX"}, who), 403)
		e.mustOK(e.get("/api/subteams", who))
	}
	expectStatus(t, "signed out", e.get("/api/subteams", anon), 401)

	// Completion says what is missing, one thing at a time.
	r := e.post("/api/org-setup/complete", nil, owner)
	expectCode(t, "complete with nothing set", r, 409, "org_setup_incomplete")
	if got := r.list("error", "details", "missing"); len(got) != 2 || got[0] != "orgName" || got[1] != "teams" {
		t.Fatalf("missing = %v", got)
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

	// Teams.
	created := e.post("/api/subteams", map[string]any{"name": " Operations "}, owner)
	if created.Status != 201 || created.str("subteam", "name") != "Operations" || created.num("subteam", "members") != 0 {
		t.Fatalf("create team: %d %s", created.Status, created.Raw)
	}
	ops := created.str("subteam", "id")
	expectCode(t, "same name, other case", e.post("/api/subteams", map[string]any{"name": "OPERATIONS"}, owner), 409, "team_name_taken")
	expectCode(t, "a second Design", e.post("/api/subteams", map[string]any{"name": "design"}, owner), 409, "design_team_protected")
	expectStatus(t, "empty team name", e.post("/api/subteams", map[string]any{"name": "  "}, owner), 400)
	expectStatus(t, "61-character team name", e.post("/api/subteams", map[string]any{"name": strings.Repeat("x", 61)}, owner), 400)
	expectCode(t, "rename Design", e.do("PATCH", "/api/subteams/team-design", map[string]any{"name": "Creative"}, owner), 409, "design_team_protected")
	expectCode(t, "rename to Design", e.do("PATCH", "/api/subteams/"+ops, map[string]any{"name": "DESIGN"}, owner), 409, "design_team_protected")
	expectStatus(t, "rename unknown", e.do("PATCH", "/api/subteams/nope", map[string]any{"name": "Anything"}, owner), 404)
	expectCode(t, "delete Design", e.do("DELETE", "/api/subteams/team-design", nil, owner), 409, "design_team_protected")
	expectCode(t, "delete the only team", e.do("DELETE", "/api/subteams/"+ops, nil, owner), 409, "last_team")
	if renamed := e.mustOK(e.do("PATCH", "/api/subteams/"+ops, map[string]any{"name": "Ops"}, owner)); renamed.str("subteam", "name") != "Ops" {
		t.Fatalf("rename: %s", renamed.Raw)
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
	if e.mustOK(e.get("/api/me", owner)).at("orgSetupRequired") != false {
		t.Fatal("/api/me still asks for setup")
	}

	// The owner can now finish their own onboarding: there is a team to pick. Leadership may
	// also pick Design, which nobody else can for themselves.
	expectStatus(t, "officer picks Design", e.do("PUT", "/api/me/profile", map[string]any{"phone": "2065550100", "birthday": "01-15", "subteamId": "team-design"}, officer), 403)
	e.mustOK(e.do("PUT", "/api/me/profile", map[string]any{"phone": "2065550100", "birthday": "01-15", "subteamId": ops}, owner))
	finished := e.mustOK(e.post("/api/me/onboarding/complete", nil, owner))
	if finished.at("onboarding") != nil || e.mustOK(e.get("/api/me", owner)).at("onboarding") != nil {
		t.Fatalf("the owner's onboarding did not finish: %s", finished.Raw)
	}

	// And people can be added.
	invite["subteamId"], account["subteamId"] = ops, ops
	if sent := e.mustOK(e.post("/api/invites", invite, owner)); sent.str("invite", "subteam", "name") != "Ops" {
		t.Fatalf("invite: %s", sent.Raw)
	}
	e.mustOK(e.post("/api/admin/users", account, owner))

	// A team in use says so with counts, and moves everything when told where.
	second := e.post("/api/subteams", map[string]any{"name": "Events"}, owner)
	events := second.str("subteam", "id")
	list := e.mustOK(e.get("/api/subteams", owner)).list("subteams")
	if len(list) != 3 {
		t.Fatalf("teams: %v", list)
	}
	inUse := e.do("DELETE", "/api/subteams/"+ops, nil, owner)
	expectCode(t, "delete a team in use", inUse, 409, "team_in_use")
	// The owner's profile; Sam's invite and the invite row behind Noor's account.
	if inUse.num("error", "details", "profiles") != 1 || inUse.num("error", "details", "invites") != 2 {
		t.Fatalf("usage: %s", inUse.Raw)
	}
	expectStatus(t, "reassign to itself", e.do("DELETE", "/api/subteams/"+ops+"?reassignTo="+ops, nil, owner), 400)
	expectStatus(t, "reassign to nowhere", e.do("DELETE", "/api/subteams/"+ops+"?reassignTo=nope", nil, owner), 400)
	if gone := e.do("DELETE", "/api/subteams/"+ops+"?reassignTo="+url.QueryEscape(events), nil, owner); gone.Status != 204 || len(gone.Raw) != 0 {
		t.Fatalf("delete with reassign: %d %s", gone.Status, gone.Raw)
	}
	if e.mustOK(e.get("/api/me/profile", owner)).str("profile", "subteam", "name") != "Events" {
		t.Fatal("the owner's profile did not move to Events")
	}
	if n := e.auditCount("subteam.deleted", ops); n != 1 {
		t.Fatalf("subteam.deleted audited %d times", n)
	}
	expectStatus(t, "delete unknown", e.do("DELETE", "/api/subteams/"+ops, nil, owner), 404)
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
	e.mustOK(e.post("/api/invites", map[string]any{"name": "Sam Lee", "discordId": "100000000000000777", "subteamId": "team-events", "method": "dm"}, d))
	e.exec(`UPDATE club_settings SET org_name='' WHERE id=1`)
	e.mustOK(e.post("/api/invites", map[string]any{"name": "Kai Ito", "discordId": "100000000000000779", "subteamId": "team-events", "method": "dm"}, d))
	if len(dms.sent) != 2 || !strings.Contains(dms.sent[0], "added you to the CSEED officer team (Events)") || !strings.Contains(dms.sent[1], "added you to the officer team (Events)") {
		t.Fatalf("DMs: %q", dms.sent)
	}
}
