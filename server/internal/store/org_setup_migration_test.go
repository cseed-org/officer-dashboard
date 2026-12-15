package store

import (
	"context"
	"database/sql"
	"testing"
)

// 0043 decides, once, whether an install still needs organization setup. Only an install
// nobody uses yet does: an empty database, or one holding nothing but the bootstrap owner.
func TestOrgSetupMigrationMarksOnlyInstallsInUseComplete(t *testing.T) {
	t.Parallel()
	const owner = `INSERT INTO users(id,discord_id,name,role,is_owner,active,created_at,updated_at) VALUES('u-owner','100000000000000001','Owner','leadership',1,1,1,1)`
	const second = `INSERT INTO users(id,discord_id,name,role,active,created_at,updated_at) VALUES('u-two','100000000000000002','Two','officer',1,1,1)`
	cases := []struct {
		name     string
		rows     []string
		complete bool
	}{
		{"empty database", nil, false},
		{"only the bootstrap owner", []string{owner}, false},
		{"a profile", []string{owner, `INSERT INTO officer_profiles(user_id,subteam_id,phone,birthday) VALUES('u-owner','team-design','+12065550100','01-15')`}, true},
		{"an invite", []string{owner, `INSERT INTO invites(id,name,discord_id,subteam_id,invited_by,method,token_hash,created_at) VALUES('i1','New','100000000000000009','team-design','u-owner','link','h',1)`}, true},
		{"two users", []string{owner, second}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, must := upgradeFrom(t, "0043")
			for _, row := range tc.rows {
				must(row)
			}
			if err := migrate(context.Background(), db); err != nil {
				t.Fatal(err)
			}
			var name string
			var done sql.NullInt64
			if err := db.QueryRow(`SELECT org_name,org_setup_completed_at FROM club_settings WHERE id=1`).Scan(&name, &done); err != nil {
				t.Fatal(err)
			}
			if tc.complete && (!done.Valid || done.Int64 <= 0 || name != "CSEED") {
				t.Fatalf("an install in use must be complete and named CSEED: name=%q done=%v", name, done)
			}
			if !tc.complete && (done.Valid || name != "") {
				t.Fatalf("a new install must need setup: name=%q done=%v", name, done)
			}
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil || n != MigrationCount() {
				t.Fatalf("migrations applied = %d, want %d (%v)", n, MigrationCount(), err)
			}
			if err := migrate(context.Background(), db); err != nil { // every start reruns it
				t.Fatal(err)
			}
		})
	}
}

// Setup completes exactly once: a second call changes nothing, including the time.
func TestCompleteOrgSetupHappensOnce(t *testing.T) {
	t.Parallel()
	db, err := OpenReady(t.TempDir() + "/org.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	ctx := context.Background()
	if at, err := db.Read().OrgSetupCompletedAt(ctx); err != nil || at != nil {
		t.Fatalf("a new database needs setup: %v %v", at, err)
	}
	err = db.Write(ctx, func(w *Queries) error {
		if first, err := w.CompleteOrgSetup(ctx, 100); err != nil || !first {
			t.Errorf("first completion: %v %v", first, err)
		}
		if first, err := w.CompleteOrgSetup(ctx, 200); err != nil || first {
			t.Errorf("second completion must be a no-op: %v %v", first, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if at, err := db.Read().OrgSetupCompletedAt(ctx); err != nil || at == nil || *at != 100 {
		t.Fatalf("completion time = %v, %v", at, err)
	}
}
