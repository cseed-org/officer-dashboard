package lumasync

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"officerdashboard/internal/managed"
	"officerdashboard/internal/store"
)

func TestPlanSwitchQueuesLinkedEvents(t *testing.T) {
	e, _ := plusEnv(t)
	e.plan(PlanNone)
	from, to := "2027-01-10", "2027-01-20"
	for _, ev := range []store.Event{
		{ID: "upcoming", StartsAt: "2026-12-01T11:00:00-08:00"},
		{ID: "recent", StartsAt: "2026-11-01T11:00:00-08:00"},
		{ID: "expired", StartsAt: "2026-11-01T19:00:00+02:00", UpdatedAt: store.Ms(e.now.UnixMilli())},
		{ID: "tentative", TentativeFrom: &from, TentativeTo: &to, UpdatedAt: store.Ms(e.now.UnixMilli())},
		{ID: "stale", TentativeFrom: &from, TentativeTo: &to, UpdatedAt: store.Ms(e.now.Add(-afterFor - time.Hour).UnixMilli())},
	} {
		url := "https://lu.ma/" + ev.ID
		ev.Name, ev.LumaURL = ev.ID, &url
		e.write(func(w *store.Queries) error { return w.InsertEvent(e.ctx, ev) })
	}
	e.plan(PlanPlus)
	if e.scalar(`SELECT count(*) FROM luma_links WHERE event_id='upcoming' AND push_pending=1`) != int64(1) {
		t.Error("Plus skipped upcoming event")
	}
	if e.scalar(`SELECT count(*) FROM luma_links WHERE event_id IN ('tentative','stale')`) != int64(0) {
		t.Error("Plus adopted an undated event")
	}
	e.plan(PlanFree)
	if e.scalar(`SELECT count(*) FROM luma_status WHERE event_id='stale'`) != int64(0) {
		t.Error("Free queued a tentative event last edited over 30 days ago")
	}
	if e.scalar(`SELECT count(*) FROM luma_status WHERE event_id='expired'`) != int64(0) {
		t.Error("Free queued a recently edited dated event outside the window")
	}
	for _, id := range []string{"recent", "tentative"} {
		if e.scalar(`SELECT count(*) FROM luma_status WHERE event_id=? AND next_check_at IS NOT NULL`, id) != int64(1) {
			t.Errorf("Free skipped %s event", id)
		}
	}
}

func TestWebhookCleanupFailureClearsRegistration(t *testing.T) {
	e, mock := plusEnv(t)
	e.s.d.Dir = managed.Dir{Path: t.TempDir()}
	if err := e.s.RegisterWebhook(e.ctx, "", allowed, allowed); err != nil {
		t.Fatal(err)
	}
	// The secret directory becomes inaccessible before replacement.
	if err := os.WriteFile(filepath.Join(e.s.d.Dir.Path, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	e.s.d.Dir.Path = filepath.Join(e.s.d.Dir.Path, "file")
	if err := e.s.RegisterWebhook(e.ctx, "", allowed, allowed); err == nil || len(mock.Webhooks) != 0 {
		t.Fatalf("expected cleanup failure after deletion, got %v with %d hooks", err, len(mock.Webhooks))
	}
	if e.scalar(`SELECT webhook_id FROM luma_settings`) != nil {
		t.Error("deleted webhook still marked registered")
	}
}
