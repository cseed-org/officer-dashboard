package lumasync

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"officerdashboard/internal/luma"
	"officerdashboard/internal/lumasync/lumamock"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/store"
)

// plusEvent is a published event that Plus has put on the mock Luma; it returns its Luma id.
func (e *env) plusEvent(id string) string {
	e.t.Helper()
	e.plan(PlanPlus)
	e.event(id, "published", "", e.now.Add(96*time.Hour))
	e.saved(id, nil)
	e.s.Pass(e.ctx)
	return *e.view(id).LumaEventID
}

// A description longer than the field is saved cut once, a repeat of it changes nothing, and
// the cut text never goes back to Luma.
func TestALongDescriptionFromLumaIsCutOnceAndNotSentBack(t *testing.T) {
	e, mock := plusEnv(t)
	data := mock.EventJSON(e.plusEvent("ev-d"))
	long := strings.Repeat("é", 4999) + " end"
	mock.Events[data["id"].(string)].DescriptionMD = long
	data["description_md"] = long
	data["name"] = strings.Repeat("n", 250)
	e.now = e.now.Add(time.Minute)
	if got := e.apply("d-1", "event.updated", data, e.now); got != "updated" {
		t.Fatalf("first delivery %q", got)
	}
	e.now = e.now.Add(time.Minute)
	if got := e.apply("d-2", "event.updated", data, e.now); got != "unchanged" {
		t.Fatalf("the same text was saved again: %q", got)
	}
	if ev := e.get("ev-d"); utf8.RuneCountInString(*ev.LumaDescription) != 5000 || utf8.RuneCountInString(ev.Name) != 200 {
		t.Fatalf("cut to %d and %d characters", utf8.RuneCountInString(*ev.LumaDescription), utf8.RuneCountInString(ev.Name))
	}
	e.now = e.now.Add(time.Minute)
	// The editor trims what it saves.
	e.edit("ev-d", store.EventPatch{Location: text("Room 202"), LumaDescription: text(strings.TrimSpace(*e.get("ev-d").LumaDescription))})
	e.s.Pass(e.ctx)
	if body := mock.Last("POST /v1/events/update"); body == nil || body["description_md"] != nil {
		t.Fatalf("the cut description went back to Luma: %v", body != nil)
	}
	// A row an older version cut at 5,000 bytes.
	long = strings.Repeat("é", 4000)
	mock.Events[data["id"].(string)].DescriptionMD = long
	e.edit("ev-d", store.EventPatch{LumaDescription: text(luma.Clip(long, 5000))})
	e.s.Pass(e.ctx)
	if body := mock.Last("POST /v1/events/update"); body["description_md"] != nil {
		t.Fatal("the description cut by bytes went back to Luma")
	}
	own := strings.Repeat("o", 5000)
	e.edit("ev-d", store.EventPatch{LumaDescription: text(own)})
	e.s.Pass(e.ctx)
	if body := mock.Last("POST /v1/events/update"); body["description_md"] != own {
		t.Fatal("an officer's own long description was not sent")
	}
}

// Off Plus, a guest webhook changes nothing, as an event webhook does not.
func TestGuestWebhooksStopOffPlus(t *testing.T) {
	e, _ := plusEnv(t)
	lumaID := e.plusEvent("ev-o")
	e.plan(PlanFree)
	guest := map[string]any{"id": "gst-o", "user_email": "late@example.org", "approval_status": "approved", "event_tickets": []any{}, "event": map[string]any{"id": lumaID}}
	if got := e.apply("g-1", "guest.registered", guest, e.now); got != "plan is not Plus" {
		t.Fatalf("outcome %q", got)
	}
	if e.scalar(`SELECT count(*) FROM luma_guests`) != int64(0) || e.scalar(`SELECT count(*) FROM event_guests WHERE event_id = 'ev-o'`) != int64(0) {
		t.Fatal("the guest was saved")
	}
}

// A changed or removed link drops the figures read from the old page, and the card links the
// page that is read.
func TestAChangedLinkDropsTheOldPagesFigures(t *testing.T) {
	fake := &fakeProvider{snaps: []*Snapshot{{Registered: n(60), Capacity: n(100), Registration: RegOpen}}}
	e := newEnv(t, Deps{Provider: func(string) Provider { return fake }})
	e.plan(PlanFree)
	e.event("ev-l", "published", "https://lu.ma/old", e.now.Add(72*time.Hour))
	e.write(func(w *store.Queries) error {
		return w.Exec(e.ctx, `INSERT INTO luma_links(event_id, url) VALUES('ev-l', 'https://luma.com/from-plus')`)
	})
	e.saved("ev-l", nil)
	e.s.Pass(e.ctx)
	if v := e.view("ev-l"); v.Registered == nil || *v.URL != "https://lu.ma/old" {
		t.Fatalf("first read %+v", v)
	}
	e.edit("ev-l", store.EventPatch{LumaURL: text("https://lu.ma/new")})
	if v := e.view("ev-l"); v.Registered != nil || *v.URL != "https://lu.ma/new" {
		t.Fatalf("new link shows the old page: %+v", v)
	}
	e.s.Pass(e.ctx)
	e.edit("ev-l", store.EventPatch{LumaURL: none})
	if v := e.view("ev-l"); v.Registered != nil || v.URL != nil {
		t.Fatalf("no link shows the old page: %+v", v)
	}
}

// On Plus the same holds while no Luma event is linked yet; once one is, the pasted link is not read.
func TestAChangedLinkOnPlusDropsFiguresUntilLinked(t *testing.T) {
	for lumaID, kept := range map[string]bool{"": false, "evt-l": true} {
		e, _ := hookedEnv(t)
		e.event("ev-l", "published", "https://lu.ma/old", e.now.Add(72*time.Hour))
		e.write(func(w *store.Queries) error {
			if err := w.Exec(e.ctx, `INSERT INTO luma_links(event_id, luma_event_id) VALUES('ev-l', nullif(?, ''))`, lumaID); err != nil {
				return err
			}
			return w.Exec(e.ctx, `INSERT INTO luma_status(event_id, registered) VALUES('ev-l', 60)`)
		})
		e.edit("ev-l", store.EventPatch{LumaURL: text("https://lu.ma/new")})
		if v := e.view("ev-l"); (v.Registered != nil) != kept {
			t.Errorf("Luma event %q: registered %v", lumaID, v.Registered)
		}
	}
}

// A cancelled event is not read on a schedule and sends no alerts; reopening reads it again.
func TestACancelledEventIsNotReadAndSendsNoAlerts(t *testing.T) {
	fake := &fakeProvider{snaps: []*Snapshot{{Registered: n(100), Capacity: n(100), Registration: RegSoldOut}}}
	e := newEnv(t, Deps{Provider: func(string) Provider { return fake }})
	e.plan(PlanFree)
	e.event("ev-c", "published", "https://lu.ma/c", e.now.Add(72*time.Hour))
	e.event("ev-p", "published", "", e.now.Add(72*time.Hour)) // published by Plus before
	e.write(func(w *store.Queries) error {
		if err := w.Exec(e.ctx, `INSERT INTO luma_links(event_id, luma_event_id, url) VALUES('ev-p', 'evt-p', 'https://luma.com/p')`); err != nil {
			return err
		}
		return w.Exec(e.ctx, `INSERT INTO luma_status(event_id, next_check_at) VALUES('ev-p', ?)`, e.now.UnixMilli())
	})
	for _, id := range []string{"ev-c", "ev-p"} {
		e.edit(id, store.EventPatch{Status: text("cancelled")})
	}
	e.s.Pass(e.ctx)
	if len(*e.alerts) != 0 {
		t.Fatalf("alerts for a cancelled event: %v", *e.alerts)
	}
	for _, id := range []string{"ev-c", "ev-p"} {
		if next := e.scalar(`SELECT next_check_at FROM luma_status WHERE event_id = ?`, id); next != nil {
			t.Fatalf("%s: read again at %v", id, next)
		}
	}
	for _, id := range []string{"ev-c", "ev-p"} {
		e.edit(id, store.EventPatch{Status: text("published")})
		if next := e.scalar(`SELECT next_check_at FROM luma_status WHERE event_id = ?`, id); next != e.now.UnixMilli() {
			t.Fatalf("%s: reopened, next read %v", id, next)
		}
	}
}

// A change Luma refuses for good (the event is gone there) is not sent again until the next save.
func TestAPushLumaRefusesIsNotRetried(t *testing.T) {
	e, mock := plusEnv(t)
	delete(mock.Events, e.plusEvent("ev-x"))
	e.edit("ev-x", store.EventPatch{Name: text("Renamed")})
	e.s.Pass(e.ctx)
	if v := e.view("ev-x"); v.SyncError == nil || e.scalar(`SELECT push_pending FROM luma_links WHERE event_id = 'ev-x'`) != int64(0) {
		t.Fatalf("still queued: %+v", v)
	}
	e.now = e.now.Add(time.Hour)
	e.s.Pass(e.ctx)
	if got := mock.Called("POST /v1/events/update"); got != 1 {
		t.Fatalf("sent %d times", got)
	}
}

// refusedEdit is a Plus event whose rename Luma refused for good; it returns its Luma id.
func (e *env) refusedEdit(mock *lumamock.Server, id string) string {
	e.t.Helper()
	lumaID := e.plusEvent(id)
	mock.After = func(op string) int {
		if op == "POST /v1/events/update" {
			return 400
		}
		return 0
	}
	e.now = e.now.Add(time.Minute)
	e.edit(id, store.EventPatch{Name: text("Renamed")})
	e.s.Pass(e.ctx)
	mock.After = nil
	if e.view(id).SyncError == nil {
		e.t.Fatal("the change was not refused")
	}
	return lumaID
}

// A later change on Luma does not undo the edit Luma refused: it is sent once more.
func TestAWebhookKeepsARefusedEdit(t *testing.T) {
	e, mock := plusEnv(t)
	data := mock.EventJSON(e.refusedEdit(mock, "ev-w"))
	data["name"] = "Old name"
	e.now = e.now.Add(time.Minute)
	if got := e.apply("w-1", "event.updated", data, e.now); got != "dashboard newer" || e.get("ev-w").Name != "Renamed" {
		t.Fatalf("%q, name %q", got, e.get("ev-w").Name)
	}
	e.s.Pass(e.ctx)
	if v := e.view("ev-w"); v.SyncError != nil || mock.Called("POST /v1/events/update") != 2 {
		t.Fatalf("not sent again: %+v", v)
	}
}

// Saving a key sends the refused changes again: the old key may have been for another calendar.
func TestANewKeyRetriesRefusedChanges(t *testing.T) {
	e, mock := plusEnv(t)
	e.s.d.Dir = managed.Dir{Path: t.TempDir()}
	e.refusedEdit(mock, "ev-n")
	if err := e.s.SaveKey(e.ctx, "secret-key", allowed); err != nil {
		t.Fatal(err)
	}
	e.s.Pass(e.ctx)
	if v := e.view("ev-n"); v.SyncError != nil || mock.Called("POST /v1/events/update") != 2 {
		t.Fatalf("not sent again: %+v", v)
	}
}

// Cancelling the event, here or on Luma, clears the error of a refused change.
func TestCancellingClearsARefusedChange(t *testing.T) {
	for _, onLuma := range []bool{false, true} {
		e, mock := plusEnv(t)
		lumaID := e.refusedEdit(mock, "ev-e")
		e.now = e.now.Add(time.Minute)
		if onLuma {
			e.apply("c-1", "event.canceled", mock.EventJSON(lumaID), e.now)
		} else {
			e.edit("ev-e", store.EventPatch{Status: text("cancelled")})
		}
		if v := e.view("ev-e"); v.SyncError != nil {
			t.Errorf("on Luma %v: still shows %q", onLuma, *v.SyncError)
		}
	}
}

// A signed delivery sent again under another Webhook-Id is skipped.
func TestAReplayUnderAnotherDeliveryIDIsSkipped(t *testing.T) {
	e, _ := plusEnv(t)
	lumaID := e.plusEvent("ev-r")
	guest := func(status string) map[string]any {
		return map[string]any{"id": "gst-r", "user_email": "r@example.org", "approval_status": status, "event_tickets": []any{}, "event": map[string]any{"id": lumaID}}
	}
	signed := e.now
	e.apply("g-1", "guest.updated", guest("approved"), signed)
	e.now = e.now.Add(time.Minute)
	e.apply("g-2", "guest.updated", guest("declined"), e.now)
	if got := e.apply("g-replay", "guest.updated", guest("approved"), signed); got != "duplicate" {
		t.Fatalf("replay %q", got)
	}
	if got := e.scalar(`SELECT status FROM luma_guests WHERE guest_id = 'gst-r'`); got != "declined" {
		t.Fatalf("status %v", got)
	}
}

// Delivery records older than a week are deleted.
func TestOldWebhookDeliveriesAreDeleted(t *testing.T) {
	e := newEnv(t, Deps{})
	e.write(func(w *store.Queries) error {
		return w.Exec(e.ctx, `INSERT INTO luma_webhook_events(id, type, received_at, outcome) VALUES('old', 'guest.updated', ?, 'guest saved'), ('new', 'guest.updated', ?, 'guest saved')`,
			e.now.Add(-8*24*time.Hour).UnixMilli(), e.now.Add(-time.Hour).UnixMilli())
	})
	e.s.Pass(e.ctx)
	if got := e.scalar(`SELECT group_concat(id) FROM luma_webhook_events`); got != "new" {
		t.Fatalf("kept %v", got)
	}
}

// Approving or declining a guest moves the registered figure with it.
func TestAGuestDecisionMovesTheRegisteredFigure(t *testing.T) {
	e, _ := hookedEnv(t)
	e.event("ev-a", "published", "", e.now.Add(72*time.Hour))
	for _, q := range []string{
		`INSERT INTO luma_links(event_id, luma_event_id, url) VALUES('ev-a', 'evt-a', 'https://luma.com/a')`,
		`INSERT INTO luma_status(event_id, registered) VALUES('ev-a', 5)`,
		`INSERT INTO luma_guests(event_id, guest_id, email, status, updated_at) VALUES('ev-a', 'gst-a', 'a@example.org', 'pending_approval', 0)`,
	} {
		e.write(func(w *store.Queries) error { return w.Exec(e.ctx, q) })
	}
	for _, step := range []struct {
		status string
		want   int
	}{{"approved", 6}, {"approved", 6}, {"declined", 5}} {
		if err := e.s.SetGuest(e.ctx, "ev-a", "gst-a", step.status, allowed); err != nil {
			t.Fatal(err)
		}
		if v := e.view("ev-a"); v.Registered == nil || *v.Registered != step.want {
			t.Fatalf("%s: registered %v, want %d", step.status, v.Registered, step.want)
		}
	}
}
