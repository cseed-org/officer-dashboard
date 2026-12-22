package store

import (
	"context"
	"testing"
)

// A failed read of the inbox token is an error, not "no token" (which re-reads everything).
func TestOrgInboxSyncTokenReportsDatabaseErrors(t *testing.T) {
	db, err := Open(t.TempDir() + "/inbox.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if token, err := db.Read().OrgInboxSyncToken(ctx); token != "" || err != nil {
		t.Fatalf("no token yet: %q %v", token, err)
	}
	if err := db.Write(ctx, func(q *Queries) error { return q.SetOrgInboxState(ctx, "sync-1", 1) }); err != nil {
		t.Fatal(err)
	}
	if token, err := db.Read().OrgInboxSyncToken(ctx); token != "sync-1" || err != nil {
		t.Fatalf("stored token: %q %v", token, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if token, err := db.Read().OrgInboxSyncToken(cancelled); err == nil {
		t.Fatalf("a failed query reads as %q with no error", token)
	}
}

// A deleted source is new work: an old error does not stay on its queued push.
func TestDeleteOrgSourceQueuesAFreshJob(t *testing.T) {
	x := newTDB(t)
	ctx := context.Background()
	q := On(x.db)
	source, start, end := "e1", "2026-11-24T10:00:00Z", "2026-11-24T11:00:00Z"
	if err := q.SaveOrgEvent(ctx, OrgEvent{ID: "event-e1", CalendarKey: "events", Title: "Social", StartsAt: &start, EndsAt: &end, SourceKind: "event", SourceID: &source}, true); err != nil {
		t.Fatal(err)
	}
	x.must(`UPDATE org_cal_outbox SET attempts=3,next_attempt_at=99,last_error='refused'`)
	if err := q.DeleteOrgSource(ctx, "event", source, 1); err != nil {
		t.Fatal(err)
	}
	var fresh bool
	if err := x.db.QueryRow(`SELECT o.attempts=0 AND o.next_attempt_at=0 AND o.last_error IS NULL AND o.revision=e.revision FROM org_cal_outbox o JOIN org_cal_events e ON e.id=o.event_id`).Scan(&fresh); err != nil || !fresh {
		t.Fatal(fresh, err)
	}
}
