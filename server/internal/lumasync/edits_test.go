package lumasync

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/lumasync/lumamock"
	"officerdashboard/internal/store"
)

// hooked is a Plus provider whose calls a test can watch, fail or act inside of.
type hooked struct {
	publish func(Event) (Link, error)
	update  func(Event) error
	status  func() (*Snapshot, error)
	guests  func() ([]Guest, error)
	set     int
}

func (h *hooked) Publish(_ context.Context, e Event) (Link, error) { return h.publish(e) }
func (h *hooked) Update(_ context.Context, _ Link, e Event) error  { return h.update(e) }
func (h *hooked) Status(context.Context, Link) (*Snapshot, error)  { return h.status() }
func (h *hooked) Guests(context.Context, Link) ([]Guest, error)    { return h.guests() }
func (h *hooked) SetGuest(context.Context, Link, string, string) error {
	h.set++
	return nil
}

func hookedEnv(t *testing.T) (*env, *hooked) {
	h := &hooked{
		publish: func(e Event) (Link, error) {
			return Link{EventID: e.ID, LumaEventID: "evt-" + e.ID, URL: "https://luma.com/" + e.ID}, nil
		},
		update: func(Event) error { return nil },
		status: func() (*Snapshot, error) { return &Snapshot{Registration: RegOpen}, nil },
		guests: func() ([]Guest, error) { return nil, nil },
	}
	e := newEnv(t, Deps{Provider: func(string) Provider { return h }, Host: func(string) string { return "secret-key" }})
	e.plan(PlanPlus)
	return e, h
}

// edit saves a change the way the events code does.
func (e *env) edit(id string, p store.EventPatch) {
	e.t.Helper()
	was := e.get(id)
	e.write(func(w *store.Queries) error {
		if err := w.UpdateEvent(e.ctx, id, p, e.now.UnixMilli()); err != nil {
			return err
		}
		if err := e.s.Relinked(e.ctx, w, was); err != nil {
			return err
		}
		return e.s.Edited(e.ctx, w, was, nil)
	})
}

func text(v string) store.Opt[string] { return store.Opt[string]{Set: true, V: v} }

var none = store.Opt[string]{Set: true, Null: true}

func (e *env) get(id string) *store.Event {
	e.t.Helper()
	ev, err := e.db.Read().EventByID(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return ev
}

func (e *env) apply(delivery, typ string, data any, signed time.Time) string {
	e.t.Helper()
	raw, _ := json.Marshal(data)
	out, err := e.s.Apply(e.ctx, delivery, typ, raw, signed)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// A queued push publishes nothing once the event is a draft, cancelled or undated, and a
// cancelled event that is on Luma gets no more changes.
func TestAQueuedPushStopsWhenTheEventNoLongerQualifies(t *testing.T) {
	undated := store.EventPatch{StartsAt: none, EndsAt: none, TentativeFrom: text("2027-01-10"), TentativeTo: text("2027-01-12")}
	for name, patch := range map[string]store.EventPatch{"draft": {Status: text("draft")}, "cancelled": {Status: text("cancelled")}, "undated": undated} {
		for _, saved := range []bool{true, false} { // false: changed by a path that does not call Saved
			e, h := hookedEnv(t)
			tries := 0
			h.publish = func(Event) (Link, error) { tries++; return Link{}, errors.New("Luma answered 500") }
			e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
			e.saved("ev-1", nil)
			e.s.Pass(e.ctx)
			if saved {
				e.edit("ev-1", patch)
			} else {
				e.write(func(w *store.Queries) error { return w.UpdateEvent(e.ctx, "ev-1", patch, e.now.UnixMilli()) })
			}
			e.now = e.now.Add(time.Hour)
			e.s.Pass(e.ctx)
			if tries != 1 {
				t.Errorf("%s (saved %v): published after the change", name, saved)
			}
			if l := e.scalar(`SELECT push_pending || coalesce(sync_error, '') FROM luma_links WHERE event_id = 'ev-1'`); l != "0" {
				t.Errorf("%s (saved %v): still queued or failing: %v", name, saved, l)
			}
		}
	}
	e, h := hookedEnv(t)
	updates := 0
	h.update = func(Event) error { updates++; return nil }
	e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-1", nil)
	e.s.Pass(e.ctx)
	e.edit("ev-1", store.EventPatch{Status: text("cancelled")})
	e.s.Pass(e.ctx)
	if v := e.view("ev-1"); updates != 0 || v.LumaEventID == nil {
		t.Fatalf("cancelled on Luma: %d updates, link %v", updates, v.LumaEventID)
	}
	e.edit("ev-1", store.EventPatch{Status: text("published")})
	e.s.Pass(e.ctx)
	if updates != 1 {
		t.Fatalf("published again: %d updates", updates)
	}
}

// Luma's echo of an earlier push does not undo an edit that waits to be sent.
func TestAnEchoDoesNotUndoAnEditWaitingToBeSent(t *testing.T) {
	e, mock := plusEnv(t)
	e.plan(PlanPlus)
	e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-1", nil)
	e.s.Pass(e.ctx)
	echo := mock.EventJSON(*e.view("ev-1").LumaEventID)
	e.now = e.now.Add(time.Minute)
	e.edit("ev-1", store.EventPatch{Name: text("Edit B")})
	if got := e.apply("echo", "event.updated", echo, e.now.Add(2*time.Second)); got != "dashboard newer" || e.get("ev-1").Name != "Edit B" {
		t.Fatalf("%s: name %q", got, e.get("ev-1").Name)
	}
	e.s.Pass(e.ctx)
	if b := mock.Last("POST /v1/events/update"); b == nil || b["name"] != "Edit B" {
		t.Fatalf("sent %v", b)
	}
}

// A webhook that finds a push waiting or running records the conflict and leaves the push alone:
// it is not repeated, and a failed one keeps its wait.
func TestAWebhookLeavesAWaitingPushAlone(t *testing.T) {
	for _, fails := range []bool{false, true} {
		e, h := hookedEnv(t)
		e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
		e.saved("ev-1", nil)
		e.s.Pass(e.ctx)
		updates, hooks := 0, 0
		hook := func() {
			hooks++
			// Each delivery has content of its own: the same signed content is applied once.
			e.apply(fmt.Sprint("hook-", hooks), "event.updated", map[string]any{"id": "evt-ev-1", "name": "On Luma", "delivery": hooks}, e.now)
		}
		h.update = func(Event) error {
			updates++
			hook()
			if fails {
				return errors.New("Luma is down")
			}
			return nil
		}
		e.edit("ev-1", store.EventPatch{Name: text("Edited")})
		e.s.Pass(e.ctx)
		if fails {
			hook()
		}
		e.s.Pass(e.ctx)
		if updates != 1 || e.get("ev-1").Name != "Edited" {
			t.Errorf("push fails %v: sent %d times, name %q", fails, updates, e.get("ev-1").Name)
		}
		if got := e.scalar(`SELECT count(*) FROM audit_log WHERE action = 'event.luma_conflict'`); got != int64(hooks) {
			t.Errorf("push fails %v: %v conflicts in the history, want %d", fails, got, hooks)
		}
	}
}

// No Luma closes the guest list and the decisions, and keeps the link.
func TestNoLumaClosesTheGuestsOfASyncedEvent(t *testing.T) {
	e, h := hookedEnv(t)
	h.guests = func() ([]Guest, error) {
		return []Guest{{ID: "gst-1", Email: "a@example.org", Status: "pending_approval"}}, nil
	}
	e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-1", nil)
	e.s.Pass(e.ctx)
	if rows, _, err := e.s.Guests(e.ctx, e.db.Read(), "ev-1"); err != nil || len(rows) != 1 {
		t.Fatalf("guests before: %v %v", rows, err)
	}
	yes, no := true, false
	e.saved("ev-1", &yes)
	if rows, _, err := e.s.Guests(e.ctx, e.db.Read(), "ev-1"); !errors.Is(err, ErrOff) || rows != nil {
		t.Errorf("guests with No Luma: %v %v", rows, err)
	}
	if err := e.s.SetGuest(e.ctx, "ev-1", "gst-1", "approved", allowed); !errors.Is(err, ErrOff) || h.set != 0 {
		t.Errorf("decision with No Luma: %v, %d sent", err, h.set)
	}
	e.saved("ev-1", &no)
	if err := e.s.SetGuest(e.ctx, "ev-1", "gst-1", "approved", allowed); err != nil || h.set != 1 {
		t.Errorf("decision after turning Luma back on: %v", err)
	}
}

// A cancellation made on Luma before the dashboard's last edit does not cancel the event.
func TestALateCancellationDoesNotUndoANewerEdit(t *testing.T) {
	e, _ := hookedEnv(t)
	changed := 0
	e.s.d.Changed = func(context.Context, *store.Queries, string) error { changed++; return nil }
	e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-1", nil)
	e.s.Pass(e.ctx)
	signed := e.now.Add(time.Minute)
	e.now = e.now.Add(2 * time.Minute)
	e.edit("ev-1", store.EventPatch{Name: text("Renamed here")})
	data := map[string]any{"id": "evt-ev-1"}
	if got := e.apply("late", "event.canceled", data, signed); got != "dashboard newer" || e.get("ev-1").Status != "published" || changed != 0 {
		t.Fatalf("late cancellation: %s, status %s, %d calendar changes", got, e.get("ev-1").Status, changed)
	}
	if got := e.scalar(`SELECT json_extract(after_json, '$.status') || json_extract(after_json, '$.kept') FROM audit_log WHERE action = 'event.luma_conflict'`); got != "cancelleddashboard" {
		t.Fatalf("history %v", got)
	}
	// One made after the edit cancels it, also while that edit still waits to be sent.
	if got := e.apply("new", "event.canceled", data, e.now.Add(time.Second)); got != "cancelled" || e.get("ev-1").Status != "cancelled" || changed != 1 {
		t.Fatalf("new cancellation: %s, status %s", got, e.get("ev-1").Status)
	}
}

// What a status read brings is dropped when Luma was turned off, or the link changed,
// while it ran.
func TestAStatusReadIsDroppedWhenSyncWasTurnedOff(t *testing.T) {
	yes := true
	for name, off := range map[string]func(e *env){
		"No Luma plan": func(e *env) { e.plan(PlanNone) },
		"Free plan":    func(e *env) { e.plan(PlanFree) },
		"No Luma":      func(e *env) { e.saved("ev-1", &yes) },
		"other link": func(e *env) {
			e.write(func(w *store.Queries) error {
				return w.Exec(e.ctx, `UPDATE luma_links SET luma_event_id = 'evt-other' WHERE event_id = 'ev-1'`)
			})
		},
	} {
		for _, fails := range []bool{false, true} {
			e, h := hookedEnv(t)
			e.event("ev-1", "published", "https://lu.ma/demo", e.now.Add(96*time.Hour))
			e.saved("ev-1", nil)
			e.s.Pass(e.ctx)
			h.status = func() (*Snapshot, error) {
				if fails {
					off(e)
					return nil, errors.New("Luma answered 500")
				}
				return &Snapshot{Registered: n(100), Capacity: n(100), Registration: RegWaitlist}, nil
			}
			h.guests = func() ([]Guest, error) {
				off(e)
				return []Guest{{ID: "gst-1", Email: "a@example.org", Status: "approved"}}, nil
			}
			e.now = e.now.Add(time.Hour)
			if err := e.s.Refresh(e.ctx, "ev-1"); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			if got := e.scalar(`SELECT (SELECT count(*) FROM luma_guests) + (SELECT count(*) FROM event_guests) + (SELECT count(*) FROM luma_milestones) + (SELECT count(*) FROM luma_status WHERE error IS NOT NULL OR registered IS NOT NULL)`); got != int64(0) || len(*e.alerts) != 0 {
				t.Errorf("%s (read fails: %v): %v rows written, alerts %v", name, fails, got, *e.alerts)
			}
			// The plan turned on meanwhile keeps the read it queued.
			if name == "Free plan" && e.scalar(`SELECT next_check_at FROM luma_status WHERE event_id = 'ev-1'`) != e.now.UnixMilli() {
				t.Errorf("%s: its own status read is gone", name)
			}
		}
	}
}

// Sync that comes back on just after it was found off keeps the status read it queued.
func TestAStatusReadQueuedByTurningSyncOnStays(t *testing.T) {
	e, _ := hookedEnv(t)
	e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-1", nil)
	e.s.Pass(e.ctx)
	e.write(func(w *store.Queries) error { return w.Exec(e.ctx, `UPDATE luma_links SET url = NULL`) })
	e.now = e.now.Add(time.Minute)
	// The key is missing for the first look, and saved right after it.
	asked := false
	e.s.d.Host = func(string) string {
		if asked {
			return "secret-key"
		}
		asked = true
		e.saved("ev-1", nil)
		return ""
	}
	if err := e.s.check(e.ctx, "ev-1"); !errors.Is(err, ErrOff) {
		t.Fatalf("check: %v", err)
	}
	if got := e.scalar(`SELECT next_check_at FROM luma_status WHERE event_id = 'ev-1'`); got != e.now.UnixMilli() {
		t.Fatalf("next read %v, want %d", got, e.now.UnixMilli())
	}
}

// A check-in taken back on Luma leaves the attendance too. Attendance from elsewhere, and
// a webhook that says nothing about tickets, change nothing.
func TestACheckInTakenBackLeavesTheAttendance(t *testing.T) {
	const at = "2026-12-05T18:05:00Z"
	setup := func() (*env, *lumamock.Server, string) {
		e, mock := plusEnv(t)
		e.plan(PlanPlus)
		e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
		e.saved("ev-1", nil)
		e.s.Pass(e.ctx)
		id := *e.view("ev-1").LumaEventID
		mock.AddGuest(id, lumamock.Guest{ID: "gst-1", Email: "a@example.org", Status: "approved", RegisteredAt: "2026-11-20T10:00:00Z", CheckedInAt: at})
		e.now = e.now.Add(time.Hour)
		e.s.Pass(e.ctx)
		return e, mock, id
	}
	hook := func(id string, tickets ...any) map[string]any {
		return map[string]any{"id": "gst-1", "user_email": "a@example.org", "approval_status": "approved", "event_tickets": tickets, "event": map[string]any{"id": id}}
	}
	want := func(e *env, why string, luma, attendance int64) {
		t.Helper()
		if l, a := e.scalar(`SELECT count(checked_in_at) FROM luma_guests`), e.scalar(`SELECT count(checked_in_at) FROM event_guests`); l != luma || a != attendance {
			t.Errorf("%s: %v on the guest list, %v in the attendance; want %d, %d", why, l, a, luma, attendance)
		}
	}
	e, mock, id := setup()
	want(e, "checked in", 1, 1)
	mock.Guests[id][0].CheckedInAt = ""
	e.now = e.now.Add(time.Hour)
	e.s.Pass(e.ctx)
	want(e, "taken back, by a read", 0, 0)

	e, mock, id = setup()
	e.apply("no-tickets", "guest.updated", hook(id), e.now)
	want(e, "webhook without tickets", 1, 1)
	mock.Guests[id][0].NoTickets = true
	e.now = e.now.Add(time.Hour)
	e.s.Pass(e.ctx)
	want(e, "read without tickets", 1, 1)
	e.apply("back", "guest.updated", hook(id, map[string]any{"checked_in_at": nil}), e.now)
	want(e, "taken back, by a webhook", 0, 0)

	e, _, id = setup()
	csv := int64(1796500000000)
	e.write(func(w *store.Queries) error {
		_, err := w.AttachGuests(e.ctx, "ev-1", []store.GuestIn{{Email: "a@example.org", CheckedInAt: &csv}}, store.GuestSource{Kind: store.SourceCSV}, 1)
		return err
	})
	e.apply("no-tickets", "guest.updated", hook(id), e.now)
	if got := e.scalar(`SELECT checked_in_at FROM event_guests`); got != csv {
		t.Errorf("a webhook without tickets changed the CSV's check-in to %v", got)
	}
	e.apply("back", "guest.updated", hook(id, map[string]any{"checked_in_at": nil}), e.now)
	want(e, "taken back, attendance from a CSV", 0, 1)
}

// A date set on Luma replaces the tentative range.
func TestADateFromLumaEndsTheTentativeRange(t *testing.T) {
	e, _ := hookedEnv(t)
	e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-1", nil)
	e.s.Pass(e.ctx)
	e.edit("ev-1", store.EventPatch{StartsAt: none, EndsAt: none, TentativeFrom: text("2027-01-10"), TentativeTo: text("2027-01-12")})
	e.now = e.now.Add(time.Minute)
	e.apply("date", "event.updated", map[string]any{"id": "evt-ev-1", "start_at": "2027-01-11T02:00:00Z", "end_at": "2027-01-11T04:00:00Z"}, e.now)
	if ev := e.get("ev-1"); ev.StartsAt == "" || ev.TentativeFrom != nil || ev.TentativeTo != nil {
		t.Fatalf("start %q, range %v to %v", ev.StartsAt, ev.TentativeFrom, ev.TentativeTo)
	}
}

// audit records what the events code records for a save.
func (e *env) audit(id, field string, was, now any) {
	e.t.Helper()
	e.write(func(w *store.Queries) error {
		return history(e.ctx, w, "event.updated", id, map[string]any{field: was}, map[string]any{field: now}, e.now.UnixMilli())
	})
}

// A cleared capacity is cleared on Luma, and a cleared place does not come back from it.
func TestAClearedCapacityAndPlaceStayCleared(t *testing.T) {
	e, mock := plusEnv(t)
	e.plan(PlanPlus)
	e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
	e.edit("ev-1", store.EventPatch{Capacity: store.Opt[int64]{Set: true, V: 80}})
	e.s.Pass(e.ctx)
	id := *e.view("ev-1").LumaEventID
	if c := mock.Events[id].MaxCapacity; c == nil || *c != 80 {
		t.Fatalf("capacity on Luma %v", c)
	}
	e.now = e.now.Add(time.Minute)
	// Luma never gets the second place: it still has Room 101.
	e.edit("ev-1", store.EventPatch{Location: text("Hall B")})
	e.audit("ev-1", "location", "Room 101", "Hall B")
	e.edit("ev-1", store.EventPatch{Capacity: store.Opt[int64]{Set: true, Null: true}, Location: none})
	e.audit("ev-1", "capacity", 80, nil)
	e.audit("ev-1", "location", "Hall B", nil)
	e.s.Pass(e.ctx)
	if c := mock.Events[id].MaxCapacity; c != nil {
		t.Errorf("capacity on Luma is still %d", *c)
	}
	e.now = e.now.Add(time.Minute)
	data := mock.EventJSON(id)
	data["name"] = "Renamed on Luma"
	if got := e.apply("later", "event.updated", data, e.now); got != "updated" {
		t.Fatal(got)
	}
	if ev := e.get("ev-1"); ev.Name != "Renamed on Luma" || ev.Capacity != nil || ev.Location != nil {
		t.Errorf("came back: capacity %v, place %v", ev.Capacity, ev.Location)
	}
	// A new place on Luma still arrives.
	data["geo_address_json"] = map[string]any{"type": "manual", "address": "Hall 2"}
	e.now = e.now.Add(time.Minute)
	e.apply("moved", "event.updated", data, e.now)
	if ev := e.get("ev-1"); ev.Location == nil || *ev.Location != "Hall 2" {
		t.Errorf("new place %v", ev.Location)
	}
}

// A limit sent to Luma is taken off when cleared here, also when no status read has seen it yet.
func TestAClearedLimitIsTakenOffBeforeAnyRead(t *testing.T) {
	e, h := hookedEnv(t)
	h.status = func() (*Snapshot, error) { return nil, errors.New("Luma answered 500") }
	var sent []*int64
	h.update = func(ev Event) error { sent = append(sent, ev.Capacity); return nil }
	e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
	e.edit("ev-1", store.EventPatch{Capacity: store.Opt[int64]{Set: true, V: 80}})
	e.s.Pass(e.ctx)
	e.edit("ev-1", store.EventPatch{Capacity: store.Opt[int64]{Set: true, Null: true}})
	e.audit("ev-1", "capacity", 80, nil)
	e.now = e.now.Add(time.Minute)
	e.s.Pass(e.ctx)
	if len(sent) != 1 || sent[0] == nil || *sent[0] != 0 {
		t.Fatalf("sent %v, want one update that takes the limit off", sent)
	}
}

// An adopted event's own capacity survives an edit here, also when the event had the same one and
// it was cleared before the link.
func TestACapacityOnlyLumaHasIsLeftAlone(t *testing.T) {
	e, mock := plusEnv(t)
	room := int64(40)
	mock.AddEvent(lumamock.Event{ID: "evt-own", Name: "On Luma", StartAt: "2026-12-10T02:00:00Z", EndAt: "2026-12-10T04:00:00Z", Timezone: "America/Los_Angeles", MaxCapacity: &room}, "own")
	e.event("ev-1", "published", "https://lu.ma/own", e.now.Add(9*24*time.Hour))
	e.audit("ev-1", "capacity", 40, nil)
	e.audit("ev-1", "lumaUrl", nil, "https://lu.ma/own")
	e.plan(PlanPlus)
	e.s.Pass(e.ctx)
	e.edit("ev-1", store.EventPatch{Name: text("Renamed here")})
	e.s.Pass(e.ctx)
	if c := mock.Events["evt-own"].MaxCapacity; mock.Called("POST /v1/events/update") != 1 || c == nil || *c != 40 {
		t.Fatalf("capacity on Luma %v after %d updates", c, mock.Called("POST /v1/events/update"))
	}
}

// An edit saved while the event waits to be linked, during a try or between two, is sent after the
// try that links. A changed link drops it: the other Luma event keeps its details.
func TestAnEditBeforeTheLinkIsSentAfterIt(t *testing.T) {
	edit, link := &store.EventPatch{Name: text("Edited")}, &store.EventPatch{LumaURL: text("https://lu.ma/second")}
	notes := &store.EventPatch{Description: text("INTERNAL-NOTES: longer")}
	down := errors.New("Luma is down")
	for _, c := range []struct {
		name            string
		during, between *store.EventPatch // the first try; the first and the second
		first           error             // the first try's
		sent            int
	}{
		{"an edit during a try", edit, nil, down, 1},
		{"an edit between two tries", nil, edit, down, 1},
		{"an edit after a refused link", nil, edit, errBadLink, 1},
		{"notes during a try", notes, nil, down, 0},
		{"notes between two tries", nil, notes, down, 0},
		{"notes after a refused link", nil, notes, errBadLink, 0},
		{"an edit, then notes", edit, notes, down, 1},
		{"another link during a try", link, nil, down, 0},
		{"an edit, then another link", edit, link, down, 0},
	} {
		e, h := hookedEnv(t)
		e.event("ev-1", "published", "https://lu.ma/first", e.now.Add(96*time.Hour))
		e.saved("ev-1", nil)
		adopt, tries, adopted := h.publish, 0, ""
		h.publish = func(ev Event) (Link, error) {
			if tries++; tries == 1 && c.during != nil {
				e.edit("ev-1", *c.during)
			}
			if tries == 1 {
				return Link{}, c.first
			}
			if tries == 2 {
				return Link{}, down
			}
			adopted = ev.LumaURL
			return adopt(ev)
		}
		var sent []string
		h.update = func(ev Event) error { sent = append(sent, ev.Name); return nil }
		e.s.Pass(e.ctx)
		if c.between != nil {
			e.edit("ev-1", *c.between)
		}
		for range 4 {
			e.now = e.now.Add(retryPush + time.Minute)
			e.s.Pass(e.ctx)
		}
		want := "https://lu.ma/first"
		if c.during == link || c.between == link {
			want = "https://lu.ma/second"
		}
		if v := e.view("ev-1"); tries != 3 || v.LumaEventID == nil || adopted != want || len(sent) != c.sent || c.sent == 1 && sent[0] != "Edited" {
			t.Errorf("%s: %d tries, adopted %q, sent %v, want %d", c.name, tries, adopted, sent, c.sent)
		}
	}
}

// Notes saved while the event is being linked send nothing after it either: Luma keeps its details.
func TestNotesDuringTheLinkSendNothing(t *testing.T) {
	e, h := hookedEnv(t)
	e.event("ev-1", "published", "https://lu.ma/first", e.now.Add(96*time.Hour))
	e.saved("ev-1", nil)
	adopt, updates := h.publish, 0
	h.publish = func(ev Event) (Link, error) {
		e.edit("ev-1", store.EventPatch{Description: text("INTERNAL-NOTES: longer")})
		return adopt(ev)
	}
	h.update = func(Event) error { updates++; return nil }
	for range 3 {
		e.s.Pass(e.ctx)
		e.now = e.now.Add(retryPush + time.Minute)
	}
	if v := e.view("ev-1"); v.LumaEventID == nil || updates != 0 {
		t.Fatalf("linked to %v, %d updates", v.LumaEventID, updates)
	}
}

// A WebP cover goes to Luma as a JPG, and a cover Luma has is not uploaded again with every edit.
func TestPlusUploadsACoverOnce(t *testing.T) {
	webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	e, mock := plusEnv(t)
	e.plan(PlanPlus)
	e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
	const upload = "POST /v1/images/create-upload-url"
	last := ""
	for i, c := range []struct {
		mime    string // a new cover, or "" for an edit without one
		uploads int
	}{{"image/webp", 1}, {"", 1}, {"image/png", 2}, {"", 2}} {
		e.now = e.now.Add(time.Minute)
		if c.mime != "" {
			e.write(func(w *store.Queries) error {
				return w.PutEventCover(e.ctx, store.Cover{EventID: "ev-1", MimeType: c.mime, Bytes: webp, Filename: "c", UpdatedAt: e.now.UnixMilli()})
			})
		}
		e.saved("ev-1", nil)
		e.s.Pass(e.ctx)
		op := "POST /v1/events/update"
		if i == 0 {
			op = "POST /v1/events/create"
		}
		url, _ := mock.Last(op)["cover_url"].(string)
		if url == "" || (url == last) != (c.mime == "") {
			t.Errorf("push %d: cover %q after %q", i, url, last)
		}
		if n := mock.Called(upload); n != c.uploads {
			t.Errorf("push %d: %d uploads, want %d", i, n, c.uploads)
		}
		if i == 0 && mock.Last(upload)["content_type"] != "image/jpeg" {
			t.Errorf("WebP sent as %v", mock.Last(upload))
		}
		last = url
	}
}

// coverEnv has ev-1 on Luma Plus, first sent while Luma answers the cover's upload with status.
func coverEnv(t *testing.T, mime string, status int) (*env, *lumamock.Server) {
	e, mock := plusEnv(t)
	e.plan(PlanPlus)
	e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
	e.cover(mime)
	mock.After = func(op string) int {
		if op == uploadCover {
			return status
		}
		return 0
	}
	e.s.Pass(e.ctx)
	return e, mock
}

const (
	uploadCover = "POST /v1/images/create-upload-url"
	updateEvent = "POST /v1/events/update"
)

// cover saves a new cover of ev-1.
func (e *env) cover(mime string) {
	e.t.Helper()
	e.write(func(w *store.Queries) error {
		return w.PutEventCover(e.ctx, store.Cover{EventID: "ev-1", MimeType: mime, Bytes: []byte("cover"), Filename: "c", UpdatedAt: e.now.UnixMilli()})
	})
	e.saved("ev-1", nil)
}

// passes runs a Pass a minute for the time a waiting retry takes, twice.
func (e *env) passes() {
	for range 2 * int(retryPush/time.Minute+1) {
		e.now = e.now.Add(time.Minute)
		e.s.Pass(e.ctx)
	}
}

var failedCovers = []struct {
	name, mime string
	status     int  // Luma's answer to the upload
	uploads    int  // at first
	again      bool // sent again by itself
}{
	{"busy", "image/png", 429, 1, true},
	{"down", "image/png", 503, 1, true},
	{"refused", "image/png", 400, 1, false},
	{"unreadable WebP", "image/webp", 0, 0, false},
}

// A cover that does not reach Luma never holds the event back or makes it twice. The event says so,
// and the cover alone is sent again after a while, unless it was refused for good.
func TestPlusKeepsAFailedCover(t *testing.T) {
	for _, c := range failedCovers {
		t.Run(c.name, func(t *testing.T) {
			e, mock := coverEnv(t, c.mime, c.status)
			e.now = e.now.Add(time.Minute)
			e.s.Pass(e.ctx) // too soon to try again
			if v := e.view("ev-1"); v.URL == nil || v.SyncError == nil || !strings.Contains(*v.SyncError, "cover") || mock.Called(uploadCover) != c.uploads {
				t.Fatalf("after the failure: %+v, %d uploads", v, mock.Called(uploadCover))
			}
			if c.again {
				// The upload works and the update does not: the cover still waits.
				mock.After = func(op string) int {
					if op == updateEvent {
						return 503
					}
					return 0
				}
				e.now = e.now.Add(retryPush)
				e.s.Pass(e.ctx)
				if v := e.view("ev-1"); v.SyncError == nil {
					t.Error("the cover did not reach the event, which does not say so")
				}
			}
			mock.After = nil
			before := mock.Called(updateEvent)
			e.passes()
			sent, updates := mock.Last(updateEvent), mock.Called(updateEvent)-before
			if v := e.view("ev-1"); (sent["cover_url"] != nil) != c.again || (v.SyncError == nil) != c.again || updates != boolInt(c.again) || sent["name"] != nil {
				t.Errorf("later: %+v, %d updates, the last %v", v, updates, sent)
			}
			if !c.again && mock.Called(uploadCover) != c.uploads {
				t.Errorf("%d uploads of a refused cover", mock.Called(uploadCover))
			}
			if n := mock.Called("POST /v1/events/create"); n != 1 {
				t.Errorf("made %d Luma events", n)
			}
		})
	}
}

// Luma has the event's details when only the cover failed: what is changed there is taken over, and
// nothing but the cover is sent.
func TestAFailedCoverLeavesLumaEditsAlone(t *testing.T) {
	for _, c := range failedCovers {
		t.Run(c.name, func(t *testing.T) {
			e, mock := coverEnv(t, c.mime, c.status)
			id := *e.view("ev-1").LumaEventID
			e.now = e.now.Add(time.Minute)
			if got := e.apply("name", "event.updated", map[string]any{"id": id, "name": "Renamed on Luma"}, e.now); got != "updated" || e.get("ev-1").Name != "Renamed on Luma" {
				t.Errorf("name: %s, %q", got, e.get("ev-1").Name)
			}
			e.now = e.now.Add(time.Minute)
			if got := e.apply("limit", "event.updated", map[string]any{"id": id, "max_capacity": 40}, e.now); got != "updated" {
				t.Errorf("limit: %s", got)
			}
			e.s.Pass(e.ctx)
			if n := mock.Called(updateEvent); n != 0 || mock.Called(uploadCover) != c.uploads {
				t.Errorf("%d updates, %d uploads after an edit on Luma", n, mock.Called(uploadCover))
			}
		})
	}
}

// The note of a failed cover ends with the next edit. A refused cover is not sent again with it, a
// new one is.
func TestAnEditEndsTheNoteOfAFailedCover(t *testing.T) {
	e, mock := coverEnv(t, "image/png", 400)
	e.now = e.now.Add(time.Minute)
	e.edit("ev-1", store.EventPatch{Name: text("Edited")})
	if got := e.view("ev-1").SyncError; got != nil {
		t.Errorf("an edit that waits still says %q", *got)
	}
	e.s.Pass(e.ctx)
	if v := e.view("ev-1"); mock.Last(updateEvent)["name"] != "Edited" || mock.Called(uploadCover) != 1 || v.SyncError == nil {
		t.Errorf("after the edit: %d uploads, %+v", mock.Called(uploadCover), v)
	}
	mock.After = nil
	e.now = e.now.Add(time.Minute)
	e.cover("image/png")
	e.s.Pass(e.ctx)
	if v := e.view("ev-1"); v.SyncError != nil || mock.Last(updateEvent)["cover_url"] == nil {
		t.Errorf("a new cover: %+v", v)
	}
}

// A failure of the event itself is what the event shows, and it keeps the edit from a change on Luma.
func TestAFailedEventWinsOverItsCover(t *testing.T) {
	e, mock := coverEnv(t, "image/png", 400)
	mock.After = func(op string) int {
		if op == updateEvent {
			return 422
		}
		return 0
	}
	e.now = e.now.Add(time.Minute)
	e.edit("ev-1", store.EventPatch{Name: text("Edited")})
	e.s.Pass(e.ctx)
	if v := e.view("ev-1"); v.SyncError == nil || strings.Contains(*v.SyncError, "cover") {
		t.Errorf("shows %+v", v)
	}
	if got := e.apply("name", "event.updated", map[string]any{"id": *e.view("ev-1").LumaEventID, "name": "On Luma"}, e.now.Add(time.Second)); got != "dashboard newer" || e.get("ev-1").Name != "Edited" {
		t.Errorf("%s, %q", got, e.get("ev-1").Name)
	}
}

// Correcting a link that failed takes its error away, also when the same save cancels the event.
func TestACorrectedLinkDropsTheOldError(t *testing.T) {
	e, h := hookedEnv(t)
	h.publish = func(Event) (Link, error) { return Link{}, errors.New("no such event") }
	e.event("ev-1", "published", "https://lu.ma/first", e.now.Add(96*time.Hour))
	e.saved("ev-1", nil)
	e.s.Pass(e.ctx)
	if e.view("ev-1").SyncError == nil {
		t.Fatal("the failed link shows no error")
	}
	e.edit("ev-1", store.EventPatch{LumaURL: text("https://lu.ma/second"), Status: text("cancelled")})
	if got := e.view("ev-1").SyncError; got != nil {
		t.Fatalf("still says %q", *got)
	}
}
