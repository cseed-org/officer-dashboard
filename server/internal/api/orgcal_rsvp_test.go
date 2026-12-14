package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
)

// Guests' answers come back from Google and are never overwritten by a dashboard write.

func TestOrgRSVPRoundTripRefreshesTheGuestList(t *testing.T) {
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Weekly sync", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z",
		"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "guest@example.org"}}})
	gid := e.orgGoogleID(id)
	f.rsvp("internal", gid, "priya@example.org", "accepted")
	f.clear()
	e.syncOrg(6 * time.Minute) // the pull stores the answer
	if s, _ := e.scalar(`SELECT attendee_status FROM org_cal_events WHERE id=?`, id).(string); !strings.Contains(s, `"priya@example.org":"accepted"`) {
		t.Fatal("answer not stored:", s)
	}
	if len(f.writes("PATCH", gid)) != 0 {
		t.Fatal("the guest list refresh must wait for a burst of answers to settle")
	}
	e.syncOrg(3 * time.Minute)
	w := lastWrite(t, f, "PATCH", gid)
	if w.Query != "sendUpdates=none" {
		t.Fatal("a guest list refresh emailed people:", w.Query)
	}
	g, _ := f.event("internal", gid)
	if !strings.Contains(g.Description, "Going (1): Priya Shah\nNo reply (1): guest@example.org") {
		t.Fatalf("block not refreshed: %q", g.Description)
	}
	for _, a := range g.Attendees {
		if a.Email == "priya@example.org" && a.ResponseStatus != "accepted" {
			t.Fatal("the refresh reset the answer")
		}
	}
	// The refresh's own write is not news on the next pull.
	f.clear()
	e.syncOrg(6 * time.Minute)
	if len(f.writes("PATCH", gid)) != 0 {
		t.Fatal("refresh loop")
	}
}

// The bug this design fixes: an answer given after the last pull must survive an edit.
func TestOrgRSVPEditKeepsAnAnswerGivenSinceTheLastPull(t *testing.T) {
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z",
		"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	gid := e.orgGoogleID(id)
	f.rsvp("internal", gid, "priya@example.org", "declined") // no pull since
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"title": "Planning (moved room)"}, e.officer()))
	e.srv.WaitBackground()
	w := lastWrite(t, f, "PATCH", gid)
	if w.IfMatch == "" {
		t.Fatal("the edit was not conditional")
	}
	for _, a := range w.Body["attendees"].([]any) {
		if m := a.(map[string]any); m["email"] == "priya@example.org" && m["responseStatus"] != "declined" {
			t.Fatal("the edit overwrote the answer:", m)
		}
	}
	g, _ := f.event("internal", gid)
	if g.Summary != "[Internal] Planning (moved room)" || g.Attendees[0].ResponseStatus != "declined" {
		t.Fatal(g.Summary, g.Attendees)
	}
}

func TestOrgRSVPAnswerBetweenReadAndWriteRetries(t *testing.T) {
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z",
		"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	gid := e.orgGoogleID(id)
	answered := false
	f.mu.Lock()
	f.onPatch = func(cal, gidPatched string) { // the fake's lock is held
		if answered || gidPatched != gid {
			return
		}
		answered = true
		i := f.find(cal, gidPatched)
		f.events[cal][i].Attendees[0].ResponseStatus = "tentative"
		f.events[cal][i].ETag = f.nextETag()
	}
	f.mu.Unlock()
	f.clear()
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"location": "Room 2"}, e.officer()))
	e.srv.WaitBackground()
	if n := len(f.writes("PATCH", gid)); n != 2 {
		t.Fatalf("want one 412 and one retry, got %d PATCHes", n)
	}
	g, _ := f.event("internal", gid)
	if g.Location != "Room 2" || g.Attendees[0].ResponseStatus != "tentative" {
		t.Fatal("lost a change:", g.Location, g.Attendees)
	}
}

// An edit made in Google while only a guest list refresh is queued is kept, whether the pull or
// the refresh meets it first, and the refresh emails nobody.
func TestOrgRSVPRefreshKeepsAnEditMadeInGoogle(t *testing.T) {
	for _, c := range []struct {
		name string
		// between runs after the edit in Google, before the refresh is due.
		between func(e *testEnv)
	}{
		{"pulled before the refresh", func(e *testEnv) { e.srv.orgNextPull = time.Time{}; e.syncOrg(30 * time.Second) }},
		{"refreshed before the pull", func(*testEnv) {}},
		{"after a failed refresh", func(*testEnv) {}},
		{"after a retry of every job", func(e *testEnv) {
			e.exec(`UPDATE org_cal_outbox SET next_attempt_at=0`) // what RetryOrgJobs does at startup and hourly
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, f := orgGoogleEnv(t)
			id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Weekly sync", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true,
				"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
			gid := e.orgGoogleID(id)
			f.rsvp("internal", gid, "priya@example.org", "accepted")
			e.syncOrg(6 * time.Minute) // stores the answer, queues the refresh
			if n := e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id); n != int64(1) {
				t.Fatal("no refresh queued:", n)
			}
			if c.name == "after a failed refresh" {
				f.mu.Lock()
				f.failWith, f.failWithReason = 503, "backendError"
				f.mu.Unlock()
				e.clock = e.clock.Add(3 * time.Minute)
				if e.srv.syncOrgCalendar(context.Background()) == nil {
					t.Fatal("the refresh didn't fail")
				}
			}
			f.edit("internal", gid, func(g *orgcal.Event) { g.Summary, g.Location = "[Internal] Renamed in Google", "Room 9" })
			f.clear()
			c.between(e)
			e.syncOrg(3 * time.Minute)
			e.syncOrg(6 * time.Minute)
			e.syncOrg(3 * time.Minute)
			g, _ := f.event("internal", gid)
			if g.Summary != "[Internal] Renamed in Google" || g.Location != "Room 9" || !strings.Contains(g.Description, "Going (1): Priya Shah") {
				t.Fatalf("Google has %q at %q: %q", g.Summary, g.Location, g.Description)
			}
			if got := e.scalar(`SELECT title||' at '||location FROM org_cal_events WHERE id=?`, id); got != "Renamed in Google at Room 9" {
				t.Fatal("the dashboard has", got)
			}
			if n := e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id); n != int64(0) {
				t.Fatal("the refresh is still queued:", n)
			}
			for _, w := range f.writes("PATCH", gid) {
				if w.Query != "sendUpdates=none" {
					t.Fatal("the refresh emailed people:", w.Query)
				}
			}
		})
	}
}

// A meeting cancelled in Google while a refresh is queued stays cancelled.
func TestOrgRSVPRefreshDoesNotReviveADeletedMeeting(t *testing.T) {
	for _, pullFirst := range []bool{true, false} {
		e, f := orgGoogleEnv(t)
		id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Weekly sync", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z",
			"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
		gid := e.orgGoogleID(id)
		f.rsvp("internal", gid, "priya@example.org", "accepted")
		e.syncOrg(6 * time.Minute)
		f.edit("internal", gid, func(g *orgcal.Event) { g.Status = "cancelled" })
		f.clear()
		if pullFirst {
			e.srv.orgNextPull = time.Time{}
		}
		e.syncOrg(30 * time.Second)
		e.syncOrg(3 * time.Minute)
		e.syncOrg(6 * time.Minute)
		if n := len(f.writes("PATCH", gid)) + len(f.writes("POST", "/calendars/internal/events")); n != 0 {
			t.Fatalf("pull first %v: wrote a cancelled meeting back %d times", pullFirst, n)
		}
		if e.scalar(`SELECT deleted_at IS NOT NULL FROM org_cal_events WHERE id=?`, id) != int64(1) {
			t.Fatalf("pull first %v: still on the dashboard", pullFirst)
		}
	}
}

// A dashboard edit still wins over an edit made in Google before it was sent.
func TestOrgRSVPDashboardEditStillWinsOverGoogle(t *testing.T) {
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Weekly sync", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z",
		"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	gid := e.orgGoogleID(id)
	f.rsvp("internal", gid, "priya@example.org", "accepted")
	e.syncOrg(6 * time.Minute)
	f.edit("internal", gid, func(g *orgcal.Event) { g.Summary = "[Internal] Renamed in Google" })
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"title": "Renamed here"}, e.officer()))
	e.syncOrg(6 * time.Minute)
	if g, _ := f.event("internal", gid); g.Summary != "[Internal] Renamed here" {
		t.Fatal(g.Summary)
	}
}
