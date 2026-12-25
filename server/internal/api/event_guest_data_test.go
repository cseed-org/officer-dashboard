package api

import (
	"fmt"
	"testing"
	"time"
)

func (e *testEnv) guestData(id string) string {
	e.t.Helper()
	item := findByID(e.mustOK(e.get("/api/events?limit=200", e.officer())), "items", id)
	if item == nil {
		e.t.Fatalf("event %s is not in the list", id)
	}
	return item["guestData"].(string)
}

func TestEventListGuestData(t *testing.T) {
	t.Parallel()
	const starts, ends = "2026-10-20T18:00:00-07:00", "2026-10-20T20:00:00-07:00"
	during, after := time.Date(2026, 10, 21, 2, 0, 0, 0, time.UTC), time.Date(2026, 10, 21, 3, 0, 0, 0, time.UTC)
	before := during.AddDate(0, 0, -3)
	guests := func(at time.Time, rows string) func(*testEnv, string) {
		return func(e *testEnv, id string) {
			e.clock = at
			e.mustOK(e.importCSV(guestHead+rows, "eventId", id))
		}
	}
	const approved = "gst-1,Ann,ann@example.org,approved,\n"
	for _, tc := range []struct {
		name, want string
		steps      []func(*testEnv, string)
	}{
		{"nothing", "none", nil},
		{"list from before", "early", []func(*testEnv, string){guests(before, approved)}},
		{"list from during", "early", []func(*testEnv, string){guests(during, approved)}},
		{"list from the end on", "final", []func(*testEnv, string){guests(after, approved)}},
		{"the same file again afterwards", "final", []func(*testEnv, string){guests(before, approved), guests(after, approved)}},
		{"checked in during", "final", []func(*testEnv, string){guests(during, "gst-1,Ann,ann@example.org,approved,2026-10-20T18:05:00-07:00\n")}},
		{"everyone declined", "final", []func(*testEnv, string){guests(after, "gst-1,Ann,ann@example.org,declined,\n")}},
		{"a check of the file only", "none", []func(*testEnv, string){func(e *testEnv, id string) {
			e.clock = after
			e.mustOK(e.importCSV(guestHead+approved, "eventId", id, "dryRun", "true"))
		}}},
		{"reflections only", "none", []func(*testEnv, string){func(e *testEnv, id string) {
			e.clock = after
			e.survey(id, "ann@example.org,2026-10-21T09:00:00Z\n")
		}}},
		{"a survey after an early list", "early", []func(*testEnv, string){guests(before, approved), func(e *testEnv, id string) {
			e.clock = after
			e.survey(id, "ann@example.org,2026-10-21T09:00:00Z\n")
		}}},
		{"No Luma", "notNeeded", []func(*testEnv, string){guests(before, approved), func(e *testEnv, id string) {
			e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"noLuma": true}, e.officer()))
		}}},
		{"Plus read it afterwards", "final", []func(*testEnv, string){guests(before, approved), func(e *testEnv, id string) {
			e.exec(`INSERT INTO luma_guests(event_id, guest_id, email, status, updated_at) VALUES(?, 'gst-1', 'ann@example.org', 'approved', ?)`, id, after.UnixMilli())
			e.exec(`INSERT INTO luma_status(event_id, ok_at) VALUES(?, ?)`, id, after.UnixMilli())
		}}},
		{"Plus read it before", "early", []func(*testEnv, string){guests(before, approved), func(e *testEnv, id string) {
			e.exec(`INSERT INTO luma_guests(event_id, guest_id, email, status, updated_at) VALUES(?, 'gst-1', 'ann@example.org', 'approved', ?)`, id, before.UnixMilli())
			e.exec(`INSERT INTO luma_status(event_id, ok_at) VALUES(?, ?)`, id, after.UnixMilli())
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			id := e.mustOK(e.post("/api/events", map[string]any{"name": "Social", "hostTeamIds": []string{"team-events"}, "startsAt": starts, "endsAt": ends, "status": "published"}, e.officer())).str("event", "id")
			for _, step := range tc.steps {
				step(e, id)
			}
			e.clock = testNow
			if got := e.guestData(id); got != tc.want {
				t.Fatalf("guestData %q, want %q", got, tc.want)
			}
		})
	}
}

// The ingest API records no import batch.
func TestIngestedGuestsCountAsRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "luma", "scopes": []string{"ingest:luma"}}, e.director())).str("plaintext")
	for i, starts := range []string{"2026-10-20T18:00:00-07:00", "2026-11-20T18:00:00-08:00"} {
		id := e.mustOK(e.post("/api/ingest/luma", map[string]any{
			"event":  map[string]any{"lumaId": fmt.Sprintf("evt-ingest-%d", i), "name": "Ingested", "startsAt": starts},
			"guests": []any{map[string]any{"email": "ann@example.org"}},
		}, bearer(token))).str("eventId")
		if got, want := e.guestData(id), []string{"final", "early"}[i]; got != want {
			t.Fatalf("starts %s: guestData %q, want %q", starts, got, want)
		}
	}
}

// After an early read by Luma Plus, a guest from the ingest API says that there is a later list. One
// that Luma added alone does not.
func TestIngestAfterAnEarlyPlusRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "luma", "scopes": []string{"ingest:luma"}}, e.director())).str("plaintext")
	ingest := func(at time.Time, email string) string {
		e.clock = at
		return e.mustOK(e.post("/api/ingest/luma", map[string]any{
			"event":  map[string]any{"lumaId": "evt-ingest", "name": "Ingested", "startsAt": "2026-10-20T18:00:00-07:00", "endsAt": "2026-10-20T20:00:00-07:00"},
			"guests": []any{map[string]any{"email": email}},
		}, bearer(token))).str("eventId")
	}
	before, after := time.Date(2026, 10, 18, 2, 0, 0, 0, time.UTC), time.Date(2026, 10, 21, 4, 0, 0, 0, time.UTC)
	id := ingest(before, "ann@example.org")
	e.exec(`INSERT INTO luma_guests(event_id, guest_id, email, status, updated_at) VALUES(?, 'gst-1', 'ann@example.org', 'approved', ?)`, id, before.UnixMilli())
	e.exec(`INSERT INTO luma_status(event_id, ok_at) VALUES(?, ?)`, id, before.UnixMilli())
	e.exec(`INSERT INTO luma_guests(event_id, guest_id, email, status, updated_at) VALUES(?, 'gst-2', 'bo@example.org', 'approved', ?)`, id, after.UnixMilli())
	e.exec(`INSERT INTO event_guests(id, event_id, email, luma_guest_id, source, created_at) VALUES('row-2', ?, 'bo@example.org', 'gst-2', 'api', ?)`, id, after.UnixMilli())
	if got := e.guestData(id); got != "early" {
		t.Fatalf("a guest Luma added: guestData %q, want early", got)
	}
	ingest(after, "cy@example.org")
	if got := e.guestData(id); got != "final" {
		t.Fatalf("a guest from the ingest API: guestData %q, want final", got)
	}
}

// A tentative event is over after its last day, in the club's time zone.
func TestTentativeGuestDataWaitsForTheLastDay(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/events", with(springSocial, "tentativeFrom", "2026-10-19", "tentativeTo", "2026-10-20", "status", "published"), e.officer())).str("event", "id")
	for _, tc := range []struct {
		at   time.Time
		want string
	}{{time.Date(2026, 10, 21, 6, 59, 0, 0, time.UTC), "early"}, {time.Date(2026, 10, 21, 7, 0, 0, 0, time.UTC), "final"}} {
		e.clock = tc.at
		e.mustOK(e.importCSV(guestHead+"gst-1,Ann,ann@example.org,approved,\n", "eventId", id))
		e.clock = testNow
		if got := e.guestData(id); got != tc.want {
			t.Fatalf("read at %s: guestData %q, want %q", tc.at, got, tc.want)
		}
	}
}
