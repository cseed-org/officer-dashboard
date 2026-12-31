package api

import (
	"strings"
	"testing"
)

// Regressions from persona (BDD) runs: how officers, approvers, hosts and tokens hand work to each other.

// Someone with Edit officers moves an invitee to another subteam mid-setup; the invitee's next setup save keeps it.
func TestInviteeSubteamMoveSurvivesSetupSave(t *testing.T) {
	t.Parallel()
	e, alex, _ := newInvitee(t, nil)
	e.mustOK(e.do("PUT", "/api/me/profile", validProfile, alex))
	id := e.mustOK(e.get("/api/me", alex)).str("user", "id")
	e.mustOK(e.do("PATCH", "/api/officers/"+id, map[string]any{"subteamIds": []string{"team-design"}}, e.as("user-leadership")))
	e.mustOK(e.do("PUT", "/api/me/profile", validProfile, alex))
	if got := e.mustOK(e.get("/api/me", alex)).str("onboarding", "subteams", 0, "id"); got != "team-design" {
		t.Fatalf("subteam after setup save = %q, want team-design", got)
	}
}

// An expired invite no longer blocks adding the same Discord account from Access.
func TestAdminCreateReplacesExpiredInvite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	body := map[string]any{"name": "Kim", "discordId": "100000000000000888", "schoolEmail": "kim@signin.example", "subteamIds": []string{"team-events"}}
	e.mustOK(e.post("/api/invites", body, e.director()))
	expectStatus(t, "pending invite", e.post("/api/admin/users", body, e.director()), 409)
	if _, err := e.db.W.Exec(`UPDATE invites SET expires_at=1 WHERE discord_id='100000000000000888'`); err != nil {
		t.Fatal(err)
	}
	created := e.mustOK(e.post("/api/admin/users", body, e.director()))
	if created.str("user", "name") != "Kim" {
		t.Fatalf("created %s", created.Raw)
	}
}

// Only the host or Organization settings hands an event to another host, so the "host may rule out
// design" rule can't be bypassed by an officer naming themselves host.
func TestOnlyHostOrDirectorChangesTheHost(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ava, marcus := e.as("user-ava"), e.as("user-marcus")
	id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Hosted", "startsAt": "2026-12-04T02:00:00Z", "hostUserId": "user-ava"}, e.officer())).str("event", "id")
	expectStatus(t, "lead cleared", e.do("PATCH", "/api/events/"+id, map[string]any{"hostUserId": nil}, ava), 400)
	expectStatus(t, "non-host takes over", e.do("PATCH", "/api/events/"+id, map[string]any{"hostUserId": "user-marcus"}, marcus), 403)
	expectStatus(t, "non-host rules out design", e.do("PUT", "/api/events/"+id+"/design-need", map[string]any{"designNeed": "not_needed"}, marcus), 403)
	// Other edits by any officer, re-sending the same host included, still work.
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"location": "Atrium", "hostUserId": "user-ava"}, marcus))
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"hostUserId": "user-marcus"}, ava))
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"hostUserId": "user-ava"}, e.director()))
}

// The design brief and due date use the club's time zone, whoever drafts it.
func TestDesignDraftUsesClubZone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	traveller := e.as("user-marcus")
	e.mustOK(e.do("PUT", "/api/me/prefs", map[string]any{"timezoneMode": "manual", "timezone": "Pacific/Kiritimati"}, traveller))
	home := e.mustOK(e.get("/api/events/event-hack-night/design-request-draft", e.officer()))
	away := e.mustOK(e.get("/api/events/event-hack-night/design-request-draft", traveller))
	if home.str("draft", "brief") != away.str("draft", "brief") || home.str("draft", "dueDate") != away.str("draft", "dueDate") {
		t.Fatalf("drafts differ by viewer zone:\n%s\n%s", home.Raw, away.Raw)
	}
	if !strings.Contains(away.str("draft", "brief"), "PST") {
		t.Fatalf("brief not in club zone: %s", away.str("draft", "brief"))
	}
}

// A settlement amount past what the ledger can safely sum is refused, even for an owner.
func TestSettlementAmountIsBounded(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/requests", with(purchase, "submit", true), e.officer())).str("request", "id")
	e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, e.director()))
	e.mustOK(e.post("/api/requests/"+id+"/transition", map[string]any{"to": "fulfilling"}, e.director()))
	lead := e.as("user-leadership")
	expectStatus(t, "unsafe actual", e.post("/api/requests/"+id+"/transition", map[string]any{"to": "fulfilled", "actualTotalCents": 9007199254740991}, lead), 400)
	e.mustOK(e.post("/api/requests/"+id+"/transition", map[string]any{"to": "fulfilled", "actualTotalCents": 9500}, lead))
}

// A request stuck in "buying" (a manual move or a stale agent claim) goes back to approved:
// allowedTransitions offers it and the API accepts it, and whatever job it had (queued or
// claimed) is cancelled, so the agent cannot buy what an approver then buys by hand.
func TestBuyingRequestGoesBackToApproved(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "agent", "scopes": []string{"agent:jobs"}}, e.director())).str("plaintext")
	id := e.mustOK(e.post("/api/requests", with(purchase, "submit", true), e.officer())).str("request", "id")
	e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, e.director()))
	jobID := findJob(e.get("/api/agent/jobs", bearer(token)), id)
	// Someone marks it as buying by hand: the agent no longer sees a job it can't claim.
	e.mustOK(e.post("/api/requests/"+id+"/transition", map[string]any{"to": "fulfilling"}, e.director()))
	if findJob(e.get("/api/agent/jobs", bearer(token)), id) != "" {
		t.Fatal("queued job listed while the request is being bought")
	}
	expectStatus(t, "approve via transition on submitted", e.post("/api/requests/"+id+"/transition", map[string]any{"to": "approved"}, e.officer()), 403)
	other := e.as("user-leadership")
	if !strings.Contains(string(e.mustOK(e.get("/api/requests/"+id, other)).Raw), `"allowedTransitions":["fulfilled","approved"]`) {
		t.Fatal("approved not offered")
	}
	e.mustOK(e.post("/api/requests/"+id+"/transition", map[string]any{"to": "approved"}, e.director()))
	if findJob(e.get("/api/agent/jobs", bearer(token)), id) != "" {
		t.Fatal("the agent is offered a job the screen says is cancelled")
	}
	if st := e.scalar(`SELECT status FROM fulfillment_jobs WHERE id=?`, jobID); st != "cancelled" {
		t.Fatalf("queued job %v after send-back", st)
	}
	expectStatus(t, "claim after send-back", e.post("/api/agent/jobs/"+jobID+"/claim", nil, bearer(token)), 409)
	// Claimed by the agent, then sent back: the claim is cancelled, so nothing is bought twice.
	id = e.mustOK(e.post("/api/requests", with(purchase, "submit", true), e.officer())).str("request", "id")
	e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, e.director()))
	jobID = findJob(e.get("/api/agent/jobs", bearer(token)), id)
	e.mustOK(e.post("/api/agent/jobs/"+jobID+"/claim", nil, bearer(token)))
	e.mustOK(e.post("/api/requests/"+id+"/transition", map[string]any{"to": "approved"}, e.director()))
	if st := e.scalar(`SELECT status FROM fulfillment_jobs WHERE id=?`, jobID); st != "cancelled" {
		t.Fatalf("claimed job %v after send-back", st)
	}
	expectStatus(t, "stale complete", e.post("/api/agent/jobs/"+jobID+"/complete", map[string]any{"outcome": "done", "actualTotalCents": 9000}, bearer(token)), 409)
	// /transition never stands in for a decision on a submitted request.
	id2 := e.mustOK(e.post("/api/requests", with(purchase, "submit", true), e.officer())).str("request", "id")
	expectStatus(t, "decision via transition", e.post("/api/requests/"+id2+"/transition", map[string]any{"to": "approved"}, e.director()), 409)
}

// When a host is deactivated, others can still edit their event (the editor re-sends the
// stored host), but nobody can newly pick an inactive host.
func TestEventWithDeactivatedHostStaysEditable(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Orphan", "startsAt": "2026-12-04T02:00:00Z", "hostUserId": "user-ava"}, e.officer())).str("event", "id")
	e.mustOK(e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"active": false}, e.director()))
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"location": "Atrium", "hostUserId": "user-ava"}, e.as("user-marcus")))
	other := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Other", "startsAt": "2026-12-05T02:00:00Z"}, e.officer())).str("event", "id")
	expectStatus(t, "inactive host on another event", e.do("PATCH", "/api/events/"+other, map[string]any{"hostUserId": "user-ava"}, e.director()), 400)
}

// Designers see that a linked event was cancelled, and its deadline leaves the calendar.
func TestCancelledEventShowsOnDesignCardAndLeavesCalendar(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Soon", "startsAt": "2026-11-20T02:00:00Z"}, e.officer())).str("event", "id")
	req := e.mustOK(e.post("/api/events/"+id+"/design-requests", map[string]any{"dueDate": "2026-11-12"}, e.officer())).str("request", "id")
	feed := "/api/calendar/feed?start=2026-11-01&end=2026-11-30&sources=design"
	if !strings.Contains(string(e.mustOK(e.get(feed, e.officer())).Raw), req) {
		t.Fatal("design deadline missing before cancel")
	}
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"status": "cancelled"}, e.officer()))
	if got := e.mustOK(e.get("/api/design-requests/"+req, e.officer())).str("request", "event", "status"); got != "cancelled" {
		t.Fatalf("card event status %q", got)
	}
	if strings.Contains(string(e.mustOK(e.get(feed, e.officer())).Raw), req) {
		t.Fatal("cancelled event's design deadline still on the calendar")
	}
}

// Deleting a contact who mentors in Buildspace says why it can't, instead of a generic conflict.
func TestDeletingAnAssignedMentorExplainsWhy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.do("DELETE", "/api/contacts/bs-mentor-maya", nil, e.officer())
	expectStatus(t, "assigned mentor", r, 409)
	if !strings.Contains(r.str("error", "message"), "Buildspace") {
		t.Fatalf("message %s", r.Raw)
	}
	e.exec(`DELETE FROM buildspace_launchpad_mentors WHERE contact_id='bs-mentor-maya'`)
	r = e.do("DELETE", "/api/contacts/bs-mentor-maya", nil, e.officer())
	expectStatus(t, "mentor with check-ins", r, 409)
	if !strings.Contains(r.str("error", "message"), "check-ins") {
		t.Fatalf("message %s", r.Raw)
	}
	// Only this contact's check-ins are read: a row that cannot be read stands in for the history.
	e.exec(`INSERT INTO buildspace_launchpad_activity(id,project_id,person_id,kind,date,body,status,source,created_at) SELECT 'unreadable',project_id,id,'absence','2026-01-01','x','resolved','manual','x' FROM buildspace_launchpad_people WHERE id='bs-person-13'`)
	id := e.mustOK(e.post("/api/contacts", map[string]any{"name": "Ada Example", "types": []string{"speaker"}}, e.officer())).str("contact", "id")
	expectStatus(t, "contact without check-ins", e.do("DELETE", "/api/contacts/"+id, nil, e.officer()), 200)
}
