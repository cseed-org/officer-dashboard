package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func notesDB(t *testing.T) *DB {
	t.Helper()
	db, err := OpenReady(t.TempDir() + "/notes.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Write(context.Background(), func(q *Queries) error {
		return q.InsertEvent(context.Background(), Event{ID: "ev", Name: "Mixer", StartsAt: "2026-12-01T20:00:00Z"})
	}); err != nil {
		t.Fatal(err)
	}
	return db
}

var notesNow = time.Date(2026, 12, 26, 20, 0, 0, 0, time.UTC)

func saveNotes(db *DB, base, body string) (n Notes, err error) {
	err = db.Write(context.Background(), func(q *Queries) error {
		n, err = q.SaveNotes(context.Background(), EventNotes("ev"), base, body, notesNow.UnixMilli())
		return err
	})
	return n, err
}

func addNote(db *DB, key, body string) (n Notes, added bool, err error) {
	err = db.Write(context.Background(), func(q *Queries) error {
		n, added, err = q.AddNoteEntry(context.Background(), EventNotes("ev"), NoteEntry{Key: key, Date: notesNow, Body: body}, notesNow.UnixMilli())
		return err
	})
	return n, added, err
}

func TestSavedNotesKeepEntriesAddedMeanwhile(t *testing.T) {
	t.Parallel()
	const one, two = "### Discussed Dec 26\n\nOne", "### Discussed Dec 26\n\nTwo"
	for name, c := range map[string]struct {
		start, body, want string
		between           func(*testing.T, *DB)
		err               error
	}{
		"nothing happened":    {start: "Old", body: "New", want: "New"},
		"two entries":         {start: "Old", body: "New", want: two + "\n\n" + one + "\n\nNew", between: entries("One", "Two")},
		"from empty":          {body: "New", want: one + "\n\nNew", between: entries("One")},
		"cleared":             {start: "Old", body: "", want: one, between: entries("One")},
		"somebody else saved": {start: "Old", body: "New", want: "Theirs", between: saves("Old", "Theirs"), err: ErrNotesChanged},
		"saved, then an entry": {start: "Old", body: "New", want: one + "\n\nTheirs", err: ErrNotesChanged,
			between: func(t *testing.T, db *DB) { saves("Old", "Theirs")(t, db); entries("One")(t, db) }},
		"an entry somebody edited": {start: "Old", body: "New", want: one + "!\n\nOld", err: ErrNotesChanged,
			between: func(t *testing.T, db *DB) { entries("One")(t, db); saves(one+"\n\nOld", one+"!\n\nOld")(t, db) }},
		"the same save again": {start: "Old", body: "New", want: "New", between: saves("Old", "New")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := notesDB(t)
			saves("", c.start)(t, db)
			if c.between != nil {
				c.between(t, db)
			}
			if _, err := saveNotes(db, c.start, c.body); !errors.Is(err, c.err) {
				t.Fatalf("save: %v, want %v", err, c.err)
			}
			if n, err := db.Read().Notes(context.Background(), EventNotes("ev")); err != nil || n.Body != c.want {
				t.Fatalf("notes %q (%v), want %q", n.Body, err, c.want)
			}
		})
	}
}

func saves(base, body string) func(*testing.T, *DB) {
	return func(t *testing.T, db *DB) {
		t.Helper()
		if _, err := saveNotes(db, base, body); err != nil {
			t.Fatal(err)
		}
	}
}

func entries(bodies ...string) func(*testing.T, *DB) {
	return func(t *testing.T, db *DB) {
		t.Helper()
		for _, b := range bodies {
			if _, added, err := addNote(db, b, b); err != nil || !added {
				t.Fatal(added, err)
			}
		}
	}
}

// An officer may take an entry out, and a retry must not bring it back.
func TestNoteKeyOutlivesItsEntry(t *testing.T) {
	t.Parallel()
	db := notesDB(t)
	n, _, err := addNote(db, "k", "One")
	if err != nil {
		t.Fatal(err)
	}
	saves(n.Body, "")(t, db)
	if n, added, err := addNote(db, "k", "One"); err != nil || added || n.Body != "" {
		t.Fatalf("retry: %q %v %v", n.Body, added, err)
	}
	if _, _, err := addNote(db, "k", "Other"); !errors.Is(err, ErrNoteKeyUsed) {
		t.Fatalf("another entry with the key: %v", err)
	}
}

// Entries and saves at the same moment, on real connections: every entry and every line an officer
// typed is there at the end, once.
func TestNotesLoseNothingInARace(t *testing.T) {
	t.Parallel()
	db := notesDB(t)
	const each = 12
	var wg sync.WaitGroup
	start := make(chan struct{})
	run := func(fn func(i int) error) {
		wg.Go(func() {
			<-start
			for i := range each {
				if err := fn(i); err != nil {
					t.Error(err)
				}
			}
		})
	}
	for range 2 { // the same keys twice: a retry that overlaps the first try
		run(func(i int) error { _, _, err := addNote(db, fmt.Sprint(i), fmt.Sprintf("entry-%d.", i)); return err })
	}
	run(func(i int) error {
		// An officer types for a while on what they read; entries land meanwhile.
		read, err := db.Read().Notes(context.Background(), EventNotes("ev"))
		if err != nil {
			return err
		}
		time.Sleep(2 * time.Millisecond)
		_, err = saveNotes(db, read.Body, read.Body+fmt.Sprintf("\n\ntyped-%d.", i))
		return err
	})
	close(start)
	wg.Wait()
	n, err := db.Read().Notes(context.Background(), EventNotes("ev"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range each {
		for _, want := range []string{fmt.Sprintf("entry-%d.", i), fmt.Sprintf("typed-%d.", i)} {
			if c := strings.Count(n.Body, want); c != 1 {
				t.Errorf("%s is there %d times", want, c)
			}
		}
	}
}

func TestNoteLimits(t *testing.T) {
	t.Parallel()
	db := notesDB(t)
	for _, body := range []string{"", " \n", strings.Repeat("é", MaxNoteEntry+1)} {
		if _, _, err := addNote(db, "long", body); !errors.Is(err, ErrNoteTooLong) {
			t.Errorf("%d bytes: %v", len(body), err)
		}
	}
	if _, added, err := addNote(db, "long", strings.Repeat("é", MaxNoteEntry)); err != nil || !added {
		t.Fatal(added, err)
	}
	n, _ := db.Read().Notes(context.Background(), EventNotes("ev"))
	full := strings.Repeat("x", MaxNotes)
	saves(n.Body, full)(t, db)
	// A refused entry leaves its key free for a retry once there is room.
	if _, _, err := addNote(db, "later", "One"); !errors.Is(err, ErrNotesFull) {
		t.Fatalf("full: %v", err)
	}
	saves(full, "Short")(t, db)
	if _, added, err := addNote(db, "later", "One"); err != nil || !added {
		t.Fatal(added, err)
	}
}

func TestNoteEntryMarkdown(t *testing.T) {
	t.Parallel()
	now := notesNow.UnixMilli()
	for _, c := range []struct {
		e    NoteEntry
		want string
	}{
		{NoteEntry{Date: notesNow, Body: "Venue moved"}, "### Discussed Dec 26\n\nVenue moved"},
		{NoteEntry{Date: notesNow.AddDate(-1, 0, 0), Body: "Old"}, "### Discussed Dec 26, 2025\n\nOld"},
		{NoteEntry{Date: notesNow, Body: "A", SourceURL: "https://example.org/a_(b)"}, "### Discussed Dec 26\n\nA\n\n[Source](https://example.org/a_%28b%29)"},
		// What is below an entry must not end up inside a code block it left open.
		{NoteEntry{Date: notesNow, Body: "```\ncode"}, "### Discussed Dec 26\n\n```\ncode\n```"},
		{NoteEntry{Date: notesNow, Body: "~~~~\n~~~"}, "### Discussed Dec 26\n\n~~~~\n~~~\n~~~~"},
		{NoteEntry{Date: notesNow, Body: "```\ncode\n```"}, "### Discussed Dec 26\n\n```\ncode\n```"},
		{NoteEntry{Date: notesNow, Body: "```inline``` text"}, "### Discussed Dec 26\n\n```inline``` text"},
	} {
		if got := c.e.markdown(now); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestNotesGoWithTheirRecord(t *testing.T) {
	t.Parallel()
	db := notesDB(t)
	entries("One")(t, db)
	ctx := context.Background()
	if err := db.Write(ctx, func(q *Queries) error { return q.DeleteEvent(ctx, "ev") }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Read().Notes(ctx, EventNotes("ev")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("notes of a deleted event: %v", err)
	}
	var left int
	if err := db.R.QueryRow(`SELECT (SELECT count(*) FROM record_notes) + (SELECT count(*) FROM record_note_entries)`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows left (%v)", left, err)
	}
	if _, _, err := addNote(db, "k", "One"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an entry on a deleted event: %v", err)
	}
}
