package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// What dobby:write changes, always for a named officer and with their permissions: some fields of
// events and projects, and single meetings.

// dobbyEventPatch leaves out the status: publishing and cancelling stay in the dashboard.
func (c *Ctx) dobbyEventPatch() error {
	if err := c.dobbyRead("dobby:write", true); err != nil {
		return err
	}
	body, content, readAt, err := c.dobbyPatch("name", "startsAt", "endsAt", "tentativeFrom", "tentativeTo", "location", "capacity", "hostUserId", "hostTeamIds", "hostOfficerIds")
	if err != nil {
		return err
	}
	id := c.R.PathValue("id")
	id, err = c.dobbyChange(dobbyWrite{scope: "dobby:write", id: id, check: func(w *store.Queries) error {
		e, err := w.EventByID(c.Context(), id)
		if err != nil {
			return err
		}
		return dobbyUnchanged(int64(e.UpdatedAt), readAt)
	}}, content, body, (*Ctx).eventUpdate)
	if err != nil {
		return err
	}
	return c.writeDobbyEvent(id)
}

func (c *Ctx) dobbyProjectPatch() error {
	if err := c.dobbyRead("dobby:write", true); err != nil {
		return err
	}
	body, content, readAt, err := c.dobbyPatch("name", "description", "track", "stage")
	if err != nil {
		return err
	}
	id := c.R.PathValue("id")
	id, err = c.dobbyChange(dobbyWrite{scope: "dobby:write", id: id}, content, body, func(as *Ctx) error {
		var text projectText
		if err := as.jsonBody(func(r *validate.Reader) { text = readProjectText(r, false) }); err != nil {
			return err
		}
		_, err := as.saveProject(store.BuildspaceProject{ID: id}, func(p *store.BuildspaceProject) error {
			text.apply(p)
			return dobbyUnchanged(p.UpdatedAt, readAt)
		})
		return err
	})
	if err != nil {
		return err
	}
	b, err := c.S.db.Read().BuildspaceRoster(c.Context())
	if err != nil {
		return err
	}
	p := b.Project(id)
	if p == nil {
		return store.ErrNotFound
	}
	writeJSON(c.W, 200, map[string]any{"project": dobbyProjectView(&b, p)})
	return nil
}

// dobbyMeetingRefused says why Dobby can't change a calendar item: it changes only single meetings
// made in the dashboard. A repeating one, a deadline and an invitation from outside have rules that
// a chat message can't show.
func dobbyMeetingRefused(e *store.OrgEvent) error {
	if e.SourceKind != "manual" || e.Origin == "inbound" || e.Kind == "deadline" || e.CalendarKey != "internal" && e.CalendarKey != "external" ||
		e.RRule != nil || len(e.Recurrence) > 0 || e.SeriesStartsAt != nil {
		return forbidden("Change this one in the dashboard: Dobby changes only single meetings made there")
	}
	return nil
}

func (c *Ctx) dobbyMeetingCheck(id string, readAt int64, more func(e *store.OrgEvent) error) func(w *store.Queries) error {
	return func(w *store.Queries) error {
		e, err := w.OrgEvent(c.Context(), id)
		if err != nil {
			return err
		}
		if e.DeletedAt != nil {
			return store.ErrNotFound
		}
		if err := dobbyMeetingRefused(e); err != nil {
			return err
		}
		if err := dobbyUnchanged(e.UpdatedAt, readAt); err != nil {
			return err
		}
		return more(e)
	}
}

func (c *Ctx) writeDobbyMeeting(id string) error {
	e, err := c.S.db.Read().OrgEvent(c.Context(), id)
	if err != nil {
		return err
	}
	if e.DeletedAt != nil {
		return store.ErrNotFound
	}
	people, err := loadPeople(c.Context(), c.S.db.Read())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"meeting": dobbyMeetingView(e, people)})
	return nil
}

func (c *Ctx) dobbyMeetingCreate() error {
	if err := c.dobbyRead("dobby:write", true); err != nil {
		return err
	}
	fields, err := c.dobbyBody("calendarKey", "title", "description", "location", "startsAt", "endsAt", "allDay", "tentativeFrom", "tentativeTo", "invitees", "sendInvites")
	if err != nil {
		return err
	}
	var invitees []store.OrgInvitee
	if err := unmarshalField(fields, "invitees", &invitees); err != nil {
		return err
	}
	for _, v := range invitees {
		if v.Kind == "email" {
			return badRequest("Dobby invites officers and teams, not email addresses")
		}
	}
	return c.dobbyMake(dobbyWrite{scope: "dobby:write"}, fields, (*Ctx).orgEventWrite, c.writeDobbyMeeting)
}

// dobbyMeetingPatch adds and removes single guests, so that Dobby never has to send, or be told, the
// others.
func (c *Ctx) dobbyMeetingPatch() error {
	if err := c.dobbyRead("dobby:write", true); err != nil {
		return err
	}
	body, content, readAt, err := c.dobbyPatch("title", "description", "location", "startsAt", "endsAt", "allDay", "tentativeFrom", "tentativeTo", "sendInvites", "addInvitees", "removeInvitees")
	if err != nil {
		return err
	}
	var sent map[string]json.RawMessage
	if err := jsonUnmarshal(body, &sent); err != nil {
		return err
	}
	guests, err := takeDobbyGuests(sent)
	if err != nil {
		return err
	}
	id := c.R.PathValue("id")
	var before, after []store.OrgInvitee // after is nil until the new list is made, from before
	check := c.dobbyMeetingCheck(id, readAt, func(e *store.OrgEvent) error {
		if guests != nil && (after == nil || !slices.Equal(e.Invitees, before)) {
			return errDobbyStale
		}
		// orgEventWrite turns a token's invites off unless it says otherwise.
		if says := string(sent["sendInvites"]); e.SendInvites && says != "true" && says != "false" {
			return badRequest("This meeting emails its guests: send sendInvites true to tell them, or false to stop emailing them")
		}
		return nil
	})
	id, err = c.dobbyChange(dobbyWrite{scope: "dobby:write", id: id, check: check}, content, body, func(as *Ctx) error {
		if guests == nil {
			return as.orgEventWrite()
		}
		// A meeting that is gone or was changed is left to check, which knows a repeated request.
		e, err := c.S.db.Read().OrgEvent(c.Context(), id)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil && e.DeletedAt == nil && e.UpdatedAt == readAt {
			people, err := loadPeople(c.Context(), c.S.db.Read())
			if err != nil {
				return err
			}
			before = e.Invitees
			if after, err = guests.apply(before, people); err != nil {
				return err
			}
			if sent["invitees"], err = json.Marshal(after); err != nil {
				return err
			}
		}
		body, err := json.Marshal(sent)
		if err != nil {
			return err
		}
		as.R.Body, as.R.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		return as.orgEventWrite()
	})
	if err != nil {
		return err
	}
	return c.writeDobbyMeeting(id)
}

func (c *Ctx) dobbyMeetingDelete() error {
	if err := c.dobbyRead("dobby:write", true); err != nil {
		return err
	}
	v := c.R.URL.Query()
	if err := dobbyQuery(v, "expectedUpdatedAt"); err != nil {
		return err
	}
	readAt, err := dobbyReadAt(v.Get("expectedUpdatedAt"))
	if err != nil {
		return err
	}
	id := c.R.PathValue("id")
	if _, err := c.dobbyChange(dobbyWrite{scope: "dobby:write", id: id, check: c.dobbyMeetingCheck(id, readAt, func(*store.OrgEvent) error { return nil })},
		nil, nil, (*Ctx).orgEventDelete); err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}
