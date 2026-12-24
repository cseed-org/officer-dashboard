package lumasync

import (
	"errors"
	"testing"
	"time"
)

// Only a read of the whole list says how recent it is: not one guest's change, nor a failed read.
func TestOnlyAFullReadDatesTheGuestList(t *testing.T) {
	ann := Guest{ID: "gst-1", Email: "ann@example.org", Status: "approved"}
	bo := Guest{ID: "gst-2", Email: "bo@example.org", Status: "pending_approval"}
	for _, tc := range []struct {
		name   string
		guests []Guest
	}{{"two guests", []Guest{ann, bo}}, {"one guest", []Guest{bo}}} {
		t.Run(tc.name, func(t *testing.T) {
			e, h := hookedEnv(t)
			e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
			e.saved("ev-1", nil)
			e.s.Pass(e.ctx)
			var failed error
			h.guests = func() ([]Guest, error) { return tc.guests, failed }
			refresh := func() {
				t.Helper()
				if err := e.s.Refresh(e.ctx, "ev-1"); err != nil {
					t.Fatal(err)
				}
			}
			want := func(why string, at time.Time) {
				t.Helper()
				lists, err := e.db.Read().EventGuestLists(e.ctx, []string{"ev-1"})
				if err != nil {
					t.Fatal(err)
				}
				if got := lists["ev-1"]; !got.HasGuests || got.ReadAt != at.UnixMilli() {
					t.Fatalf("%s: %+v, want it read at %d", why, got, at.UnixMilli())
				}
			}
			edit := func() {
				t.Helper()
				if err := e.s.SetGuest(e.ctx, "ev-1", "gst-2", "approved", allowed); err != nil {
					t.Fatal(err)
				}
			}
			joins := func(id string) {
				t.Helper()
				if out := e.apply("hook-"+id, "guest.registered", map[string]any{"id": id, "user_email": id + "@example.org", "approval_status": "approved", "event": map[string]any{"id": "evt-ev-1"}}, e.now); out != "guest saved" {
					t.Fatal(out)
				}
			}

			e.now = e.now.Add(time.Hour)
			refresh()
			before := e.now
			want("read before the event", before)
			e.now = e.now.Add(120 * time.Hour)
			edit()
			want("one guest approved", before)
			joins("gst-8")
			want("one guest joined", before)

			failed = nil
			refresh()
			after := e.now
			want("read after the event", after)
			e.now = e.now.Add(time.Hour)
			failed = errors.New("Luma answered 500")
			refresh()
			want("a failed read later", after)
			joins("gst-9")
			want("a guest joined later", after)
		})
	}

	e, h := hookedEnv(t)
	e.event("ev-1", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-1", nil)
	e.s.Pass(e.ctx)
	h.guests = func() ([]Guest, error) { return []Guest{ann, bo}, nil }
	if err := e.s.Refresh(e.ctx, "ev-1"); err != nil {
		t.Fatal(err)
	}
	early := e.now.UnixMilli()
	e.now = e.now.Add(120 * time.Hour)
	h.guests = func() ([]Guest, error) { return nil, errors.New("Luma answered 500") }
	if err := e.s.Refresh(e.ctx, "ev-1"); err != nil {
		t.Fatal(err)
	}
	if err := e.s.SetGuest(e.ctx, "ev-1", "gst-2", "approved", allowed); err != nil {
		t.Fatal(err)
	}
	lists, err := e.db.Read().EventGuestLists(e.ctx, []string{"ev-1"})
	if err != nil || lists["ev-1"].ReadAt != early {
		t.Fatalf("a failed read and an approval after an early list: %+v %v", lists["ev-1"], err)
	}
}
