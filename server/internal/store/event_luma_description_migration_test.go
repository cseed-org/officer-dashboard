package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// Migration 0073 keeps every description as the notes and copies it into the Luma description of
// the events that Luma Plus manages. What belongs to an event, its order and its indexes stay.
func TestLumaDescriptionMigrationCopiesOnlyLinkedEvents(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0073")
	count := func(query string) int {
		t.Helper()
		var n int
		if err := db.QueryRow(query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	must(`INSERT INTO events(id,name,starts_at,description,luma_url,luma_id) VALUES
		('z-page','By page','2026-12-01T19:00:00Z','Page text','https://lu.ma/page',NULL),
		('m-import','By import','2026-12-02T19:00:00Z','Import text',NULL,'evt-import'),
		('a-plus','By Plus','2026-12-03T19:00:00Z','Plus text',NULL,NULL),
		('b-waits','Create waits','2026-12-04T19:00:00Z','Internal text',NULL,NULL),
		('c-plain','Plain','2026-12-05T19:00:00Z','Plain text',NULL,NULL),
		('d-empty','Linked, no text','2026-12-06T19:00:00Z',NULL,'https://lu.ma/empty',NULL)`)
	must(`INSERT INTO luma_links(event_id,luma_event_id,push_pending) VALUES('a-plus','evt-plus',1),('b-waits',NULL,1)`)
	must(`INSERT INTO event_guests(id,event_id,email) VALUES('g-1','a-plus','guest@example.org')`)
	history := count(`SELECT count(*) FROM event_calendar_history`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	events, err := On(db).Events(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range events {
		luma := "none"
		if e.LumaDescription != nil {
			luma = *e.LumaDescription
		}
		notes := "none"
		if e.Description != nil {
			notes = *e.Description
		}
		got = append(got, fmt.Sprintf("%s: %s / %s", e.ID, notes, luma))
	}
	want := "z-page: Page text / none\nm-import: Import text / none\na-plus: Plus text / Plus text\n" +
		"b-waits: Internal text / none\nc-plain: Plain text / none\nd-empty: none / none"
	if strings.Join(got, "\n") != want {
		t.Fatalf("notes / Luma description:\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}
	if n := count(`SELECT count(*) FROM event_guests WHERE event_id='a-plus'`); n != 1 {
		t.Fatal("the guests went with the old table")
	}
	if n := count(`SELECT count(*) FROM luma_links WHERE push_pending=1`); n != 2 {
		t.Fatalf("%d sends wait, want 2", n)
	}
	if n := count(`SELECT count(*) FROM event_calendar_history`); n != history {
		t.Fatalf("history %d, was %d", n, history)
	}
	for _, name := range []string{"events_luma_id_unique", "events_starts_idx", "events_luma_url_unique", "events_calendar_start_idx", "events_starts_ms_id_idx", "event_calendar_history_insert", "event_calendar_history_update"} {
		if n := count(`SELECT count(*) FROM sqlite_schema WHERE name='` + name + `' AND tbl_name='events'`); n != 1 {
			t.Errorf("%s is missing", name)
		}
	}
	// The limits: 20,000 characters of notes, 5,000 on Luma.
	must(`UPDATE events SET description=? WHERE id='c-plain'`, strings.Repeat("é", 20000))
	for column, over := range map[string]int{"description": 20001, "luma_description": 5001} {
		if _, err := db.Exec(`UPDATE events SET `+column+`=? WHERE id='c-plain'`, strings.Repeat("é", over)); err == nil {
			t.Errorf("%s takes %d characters", column, over)
		}
	}
	// What v1.4.2 runs on this database, should someone go back: its columns are all here.
	must(`INSERT INTO events(id,luma_id,name,starts_at,ends_at,location,url,host_user_id,status,description,capacity,host_subteam_id,luma_url,notion_url,design_need,created_at,updated_at,tentative_from,tentative_to,starts_at_ms)
		VALUES('old','evt-old','Old code','2026-12-07T19:00:00Z',NULL,NULL,NULL,NULL,'draft','Old',NULL,NULL,NULL,NULL,'unknown',1,1,NULL,NULL,1)`)
}

// v1.4.2 sends description to Luma on the plan it reads from luma_settings.plan. After 0073 that says
// none, whatever was chosen; the plan itself is in plan_in_use, with who chose it and when.
func TestLumaDescriptionMigrationTurnsLumaOffForOlderVersions(t *testing.T) {
	t.Parallel()
	for _, plan := range []string{"plus", "free", "none"} {
		db, must := upgradeFrom(t, "0073")
		must(`UPDATE luma_settings SET plan=?, webhook_id='hook-1', updated_at=5`, plan)
		if err := migrate(context.Background(), db); err != nil {
			t.Fatal(err)
		}
		var old, now, hook string
		var at int
		if err := db.QueryRow(`SELECT plan,plan_in_use,webhook_id,updated_at FROM luma_settings`).Scan(&old, &now, &hook, &at); err != nil {
			t.Fatal(err)
		}
		if old != "none" || now != plan || hook != "hook-1" || at != 5 {
			t.Fatalf("%s: older versions read %q, this one %q, webhook %q, chosen at %d", plan, old, now, hook, at)
		}
	}
}
