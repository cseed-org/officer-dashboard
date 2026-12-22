package store

import (
	"database/sql"
	"strings"
	"testing"
)

// upgradeFrom builds a database at every migration before `before`, the schema an
// existing install has when the unattended updater brings in the new image.
// Foreign keys are enforced: migration 0003 turns them on.
func upgradeFrom(t *testing.T, before string) (*sql.DB, func(string, ...any)) {
	t.Helper()
	db, err := sql.Open(driverName, "file:"+t.TempDir()+"/upgrade.db")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	must := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	must(`CREATE TABLE schema_migrations(name TEXT PRIMARY KEY,applied_at INTEGER NOT NULL)`)
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() >= before {
			continue
		}
		raw, err := migrationFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range strings.Split(string(raw), "--> statement-breakpoint") {
			if strings.TrimSpace(s) != "" {
				must(s)
			}
		}
		must(`INSERT INTO schema_migrations VALUES(?,0)`, e.Name())
	}
	return db, must
}
