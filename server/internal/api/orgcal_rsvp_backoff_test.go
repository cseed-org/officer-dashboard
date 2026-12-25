package api

import (
	"testing"
	"time"
)

// publishedEventWithFailingWrite returns a published Event (a locked calendar, so new
// answers schedule a guest-list refresh) whose next write is failing: the outbox row is
// what FailOrgJob leaves after three tries, due again in an hour.
func publishedEventWithFailingWrite(t *testing.T) (*testEnv, *orgFake, string, string, int64) {
	e, f := orgGoogleEnv(t)
	ev := e.newEvent("Demo night")
	e.mustOK(e.do("PATCH", "/api/events/"+ev, map[string]any{"status": "published"}, e.officer())) // drafts invite nobody
	e.srv.WaitBackground()
	id := "event-" + ev
	gid := e.orgGoogleID(id)
	retry := e.clock.Add(time.Hour).UnixMilli()
	e.exec(`INSERT INTO org_cal_outbox(event_id,revision,attempts,next_attempt_at,last_error) SELECT id,revision,3,?,'quotaExceeded' FROM org_cal_events WHERE id=?`, retry, id)
	return e, f, id, gid, retry
}

// Review F-1: while a write is failing (Google 5xx, or the one-hour quota holdback), new
// answers keep its schedule, attempts and error instead of re-arming it every two minutes.
func TestOrgRSVPRefreshKeepsAFailingJobsBackoff(t *testing.T) {
	t.Parallel()
	e, f, id, gid, retry := publishedEventWithFailingWrite(t)
	for i, status := range []string{"accepted", "tentative", "declined"} {
		f.rsvp("events", gid, "priya@example.org", status)
		f.clear()
		e.syncOrg(6 * time.Minute)
		if s, _ := e.scalar(`SELECT attendee_status FROM org_cal_events WHERE id=?`, id).(string); s == "" {
			t.Fatalf("answer %d was not stored", i+1)
		}
		if got := e.scalar(`SELECT attempts FROM org_cal_outbox WHERE event_id=?`, id); got != int64(3) {
			t.Fatalf("answer %d reset the attempts: %v", i+1, got)
		}
		if got := e.scalar(`SELECT next_attempt_at FROM org_cal_outbox WHERE event_id=?`, id); got != retry {
			t.Fatalf("answer %d rescheduled the retry: %v, want %d", i+1, got, retry)
		}
		if got := e.scalar(`SELECT last_error FROM org_cal_outbox WHERE event_id=?`, id); got != "quotaExceeded" {
			t.Fatalf("answer %d cleared the error: %v", i+1, got)
		}
		if n := len(f.writes("PATCH", gid)); n != 0 {
			t.Fatalf("answer %d made the failing job retry early (%d writes)", i+1, n)
		}
	}
	// When the retry comes due, one write carries the latest guest list and clears the job.
	e.syncOrg(time.Hour)
	if n := len(f.writes("PATCH", gid)); n != 1 {
		t.Fatalf("want one write at the retry, got %d", n)
	}
	if got := e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id); got != int64(0) {
		t.Fatal("the job was not cleared after the retry")
	}
}

// A changed revision is new work: the refresh resets the schedule and attempts.
func TestOrgRSVPRefreshResetsBackoffForANewRevision(t *testing.T) {
	t.Parallel()
	e, f, id, gid, _ := publishedEventWithFailingWrite(t)
	e.exec(`UPDATE org_cal_events SET revision=revision+1 WHERE id=?`, id)
	f.rsvp("events", gid, "priya@example.org", "accepted")
	e.syncOrg(6 * time.Minute)
	if got := e.scalar(`SELECT attempts FROM org_cal_outbox WHERE event_id=?`, id); got != int64(0) {
		t.Fatal("a new revision keeps the old attempts:", got)
	}
	if got, want := e.scalar(`SELECT next_attempt_at FROM org_cal_outbox WHERE event_id=?`, id), e.clock.Add(orgRSVPRefreshDelay).UnixMilli(); got != want {
		t.Fatalf("a new revision is due after the refresh delay: %v, want %d", got, want)
	}
	if got := e.scalar(`SELECT last_error FROM org_cal_outbox WHERE event_id=?`, id); got != nil {
		t.Fatal("a new revision keeps the old error:", got)
	}
	if got, want := e.scalar(`SELECT revision FROM org_cal_outbox WHERE event_id=?`, id), e.scalar(`SELECT revision FROM org_cal_events WHERE id=?`, id); got != want {
		t.Fatalf("the job must send the latest revision: %v, want %v", got, want)
	}
}

// Without a failure, the refresh still waits for the burst of answers to settle.
func TestOrgRSVPRefreshWaitsForTheBurst(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	ev := e.newEvent("Demo night")
	e.mustOK(e.do("PATCH", "/api/events/"+ev, map[string]any{"status": "published"}, e.officer()))
	e.srv.WaitBackground()
	id := "event-" + ev
	f.rsvp("events", e.orgGoogleID(id), "priya@example.org", "accepted")
	e.syncOrg(6 * time.Minute)
	if got, want := e.scalar(`SELECT next_attempt_at FROM org_cal_outbox WHERE event_id=?`, id), e.clock.Add(orgRSVPRefreshDelay).UnixMilli(); got != want {
		t.Fatalf("refresh scheduled at %v, want %d", got, want)
	}
	if got := e.scalar(`SELECT attempts FROM org_cal_outbox WHERE event_id=?`, id); got != int64(0) {
		t.Fatal("a fresh refresh has no attempts:", got)
	}
}
