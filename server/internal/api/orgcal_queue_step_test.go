package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// A waiting push stays in step with its meeting, and the drain always gets to the end.

// waitingGuestAdd imports an invitation and adds Priya to it while Google refuses the
// write: the push waits with one failed attempt. It returns the Google id and the row.
func waitingGuestAdd(t *testing.T) (e *testEnv, f *orgFake, gid, id string) {
	t.Helper()
	e, f = orgGoogleEnv(t)
	gid = f.invite("partner@acme.com")
	e.syncOrg(0)
	id = e.inboundRow(gid)
	f.mu.Lock()
	f.failWith, f.failWithReason = 503, "backendError"
	f.mu.Unlock()
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{map[string]any{"kind": "email", "ref": "partner@acme.com"}, map[string]any{"kind": "user", "ref": "user-priya"}}}, e.officer()))
	e.srv.WaitBackground()
	if e.scalar(`SELECT attempts FROM org_cal_outbox WHERE event_id=?`, id) != int64(1) {
		t.Fatal("the guest add is not waiting")
	}
	return e, f, gid, id
}

func (f *orgFake) invited(cal, id, email string) bool {
	g, _ := f.event(cal, id)
	for _, a := range g.Attendees {
		if a.Email == email {
			return true
		}
	}
	return false
}

func (e *testEnv) inStep(id string) bool {
	return e.scalar(`SELECT o.revision=e.revision FROM org_cal_outbox o JOIN org_cal_events e ON e.id=o.event_id WHERE e.id=?`, id) == int64(1)
}

// Filing an invitation while a guest add waits keeps the add, on its own retry time.
func TestOrgInboundFilingKeepsAWaitingGuestAdd(t *testing.T) {
	t.Parallel()
	e, f, gid, id := waitingGuestAdd(t)
	due := e.scalar(`SELECT next_attempt_at FROM org_cal_outbox WHERE event_id=?`, id)
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"calendarKey": "internal"}, e.officer()))
	e.srv.WaitBackground()
	if !e.inStep(id) {
		t.Error("the waiting push no longer matches its meeting")
	}
	if e.scalar(`SELECT attempts FROM org_cal_outbox WHERE event_id=?`, id) != int64(1) || e.scalar(`SELECT next_attempt_at FROM org_cal_outbox WHERE event_id=?`, id) != due {
		t.Error("filing it changed the retry")
	}
	if err := e.passAfter(2 * time.Minute); err != nil {
		t.Fatal(err)
	}
	if !f.invited("primary", gid, "priya@example.org") || e.scalar(`SELECT count(*) FROM org_cal_outbox`) != int64(0) {
		t.Fatal("the guest add was lost")
	}
	if e.scalar(`SELECT calendar_key FROM org_cal_events WHERE id=?`, id) != "internal" {
		t.Fatal("the filing was lost")
	}
}

// A cancelled invitation has nothing left to send, and can come back.
func TestOrgInboundCancelledWhileAGuestAddWaits(t *testing.T) {
	t.Parallel()
	e, f, gid, id := waitingGuestAdd(t)
	e.exec(`UPDATE org_cal_outbox SET next_attempt_at=?`, e.clock.Add(time.Hour).UnixMilli()) // the pull comes first
	f.edit("primary", gid, func(g *orgcal.Event) { g.Status = "cancelled" })
	f.clear()
	if err := e.passAfter(6 * time.Minute); err != nil {
		t.Fatal(err)
	}
	if e.scalar(`SELECT deleted_at IS NOT NULL FROM org_cal_events WHERE id=?`, id) != int64(1) {
		t.Fatal("cancellation not applied")
	}
	if n := e.scalar(`SELECT count(*) FROM org_cal_outbox WHERE event_id=?`, id); n != int64(0) {
		t.Error("a push for a cancelled invitation still waits")
	}
	// The organizer restores it: a leftover push would make the import skip it.
	f.edit("primary", gid, func(g *orgcal.Event) { g.Status = "confirmed" })
	if err := e.passAfter(6 * time.Minute); err != nil {
		t.Fatal(err)
	}
	if e.scalar(`SELECT deleted_at IS NULL FROM org_cal_events WHERE id=?`, id) != int64(1) {
		t.Error("the restored invitation was not imported")
	}
	if err := e.passAfter(2 * time.Hour); err != nil {
		t.Fatal(err)
	}
	if n := len(f.writes("PATCH", "/calendars/primary")); n != 0 {
		t.Error("wrote to the organizer's event:", n)
	}
}

// Rows an older version left out of step free themselves: a live one is sent, a cancelled
// one is dropped, and neither stops the meetings behind it.
func TestOrgQueueRowsLeftOutOfStepFreeThemselves(t *testing.T) {
	t.Parallel()
	for _, cancelled := range []bool{false, true} {
		e, f, gid, id := waitingGuestAdd(t)
		e.exec(`UPDATE org_cal_events SET revision=revision+1 WHERE id=?`, id)
		if cancelled {
			e.exec(`UPDATE org_cal_events SET deleted_at=1 WHERE id=?`, id)
			f.edit("primary", gid, func(g *orgcal.Event) { g.Status = "cancelled" })
		}
		e.srv.WaitBackground()
		f.clear()
		if err := e.passAfter(2 * time.Minute); err != nil {
			t.Fatal(err)
		}
		if n := e.scalar(`SELECT count(*) FROM org_cal_outbox`); n != int64(0) {
			t.Fatalf("cancelled=%v: still queued: %v", cancelled, n)
		}
		if f.invited("primary", gid, "priya@example.org") == cancelled {
			t.Fatalf("cancelled=%v: wrong guests sent", cancelled)
		}
	}
}

// An edit made while the drain is sending goes out in the same drain, whether it changes
// the meeting being sent or one further down the list.
func TestOrgDrainPicksUpConcurrentEdits(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	ids := map[string]string{}
	for _, title := range []string{"A", "B"} {
		id := e.meeting(map[string]any{"calendarKey": "internal", "title": title, "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"})
		ids[e.orgGoogleID(id)] = id
		e.queue(id)
	}
	ctx := context.Background()
	edited := false
	f.mu.Lock()
	f.onPatch = func(_, _ string) {
		if edited {
			return
		}
		edited = true
		for _, id := range ids {
			ev, err := e.db.Read().OrgEvent(ctx, id)
			if err != nil {
				t.Error(err)
				return
			}
			ev.Title += " edited"
			if err := e.saveOrgEvent(*ev, true); err != nil {
				t.Error(err)
			}
		}
	}
	f.mu.Unlock()
	if err := e.passAfter(time.Second); err != nil {
		t.Fatal(err)
	}
	for gid := range ids {
		if g, _ := f.event("internal", gid); !strings.HasSuffix(g.Summary, " edited") {
			t.Error("the edit was not sent in the same drain:", g.Summary)
		}
	}
	if n := e.scalar(`SELECT count(*) FROM org_cal_outbox`); n != int64(0) {
		t.Error("still queued:", n)
	}
}

// Google refuses a guest add on an invitation that lists an officer under another of their
// addresses: the add is over, not retried.
func TestOrgInboundRefusedAddEndsWithAnotherOfficerAddress(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	e.exec(`UPDATE users SET school_email='priya@uw.edu' WHERE id='user-priya'`)
	gid := f.invite("partner@acme.com", "priya@uw.edu")
	e.syncOrg(0)
	id := e.inboundRow(gid)
	f.mu.Lock()
	f.failWith, f.failWithReason = 403, "forbiddenForNonOrganizer"
	f.mu.Unlock()
	f.clear()
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{map[string]any{"kind": "email", "ref": "partner@acme.com"}, map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "user", "ref": "user-director"}}}, e.officer()))
	e.srv.WaitBackground()
	if n := len(f.writes("PATCH", "/calendars/primary")); n != 1 {
		t.Error("guest adds sent:", n)
	}
	if n := e.scalar(`SELECT count(*) FROM org_cal_outbox`); n != int64(0) {
		t.Error("the refused add is still queued")
	}
}

// The series was announced, then one of its sessions failed: the retry finishes the sessions
// and emails nobody about the series again.
func TestOrgProgramSessionFailureAnnouncesTheSeriesOnce(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	original := orgcal.Time{DateTime: "2026-11-24T10:00:00-08:00", TimeZone: "America/Los_Angeles"}
	f.instances = []orgcal.Event{{ID: "session", Start: original, End: orgcal.Time{DateTime: "2026-11-24T11:00:00-08:00"}, OriginalStartTime: &original, Status: "confirmed"}}
	program := e.mustOK(e.post("/api/programs", map[string]any{"trackId": "buildspace", "name": "Lab", "weekday": 2, "startTime": "10:00", "durationMin": 60, "startsOn": "2026-11-17", "endsOn": "2026-12-15"}, e.officer())).str("program", "id")
	id := "program-" + program
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{map[string]any{"kind": "email", "ref": "guest@example.org"}}}, e.officer()))
	e.srv.WaitBackground()
	gid := e.orgGoogleID(id)
	f.mu.Lock()
	f.onPatch = func(_, patched string) {
		if patched == gid { // the next write is the session's
			f.failWith, f.failWithReason, f.onPatch = 503, "backendError", nil
		}
	}
	f.mu.Unlock()
	f.clear()
	e.mustOK(e.do("PATCH", "/api/programs/"+program, map[string]any{"location": "Lab 2"}, e.officer()))
	e.srv.WaitBackground()
	if n := e.scalar(`SELECT attempts FROM org_cal_outbox WHERE event_id=?`, id); n != int64(1) {
		t.Fatal("the session did not fail:", n)
	}
	if err := e.passAfter(2 * time.Minute); err != nil {
		t.Fatal(err)
	}
	sent := []string{}
	for _, w := range f.writes("PATCH", gid) {
		sent = append(sent, w.Query)
	}
	if strings.Join(sent, " ") != "sendUpdates=all sendUpdates=none" {
		t.Error("the series was sent with", sent)
	}
	if n := len(f.writes("PATCH", "/events/session")); n != 2 || e.scalar(`SELECT count(*) FROM org_cal_outbox`) != int64(0) {
		t.Error("the session was not finished:", n)
	}
}

func (e *testEnv) saveOrgEvent(ev store.OrgEvent, enqueue bool) error {
	return e.db.Write(context.Background(), func(q *store.Queries) error { return q.SaveOrgEvent(context.Background(), ev, enqueue) })
}

func TestOrgInboundGuestAlreadyAtSchoolAddress(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	e.exec(`UPDATE users SET school_email='priya@uw.edu' WHERE id='user-priya'`)
	gid := f.invite("partner@acme.com", "priya@uw.edu")
	f.edit("primary", gid, func(g *orgcal.Event) {
		g.Attendees[2].ResponseStatus = "accepted"
	})
	e.syncOrg(0)
	id := e.inboundRow(gid)
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{
		map[string]any{"kind": "email", "ref": "partner@acme.com"},
		map[string]any{"kind": "user", "ref": "user-priya"},
		map[string]any{"kind": "user", "ref": "user-director"},
	}}, e.officer()))
	e.srv.WaitBackground()
	if f.invited("primary", gid, "priya@example.org") {
		t.Error("invited the same officer again at a second address")
	}
	g, _ := f.event("primary", gid)
	if len(g.Attendees) != 4 || !f.invited("primary", gid, "jordan@example.org") || g.Attendees[2].Email != "priya@uw.edu" || g.Attendees[2].ResponseStatus != "accepted" {
		t.Error("expected only the new guest and the original answer", g.Attendees)
	}
	if e.scalar(`SELECT count(*) FROM org_cal_outbox`) != int64(0) {
		t.Error("guest add still queued")
	}
}

func TestOrgInboundGuestSharesAnAddress(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"other officer", "self", "account", "room"} {
		t.Run(kind, func(t *testing.T) {
			e, f := orgGoogleEnv(t)
			gid := f.invite("partner@acme.com", "priya@example.org")
			switch kind {
			case "other officer":
				e.exec(`UPDATE users SET school_email='jordan@example.org' WHERE id='user-priya'`)
			case "self":
				e.exec(`UPDATE users SET school_email='alias@example.org' WHERE id='user-director'`)
				f.edit("primary", gid, func(g *orgcal.Event) { g.Attendees[1].Email = "alias@example.org" })
			case "account":
				e.exec(`UPDATE users SET school_email='org@example.org' WHERE id='user-director'`)
				f.edit("primary", gid, func(g *orgcal.Event) { g.Attendees[1].Self = false })
			case "room":
				e.exec(`UPDATE users SET school_email='room@example.org' WHERE id='user-director'`)
				f.edit("primary", gid, func(g *orgcal.Event) {
					g.Attendees = append(g.Attendees, orgcal.Attendee{Email: "room@example.org", Resource: true})
				})
			}
			e.syncOrg(0)
			id := e.inboundRow(gid)
			e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": []any{
				map[string]any{"kind": "email", "ref": "partner@acme.com"},
				map[string]any{"kind": "user", "ref": "user-priya"},
				map[string]any{"kind": "user", "ref": "user-director"},
			}}, e.officer()))
			e.srv.WaitBackground()
			if !f.invited("primary", gid, "jordan@example.org") || e.scalar(`SELECT count(*) FROM org_cal_outbox`) != int64(0) {
				t.Error("the new officer's invitation did not complete")
			}
		})
	}
}
