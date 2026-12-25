package api

import (
	"context"
	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
	"strings"
	"testing"
	"time"
)

func TestOrgCalendarEditDuringSendIsDeliveredAfterOriginal(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	pause, entered := make(chan struct{}), make(chan struct{})
	f.pauseWrite = pause
	f.enteredWrite = entered
	r := e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "Original", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"}, e.officer()))
	id := r.str("event", "id")
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		close(pause)
		t.Fatal("send did not start")
	}
	r = e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"title": "Newest edit"}, e.officer())
	close(pause)
	e.mustOK(r)
	e.srv.WaitBackground()
	f.mu.Lock()
	defer f.mu.Unlock()
	posts, patches := 0, 0
	for _, r := range f.requests {
		if r.Path == "/calendars/internal/events" && r.Method == "POST" {
			posts++
		}
		if strings.HasPrefix(r.Path, "/calendars/internal/events/") && r.Method == "PATCH" && r.Body["summary"] == "[Internal] Newest edit" {
			patches++
		}
	}
	if posts != 1 || patches < 1 {
		t.Fatalf("duplicate or lost send: posts=%d latest patches=%d", posts, patches)
	}
}

func TestOrgCalendarTentativeGoogleRoundTripThenFixed(t *testing.T) {
	t.Parallel()
	e, _ := orgGoogleEnv(t)
	who := e.officer()
	r := e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "Planning", "tentativeFrom": "2026-11-24", "tentativeTo": "2026-11-28"}, who))
	id := r.str("event", "id")
	e.srv.WaitBackground()
	r = e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01&cal=internal", who))
	if r.str("events", 0, "title") != "Planning" || r.str("events", 0, "tentativeTo") != "2026-11-28" || r.at("events", 0, "startsAt") != nil {
		t.Fatal(string(r.Raw))
	}
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"startsAt": "2026-11-25T18:00:00Z", "endsAt": "2026-11-25T19:00:00Z"}, who))
	e.srv.WaitBackground()
	r = e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01&cal=internal", who))
	if r.str("events", 0, "title") != "Planning" || r.at("events", 0, "tentativeFrom") != nil || r.str("events", 0, "startsAt") != "2026-11-25T18:00:00Z" {
		t.Fatal(string(r.Raw))
	}
}

func TestOrgCalendarAllDayRecurrenceAcrossFallDST(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.officer()
	e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "All day", "startsAt": "2026-10-25", "endsAt": "2026-10-26", "allDay": true, "rrule": "RRULE:FREQ=WEEKLY;UNTIL=20261102T235959Z"}, who))
	r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-11-03&cal=internal", who))
	if len(r.list("events")) != 1 || r.str("events", 0, "endsAt") != "2026-11-02" {
		t.Fatal(string(r.Raw))
	}
}

func TestOrgCalendarImportedRecurrenceCanBeEditedWithoutTimezoneDrift(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	f.events["internal"] = []orgcal.Event{{ID: "london", ETag: "v1", Summary: "London", Status: "confirmed", Start: orgcal.Time{DateTime: "2027-02-02T10:00:00Z", TimeZone: "Europe/London"}, End: orgcal.Time{DateTime: "2027-02-02T11:00:00Z", TimeZone: "Europe/London"}, Recurrence: []string{"RRULE:FREQ=WEEKLY;BYDAY=TU;COUNT=10"}}}
	if err := e.srv.syncOrgCalendar(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := e.mustOK(e.get("/api/orgcal/events?from=2027-02-01&to=2027-04-01&cal=internal", e.officer()))
	id := r.str("events", 0, "id")
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"title": "Updated London", "rrule": "RRULE:FREQ=WEEKLY;BYDAY=TU;COUNT=10"}, e.officer()))
	e.srv.WaitBackground()
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for _, r := range f.requests {
		if r.Method == "PATCH" && r.Path == "/calendars/internal/events/london" {
			found = true
			if r.Body["start"].(map[string]any)["timeZone"] != "Europe/London" {
				t.Fatal(r.Body)
			}
		}
	}
	if !found {
		t.Fatal("no title update")
	}
}
func TestOrgCalendarProgramRepairsOutOfRangeAndContentDrift(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	original := orgcal.Time{DateTime: "2026-11-24T10:00:00-08:00", TimeZone: "America/Los_Angeles"}
	f.instances = []orgcal.Event{{ID: "moved-outside", Summary: "Unauthorized title", Description: "Unauthorized description", Start: orgcal.Time{DateTime: "2026-12-05T10:00:00-08:00"}, End: orgcal.Time{DateTime: "2026-12-05T11:00:00-08:00"}, OriginalStartTime: &original, Status: "confirmed"}}
	e.mustOK(e.post("/api/programs", map[string]any{"trackId": "buildspace", "name": "Source title", "description": "Source description", "weekday": 2, "startTime": "10:00", "durationMin": 60, "startsOn": "2026-11-01", "endsOn": "2026-11-30"}, e.officer()))
	e.srv.WaitBackground()
	f.mu.Lock()
	defer f.mu.Unlock()
	fixed := false
	for _, r := range f.requests {
		if strings.HasSuffix(r.Path, "/instances") && (strings.Contains(r.Query, "timeMin") || strings.Contains(r.Query, "timeMax")) {
			t.Fatal("actual-date filter hides moved instances")
		}
		if r.Method == "PATCH" && r.Path == "/calendars/programs/events/moved-outside" {
			fixed = true
			// The instance gets the master's Google title and description (prefix and guest list).
			desc, _ := r.Body["description"].(string)
			if r.Body["summary"] != "[Programs] Source title" || !strings.HasPrefix(desc, "Source description"+orgBlockMark) || r.Body["start"].(map[string]any)["dateTime"] != "2026-11-24T10:00:00-08:00" {
				t.Fatal(r.Body)
			}
		}
	}
	if !fixed {
		t.Fatal("drift not repaired")
	}
}

// A series east of Pacific time: its last occurrence before the range end has a later local
// date there, and still belongs to the range.
func TestOrgCalendarSeriesEastOfPacificKeepsTheRangeEnd(t *testing.T) {
	t.Parallel()
	zone := "Asia/Tokyo"
	count := func(start, end, rule, from, to string) []string {
		out := []string{}
		for _, v := range expandOrgEvent(store.OrgEvent{StartsAt: &start, EndsAt: &end, RRule: &rule, TimeZone: zone}, from, to) {
			out = append(out, *v.StartsAt)
		}
		return out
	}
	daily := "RRULE:FREQ=DAILY"
	// March 2 at 09:00 in Tokyo is March 1 at 16:00 Pacific.
	if got := count("2027-02-20T09:00:00+09:00", "2027-02-20T10:00:00+09:00", daily, "2027-03-01", "2027-03-02"); strings.Join(got, ",") != "2027-03-02T09:00:00+09:00" {
		t.Fatal("one Pacific day:", got)
	}
	// Neighbouring ranges share no occurrence, also when one starts exactly at Pacific midnight
	// (17:00 in Tokyo in winter) and across the night Pacific clocks spring forward (March 14).
	for _, start := range []string{"2027-02-20T17:00:00+09:00", "2027-02-20T16:30:00+09:00"} {
		from, _ := time.Parse("2006-01-02", "2027-03-10")
		seen := map[string]int{}
		for d := 0; d < 8; d++ {
			a := from.AddDate(0, 0, d)
			s, _ := time.Parse(time.RFC3339, start)
			for _, v := range count(start, s.Add(time.Minute).Format(time.RFC3339), daily, a.Format("2006-01-02"), a.AddDate(0, 0, 1).Format("2006-01-02")) {
				seen[v]++
			}
		}
		for v, n := range seen {
			if n != 1 {
				t.Errorf("%s listed %d times", v, n)
			}
		}
		if len(seen) < 7 {
			t.Errorf("start %s: %d occurrences in eight days", start, len(seen))
		}
	}
	// All-day dates float: they follow the range's dates, whatever the zone.
	allDay := store.OrgEvent{StartsAt: strPtr("2027-03-01"), EndsAt: strPtr("2027-03-02"), AllDay: true, RRule: &daily, TimeZone: "America/Los_Angeles"}
	if got := expandOrgEvent(allDay, "2027-03-01", "2027-03-03"); len(got) != 2 {
		t.Fatal("all-day series:", len(got))
	}
}

// Google allows longer and blank text. It stays as it is while other fields are edited; only new
// text has to keep the limits, which count characters.
func TestOrgImportedTextOverTheLimitsStaysEditable(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	when := orgcal.Time{DateTime: "2026-11-24T18:00:00Z"}
	until := orgcal.Time{DateTime: "2026-11-24T19:00:00Z"}
	title, notes, place := strings.Repeat("t", 250), strings.Repeat("d", 12000), strings.Repeat("p", 600)
	f.events["internal"] = []orgcal.Event{
		{ID: "long", ETag: "v1", Summary: title, Description: notes, Location: place, Start: when, End: until},
		{ID: "blank", ETag: "v1", Start: when, End: until},
	}
	e.syncOrg(0)
	row := func(gid string) string {
		return e.scalar(`SELECT id FROM org_cal_events WHERE google_event_id=?`, gid).(string)
	}
	patch := func(id string, body map[string]any) reply {
		return e.do("PATCH", "/api/orgcal/events/"+id, body, e.officer())
	}
	long, blank := row("long"), row("blank")
	if r := e.mustOK(patch(blank, map[string]any{"location": "Room 1"})); r.str("event", "title") != "(No title)" {
		t.Error("untitled event:", r.str("event", "title"))
	}
	r := e.mustOK(patch(long, map[string]any{"reminders": []any{}, "endsAt": "2026-11-24T20:00:00Z"}))
	if r.str("event", "title") != title || r.str("event", "description") != notes || r.str("event", "location") != place {
		t.Error("an edit changed the imported text")
	}
	e.exec(`UPDATE org_cal_events SET title='' WHERE id=?`, blank) // imported by an older version
	e.mustOK(patch(blank, map[string]any{"location": "Room 2"}))
	e.mustOK(patch(long, map[string]any{"title": strings.Repeat("é", 200), "description": strings.Repeat("é", 10000), "location": strings.Repeat("é", 500)}))
	for _, body := range []map[string]any{{"title": strings.Repeat("é", 201)}, {"title": " "}, {"description": strings.Repeat("d", 10001)}, {"location": strings.Repeat("p", 501)}} {
		expectStatus(t, "text over the limits", patch(long, body), 400)
	}
	expectStatus(t, "a new meeting without a title", e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"}, e.officer()), 400)
}
