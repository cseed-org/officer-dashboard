//go:build linux

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"officerdashboard/internal/store"
)

func TestHostDiscordSettingsMuteBackupAndUpdaterMessages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard.db")
	t.Setenv("DB_PATH", path)
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ids := []string{"host.backup.pressure", "host.backup.budget", "host.backup.blocked", "host.backup.outbox-failed", "host.backup.outbox-dropped", "host.backup.failed", "host.backup.paused", "host.backup.stopped", "host.test.backup", "host.update.success", "host.update.failed", "host.worker.read"}
	for _, id := range ids {
		if err := db.Write(context.Background(), func(q *store.Queries) error { return q.SetDiscordMessage(context.Background(), id, false) }); err != nil {
			t.Fatal(err)
		}
	}
	sent := 0
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent++
		json.NewEncoder(w).Encode(map[string]string{"id": "receipt"})
	}))
	defer hook.Close()
	t.Setenv("DISCORD_WEBHOOK_URL", hook.URL)
	for _, id := range ids {
		if discordEnabled(id) {
			t.Fatalf("%s enabled", id)
		}
		notifyFor(id, "muted alert")
	}
	if sent != 0 {
		t.Fatalf("%d muted alerts sent", sent)
	}
	notifyFor("host.update.blocked", "unmuted alert")
	if sent != 1 {
		t.Fatalf("unmuted alert did not send: %d", sent)
	}
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "missing.db"))
	if !discordEnabled("host.backup.failed") {
		t.Fatal("missing database muted alert")
	}
}

func TestDiscordRelayPublishesOnlyHostSettingsWithAuthentication(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard.db")
	t.Setenv("DB_PATH", path)
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.Write(context.Background(), func(q *store.Queries) error {
		if err := q.SetDiscordMessage(context.Background(), "request.submitted", false); err != nil {
			return err
		}
		return q.SetDiscordMessage(context.Background(), "host.worker.read", false)
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer cancel()
		if r.URL.Path != "/discord-settings" || r.Method != "PUT" || r.Header.Get("Authorization") != "Bearer test-bearer" {
			t.Errorf("wrong request: %s %s", r.Method, r.URL.Path)
		}
		var body struct{ Messages map[string]bool }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body.Messages) != 1 || body.Messages["host.worker.read"] {
			t.Errorf("wrong settings: %v", body.Messages)
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer sink.Close()
	t.Setenv("BACKUP_SINK_URL", sink.URL)
	t.Setenv("BACKUP_BEARER_SECRET", "test-bearer")
	relayDiscordSettings(ctx)
}
