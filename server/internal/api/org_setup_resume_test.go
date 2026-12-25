package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"officerdashboard/internal/auth"
)

// The wizard's place is kept on the server, so an owner who leaves at any step and signs in
// again (a new session, another browser or device) lands back in setup at that step, with
// what they saved intact, and is never sent anywhere they cannot continue from.
func TestOrgSetupResumesAtTheFurthestStep(t *testing.T) {
	t.Parallel()
	e, ownerID := newBareEnv(t)
	ctx := context.Background()
	owner := e.as(ownerID)
	progress := func(who actor) (string, bool) {
		t.Helper()
		r := e.mustOK(e.get("/api/org-setup/progress", who))
		return r.str("step"), r.at("completed") == true
	}
	reach := func(step string) reply {
		return e.do("PUT", "/api/org-setup/progress", map[string]any{"step": step}, owner)
	}
	// Each "return" is a brand-new session for the same owner.
	returns := func(want string) {
		t.Helper()
		if got := e.srv.landing(ctx, ownerID, "/events"); got != "/org-setup" {
			t.Fatalf("at %s the owner lands on %s, want /org-setup", want, got)
		}
		again := e.as(ownerID)
		if me := e.mustOK(e.get("/api/me", again)); me.at("orgSetupRequired") != true {
			t.Fatalf("at %s: /api/me no longer asks for setup: %s", want, me.Raw)
		}
		if step, completed := progress(again); step != want || completed {
			t.Fatalf("resumes at %s (completed %v), want %s", step, completed, want)
		}
	}

	if got := e.mustOK(e.get("/api/org-setup/progress", owner)); got.at("completedAt") != nil {
		t.Fatalf("a new install has a completion time: %s", got.Raw)
	}
	if step, completed := progress(owner); step != "organization" || completed {
		t.Fatalf("a new install starts at %s (completed %v)", step, completed)
	}
	returns("organization")

	// Without Manage connections nobody reads or moves the place.
	director := e.addUser("u-director", "100000000000000002", "director")
	officer := e.addUser("u-officer", "100000000000000003", auth.RoleOfficer)
	for name, who := range map[string]actor{"director": director, "officer": officer} {
		expectStatus(t, name+" reads progress", e.get("/api/org-setup/progress", who), 403)
		expectStatus(t, name+" writes progress", e.do("PUT", "/api/org-setup/progress", map[string]any{"step": "teams"}, who), 403)
	}
	expectStatus(t, "signed out", e.get("/api/org-setup/progress", anon), 401)
	for name, body := range map[string]map[string]any{"missing": {}, "unknown": {"step": "billing"}, "a number": {"step": 2}} {
		expectStatus(t, "progress "+name, e.do("PUT", "/api/org-setup/progress", body, owner), 400)
	}
	// Steps after Finish cannot be reached before it.
	expectCode(t, "invite before finishing", reach("invite"), 409, "org_setup_required")
	expectCode(t, "done before finishing", reach("done"), 409, "org_setup_required")
	returns("organization")

	// Step 1 saved, the owner leaves at Teams.
	e.mustOK(e.do("PUT", "/api/club/settings", map[string]any{"orgName": "Longhorn Builders", "clubTimezone": "America/Chicago", "location": "Austin, TX"}, owner))
	e.mustOK(e.do("PUT", "/api/org-setup/sign-in-email", map[string]any{"schoolEmail": "owner@example.org"}, owner))
	if got := e.mustOK(reach("teams")).str("step"); got != "teams" {
		t.Fatalf("reached %s", got)
	}
	returns("teams")
	if got := e.mustOK(e.get("/api/club/settings", e.as(ownerID))).str("orgName"); got != "Longhorn Builders" {
		t.Fatalf("the saved name was lost: %q", got)
	}

	// A team added, the owner leaves at Connections, then at Review.
	if r := e.post("/api/subteams", map[string]any{"name": "Operations"}, owner); r.Status != 201 {
		t.Fatalf("create team: %s", r.Raw)
	}
	e.mustOK(reach("connections"))
	returns("connections")
	e.mustOK(reach("review"))
	returns("review")
	// Going back in the wizard never moves the saved place back.
	if got := e.mustOK(reach("organization")).str("step"); got != "review" {
		t.Fatalf("going back moved the place to %s", got)
	}
	if n := len(e.mustOK(e.get("/api/subteams", e.as(ownerID))).list("subteams")); n != 1 {
		t.Fatalf("teams after returning: %d", n)
	}

	// Finish: the place becomes the invite step, and stays there until the wizard is left.
	e.mustOK(e.post("/api/org-setup/complete", nil, owner))
	if step, completed := progress(e.as(ownerID)); step != "invite" || !completed {
		t.Fatalf("after Finish: %s (completed %v)", step, completed)
	}
	if got := e.mustOK(e.get("/api/org-setup/progress", owner)); got.str("completedAt") != isoMs(e.clock.UnixMilli()) {
		t.Fatalf("completedAt: %s", got.Raw)
	}
	if got := e.mustOK(reach("review")).str("step"); got != "invite" {
		t.Fatalf("Back to Review after Finish moved the place to %s", got)
	}
	// The owner is not held in setup any more: their own onboarding is next.
	if got := e.srv.landing(ctx, ownerID, "/events"); got != "/onboarding" {
		t.Fatalf("after Finish the owner lands on %s", got)
	}
	// Leaving the invite step ends it for everyone, so only an owner records done.
	otherLead := e.addUser("u-lead2", "100000000000000004", auth.RoleLeadership)
	expectStatus(t, "another leadership member closes setup", e.do("PUT", "/api/org-setup/progress", map[string]any{"step": "done"}, otherLead), 403)
	if step, _ := progress(owner); step != "invite" {
		t.Fatalf("a refused done moved the step to %s", step)
	}
	if step, completed := progress(owner); e.mustOK(reach("done")).str("step") != "done" || step != "invite" || !completed {
		t.Fatal("leaving the wizard did not record done")
	}
	// Every forward move is audited once (teams, connections, review, done; invite is
	// org_setup.completed's), and the refused or backward writes are not.
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='org_setup.step'`); n != int64(4) {
		t.Fatalf("org_setup.step audited %v times, want 4", n)
	}
	if a := e.scalar(`SELECT after_json FROM audit_log WHERE action='org_setup.step' ORDER BY rowid DESC LIMIT 1`).(string); !strings.Contains(a, `"step":"done"`) {
		t.Fatalf("last step audit: %s", a)
	}
	if got := e.mustOK(reach("teams")).str("step"); got != "done" {
		t.Fatalf("done moved back to %s", got)
	}
	if n := e.auditCount("org_setup.completed", "1"); n != 1 {
		t.Fatalf("org_setup.completed audited %d times", n)
	}
}

// An install that was in use before the wizard kept its place (or the seeded one) is done.
func TestSeededInstallHasLeftOrgSetup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.mustOK(e.get("/api/org-setup/progress", e.as("user-leadership")))
	if r.str("step") != "done" || r.at("completed") != true {
		t.Fatalf("seeded progress: %s", r.Raw)
	}
}

// An invited person who signed in once has an account. Whatever step they stop at, and
// however long they stay away (the invitation long expired), signing in again resumes their
// setup; they are never shown "invitation unavailable", with or without the old link.
func TestInviteeResumesOnboardingAfterTheInviteExpires(t *testing.T) {
	t.Parallel()
	e := discordEnv(t, `{"id":"`+inviteeID+`","username":"alex","global_name":"Alex"}`, nil)
	inv := e.mustOK(e.post("/api/invites", inviteBody("link"), e.director()))
	token := inv.str("token")
	cb := signInAsInvitee(t, e, "invite="+token+"&next=/")
	if cb.Header.Get("Location") != "/onboarding" {
		t.Fatalf("invitee → %s", cb.Header.Get("Location"))
	}
	alex := actor{cookie: cookieNamed(setCookies(cb), e.srv.sessionCookieName())}
	team := e.mustOK(e.get("/api/me", alex)).str("onboarding", "subteams", 0, "id")

	for step := 1; step <= 5; step++ {
		if step == 2 {
			// The basics are saved when step 1 is left; later steps need them.
			e.mustOK(e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 512 555 0100", "birthday": "03-14", "subteamIds": []string{team}}, alex))
		}
		e.mustOK(e.do("PUT", "/api/me/onboarding", map[string]any{"step": step}, alex))
		if out := e.post("/auth/logout", nil, alex); out.Status != 303 {
			t.Fatalf("sign out: %d", out.Status)
		}
		expectStatus(t, "the old session after signing out", e.get("/api/me", alex), 401)
		// Days later: past the invitation's 7-day expiry, and further each time.
		e.clock = e.clock.Add(9 * 24 * 60 * 60e9)
		for _, query := range []string{"next=/", "invite=" + token + "&next=/", "invite=stale-link&next=/"} {
			cb := signInAsInvitee(t, e, query)
			if got := cb.Header.Get("Location"); got != "/onboarding" {
				t.Fatalf("step %d, sign-in with %q → %s, want /onboarding", step, query, got)
			}
			alex = actor{cookie: cookieNamed(setCookies(cb), e.srv.sessionCookieName())}
		}
		me := e.mustOK(e.get("/api/me", alex))
		if me.at("onboarding") == nil || me.num("onboarding", "step") != int64(step) {
			t.Fatalf("step %d: resumed at %s", step, me.Raw)
		}
	}
	// And they can finish.
	e.mustOK(e.post("/api/me/onboarding/complete", nil, alex))
	if me := e.mustOK(e.get("/api/me", alex)); me.at("onboarding") != nil {
		t.Fatalf("still onboarding after completing: %s", me.Raw)
	}
	if got := e.srv.landing(context.Background(), fmt.Sprint(e.scalar(`SELECT id FROM users WHERE discord_id=?`, inviteeID)), "/events"); got != "/events" {
		t.Fatalf("after finishing they land on %s", got)
	}
}
