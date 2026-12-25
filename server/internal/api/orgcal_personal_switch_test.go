package api

import (
	"context"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

var personalOn = func(c *Config) { c.OrgCalendarPersonalMode = true }

// The CSEED calendar mode stays hidden until ORG_CALENDAR_PERSONAL_MODE=1 (D-37).
func TestPersonalCalendarModeOffByDefault(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	who := e.as("user-priya")
	r := e.mustOK(e.get("/api/me/calendar", who))
	if r.at("calendarModeAvailable") != false || r.str("mode") != "invites" {
		t.Fatal(string(r.Raw))
	}
	expectStatus(t, "calendar mode off", e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, who), 409)
	if r = e.mustOK(e.get("/api/me/calendar", who)); r.str("mode") != "invites" || e.auditCount("calendar.mode_changed", "user-priya") != 0 {
		t.Fatal(string(r.Raw))
	}
	// Invites users keep working: the address, the no-op mode and RSVP.
	r = e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "invites", "calendarEmail": "p.cal@example.org"}, who))
	if r.str("effectiveEmail") != "p.cal@example.org" {
		t.Fatal(string(r.Raw))
	}
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Invites only", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	e.mustOK(e.post("/api/orgcal/events/"+id+"/rsvp", map[string]any{"status": "accepted"}, who))
	e.srv.WaitBackground()
	g, _ := f.event("internal", e.orgGoogleID(id))
	if len(g.Attendees) != 1 || g.Attendees[0].Email != "p.cal@example.org" || g.Attendees[0].ResponseStatus != "accepted" {
		t.Fatal(g.Attendees)
	}
}

func TestPersonalCalendarReconcileIdleWhileOff(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	ctx := context.Background()
	e.syncOrg(time.Minute) // bootstraps the four org calendars
	// A row left in calendar mode (none exist in production) is not provisioned.
	if err := e.db.Write(ctx, func(q *store.Queries) error { return q.SetCalendarMode(ctx, "user-priya", "calendar") }); err != nil {
		t.Fatal(err)
	}
	f.clear()
	e.syncOrg(24 * time.Hour)
	if n := len(f.writes("POST", "/calendars")) + len(f.writes("POST", "/acl")); n != 0 {
		t.Fatal("reconciled officer calendars while the mode is off", n)
	}
	// Switching back to invites is always allowed.
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "invites"}, e.as("user-priya")))
}

func TestPersonalCalendarModeOnWhenEnabled(t *testing.T) {
	t.Parallel()
	e := newEnv(t, personalOn)
	r := e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, e.as("user-priya")))
	if r.at("calendarModeAvailable") != true || r.str("mode") != "calendar" {
		t.Fatal(string(r.Raw))
	}
}

// personalCalendar is the Google id of the officer's CSEED calendar.
func (e *testEnv) personalCalendar(user string) string {
	e.t.Helper()
	e.srv.WaitBackground()
	pc, err := e.db.Read().OfficerCalendar(context.Background(), user)
	if err != nil || pc.GoogleCalendarID == nil {
		e.t.Fatal("no CSEED calendar", user, err)
	}
	return *pc.GoogleCalendarID
}

// copies lists the events on a CSEED calendar in the fake.
func (e *testEnv) copies(f *orgFake, cal string) []orgcal.Event {
	e.srv.WaitBackground()
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]orgcal.Event{}, f.events[cal]...)
}

func (e *testEnv) onlyCopy(f *orgFake, cal string) orgcal.Event {
	e.t.Helper()
	c := e.copies(f, cal)
	if len(c) != 1 {
		e.t.Fatal("want one copy, got", len(c))
	}
	return c[0]
}
