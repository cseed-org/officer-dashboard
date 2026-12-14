package storetest

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/store"
)

// describe lists the schema and every row of every table. Only the time a migration ran
// (applied_at) is left out: it differs between any two databases.
func describe(t *testing.T, db *store.DB) []string {
	t.Helper()
	list := func(query string, args ...any) []string {
		rows, err := db.R.Query(query, args...)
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
	for _, table := range list(`SELECT name FROM sqlite_schema WHERE type='table' ORDER BY name`) {
		columns := list(`SELECT '"'||name||'"' FROM pragma_table_info(?) WHERE NOT (? = 'schema_migrations' AND name = 'applied_at')`, table, table)
		row := `quote(` + strings.Join(columns, `)||','||quote(`) + `)`
		out = append(out, list(`SELECT ?||': '||`+row+` FROM "`+table+`" ORDER BY 1`, table)...)
	}
	return out
}

func difference(got, want []string) []string {
	var out []string
	for _, line := range got {
		if !slices.Contains(want, line) {
			out = append(out, "only in the copy: "+line)
		}
	}
	for _, line := range want {
		if !slices.Contains(got, line) {
			out = append(out, "missing from the copy: "+line)
		}
	}
	if len(out) == 0 && len(got) != len(want) {
		out = append(out, "a line is repeated")
	}
	return out
}

// Every test that opens the copy relies on this: it is what the migrations make of an empty
// file. The copied file is read before store.Open, which would apply a missing migration.
func TestCopiedTemplateEqualsAFreshlyMigratedDatabase(t *testing.T) {
	fresh, err := store.Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	want := describe(t, fresh)
	for _, row := range []string{"schema_migrations: '0000_init.sql'", "program_tracks: 'buildher'"} {
		if !slices.ContainsFunc(want, func(line string) bool { return strings.HasPrefix(line, row) }) {
			t.Fatalf("the description of a fresh database lacks %q", row)
		}
	}
	copied := func(name string) (path string) {
		path = filepath.Join(t.TempDir(), name)
		if err := writeCopy(path); err != nil {
			t.Fatal(err)
		}
		db, err := store.OpenReadOnly(path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.CloseReadOnly()
		for _, line := range difference(describe(t, db), want) {
			t.Errorf("%s: %s", name, line)
		}
		return path
	}
	db, err := store.Open(copied("first.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// The comparison sees one changed default and one missing migration…
	for _, change := range []string{`UPDATE program_tracks SET name='changed' WHERE id='buildher'`, `DELETE FROM schema_migrations WHERE name='0000_init.sql'`} {
		before := len(difference(describe(t, db), want))
		if _, err := db.W.Exec(change); err != nil {
			t.Fatal(err)
		}
		if len(difference(describe(t, db), want)) <= before {
			t.Errorf("not noticed: %s", change)
		}
	}
	// …and the next copy does not have them.
	copied("second.db")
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
