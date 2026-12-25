package api

import (
	"strings"
	"testing"
	"time"
)

// Q-1: club Events and Weekly Programs reach people as Google invitations. New Events invite
// every officer; Programs invite nobody until teams are picked; drafts and tentative Events
// invite nobody.

func (e *testEnv) activeOfficerEmails() int {
	e.t.Helper()
	return int(e.scalar(`SELECT count(*) FROM users WHERE active=1 AND coalesce(calendar_email,email) LIKE '%@%'`).(int64))
}

func TestOrgAudienceEventsInviteEveryOfficerOncePublished(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := e.newEvent("Demo night")
	e.srv.WaitBackground()
	gid := e.orgGoogleID("event-" + id)
	g, _ := f.event("events", gid)
	if g.Summary != "[Events] [Draft] Demo night" || len(g.Attendees) != 0 {
		t.Fatalf("a draft invites nobody: %q %d", g.Summary, len(g.Attendees))
	}
	f.clear()
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"status": "published"}, e.officer()))
	e.srv.WaitBackground()
	w := lastWrite(t, f, "PATCH", gid)
	if w.Query != "sendUpdates=all" {
		t.Fatal("publishing must send the invitations:", w.Query)
	}
	g, _ = f.event("events", gid)
	if g.Summary != "[Events] Demo night" || len(g.Attendees) != e.activeOfficerEmails() {
		t.Fatalf("published: %q, %d guests, want %d", g.Summary, len(g.Attendees), e.activeOfficerEmails())
	}
	if !strings.Contains(g.Description, "No reply (") {
		t.Fatal("no guest list", g.Description)
	}
	// Editing the Event elsewhere keeps its audience.
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"location": "Hall B"}, e.officer()))
	e.srv.WaitBackground()
	r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01&cal=events", e.officer()))
	for i := range r.list("events") {
		if r.str("events", i, "id") == "event-"+id && (r.str("events", i, "invitees", 0, "kind") != "all" || r.at("events", i, "sendInvites") != true) {
			t.Fatal("audience lost:", string(r.Raw))
		}
	}
}

func TestOrgAudienceLockedRowsAcceptOnlyInvitees(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := e.newEvent("Workshop")
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"status": "published"}, e.officer()))
	e.srv.WaitBackground()
	expectStatus(t, "title on a locked row", e.do("PATCH", "/api/orgcal/events/event-"+id, map[string]any{"title": "Renamed"}, e.officer()), 403)
	f.clear()
	r := e.mustOK(e.do("PATCH", "/api/orgcal/events/event-"+id, map[string]any{"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}}, e.officer()))
	if r.str("event", "title") != "Workshop" {
		t.Fatal(string(r.Raw))
	}
	e.srv.WaitBackground()
	g, _ := f.event("events", e.orgGoogleID("event-"+id))
	if len(g.Attendees) != 1 || g.Attendees[0].Email != "priya@example.org" {
		t.Fatal("audience change not pushed", g.Attendees)
	}
	if q := lastWrite(t, f, "PATCH", "/calendars/events/").Query; q != "sendUpdates=all" {
		t.Fatal("removed guests must hear about it:", q)
	}
	expectStatus(t, "all with a ref", e.do("PATCH", "/api/orgcal/events/event-"+id, map[string]any{"invitees": []any{map[string]any{"kind": "all", "ref": "x"}}}, e.officer()), 400)
}

func TestOrgAudienceProgramsStartEmptyAndTakeTeams(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	who := e.officer()
	r := e.mustOK(e.post("/api/programs", map[string]any{"trackId": "buildspace", "name": "Lab", "weekday": 2, "startTime": "10:00", "durationMin": 60, "startsOn": "2026-11-01", "endsOn": "2026-11-30"}, who))
	pid := "program-" + r.str("program", "id")
	e.srv.WaitBackground()
	g, _ := f.event("programs", e.orgGoogleID(pid))
	if len(g.Attendees) != 0 || g.Summary != "[Programs] Lab" {
		t.Fatal("a new program invites nobody", g.Summary, g.Attendees)
	}
	team := e.scalar(`SELECT subteam_id FROM officer_subteams WHERE user_id='user-priya' LIMIT 1`).(string)
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+pid, map[string]any{"invitees": []any{map[string]any{"kind": "subteam", "ref": team}}}, who))
	e.srv.WaitBackground()
	g, _ = f.event("programs", e.orgGoogleID(pid))
	found := false
	for _, a := range g.Attendees {
		found = found || a.Email == "priya@example.org"
	}
	if !found {
		t.Fatal("team not invited", g.Attendees)
	}
	// Editing the program keeps the team.
	e.mustOK(e.do("PATCH", "/api/programs/"+r.str("program", "id"), map[string]any{"location": "Lab 2"}, who))
	e.srv.WaitBackground()
	if n := e.scalar(`SELECT count(*) FROM org_cal_invitees WHERE event_id=?`, pid).(int64); n != 1 {
		t.Fatal("program edit dropped its audience")
	}
}

func TestOrgAudienceLockedRSVPDoesNotRepushButEditsRevert(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := e.newEvent("Social")
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"status": "published"}, e.officer()))
	e.srv.WaitBackground()
	gid := e.orgGoogleID("event-" + id)
	f.rsvp("events", gid, "priya@example.org", "accepted")
	f.clear()
	e.syncOrg(6 * time.Minute)
	if n := len(f.writes("PATCH", gid)); n != 0 {
		t.Fatal("an answer re-pushed the Event at once", n)
	}
	e.syncOrg(3 * time.Minute)
	w := lastWrite(t, f, "PATCH", gid)
	g, _ := f.event("events", gid)
	if w.Query != "sendUpdates=none" || !strings.Contains(g.Description, "Going (1): Priya Shah") {
		t.Fatal("guest list refresh:", w.Query, g.Description)
	}
	// Someone renames the Event in Google: the dashboard puts it back.
	f.mu.Lock()
	i := f.find("events", gid)
	f.events["events"][i].Summary = "Renamed in Google"
	f.events["events"][i].ETag = f.nextETag()
	f.mu.Unlock()
	e.syncOrg(6 * time.Minute)
	g, _ = f.event("events", gid)
	if g.Summary != "[Events] Social" {
		t.Fatal("drift not reverted:", g.Summary)
	}
	for _, a := range g.Attendees {
		if a.Email == "priya@example.org" && a.ResponseStatus != "accepted" {
			t.Fatal("revert lost the answer")
		}
	}
}

func TestOrgAudienceCancelledEventTellsGuests(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := e.newEvent("Cancelled social")
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"status": "published"}, e.officer()))
	e.srv.WaitBackground()
	gid := e.orgGoogleID("event-" + id)
	f.clear()
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"status": "cancelled"}, e.officer()))
	e.srv.WaitBackground()
	if d := lastWrite(t, f, "DELETE", gid); d.Query != "sendUpdates=all" {
		t.Fatal("cancellation not sent:", d.Query)
	}
}

// Changing who a published Event invites emails them, so a token or an agent has to choose that itself.
func TestOrgAudienceAgentsChangeLockedGuestsOnlyWithSendInvites(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := "event-" + e.newEvent("Workshop")
	e.mustOK(e.do("PATCH", "/api/events/"+strings.TrimPrefix(id, "event-"), map[string]any{"status": "published"}, e.officer()))
	e.srv.WaitBackground()
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "calendar", "scopes": []string{"calendar:write"}}, e.director())).str("plaintext")
	_, agent := connectAgent(t, e, "user-priya", "Claude Code")
	guest := func(ref string) []any { return []any{map[string]any{"kind": "email", "ref": ref}} }
	for name, patch := range map[string]func(body map[string]any) bool{
		"token": func(body map[string]any) bool {
			return e.do("PATCH", "/api/orgcal/events/"+id, body, bearer(token)).Status == 200
		},
		"agent": func(body map[string]any) bool {
			_, isError := toolCall(e, agent.str("access_token"), "orgcal_update", map[string]any{"id": id, "body": body})
			return !isError
		},
	} {
		person := map[string]any{"invitees": guest(name + "-first@example.org"), "sendInvites": true}
		e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, person, e.officer()))
		e.srv.WaitBackground()
		f.clear()
		if patch(map[string]any{"invitees": guest(name + "-second@example.org")}) || patch(map[string]any{"invitees": guest(name + "-second@example.org"), "sendInvites": nil}) {
			t.Errorf("%s: changed the guests without sendInvites", name)
		}
		e.srv.WaitBackground()
		if n := len(f.writes("PATCH", "/calendars/events/")); n != 0 || e.scalar(`SELECT send_invites FROM org_cal_events WHERE id=?`, id) != int64(1) {
			t.Errorf("%s: a refused change was sent, or turned the emails off", name)
		}
		for send, query := range map[bool]string{true: "sendUpdates=all", false: "sendUpdates=none"} {
			f.clear()
			if !patch(map[string]any{"invitees": guest(name + "-" + query + "@example.org"), "sendInvites": send}) {
				t.Fatalf("%s: refused with sendInvites:%v", name, send)
			}
			e.srv.WaitBackground()
			if w := lastWrite(t, f, "PATCH", "/calendars/events/"); w.Query != query {
				t.Errorf("%s: sendInvites:%v sent %s", name, send, w.Query)
			}
		}
	}
}

// The audit entry keeps the old guests and reminders when one is swapped for another.
func TestOrgAuditKeepsTheGuestsBeforeASwap(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Swap", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "email", "ref": "old@example.org"}}, "reminders": []any{map[string]any{"method": "popup", "minutes": 10}}})
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{map[string]any{"kind": "email", "ref": "new@example.org"}}, "reminders": []any{map[string]any{"method": "email", "minutes": 60}}}, e.officer()))
	const entry = ` FROM audit_log WHERE entity_id=? AND action='orgcal.saved' ORDER BY rowid DESC LIMIT 1`
	for column, want := range map[string]string{"before_json": "old@example.org popup 10", "after_json": "new@example.org email 60"} {
		got := e.scalar(`SELECT json_extract(`+column+`,'$.invitees[0].ref')||' '||json_extract(`+column+`,'$.reminders[0].method')||' '||json_extract(`+column+`,'$.reminders[0].minutes')`+entry, id)
		if got != want {
			t.Errorf("%s: %v, want %s", column, got, want)
		}
	}
}

func (e *testEnv) newEvent(name string) string {
	e.t.Helper()
	return e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": name, "startsAt": "2026-11-20T18:00:00-08:00", "location": "Room 101"}, e.officer())).str("event", "id")
}
