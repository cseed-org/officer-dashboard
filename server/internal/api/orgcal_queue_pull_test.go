package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// A push Google applied without confirming it, or a move whose update was then refused: the
// pull brings in other changes but no second row, and the next edit, move or delete reaches
// the one Google copy, also when no pull ran in between.
func TestOrgUnconfirmedPush(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"lost insert", "lost move", "refused update"} {
		for _, next := range []string{"edit", "move", "delete"} {
			for _, pull := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s, %s, pull=%v", failure, next, pull), func(t *testing.T) {
					e, f := orgGoogleEnv(t)
					other := e.meeting(map[string]any{"calendarKey": "external", "title": "Other", "startsAt": "2026-11-25T18:00:00Z", "endsAt": "2026-11-25T19:00:00Z"})
					f.edit("external", e.orgGoogleID(other), func(g *orgcal.Event) { g.Location = "Room 2" })
					wait := time.Minute
					if pull {
						wait = 6 * time.Minute
					}
					body := map[string]any{"calendarKey": "internal", "title": "Moving", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"}
					at, away := "internal", "external"
					var id string
					if failure == "lost insert" {
						e.clock = e.clock.Add(wait)
						f.mu.Lock()
						f.lostInsert = "error"
						f.mu.Unlock()
						id = e.meeting(body)
					} else {
						at, away = away, at
						id = e.meeting(body)
						ev, err := e.db.Read().OrgEvent(context.Background(), id)
						if err != nil {
							t.Fatal(err)
						}
						ev.CalendarKey = at
						for i := 0; i < 201 && failure == "refused update"; i++ {
							ev.Invitees = append(ev.Invitees, store.OrgInvitee{Kind: "email", Ref: fmt.Sprintf("guest%d@example.org", i)})
						}
						if err := e.saveOrgEvent(*ev, true); err != nil {
							t.Fatal(err)
						}
						f.mu.Lock()
						f.lostMove = failure == "lost move"
						f.mu.Unlock()
						if err := e.passAfter(wait); err != nil {
							t.Error("the pass failed:", err)
						}
					}
					if e.scalar(`SELECT attempts FROM org_cal_outbox WHERE event_id=?`, id) != int64(1) {
						t.Fatal("want one failed push")
					}
					if got := e.scalar(`SELECT location FROM org_cal_events WHERE id=?`, other); (got == "Room 2") != pull {
						t.Error("the other meeting's place:", got)
					}
					if n := e.scalar(`SELECT count(*) FROM org_cal_events WHERE title LIKE '%Moving%'`); n != int64(1) {
						t.Error("rows:", n)
					}

					switch next {
					case "edit":
						e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{}}, e.officer()))
					case "move":
						at = away
						e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"calendarKey": at, "invitees": []any{}}, e.officer()))
					case "delete":
						at = ""
						e.mustOK(e.do("DELETE", "/api/orgcal/events/"+id, nil, e.officer()))
					}
					e.srv.WaitBackground()
					if n := e.scalar(`SELECT count(*) FROM org_cal_outbox`); n != int64(0) {
						t.Error("still waiting:", n)
					}
					f.mu.Lock()
					defer f.mu.Unlock()
					for _, cal := range []string{"internal", "external"} {
						copies, want := 0, 0
						for _, g := range f.events[cal] {
							if strings.Contains(g.Summary, "Moving") {
								copies++
							}
						}
						if cal == at {
							want = 1
						}
						if copies != want {
							t.Errorf("copies on %s: %d, want %d", cal, copies, want)
						}
					}
				})
			}
		}
	}
}

// Google ids are unique per calendar only: a confirmed copy whose push waits doesn't hide
// another calendar's event with the same id.
func TestOrgPullSameGoogleIDOnTwoCalendars(t *testing.T) {
	t.Parallel()
	for waiting, edited := range map[string]string{"internal": "external", "external": "internal"} {
		t.Run(waiting+" waits", func(t *testing.T) {
			e, f := orgGoogleEnv(t)
			ids := map[string]string{}
			for _, cal := range []string{"internal", "external"} {
				ids[cal] = e.meeting(map[string]any{"calendarKey": cal, "title": "Plan", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"})
			}
			gid := e.orgGoogleID(ids[waiting])
			f.edit(edited, e.orgGoogleID(ids[edited]), func(g *orgcal.Event) { g.ID, g.Location = gid, "Room 2" })
			e.exec(`UPDATE org_cal_events SET google_event_id=? WHERE id=?`, gid, ids[edited])
			e.queue(ids[waiting])
			e.exec(`UPDATE org_cal_outbox SET next_attempt_at=?`, e.clock.Add(time.Hour).UnixMilli())
			if err := e.passAfter(6 * time.Minute); err != nil {
				t.Fatal(err)
			}
			if got := e.scalar(`SELECT location FROM org_cal_events WHERE id=?`, ids[edited]); got != "Room 2" {
				t.Error("the other calendar's edit did not arrive:", got)
			}
		})
	}
}

// On a locked calendar a pull doesn't delete an insert that was never confirmed.
func TestOrgLockedPullKeepsAnUnconfirmedInsert(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	e.syncOrg(0)
	e.clock = e.clock.Add(6 * time.Minute) // the pull is due in the same pass
	f.clear()
	f.mu.Lock()
	f.lostInsert = "error"
	f.mu.Unlock()
	id := "event-" + e.newEvent("Plan")
	e.srv.WaitBackground()
	if e.scalar(`SELECT attempts FROM org_cal_outbox WHERE event_id=?`, id) != int64(1) || len(f.writes("GET", "/events")) == 0 {
		t.Fatal("want a failed insert and a pull in one pass")
	}
	if n := len(f.writes("DELETE", "/events/")); n != 0 {
		t.Error("deleted its own event")
	}
}

// A connection lost halfway through Google's answer ends the pass, like one lost before it.
func TestOrgPassStopsWhenAnAnswerIsCut(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	e.syncOrg(0)
	rows := e.scalar(`SELECT count(*) FROM org_cal_events`).(int64)
	for _, title := range []string{"A", "B"} {
		ev := store.OrgEvent{ID: "cut-" + title, CalendarKey: "internal", Title: title, SourceKind: "manual", StartsAt: strPtr("2026-11-24T18:00:00Z"), EndsAt: strPtr("2026-11-24T19:00:00Z"), CreatedAt: 1, UpdatedAt: 1}
		if err := e.saveOrgEvent(ev, true); err != nil {
			t.Fatal(err)
		}
	}
	f.clear()
	f.mu.Lock()
	f.lostInsert = "cut"
	f.mu.Unlock()
	if err := e.passAfter(6 * time.Minute); err == nil {
		t.Error("not reported")
	}
	if n := len(f.writes("POST", "/calendars/internal/events")); n != 1 {
		t.Error("inserts:", n)
	}
	if n := len(f.writes("GET", "/events")); n != 0 {
		t.Error("pulled after the connection was lost:", n)
	}
	if !e.srv.orgRetryAt.After(e.clock) || !e.syncProblem() {
		t.Error("no backoff, or not reported")
	}
	if err := e.passAfter(2 * time.Minute); err != nil {
		t.Error(err)
	}
	if n, left := e.scalar(`SELECT count(*) FROM org_cal_events`), e.scalar(`SELECT count(*) FROM org_cal_outbox`); n != rows+2 || left != int64(0) {
		t.Errorf("rows %v, still waiting %v", n, left)
	}
}

// What a pull finds on a locked calendar never shortens a failed push's wait.
func TestOrgLockedPullKeepsAFailedPushsRetry(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"drift", "instance", "missing", "deleted"} {
		t.Run(kind, func(t *testing.T) {
			e, f := orgGoogleEnv(t)
			id := "event-" + e.newEvent("Demo night")
			e.srv.WaitBackground()
			gid := e.orgGoogleID(id)
			e.queue(id)
			switch kind {
			case "deleted":
				e.exec(`UPDATE org_cal_events SET deleted_at=1 WHERE id=?`, id)
			case "drift":
				f.edit("events", gid, func(g *orgcal.Event) { g.Summary = "Changed by hand" })
			case "instance":
				f.mu.Lock()
				f.events["events"] = append(f.events["events"], orgcal.Event{ID: "one", ETag: f.nextETag(), Status: "confirmed", RecurringEventID: gid})
				f.mu.Unlock()
			case "missing":
				f.mu.Lock()
				f.events["events"], f.gone = nil, true
				f.mu.Unlock()
				e.exec(`DELETE FROM org_cal_sync_state WHERE calendar_key='internal'`) // the 410 is for Events
				e.exec(`DELETE FROM org_cal_sync_state WHERE calendar_key='external'`)
				e.exec(`DELETE FROM org_cal_sync_state WHERE calendar_key='programs'`)
			}
			f.clear()
			f.mu.Lock()
			f.failWith, f.failWithReason = 403, "quotaExceeded"
			f.mu.Unlock()
			if err := e.passAfter(6 * time.Minute); err != nil {
				t.Fatal(err)
			}
			if len(f.writes("GET", "/calendars/events/events")) == 0 {
				t.Fatal("no pull")
			}
			if n := len(f.writes("PATCH", "/calendars/events/")) + len(f.writes("POST", "/calendars/events/events")) + len(f.writes("DELETE", "/calendars/events/")); n != 1 {
				t.Error("writes during the quota holdback:", n)
			}
			if got := e.scalar(`SELECT attempts||'/'||next_attempt_at||'/'||(last_error LIKE '%quotaExceeded%') FROM org_cal_outbox WHERE event_id=?`, id); got != fmt.Sprintf("1/%d/1", e.clock.Add(time.Hour).UnixMilli()) {
				t.Error("the waiting push changed:", got)
			}
		})
	}
}

// The organizer's change to an invitation isn't lost while a guest add waits, even when the
// retry has nothing left to send.
func TestOrgInboundOrganizerChangesWhileAGuestAddWaits(t *testing.T) {
	t.Parallel()
	e, f, gid, id := waitingGuestAdd(t)
	e.exec(`UPDATE org_cal_outbox SET next_attempt_at=?`, e.clock.Add(time.Hour).UnixMilli()) // the pull comes first
	f.mu.Lock()
	f.incremental = true
	f.mu.Unlock()
	f.edit("primary", gid, func(g *orgcal.Event) {
		g.Start.DateTime, g.End.DateTime = "2026-11-21T10:00:00-08:00", "2026-11-21T11:00:00-08:00"
		g.Attendees = append(g.Attendees, orgcal.Attendee{Email: "priya@example.org", ResponseStatus: "needsAction"})
	})
	f.clear()
	for _, d := range []time.Duration{6 * time.Minute, 2 * time.Hour} {
		if err := e.passAfter(d); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(f.writes("PATCH", "/calendars/primary")); n != 0 || e.scalar(`SELECT count(*) FROM org_cal_outbox`) != int64(0) {
		t.Error("nothing was left to send; writes:", n)
	}
	if got := e.scalar(`SELECT starts_at FROM org_cal_events WHERE id=?`, id); got != "2026-11-21T10:00:00-08:00" {
		t.Error("the organizer's new time did not arrive:", got)
	}
}

func TestOrgInboundMissingAfter410WithWaitingGuestAdd(t *testing.T) {
	t.Parallel()
	e, f, _, id := waitingGuestAdd(t)
	f.mu.Lock()
	f.failWith, f.failWithReason = 503, "backendError"
	f.mu.Unlock()
	own := e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"})
	reserved := e.orgGoogleID(own)
	e.exec(`UPDATE org_cal_outbox SET next_attempt_at=?`, e.clock.Add(time.Hour).UnixMilli())
	e.exec(`DELETE FROM org_cal_sync_state`) // Only the inbox sends a token and gets the 410.
	f.clear()
	f.mu.Lock()
	f.events["primary"], f.gone = nil, true
	f.mu.Unlock()
	if err := e.passAfter(6 * time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(f.writes("GET", "/calendars/primary/events")) != 2 {
		t.Fatal("expected an expired token and a full inbox read")
	}
	if e.scalar(`SELECT count(*) FROM org_cal_events WHERE id=? AND deleted_at IS NULL`, id) != int64(0) {
		t.Error("missing invitation is still live")
	}
	if e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id) != int64(0) {
		t.Error("guest add still queued for a missing invitation")
	}
	if e.scalar(`SELECT count(*) FROM org_cal_events WHERE id=? AND deleted_at IS NULL AND google_event_id=? AND google_etag IS NULL`, own, reserved) != int64(1) || !e.inStep(own) {
		t.Error("lost our own meeting waiting for its first push")
	}
}
