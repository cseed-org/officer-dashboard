package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// GET /api/orgcal/calendars tells every officer whether Google sync is live, without the
// account email or error text, which need Manage connections (#98 follow-up review N-1).
func orgCalendarFlags(t *testing.T, e *testEnv) (connected, problem any, r reply) {
	t.Helper()
	r = e.mustOK(e.get("/api/orgcal/calendars", e.officer()))
	if strings.Contains(string(r.Raw), "org@example.org") || strings.Contains(string(r.Raw), "lastSyncError") {
		t.Fatalf("calendars leaked leadership status: %s", r.Raw)
	}
	return r.at("googleConnected"), r.at("syncProblem"), r
}

func TestOrgCalendarsGoogleNeverConnected(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if c, p, r := orgCalendarFlags(t, e); c != false || p != false {
		t.Fatal(string(r.Raw))
	}
}

func TestOrgCalendarsGoogleConnected(t *testing.T) {
	t.Parallel()
	e, _ := orgGoogleEnv(t)
	if err := e.srv.syncOrgCalendar(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c, p, r := orgCalendarFlags(t, e); c != true || p != false {
		t.Fatal(string(r.Raw))
	}
	// A recorded pass failure (not a revocation) keeps the account connected but flags the problem.
	e.srv.recordOrgSync(errors.New("google: 500 backend error"))
	if c, p, r := orgCalendarFlags(t, e); c != true || p != true {
		t.Fatal(string(r.Raw))
	}
	if r := e.mustOK(e.get("/api/settings/org-google/status", e.as("user-leadership"))); r.str("lastSyncError") != "Calendar sync failed. It will be retried." {
		t.Fatal(string(r.Raw))
	}
}

func TestOrgCalendarsGoogleDisconnectedAfterConnecting(t *testing.T) {
	t.Parallel()
	e, _ := orgGoogleEnv(t)
	if err := e.srv.syncOrgCalendar(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.mustOK(e.do("DELETE", "/api/settings/org-google", nil, e.as("user-leadership")))
	c, p, r := orgCalendarFlags(t, e)
	if c != false || p != false {
		t.Fatal(string(r.Raw))
	}
	// The calendar ids stay (so a reconnect picks them up), which is why they can't signal sync.
	for _, cal := range r.list("calendars") {
		if id, _ := cal.(map[string]any)["googleCalendarId"].(string); id == "" {
			t.Fatalf("calendar id cleared on disconnect: %s", r.Raw)
		}
	}
}

func TestOrgCalendarsGoogleRevoked(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	f.mu.Lock()
	f.revoked = true
	f.mu.Unlock()
	e.clock = e.clock.Add(2 * time.Hour) // access token expired: the pass must refresh
	_ = e.srv.syncOrgCalendar(context.Background())
	if c, p, r := orgCalendarFlags(t, e); c != false || p != true {
		t.Fatal(string(r.Raw))
	}
}

func (f *orgFake) setMissing(cal string) { f.mu.Lock(); f.missing = cal; f.mu.Unlock() }

func orgReported(t *testing.T, e *testEnv, when, calendar string, want bool) {
	t.Helper()
	r := e.mustOK(e.get("/api/settings/org-google/status", e.owner()))
	if got := strings.HasPrefix(r.str("lastSyncError"), calendar+" can't be found in Google."); got != want {
		t.Fatalf("%s: reported %v, want %v: %s", when, got, want, r.Raw)
	}
}

// reconnectOrg presses Reconnect and signs in with the same account.
func reconnectOrg(t *testing.T, e *testEnv) {
	t.Helper()
	who := e.owner()
	r := e.get("/api/settings/org-google/connect", who)
	u, _ := url.Parse(r.Header.Get("Location"))
	who.cookies = (&http.Response{Header: r.Header}).Cookies()
	r = e.get("/auth/org-google/callback?state="+url.QueryEscape(u.Query().Get("state"))+"&code=code", who)
	if !strings.HasSuffix(r.Header.Get("Location"), "=connected") {
		t.Fatal(r.Status, r.Header)
	}
	e.srv.WaitBackground()
}

// A calendar deleted in Google is reported while the others go on. Only a person's Reconnect
// makes it again: a 404 may be temporary.
func TestOrgCalendarDeletedInGoogle(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	inside := e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"})
	outside := e.meeting(map[string]any{"calendarKey": "external", "title": "Sponsor call", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"})
	e.syncOrg(0)
	missing := f.setMissing
	reported := func(when string, want bool) { t.Helper(); orgReported(t, e, when, "Internal Meetings", want) }
	f.clear()
	missing("internal")
	f.edit("external", e.orgGoogleID(outside), func(g *orgcal.Event) { g.Location = "Room 4" })
	e.syncOrg(6 * time.Minute)
	if got := e.scalar(`SELECT location FROM org_cal_events WHERE id=?`, outside); got != "Room 4" {
		t.Fatal("the other calendars were not read:", got)
	}
	reported("deleted", true)
	e.syncOrg(time.Minute)
	reported("a minute later", true)
	missing("")
	e.syncOrg(time.Minute)
	reported("a temporary 404", false)
	if n := len(f.writes("POST", "/calendars")); n != 0 {
		t.Fatal("created a calendar by itself:", n)
	}

	missing("internal")
	e.syncOrg(6 * time.Minute)
	f.clear()
	reconnectOrg(t, e)
	made := []string{}
	for _, w := range f.writes("POST", "/calendars") {
		made = append(made, w.Path)
	}
	if strings.Join(made, " ") != "/calendars /calendars/internal/events" {
		t.Fatal("wrote", made)
	}
	if _, ok := f.event("internal", e.orgGoogleID(inside)); !ok {
		t.Fatal("the meeting is not on the new calendar")
	}
	reported("reconnected", false)
}

// The report stays while the calendar is gone, whatever ends a pass, and costs one read a minute.
func TestOrgCalendarMissingStaysReported(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	e.srv.orgHookDebounce = time.Millisecond
	e.syncOrg(0)
	f.setMissing("external")
	e.syncOrg(6 * time.Minute)
	orgReported(t, e, "deleted", "External Meetings", true)
	f.clear()
	for range 3 {
		e.syncOrg(10 * time.Second)
		orgReported(t, e, "within the minute", "External Meetings", true)
	}
	if n := len(f.writes("GET", "/calendars/external")); n != 0 {
		t.Error("read again within the minute:", n)
	}
	f.mu.Lock()
	f.failList = "internal"
	f.mu.Unlock()
	e.srv.orgMarkDirty("internal") // read before External, and fails
	e.srv.WaitBackground()
	e.syncOrg(2 * time.Minute)
	orgReported(t, e, "after a failed pass", "External Meetings", true)
}

// Of two people reconnecting at once, the second finds the calendar already created again.
func TestOrgCalendarRecreatedOnlyOnce(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	e.syncOrg(0)
	f.setMissing("internal")
	f.onMissing = func() { e.exec(`UPDATE org_calendars SET google_calendar_id='internal-2' WHERE key='internal'`) }
	f.clear()
	reconnectOrg(t, e)
	if n := len(f.writes("POST", "/calendars")); n != 0 || e.scalar(`SELECT google_calendar_id FROM org_calendars WHERE key='internal'`) != "internal-2" {
		t.Fatal("created a second calendar:", n)
	}
}

// Recreating a calendar invites guests again, but not to meetings that are over.
func TestOrgCalendarRecreatedInvitesOnlyToMeetingsToCome(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	want := map[string]string{"Over": "none", "Series over": "none", "No start": "all", "Series on": "all", "To come": "all"}
	for title, v := range map[string][2]string{"Over": {"2026-09-01", ""}, "Series over": {"2026-09-01", "RRULE:FREQ=WEEKLY;COUNT=3"}, "No start": {"2026-09-01", "RRULE:FREQ=WEEKLY;COUNT=3"}, "Series on": {"2026-09-01", "RRULE:FREQ=WEEKLY;COUNT=20"}, "To come": {"2026-11-24", ""}} {
		body := map[string]any{"calendarKey": "internal", "title": title, "startsAt": v[0] + "T18:00:00Z", "endsAt": v[0] + "T19:00:00Z", "invitees": []any{map[string]any{"kind": "email", "ref": "guest@example.org"}}}
		if v[1] != "" {
			body["rrule"] = v[1]
		}
		id := e.meeting(body)
		if title == "No start" { // a repeating tentative meeting, from an older version
			e.exec(`UPDATE org_cal_events SET starts_at=NULL,ends_at=NULL,tentative_from='2026-11-24',tentative_to='2026-11-28' WHERE id=?`, id)
		}
	}
	f.setMissing("internal")
	e.syncOrg(6 * time.Minute)
	if r := e.mustOK(e.get("/api/settings/org-google/status", e.owner())); !strings.Contains(r.str("lastSyncError"), "invites their guests again") {
		t.Error("the card does not say that guests are invited again:", r.str("lastSyncError"))
	}
	f.clear()
	reconnectOrg(t, e)
	made := f.writes("POST", "/calendars/internal/events")
	if len(made) != len(want) {
		t.Fatal("created", len(made))
	}
	for _, w := range made {
		title := strings.TrimPrefix(strings.TrimPrefix(w.Body["summary"].(string), "[Internal] "), orgTentativePrefix)
		if w.Query != "sendUpdates="+want[title] {
			t.Errorf("%s: %s, want %s", title, w.Query, want[title])
		}
	}
}

// Dates Google added to a series (RDATE) count too when it decides whether the series is over.
func TestOrgOverCountsAddedDates(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		allDay     bool
		rrule      string
		recurrence string
		over       bool
	}{
		"added date to come":          {recurrence: "RDATE;TZID=America/Los_Angeles:20260908T100000,20261201T100000"},
		"in UTC":                      {recurrence: "RDATE:20261201T180000Z"},
		"running now":                 {recurrence: "RDATE:20261124T113000Z"},
		"in UTC, over":                {recurrence: "RDATE:20261124T103000Z", over: true},
		"after the rule's last":       {rrule: "RRULE:FREQ=WEEKLY;COUNT=3", recurrence: "RDATE;TZID=America/Los_Angeles:20261201T100000"},
		"all-day":                     {allDay: true, recurrence: "RDATE;VALUE=DATE:20261201"},
		"every added date over":       {recurrence: "RDATE;TZID=America/Los_Angeles:20260908T100000", over: true},
		"rule and added date over":    {rrule: "RRULE:FREQ=WEEKLY;COUNT=3", recurrence: "RDATE:20261001T180000Z", over: true},
		"an excluded date is no date": {recurrence: "EXDATE:20261201T180000Z", over: true},
	} {
		e := store.OrgEvent{StartsAt: strPtr("2026-09-01T10:00:00-07:00"), EndsAt: strPtr("2026-09-01T11:00:00-07:00"), Recurrence: []string{c.recurrence}}
		if c.allDay {
			e.AllDay, e.StartsAt, e.EndsAt = true, strPtr("2026-09-01"), strPtr("2026-09-02")
		}
		if c.rrule != "" {
			e.RRule, e.Recurrence = &c.rrule, append(e.Recurrence, c.rrule)
		}
		if got := orgOver(e, now); got != c.over {
			t.Errorf("%s: over %v, want %v", name, got, c.over)
		}
	}
}

func TestOrgCalendarPastSessionMoveEmailsNobody(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	original := orgcal.Time{DateTime: "2026-09-08T10:00:00-07:00", TimeZone: "America/Los_Angeles"}
	f.instances = []orgcal.Event{{ID: "instance-8", Start: original, End: orgcal.Time{DateTime: "2026-09-08T11:00:00-07:00"}, OriginalStartTime: &original, Status: "confirmed"}}
	r := e.mustOK(e.post("/api/programs", map[string]any{"trackId": "buildspace", "name": "Program", "weekday": 2, "startTime": "10:00", "durationMin": 60, "startsOn": "2026-09-01", "endsOn": "2026-12-01"}, e.officer()))
	id := r.str("program", "id")
	e.mustOK(e.do("PATCH", "/api/orgcal/events/program-"+id, map[string]any{"invitees": []any{map[string]any{"kind": "email", "ref": "guest@example.org"}}}, e.officer()))
	e.mustOK(e.post("/api/programs/"+id+"/exceptions", map[string]any{"onDate": "2026-09-08", "kind": "move", "newStartsAt": "2026-09-09T17:00:00Z", "newEndsAt": "2026-09-09T18:00:00Z"}, e.officer()))
	e.srv.WaitBackground()
	if w := lastWrite(t, f, "PATCH", "/calendars/programs/events/instance-8"); w.Query != "sendUpdates=none" {
		t.Fatal(w.Query)
	}
}
