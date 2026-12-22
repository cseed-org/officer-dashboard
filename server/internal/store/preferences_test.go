package store

import (
	"context"
	"database/sql"
	"testing"
)

type countedReads struct {
	Q
	n int
}

func (q *countedReads) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	q.n++
	return q.Q.QueryRowContext(ctx, query, args...)
}

func TestUserPrefsInOneRead(t *testing.T) {
	db, ctx := teamsDB(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.W.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE club_settings SET club_timezone='Asia/Tokyo'`)
	exec(`INSERT INTO users(id,discord_id,name,role,active) VALUES('prefs','900000000000000001','Prefs','officer',1)`)
	check := func(name string, want UserPrefs, zone string) {
		t.Helper()
		reads := &countedReads{Q: db.R}
		got, err := On(reads).UserPrefs(ctx, "prefs")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.Effective.String() != zone || reads.n != 1 {
			t.Errorf("%s: zone %s after %d reads, want %s after 1", name, got.Effective, reads.n, zone)
		}
		got.Effective = nil
		if got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	check("none saved", UserPrefs{TimezonePref: TimezonePref{Mode: "club"}}, "Asia/Tokyo")
	exec(`INSERT INTO user_prefs(user_id,widget_layout,updated_at,timezone_mode,timezone,tour_version,sidebar_width) VALUES('prefs','[]',1,'manual','Europe/London',?,280)`, TourVersion)
	saved := UserPrefs{TimezonePref: TimezonePref{Mode: "manual", Zone: "Europe/London"}, WidgetLayout: "[]", TutorialSeen: true, SidebarWidth: 280}
	check("manual", saved, "Europe/London")
	exec(`UPDATE user_prefs SET timezone_mode='club'`)
	saved.Mode = "club"
	check("club, with a zone left from before", saved, "Asia/Tokyo")
	exec(`UPDATE user_prefs SET timezone_mode='auto',timezone=''`)
	saved.Mode, saved.Zone = "auto", ""
	check("automatic, none detected yet", saved, "Asia/Tokyo")
}
