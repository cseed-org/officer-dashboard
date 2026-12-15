package store

import (
	"context"
	"strings"
	"testing"
)

// 0040 on a database with people and invites: one state row, nothing started, paused or
// held, every person untouched; then each roster change that can change who belongs in the
// Access group bumps the generation, and other edits don't.
func TestAccessSyncMigrationAddsOnlyStateAndTriggers(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0040")
	must(`INSERT INTO subteams VALUES('team-events','Events')`)
	must(`INSERT INTO users(id,discord_id,name,role,is_owner,active,access_email) VALUES
	 ('u-owner','100000000000000005','Sam Rivera','leadership',1,1,'owner@example.org'),
	 ('u-dir','100000000000000001','Jordan Lee','director',0,1,NULL),
	 ('u-lead','100000000000000002','Priya Shah','leadership',0,1,NULL)`)
	must(`INSERT INTO invites(id,name,discord_id,subteam_id,invited_by,method,token_hash,expires_at,access_email,created_at) VALUES
	 ('inv-1','Alex Chen','100000000000000777','team-events','u-dir','link','h1',9999999999999,'alex@example.org',1)`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	gen := func() int64 {
		t.Helper()
		var g int64
		if err := db.QueryRow(`SELECT generation FROM access_sync_state WHERE id=1`).Scan(&g); err != nil {
			t.Fatal(err)
		}
		return g
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM access_sync_state WHERE paused=0 AND group_id IS NULL AND group_fingerprint IS NULL AND drift_at IS NULL AND held_plan IS NULL`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("state rows = %d, %v", n, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM users WHERE access_email='owner@example.org' AND active=1`).Scan(&n); err != nil || n != 1 {
		t.Fatal("a person changed")
	}
	start := gen()
	for _, change := range []string{
		`UPDATE users SET access_email='new@example.org' WHERE id='u-owner'`,
		`UPDATE users SET active=0 WHERE id='u-dir'`,
		`UPDATE users SET is_owner=1 WHERE id='u-lead'`,
		`INSERT INTO users(id,discord_id,name,role,active) VALUES('u-3','100000000000000009','New','officer',1)`,
		`DELETE FROM users WHERE id='u-3'`,
		`UPDATE invites SET access_email='alex2@example.org' WHERE id='inv-1'`,
		`DELETE FROM invites WHERE id='inv-1'`,
	} {
		before := gen()
		must(change)
		if gen() == before {
			t.Errorf("%s didn't bump the generation", change)
		}
	}
	before := gen()
	must(`UPDATE users SET title='VP' WHERE id='u-owner'`)
	if gen() != before {
		t.Error("an unrelated edit bumped the generation")
	}
	if gen() <= start {
		t.Fatal("no bumps")
	}
	if err := migrate(context.Background(), db); err != nil { // every start reruns it: a no-op
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM access_sync_state`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("state rows after a rerun = %d", n)
	}
}

// F-9: the snapshot's expired-invite check uses the audit index, not a scan of the audit log.
func TestAccessPeopleQueryUsesTheAuditIndex(t *testing.T) {
	t.Parallel()
	db, err := OpenReady(t.TempDir() + "/plan.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.R.Query(`EXPLAIN QUERY PLAN ` + accessPeopleSQL)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	joined := strings.Join(plan, "\n")
	if !strings.Contains(joined, "USING INDEX audit_entity_idx") || strings.Contains(joined, "SCAN a") {
		t.Fatalf("query plan:\n%s", joined)
	}
}
