//go:build cgo

package sinkbundle

import (
	"database/sql"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

// wranglerMigrationsTable is the statement Wrangler 4.168.0 sends before the first
// migration (packages/wrangler/src/d1/migrations/helpers.ts, getCreateMigrationsTableQuery).
const wranglerMigrationsTable = `CREATE TABLE IF NOT EXISTS "d1_migrations"(
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT UNIQUE,
		applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL
);`

// Review G-9 of #129 (second pass): the pinned definitions are checked against what real
// SQLite stores after the migration is applied the way Wrangler sends it, not only against
// the fake, whose fixtures come from the same parser. D1 is SQLite, so this is the best
// evidence short of a real account.
func TestPinnedDefinitionsMatchWhatSQLiteStores(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "backups.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(wranglerMigrationsTable); err != nil {
		t.Fatal(err)
	}
	sources := repoSources(t)
	var names []string
	for n := range sources {
		if strings.HasPrefix(n, MigrationsDir+"/") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		// One request per migration: the file, then its record (buildMigrationQuery).
		body := strings.ReplaceAll(string(sources[n]), "\r\n", "\n") + "\nINSERT INTO \"d1_migrations\" (name) values ('" + filepath.Base(n) + "');"
		if _, err := db.Exec(body); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}

	rows, err := db.Query(SchemaSQL)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	stored := map[string]string{}
	for rows.Next() {
		var typ, name string
		var def sql.NullString
		if err := rows.Scan(&typ, &name, &def); err != nil {
			t.Fatal(err)
		}
		stored[name] = NormalizeSQL(def.String)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, defs := range []map[string]string{TableDefinitions, TriggerDefinitions} {
		for name, want := range defs {
			if stored[name] != want {
				t.Errorf("%s: SQLite stores\n%q\nsinkbundle pins\n%q", name, stored[name], want)
			}
		}
	}
	var applied []string
	recs, err := db.Query(AppliedSQL)
	if err != nil {
		t.Fatal(err)
	}
	defer recs.Close()
	for recs.Next() {
		var n string
		if err := recs.Scan(&n); err != nil {
			t.Fatal(err)
		}
		applied = append(applied, n)
	}
	if strings.Join(applied, ",") != strings.Join(MigrationNames, ",") {
		t.Errorf("d1_migrations holds %v; sinkbundle expects %v", applied, MigrationNames)
	}
}
