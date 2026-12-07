package api

import (
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
)

// calendarOfficer switches Priya to CSEED calendar mode and returns her calendar id.
func calendarOfficer(t *testing.T, e *testEnv) string {
	t.Helper()
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, e.as("user-priya")))
	return e.personalCalendar("user-priya")
}

func TestCalendarCopyLifecycle(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	id := e.meeting(map[string]any{"calendarKey": "external", "title": "Sponsor call", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true, "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	c := e.onlyCopy(f, cal)
	if c.Summary != "[CSEED] Sponsor call" || !strings.Contains(c.Description, "No reply (1): Priya Shah") || c.Start.DateTime == "" {
		t.Fatal(c.Summary, c.Description, c.Start)
	}
	imports := f.writes("POST", "/events/import")
	if len(imports) != 1 || imports[0].Body["iCalUID"] == "" || !strings.HasPrefix(imports[0].Path, "/calendars/"+cal+"/") {
		t.Fatal(imports)
	}
	// Nothing changed: no writes on later passes.
	f.clear()
	e.syncOrg(6 * time.Minute)
	if n := len(f.writes("POST", "/events/import")); n != 0 {
		t.Fatal("rewrote an unchanged copy", n)
	}
	// An edit updates the same copy.
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"title": "Sponsor call v2"}, e.officer()))
	e.syncOrg(time.Minute)
	if c = e.onlyCopy(f, cal); c.Summary != "[CSEED] Sponsor call v2" {
		t.Fatal(c.Summary)
	}
	// Uninvited: the copy goes.
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{map[string]any{"kind": "email", "ref": "guest@example.org"}}}, e.officer()))
	e.syncOrg(time.Minute)
	if n := len(e.copies(f, cal)); n != 0 {
		t.Fatal("copy kept after uninvite", n)
	}
	// Re-invited, then deleted: the copy goes with the event.
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}}, e.officer()))
	e.syncOrg(time.Minute)
	e.onlyCopy(f, cal)
	e.mustOK(e.do("DELETE", "/api/orgcal/events/"+id, nil, e.officer()))
	e.syncOrg(time.Minute)
	if n := len(e.copies(f, cal)); n != 0 || e.scalar(`SELECT count(*) FROM org_cal_copies`) != int64(0) {
		t.Fatal("copy kept after delete", n)
	}
	for _, w := range f.writes("DELETE", "/calendars/"+cal+"/events/") {
		if w.Query != "sendUpdates=none" {
			t.Fatal(w.Query)
		}
	}
}

func TestCalendarCopyMirrorsGuestAnswers(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true, "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "guest@example.org"}}})
	gid := e.orgGoogleID(id)
	f.rsvp("internal", gid, "guest@example.org", "accepted")
	e.syncOrg(6 * time.Minute)
	c := e.onlyCopy(f, cal)
	if len(c.Attendees) != 1 || c.Attendees[0].Email != "guest@example.org" || c.Attendees[0].ResponseStatus != "accepted" || !strings.Contains(c.Description, "Going (1): guest@example.org") {
		t.Fatal(c.Attendees, c.Description)
	}
	f.rsvp("internal", gid, "guest@example.org", "declined")
	e.syncOrg(6 * time.Minute)
	if c = e.onlyCopy(f, cal); c.Attendees[0].ResponseStatus != "declined" {
		t.Fatal(c.Attendees)
	}
}

func TestCalendarCopyGuestFallback(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	f.mu.Lock()
	f.refuseCopyGuests = true
	f.mu.Unlock()
	cal := calendarOfficer(t, e)
	e.meeting(map[string]any{"calendarKey": "internal", "title": "Fallback", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "guest@example.org"}}})
	c := e.onlyCopy(f, cal)
	if len(c.Attendees) != 0 || !strings.Contains(c.Description, "No reply (2): Priya Shah, guest@example.org") {
		t.Fatal(c.Attendees, c.Description)
	}
}

func TestCalendarCopyRecurringSeries(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Weekly", "startsAt": "2026-11-03T18:00:00Z", "endsAt": "2026-11-03T19:00:00Z", "rrule": "RRULE:FREQ=WEEKLY;COUNT=4", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	gid := e.orgGoogleID(id)
	c := e.onlyCopy(f, cal)
	if len(c.Recurrence) != 1 || c.Recurrence[0] != "RRULE:FREQ=WEEKLY;COUNT=4" {
		t.Fatal(c.Recurrence)
	}
	// Someone moves one occurrence and cancels another in Google.
	moved := orgcal.Time{DateTime: "2026-11-10T18:00:00Z"}
	gone := orgcal.Time{DateTime: "2026-11-17T18:00:00Z"}
	f.mu.Lock()
	f.events["internal"] = append(f.events["internal"],
		orgcal.Event{ID: gid + "_20261110T180000Z", RecurringEventID: gid, OriginalStartTime: &moved, Status: "confirmed", Summary: "[Internal] Weekly", Start: orgcal.Time{DateTime: "2026-11-11T18:00:00Z"}, End: orgcal.Time{DateTime: "2026-11-11T19:00:00Z"}, Location: "Room 2"},
		orgcal.Event{ID: gid + "_20261117T180000Z", RecurringEventID: gid, OriginalStartTime: &gone, Status: "cancelled"})
	f.mu.Unlock()
	e.syncOrg(6 * time.Minute)
	var series, single *orgcal.Event
	for _, v := range e.copies(f, cal) {
		v := v
		if len(v.Recurrence) > 0 {
			series = &v
		} else {
			single = &v
		}
	}
	if series == nil || single == nil {
		t.Fatal("want a series copy and a moved occurrence copy")
	}
	rec := strings.Join(series.Recurrence, "\n")
	if !strings.Contains(rec, "EXDATE;TZID=America/Los_Angeles:20261110T100000") || !strings.Contains(rec, "EXDATE;TZID=America/Los_Angeles:20261117T100000") {
		t.Fatal(rec)
	}
	if single.Start.DateTime != "2026-11-11T18:00:00Z" || single.Location != "Room 2" {
		t.Fatal(single.Start, single.Location)
	}
}

func TestCalendarCopyProgramMovedSession(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	who := e.officer()
	id := e.mustOK(e.post("/api/programs", map[string]any{"trackId": "buildspace", "name": "Program", "weekday": 2, "startTime": "10:00", "durationMin": 60, "startsOn": "2026-11-01", "endsOn": "2026-11-30"}, who)).str("program", "id")
	e.srv.WaitBackground()
	e.mustOK(e.do("PATCH", "/api/orgcal/events/program-"+id, map[string]any{"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}}, who))
	e.mustOK(e.post("/api/programs/"+id+"/exceptions", map[string]any{"onDate": "2026-11-03", "kind": "move", "newStartsAt": "2026-11-04T18:00:00Z", "newEndsAt": "2026-11-04T19:00:00Z", "newLocation": "New room"}, who))
	e.syncOrg(time.Minute)
	var moved bool
	for _, v := range e.copies(f, cal) {
		if len(v.Recurrence) > 0 && !strings.Contains(strings.Join(v.Recurrence, "\n"), "EXDATE;TZID=America/Los_Angeles:20261103T100000") {
			t.Fatal("series copy still has the moved session", v.Recurrence)
		}
		moved = moved || (v.Start.DateTime == "2026-11-04T18:00:00Z" && v.Location == "New room")
	}
	if !moved {
		t.Fatal("no copy of the moved session")
	}
}

func TestCalendarCopyQuota(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	defer func(n int) { copyWritesPerPass = n }(copyWritesPerPass)
	copyWritesPerPass = 2
	e.srv.orgRunMu.Lock()
	e.srv.orgQuotaUntil = e.clock.Add(time.Hour)
	e.srv.orgRunMu.Unlock()
	for _, title := range []string{"One", "Two", "Three"} {
		e.meeting(map[string]any{"calendarKey": "internal", "title": title, "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	}
	if n := len(e.copies(f, cal)); n != 0 {
		t.Fatal("wrote copies during a quota holdback", n)
	}
	e.syncOrg(2 * time.Hour) // holdback over; two writes per pass
	if n := len(e.copies(f, cal)); n != 2 {
		t.Fatal("per-pass cap", n)
	}
	f.mu.Lock()
	f.failWith, f.failWithReason = 403, "quotaExceeded"
	f.mu.Unlock()
	f.clear()
	if err := e.srv.syncOrgCalendar(t.Context()); err == nil {
		t.Fatal("quota error not reported")
	}
	if !e.srv.orgQuotaHeld() {
		t.Fatal("quotaExceeded did not start a holdback")
	}
	e.syncOrg(2 * time.Hour)
	if n := len(e.copies(f, cal)); n != 3 {
		t.Fatal("copies did not catch up", n)
	}
}
