package store

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

// An install in use at 0070 gets two empty tables, and nothing it has is touched.
func TestNotesUpgradeKeepsWhatIsThere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, must := upgradeFrom(t, "0071")
	must(`INSERT INTO users(id,discord_id,name,role,is_owner,active) VALUES('u-owner','100000000000000005','Sam Rivera','leadership',1,1)`)
	must(`INSERT INTO events(id,name,starts_at) VALUES('ev','Mixer','2026-12-01T20:00:00Z')`)
	must(`INSERT INTO dobby_requests VALUES('u-owner','a-key-of-dobbys','sha','ev',1)`)
	tables := []string{"users", "events", "dobby_requests", "audit_log", "buildspace_launchpad_projects"}
	content := func() (out []string) {
		t.Helper()
		for _, table := range tables {
			rows, err := db.Query(`SELECT * FROM ` + table)
			if err != nil {
				t.Fatal(err)
			}
			cols, _ := rows.Columns()
			for rows.Next() {
				row := make([]any, len(cols))
				for i := range row {
					row[i] = new(any)
				}
				if err := rows.Scan(row...); err != nil {
					t.Fatal(err)
				}
				line := table
				for i := range row {
					line += "|" + cols[i] + "=" + fmt.Sprint(*row[i].(*any))
				}
				out = append(out, line)
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	before := content()
	for range 2 { // every start runs it again
		if err := migrate(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	if after := content(); len(before) != 3 || !slices.Equal(before, after) {
		t.Fatalf("before %q\nafter  %q", before, after)
	}
	var newest string
	var n int
	if err := db.QueryRow(`SELECT count(*), max(name) FROM schema_migrations`).Scan(&n, &newest); err != nil || n != MigrationCount() || newest < "0071_notes.sql" {
		t.Fatalf("%d migrations up to %s: %v", n, newest, err)
	}
	// The version before knows neither table. It deletes an event as it always did, and the notes go too.
	must(`INSERT INTO record_notes(event_id,body,updated_at) VALUES('ev','Budget',1)`)
	must(`INSERT INTO record_note_entries(event_id,key,request_sha,entry_sha,entry_bytes,created_at) VALUES('ev','k','a','b',1,1)`)
	must(`PRAGMA foreign_keys=ON`)
	must(`DELETE FROM events WHERE id='ev'`)
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM record_notes)+(SELECT count(*) FROM record_note_entries)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows of notes without their event: %v", n, err)
	}
}
