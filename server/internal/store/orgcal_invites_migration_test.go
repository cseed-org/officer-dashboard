package store

import (
	"context"
	"testing"
)

// Migration 0051 (#187, #188): an active .ics address that differs from the account email
// becomes the calendar email; the invitee rebuild keeps every row and its cascade; the
// roster triggers bump the invite generation; External's Google prefix is the neutral
// [CSEED] (Q-3).
func TestOrgCalendarInvitesUpgrade(t *testing.T) {
	db, must := upgradeFrom(t, "0051")
	must(`INSERT INTO users(id,discord_id,name,email,role,is_owner,active) VALUES
 ('u-diff','100000000000000001','Ana','ana@uw.edu','officer',0,1),
 ('u-same','100000000000000002','Ben','ben@uw.edu','officer',0,1),
 ('u-none','100000000000000003','Cam','cam@uw.edu','officer',0,1),
 ('u-inactive','100000000000000004','Dee','dee@uw.edu','officer',0,1)`)
	must(`INSERT INTO calendar_emails VALUES('c1','u-diff','ana.cal@gmail.com',1),('c2','u-diff','old@gmail.com',0),
 ('c3','u-same','ben@uw.edu',1),('c4','u-inactive','dee@gmail.com',0)`)
	must(`INSERT INTO org_cal_events(id,calendar_key,title,starts_at,ends_at,created_at,updated_at,google_event_id) VALUES
 ('m1','internal','Sync','2026-12-10T18:00:00Z','2026-12-10T19:00:00Z',1,1,'g1'),('m2','external','Partner','2026-12-11T18:00:00Z','2026-12-11T19:00:00Z',1,1,NULL)`)
	must(`INSERT INTO org_cal_invitees VALUES('m1','user','u-diff'),('m1','email','x@acme.com'),('m2','subteam','team-design')`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	got := map[string]*string{}
	rows, err := db.Query(`SELECT id,calendar_email FROM users`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		var v *string
		if err = rows.Scan(&id, &v); err != nil {
			t.Fatal(err)
		}
		got[id] = v
	}
	rows.Close()
	if got["u-diff"] == nil || *got["u-diff"] != "ana.cal@gmail.com" {
		t.Fatalf("differing active address not carried over: %v", got["u-diff"])
	}
	for _, id := range []string{"u-same", "u-none", "u-inactive"} {
		if got[id] != nil {
			t.Fatalf("%s got calendar email %q", id, *got[id])
		}
	}
	var n int
	if err = db.QueryRow(`SELECT count(*) FROM org_cal_invitees`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("invitees after rebuild: %d %v", n, err)
	}
	must(`INSERT INTO org_cal_invitees VALUES('m2','all','')`)
	var key *string
	if err = db.QueryRow(`SELECT google_calendar_key FROM org_cal_events WHERE id='m1'`).Scan(&key); err != nil || key == nil || *key != "internal" {
		t.Fatalf("google_calendar_key: %v %v", key, err)
	}
	var prefix string
	if err = db.QueryRow(`SELECT title_prefix FROM org_calendars WHERE key='external'`).Scan(&prefix); err != nil || prefix != "CSEED" {
		t.Fatalf("external prefix %q %v", prefix, err)
	}
	gen := func() (g int64) {
		t.Helper()
		if err := db.QueryRow(`SELECT generation FROM org_cal_invite_state`).Scan(&g); err != nil {
			t.Fatal(err)
		}
		return
	}
	g0 := gen()
	must(`UPDATE users SET calendar_email='cam@gmail.com' WHERE id='u-none'`)
	if gen() == g0 {
		t.Fatal("calendar email change did not bump the invite generation")
	}
	g1 := gen()
	must(`UPDATE users SET name='Cameron' WHERE id='u-none'`)
	if gen() != g1 {
		t.Fatal("a name change bumped the invite generation")
	}
	if _, err = db.Exec(`UPDATE users SET calendar_email='Not An Email' WHERE id='u-none'`); err == nil {
		t.Fatal("calendar_email CHECK accepted a malformed address")
	}
	// The invitee rebuild keeps the cascade from org_cal_events.
	must(`PRAGMA foreign_keys=ON`)
	must(`DELETE FROM org_cal_events WHERE id='m1'`)
	if err = db.QueryRow(`SELECT count(*) FROM org_cal_invitees WHERE event_id='m1'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("cascade lost: %d %v", n, err)
	}
}
