package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"

	"officerdashboard/internal/live"
	"officerdashboard/internal/meetingnotes"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Sharing a meeting's notes writes each event's part into that event's notes; making them private or
// deleting them takes the parts out. The officer first sees exactly that (meetingParts), and sends
// back its hash: when anything of it is no longer true, nothing is written.

type meetingPart struct {
	Event meetingRefDTO `json:"event"`
	// State: "new" will be added by Share, "added" stands in the notes as written, "edited" was
	// changed there since, and "gone" can't be found there: somebody took it out, or only the link in its
	// heading, and then its text may still stand there.
	State string `json:"state"`
	// Text is the part: as it will land, or as it reads now.
	Text string `json:"text"`
	// Full: there is no room for it.
	Full bool `json:"full"`

	notes string // of the event, now
}

func meetingItemsOf(m *store.MeetingNote, eventID string) (out []meetingnotes.Item) {
	for _, i := range m.Items {
		if !slices.ContainsFunc(i.Events, func(e store.MeetingRef) bool { return e.ID == eventID }) {
			continue
		}
		item := meetingnotes.Item{Kind: i.Kind, Certainty: i.Certainty, Text: i.Text}
		if i.Owner != nil {
			item.Owner = *i.Owner
		}
		if i.Due != nil {
			item.Due = *i.Due
		}
		out = append(out, item)
	}
	return out
}

// meetingParts is what the meeting adds to each event, or has added. Its hash changes with anything
// an officer would see differently.
func (c *Ctx) meetingParts(q *store.Queries, m *store.MeetingNote) (parts []meetingPart, preview string, err error) {
	ctx := c.Context()
	added, err := q.MeetingParts(ctx, m.ID)
	if err != nil {
		return nil, "", err
	}
	var ids []string
	for _, i := range m.Items {
		for _, e := range i.Events {
			ids = append(ids, e.ID)
		}
	}
	for _, p := range added {
		ids = append(ids, p.EventID)
	}
	zone := c.S.clubZone(ctx)
	parts = []meetingPart{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		e, err := q.EventByID(ctx, id)
		if err != nil {
			return nil, "", err
		}
		p := meetingPart{Event: meetingRefDTO{e.ID, e.Name}}
		if e.Description != nil {
			p.notes = *e.Description
		}
		if at := slices.IndexFunc(added, func(a store.MeetingPart) bool { return a.EventID == id }); at >= 0 {
			text, found := meetingnotes.Find(p.notes, m.ID)
			switch {
			case !found:
				p.State = "gone"
			case meetingnotes.Intact(p.notes, m.ID, added[at].SHA):
				p.State, p.Text = "added", text
			default:
				p.State, p.Text = "edited", text
			}
		} else {
			p.State = "new"
			p.Text = meetingnotes.Part(m.Title, c.baseURL()+meetingnotes.Path(m.ID), time.UnixMilli(m.StartsAt).In(zone), c.S.now(), meetingItemsOf(m, id))
			p.Full = utf16Len(meetingnotes.Add(p.notes, p.Text, func(string) bool { return false })) > eventNotesMax
		}
		parts = append(parts, p)
	}
	raw, err := json.Marshal([]any{m.Version, parts})
	sum := sha256.Sum256(raw)
	return parts, hex.EncodeToString(sum[:]), err
}

func (c *Ctx) meetingPartsGet() error {
	if _, err := c.notesOfficer(); err != nil {
		return err
	}
	q := c.S.db.Read()
	m, err := c.recorderMeeting(q, c.R.PathValue("id"))
	if err != nil {
		return err
	}
	parts, preview, err := c.meetingParts(q, m)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"parts": parts, "preview": preview, "version": m.Version})
	return nil
}

// recorderMeeting is a meeting the caller recorded. Another reader is refused, anyone else gets a 404.
func (c *Ctx) recorderMeeting(q *store.Queries, id string) (*store.MeetingNote, error) {
	m, err := c.meetingIn(q, id)
	if err == nil && m.RecorderID != c.User.ID {
		return nil, forbidden("Only who wrote these notes can share, hide or delete them")
	}
	return m, err
}

// meetingStep is a change of a meeting's status, or its deletion.
type meetingStep struct {
	Version           int64
	Preview           string
	Edited            string // what becomes of edited parts: "remove", "keep", or "" to be asked
	WithoutDobby      bool
	ConfirmRestricted bool
}

// meetingMove runs one step in one transaction: it checks what the officer saw, then change does the
// rest and returns the events whose notes it wrote.
func (c *Ctx) meetingMove(change func(w *store.Queries, m *store.MeetingNote, parts []meetingPart, step meetingStep) (events []string, err error)) (string, error) {
	if _, err := c.notesOfficer(); err != nil {
		return "", err
	}
	var step meetingStep
	if err := c.jsonBody(func(r *validate.Reader) {
		step = meetingStep{Version: r.Int("version", validate.I{Req: true, Min: validate.Lo(1)}).V, Preview: r.Str("preview", validate.S{Req: true, Max: 64}).V,
			Edited: r.Str("edited", validate.S{Enum: []string{"remove", "keep"}}).V, WithoutDobby: r.Bool("withoutDobby", false), ConfirmRestricted: r.Bool("confirmRestricted", false)}
	}); err != nil {
		return "", err
	}
	id := c.R.PathValue("id")
	var events []string
	if err := c.officerWrite(func(w *store.Queries) error {
		m, err := c.recorderMeeting(w, id)
		if err != nil {
			return err
		}
		if m.Version != step.Version {
			return refusedMeeting("changed", meetingChanged)
		}
		parts, preview, err := c.meetingParts(w, m)
		if err != nil {
			return err
		}
		if preview != step.Preview {
			return refusedMeeting("changed", "An event or its notes changed meanwhile. Look at the parts again.")
		}
		events, err = change(w, m, parts, step)
		return err
	}); err != nil {
		return "", err
	}
	c.meetingMoved(id, events)
	return id, nil
}

func (c *Ctx) meetingMoved(id string, events []string) {
	c.S.meetingReadersChanged(id)
	if len(events) > 0 {
		c.S.kickOrgCalendar()
		for _, event := range events {
			c.S.eventNotesWritten(event, c.User)
		}
	}
}

// eventNotesWritten tells the tabs that show or edit an event's notes to read them again.
func (s *Server) eventNotesWritten(eventID string, by *store.User) {
	if s.typing != nil {
		s.typing.Saved("event:"+eventID, "description", live.User{ID: by.ID, Name: by.Name, AvatarURL: by.AvatarURL})
	}
}

// meetingLeavesDraft refuses to end a draft that Dobby still writes to, unless the officer goes on without it.
func (c *Ctx) meetingLeavesDraft(m *store.MeetingNote, step meetingStep) error {
	if state, _ := m.Progress(c.S.nowMs()); m.DobbyBusy() && *state != "failed" && !step.WithoutDobby {
		return refusedMeeting("recording", "Dobby is still working on these notes")
	}
	if m.DobbyBusy() {
		m.Recording, m.RecordingReason, m.RecordingAt = nil, nil, nil
	}
	return nil
}

func (c *Ctx) meetingShare() error {
	id, err := c.meetingMove(func(w *store.Queries, m *store.MeetingNote, parts []meetingPart, step meetingStep) ([]string, error) {
		if err := c.meetingLeavesDraft(m, step); err != nil {
			return nil, err
		}
		if m.Restricted && m.Status != store.MeetingShared && !step.ConfirmRestricted {
			return nil, refusedMeeting("restricted", "Some officers may not be able to read the Discord channel this comes from")
		}
		var full []meetingRefDTO
		for _, p := range parts {
			if p.State == "new" && p.Full {
				full = append(full, p.Event)
			}
		}
		if len(full) > 0 {
			e := refusedMeeting("full", "The notes of "+full[0].Name+" are full. Shorten them, or take the event off these items.")
			e.Details = map[string]any{"reason": "full", "events": full}
			return nil, e
		}
		var events []string
		for _, p := range parts {
			if p.State != "new" {
				continue
			}
			later, err := w.LaterMeetings(c.Context(), p.Event.ID, m.StartsAt)
			if err != nil {
				return nil, err
			}
			notes := meetingnotes.Add(p.notes, p.Text, func(id string) bool { return slices.Contains(later, id) })
			if err := c.writeEventNotes(w, p, notes, "event.meeting_added", m.ID); err != nil {
				return nil, err
			}
			if err := w.AddMeetingPart(c.Context(), m.ID, p.Event.ID, meetingnotes.Sum(p.Text), c.S.nowMs()); err != nil {
				return nil, err
			}
			events = append(events, p.Event.ID)
		}
		if m.Status == store.MeetingShared && len(events) == 0 {
			return nil, nil // shared before, and nothing new to add
		}
		return events, c.setMeetingStatus(w, m, store.MeetingShared, "meeting_note.shared", events)
	})
	if err != nil {
		return err
	}
	return c.writeMeetingByID(id)
}

func (c *Ctx) setMeetingStatus(w *store.Queries, m *store.MeetingNote, status, action string, events []string) error {
	before := meetingSnapshot(m)
	m.Status, m.UpdatedAt, m.UpdatedBy = status, c.S.nowMs(), &c.User.ID
	if err := w.SaveMeetingNote(c.Context(), m); err != nil {
		return err
	}
	after := meetingSnapshot(m)
	after["eventIds"] = append([]string{}, events...)
	if status == store.MeetingPrivate {
		after["attendeeIds"] = m.Attendees
	}
	return c.audit(c.Context(), w, action, "meeting_note", m.ID, before, after)
}

// writeEventNotes stores an event's notes with a part added or taken out, as saving the event does.
// The audit entry has sizes only.
func (c *Ctx) writeEventNotes(w *store.Queries, p meetingPart, notes, action, meetingID string) error {
	ctx := c.Context()
	was, err := w.EventByID(ctx, p.Event.ID)
	if err != nil {
		return err
	}
	if err := w.UpdateEvent(ctx, p.Event.ID, store.EventPatch{Description: store.Opt[string]{Set: true, V: notes, Null: notes == ""}}, c.S.nowMs()); err != nil {
		return err
	}
	// Luma gets nothing of the notes, and this is no newer edit than a change made there.
	if err := c.S.luma.Edited(ctx, w, was, nil); err != nil {
		return err
	}
	if err := c.audit(ctx, w, action, "event", p.Event.ID, map[string]any{"characters": len([]rune(p.notes))}, map[string]any{"characters": len([]rune(notes)), "meetingId": meetingID}); err != nil {
		return err
	}
	return c.S.projectOrgEvent(ctx, w, p.Event.ID)
}

// takePartsOut removes the parts from the events' notes. Edited ones only as the officer said.
func (c *Ctx) takePartsOut(w *store.Queries, m *store.MeetingNote, parts []meetingPart, step meetingStep) ([]string, error) {
	if step.Edited == "" && slices.ContainsFunc(parts, func(p meetingPart) bool { return p.State == "edited" }) {
		return nil, refusedMeeting("parts_edited", "Someone edited what these notes added to an event")
	}
	var events []string
	for _, p := range parts {
		if p.State == "new" || p.State == "edited" && step.Edited == "keep" {
			continue
		}
		if p.State != "gone" {
			if err := c.writeEventNotes(w, p, meetingnotes.Remove(p.notes, m.ID), "event.meeting_removed", m.ID); err != nil {
				return nil, err
			}
			events = append(events, p.Event.ID)
		}
		if err := w.RemoveMeetingPart(c.Context(), m.ID, p.Event.ID); err != nil {
			return nil, err
		}
	}
	return events, nil
}

func (c *Ctx) meetingMakePrivate() error {
	id, err := c.meetingMove(func(w *store.Queries, m *store.MeetingNote, parts []meetingPart, step meetingStep) ([]string, error) {
		if m.Status == store.MeetingPrivate {
			return nil, nil
		}
		if err := c.meetingLeavesDraft(m, step); err != nil {
			return nil, err
		}
		events, err := c.takePartsOut(w, m, parts, step)
		if err != nil {
			return nil, err
		}
		return events, c.setMeetingStatus(w, m, store.MeetingPrivate, "meeting_note.made_private", events)
	})
	if err != nil {
		return err
	}
	return c.writeMeetingByID(id)
}

func (c *Ctx) meetingDelete() error {
	if _, err := c.meetingMove(c.deleteMeeting); err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

func (c *Ctx) deleteMeeting(w *store.Queries, m *store.MeetingNote, parts []meetingPart, step meetingStep) ([]string, error) {
	events, err := c.takePartsOut(w, m, parts, step)
	if err != nil {
		return nil, err
	}
	if err := w.DeleteMeetingNote(c.Context(), m.ID); err != nil {
		return nil, err
	}
	before := meetingSnapshot(m)
	if m.RecorderID != c.User.ID {
		before = map[string]any{"recorderId": m.RecorderID, "status": m.Status}
	} else if m.Status == store.MeetingDraft {
		return events, nil
	}
	return events, c.audit(c.Context(), w, "meeting_note.deleted", "meeting_note", m.ID, before, nil)
}
