package store

import (
	"bytes"
	"context"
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

func TestForeignKeyFailureNamesTheRow(t *testing.T) {
	for _, before := range []string{"0055", "9999"} { // during a migration, and after the last one
		db, must := upgradeFrom(t, before)
		must(`PRAGMA foreign_keys=OFF`)
		must(`INSERT INTO sessions(id,user_id,expires_at) VALUES('s','nobody',1)`)
		err := migrate(context.Background(), db)
		if err == nil || !strings.Contains(err.Error(), "sessions row 1 ") || !strings.Contains(err.Error(), "users") {
			t.Errorf("from %s: %v", before, err)
		}
		must(`DELETE FROM sessions`)
		must(`PRAGMA foreign_keys=OFF`)
		must(`INSERT INTO event_host_teams(event_id,subteam_id) VALUES('no-event','no-team')`)
		err = migrate(context.Background(), db)
		if err == nil || !strings.Contains(err.Error(), "event_host_teams") {
			t.Errorf("from %s, table without row ids: %v", before, err)
		}
	}
}
