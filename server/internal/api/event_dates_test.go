package api

import (
	"fmt"
	"testing"
)

var springSocial = map[string]any{"name": "Spring social", "hostTeamIds": []string{"team-events"}, "tentativeFrom": "2027-01-10", "tentativeTo": "2027-01-12"}

// A date that arrives with a Luma ingest replaces the tentative range.
func TestIngestDateEndsTheTentativeRange(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "luma", "scopes": []string{"ingest:luma"}}, e.director())).str("plaintext")
	id := e.mustOK(e.post("/api/events", with(springSocial, "lumaId", "evt-spring"), e.officer())).str("event", "id")
	e.mustOK(e.post("/api/ingest/luma", map[string]any{"event": map[string]any{"lumaId": "evt-spring", "name": "Spring social", "startsAt": "2027-01-11T18:00:00-08:00"}, "guests": []any{}}, bearer(token)))
	got := e.mustOK(e.get("/api/events/"+id, e.officer()))
	if got.str("event", "startsAt") == "" || got.at("event", "tentativeFrom") != nil || got.at("event", "tentativeTo") != nil {
		t.Fatalf("after the ingest: %s", got.Raw)
	}
}

// A range on an event with a date needs startsAt null; a tentative event's range can change in part.
func TestARangeDoesNotJoinAFixedDate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	patch := func(id string, body map[string]any) reply { return e.do("PATCH", "/api/events/"+id, body, e.officer()) }
	fixed := e.mustOK(e.post("/api/events", map[string]any{"name": "Fixed", "hostTeamIds": []string{"team-events"}, "startsAt": "2027-01-11T18:00:00-08:00"}, e.officer())).str("event", "id")
	for _, body := range []map[string]any{{"tentativeFrom": "2027-01-10"}, {"tentativeTo": "2027-01-12"}, {"tentativeFrom": "2027-01-12", "tentativeTo": "2027-01-10"}, {"tentativeFrom": "2027-01-10", "tentativeTo": "2027-01-12"}} {
		expectStatus(t, fmt.Sprint(body), patch(fixed, body), 400)
	}
	if n := e.scalar(`SELECT count(*) FROM events WHERE id = ? AND tentative_from IS NULL AND tentative_to IS NULL`, fixed); n != int64(1) {
		t.Fatal("a refused range was stored")
	}
	e.mustOK(patch(fixed, map[string]any{"tentativeFrom": nil, "tentativeTo": nil, "location": "Hall"}))
	got := e.mustOK(patch(fixed, map[string]any{"startsAt": nil, "tentativeFrom": "2027-01-10", "tentativeTo": "2027-01-12"}))
	if got.str("event", "startsAt") != "" || got.str("event", "tentativeFrom") != "2027-01-10" {
		t.Fatalf("converted: %s", got.Raw)
	}
	if got = e.mustOK(patch(fixed, map[string]any{"tentativeTo": "2027-01-20"})); got.str("event", "tentativeFrom") != "2027-01-10" || got.str("event", "tentativeTo") != "2027-01-20" {
		t.Fatalf("part of the range: %s", got.Raw)
	}
	if got = e.mustOK(patch(fixed, map[string]any{"startsAt": "2027-01-15T18:00:00-08:00"})); got.str("event", "startsAt") == "" || got.at("event", "tentativeFrom") != nil {
		t.Fatalf("dated: %s", got.Raw)
	}
}
