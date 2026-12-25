package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
)

// Invitations partners send to the org account.

// invite puts an invitation on the org account's own calendar, as Google does when someone
// invites org@example.org. It returns the event id.
func (f *orgFake) invite(organizer string, guests ...string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := fmt.Sprintf("inv%d", len(f.events["primary"])+1)
	attendees := []orgcal.Attendee{{Email: organizer, Organizer: true, ResponseStatus: "accepted"}, {Email: "org@example.org", Self: true, ResponseStatus: "needsAction"}}
	for _, g := range guests {
		attendees = append(attendees, orgcal.Attendee{Email: g, ResponseStatus: "needsAction"})
	}
	f.events["primary"] = append(f.events["primary"], orgcal.Event{
		ID: id, ETag: f.nextETag(), Summary: "Partner sync", Description: "Agenda", Location: "Zoom", Status: "confirmed",
		Start: orgcal.Time{DateTime: "2026-11-20T10:00:00-08:00"}, End: orgcal.Time{DateTime: "2026-11-20T11:00:00-08:00"},
		Attendees: attendees, Organizer: &orgcal.Person{Email: organizer},
	})
	return id
}

// edit changes an event as its organizer would in Google.
func (f *orgFake) edit(cal, id string, change func(*orgcal.Event)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.find(cal, id)
	change(&f.events[cal][i])
	f.events[cal][i].ETag = f.nextETag()
}

func (e *testEnv) inboundRow(gid string) string {
	e.t.Helper()
	id, _ := e.scalar(`SELECT id FROM org_cal_events WHERE inbound_google_id=?`, gid).(string)
	return id
}

func TestOrgInboundImportsAnInvitationAsExternal(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	// Priya is known by her school address too: she is matched as an officer.
	e.exec(`UPDATE users SET school_email='priya@uw.edu' WHERE id='user-priya'`)
	gid := f.invite("partner@acme.com", "priya@uw.edu", "bob@gmail.com")
	e.syncOrg(0)
	id := e.inboundRow(gid)
	if id == "" {
		t.Fatal("not imported")
	}
	r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01&cal=external", e.officer()))
	var found bool
	for i := range r.list("events") {
		if r.str("events", i, "id") != id {
			continue
		}
		found = true
		if r.str("events", i, "origin") != "inbound" || r.str("events", i, "organizerEmail") != "partner@acme.com" || r.str("events", i, "title") != "Partner sync" || r.at("events", i, "sendInvites") != false {
			t.Fatal(string(r.Raw))
		}
		kinds := []string{}
		for j := range r.list("events", i, "invitees") {
			kinds = append(kinds, r.str("events", i, "invitees", j, "kind")+":"+r.str("events", i, "invitees", j, "ref"))
		}
		if got := strings.Join(kinds, ","); got != "email:bob@gmail.com,email:partner@acme.com,user:user-priya" {
			t.Fatal("invitees:", got)
		}
	}
	if !found {
		t.Fatal("not listed")
	}
	// Pulled again: still one row; the organizer moves it: the row follows.
	e.syncOrg(6 * time.Minute)
	if n := e.scalar(`SELECT count(*) FROM org_cal_events WHERE origin='inbound'`).(int64); n != 1 {
		t.Fatal("rows:", n)
	}
	f.edit("primary", gid, func(g *orgcal.Event) {
		g.Start.DateTime, g.End.DateTime = "2026-11-21T10:00:00-08:00", "2026-11-21T11:00:00-08:00"
	})
	e.syncOrg(6 * time.Minute)
	if got := e.scalar(`SELECT starts_at FROM org_cal_events WHERE id=?`, id).(string); got != "2026-11-21T10:00:00-08:00" {
		t.Fatal("organizer's change not applied:", got)
	}
	// Nothing was written to Google for it.
	if n := len(f.writes("PATCH", "/calendars/primary")) + len(f.writes("POST", "/calendars/external/events")); n != 0 {
		t.Fatal("wrote to Google:", n)
	}
	// The organizer takes the org account off the guest list: the row goes.
	f.edit("primary", gid, func(g *orgcal.Event) { g.Attendees = g.Attendees[:1] })
	e.syncOrg(6 * time.Minute)
	if e.scalar(`SELECT deleted_at IS NOT NULL FROM org_cal_events WHERE id=?`, id).(int64) != 1 {
		t.Fatal("still listed after the org account was removed")
	}
}

func TestOrgInboundCancelledAndOwnEvents(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	gid := f.invite("partner@acme.com")
	own := f.invite("org@example.org")
	f.edit("primary", own, func(g *orgcal.Event) { g.Organizer.Self = true })
	e.syncOrg(0)
	if e.scalar(`SELECT count(*) FROM org_cal_events WHERE inbound_google_id=?`, own).(int64) != 0 {
		t.Fatal("the org's own event was imported")
	}
	id := e.inboundRow(gid)
	f.edit("primary", gid, func(g *orgcal.Event) { g.Status = "cancelled" })
	e.syncOrg(6 * time.Minute)
	if e.scalar(`SELECT deleted_at IS NOT NULL FROM org_cal_events WHERE id=?`, id).(int64) != 1 {
		t.Fatal("cancellation not applied")
	}
}

func TestOrgInboundOnlyFilingAndAddingPeople(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	gid := f.invite("partner@acme.com", "bob@gmail.com")
	e.syncOrg(0)
	id := e.inboundRow(gid)
	path := "/api/orgcal/events/" + id
	// Filing it under Internal is local: Google is not touched.
	f.clear()
	r := e.mustOK(e.do("PATCH", path, map[string]any{"calendarKey": "internal"}, e.officer()))
	e.srv.WaitBackground()
	if r.str("event", "calendarKey") != "internal" || len(f.writes("PATCH", "")) != 0 || len(f.writes("POST", "/move")) != 0 {
		t.Fatal("reclassify:", string(r.Raw))
	}
	expectStatus(t, "title", e.do("PATCH", path, map[string]any{"title": "Mine now"}, e.officer()), 403)
	expectStatus(t, "locked calendar", e.do("PATCH", path, map[string]any{"calendarKey": "events"}, e.officer()), 403)
	expectStatus(t, "delete", e.do("DELETE", path, nil, e.officer()), 403)
	// Adding an officer adds them to the organizer's event, emailing them.
	list := []any{map[string]any{"kind": "email", "ref": "partner@acme.com"}, map[string]any{"kind": "email", "ref": "bob@gmail.com"}}
	expectStatus(t, "removing the organizer's guest", e.do("PATCH", path, map[string]any{"invitees": list[:1]}, e.officer()), 400)
	e.mustOK(e.do("PATCH", path, map[string]any{"invitees": append(list, map[string]any{"kind": "user", "ref": "user-priya"})}, e.officer()))
	e.srv.WaitBackground()
	w := lastWrite(t, f, "PATCH", "/calendars/primary/events/"+gid)
	if w.Query != "sendUpdates=all" || w.IfMatch == "" || len(w.Body) != 1 {
		t.Fatal("guest add:", w)
	}
	g, _ := f.event("primary", gid)
	if len(g.Attendees) != 4 || g.Attendees[3].Email != "priya@example.org" || g.Summary != "Partner sync" {
		t.Fatal("attendees:", g.Attendees, g.Summary)
	}
	// After a pull Priya stays, as an officer.
	e.syncOrg(6 * time.Minute)
	if n := e.scalar(`SELECT count(*) FROM org_cal_invitees WHERE event_id=? AND kind='user' AND ref='user-priya'`, id).(int64); n != 1 {
		t.Fatal("added officer lost on pull")
	}
}

func TestOrgInboundOrganizerRefusesGuests(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	gid := f.invite("partner@acme.com")
	e.syncOrg(0)
	id := e.inboundRow(gid)
	f.mu.Lock()
	f.failWith, f.failWithReason = 403, "forbiddenForNonOrganizer"
	f.mu.Unlock()
	add := map[string]any{"invitees": []any{map[string]any{"kind": "email", "ref": "partner@acme.com"}, map[string]any{"kind": "user", "ref": "user-priya"}}}
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, add, e.officer()))
	e.srv.WaitBackground()
	if e.scalar(`SELECT guests_can_invite FROM org_cal_events WHERE id=?`, id).(int64) != 0 {
		t.Fatal("refusal not recorded")
	}
	if n := e.scalar(`SELECT count(*) FROM org_cal_invitees WHERE event_id=? AND kind='user'`, id).(int64); n != 0 {
		t.Fatal("the refused guest stays listed")
	}
	if n := e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id).(int64); n != 0 {
		t.Fatal("the refused add retries")
	}
	expectStatus(t, "add again", e.do("PATCH", "/api/orgcal/events/"+id, add, e.officer()), 409)
}

func TestOrgInboundWatchesTheOrgCalendarToo(t *testing.T) {
	t.Parallel()
	e, f := pushEnv(t)
	id, w := e.channel(f, "inbox")
	if w.Cal != "primary" {
		t.Fatal("no channel on the org account's calendar", w)
	}
	gid := f.invite("partner@acme.com")
	f.clear()
	e.hook("POST", msg(id, w, "exists"))
	if len(f.writes("GET", "/calendars/primary/events")) != 1 || e.inboundRow(gid) == "" {
		t.Fatal("push did not import the invitation")
	}
}

// Google's usage limits also answer 403: the added officer waits for the retry.
func TestOrgInboundUsageLimitKeepsTheAddedGuest(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"quotaExceeded", "rateLimitExceeded", "userRateLimitExceeded"} {
		t.Run(reason, func(t *testing.T) {
			e, f := orgGoogleEnv(t)
			gid := f.invite("partner@acme.com")
			e.syncOrg(0)
			id := e.inboundRow(gid)
			f.mu.Lock()
			f.failWith, f.failWithReason = 403, reason
			f.mu.Unlock()
			e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{map[string]any{"kind": "email", "ref": "partner@acme.com"}, map[string]any{"kind": "user", "ref": "user-priya"}}}, e.officer()))
			e.srv.WaitBackground()
			if e.scalar(`SELECT guests_can_invite FROM org_cal_events WHERE id=?`, id) != int64(1) || e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id) != int64(1) {
				t.Fatal("a usage limit was taken for the organizer's refusal")
			}
			e.syncOrg(2 * time.Hour)
			if g, _ := f.event("primary", gid); len(g.Attendees) != 3 || g.Attendees[2].Email != "priya@example.org" {
				t.Fatal("not sent on the retry:", g.Attendees)
			}
		})
	}
}

// Officers invited at another of their addresses, or who use a CSEED calendar, see the answer
// Google has for them; the address the organizer used is not shown.
func TestOrgInboundAnswersFollowTheOfficer(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	e.exec(`UPDATE users SET school_email='priya@uw.edu' WHERE id='user-priya'`)
	alternate := f.invite("partner@acme.com", "priya@uw.edu")
	account := f.invite("partner@acme.com", "priya@example.org")
	f.rsvp("primary", alternate, "priya@uw.edu", "accepted")
	f.rsvp("primary", account, "priya@example.org", "tentative")
	check := func(when string) {
		t.Helper()
		r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01&cal=external", e.as("user-priya")))
		want := map[string]string{e.inboundRow(alternate): "accepted", e.inboundRow(account): "tentative"}
		for i := range r.list("events") {
			if id := r.str("events", i, "id"); r.str("events", i, "myStatus") != want[id] {
				t.Errorf("%s: %s is %v, want %s", when, id, r.at("events", i, "myStatus"), want[id])
			}
		}
		if len(r.list("events")) != 2 || strings.Contains(string(r.Raw), "uw.edu") || strings.Contains(string(r.Raw), "officer-calendar.invalid") {
			t.Error(when, string(r.Raw))
		}
	}
	e.syncOrg(0)
	check("email invites")
	calendarOfficer(t, e)
	check("CSEED calendar")
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "invites", "calendarEmail": "p.cal@example.org"}, e.as("user-priya")))
	check("another calendar email")
	// Filing it keeps the answers, in the reply too.
	r := e.mustOK(e.do("PATCH", "/api/orgcal/events/"+e.inboundRow(alternate), map[string]any{"calendarKey": "internal"}, e.as("user-priya")))
	if r.str("event", "myStatus") != "accepted" {
		t.Error("after filing:", string(r.Raw))
	}
	// Only Google's answers are stored.
	if got := e.scalar(`SELECT attendee_status FROM org_cal_events WHERE id=?`, e.inboundRow(alternate)).(string); strings.Contains(got, "p.cal@example.org") {
		t.Error("stored", got)
	}
}

// Adding a person sends that person only: officers the organizer already invited, at any of
// their addresses, are not added again, nor is a guest the organizer removed since.
func TestOrgInboundAddSendsOnlyTheNewPerson(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	e.exec(`UPDATE users SET school_email='priya@uw.edu' WHERE id='user-priya'`)
	gid := f.invite("partner@acme.com", "priya@uw.edu", "bob@gmail.com")
	e.syncOrg(0)
	id := e.inboundRow(gid)
	f.edit("primary", gid, func(g *orgcal.Event) { g.Attendees = g.Attendees[:3] }) // Bob, not pulled yet
	f.clear()
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{
		map[string]any{"kind": "email", "ref": "partner@acme.com"}, map[string]any{"kind": "email", "ref": "bob@gmail.com"}, map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "user", "ref": "user-director"}}}, e.officer()))
	e.srv.WaitBackground()
	emails := []string{}
	for _, a := range lastWrite(t, f, "PATCH", "/calendars/primary/events/"+gid).Body["attendees"].([]any) {
		emails = append(emails, a.(map[string]any)["email"].(string))
	}
	want := "partner@acme.com,org@example.org,priya@uw.edu," + userEmail(t, e, "user-director")
	if got := strings.Join(emails, ","); got != want {
		t.Fatalf("sent %s, want %s", got, want)
	}
}

// Adding everyone skips the officers already invited, and writes nothing when nobody is new.
func TestOrgInboundAddTeamSkipsInvitedOfficers(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	e.exec(`UPDATE users SET personal_email='priya.home@gmail.com' WHERE id='user-priya'`)
	e.exec(`UPDATE users SET active=0 WHERE id NOT IN ('user-priya','user-leadership')`)
	gid := f.invite("partner@acme.com", "Priya.Home@gmail.com", userEmail(t, e, "user-leadership"))
	e.syncOrg(0)
	f.clear()
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+e.inboundRow(gid), map[string]any{"invitees": []any{
		map[string]any{"kind": "email", "ref": "partner@acme.com"}, map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "user", "ref": "user-leadership"}, map[string]any{"kind": "all", "ref": ""}}}, e.officer()))
	e.srv.WaitBackground()
	if w := f.writes("PATCH", "/calendars/primary/events/"); len(w) != 0 {
		t.Fatal("wrote to the organizer's event:", w)
	}
}

// A guest the organizer removed isn't invited again by a guest add that waited meanwhile.
func TestOrgInboundWaitingAddLeavesRemovedGuestsOut(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	gid := f.invite("partner@acme.com", "bob@gmail.com")
	e.syncOrg(0)
	id := e.inboundRow(gid)
	f.mu.Lock()
	f.failWith, f.failWithReason = 503, "backendError"
	f.mu.Unlock()
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{map[string]any{"kind": "email", "ref": "partner@acme.com"}, map[string]any{"kind": "email", "ref": "bob@gmail.com"}, map[string]any{"kind": "user", "ref": "user-priya"}}}, e.officer()))
	e.srv.WaitBackground()
	f.edit("primary", gid, func(g *orgcal.Event) { g.Attendees = g.Attendees[:2] })
	e.syncOrg(2 * time.Hour)
	if !f.invited("primary", gid, "priya@example.org") || f.invited("primary", gid, "bob@gmail.com") {
		g, _ := f.event("primary", gid)
		t.Fatal("guests after the retry:", g.Attendees)
	}
	if e.scalar(`SELECT count(*) FROM org_cal_invitees WHERE event_id=? AND ref='bob@gmail.com'`, id) != int64(0) {
		t.Fatal("the dashboard still lists the removed guest")
	}
}

// An invitation missing from a full reload is gone, also while a guest add waits for it.
func TestOrgInboundFullReloadRemovesAWaitingInvitation(t *testing.T) {
	t.Parallel()
	e, f, _, id := waitingGuestAdd(t)
	e.exec(`UPDATE org_cal_outbox SET next_attempt_at=?`, e.clock.Add(time.Hour).UnixMilli()) // the pull comes first
	f.mu.Lock()
	f.events["primary"], f.gone = nil, true
	f.mu.Unlock()
	e.exec(`DELETE FROM org_cal_sync_state`) // the 410 is for the invitations
	e.syncOrg(6 * time.Minute)
	e.syncOrg(2 * time.Hour)
	if f.gone {
		t.Fatal("no full reload")
	}
	if e.scalar(`SELECT deleted_at IS NOT NULL FROM org_cal_events WHERE id=?`, id) != int64(1) || e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id) != int64(0) {
		t.Fatal("the invitation or its guest add is still there")
	}
}

// Adding people emails them, so a token or an agent has to ask for that with sendInvites.
func TestOrgInboundAgentsAddPeopleOnlyWithSendInvites(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	gid := f.invite("partner@acme.com")
	e.syncOrg(0)
	id := e.inboundRow(gid)
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "calendar", "scopes": []string{"calendar:write"}}, e.director())).str("plaintext")
	_, agent := connectAgent(t, e, "user-priya", "Claude Code")
	list := []any{map[string]any{"kind": "email", "ref": "partner@acme.com"}}
	for _, c := range []struct {
		name, user string
		patch      func(body map[string]any) bool
	}{
		{"token", "user-priya", func(body map[string]any) bool {
			return e.do("PATCH", "/api/orgcal/events/"+id, body, bearer(token)).Status == 200
		}},
		{"agent", "user-director", func(body map[string]any) bool {
			_, isError := toolCall(e, agent.str("access_token"), "orgcal_update", map[string]any{"id": id, "body": body})
			return !isError
		}},
	} {
		f.clear()
		// The same address in other letters is nobody new, and must not hide someone who is.
		if !c.patch(map[string]any{"invitees": append(list, map[string]any{"kind": "email", "ref": "Partner@acme.com"})}) {
			t.Errorf("%s: a listed address counted as new", c.name)
		}
		list = append(list, map[string]any{"kind": "user", "ref": c.user})
		for _, body := range []map[string]any{{"invitees": list}, {"invitees": list, "sendInvites": false}} {
			if c.patch(body) {
				t.Errorf("%s: added people with %v", c.name, body)
			}
		}
		e.srv.WaitBackground()
		if n := len(f.writes("PATCH", "/calendars/primary")); n != 0 {
			t.Errorf("%s: emailed the guests without sendInvites", c.name)
		}
		if !c.patch(map[string]any{"calendarKey": "internal"}) || !c.patch(map[string]any{"invitees": list, "sendInvites": true}) {
			t.Fatalf("%s: filing it, or adding people with sendInvites, was refused", c.name)
		}
		e.srv.WaitBackground()
		if !f.invited("primary", gid, userEmail(t, e, c.user)) {
			t.Errorf("%s: %s was not added", c.name, c.user)
		}
	}
	if e.scalar(`SELECT send_invites FROM org_cal_events WHERE id=?`, id) != int64(0) {
		t.Error("sendInvites was stored on the invitation")
	}
	if e.scalar(`SELECT last_used_at FROM service_tokens WHERE name='calendar'`) == nil {
		t.Error("the token's last use was not recorded")
	}
}
