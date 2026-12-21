package lumasync

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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
	data["description_md"] = strings.Repeat("é", 5001)
	data["name"] = strings.Repeat("n", 250)
	e.now = e.now.Add(time.Minute)
	if got := e.apply("d-1", "event.updated", data, e.now); got != "updated" {
		t.Fatalf("first delivery %q", got)
	}
	e.now = e.now.Add(time.Minute)
	if got := e.apply("d-2", "event.updated", data, e.now); got != "unchanged" {
		t.Fatalf("the same text was saved again: %q", got)
	}
	if ev := e.get("ev-d"); utf8.RuneCountInString(*ev.Description) != 5000 || utf8.RuneCountInString(ev.Name) != 200 {
		t.Fatalf("cut to %d and %d characters", utf8.RuneCountInString(*ev.Description), utf8.RuneCountInString(ev.Name))
	}
	e.now = e.now.Add(time.Minute)
	e.edit("ev-d", store.EventPatch{Location: text("Room 202")})
	e.s.Pass(e.ctx)
	if body := mock.Last("POST /v1/events/update"); body == nil || body["description_md"] != nil {
		t.Fatalf("the cut description went back to Luma: %v", body != nil)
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

// A cancelled event is not read on a schedule and sends no alerts; reopening reads it again.
func TestACancelledEventIsNotReadAndSendsNoAlerts(t *testing.T) {
	fake := &fakeProvider{snaps: []*Snapshot{{Registered: n(100), Capacity: n(100), Registration: RegSoldOut}}}
	e := newEnv(t, Deps{Provider: func(string) Provider { return fake }})
	e.plan(PlanFree)
	e.event("ev-c", "published", "https://lu.ma/c", e.now.Add(72*time.Hour))
	e.edit("ev-c", store.EventPatch{Status: text("cancelled")})
	e.s.Pass(e.ctx)
	if len(*e.alerts) != 0 {
		t.Fatalf("alerts for a cancelled event: %v", *e.alerts)
	}
	if next := e.scalar(`SELECT next_check_at FROM luma_status WHERE event_id = 'ev-c'`); next != nil {
		t.Fatalf("read again at %v", next)
	}
	e.edit("ev-c", store.EventPatch{Status: text("published")})
	if next := e.scalar(`SELECT next_check_at FROM luma_status WHERE event_id = 'ev-c'`); next != e.now.UnixMilli() {
		t.Fatalf("reopened, next read %v", next)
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
