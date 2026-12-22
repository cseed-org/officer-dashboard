package api

import (
	"context"
	"strings"
	"testing"
	"time"
)

// plusEvent is a published event that Luma Plus put on Luma.
func plusEvent(t *testing.T, e *testEnv) string {
	t.Helper()
	owner := e.owner()
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
	id := e.mustOK(e.post("/api/events", with(draftEvent, "status", "published"), e.officer())).str("event", "id")
	e.srv.luma.Pass(context.Background())
	if e.scalar(`SELECT luma_event_id FROM luma_links WHERE event_id = ?`, id) == nil {
		t.Fatal("the event is not on Luma")
	}
	e.clock = e.clock.Add(time.Minute)
	return id
}

// 03-events-013: Plus keeps the Luma event it is linked to, so a new link is refused.
func TestPlusRefusesANewLumaLink(t *testing.T) {
	e, _, _ := lumaEnv(t)
	id := plusEvent(t, e)
	path := "/api/events/" + id
	r := e.do("PATCH", path, map[string]any{"lumaUrl": "https://lu.ma/another"}, e.officer())
	expectStatus(t, "new link", r, 400)
	if !strings.Contains(string(r.Raw), `"lumaUrl"`) {
		t.Errorf("no lumaUrl issue: %s", r.Raw)
	}
	e.exec(`UPDATE events SET luma_url = 'https://lu.ma/same' WHERE id = ?`, id)
	e.mustOK(e.do("PATCH", path, map[string]any{"lumaUrl": "https://lu.ma/same", "name": "Renamed"}, e.officer()))
	e.mustOK(e.do("PATCH", path, map[string]any{"lumaUrl": nil}, e.officer()))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "free"}, e.owner()))
	e.mustOK(e.do("PATCH", path, map[string]any{"lumaUrl": "https://lu.ma/another"}, e.officer()))
}
