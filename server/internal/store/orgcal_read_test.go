package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

// saveBetween saves a change just before the second query of a read.
type saveBetween struct {
	Q
	queries int
	save    func()
}

func (q *saveBetween) QueryContext(ctx context.Context, s string, args ...any) (*sql.Rows, error) {
	if q.queries++; q.queries == 2 {
		q.save()
	}
	return q.Q.QueryContext(ctx, s, args...)
}

// An event comes with the invitees it had: never the old event with the new ones.
func TestOrgEventIsReadWithItsOwnInvitees(t *testing.T) {
	db, err := OpenReady(t.TempDir() + "/read.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	start, end := "2026-11-24T18:00:00Z", "2026-11-24T19:00:00Z"
	save := func(title string, invitees ...OrgInvitee) {
		t.Helper()
		if err := db.Write(ctx, func(q *Queries) error {
			return q.SaveOrgEvent(ctx, OrgEvent{ID: "m1", CalendarKey: "internal", Title: title, StartsAt: &start, EndsAt: &end, SourceKind: "manual", Invitees: invitees}, false)
		}); err != nil {
			t.Fatal(err)
		}
	}
	save("Old", OrgInvitee{"user", "u2"}, OrgInvitee{"subteam", "t1"}, OrgInvitee{"user", "u1"})
	read := &saveBetween{Q: db.R, save: func() { save("New") }}
	e, err := On(read).OrgEvent(ctx, "m1")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(e.Title, e.Invitees); got != "Old[{subteam t1} {user u1} {user u2}]" {
		t.Errorf("read as %s", got)
	}
	save("New")
	if e, err = db.Read().OrgEvent(ctx, "m1"); err != nil || e.Title != "New" || e.Invitees == nil || len(e.Invitees) != 0 {
		t.Errorf("without invitees: %+v %v", e, err)
	}
}
