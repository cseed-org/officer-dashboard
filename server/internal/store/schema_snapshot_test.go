package store

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateSchema = flag.Bool("update", false, "rewrite schema.sql from the migrations")

const schemaHeader = `-- Generated from the migrations, for reading; nothing runs it. From server/:
-- go test ./internal/store -run TestSchemaSnapshot -update
`

func TestSchemaSnapshot(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "schema.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.R.Query(`SELECT sql FROM sqlite_master WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite\_%' ESCAPE '\'
		ORDER BY tbl_name, CASE type WHEN 'table' THEN 0 WHEN 'view' THEN 1 WHEN 'index' THEN 2 ELSE 3 END, name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := schemaHeader
	for rows.Next() {
		var sql string
		if err := rows.Scan(&sql); err != nil {
			t.Fatal(err)
		}
		got += "\n" + strings.ReplaceAll(sql, "\r\n", "\n") + ";\n" // CRLF: a Windows checkout of the migrations
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if *updateSchema {
		if err := os.WriteFile("schema.sql", []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile("schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(raw) {
		t.Fatal("schema.sql is stale; run: go test ./internal/store -run TestSchemaSnapshot -update")
	}
}

// The runner applies files in name order and remembers names: two with one number would both run.
func TestMigrationNumbersAreUniqueWithoutNewGaps(t *testing.T) {
	names, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	next := 0
	for _, name := range names {
		if next == 60 { // never used on main
			next++
		}
		if want := fmt.Sprintf("migrations/%04d_", next); !strings.HasPrefix(name, want) {
			t.Fatalf("%s, want %s…", name, want)
		}
		next++
	}
}
