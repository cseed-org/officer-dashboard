package storetest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"officerdashboard/internal/store"
)

// dump lists the schema and every row, without the time each migration ran.
func dump(t *testing.T, db *store.DB) []string {
	t.Helper()
	read := func(query string) (out []string) {
		rows, err := db.R.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		columns, _ := rows.Columns()
		values, into := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			into[i] = &values[i]
		}
		for rows.Next() {
			if err := rows.Scan(into...); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprint(values))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := read(`SELECT type, name, sql FROM sqlite_schema ORDER BY type, name`)
	for _, table := range read(`SELECT name FROM sqlite_schema WHERE type='table' ORDER BY name`) { // "[name]", which SQLite reads as a quoted name
		columns := "*"
		if table == "[schema_migrations]" {
			columns = "name"
		}
		for _, row := range read(`SELECT ` + columns + ` FROM ` + table + ` ORDER BY 1`) {
			out = append(out, table+row)
		}
	}
	return out
}

func TestTemplateEqualsAFreshlyMigratedDatabase(t *testing.T) {
	fresh, err := store.Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	raw, err := template()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "copy.db")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	// Read only: store.Open would apply a missing migration.
	db, err := store.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.CloseReadOnly()
	got, want := dump(t, db), dump(t, fresh)
	if len(got) != len(want) {
		t.Errorf("%d schema entries and rows, want %d", len(got), len(want))
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Fatalf("the copy has %s\nwant %s", got[i], want[i])
		}
	}
}

func TestOpenGivesEachTestItsOwnDatabase(t *testing.T) {
	dir := t.TempDir()
	first, err := Open(filepath.Join(dir, "first.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if _, err := first.W.Exec(`INSERT INTO users(id,discord_id,name) VALUES('u','100000000000000001','N')`); err != nil {
		t.Fatal(err)
	}
	second, err := Open(filepath.Join(dir, "second.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	var users int
	if err := second.R.QueryRow(`SELECT count(*) FROM users`).Scan(&users); err != nil || users != 0 {
		t.Errorf("the second copy has %d users (%v)", users, err)
	}
	if db, err := Open(filepath.Join(dir, "first.db")); err == nil {
		db.Close()
		t.Error("Open replaced an existing database")
	}
}
