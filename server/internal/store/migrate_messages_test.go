package store

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestOpenWarnsAboutANewerDatabase(t *testing.T) {
	var logged bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(was)

	path := t.TempDir() + "/newer.db"
	reopen := func() *DB {
		t.Helper()
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := reopen()
	if logged.Len() > 0 {
		t.Fatalf("a database of this version logged %q", logged.String())
	}
	if _, err := db.W.Exec(`INSERT INTO schema_migrations VALUES('9998_later.sql',0),('9999_last.sql',0)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	reopen().Close()
	if got := logged.String(); !strings.Contains(got, "level=WARN") || !strings.Contains(got, "9998_later.sql, 9999_last.sql") {
		t.Fatalf("logged %q", got)
	}
}
