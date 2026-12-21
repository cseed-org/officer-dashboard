package api

import (
	"context"
	"testing"
	"time"
)

// Luma Plus sends the club's time zone with each event.
func TestLumaPlusSendsTheClubZone(t *testing.T) {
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
