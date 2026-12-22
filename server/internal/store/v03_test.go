package store

import (
	"context"
	"fmt"
	"testing"
)

func TestV03CalendarDatabaseGuards(t *testing.T) {
	t.Parallel()
	x := newTDB(t)
	for i := 0; i < 5; i++ {
		x.must(`INSERT INTO calendar_emails(id,user_id,email,active) VALUES(?,'u1',?,?)`, fmt.Sprint(i), fmt.Sprintf("email%d@example.org", i), i == 0)
	}
	x.rejects("at most 5", `INSERT INTO calendar_emails(id,user_id,email) VALUES('six','u1','six@example.org')`)
	x.rejects("UNIQUE", `UPDATE calendar_emails SET active=1 WHERE id='1'`)
	x.must(`INSERT INTO users(id,discord_id,name) VALUES('u2','100000000000000002','Other')`)
	x.rejects("CHECK", `INSERT INTO calendar_emails(id,user_id,email) VALUES('upper','u2','UPPER@example.org')`)
	x.must(`INSERT INTO calendar_emails(id,user_id,email) VALUES('other','u2','other@example.org')`)
	x.rejects("at most 5", `UPDATE calendar_emails SET user_id='u1' WHERE id='other'`)
}

func TestV03UpgradePreservesReferencesAndIntegrityTriggers(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0005")
	must(`INSERT INTO users(id,discord_id,name,role) VALUES('boss','100000000000000001','Boss','director')`)
	must(`INSERT INTO sessions(id,user_id,expires_at) VALUES('session','boss',9999999999999)`)
	must(`INSERT INTO audit_log(id,actor_user_id,action,entity_type) VALUES('audit','boss','test','user')`)
	must(`INSERT INTO events(id,name,starts_at,host_user_id) VALUES('event','Test','2026-11-01T00:00:00Z','boss')`)
	var path string
	if err := db.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	db.Close()
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	for _, table := range []string{"users", "sessions", "audit_log", "events"} {
		var n int
		if err := upgraded.R.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("%s count %d: %v", table, n, err)
		}
	}
	if _, err := upgraded.W.Exec(`UPDATE users SET role='leadership',is_owner=1 WHERE id='boss'`); err != nil {
		t.Fatal(err)
	}
	if _, err := upgraded.W.Exec(`UPDATE users SET active=0 WHERE id='boss'`); err == nil {
		t.Fatal("last owner guard lost")
	}
	if _, err := upgraded.W.Exec(`UPDATE audit_log SET action='changed'`); err == nil {
		t.Fatal("audit immutability lost")
	}
	var triggers int
	if err := upgraded.R.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name LIKE 'journal_%'`).Scan(&triggers); err != nil || triggers < 10 {
		t.Fatalf("journal triggers %d: %v", triggers, err)
	}
	if _, err := upgraded.W.ExecContext(context.Background(), `INSERT INTO sessions(id,user_id,expires_at) VALUES('bad','missing',0)`); err == nil {
		t.Fatal("foreign key enforcement not restored")
	}
}
