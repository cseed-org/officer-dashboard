package store

import (
	"context"
	"testing"
)

// 0041 adds a nullable source to access_sync_members on a populated database: every row and
// its state survive with source NULL (counted as an account's, the cautious side), a rerun is a
// no-op, and the previous image's statements still work against the new schema (rollback).
func TestAccessSyncSourceMigrationIsAdditive(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0041")
	must(`INSERT INTO access_sync_members(email,state,added_at,changed_at,note) VALUES
	 ('a@example.org','added',1,1,NULL),('b@example.org','removing',1,2,NULL),('c@example.org','missing',1,3,'removed in Cloudflare by hand')`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM access_sync_members WHERE source IS NULL`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("rows with no source = %d, %v", n, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM access_sync_members WHERE email='b@example.org' AND state='removing' AND changed_at=2`).Scan(&n); err != nil || n != 1 {
		t.Fatal("a row changed")
	}
	// The previous image's upsert (no source column) still works.
	must(`INSERT INTO access_sync_members(email,state,added_at,changed_at,note) VALUES('a@example.org','added',5,5,NULL)
 ON CONFLICT(email) DO UPDATE SET state=excluded.state, added_at=coalesce(excluded.added_at, access_sync_members.added_at), changed_at=excluded.changed_at, note=excluded.note`)
	if _, err := db.Exec(`INSERT INTO access_sync_members(email,state,changed_at,source) VALUES('d@example.org','added',1,'nobody')`); err == nil {
		t.Fatal("an unknown source was accepted")
	}
	if err := migrate(context.Background(), db); err != nil { // every start reruns it
		t.Fatal(err)
	}
}
