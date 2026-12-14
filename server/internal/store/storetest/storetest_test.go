package storetest

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"officerdashboard/internal/store"
)

// describe lists the schema, the applied migrations and the number of rows in each table.
func describe(t *testing.T, db *store.DB) []string {
	t.Helper()
	list := func(query string) []string {
		rows, err := db.R.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := list(`SELECT type||' '||name||' '||tbl_name||' '||coalesce(sql,'') FROM sqlite_schema ORDER BY type, name`)
	out = append(out, list(`SELECT 'migration '||name FROM schema_migrations ORDER BY name`)...)
	for _, table := range list(`SELECT name FROM sqlite_schema WHERE type='table' ORDER BY name`) {
		out = append(out, fmt.Sprint(table, " rows ", list(`SELECT count(*) FROM "`+table+`"`)))
	}
	return out
}

// Every test that opens the copy relies on this: it is what the migrations make of an empty file.
func TestCopiedTemplateEqualsAFreshlyMigratedDatabase(t *testing.T) {
	fresh, err := store.Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	want := describe(t, fresh)
	if len(want) < store.MigrationCount() {
		t.Fatalf("the fresh database describes only %d things", len(want))
	}
	for _, name := range []string{"first.db", "second.db"} {
		db, err := Open(filepath.Join(t.TempDir(), name))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		got := describe(t, db)
		for _, line := range got {
			if !slices.Contains(want, line) {
				t.Errorf("%s has, and a fresh database lacks: %s", name, line)
			}
		}
		for _, line := range want {
			if !slices.Contains(got, line) {
				t.Errorf("%s lacks, and a fresh database has: %s", name, line)
			}
		}
		// The next copy must not see this one's data.
		if _, err := db.W.Exec(`INSERT INTO users(id,discord_id,name) VALUES('u','100000000000000001','N')`); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOpenRefusesAnExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "taken.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, err := Open(path); err == nil {
		db.Close()
		t.Fatal("the template replaced an existing database")
	}
}
