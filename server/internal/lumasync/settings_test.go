package lumasync

import (
	"testing"
	"time"

	"officerdashboard/internal/store"
)

func TestPlanSwitchQueuesLinkedEvents(t *testing.T) {
	e, _ := plusEnv(t)
	e.plan(PlanNone)
	e.event("upcoming", "published", "https://lu.ma/upcoming", e.now.Add(time.Hour))
	e.event("recent", "published", "https://lu.ma/recent", e.now.Add(time.Hour-afterFor))
	e.event("tentative", "published", "https://lu.ma/tbd", e.now)
	e.write(func(w *store.Queries) error {
		return w.Exec(e.ctx, `UPDATE events SET starts_at = '2026-12-01T11:00:00-08:00' WHERE id = 'upcoming';
			UPDATE events SET starts_at = '2026-11-01T11:00:00-08:00' WHERE id = 'recent';
			UPDATE events SET starts_at = NULL, ends_at = NULL, starts_at_ms = NULL, tentative_from = '2027-01-10', tentative_to = '2027-01-20' WHERE id = 'tentative'`)
	})
	e.plan(PlanPlus)
	if e.scalar(`SELECT count(*) FROM luma_links WHERE event_id='upcoming' AND push_pending=1`) != int64(1) {
		t.Error("Plus skipped upcoming event")
	}
	e.plan(PlanFree)
	for _, id := range []string{"recent", "tentative"} {
		if e.scalar(`SELECT count(*) FROM luma_status WHERE event_id=? AND next_check_at IS NOT NULL`, id) != int64(1) {
			t.Errorf("Free skipped %s event", id)
		}
	}
}
