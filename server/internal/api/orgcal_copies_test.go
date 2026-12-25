package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"officerdashboard/internal/calendar"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// calendarOfficer switches Priya to CSEED calendar mode and returns her calendar id.
func calendarOfficer(t *testing.T, e *testEnv) string {
	t.Helper()
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, e.as("user-priya")))
	return e.personalCalendar("user-priya")
}

func TestCalendarCopyLifecycle(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	id := e.meeting(map[string]any{"calendarKey": "external", "title": "Sponsor call", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true, "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	c := e.onlyCopy(f, cal)
	if c.Organizer == nil || c.Organizer.Email != cal {
		t.Fatalf("copy organizer = %+v, want %s", c.Organizer, cal)
	}
	if c.Summary != "[CSEED] Sponsor call" || !strings.Contains(c.Description, "No reply (1): Priya Shah") || c.Start.DateTime == "" {
		t.Fatal(c.Summary, c.Description, c.Start)
	}
	imports := f.writes("POST", "/events/import")
	if len(imports) != 1 || imports[0].Body["iCalUID"] == nil || imports[0].Body["id"] != nil || imports[0].Body["recurrence"] != nil || !strings.HasPrefix(imports[0].Path, "/calendars/"+cal+"/") || imports[0].Query != "" {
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
	for _, w := range f.writes("POST", "/events/import") {
		if w.Query != "" { // every import, updates included
			t.Fatal(w.Query)
		}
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// One copy Google refuses with guests is written without them; the others keep theirs.
func TestCalendarCopyGuestFallbackIsPerCopy(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	f.mu.Lock()
	f.refuseCopyGuest = "bad@example.org"
	f.mu.Unlock()
	cal := calendarOfficer(t, e)
	e.meeting(map[string]any{"calendarKey": "internal", "title": "Bad guest", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "bad@example.org"}}})
	e.meeting(map[string]any{"calendarKey": "internal", "title": "Good guest", "startsAt": "2026-11-25T18:00:00Z", "endsAt": "2026-11-25T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "guest@example.org"}}})
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+e.scalar(`SELECT id FROM org_cal_events WHERE title='Good guest'`).(string), map[string]any{"location": "Room 1"}, e.officer()))
	e.syncOrg(time.Minute)
	for _, c := range e.copies(f, cal) {
		switch {
		case strings.HasSuffix(c.Summary, "Bad guest") && (len(c.Attendees) != 0 || !strings.Contains(c.Description, "bad@example.org")):
			t.Fatal("bad copy", c.Attendees, c.Description)
		case strings.HasSuffix(c.Summary, "Good guest") && (len(c.Attendees) != 1 || c.Location != "Room 1"):
			t.Fatal("a bad event disabled guests on another copy", c.Attendees)
		}
	}
}

// A 400 that is not about guests fails the write (retried next pass) instead of being
// hidden by writing the copy without guests.
func TestCalendarCopyOther400Fails(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	f.mu.Lock()
	f.failImports = true
	f.mu.Unlock()
	e.meeting(map[string]any{"calendarKey": "internal", "title": "Retry", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "guest@example.org"}}})
	if n := e.scalar(`SELECT count(*) FROM org_cal_copies`); n != int64(0) || len(f.writes("POST", "/events/import")) != 2 {
		t.Fatal("a failed copy was recorded", n)
	}
	f.mu.Lock()
	f.failImports = false
	f.mu.Unlock()
	e.syncOrg(time.Minute)
	if c := e.onlyCopy(f, cal); len(c.Attendees) != 1 {
		t.Fatal("guests dropped after an unrelated 400", c.Attendees)
	}
}

func TestCalendarCopyExdateNeedsAStart(t *testing.T) {
	t.Parallel()
	start := orgcal.Time{DateTime: "2026-11-03T10:00:00-08:00", TimeZone: "America/Los_Angeles"}
	for _, key := range []string{"", "0001-01-01T00:00:00Z", "not a time", "2026-13-45"} {
		if v := copyExdate(key, start); v != "" {
			t.Fatal(key, v)
		}
	}
	if v := copyExdate("2026-11-10T18:00:00Z", start); v != "EXDATE;TZID=America/Los_Angeles:20261110T100000" {
		t.Fatal(v)
	}
}

// Offboarding keeps copies untouched while the calendar exists, then drops the rows when
// the calendar is deleted 30 days later.
func TestCalendarCopyOffboarding(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Offboard", "startsAt": "2027-02-24T18:00:00Z", "endsAt": "2027-02-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	e.onlyCopy(f, cal)
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": false}, e.as("user-leadership")))
	e.syncOrg(time.Minute)
	f.clear()
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"title": "Offboard v2"}, e.owner()))
	e.syncOrg(24 * time.Hour)
	if n := len(f.writes("POST", "/calendars/"+cal+"/events")) + len(f.writes("DELETE", "/calendars/"+cal+"/events")); n != 0 {
		t.Fatal("touched copies of an offboarded officer", n)
	}
	if c := e.onlyCopy(f, cal); c.Summary != "[Internal] Offboard" {
		t.Fatal(c.Summary)
	}
	if n := e.scalar(`SELECT count(*) FROM org_cal_copies`); n != int64(1) {
		t.Fatal("rows dropped early", n)
	}
	e.syncOrg(30 * 24 * time.Hour)
	f.mu.Lock()
	_, exists := f.personal[cal]
	f.mu.Unlock()
	if exists || e.scalar(`SELECT count(*) FROM org_cal_copies`) != int64(0) {
		t.Fatal("calendar or copy rows kept after deletion", exists)
	}
}

func TestCalendarCopyInboundAddresses(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	gid := f.invite("partner@acme.com")
	e.syncOrg(0)
	calendarOfficer(t, e)
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+e.inboundRow(gid), map[string]any{"invitees": []any{map[string]any{"kind": "email", "ref": "partner@acme.com"},
		map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "ghost@officer-calendar.invalid"}, map[string]any{"kind": "email", "ref": "guest@example.org"}}}, e.officer()))
	e.srv.WaitBackground()
	g, _ := f.event("primary", gid)
	got := []string{}
	for _, a := range g.Attendees[2:] { // after the organizer and the org account
		got = append(got, a.Email)
	}
	if strings.Join(got, ",") != "guest@example.org,priya@example.org" {
		t.Fatal(got)
	}
}

// The dashboard-only address never shows: not in the API, the org event or a copy.
func TestCalendarCopyHidesDashboardAddress(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	e.exec(`UPDATE users SET name='' WHERE id='user-priya'`)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Hidden", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	e.syncOrg(time.Minute)
	r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-24&to=2026-11-25", e.as("user-priya")))
	g, _ := f.event("internal", e.orgGoogleID(id))
	c := e.onlyCopy(f, cal)
	for where, text := range map[string]string{"api": string(r.Raw), "org event": g.Description, "copy": c.Description} {
		if strings.Contains(text, "officer-calendar.invalid") {
			t.Fatal(where, text)
		}
	}
	if r.str("events", 0, "attendees", 0, "email") != "priya@example.org" || !strings.Contains(c.Description, "No reply (1): priya@example.org") {
		t.Fatal(string(r.Raw), c.Description)
	}
}

func TestGoogleImportFields(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, field, change string }{
		{"missing UID", "iCalUID", `{"iCalUID":""}`},
		{"both identifiers", "id", `{"id":"abcde"}`},
		{"sequence out of range", "event", `{"sequence":2147483648}`},
		{"non-default event", "eventType", `{"eventType":"birthday"}`},
		{"organizer address", "organizer.email", `{"organizer":{"email":"invalid"}}`},
		{"guest address", "attendees.email", `{"attendees":[{"email":"invalid"}]}`},
		{"guest answer", "attendees.responseStatus", `{"attendees":[{"email":"guest@example.com","responseStatus":"maybe"}]}`},
		{"status", "status", `{"status":"deleted"}`},
		{"empty recurrence", "recurrence", `{"recurrence":[]}`},
		{"missing end", "end", `{"end":{}}`},
		{"local start without zone", "start", `{"start":{"dateTime":"2026-12-01T12:00:00"}}`},
		{"unknown zone", "end.timeZone", `{"end":{"dateTime":"2026-12-01T13:00:00","timeZone":"unknown"}}`},
		{"recurring start zone", "start.timeZone", `{"recurrence":["RRULE:FREQ=DAILY"]}`},
		{"recurring end zone", "end.timeZone", `{"recurrence":["RRULE:FREQ=DAILY"],"start":{"dateTime":"2026-12-01T12:00:00","timeZone":"UTC"}}`},
		{"implicit reminders", "reminders.useDefault", `{"reminders":{"overrides":[{"method":"popup","minutes":10}]}}`},
		{"default reminders", "reminders.useDefault", `{"reminders":{"useDefault":true,"overrides":[{"method":"popup","minutes":10}]}}`},
		{"bad reminder", "reminders.overrides", `{"reminders":{"useDefault":false,"overrides":[{"method":"sms","minutes":10}]}}`},
		{"too early reminder", "reminders.overrides", `{"reminders":{"useDefault":false,"overrides":[{"method":"popup","minutes":40321}]}}`},
		{"valid import", "", `{"sequence":1,"organizer":{"email":"org@example.com"},"reminders":{"useDefault":false,"overrides":[{"method":"popup","minutes":10}]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := map[string]any{"iCalUID": "copy@example.com", "start": map[string]any{"dateTime": "2026-12-01T12:00:00Z"}, "end": map[string]any{"dateTime": "2026-12-01T13:00:00Z"}}
			if err := json.Unmarshal([]byte(tc.change), &body); err != nil {
				t.Fatal(err)
			}
			if got := invalidImportField(body); got != tc.field {
				t.Fatalf("invalid field %q, want %q", got, tc.field)
			}
		})
	}
}

func TestCopyImportNeedsReturnedID(t *testing.T) {
	t.Parallel()
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{}"))
	}))
	defer google.Close()
	client := orgcal.Client{OAuth: &calendar.Google{APIBase: google.URL}}
	s := Server{cfg: Config{Now: time.Now}}
	if _, _, err := s.writeCopy(t.Context(), client, "token", copyWant{}); err == nil || !strings.Contains(err.Error(), "no event ID") {
		t.Fatalf("got %v", err)
	}
}

func TestImportRequiresCalendarOwnerParticipation(t *testing.T) {
	t.Parallel()
	const target = "officer@group.calendar.google.com"
	const org = "org@example.com"
	fake := &orgFake{events: map[string][]orgcal.Event{}}
	google := httptest.NewServer(http.HandlerFunc(fake.serve))
	defer google.Close()
	client := orgcal.Client{OAuth: &calendar.Google{APIBase: google.URL}}
	for _, tc := range []struct {
		name, organizer, guest string
		wantOK                 bool
	}{
		{"owner organizes", target, org, true},
		{"owner attends", org, target, true},
		{"owner absent", org, "guest@example.com", false},
		{"owner absent without guests", org, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := copyEvent{ICalUID: "copy@example.com"}
			b.Start, b.End = orgcal.Time{Date: "2026-12-07"}, orgcal.Time{Date: "2026-12-08"}
			b.Organizer = &orgcal.Person{Email: tc.organizer}
			if tc.guest != "" {
				b.Attendees = []orgcal.Attendee{{Email: tc.guest}}
			}
			err := client.Request(t.Context(), "token", "POST", orgcal.CalendarPath(target)+"/events/import", b, nil)
			if tc.wantOK {
				if err != nil {
					t.Fatal(err)
				}
			} else if !orgcal.IsStatus(err, 400) || !orgcal.IsReason(err, "participantIsNeitherOrganizerNorAttendee") {
				t.Fatalf("expected owner participation error, got %v", err)
			}
		})
	}
}

func TestCopyGuestRetryQuotaHoldsBack(t *testing.T) {
	t.Parallel()
	calls := 0
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"errors":[{"reason":"invalid"}]}}`))
			return
		}
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"error":{"errors":[{"reason":"quotaExceeded"}]}}`))
	}))
	defer google.Close()
	client := orgcal.Client{OAuth: &calendar.Google{APIBase: google.URL}}
	s := Server{cfg: Config{Now: time.Now}}
	w := copyWant{row: store.OfficerCopy{CalendarID: "officer@group.calendar.google.com"}}
	w.body.Attendees = []orgcal.Attendee{{Email: "guest@example.com"}}
	_, _, err := s.writeCopy(t.Context(), client, "token", w)
	if calls != 2 || !orgcal.IsReason(err, "quotaExceeded") {
		t.Fatalf("calls=%d err=%v, want the retry's quota error", calls, err)
	}
	if !s.copyFailed(t.Context(), err, w.row) || !s.orgQuotaHeld() {
		t.Fatal("quota error on the guestless retry did not hold back the pass")
	}
}

func TestFakeAllowsFloatingAllDayRecurrence(t *testing.T) {
	t.Parallel()
	const target = "officer@group.calendar.google.com"
	fake := &orgFake{events: map[string][]orgcal.Event{}}
	google := httptest.NewServer(http.HandlerFunc(fake.serve))
	defer google.Close()
	client := orgcal.Client{OAuth: &calendar.Google{APIBase: google.URL}}
	b := copyEvent{ICalUID: "allday@example.com"}
	b.Organizer = &orgcal.Person{Email: target}
	b.Recurrence = []string{"RRULE:FREQ=WEEKLY;COUNT=3"}
	b.Start, b.End = orgcal.Time{Date: "2026-12-07"}, orgcal.Time{Date: "2026-12-08"}
	if err := client.Request(t.Context(), "token", "POST", orgcal.CalendarPath(target)+"/events/import", b, nil); err != nil {
		t.Fatalf("all-day recurrence without timeZone: %v", err)
	}
	b.ICalUID = "timed@example.com"
	b.Start, b.End = orgcal.Time{DateTime: "2026-12-07T10:00:00Z"}, orgcal.Time{DateTime: "2026-12-07T11:00:00Z"}
	if err := client.Request(t.Context(), "token", "POST", orgcal.CalendarPath(target)+"/events/import", b, nil); !orgcal.IsStatus(err, 400) {
		t.Fatalf("timed recurrence without timeZone: got %v, want 400", err)
	}
}

// moveOccurrence moves one hour-long occurrence of a series, as someone does in Google.
func (f *orgFake) moveOccurrence(cal, master, original, start string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := master + "_moved"
	if i := f.find(cal, id); i >= 0 {
		f.events[cal] = append(f.events[cal][:i], f.events[cal][i+1:]...)
	}
	t, _ := time.Parse(time.RFC3339, start)
	f.events[cal] = append(f.events[cal], orgcal.Event{ID: id, ETag: f.nextETag(), Status: "confirmed", RecurringEventID: master, OriginalStartTime: &orgcal.Time{DateTime: original},
		Start: orgcal.Time{DateTime: start}, End: orgcal.Time{DateTime: t.Add(time.Hour).Format(time.RFC3339)}})
}

// The last session of a series still to come, moved past its original time, reaches the copies
// when it moves again.
func TestCalendarCopyLastOccurrenceMovedTwice(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Weekly", "startsAt": "2026-10-20T18:00:00Z", "endsAt": "2026-10-20T19:00:00Z", "rrule": "RRULE:FREQ=WEEKLY;COUNT=3", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	for _, move := range []struct {
		wait time.Duration
		to   string
	}{{6 * time.Minute, "2026-11-10T18:00:00Z"}, {5 * 24 * time.Hour, "2026-11-12T18:00:00Z"}} {
		f.moveOccurrence("internal", e.orgGoogleID(id), "2026-11-03T18:00:00Z", move.to)
		e.syncOrg(move.wait)
		starts := []string{}
		for _, c := range e.copies(f, cal) {
			starts = append(starts, c.Start.DateTime)
		}
		if len(starts) != 2 || !strings.Contains(strings.Join(starts, " "), move.to) {
			t.Fatalf("moved to %s, copies start %v", move.to, starts)
		}
	}
}
