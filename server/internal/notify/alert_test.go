package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAlertForMutedMessageKeepsSharedCooldownAndLogsMuted(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Count only deliveries; local processes sometimes probe loopback ports with HEAD /.
		if r.Method != "POST" || r.URL.Query().Get("wait") != "true" {
			w.WriteHeader(400)
			return
		}
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		got = append(got, m["content"].(string))
		mu.Unlock()
		w.WriteHeader(204)
	}))
	defer srv.Close()
	var logs bytes.Buffer
	now := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	a := NewAlerter(srv.URL, slog.New(slog.NewTextHandler(&logs, nil)))
	a.Now = func() time.Time { return now }
	a.DiscordEnabled = func(_ context.Context, id string) bool { return id != "muted" }
	ctx := context.Background()

	// A muted message logs, but neither posts nor uses the cooldown it shares.
	if !a.AlertFor(ctx, "muted", "shared", "muted alert") {
		t.Fatal("muted alert was not logged")
	}
	if !strings.Contains(logs.String(), "muted=true") || !strings.Contains(logs.String(), "message_id=muted") {
		t.Errorf("muted alert log does not say it was muted: %s", logs.String())
	}
	if a.AlertFor(ctx, "muted", "shared", "muted again") {
		t.Error("a muted alert ignored its own cooldown")
	}
	if !a.AlertFor(ctx, "enabled", "shared", "enabled alert") {
		t.Fatal("a muted alert consumed the shared cooldown")
	}
	if a.AlertFor(ctx, "other", "shared", "same cooldown") {
		t.Error("an enabled message skipped the shared cooldown")
	}
	logs.Reset()
	now = now.Add(61 * time.Minute)
	if !a.AlertFor(ctx, "other", "shared", "after an hour") {
		t.Error("shared cooldown did not expire")
	}
	if strings.Contains(logs.String(), "muted=") {
		t.Errorf("enabled alert logged as muted: %s", logs.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != "enabled alert" || got[1] != "after an hour" {
		t.Fatalf("posted %v", got)
	}
}

func TestAlertsPostContentOncePerKeyPerHour(t *testing.T) {
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		got = append(got, m)
		w.WriteHeader(204)
	}))
	defer srv.Close()
	now := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	a := NewAlerter(srv.URL, nil)
	a.Now = func() time.Time { return now }
	ctx := context.Background()
	if !a.Alert(ctx, "drive-quota", "Drive is 71% full") {
		t.Fatal("first alert not sent")
	}
	if a.Alert(ctx, "drive-quota", "Drive is 72% full") {
		t.Error("second alert within the hour was sent")
	}
	if !a.Alert(ctx, "drive-revoked", "Drive access revoked") {
		t.Error("another key was rate-limited")
	}
	now = now.Add(61 * time.Minute)
	if !a.Alert(ctx, "drive-quota", "Drive is 73% full") {
		t.Error("alert after an hour not sent")
	}
	if len(got) != 3 || got[0]["content"] != "Drive is 71% full" {
		t.Fatalf("posted %v", got)
	}
	if m, _ := got[0]["allowed_mentions"].(map[string]any); m == nil || len(m["parse"].([]any)) != 0 {
		t.Errorf("mentions not disabled: %v", got[0])
	}
	var nilAlerter *Alerter
	if nilAlerter.Alert(ctx, "k", "m") {
		t.Error("nil alerter reported sending")
	}
	if !NewAlerter("", nil).Alert(ctx, "k", "m") {
		t.Error("console fallback did not log")
	}
}
