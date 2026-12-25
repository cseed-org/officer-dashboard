package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"officerdashboard/internal/lumasync"
)

// Luma Plus sends the club's time zone with each event.
func TestLumaPlusSendsTheClubZone(t *testing.T) {
	t.Parallel()
	e, mock, _ := lumaEnv(t)
	owner, officer := e.owner(), e.officer()
	e.exec(`UPDATE club_settings SET club_timezone = 'America/New_York' WHERE id = 1`)
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
	starts := testNow.Add(72 * time.Hour).UTC().Format(time.RFC3339)
	e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Zoned", "startsAt": starts, "status": "published"}, officer))
	e.srv.luma.Pass(context.Background())
	if b := mock.Last("POST /v1/events/create"); b == nil || b["timezone"] != "America/New_York" {
		t.Fatalf("create %v", b)
	}
}

// A refresh whose figures could not be saved fails instead of showing the old ones as new.
func TestLumaRefreshFailsWhenTheFiguresAreNotSaved(t *testing.T) {
	t.Parallel()
	fake := &lumaFake{}
	e, _, _ := lumaEnv(t, func(c *Config) {
		c.LumaProvider = func(string) lumasync.Provider { return fake }
	})
	owner, officer := e.owner(), e.officer()
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "free"}, owner))
	starts := testNow.Add(72 * time.Hour).UTC().Format(time.RFC3339)
	id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Free event", "startsAt": starts, "lumaUrl": "https://lu.ma/free-event"}, officer)).str("event", "id")
	e.mustOK(e.post("/api/events/"+id+"/luma/refresh", nil, officer))
	e.exec(`CREATE TRIGGER no_status BEFORE UPDATE ON luma_status BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	e.clock = e.clock.Add(2 * time.Minute)
	if r := e.post("/api/events/"+id+"/luma/refresh", nil, officer); r.Status < 400 {
		t.Fatalf("refresh answered %d %s", r.Status, r.Raw)
	}
}

// Only an owner pastes or removes the Luma key, as in Settings → Connections.
func TestLumaKeyIsOwnerOnly(t *testing.T) {
	t.Parallel()
	e, _, dir := lumaEnv(t)
	director := connectionsDirector(e)
	e.mustOK(e.get(lumaSettingsPath, director))
	expectStatus(t, "key saved by a manager", e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, director), 403)
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, e.owner()))
	expectStatus(t, "key removed by a manager", e.do("DELETE", lumaSettingsPath+"/key", nil, director), 403)
	if _, err := os.Stat(filepath.Join(dir, "luma-api-key")); err != nil {
		t.Fatalf("the key was removed: %v", err)
	}
}
