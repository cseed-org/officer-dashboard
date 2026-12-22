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
)

// GET /api/orgcal/calendars tells every officer whether Google sync is live, without the
// leadership-only account email or error text (#98 follow-up review N-1).
func orgCalendarFlags(t *testing.T, e *testEnv) (connected, problem any, r reply) {
	t.Helper()
	r = e.mustOK(e.get("/api/orgcal/calendars", e.officer()))
	if strings.Contains(string(r.Raw), "org@example.org") || strings.Contains(string(r.Raw), "lastSyncError") {
		t.Fatalf("calendars leaked leadership status: %s", r.Raw)
	}
	return r.at("googleConnected"), r.at("syncProblem"), r
}

func TestOrgCalendarsGoogleNeverConnected(t *testing.T) {
	e := newEnv(t)
	if c, p, r := orgCalendarFlags(t, e); c != false || p != false {
		t.Fatal(string(r.Raw))
	}
}

func TestOrgCalendarsGoogleConnected(t *testing.T) {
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

// A calendar deleted in Google is reported while the others go on. Only a person's Reconnect
// makes it again: a 404 may be temporary.
func TestOrgCalendarDeletedInGoogle(t *testing.T) {
	e, f := orgGoogleEnv(t)
	inside := e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"})
	outside := e.meeting(map[string]any{"calendarKey": "external", "title": "Sponsor call", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"})
	e.syncOrg(0)
	leader := e.as("user-leadership")
	missing := func(cal string) {
		f.mu.Lock()
		f.missing = cal
		f.mu.Unlock()
	}
	reported := func(when string, want bool) {
		t.Helper()
		r := e.mustOK(e.get("/api/settings/org-google/status", leader))
		if got := strings.HasPrefix(r.str("lastSyncError"), "Internal Meetings can't be found in Google."); got != want {
			t.Fatalf("%s: reported %v, want %v: %s", when, got, want, r.Raw)
		}
	}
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
	r := e.get("/api/settings/org-google/connect", leader)
	u, _ := url.Parse(r.Header.Get("Location"))
	leader.cookies = (&http.Response{Header: r.Header}).Cookies()
	expectStatus(t, "callback", e.get("/auth/org-google/callback?state="+url.QueryEscape(u.Query().Get("state"))+"&code=code", leader), 302)
	e.srv.WaitBackground()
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
