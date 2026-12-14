package api

import (
	"testing"
)

var springSocial = map[string]any{"name": "Spring social", "hostTeamIds": []string{"team-events"}, "tentativeFrom": "2027-01-10", "tentativeTo": "2027-01-12"}

// A date that arrives with a Luma ingest replaces the tentative range.
func TestIngestDateEndsTheTentativeRange(t *testing.T) {
	e := newEnv(t)
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "luma", "scopes": []string{"ingest:luma"}}, e.director())).str("plaintext")
	id := e.mustOK(e.post("/api/events", with(springSocial, "lumaId", "evt-spring"), e.officer())).str("event", "id")
	e.mustOK(e.post("/api/ingest/luma", map[string]any{"event": map[string]any{"lumaId": "evt-spring", "name": "Spring social", "startsAt": "2027-01-11T18:00:00-08:00"}, "guests": []any{}}, bearer(token)))
	got := e.mustOK(e.get("/api/events/"+id, e.officer()))
	if got.str("event", "startsAt") == "" || got.at("event", "tentativeFrom") != nil || got.at("event", "tentativeTo") != nil {
		t.Fatalf("after the ingest: %s", got.Raw)
	}
}
