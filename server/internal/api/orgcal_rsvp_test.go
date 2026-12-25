package api

import (
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// Guests' answers come back from Google and are never overwritten by a dashboard write.

func TestOrgRSVPRoundTripRefreshesTheGuestList(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
				e.syncOrg(3 * time.Minute) // a failed job backs off alone: the pass goes on
				if e.scalar(`SELECT attempts||' '||(last_error LIKE 'guest list refresh%') FROM org_cal_outbox WHERE event_id=?`, id) != "1 1" {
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
	t.Parallel()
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
	t.Parallel()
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

// refreshQueued is a meeting whose guest list refresh waits after its title was changed in
// Google and pulled.
func refreshQueued(t *testing.T) (*testEnv, *orgFake, string, string) {
	t.Helper()
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Weekly sync", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true,
		"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	gid := e.orgGoogleID(id)
	f.rsvp("internal", gid, "priya@example.org", "accepted")
	f.edit("internal", gid, func(g *orgcal.Event) { g.Summary = "[Internal] First rename" })
	e.syncOrg(6 * time.Minute)
	f.clear()
	return e, f, id, gid
}

// The first pass after a start checks every meeting's guest list and makes every job due: an
// edit or deletion made in Google since the last pull is still kept.
func TestOrgRSVPRefreshOverARestart(t *testing.T) {
	t.Parallel()
	restart := func(e *testEnv) {
		e.exec(`UPDATE org_cal_outbox SET next_attempt_at=0`)
		e.srv.orgInvitesChecked, e.srv.orgNextPull = false, time.Time{}
		for _, d := range []time.Duration{0, 3 * time.Minute, 6 * time.Minute, 3 * time.Minute} {
			e.syncOrg(d)
		}
	}
	t.Run("edited", func(t *testing.T) {
		e, f, _, gid := refreshQueued(t)
		f.edit("internal", gid, func(g *orgcal.Event) { g.Summary = "[Internal] Second rename" })
		restart(e)
		if g, _ := f.event("internal", gid); g.Summary != "[Internal] Second rename" || !strings.Contains(g.Description, "Going (1): Priya Shah") {
			t.Fatalf("Google has %q: %q", g.Summary, g.Description)
		}
		for _, w := range f.writes("PATCH", gid) {
			if w.Query != "sendUpdates=none" {
				t.Fatal("the refresh emailed people:", w.Query)
			}
		}
	})
	t.Run("deleted", func(t *testing.T) {
		e, f, id, gid := refreshQueued(t)
		f.edit("internal", gid, func(g *orgcal.Event) { g.Status = "cancelled" })
		restart(e)
		if n := len(f.writes("PATCH", gid)) + len(f.writes("POST", "/calendars/internal/events")); n != 0 || e.scalar(`SELECT deleted_at IS NOT NULL FROM org_cal_events WHERE id=?`, id) != int64(1) {
			t.Fatal("a meeting deleted in Google came back; writes:", n)
		}
	})
}

// A full resync that no longer lists the meeting drops its refresh: nothing is deleted in Google.
func TestOrgRSVPRefreshEndsWithAFullResync(t *testing.T) {
	t.Parallel()
	e, f, id, gid := refreshQueued(t)
	f.mu.Lock()
	f.events["internal"] = nil
	f.mu.Unlock()
	e.exec(`DELETE FROM org_cal_sync_state WHERE calendar_key='internal'`)
	e.srv.orgNextPull = time.Time{}
	e.syncOrg(0)
	if e.scalar(`SELECT deleted_at IS NOT NULL FROM org_cal_events WHERE id=?`, id) != int64(1) || e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id) != int64(0) {
		t.Fatal("the meeting or its refresh is still there")
	}
	e.syncOrg(3 * time.Minute)
	if w := f.writes("DELETE", gid); len(w) != 0 {
		t.Fatal("deleted in Google:", w)
	}
}

// A row without an etag has nothing to compare Google's copy with: its refresh is sent, it
// doesn't wait for a pull.
func TestOrgRSVPRefreshWithoutAnEtagIsSent(t *testing.T) {
	t.Parallel()
	e, f, id, gid := refreshQueued(t)
	e.exec(`UPDATE org_cal_events SET google_etag=NULL WHERE id=?`, id)
	e.srv.orgNextPull = e.clock.Add(time.Hour)
	e.syncOrg(3 * time.Minute)
	if w := f.writes("PATCH", gid); len(w) != 1 || w[0].Query != "sendUpdates=none" || e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id) != int64(0) {
		t.Fatalf("the refresh still waits; writes: %+v", w)
	}
}

// Repairing a locked calendar's copy is no guest list refresh, also when one was queued before.
func TestOrgRepairIsNoRefresh(t *testing.T) {
	t.Parallel()
	e, _ := orgGoogleEnv(t)
	id := "event-" + e.newEvent("Demo night")
	e.srv.WaitBackground()
	for i, at := range []int64{0, e.clock.UnixMilli(), 0} {
		if i < 2 {
			e.exec(`DELETE FROM org_cal_outbox`)
		}
		var refresh bool
		if err := e.srv.db.Write(t.Context(), func(q *store.Queries) (err error) {
			if err = q.EnqueueOrgEventAt(t.Context(), id, at); err == nil {
				refresh, err = q.OrgRefreshQueued(t.Context(), id)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if refresh != (at > 0) {
			t.Errorf("step %d: refresh = %v", i, refresh)
		}
	}
}

// Someone who joins the team while a refresh waits is invited, and the team stays invited.
func TestOrgRSVPRefreshDoesNotHoldBackTheRoster(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	team := e.scalar(`SELECT subteam_id FROM officer_subteams WHERE user_id='user-priya' LIMIT 1`).(string)
	e.exec(`DELETE FROM officer_subteams WHERE subteam_id=? AND user_id<>'user-priya'`, team)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Team sync", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z",
		"invitees": []any{map[string]any{"kind": "subteam", "ref": team}}})
	gid := e.orgGoogleID(id)
	f.rsvp("internal", gid, "priya@example.org", "accepted")
	e.syncOrg(6 * time.Minute)
	if e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id) != int64(1) {
		t.Fatal("no refresh queued")
	}
	e.exec(`INSERT INTO officer_subteams(user_id,subteam_id) VALUES('user-director',?)`, team)
	f.rsvp("internal", gid, "priya@example.org", "declined")
	e.srv.orgNextPull = time.Time{}
	e.syncOrg(0)
	e.syncOrg(3 * time.Minute)
	if !f.invited("internal", gid, userEmail(t, e, "user-director")) {
		t.Error("the new member was not invited")
	}
	if e.scalar(`SELECT count(*) FROM org_cal_invitees WHERE event_id=? AND kind='subteam'`, id) != int64(1) {
		t.Error("the team is no longer invited")
	}
}

// Another Google account gets every meeting anew: one that had a refresh queued is no refresh
// any more, so a failed insert keeps it.
func TestOrgRSVPRefreshOverAnAccountChange(t *testing.T) {
	t.Parallel()
	e, f, id, _ := refreshQueued(t)
	if err := e.db.Write(t.Context(), func(q *store.Queries) error { return q.ResetOrgGoogle(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE org_calendars SET google_calendar_id=key`)
	f.mu.Lock()
	f.events["internal"] = nil
	f.failWith, f.failWithReason = 403, "rateLimitExceeded"
	f.mu.Unlock()
	e.srv.orgNextPull = time.Time{}
	e.syncOrg(0)
	if f.failWith != 0 || len(f.writes("GET", "/calendars/internal/events")) == 0 {
		t.Fatal("no failed insert or no pull")
	}
	if e.scalar(`SELECT deleted_at IS NULL FROM org_cal_events WHERE id=?`, id) != int64(1) {
		t.Fatal("the meeting was deleted")
	}
	e.syncOrg(2 * time.Hour)
	if _, ok := f.event("internal", e.orgGoogleID(id)); !ok {
		t.Fatal("not inserted on the retry")
	}
}
