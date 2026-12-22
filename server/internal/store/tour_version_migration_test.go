package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// Migration 0062 shows the new tour once to everyone, whoever finished the older one included.
func TestTourVersionMigrationResetsFinishedTours(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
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
		if entry.Name() >= "0062" {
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
	must(`INSERT INTO users(id,discord_id,name,role,is_owner,active) VALUES
		('u-done','100000000000000001','Done','officer',0,1),('u-new','100000000000000002','New','officer',0,1)`)
	must(`INSERT INTO user_prefs(user_id,widget_layout,updated_at,dashboard_tutorial_seen,sidebar_width) VALUES
		('u-done','[]',1,1,280),('u-new','[]',1,0,0)`)
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	q := &Queries{q: db}
	seen := func(id string, want bool) {
		t.Helper()
		if got, err := q.UserPrefs(ctx, id); err != nil || got.TutorialSeen != want {
			t.Fatalf("%s: seen %v, %v; want %v", id, got.TutorialSeen, err, want)
		}
	}
	seen("u-done", false)
	seen("u-new", false)
	seen("u-nobody", false)
	if p, err := q.UserPrefs(ctx, "u-done"); err != nil || p.SidebarWidth != 280 {
		t.Fatalf("the rest of their preferences changed: width %d, %v", p.SidebarWidth, err)
	}
	if err := q.SaveDashboardTutorialSeen(ctx, "u-done", true); err != nil {
		t.Fatal(err)
	}
	seen("u-done", true)
	seen("u-new", false)
	// A later tour shows again to whoever finished this one.
	must(`UPDATE user_prefs SET tour_version=? WHERE user_id='u-done'`, TourVersion-1)
	seen("u-done", false)
	// Finishing setup asks for the tour again.
	if err := q.SaveDashboardTutorialSeen(ctx, "u-done", false); err != nil {
		t.Fatal(err)
	}
	seen("u-done", false)
}
