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
