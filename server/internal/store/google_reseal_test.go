package store

import (
	"database/sql"
	"strings"
	"testing"
)

func TestUnopenableGoogleGrantsIterationError(t *testing.T) {
	db, err := sql.Open(driverName, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
 CREATE VIEW google_calendar_tokens AS SELECT '' AS sealed_refresh_token;
 CREATE VIEW org_google_account AS SELECT '' AS sealed_refresh;
 CREATE VIEW drive_google_account AS SELECT 'bad' AS sealed_refresh UNION ALL SELECT abs(-9223372036854775808);`)
	if err != nil {
		t.Fatal(err)
	}
	q := Queries{q: db}
	n, err := q.UnopenableGoogleGrants(t.Context(), func(string) bool { return false })
	if n != 1 || err == nil || !strings.Contains(err.Error(), "integer overflow") {
		t.Fatalf("got %d, %v; want one grant then overflow", n, err)
	}
}
