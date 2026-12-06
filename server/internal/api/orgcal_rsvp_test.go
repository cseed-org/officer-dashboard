package api

import (
	"strings"
	"testing"
	"time"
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
