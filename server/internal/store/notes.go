package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Notes on an event or a Buildspace project (docs/api.md, Notes): one Markdown text that officers
// edit, and dated entries added on top of it. Neither may lose the other. A save says which text it
// started from: when the only difference since is entries added on top, they stay on top of what is
// saved, and any other difference refuses the save.

const (
	MaxNotes     = 60000 // characters; also the longest live draft (live.MaxText)
	MaxNoteEntry = 1500  // characters in an entry's own text
)

var (
	ErrNotesChanged = errors.New("the notes changed since this text was read")
	ErrNotesFull    = errors.New("the notes are full")
	ErrNoteTooLong  = errors.New("the note entry is empty or too long")
	ErrNoteKeyUsed  = errors.New("the key was used for another note entry")
)

// NotesOf names the record that notes are on.
type NotesOf struct{ column, table, id string }

func EventNotes(id string) NotesOf { return NotesOf{"event_id", "events", id} }
func ProjectNotes(id string) NotesOf {
	return NotesOf{"project_id", "buildspace_launchpad_projects", id}
}

// Notes are a record's notes. A record without any has the zero value.
type Notes struct {
	Body      string
	UpdatedAt *int64
}

// NoteEntry is one entry to add on top.
type NoteEntry struct {
	Key       string    // chosen by the sender: adding the same entry again with it does nothing
	Date      time.Time // the day it is about
	Body      string    // Markdown, up to MaxNoteEntry characters
	SourceURL string    // an http(s) address, or ""
}

// Notes reads a record's notes. ErrNotFound: there is no such record.
func (q *Queries) Notes(ctx context.Context, of NotesOf) (Notes, error) {
	var n Notes
	found, err := q.exists(ctx, of.table+` WHERE id = ?`, of.id)
	if err != nil {
		return n, err
	}
	if !found {
		return n, ErrNotFound
	}
	err = q.q.QueryRowContext(ctx, `SELECT body, updated_at FROM record_notes WHERE `+of.column+` = ?`, of.id).Scan(&n.Body, &n.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Notes{}, nil
	}
	return n, err
}

// SaveNotes stores what an officer wrote, starting from base, and returns the notes as they are now:
// entries added since base was read are on top. Call it in a write transaction. ErrNotesChanged:
// something else changed too, and nothing is stored.
func (q *Queries) SaveNotes(ctx context.Context, of NotesOf, base, body string, now int64) (Notes, error) {
	cur, err := q.Notes(ctx, of)
	if err != nil {
		return cur, err
	}
	body = cleanNote(body)
	if cur.Body != base {
		entries, err := q.noteEntries(ctx, of)
		if err != nil {
			return cur, err
		}
		top, ok := addedOnTop(cur.Body, base, entries)
		if !ok {
			// The answer to an earlier try may have been lost: what it stored is this text.
			if _, saved := addedOnTop(cur.Body, body, entries); saved {
				return cur, nil
			}
			return cur, ErrNotesChanged
		}
		body = onTop(top, body)
	}
	if body == cur.Body {
		return cur, nil
	}
	return q.putNotes(ctx, of, body, now)
}

// AddNoteEntry puts a dated entry on top of a record's notes. Call it in a write transaction. added is
// false when the key added this entry before, whatever became of it since.
func (q *Queries) AddNoteEntry(ctx context.Context, of NotesOf, e NoteEntry, now int64) (n Notes, added bool, err error) {
	if n, err = q.Notes(ctx, of); err != nil {
		return n, false, err
	}
	e.Body = cleanNote(e.Body)
	if size := utf8.RuneCountInString(e.Body); size == 0 || size > MaxNoteEntry {
		return n, false, ErrNoteTooLong
	}
	request := noteSHA(e.Body + "\x00" + e.SourceURL) // without the date: a retry the next day is the same entry
	var before string
	err = q.q.QueryRowContext(ctx, `SELECT request_sha FROM record_note_entries WHERE `+of.column+` = ? AND key = ?`, of.id, e.Key).Scan(&before)
	switch {
	case err == nil && before != request:
		return n, false, ErrNoteKeyUsed
	case err == nil:
		return n, false, nil
	case !errors.Is(err, sql.ErrNoRows):
		return n, false, err
	}
	text := e.markdown(now)
	if err = q.Exec(ctx, `INSERT INTO record_note_entries(`+of.column+`, key, request_sha, entry_sha, entry_bytes, created_at) VALUES(?,?,?,?,?,?)`,
		of.id, e.Key, request, noteSHA(text), len(text), now); err != nil {
		return n, false, err
	}
	n, err = q.putNotes(ctx, of, onTop(text, n.Body), now)
	return n, err == nil, err
}

func (q *Queries) putNotes(ctx context.Context, of NotesOf, body string, now int64) (Notes, error) {
	if utf8.RuneCountInString(body) > MaxNotes {
		return Notes{}, ErrNotesFull
	}
	err := q.Exec(ctx, `INSERT INTO record_notes(`+of.column+`, body, updated_at) VALUES(?,?,?)
		ON CONFLICT(`+of.column+`) DO UPDATE SET body = excluded.body, updated_at = excluded.updated_at`, of.id, body, now)
	return Notes{Body: body, UpdatedAt: &now}, err
}

type noteMark struct {
	sha   string
	bytes int
}

func (q *Queries) noteEntries(ctx context.Context, of NotesOf) ([]noteMark, error) {
	var out []noteMark
	err := iter(q.q.QueryContext(ctx, `SELECT entry_sha, entry_bytes FROM record_note_entries WHERE `+of.column+` = ? ORDER BY created_at DESC, rowid DESC`, of.id)).each(func(rows *sql.Rows) error {
		var m noteMark
		err := rows.Scan(&m.sha, &m.bytes)
		out = append(out, m)
		return err
	})
	return out, err
}

// addedOnTop is what stands above base in cur. ok is false when that is anything but whole entries.
func addedOnTop(cur, base string, entries []noteMark) (top string, ok bool) {
	rest := cur
	for rest != base {
		next := ""
		for _, m := range entries {
			if len(rest) < m.bytes || noteSHA(rest[:m.bytes]) != m.sha {
				continue
			}
			after, apart := strings.CutPrefix(rest[m.bytes:], "\n\n")
			if apart || after == "" {
				next, ok = after, true
				break
			}
		}
		if !ok {
			return "", false
		}
		rest, ok = next, false
	}
	return strings.TrimSuffix(cur[:len(cur)-len(rest)], "\n\n"), true
}

func onTop(top, body string) string {
	if top == "" || body == "" {
		return top + body
	}
	return top + "\n\n" + body
}

func noteSHA(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func cleanNote(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"))
}

// markdown is the entry as it stands in the notes. The heading names the year when it isn't this one.
func (e NoteEntry) markdown(now int64) string {
	day := "Jan 2"
	if e.Date.Year() != time.UnixMilli(now).In(e.Date.Location()).Year() {
		day = "Jan 2, 2006"
	}
	text := "### Discussed " + e.Date.Format(day) + "\n\n" + closeFence(e.Body)
	if e.SourceURL != "" {
		text += "\n\n[Source](" + strings.NewReplacer("(", "%28", ")", "%29", "<", "%3C", ">", "%3E", `\`, "%5C", " ", "%20").Replace(e.SourceURL) + ")"
	}
	return text
}

// closeFence ends a code block the entry leaves open, which would swallow the notes below it.
func closeFence(body string) string {
	open := ""
	for line := range strings.SplitSeq(body, "\n") {
		text := strings.TrimLeft(line, " ")
		if text == "" || len(line)-len(text) > 3 || text[0] != '`' && text[0] != '~' {
			continue
		}
		rest := strings.TrimLeft(text, text[:1])
		run := text[:len(text)-len(rest)]
		switch {
		case len(run) < 3:
		case open == "":
			if run[0] == '~' || !strings.Contains(rest, "`") {
				open = run
			}
		case run[0] == open[0] && len(run) >= len(open) && strings.TrimSpace(rest) == "":
			open = ""
		}
	}
	if open == "" {
		return body
	}
	return body + "\n" + open
}
