package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// Migration 0054 keeps an event's host officer as its lead, makes whoever created a hostless
// event its lead, and moves the one host team into the host teams.
func TestEventHostsMigrationBackfillsLeadAndTeams(t *testing.T) {
	t.Parallel()
	db, err := sql.Open(driverName, "file:"+t.TempDir()+"/upgrade.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	must := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	must(`CREATE TABLE schema_migrations(name TEXT PRIMARY KEY,applied_at INTEGER NOT NULL)`)
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "0054" {
			continue
		}
		raw, err := migrationFS.ReadFile("migrations/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range strings.Split(string(raw), "--> statement-breakpoint") {
			if strings.TrimSpace(statement) != "" {
				must(statement)
			}
		}
		must(`INSERT INTO schema_migrations VALUES(?,0)`, entry.Name())
	}
	must(`INSERT INTO subteams(id,name) VALUES('team-events','Events')`)
	must(`INSERT INTO users(id,discord_id,name,role,is_owner,active) VALUES
		('u-host','100000000000000001','Host','officer',0,1),('u-maker','100000000000000002','Maker','officer',0,1),('u-other','100000000000000003','Other','officer',0,1)`)
	must(`INSERT INTO events(id,name,starts_at,host_user_id,host_subteam_id) VALUES
		('hosted','Hosted','2026-12-01T19:00:00Z','u-host','team-events'),
		('made','Made','2026-12-02T19:00:00Z',NULL,NULL),
		('orphan','Orphan','2026-12-03T19:00:00Z',NULL,NULL)`)
	must(`INSERT INTO audit_log(id,actor_user_id,action,entity_type,entity_id,created_at) VALUES
		('a1','u-maker','event.created','event','made',1),('a2','u-other','event.updated','event','made',2),
		('a3','u-other','event.created','event','hosted',1),('a4',NULL,'event.created','event','orphan',1)`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	lead := map[string]string{}
	rows, err := db.Query(`SELECT id, coalesce(host_user_id,'') FROM events`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, u string
		if err := rows.Scan(&id, &u); err != nil {
			t.Fatal(err)
		}
		lead[id] = u
	}
	rows.Close()
	if lead["hosted"] != "u-host" || lead["made"] != "u-maker" || lead["orphan"] != "" {
		t.Fatalf("leads %v", lead)
	}
	q := On(db)
	hosts, err := q.EventHostsFor(context.Background(), []string{"hosted", "made", "orphan"})
	if err != nil {
		t.Fatal(err)
	}
	if h := hosts["hosted"]; h == nil || len(h.Officers) != 1 || h.Officers[0] != "u-host" || len(h.Teams) != 1 || h.Teams[0] != "team-events" {
		t.Fatalf("hosted %+v", h)
	}
	if h := hosts["made"]; h == nil || len(h.Officers) != 1 || h.Officers[0] != "u-maker" || len(h.Teams) != 0 {
		t.Fatalf("made %+v", h)
	}
	if hosts["orphan"] != nil {
		t.Fatalf("orphan %+v", hosts["orphan"])
	}
}
