package api

import (
	"time"

	"officerdashboard/internal/store"
)

func (c *Ctx) notesOwner(q *store.Queries) error {
	if _, err := c.notesOfficer(); err != nil {
		return err
	}
	if c.Token != nil {
		return forbidden("Sign in as an owner")
	}
	_, err := c.ownerIn(q)
	return err
}

func (c *Ctx) formerMeetingNotes() error {
	q := c.S.db.Read()
	if err := c.notesOwner(q); err != nil {
		return err
	}
	rows, err := q.FormerMeetings(c.Context())
	if err != nil {
		return err
	}
	type item struct {
		ID       string `json:"id"`
		Date     string `json:"date"`
		Recorder string `json:"recorder"`
		Status   string `json:"status"`
	}
	zone := c.S.clubZone(c.Context())
	items := make([]item, 0, len(rows))
	for _, r := range rows {
		items = append(items, item{r.ID, time.UnixMilli(r.StartsAt).In(zone).Format(time.DateOnly), r.Name, r.Status})
	}
	writeJSON(c.W, 200, map[string]any{"items": items})
	return nil
}

func (c *Ctx) formerMeetingDelete() error {
	if err := c.notesOwner(c.S.db.Read()); err != nil {
		return err
	}
	id := c.R.PathValue("id")
	var changed []string
	missing := false
	events := []meetingRefDTO{}
	if err := c.officerWrite(func(w *store.Queries) error {
		if err := c.notesOwner(w); err != nil {
			return err
		}
		row, err := w.FormerMeeting(c.Context(), id)
		if err != nil {
			return err
		}
		// With no items, meetingParts looks only at recorded additions, including
		// edited parts the recorder left in events when making the notes private.
		m := &store.MeetingNote{ID: id, RecorderID: row.RecorderID, Status: row.Status}
		parts, _, err := c.meetingParts(w, m)
		if err != nil {
			return err
		}
		for _, p := range parts {
			if p.State == "gone" {
				missing = true
				// Event detail allows every officer to see an existing event. Only
				// shared notes may disclose the connection to that event here.
				if m.Status == store.MeetingShared {
					events = append(events, p.Event)
				}
			}
		}
		changed, err = c.deleteMeeting(w, m, parts, meetingStep{Edited: "remove"})
		return err
	}); err != nil {
		return err
	}
	c.meetingMoved(id, changed)
	writeJSON(c.W, 200, map[string]any{"missing": missing, "events": events})
	return nil
}
