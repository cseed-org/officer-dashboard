package store

import (
	"context"
	"testing"
)

// 0042 adds who took an email over, and when, to access_sync_members on a populated database:
// every row survives untouched with both NULL (not taken over), a rerun is a no-op, and the
// previous image's statements still work against the new schema (rollback). On a rollback the
// previous image reads a taken-over row as an ordinary account email it added, so it goes
// through the same guards; only Release is unavailable there.
func TestAccessSyncTakeOverMigrationIsAdditive(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0042")
	must(`INSERT INTO access_sync_members(email,state,added_at,changed_at,note,source) VALUES
	 ('a@example.org','added',1,1,NULL,'account'),('b@example.org','removing',1,2,NULL,NULL),('c@example.org','missing',1,3,'removed in Cloudflare by hand','invite')`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM access_sync_members WHERE taken_over_at IS NULL AND taken_over_by IS NULL`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("rows not taken over = %d, %v", n, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM access_sync_members WHERE email='c@example.org' AND state='missing' AND changed_at=3 AND source='invite' AND added_at=1`).Scan(&n); err != nil || n != 1 {
		t.Fatal("a row changed")
	}
	// The previous image's upsert (it names neither new column) still works, and keeps a
	// take-over recorded on the row.
	must(`UPDATE access_sync_members SET taken_over_at=9, taken_over_by='u-owner' WHERE email='a@example.org'`)
	must(`INSERT INTO access_sync_members(email,state,added_at,changed_at,note,source) VALUES('a@example.org','removing',NULL,5,NULL,NULL)
 ON CONFLICT(email) DO UPDATE SET state=excluded.state, added_at=coalesce(excluded.added_at, access_sync_members.added_at), changed_at=excluded.changed_at, note=excluded.note,
 source=coalesce(excluded.source, access_sync_members.source)`)
	if err := db.QueryRow(`SELECT count(*) FROM access_sync_members WHERE email='a@example.org' AND state='removing' AND taken_over_at=9 AND taken_over_by='u-owner'`).Scan(&n); err != nil || n != 1 {
		t.Fatal("the previous image's upsert lost the take-over")
	}
	if err := migrate(context.Background(), db); err != nil { // every start reruns it
		t.Fatal(err)
	}
}

// Release forgets only a taken-over row that is still only recorded: never one a pass is
// removing, one marked removed by hand, or one that wasn't taken over.
func TestReleaseForgetsOnlyARecordedTakeOver(t *testing.T) {
	t.Parallel()
	db, err := OpenReady(t.TempDir() + "/release.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	ctx := context.Background()
	err = db.Write(ctx, func(w *Queries) error {
		for _, e := range []string{"a@example.org", "b@example.org", "c@example.org", "e@example.org"} {
			if ok, err := w.TakeOverAccessMember(ctx, e, "u-owner", 5); err != nil || !ok {
				return err
			}
		}
		if err := w.SetAccessMember(ctx, "b@example.org", "removing", nil, nil, nil, 6); err != nil {
			return err
		}
		if err := w.SetAccessMember(ctx, "c@example.org", "missing", nil, nil, nil, 6); err != nil {
			return err
		}
		if err := w.SetAccessMember(ctx, "d@example.org", "added", nil, nil, nil, 6); err != nil {
			return err
		}
		// e: the dashboard added it again itself since (an add time): its own now (review F-5).
		added := int64(8)
		if err := w.SetAccessMember(ctx, "e@example.org", "added", &added, nil, nil, 8); err != nil {
			return err
		}
		for _, e := range []string{"b@example.org", "c@example.org", "d@example.org", "e@example.org"} {
			if ok, err := w.ReleaseAccessMember(ctx, e); err != nil || ok {
				t.Errorf("released %s: %v %v", e, ok, err)
			}
		}
		if ok, err := w.ReleaseAccessMember(ctx, "a@example.org"); err != nil || !ok {
			t.Errorf("didn't release a recorded take-over: %v %v", ok, err)
		}
		// Taking over an email already the dashboard's is refused; one removed by hand may be.
		if ok, _ := w.TakeOverAccessMember(ctx, "d@example.org", "u-owner", 7); ok {
			t.Error("took over an email already recorded as the dashboard's")
		}
		if ok, _ := w.TakeOverAccessMember(ctx, "c@example.org", "u-owner", 7); !ok {
			t.Error("couldn't take over an email marked removed by hand")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
