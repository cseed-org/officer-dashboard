package api

import (
	"errors"
	"time"

	"officerdashboard/internal/live"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Notes on events and Buildspace projects (docs/api.md, Notes). Whoever may read or edit the record
// may read or edit its notes. The portal has no route to them.

// notesRecord is a record with notes: where they are, and its name in the audit log and in live typing.
type notesRecord struct {
	of               store.NotesOf
	id, entity, live string
	project          bool
}

func eventNotes(id string) notesRecord {
	return notesRecord{of: store.EventNotes(id), id: id, entity: "event", live: "event:" + id}
}

func projectNotes(id string) notesRecord {
	return notesRecord{of: store.ProjectNotes(id), id: id, entity: "buildspace_launchpad_project", live: "project:" + id, project: true}
}

type notesDTO struct {
	Body      string  `json:"body"`
	UpdatedAt *string `json:"updatedAt"`
}

func notesView(n store.Notes) notesDTO {
	out := notesDTO{Body: n.Body}
	if n.UpdatedAt != nil {
		at := isoMs(*n.UpdatedAt)
		out.UpdatedAt = &at
	}
	return out
}

func (c *Ctx) eventNotesGet() error      { return c.notesGet(eventNotes(c.R.PathValue("id"))) }
func (c *Ctx) eventNotesSave() error     { return c.notesSave(eventNotes(c.R.PathValue("id"))) }
func (c *Ctx) eventNoteAdd() error       { return c.noteAdd(eventNotes(c.R.PathValue("id"))) }
func (c *Ctx) buildspaceNotesGet() error { return c.notesGet(projectNotes(c.R.PathValue("id"))) }
func (c *Ctx) buildspaceNotesSave() error {
	return c.notesSave(projectNotes(c.R.PathValue("id")))
}
func (c *Ctx) buildspaceNoteAdd() error { return c.noteAdd(projectNotes(c.R.PathValue("id"))) }

func (c *Ctx) notesGet(rec notesRecord) error {
	if _, err := c.officer(); err != nil {
		return err
	}
	n, err := c.S.db.Read().Notes(c.Context(), rec.of)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"notes": notesView(n)})
	return nil
}

func (c *Ctx) notesSave(rec notesRecord) error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var body, base string
	if err := c.jsonBody(func(r *validate.Reader) {
		body = r.Str("body", validate.S{Req: true, Max: store.MaxNotes}).V
		base = r.Str("base", validate.S{Req: true, Max: store.MaxNotes}).V
	}); err != nil {
		return err
	}
	var out store.Notes
	err := c.officerWrite(func(w *store.Queries) error {
		if err := c.notesWritable(w, rec); err != nil {
			return err
		}
		before, err := w.Notes(c.Context(), rec.of)
		if err != nil {
			return err
		}
		if out, err = w.SaveNotes(c.Context(), rec.of, base, body, c.S.nowMs()); err != nil {
			return notesError(err)
		}
		if out.Body == before.Body {
			return nil
		}
		// Sizes only: notes name people, and Delete can't take a name out of these entries.
		return c.audit(c.Context(), w, map[string]string{"event": "event.notes_saved", "buildspace_launchpad_project": "buildspace_launchpad.project.notes_saved"}[rec.entity], rec.entity, rec.id,
			map[string]int{"characters": len([]rune(before.Body))}, map[string]int{"characters": len([]rune(out.Body))})
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"notes": notesView(out)})
	return nil
}

func (c *Ctx) noteAdd(rec notesRecord) error {
	if _, err := c.officer(); err != nil {
		return err
	}
	e, err := c.readNoteEntry()
	if err != nil {
		return err
	}
	var out store.Notes
	var added bool
	if err := c.officerWrite(func(w *store.Queries) (err error) {
		out, added, err = c.addNote(w, rec, e)
		return err
	}); err != nil {
		return err
	}
	if added {
		c.S.noteAdded(rec, c.User)
	}
	writeJSON(c.W, 200, map[string]any{"notes": notesView(out), "added": added})
	return nil
}

// readNoteEntry reads the body of a request that adds an entry. Without a date it is about today, in
// the club's time zone.
func (c *Ctx) readNoteEntry() (store.NoteEntry, error) {
	zone := c.S.clubZone(c.Context())
	e := store.NoteEntry{Date: c.S.now().In(zone)}
	err := c.jsonBody(func(r *validate.Reader) {
		e.Key = r.Str("key", validate.S{Req: true, Trim: true, Min: 1, Max: 128}).V
		e.Body = r.Str("body", validate.S{Req: true, Trim: true, Min: 1, Max: store.MaxNoteEntry}).V
		e.SourceURL = r.Str("sourceUrl", validate.S{Null: true, Format: "url", Max: 2000}).V
		if d := r.Str("date", validate.S{Format: "date"}); d.V != "" {
			if day, err := time.ParseInLocation("2006-01-02", d.V, zone); err == nil {
				e.Date = day
			}
		}
	})
	return e, err
}

// addNote adds an entry inside a write transaction, audited as whoever is calling. The caller has
// checked who that is. After the commit, call noteAdded when added is true.
func (c *Ctx) addNote(w *store.Queries, rec notesRecord, e store.NoteEntry) (out store.Notes, added bool, err error) {
	if err := c.notesWritable(w, rec); err != nil {
		return out, false, err
	}
	out, added, err = w.AddNoteEntry(c.Context(), rec.of, e, c.S.nowMs())
	if err != nil || !added {
		return out, false, notesError(err)
	}
	return out, true, c.audit(c.Context(), w, map[string]string{"event": "event.note_added", "buildspace_launchpad_project": "buildspace_launchpad.project.note_added"}[rec.entity], rec.entity, rec.id, nil,
		map[string]any{"key": e.Key, "date": e.Date.Format("2006-01-02"), "characters": len([]rune(e.Body))})
}

// noteAdded tells the tabs that show or edit these notes to read them again.
func (s *Server) noteAdded(rec notesRecord, by *store.User) {
	if s.typing != nil && by != nil {
		s.typing.Saved(rec.live, "notes", live.User{ID: by.ID, Name: by.Name, AvatarURL: by.AvatarURL})
	}
}

// notesWritable refuses an archived project, as every other change to one.
func (c *Ctx) notesWritable(w *store.Queries, rec notesRecord) error {
	if !rec.project {
		return nil // the store says when there is no such event
	}
	b, err := w.BuildspaceRoster(c.Context())
	if err != nil {
		return err
	}
	p := b.Project(rec.id)
	if p == nil {
		return store.ErrNotFound
	}
	return writableProject(&b, p)
}

func notesError(err error) error {
	switch {
	case errors.Is(err, store.ErrNotesChanged):
		return conflict("Someone else changed these notes since you opened them")
	case errors.Is(err, store.ErrNotesFull):
		return fail(409, "notes_full", "These notes are full (60,000 characters). Shorten them first.")
	case errors.Is(err, store.ErrNoteKeyUsed):
		return conflict("This key was already used for a different entry")
	case errors.Is(err, store.ErrNoteTooLong):
		return badRequest("An entry has 1 to 1,500 characters")
	}
	return err
}
