package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
)

// The org calendar queue keeps moving: one meeting Google or the dashboard refuses holds
// back only itself.

// queue makes event id due now, as an edit does.
func (e *testEnv) queue(id string) {
	e.t.Helper()
	e.exec(`INSERT INTO org_cal_outbox(event_id,revision) SELECT id,revision FROM org_cal_events WHERE id=?`, id)
}

// tooManyGuests gives event id a guest list over Google's limit and queues it: a push that
// fails every time.
func (e *testEnv) tooManyGuests(id string) {
	e.t.Helper()
	e.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<201) INSERT INTO org_cal_invitees(event_id,kind,ref) SELECT ?,'email','guest'||i||'@example.org' FROM n`, id)
	e.queue(id)
}

// passAfter moves the clock and runs one pass, which must end by itself.
func (e *testEnv) passAfter(d time.Duration) error {
	e.t.Helper()
	e.srv.WaitBackground()
	e.clock = e.clock.Add(d)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := e.srv.syncOrgCalendar(ctx)
	if ctx.Err() != nil {
		e.t.Fatal("the pass never finished")
	}
	return err
}

func (e *testEnv) syncProblem() bool {
	e.t.Helper()
	flag := e.mustOK(e.get("/api/orgcal/calendars", e.officer())).at("syncProblem") == true
	text := e.mustOK(e.get("/api/settings/org-google/status", e.owner())).at("lastSyncError") != nil
	if flag != text {
		e.t.Fatalf("syncProblem=%v but lastSyncError set=%v", flag, text)
	}
	return flag
}

func TestOrgFailingMeetingHoldsBackOnlyItself(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn, func(c *Config) { c.AppURL = "https://dash.example.org" })
	cal := calendarOfficer(t, e)
	other := e.meeting(map[string]any{"calendarKey": "internal", "title": "Other", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	big := e.meeting(map[string]any{"calendarKey": "internal", "title": "Big", "startsAt": "2026-11-25T18:00:00Z", "endsAt": "2026-11-25T19:00:00Z"})
	if e.syncProblem() {
		t.Fatal("a problem before anything failed")
	}
	e.tooManyGuests(big)
	f.edit("internal", e.orgGoogleID(other), func(g *orgcal.Event) { g.Summary = "[Internal] Renamed in Google" })
	e.exec(`DELETE FROM org_cal_channels WHERE calendar_ref='internal'`)
	_ = e.passAfter(6 * time.Minute)
	if got := e.scalar(`SELECT title FROM org_cal_events WHERE id=?`, other); got != "Renamed in Google" {
		t.Error("the Google edit to another meeting did not arrive:", got)
	}
	if c := e.onlyCopy(f, cal); c.Summary != "[Internal] Renamed in Google" {
		t.Error("the officer copy was not updated:", c.Summary)
	}
	if n := e.scalar(`SELECT count(*) FROM org_cal_channels WHERE calendar_ref='internal'`); n != int64(1) {
		t.Error("the push channel was not opened again")
	}
	if !e.syncProblem() {
		t.Error("the failure is not reported")
	}
	if r := e.mustOK(e.get("/api/settings/org-google/status", e.owner())); strings.Contains(strings.ToLower(r.str("lastSyncError")), "reconnect") {
		t.Error("advises reconnecting for one meeting:", r.str("lastSyncError"))
	}
	// A meeting saved right after it goes out now, and the warning stays while the failed
	// one waits for its retry.
	next := e.meeting(map[string]any{"calendarKey": "internal", "title": "Next", "startsAt": "2026-11-26T18:00:00Z", "endsAt": "2026-11-26T19:00:00Z"})
	if e.scalar(`SELECT google_event_id FROM org_cal_events WHERE id=?`, next) == nil {
		t.Error("another meeting waits for the failing one")
	}
	if e.scalar(`SELECT next_attempt_at>? FROM org_cal_outbox WHERE event_id=?`, e.clock.UnixMilli(), big) != int64(1) {
		t.Fatal("the failing meeting is not backing off")
	}
	if !e.syncProblem() {
		t.Error("the warning went away while the meeting is still unsent")
	}
	// Fixing the meeting sends it and clears the warning.
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+big, map[string]any{"invitees": []any{}}, e.officer()))
	e.srv.WaitBackground()
	if e.scalar(`SELECT count(*) FROM org_cal_outbox`) != int64(0) || e.syncProblem() {
		t.Error("the fixed meeting did not clear the problem")
	}
}

// The second drain of a pass (what the pull queued) follows the same rule.
func TestOrgFailingMeetingAfterThePullHoldsBackOnlyItself(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, func(c *Config) { c.AppURL = "https://dash.example.org" })
	ev := e.newEvent("Demo night")
	e.mustOK(e.do("PATCH", "/api/events/"+ev, map[string]any{"status": "published"}, e.officer()))
	e.srv.WaitBackground()
	id := "event-" + ev
	e.tooManyGuests(id)
	e.exec(`DELETE FROM org_cal_outbox WHERE event_id=?`, id) // only the pull queues it
	f.edit("events", e.orgGoogleID(id), func(g *orgcal.Event) { g.Summary = "Changed by hand" })
	e.exec(`DELETE FROM org_cal_channels WHERE calendar_ref='internal'`)
	_ = e.passAfter(6 * time.Minute)
	if e.scalar(`SELECT attempts FROM org_cal_outbox WHERE event_id=?`, id) != int64(1) {
		t.Fatal("the re-push did not fail in this pass")
	}
	if n := e.scalar(`SELECT count(*) FROM org_cal_channels WHERE calendar_ref='internal'`); n != int64(1) {
		t.Error("the push channel was not opened again")
	}
	if !e.srv.orgRetryAt.IsZero() {
		t.Error("the whole sync backs off for one meeting")
	}
	if !e.syncProblem() {
		t.Error("the failure is not reported")
	}
}

// Token and network failures are about the whole pass: it stops at once and backs off.
func TestOrgPassStopsOnTokenAndNetworkFailures(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"token", "network"} {
		t.Run(kind, func(t *testing.T) {
			e, f := orgGoogleEnv(t)
			a := e.meeting(map[string]any{"calendarKey": "internal", "title": "A", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"})
			b := e.meeting(map[string]any{"calendarKey": "internal", "title": "B", "startsAt": "2026-11-25T18:00:00Z", "endsAt": "2026-11-25T19:00:00Z"})
			e.queue(a)
			e.queue(b)
			if kind == "token" {
				f.mu.Lock()
				f.failWith = 401
				f.mu.Unlock()
			} else {
				e.srv.cfg.Google.APIBase = "http://127.0.0.1:1"
			}
			f.clear()
			if err := e.passAfter(6 * time.Minute); err == nil {
				t.Fatal("not reported")
			}
			if n := len(f.writes("GET", "/calendars/external/events")); n != 0 {
				t.Error("pulled after the pass was lost")
			}
			if n := e.scalar(`SELECT sum(attempts) FROM org_cal_outbox`); n != int64(1) {
				t.Error("kept sending after the pass was lost:", n)
			}
			if n := e.scalar(`SELECT count(*) FROM org_cal_outbox`); n != int64(2) {
				t.Error("meetings still waiting:", n)
			}
			if n := len(f.writes("PATCH", "/events/")); kind == "token" && n != 1 {
				t.Error("writes after the token was refused:", n)
			}
			if !e.srv.orgRetryAt.After(e.clock) {
				t.Error("no backoff")
			}
			if !e.syncProblem() {
				t.Error("the failure is not reported")
			}
			r := e.mustOK(e.get("/api/settings/org-google/status", e.owner()))
			if r.at("needsReconnect") != (kind == "token") {
				t.Error(string(r.Raw))
			}
		})
	}
}

// Google's usage limit still holds the failed write back for an hour, while pulls go on.
func TestOrgQuotaHoldbackKeepsPulling(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	a := e.meeting(map[string]any{"calendarKey": "internal", "title": "A", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"})
	b := e.meeting(map[string]any{"calendarKey": "internal", "title": "B", "startsAt": "2026-11-25T18:00:00Z", "endsAt": "2026-11-25T19:00:00Z"})
	e.queue(a)
	f.mu.Lock()
	f.failWith, f.failWithReason = 403, "quotaExceeded"
	f.mu.Unlock()
	f.edit("internal", e.orgGoogleID(b), func(g *orgcal.Event) { g.Location = "Room 2" })
	_ = e.passAfter(6 * time.Minute)
	if !e.srv.orgQuotaHeld() || e.scalar(`SELECT next_attempt_at FROM org_cal_outbox WHERE event_id=?`, a) != e.clock.Add(time.Hour).UnixMilli() {
		t.Error("the refused write is not held back for an hour")
	}
	if got := e.scalar(`SELECT location FROM org_cal_events WHERE id=?`, b); got != "Room 2" {
		t.Error("the pull stopped:", got)
	}
}

// After any of Google's usage limits nothing more is sent for an hour: not the meetings behind
// the refused one, nor one saved meanwhile. Then all go out.
func TestOrgQuotaHoldbackHoldsEveryPush(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"quotaExceeded", "rateLimitExceeded"} {
		t.Run(reason, func(t *testing.T) {
			e, f := orgGoogleEnv(t)
			body := map[string]any{"calendarKey": "internal", "title": "A", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"}
			a, b := e.meeting(body), e.meeting(body)
			e.queue(a)
			e.queue(b)
			f.mu.Lock()
			f.failWith, f.failWithReason = 403, reason
			f.mu.Unlock()
			f.clear()
			_ = e.passAfter(time.Second)
			e.meeting(body)
			_ = e.passAfter(30 * time.Minute)
			if n := len(f.writes("PATCH", "/calendars/internal/events/")) + len(f.writes("POST", "/calendars/internal/events")); n != 1 {
				t.Error("writes during the holdback:", n)
			}
			if got := e.scalar(`SELECT group_concat(attempts) FROM (SELECT attempts FROM org_cal_outbox ORDER BY attempts)`); got != "0,0,1" {
				t.Error("attempts of the waiting meetings:", got)
			}
			if err := e.passAfter(time.Hour); err != nil {
				t.Fatal(err)
			}
			if n := e.scalar(`SELECT count(*) FROM org_cal_outbox`); n != int64(0) {
				t.Error("still waiting after the holdback:", n)
			}
		})
	}
}

func TestOrgInviteeEmailsAreChecked(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	body := func(ref string) map[string]any {
		return map[string]any{"calendarKey": "internal", "title": "Guests", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "email", "ref": ref}}}
	}
	for _, ref := range []string{"@", "bob@", "@example.org", "bob@localhost", "bob smith@example.org", "a@example.org,b@example.org"} {
		if r := e.post("/api/orgcal/events", body(ref), e.officer()); r.Status != 400 || !strings.Contains(string(r.Raw), "Invalid invitee email") {
			t.Errorf("%q: %d %s", ref, r.Status, r.Raw)
		}
	}
	for _, ref := range []string{"bob@example.org", "Bob.Smith+club@mail.example.co.uk", " bob@example.org "} {
		e.mustOK(e.post("/api/orgcal/events", body(ref), e.officer()))
	}
}
