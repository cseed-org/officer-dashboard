package store

import (
	"context"
	"testing"
)

// An update keeps the club's events and projects. The version before, which knows none of the new
// tables, still works on the database after going back: what it deletes takes its notes' links along.
func TestMeetingNotesMigrationAndGoingBack(t *testing.T) {
	db, must := upgradeFrom(t, "0074")
	must(`INSERT INTO users(id, discord_id, name) VALUES('u1', '100000000000000001', 'Sam')`)
	must(`INSERT INTO events(id, name, starts_at, status, description) VALUES('e1', 'Mixer', '2026-11-20T18:00:00-08:00', 'draft', 'Bring cups')`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	must(`PRAGMA foreign_keys = ON`)
	var notes string
	if err := db.QueryRow(`SELECT description FROM events WHERE id = 'e1'`).Scan(&notes); err != nil || notes != "Bring cups" {
		t.Fatalf("the event after the update: %q %v", notes, err)
	}
	must(`INSERT INTO meeting_notes(id, title, starts_at, kind, recorder_id, event_id, created_at, updated_at) VALUES('m1', 'Weekly', 1, 'written', 'u1', 'e1', 1, 1)`)
	must(`INSERT INTO meeting_note_items(id, meeting_id, position, kind, certainty, text) VALUES('i1', 'm1', 0, 'task', 'decided', 'Book')`)
	must(`INSERT INTO meeting_note_item_events VALUES('i1', 'e1')`)
	must(`INSERT INTO meeting_note_parts VALUES('m1', 'e1', 'sha', 1)`)

	must(`DELETE FROM events WHERE id = 'e1'`) // as the older version does it
	count := func(q string) (n int) {
		t.Helper()
		if err := db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if links, items := count(`SELECT (SELECT count(*) FROM meeting_note_item_events) + (SELECT count(*) FROM meeting_note_parts) + (SELECT count(*) FROM meeting_notes WHERE event_id IS NOT NULL)`), count(`SELECT count(*) FROM meeting_note_items`); links != 0 || items != 1 {
		t.Errorf("%d links and %d items are left, want 0 and 1", links, items)
	}
	for name, q := range map[string]string{
		"another status":            `UPDATE meeting_notes SET status = 'public'`,
		"an end before the start":   `UPDATE meeting_notes SET ends_at = 0`,
		"a decision that is done":   `INSERT INTO meeting_note_items(id, meeting_id, position, kind, certainty, text, done) VALUES('i2', 'm1', 1, 'decision', 'decided', 'x', 1)`,
		"an attendee who is nobody": `INSERT INTO meeting_note_attendees VALUES('m1', 'nobody')`,
	} {
		if _, err := db.Exec(q); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	must(`DELETE FROM meeting_notes`)
	if n := count(`SELECT count(*) FROM meeting_note_items`); n != 0 {
		t.Errorf("%d items without notes", n)
	}
}
