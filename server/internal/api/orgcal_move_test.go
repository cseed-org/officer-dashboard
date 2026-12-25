package api

import (
	"testing"
	"time"
)

// Meetings move between Internal and External, in the dashboard and in Google (events.move),
// and the list says who is invited, how they answered and whether it is the caller's.

func TestOrgMoveBetweenCalendars(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Plan", "startsAt": "2026-11-24T10:00:00-08:00", "endsAt": "2026-11-24T11:00:00-08:00", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	gid := e.orgGoogleID(id)
	f.clear()
	r := e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"calendarKey": "external"}, e.officer()))
	if r.str("event", "calendarKey") != "external" {
		t.Fatal(string(r.Raw))
	}
	e.srv.WaitBackground()
	mv := lastWrite(t, f, "POST", "/calendars/internal/events/"+gid+"/move")
	if mv.Query != "destination=external&sendUpdates=none" && mv.Query != "sendUpdates=none&destination=external" {
		t.Fatal("move:", mv.Query)
	}
	if p := lastWrite(t, f, "PATCH", "/calendars/external/events/"+gid); p.Query != "sendUpdates=none" {
		t.Fatal("a move alone emails nobody:", p.Query)
	}
	g, ok := f.event("external", gid)
	if !ok || g.Summary != "[CSEED] Plan" {
		t.Fatal("not on External:", g.Summary)
	}
	if got := e.scalar(`SELECT google_calendar_key FROM org_cal_events WHERE id=?`, id).(string); got != "external" {
		t.Fatal("google key", got)
	}
	// Google leaves a cancelled stub on Internal: the pull must not delete the meeting.
	f.mu.Lock()
	stub := g
	stub.Status, stub.ETag = "cancelled", f.nextETag()
	f.events["internal"] = append(f.events["internal"], stub)
	f.mu.Unlock()
	e.syncOrg(6 * time.Minute)
	if e.scalar(`SELECT deleted_at IS NULL FROM org_cal_events WHERE id=?`, id).(int64) != 1 {
		t.Fatal("the stub deleted the meeting")
	}
	// Moving back with a new time emails the guests about the time.
	f.clear()
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"calendarKey": "internal", "startsAt": "2026-11-24T12:00:00-08:00", "endsAt": "2026-11-24T13:00:00-08:00"}, e.officer()))
	e.srv.WaitBackground()
	if p := lastWrite(t, f, "PATCH", "/calendars/internal/events/"+gid); p.Query != "sendUpdates=all" {
		t.Fatal("time change after a move:", p.Query)
	}
	expectStatus(t, "to a locked calendar", e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"calendarKey": "events"}, e.officer()), 403)
}

func TestOrgMoveRecoversALostAnswer(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Plan", "startsAt": "2026-11-24T10:00:00-08:00", "endsAt": "2026-11-24T11:00:00-08:00"})
	gid := e.orgGoogleID(id)
	// The move happened at Google but its answer never arrived: the event is already on
	// External, and the source answers 404.
	f.mu.Lock()
	i := f.find("internal", gid)
	ev := f.events["internal"][i]
	f.events["internal"] = append(f.events["internal"][:i], f.events["internal"][i+1:]...)
	f.events["external"] = append(f.events["external"], ev)
	f.mu.Unlock()
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"calendarKey": "external"}, e.officer()))
	e.srv.WaitBackground()
	if n := len(f.writes("POST", "/calendars/external/events")); n != 0 {
		t.Fatal("inserted a duplicate", n)
	}
	if e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id).(int64) != 0 {
		t.Fatal("the move is still pending")
	}
}

func TestOrgListAttendeesAndMine(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	mine := e.meeting(map[string]any{"calendarKey": "internal", "title": "With Priya", "startsAt": "2026-11-24T10:00:00-08:00", "endsAt": "2026-11-24T11:00:00-08:00", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "guest@example.org"}}})
	e.meeting(map[string]any{"calendarKey": "internal", "title": "Without", "startsAt": "2026-11-25T10:00:00-08:00", "endsAt": "2026-11-25T11:00:00-08:00", "invitees": []any{map[string]any{"kind": "email", "ref": "guest@example.org"}}})
	f.rsvp("internal", e.orgGoogleID(mine), "priya@example.org", "accepted")
	e.syncOrg(6 * time.Minute)
	r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-23&to=2026-11-27&cal=internal&mine=1", e.officer()))
	if n := len(r.list("events")); n != 1 || r.str("events", 0, "id") != mine {
		t.Fatal("mine:", string(r.Raw))
	}
	if r.str("events", 0, "myStatus") != "accepted" || len(r.list("events", 0, "attendees")) != 2 {
		t.Fatal(string(r.Raw))
	}
	a := r.at("events", 0, "attendees", 1).(map[string]any)
	if a["email"] != "priya@example.org" || a["userId"] != "user-priya" || a["name"] != "Priya Shah" || a["status"] != "accepted" {
		t.Fatal("attendee:", a)
	}
	all := e.mustOK(e.get("/api/orgcal/events?from=2026-11-23&to=2026-11-27&cal=internal", e.officer()))
	if len(all.list("events")) != 2 || all.at("events", 1, "myStatus") != nil {
		t.Fatal(string(all.Raw))
	}
}
