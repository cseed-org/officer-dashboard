package store

import (
	"context"
	"testing"
)

func TestOrgCalendarUpgradePreservesEventsAndReferences(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0031")
	must(`INSERT INTO events(id,name,starts_at) VALUES('e','Preserved','2026-11-21T18:00:00Z')`)
	must(`INSERT INTO event_covers VALUES('e','image/png',x'0001','cover',1)`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var name string
	if err := db.QueryRow(`SELECT name FROM events JOIN event_covers ON event_covers.event_id=events.id`).Scan(&name); err != nil || name != "Preserved" {
		t.Fatalf("lost event/cover: %s %v", name, err)
	}
	must(`INSERT INTO events(id,name,starts_at,tentative_from,tentative_to) VALUES('tentative','Tentative',NULL,'2026-11-21','2026-11-28')`)
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil || n != MigrationCount() {
		t.Fatalf("migration count %d: %v", n, err)
	}
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
}
