package api

import (
	"encoding/json"
	"errors"
	"slices"

	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Dobby's part in meeting notes (docs/integrations.md#meeting-notes): it makes a draft for the
// officer it acts for and fills it. Anyone else's meeting is a 404. Nothing here shares, makes
// private, deletes or lists, and no answer has a summary or items.

type dobbyDraft struct {
	Title      string     `json:"title"`
	Kind       string     `json:"kind"`
	StartsAt   string     `json:"startsAt"`
	EndsAt     *string    `json:"endsAt"`
	Event      *dobbyRef  `json:"event"`
	Attendees  []dobbyRef `json:"attendees"`
	Restricted bool       `json:"restricted"`
	TextEdited bool       `json:"textEdited"`
}

// dobbyMeetingNote has a draft only until its officer shares it or makes it private.
type dobbyMeetingNote struct {
	ID        string      `json:"id"`
	Status    string      `json:"status"`
	Recording *string     `json:"recording"`
	URL       string      `json:"url"`
	UpdatedAt string      `json:"updatedAt"`
	Draft     *dobbyDraft `json:"draft"`
}

// ownMeeting is a meeting that the named officer recorded.
func (c *Ctx) ownMeeting(q *store.Queries, id string) (*store.MeetingNote, error) {
	m, err := q.MeetingNote(c.Context(), id)
	if err == nil && m.RecorderID != c.User.ID {
		return nil, store.ErrNotFound
	}
	return m, err
}

func (c *Ctx) writeDobbyMeetingNote(id string) error {
	q := c.S.db.Read()
	m, err := c.ownMeeting(q, id)
	if err != nil {
		return err
	}
	state, _ := m.Progress(c.S.nowMs())
	out := dobbyMeetingNote{ID: m.ID, Status: m.Status, Recording: state, URL: c.baseURL() + "/meeting-notes?id=" + m.ID, UpdatedAt: isoMs(m.UpdatedAt)}
	if m.Status == store.MeetingDraft {
		people, err := loadPeople(c.Context(), q)
		if err != nil {
			return err
		}
		d := &dobbyDraft{Title: m.Title, Kind: m.Kind, StartsAt: isoMs(m.StartsAt), EndsAt: isoPtr(m.EndsAt), Attendees: []dobbyRef{}, Restricted: m.Restricted, TextEdited: m.TextEdited}
		if m.Event != nil {
			d.Event = &dobbyRef{m.Event.ID, m.Event.Name}
		}
		for _, a := range m.Attendees {
			if u := people.users[a]; u != nil && u.Active {
				d.Attendees = append(d.Attendees, dobbyRef{u.ID, u.Name})
			}
		}
		out.Draft = d
	}
	writeJSON(c.W, 200, map[string]any{"meeting": out})
	return nil
}

func (c *Ctx) dobbyMeetingNoteGet() error {
	if err := c.dobbyRead("dobby:write", true); err != nil {
		return err
	}
	return c.writeDobbyMeetingNote(c.R.PathValue("id"))
}

// activeOfficers keeps the IDs of active officers.
func (c *Ctx) activeOfficers(q *store.Queries, ids []string) ([]string, error) {
	out := []string{}
	for _, id := range ids {
		u, err := q.UserByID(c.Context(), id)
		if errors.Is(err, store.ErrNotFound) || err == nil && !u.Active || slices.Contains(out, id) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

func (c *Ctx) dobbyMeetingNoteCreate() error {
	if err := c.dobbyRead("dobby:write", true); err != nil {
		return err
	}
	fields, err := c.dobbyBody("title", "startsAt", "endsAt", "recording", "restricted", "attendeeIds", "eventId")
	if err != nil {
		return err
	}
	return c.dobbyMake(dobbyWrite{scope: "dobby:write"}, fields, (*Ctx).dobbyMeetingNoteInsert, c.writeDobbyMeetingNote)
}

func (c *Ctx) dobbyMeetingNoteInsert() error {
	now := c.S.nowMs()
	m := &store.MeetingNote{ID: c.newID(), Kind: "discord", RecorderID: c.User.ID, Status: store.MeetingDraft, RecordingAt: &now, CreatedAt: now, UpdatedAt: now}
	var attendees []string
	if err := c.jsonBody(func(r *validate.Reader) {
		m.Title = readMeetingTitle(r)
		state := r.Str("recording", validate.S{Req: true, Enum: []string{"recording", "processing"}}).V
		m.Recording = &state
		if f := r.BoolField("restricted"); f.Has() {
			m.Restricted = f.V
		} else {
			r.Issues.Add("restricted", "Say whether every officer can read the channel; true when unsure")
		}
		attendees = r.Strings("attendeeIds", false, 0, meetingPeopleMax, nil, 64)
		if id := r.Str("eventId", validate.S{Null: true, Max: 64}).V; id != "" {
			m.Event = &store.MeetingRef{ID: id}
		}
		if startsAt, endsAt := readMeetingTimes(r, true); startsAt != nil {
			m.StartsAt, m.EndsAt = *startsAt, endsAt
			if !meetingTimesFit(m.StartsAt, m.EndsAt) {
				r.Issues.Add("endsAt", "The end is before the start, or more than 24 hours after it")
			}
		}
	}); err != nil {
		return err
	}
	return c.write(func(w *store.Queries) (err error) {
		if m.Attendees, err = c.activeOfficers(w, attendees); err != nil {
			return err
		}
		return w.InsertMeetingNote(c.Context(), m)
	})
}

// dobbyMeetingChange changes the officer's own draft. Like all of a draft, it isn't in the audit log.
func (c *Ctx) dobbyMeetingChange(fields map[string]json.RawMessage, run func(as *Ctx) error) error {
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	id := c.R.PathValue("id")
	if id, err = c.dobbyChange(dobbyWrite{scope: "dobby:write", id: id, check: func(w *store.Queries) error {
		m, err := c.ownMeeting(w, id)
		if err == nil && m.Status != store.MeetingDraft {
			return refusedMeeting("not_draft", "The officer has shared these notes or made them private")
		}
		return err
	}}, body, body, run); err != nil {
		return err
	}
	return c.writeDobbyMeetingNote(id)
}

func (c *Ctx) dobbyMeetingNoteState() error {
	if err := c.dobbyRead("dobby:write", true); err != nil {
		return err
	}
	fields, err := c.dobbyBody("recording", "reason")
	if err != nil {
		return err
	}
	return c.dobbyMeetingChange(fields, func(as *Ctx) error {
		var state string
		var reason *string
		if err := as.jsonBody(func(r *validate.Reader) {
			state = r.Str("recording", validate.S{Req: true, Enum: []string{"recording", "processing", "failed"}}).V
			if f := r.Str("reason", validate.S{Trim: true, Min: 1, Max: 200}); f.Set {
				reason = &f.V
			}
			if (state == "failed") != (reason != nil) {
				r.Issues.Add("reason", "Send a reason with failed, and only then")
			}
		}); err != nil {
			return err
		}
		return as.write(func(w *store.Queries) error {
			m, err := w.MeetingNote(as.Context(), as.dobby.id)
			if err != nil {
				return err
			}
			if m.Recording != nil && *m.Recording == "done" {
				return refusedMeeting("done", "These notes have their result")
			}
			now := as.S.nowMs()
			return w.SetMeetingProgress(as.Context(), m.ID, state, reason, now)
		})
	})
}

type dobbyResult struct {
	startsAt, endsAt *int64
	attendees, gaps  []string
	summary          string
	items            []store.MeetingItem
}

func (c *Ctx) dobbyMeetingNoteResult() error {
	if err := c.dobbyRead("dobby:write", true); err != nil {
		return err
	}
	fields, err := c.dobbyBody("startsAt", "endsAt", "attendeeIds", "summary", "gaps", "items")
	if err != nil {
		return err
	}
	return c.dobbyMeetingChange(fields, func(as *Ctx) error {
		var in dobbyResult
		if err := as.jsonBody(func(r *validate.Reader) {
			in = dobbyResult{summary: r.Str("summary", validate.S{Req: true, Trim: true, Max: meetingSummaryMax}).V, attendees: r.Strings("attendeeIds", false, 0, meetingPeopleMax, nil, 64),
				gaps: readMeetingGaps(r, dobbyGapsMax), items: readMeetingItems(r, dobbyItemsMax, false)}
			in.startsAt, in.endsAt = readMeetingTimes(r, false)
		}); err != nil {
			return err
		}
		return as.write(func(w *store.Queries) error {
			m, err := w.MeetingNote(as.Context(), as.dobby.id)
			if err != nil {
				return err
			}
			if in.attendees, err = as.activeOfficers(w, in.attendees); err != nil {
				return err
			}
			if err := in.apply(m); err != nil {
				return err
			}
			now, done := as.S.nowMs(), "done"
			m.Recording, m.RecordingReason, m.RecordingAt, m.UpdatedAt, m.UpdatedBy = &done, nil, &now, now, nil
			return w.SaveMeetingNote(as.Context(), m)
		})
	})
}

// apply fills m. The first result never replaces what the officer wrote meanwhile: it goes below.
// Dobby deletes its text afterwards, so refusing it would lose the meeting. A later one replaces
// the last, unless the officer wrote something in it.
func (in dobbyResult) apply(m *store.MeetingNote) error {
	first := m.Recording == nil || *m.Recording != "done"
	switch {
	case !first && m.TextEdited:
		return refusedMeeting("edited", "The officer has edited these notes")
	case first && m.TextEdited:
		if m.Summary == "" {
			m.Summary = in.summary
		}
		m.Gaps, m.Items = append(m.Gaps, in.gaps...), append(m.Items, in.items...)
	default:
		m.Summary, m.Gaps, m.Items = in.summary, in.gaps, in.items
	}
	if in.startsAt != nil && !m.OfficerStart && (!m.OfficerEnd || meetingTimesFit(*in.startsAt, m.EndsAt)) {
		m.StartsAt = *in.startsAt
	}
	if in.endsAt != nil && !m.OfficerEnd {
		m.EndsAt = in.endsAt
	}
	if !meetingTimesFit(m.StartsAt, m.EndsAt) {
		m.EndsAt = nil
	}
	if !m.OfficerAttendees {
		for _, id := range in.attendees {
			if !slices.Contains(m.Attendees, id) {
				m.Attendees = append(m.Attendees, id)
			}
		}
	}
	return nil
}
