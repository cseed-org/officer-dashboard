package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"officerdashboard/internal/backupcadence"
)

func TestBackupSettingsAuthorization(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const path = "/api/settings/backups"
	update := map[string]any{"d1Schedule": "daily", "driveSchedule": "monthly"}
	raw, err := json.Marshal(update)
	if err != nil {
		t.Fatal(err)
	}
	owner := e.owner()
	e.mustOK(e.do("PUT", "/api/subteams/team-operations/permissions/manage_connections", nil, owner))
	service := bearer(e.mustOK(e.post("/api/admin/tokens", map[string]any{
		"name": "backup-settings-test", "scopes": []string{"agent:jobs"},
	}, owner)).str("plaintext"))
	for _, call := range []struct {
		method string
		body   any
	}{{"GET", nil}, {"PUT", update}} {
		for _, c := range []struct {
			name string
			who  actor
			want int
		}{
			{"without permission", e.officer(), http.StatusForbidden},
			{"manage_connections", e.as("user-marcus"), http.StatusOK},
			{"owner", owner, http.StatusOK},
			{"service token", service, http.StatusUnauthorized},
		} {
			expectStatus(t, call.method+" "+c.name, e.do(call.method, path, call.body, c.who), c.want)
		}
	}

	// Exercise the same principal that MCP uses when it dispatches as an owner.
	mux := http.NewServeMux()
	e.srv.routes(mux)
	ownerUser, err := e.db.Read().UserByID(context.Background(), "user-leadership")
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT"} {
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req = req.WithContext(context.WithValue(req.Context(), principalKey{}, principal{user: ownerUser, agentID: "grant-1"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s as MCP agent: %d, want %d", method, rec.Code, http.StatusForbidden)
		}
	}
}

func TestBackupSettingsValidationAndAudit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const path = "/api/settings/backups"
	owner := e.owner()
	e.exec(`INSERT INTO backup_settings(id, d1_schedule, d1_utc_hour, drive_schedule) VALUES(1, 'daily', 9, 'monthly')`)
	current := e.mustOK(e.get(path, owner))
	if current.str("d1Schedule") != "daily" || current.num("d1UtcHour") != 9 || current.str("driveSchedule") != "monthly" {
		t.Fatalf("wrong saved settings: %s", current.Raw)
	}
	update := map[string]any{"d1Schedule": "6h", "driveSchedule": "weekly"}
	for _, body := range []map[string]any{
		{"d1Schedule": "weekly", "driveSchedule": "monthly"},
		{"d1Schedule": "daily", "driveSchedule": "daily"},
		{"d1Schedule": "daily", "driveSchedule": "off", "d1UtcHour": 24},
		{"d1Schedule": "daily", "driveSchedule": "off", "d1UtcHour": 2.5},
		{"driveSchedule": "off"},
	} {
		expectStatus(t, "invalid settings", e.do("PUT", path, body, owner), 400)
	}
	for range 2 {
		saved := e.mustOK(e.do("PUT", path, update, owner))
		if saved.str("d1Schedule") != "6h" || saved.str("driveSchedule") != "weekly" || saved.num("d1UtcHour") != 9 {
			t.Fatalf("wrong update: %s", saved.Raw)
		}
	}
	const query = `FROM audit_log WHERE action = 'backup_settings.updated' AND entity_id = '1'`
	var count int
	if err := e.db.R.QueryRow("SELECT count(*) " + query).Scan(&count); err != nil || count != 1 {
		t.Fatalf("audit rows = %d, %v", count, err)
	}
	var actor, beforeJSON, afterJSON string
	if err := e.db.R.QueryRow("SELECT actor_user_id, before_json, after_json "+query).Scan(&actor, &beforeJSON, &afterJSON); err != nil {
		t.Fatal(err)
	}
	var before, after backupcadence.Settings
	if json.Unmarshal([]byte(beforeJSON), &before) != nil || json.Unmarshal([]byte(afterJSON), &after) != nil ||
		actor != "user-leadership" || before.D1Schedule != backupcadence.D1Daily || before.DriveSchedule != backupcadence.DriveMonthly ||
		after.D1Schedule != backupcadence.D1SixHours || after.DriveSchedule != backupcadence.DriveWeekly || after.D1UTCHour != 9 {
		t.Fatalf("wrong audit entry: %s -> %s", beforeJSON, afterJSON)
	}
}
