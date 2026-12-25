package api

import (
	"slices"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// Dates added to a series in Google (RDATE) are listed beside those of its rule, each once.
func TestOrgCalendarListsAddedDates(t *testing.T) {
	t.Parallel()
	const until = "RRULE:FREQ=WEEKLY;UNTIL=20260915T235959Z" // September 1, 8 and 15
	for name, c := range map[string]struct {
		start, end, rrule string
		lines             []string
		from, to          string
		want              string
	}{
		"several on one line, after UNTIL, across the clock change": {rrule: until, lines: []string{"RDATE;TZID=America/Los_Angeles:20261006T100000,20261201T100000"}, from: "2026-09-15",
			want: "2026-09-15T10:00:00-07:00 2026-10-06T10:00:00-07:00 2026-12-01T10:00:00-08:00"},
		"in UTC":                     {rrule: until, lines: []string{"RDATE:20261201T180000Z"}, from: "2026-10-01", want: "2026-12-01T10:00:00-08:00"},
		"in another zone":            {rrule: until, lines: []string{"RDATE;TZID=America/New_York:20261201T130000"}, from: "2026-10-01", want: "2026-12-01T10:00:00-08:00"},
		"excluded again":             {rrule: until, lines: []string{"RDATE:20261201T180000Z,20261202T180000Z", "EXDATE;TZID=America/Los_Angeles:20261201T100000"}, from: "2026-10-01", want: "2026-12-02T10:00:00-08:00"},
		"excluded in another zone":   {rrule: until, lines: []string{"RDATE:20261201T180000Z", "EXDATE;TZID=America/New_York:20261201T130000"}, from: "2026-10-01"},
		"same clock time elsewhere":  {rrule: until, lines: []string{"EXDATE;TZID=America/New_York:20260908T100000"}, from: "2026-09-08", to: "2026-09-09", want: "2026-09-08T10:00:00-07:00"},
		"excluded by its date":       {rrule: until, lines: []string{"EXDATE;VALUE=DATE:20260908"}, from: "2026-09-08", to: "2026-09-09"},
		"on a regular date, twice":   {rrule: until, lines: []string{"RDATE:20260908T170000Z,20260908T170000Z"}, from: "2026-09-08", to: "2026-09-09", want: "2026-09-08T10:00:00-07:00"},
		"without a rule":             {lines: []string{"RDATE:20261201T180000Z"}, want: "2026-09-01T10:00:00-07:00 2026-12-01T10:00:00-08:00"},
		"without a rule, start out":  {lines: []string{"RDATE:20261201T180000Z", "EXDATE:20260901T170000Z"}, want: "2026-12-01T10:00:00-08:00"},
		"over the end of a month":    {start: "2026-09-01T23:30:00-07:00", end: "2026-09-02T00:30:00-07:00", lines: []string{"RDATE;TZID=America/Los_Angeles:20260930T233000"}, from: "2026-10-01", to: "2026-11-01", want: "2026-09-30T23:30:00-07:00"},
		"the next month has it only": {lines: []string{"RDATE;TZID=America/Los_Angeles:20261001T000000"}, from: "2026-09-02", to: "2026-10-01"},
		"all-day": {start: "2026-09-01", end: "2026-09-03", rrule: "RRULE:FREQ=WEEKLY;COUNT=2", lines: []string{"RDATE;VALUE=DATE:20260908,20261101,20270314", "EXDATE;VALUE=DATE:20260901"},
			want: "2026-09-08/2026-09-10 2026-11-01/2026-11-03 2027-03-14/2027-03-16"},
	} {
		e := store.OrgEvent{StartsAt: strPtr("2026-09-01T10:00:00-07:00"), EndsAt: strPtr("2026-09-01T11:00:00-07:00"), Recurrence: c.lines}
		if c.start != "" {
			e.StartsAt, e.EndsAt, e.AllDay = &c.start, &c.end, orgDate(c.start)
		}
		if c.rrule != "" {
			e.RRule = &c.rrule
		}
		if c.from == "" {
			c.from = "2026-09-01"
		}
		if c.to == "" {
			c.to = "2027-06-01"
		}
		got := []string{}
		for _, v := range expandOrgEvent(e, c.from, c.to) {
			if e.AllDay {
				got = append(got, *v.StartsAt+"/"+*v.EndsAt)
				continue
			}
			got = append(got, *v.StartsAt)
			a, _ := time.Parse(time.RFC3339, *v.StartsAt)
			if b, _ := time.Parse(time.RFC3339, *v.EndsAt); b.Sub(a) != time.Hour {
				t.Errorf("%s: %s ends %s", name, *v.StartsAt, *v.EndsAt)
			}
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %v, want %s", name, got, c.want)
		}
	}
}

// A single added date changed or cancelled in Google, and an edit of an event that repeats by
// added dates only: it keeps its first date.
func TestOrgCalendarAddedDatesChangedInGoogle(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	at := func(s string) orgcal.Time { return orgcal.Time{DateTime: s, TimeZone: "America/Los_Angeles"} }
	moved, gone := at("2027-02-02T18:00:00Z"), at("2027-02-09T18:00:00Z")
	f.events["internal"] = []orgcal.Event{
		{ID: "added", ETag: "v1", Summary: "Added", Status: "confirmed", Start: at("2026-09-01T17:00:00Z"), End: at("2026-09-01T18:00:00Z"), Recurrence: []string{"RDATE:20270202T180000Z,20270209T180000Z,20270216T180000Z"}},
		{ID: "added_1", ETag: "v1", RecurringEventID: "added", OriginalStartTime: &moved, Summary: "Moved", Status: "confirmed", Start: at("2027-02-03T18:00:00Z"), End: at("2027-02-03T19:00:00Z")},
		{ID: "added_2", ETag: "v1", RecurringEventID: "added", OriginalStartTime: &gone, Status: "cancelled"},
	}
	e.syncOrg(0)
	list := func() (reply, string) {
		t.Helper()
		r := e.mustOK(e.get("/api/orgcal/events?from=2027-02-01&to=2027-03-01&cal=internal", e.officer()))
		got := []string{}
		for i := range r.list("events") {
			start, _ := time.Parse(time.RFC3339, r.str("events", i, "startsAt"))
			got = append(got, r.str("events", i, "title")+" "+start.UTC().Format(time.RFC3339))
		}
		slices.Sort(got)
		return r, strings.Join(got, ", ")
	}
	r, got := list()
	if got != "Added 2027-02-16T18:00:00Z, Moved 2027-02-03T18:00:00Z" {
		t.Fatal(got)
	}
	if r.str("events", 0, "seriesStartsAt") != "2026-09-01T17:00:00Z" {
		t.Fatal(string(r.Raw))
	}
	r = e.mustOK(e.do("PATCH", "/api/orgcal/events/"+r.str("events", 0, "id"), map[string]any{"startsAt": "2027-02-16T18:00:00Z", "endsAt": "2027-02-16T20:00:00Z"}, e.officer()))
	if start, _ := time.Parse(time.RFC3339, r.str("event", "startsAt")); start.In(orgTZ()).Format("2006-01-02 15:04") != "2026-09-01 10:00" {
		t.Fatal("the first date moved:", string(r.Raw))
	}
	if _, got = list(); got != "Added 2027-02-16T18:00:00Z, Moved 2027-02-03T18:00:00Z" {
		t.Fatal("after an edit:", got)
	}
}

// An edit of a series here keeps the dates added and removed in Google, there too, and moves them
// with the series. It is one call that mails the same guests as any change of the time or repeat.
func TestOrgCalendarEditKeepsAddedDates(t *testing.T) {
	t.Parallel()
	const weekly = "RRULE:FREQ=WEEKLY"
	utc, ny, gone := "RDATE:20261006T170000Z", "RDATE;TZID=America/New_York:20261201T130000", "EXDATE;TZID=America/Los_Angeles:20260908T100000"
	timed := []string{utc, ny, gone} // Tuesdays at 10:00; December is after the clock change
	allDay := []string{"RDATE;VALUE=DATE:20261101", "EXDATE;VALUE=DATE:20260908"}
	at := func(start, end string, more ...any) map[string]any {
		m := map[string]any{"startsAt": start, "endsAt": end}
		for i := 0; i < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	for name, c := range map[string]struct {
		lines []string // the rule first, when it is not weekly ("": none)
		patch map[string]any
		want  []string
	}{
		"repeat changed": {timed, map[string]any{"rrule": weekly + ";COUNT=5"}, []string{weekly + ";COUNT=5", utc, ny, gone}},
		"an hour later": {timed, at("2026-09-01T18:00:00Z", "2026-09-01T19:00:00Z"),
			[]string{weekly, "RDATE;TZID=America/Los_Angeles:20261006T110000,20261201T110000", "EXDATE;TZID=America/Los_Angeles:20260908T110000"}},
		"an hour later, from a date in winter": {timed, at("2026-12-01T19:00:00Z", "2026-12-01T20:00:00Z"),
			[]string{weekly, "RDATE;TZID=America/Los_Angeles:20261006T110000,20261201T110000", "EXDATE;TZID=America/Los_Angeles:20260908T110000"}},
		"repeat and time": {timed, at("2026-09-01T18:00:00Z", "2026-09-01T19:00:00Z", "rrule", weekly+";INTERVAL=2"),
			[]string{weekly + ";INTERVAL=2", "RDATE;TZID=America/Los_Angeles:20261006T110000,20261201T110000", "EXDATE;TZID=America/Los_Angeles:20260908T110000"}},
		"to another weekday": {timed, at("2026-09-02T17:00:00Z", "2026-09-02T18:00:00Z", "moveSeriesStart", true),
			[]string{weekly, "RDATE;TZID=America/Los_Angeles:20261007T100000,20261202T100000", "EXDATE;TZID=America/Los_Angeles:20260909T100000"}},
		"starts two weeks later": {timed, at("2026-09-15T17:00:00Z", "2026-09-15T18:00:00Z", "moveSeriesStart", true),
			[]string{weekly, "RDATE;TZID=America/Los_Angeles:20261006T100000,20261201T100000", "EXDATE;TZID=America/Los_Angeles:20260908T100000"}},
		"starts a week earlier": {timed, at("2026-08-25T17:00:00Z", "2026-08-25T18:00:00Z", "moveSeriesStart", true),
			[]string{weekly, "RDATE;TZID=America/Los_Angeles:20261006T100000,20261201T100000", "EXDATE;TZID=America/Los_Angeles:20260908T100000"}},
		"Google's own weekday rule, start on another day": {[]string{"RRULE:FREQ=MONTHLY;BYDAY=1TU", "RDATE:20261211T180000Z", "EXDATE:20261006T170000Z"}, at("2026-09-02T17:00:00Z", "2026-09-02T18:00:00Z", "moveSeriesStart", true),
			[]string{"RRULE:FREQ=MONTHLY;BYDAY=1TU", "RDATE;TZID=America/Los_Angeles:20261211T100000", "EXDATE;TZID=America/Los_Angeles:20261006T100000"}},
		"started again after its end": {[]string{weekly + ";UNTIL=20260915T235959Z", "RDATE:20261201T180000Z"}, at("2026-09-29T17:00:00Z", "2026-09-29T18:00:00Z", "moveSeriesStart", true, "rrule", weekly+";UNTIL=20261031T235959Z"),
			[]string{weekly + ";UNTIL=20261031T235959Z", "RDATE;TZID=America/Los_Angeles:20261201T100000"}},
		"monthly, into another month": {[]string{"RRULE:FREQ=MONTHLY", "RDATE:20261211T180000Z", "EXDATE:20261201T180000Z"}, at("2026-10-05T17:00:00Z", "2026-10-05T18:00:00Z", "moveSeriesStart", true),
			[]string{"RRULE:FREQ=MONTHLY", "RDATE;TZID=America/Los_Angeles:20261215T100000", "EXDATE;TZID=America/Los_Angeles:20261205T100000"}},
		"to all-day": {timed, at("2026-09-01", "2026-09-02", "allDay", true),
			[]string{weekly, "RDATE;VALUE=DATE:20261006,20261201", "EXDATE;VALUE=DATE:20260908"}},
		"to all-day, added earlier in the day": {[]string{"RDATE:20261205T170000Z"}, at("2026-09-01", "2026-09-02", "allDay", true),
			[]string{weekly, "RDATE;VALUE=DATE:20261205"}},
		"to all-day, by added dates alone": {[]string{"", "RDATE:20261205T170000Z"}, at("2026-09-01", "2026-09-02", "allDay", true),
			[]string{"RDATE;VALUE=DATE:20261205"}},
		"to all-day, removed at a time it no longer has": {[]string{"RDATE:20261205T170000Z", "EXDATE:20260908T160000Z,20260915T170000Z,20261205T170000Z"}, at("2026-09-01", "2026-09-02", "allDay", true),
			[]string{weekly, "RDATE;VALUE=DATE:20261205", "EXDATE;VALUE=DATE:20260915,20261205"}},
		"removed by its date, an hour later": {[]string{"EXDATE;VALUE=DATE:20260908"}, at("2026-09-01T18:00:00Z", "2026-09-01T19:00:00Z"),
			[]string{weekly, "EXDATE;TZID=America/Los_Angeles:20260908T110000"}},
		"all-day, repeat changed": {allDay, map[string]any{"rrule": weekly + ";COUNT=5"}, []string{weekly + ";COUNT=5", allDay[0], allDay[1]}},
		"all-day, a day later": {allDay, at("2026-09-02", "2026-09-03", "moveSeriesStart", true),
			[]string{weekly, "RDATE;VALUE=DATE:20261102", "EXDATE;VALUE=DATE:20260909"}},
		"no longer repeats": {timed, map[string]any{"rrule": nil}, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			e, f := orgGoogleEnv(t)
			body := map[string]any{"calendarKey": "internal", "title": "Weekly", "startsAt": "2026-09-01T17:00:00Z", "endsAt": "2026-09-01T18:00:00Z", "rrule": weekly,
				"invitees": []any{map[string]any{"kind": "email", "ref": "guest@example.org"}}}
			if strings.HasPrefix(c.lines[0], "RDATE;VALUE=DATE") {
				body["startsAt"], body["endsAt"], body["allDay"] = "2026-09-01", "2026-09-02", true
			}
			id := e.meeting(body)
			gid := e.orgGoogleID(id)
			f.edit("internal", gid, func(g *orgcal.Event) {
				if c.lines[0] == "" || strings.HasPrefix(c.lines[0], "RRULE") {
					g.Recurrence = nil
				}
				for _, line := range c.lines {
					if line != "" {
						g.Recurrence = append(g.Recurrence, line)
					}
				}
			})
			e.syncOrg(6 * time.Minute)
			was, _ := f.event("internal", gid)
			f.clear()
			e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, c.patch, e.officer()))
			e.srv.WaitBackground()
			now, _ := f.event("internal", gid)
			if !slices.Equal(now.Recurrence, c.want) {
				t.Errorf("Google has %v, want %v", now.Recurrence, c.want)
			}
			sent := f.writes("PATCH", "/calendars/internal/events/")
			if len(sent) != 1 || sent[0].Query != "sendUpdates=all" || len(f.writes("POST", "/calendars/internal/events")) != 0 {
				t.Error("sent", sent)
			}
			if orgEmailSet(now.Attendees) != orgEmailSet(was.Attendees) {
				t.Error("guests", now.Attendees, "were", was.Attendees)
			}
			e.syncOrg(6 * time.Minute)
			if n := len(f.writes("PATCH", "/calendars/internal/events/")); n != 1 {
				t.Error("sent again by the next sync:", n)
			}
		})
	}
}

// An agent that sends back what it read of an event that repeats by added dates alone, rrule null
// among it, keeps those dates.
func TestOrgAgentEditKeepsDatesOfASeriesWithoutARule(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Added", "startsAt": "2026-09-01T17:00:00Z", "endsAt": "2026-09-01T18:00:00Z"})
	gid := e.orgGoogleID(id)
	f.edit("internal", gid, func(g *orgcal.Event) { g.Recurrence = []string{"RDATE:20270202T180000Z"} })
	e.syncOrg(6 * time.Minute)
	_, agent := connectAgent(t, e, "user-priya", "Claude Code")
	body := map[string]any{"title": "Renamed", "startsAt": "2026-09-01T17:00:00Z", "endsAt": "2026-09-01T18:00:00Z", "rrule": nil}
	if text, isError := toolCall(e, agent.str("access_token"), "orgcal_update", map[string]any{"id": id, "body": body}); isError {
		t.Fatal(text)
	}
	e.srv.WaitBackground()
	if g, _ := f.event("internal", gid); !strings.Contains(g.Summary, "Renamed") || !slices.Equal(g.Recurrence, []string{"RDATE:20270202T180000Z"}) {
		t.Fatal(g.Summary, g.Recurrence)
	}
}

// addedDate makes a weekly meeting whose last regular date is over and adds a date to come in Google.
func addedDate(e *testEnv, f *orgFake, invitees ...any) (gid string) {
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Weekly", "startsAt": "2026-09-01T17:00:00Z", "endsAt": "2026-09-01T18:00:00Z", "rrule": "RRULE:FREQ=WEEKLY;UNTIL=20260915T235959Z", "invitees": invitees})
	gid = e.orgGoogleID(id)
	f.edit("internal", gid, func(g *orgcal.Event) { g.Recurrence = append(g.Recurrence, "RDATE:20270202T180000Z") })
	e.syncOrg(6 * time.Minute)
	return gid
}

// The officers' own copies have the added date and follow the series until it is over.
func TestCalendarCopyHasAddedDates(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	gid := addedDate(e, f, map[string]any{"kind": "user", "ref": "user-priya"})
	if c := e.onlyCopy(f, cal); !slices.Contains(c.Recurrence, "RDATE:20270202T180000Z") {
		t.Fatal(c.Recurrence)
	}
	f.edit("internal", gid, func(g *orgcal.Event) { g.Location = "Room 4" })
	e.syncOrg(6 * time.Minute)
	if c := e.onlyCopy(f, cal); c.Location != "Room 4" {
		t.Fatal("the copy did not follow:", c.Location)
	}
	e.clock = time.Date(2027, 2, 3, 0, 0, 0, 0, time.UTC)
	f.edit("internal", gid, func(g *orgcal.Event) { g.Location = "Room 5" })
	e.syncOrg(0)
	if c := e.onlyCopy(f, cal); c.Location != "Room 4" {
		t.Fatal("a copy of a series that is over changed:", c.Location)
	}
}

// An added date brings no mail by itself: a roster change after the last regular date sends
// Google nothing, and guests added by hand are invited as before.
func TestOrgAddedDateInvitesNobodyByItself(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	team := e.scalar(`SELECT subteam_id FROM officer_subteams WHERE user_id='user-priya' LIMIT 1`).(string)
	gid := addedDate(e, f, map[string]any{"kind": "subteam", "ref": team})
	f.clear()
	e.exec(`INSERT INTO users(id,discord_id,name,email,role,is_owner,active) VALUES('joins','20000000000000001','Joins','joins@example.org','officer',0,1)`)
	e.exec(`INSERT INTO officer_subteams(user_id,subteam_id) VALUES('joins',?)`, team)
	e.syncOrg(0)
	e.srv.orgInvitesChecked = false // as after a start: every row is checked
	e.syncOrg(6 * time.Minute)
	for _, method := range []string{"POST", "PATCH", "DELETE"} {
		if w := f.writes(method, "/calendars/internal/events"); len(w) != 0 {
			t.Fatal("sent", w)
		}
	}
	id := e.scalar(`SELECT id FROM org_cal_events WHERE google_event_id=?`, gid).(string)
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{map[string]any{"kind": "subteam", "ref": team}, map[string]any{"kind": "email", "ref": "guest@example.org"}}}, e.officer()))
	e.srv.WaitBackground()
	sent := f.writes("PATCH", "/calendars/internal/events/"+gid)
	if len(sent) != 1 || sent[0].Query != "sendUpdates=all" {
		t.Fatal("added by hand:", sent)
	}
	g, _ := f.event("internal", gid)
	for _, email := range []string{"guest@example.org", "joins@example.org"} {
		if !slices.ContainsFunc(g.Attendees, func(a orgcal.Attendee) bool { return a.Email == email }) {
			t.Error("not invited:", email)
		}
	}
}
