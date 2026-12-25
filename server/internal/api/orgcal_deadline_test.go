package api

import (
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// A deadline is a manual org calendar item due on one all-day date; meetings stay the default.
func TestOrgCalendarDeadlines(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.officer()

	r := e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "Weekly sync", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"}, who))
	if r.str("event", "kind") != "meeting" {
		t.Fatalf("a meeting by default: %s", r.Raw)
	}

	r = e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "kind": "deadline", "title": "Grant report", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true, "sendInvites": false}, who))
	id := r.str("event", "id")
	if r.str("event", "kind") != "deadline" || r.str("event", "startsAt") != "2026-11-25" {
		t.Fatal(string(r.Raw))
	}
	if r.at("event", "done") != false {
		t.Fatal("new deadline already done")
	}
	for _, done := range []bool{true, false, true} {
		r = e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"done": done}, who))
		if r.at("event", "done") != done {
			t.Fatal(string(r.Raw))
		}
	}
	listed := e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01", who))
	found := false
	for _, v := range listed.list("events") {
		if item := v.(map[string]any); item["id"] == id {
			found = item["kind"] == "deadline" && item["done"] == true
		}
	}
	if !found {
		t.Fatal("deadline not listed as one:", string(listed.Raw))
	}

	feed := e.mustOK(e.get("/api/calendar/feed?start=2026-11-24&end=2026-11-26", who))
	found = false
	for _, v := range feed.list("items") {
		item := v.(map[string]any)
		if item["source"] == "org-deadlines" && item["date"] == "2026-11-25" && item["href"] == "/calendar?id="+id+"&m=2026-11" {
			found = item["done"] == true
			break
		}
	}
	if !found {
		t.Error("deadline missing from Home")
	}
	mine := "/api/orgcal/events?from=2026-11-01&to=2026-12-01&mine=1"
	for _, viewer := range []actor{who, e.as("user-marcus")} {
		r := e.mustOK(e.get(mine, viewer))
		if len(r.list("events")) != 1 || r.str("events", 0, "id") != id {
			t.Errorf("mine without guests: %s", r.Raw)
		}
	}
	// Moving it keeps it a deadline; a title-only edit keeps the kind.
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"startsAt": "2026-11-27", "endsAt": "2026-11-28"}, who))
	r = e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"title": "Grant report (final)"}, who))
	if r.at("event", "done") != true || r.str("event", "kind") != "deadline" || r.str("event", "startsAt") != "2026-11-27" {
		t.Fatal(string(r.Raw))
	}

	for name, body := range map[string]map[string]any{
		"timed":     {"calendarKey": "internal", "kind": "deadline", "title": "x", "startsAt": "2026-11-25T18:00:00Z", "endsAt": "2026-11-25T19:00:00Z"},
		"two days":  {"calendarKey": "internal", "kind": "deadline", "title": "x", "startsAt": "2026-11-25", "endsAt": "2026-11-27", "allDay": true},
		"tentative": {"calendarKey": "internal", "kind": "deadline", "title": "x", "tentativeFrom": "2026-11-25", "tentativeTo": "2026-11-28"},
		"repeating": {"calendarKey": "internal", "kind": "deadline", "title": "x", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true, "rrule": "RRULE:FREQ=WEEKLY;COUNT=4"},
		"unknown":   {"calendarKey": "internal", "kind": "reminder", "title": "x", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true},
	} {
		if got := e.post("/api/orgcal/events", body, who); got.Status != 400 {
			t.Fatalf("%s: %d %s", name, got.Status, got.Raw)
		}
	}
	// It can't be made to repeat later, nor a repeating meeting turned into a deadline.
	if got := e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"rrule": "RRULE:FREQ=WEEKLY;COUNT=4"}, who); got.Status != 400 {
		t.Fatalf("repeat added to a deadline: %d %s", got.Status, got.Raw)
	}
	series := e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "Dues day", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true, "rrule": "RRULE:FREQ=WEEKLY;COUNT=4"}, who)).str("event", "id")
	if got := e.do("PATCH", "/api/orgcal/events/"+series, map[string]any{"kind": "deadline"}, who); got.Status != 400 {
		t.Fatalf("repeating meeting made a deadline: %d %s", got.Status, got.Raw)
	}
	// A deadline can't become a timed item without becoming a meeting.
	if got := e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"startsAt": "2026-11-27T18:00:00Z", "endsAt": "2026-11-27T19:00:00Z"}, who); got.Status != 400 {
		t.Fatalf("timed deadline: %d %s", got.Status, got.Raw)
	}
	r = e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"kind": "meeting", "startsAt": "2026-11-27T18:00:00Z", "endsAt": "2026-11-27T19:00:00Z"}, who))
	if r.str("event", "kind") != "meeting" || r.at("event", "done") != false {
		t.Fatal(string(r.Raw))
	}
	if got := e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"done": true}, who); got.Status != 400 {
		t.Fatalf("completed meeting: %d %s", got.Status, got.Raw)
	}
}

func TestOrgKindValidation(t *testing.T) {
	t.Parallel()
	day, next, later := "2026-11-25", "2026-11-26", "2026-11-27"
	ok := store.OrgEvent{Kind: "deadline", StartsAt: &day, EndsAt: &next, AllDay: true}
	if err := validateOrgKind(&ok); err != nil {
		t.Fatal(err)
	}
	long := store.OrgEvent{Kind: "deadline", StartsAt: &day, EndsAt: &later, AllDay: true}
	if validateOrgKind(&long) == nil {
		t.Fatal("a deadline across two days passed")
	}
	blank := store.OrgEvent{}
	if err := validateOrgKind(&blank); err != nil || blank.Kind != "meeting" {
		t.Fatal(blank.Kind, err)
	}
}

// The Google round trip: a deadline moved to another day stays one; given a time, several days or
// a repeat in Google, it comes back as a meeting.
func TestOrgDeadlineGoogleRoundTrip(t *testing.T) {
	t.Parallel()
	day := func(d string) orgcal.Time { return orgcal.Time{Date: d} }
	for name, c := range map[string]struct {
		change func(*orgcal.Event)
		kind   string
		starts string
	}{
		"another day": {func(g *orgcal.Event) { g.Start, g.End = day("2026-11-27"), day("2026-11-28") }, "deadline", "2026-11-27"},
		"a time": {func(g *orgcal.Event) {
			g.Start, g.End = orgcal.Time{DateTime: "2026-11-25T18:00:00Z"}, orgcal.Time{DateTime: "2026-11-25T19:00:00Z"}
		}, "meeting", "2026-11-25T18:00:00Z"},
		"several days": {func(g *orgcal.Event) { g.Start, g.End = day("2026-11-25"), day("2026-11-28") }, "meeting", "2026-11-25"},
		"a repeat":     {func(g *orgcal.Event) { g.Recurrence = []string{"RRULE:FREQ=WEEKLY;COUNT=2"} }, "meeting", "2026-11-25"},
	} {
		t.Run(name, func(t *testing.T) {
			e, f := orgGoogleEnv(t)
			id := e.meeting(map[string]any{"calendarKey": "internal", "kind": "deadline", "title": "Grant report", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true, "sendInvites": false})
			e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"done": true}, e.officer()))
			e.srv.WaitBackground()
			f.mu.Lock()
			if len(f.events["internal"]) != 1 {
				f.mu.Unlock()
				t.Fatal("the deadline did not reach Google")
			}
			g := &f.events["internal"][0]
			if g.Start.Date != "2026-11-25" || g.End.Date != "2026-11-26" {
				f.mu.Unlock()
				t.Fatalf("pushed as %+v to %+v", g.Start, g.End)
			}
			c.change(g)
			g.ETag = f.nextETag()
			f.mu.Unlock()
			e.syncOrg(6 * time.Minute)

			r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01&cal=internal", e.officer()))
			for _, v := range r.list("events") {
				item := v.(map[string]any)
				if item["id"] != id {
					t.Fatal("unexpected item:", string(r.Raw))
				}
				if item["kind"] != c.kind || item["done"] != (c.kind == "deadline") {
					t.Fatalf("kind %v, want %s: %s", item["kind"], c.kind, r.Raw)
				}
			}
			if len(r.list("events")) == 0 || r.str("events", 0, "startsAt") != c.starts {
				t.Fatal(string(r.Raw))
			}
		})
	}
}

func TestDeadlineGuestsSync(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "kind": "deadline", "title": "Report", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true, "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	if lastWrite(t, f, "POST", "/calendars/internal/events").Query != "sendUpdates=all" {
		t.Fatal("invitation not sent")
	}
	f.mu.Lock()
	g := &f.events["internal"][0]
	g.ETag = f.nextETag()
	g.Summary = "Report updated"
	f.mu.Unlock()
	e.syncOrg(6 * time.Minute)
	path := "/api/orgcal/events?from=2026-11-01&to=2026-12-01&mine=1"
	r := e.mustOK(e.get(path, e.officer()))
	if r.str("events", 0, "id") != id || r.str("events", 0, "kind") != "deadline" || len(r.list("events", 0, "attendees")) != 1 {
		t.Fatal(string(r.Raw))
	}
	if len(e.mustOK(e.get(path, e.as("user-marcus"))).list("events")) != 0 {
		t.Fatal("uninvited officer sees deadline under mine")
	}
}

func TestDeadlineGuestChanges(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	team := e.scalar(`SELECT subteam_id FROM officer_subteams WHERE user_id='user-priya' LIMIT 1`).(string)
	for _, tc := range []struct {
		kind, ref string
		send      bool
		want      string
	}{
		{"user", "user-priya", true, "sendUpdates=all"},
		{"user", "user-priya", false, "sendUpdates=none"},
		{"subteam", team, true, "sendUpdates=all"},
	} {
		guests := []any{map[string]any{"kind": tc.kind, "ref": tc.ref}}
		id := e.meeting(map[string]any{"calendarKey": "internal", "kind": "deadline", "title": "Report", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true, "invitees": guests, "sendInvites": tc.send})
		if got := lastWrite(t, f, "POST", "/calendars/internal/events").Query; got != tc.want {
			t.Errorf("%s invite: %s, want %s", tc.kind, got, tc.want)
		}
		for i, list := range [][]any{{}, guests} {
			f.clear()
			e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": list}, e.officer()))
			e.srv.WaitBackground()
			if got := lastWrite(t, f, "PATCH", "/calendars/internal/events/").Query; got != tc.want {
				t.Errorf("%s step %d: %s, want %s", tc.kind, i, got, tc.want)
			}
		}
	}
}

func TestDeadlineDoneLocal(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "calendar", "scopes": []string{"calendar:write"}}, e.director())).str("plaintext")
	id := e.meeting(map[string]any{"calendarKey": "internal", "kind": "deadline", "title": "Report", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true, "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	f.clear()
	for i, who := range []actor{e.officer(), bearer(token)} {
		r := e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"done": i == 0}, who))
		e.srv.WaitBackground()
		if r.at("event", "sendInvites") != true || r.at("event", "done") != (i == 0) {
			t.Fatal(string(r.Raw))
		}
		if len(f.writes("PATCH", "/events"))+len(f.writes("POST", "/events")) != 0 || e.scalar("SELECT count(*) FROM org_cal_outbox WHERE event_id=?", id) != int64(0) {
			t.Fatal("completion sent or queued a Google write")
		}
	}
	e.exec("UPDATE org_cal_events SET title='Revised' WHERE id=?", id)
	e.queue(id)
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"done": true}, e.officer()))
	e.syncOrg(6 * time.Minute)
	if got := lastWrite(t, f, "PATCH", "/calendars/internal/events/").Body["summary"]; got != "[Internal] Revised" {
		t.Fatalf("queued title: %v", got)
	}
}

func TestDeadlineDoneDuringPush(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	pause, entered := make(chan struct{}), make(chan struct{})
	f.pauseWrite, f.enteredWrite = pause, entered
	r := e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "kind": "deadline", "title": "Report", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true}, e.officer()))
	id := r.str("event", "id")
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		close(pause)
		t.Fatal("push did not start")
	}
	r = e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"done": true}, e.officer())
	close(pause)
	e.mustOK(r)
	e.srv.WaitBackground()
	if e.scalar("SELECT done FROM org_cal_events WHERE id=?", id) != int64(1) {
		t.Fatal("push cleared deadline completion")
	}
	if len(f.writes("POST", "/events")) != 1 || len(f.writes("PATCH", "/events")) != 0 || e.scalar("SELECT count(*) FROM org_cal_outbox WHERE event_id=?", id) != int64(0) {
		t.Fatal("completion replayed or retained the push")
	}
}

func TestDeadlineDonePulledTitle(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "kind": "deadline", "title": "Report", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true})
	title := strings.Repeat("x", 201)
	f.edit("internal", e.orgGoogleID(id), func(g *orgcal.Event) { g.Summary = title })
	e.syncOrg(6 * time.Minute)
	r := e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"done": true}, e.officer()))
	if r.str("event", "title") != title || r.at("event", "done") != true {
		t.Fatal(string(r.Raw))
	}
}

func TestDeadlineDoneAlone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "kind": "deadline", "title": "Report", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true})
	for _, body := range []map[string]any{{"done": true, "title": "Changed"}, {"done": nil}, {"done": "true"}} {
		if r := e.do("PATCH", "/api/orgcal/events/"+id, body, e.officer()); r.Status != 400 {
			t.Fatalf("invalid completion: %d", r.Status)
		}
	}
}

func TestDeadlineDoneAfterRollback(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Report", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true})
	e.exec("UPDATE org_cal_events SET done=1 WHERE id=?", id)
	r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-25&to=2026-11-26&cal=internal", e.officer()))
	if r.str("events", 0, "id") != id || r.at("events", 0, "done") != false {
		t.Error("meeting retained stale completion")
	}
	r = e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"kind": "deadline"}, e.officer()))
	if r.at("event", "done") != false {
		t.Error("completion returned after conversion")
	}
}
