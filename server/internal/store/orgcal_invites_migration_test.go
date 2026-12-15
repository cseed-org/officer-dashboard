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
	t.Parallel()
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

// Migration 0052 (Q-1): upcoming Events invite every officer; past Events, Programs and
// meetings keep their invitees; Events and Programs send invitations.
func TestOrgCalendarAudienceBackfill(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0052")
	must(`INSERT INTO org_cal_events(id,calendar_key,title,starts_at,ends_at,tentative_from,tentative_to,all_day,source_kind,created_at,updated_at) VALUES
 ('event-next','events','Next','2099-01-01T18:00:00Z','2099-01-01T19:00:00Z',NULL,NULL,0,'event',1,1),
 ('event-tent','events','Maybe','',NULL,'2099-02-01','2099-02-03',1,'event',1,1),
 ('event-past','events','Past','2001-01-01T18:00:00Z','2001-01-01T19:00:00Z',NULL,NULL,0,'event',1,1),
 ('program-p','programs','Lab','2099-01-01T18:00:00Z','2099-01-01T19:00:00Z',NULL,NULL,0,'program',1,1),
 ('m1','internal','Sync','2099-01-01T18:00:00Z','2099-01-01T19:00:00Z',NULL,NULL,0,'manual',1,1)`)
	must(`UPDATE org_cal_events SET starts_at=NULL WHERE id='event-tent'`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	got := column(t, db, `SELECT event_id||':'||kind FROM org_cal_invitees ORDER BY event_id`)
	if got != "event-next:all,event-tent:all" {
		t.Fatal("audience:", got)
	}
	if got := column(t, db, `SELECT id||':'||send_invites FROM org_cal_events ORDER BY id`); got != "event-next:1,event-past:1,event-tent:1,m1:0,program-p:1" {
		t.Fatal("send_invites:", got)
	}
}
