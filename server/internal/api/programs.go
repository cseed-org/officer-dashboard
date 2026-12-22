package api

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

func (c *Ctx) programTracks() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	out, err := c.S.db.Read().ProgramTracks(c.Context())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"tracks": out})
	return nil
}

var trackKey = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// trackHues are HUES in web/src/lib/colors.ts.
var trackHues = []string{"blue", "amber", "teal", "coral", "violet", "green"}

// checkTrack trims the name and checks what a track's creation and its edit share.
func checkTrack(v *store.ProgramTrack) error {
	v.Name = strings.TrimSpace(v.Name)
	if v.Name == "" || utf8.RuneCountInString(v.Name) > 200 {
		return badRequest("Track name is required (at most 200 characters)")
	}
	if !slices.Contains(trackHues, v.Hue) {
		return badRequest("Track hue must be one of " + strings.Join(trackHues, ", "))
	}
	return nil
}

func (c *Ctx) programTrackCreate() error {
	if _, err := c.can(auth.OrganizationSettings); err != nil {
		return err
	}
	v := store.ProgramTrack{ID: auth.UUID()}
	if err := c.mergeOrgJSON(&v); err != nil {
		return err
	}
	v.ID, v.Key = auth.UUID(), strings.TrimSpace(v.Key)
	if err := checkTrack(&v); err != nil {
		return err
	}
	if !trackKey.MatchString(v.Key) {
		return badRequest("Track key must be 1 to 64 lowercase letters, digits or dashes")
	}
	err := c.S.db.Write(c.Context(), func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.OrganizationSettings); err != nil {
			return err
		}
		if err := q.SaveProgramTrack(c.Context(), v); store.IsConflict(err) {
			return conflict("A track with this key already exists")
		} else if err != nil {
			return err
		}
		return c.audit(c.Context(), q, "program_track.created", "program_track", v.ID, nil, v)
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"track": v})
	return nil
}
func (c *Ctx) programTrackUpdate() error {
	if _, err := c.can(auth.OrganizationSettings); err != nil {
		return err
	}
	var name, hue validate.Field[string]
	if err := c.jsonBody(func(r *validate.Reader) {
		name, hue = r.Str("name", validate.S{}), r.Str("hue", validate.S{})
		if r.Has("key") {
			r.Issues.Add("key", "A track's key cannot be changed")
		}
	}); err != nil {
		return err
	}
	var v store.ProgramTrack
	err := c.S.db.Write(c.Context(), func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.OrganizationSettings); err != nil {
			return err
		}
		before, err := q.ProgramTrack(c.Context(), c.R.PathValue("id"))
		if err != nil {
			return err
		}
		v = before
		if name.Set {
			v.Name = name.V
		}
		if hue.Set {
			v.Hue = hue.V
		}
		if err := checkTrack(&v); err != nil {
			return err
		}
		if v == before {
			return nil
		}
		if err := q.UpdateProgramTrack(c.Context(), v); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "program_track.updated", "program_track", v.ID, before, v)
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"track": v})
	return nil
}
func (c *Ctx) programsList() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	out, err := c.S.db.Read().Programs(c.Context())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"programs": out})
	return nil
}
func validateProgram(p store.Program) error {
	if strings.TrimSpace(p.Name) == "" || len(p.Name) > 200 || len(p.Description) > 10000 || len(p.Location) > 500 || p.Weekday < 0 || p.Weekday > 6 || p.DurationMin < 1 || p.DurationMin > 1440 {
		return badRequest("Invalid program fields")
	}
	if !orgDate(p.StartsOn) || !orgDate(p.EndsOn) || p.EndsOn < p.StartsOn {
		return badRequest("Program dates must be an increasing date range")
	}
	if !hhmm.MatchString(p.StartTime) {
		return badRequest("startTime must be HH:MM")
	}
	a, _ := time.Parse("2006-01-02", p.StartsOn)
	b, _ := time.Parse("2006-01-02", p.EndsOn)
	if b.Sub(a) > 5*366*24*time.Hour {
		return badRequest("Program range must be at most five years")
	}
	first := a
	for int(first.Weekday()) != p.Weekday {
		first = first.AddDate(0, 0, 1)
	}
	if first.After(b) {
		return badRequest("Program range must include a scheduled weekday")
	}
	return nil
}
func (c *Ctx) programWrite() error {
	// Buildspace project editing permits any officer; programs use that same permission.
	if _, err := c.officer(); err != nil {
		return err
	}
	id := c.R.PathValue("id")
	create := id == ""
	if create {
		id = auth.UUID()
	}
	raw, err := readBody(c, 1<<20)
	if err != nil {
		return err
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return badRequest("Expected JSON object")
	}
	for k := range obj {
		switch k {
		case "trackId", "name", "weekday", "startTime", "durationMin", "location", "startsOn", "endsOn", "description":
		default:
			return badRequest("Unknown field: " + k)
		}
	}
	// A missing or null weekday would read as 0, which is Sunday.
	if day, sent := obj["weekday"]; (create && !sent) || string(day) == "null" {
		return badRequest("weekday is required (Sunday=0 to Saturday=6)")
	}
	var out *store.Program
	err = c.officerWrite(func(q *store.Queries) error {
		p := &store.Program{ID: id, CreatedAt: c.S.nowMs(), Exceptions: []store.ProgramException{}}
		var before any
		if !create {
			var err error
			p, err = q.Program(c.Context(), id)
			if err != nil {
				return err
			}
			before = *p
		}
		if len(p.StartTime) == 4 {
			p.StartTime = "0" + p.StartTime // stored as "9:05" before the hour needed two digits
		}
		if json.Unmarshal(raw, p) != nil {
			return badRequest("Invalid field type")
		}
		p.UpdatedAt = c.S.nowMs()
		if err := validateProgram(*p); err != nil {
			return err
		}
		tracks, err := q.ProgramTracks(c.Context())
		if err != nil {
			return err
		}
		found := false
		for _, t := range tracks {
			found = found || t.ID == p.TrackID
		}
		if !found {
			return badRequest("Unknown program track")
		}
		if err = q.SaveProgram(c.Context(), *p); err != nil {
			return err
		}
		if err = q.PruneProgramExceptions(c.Context(), *p); err != nil {
			return err
		}
		p, err = q.Program(c.Context(), p.ID)
		if err != nil {
			return err
		}
		if err = c.S.projectProgram(c.Context(), q, *p); err != nil {
			return err
		}
		if err = c.audit(c.Context(), q, "program.saved", "program", id, before, p); err != nil {
			return err
		}
		out = p
		return nil
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, map[string]any{"program": out})
	return nil
}
func (c *Ctx) programDelete() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	id := c.R.PathValue("id")
	err := c.officerWrite(func(q *store.Queries) error {
		p, err := q.Program(c.Context(), id)
		if err != nil {
			return err
		}
		if err = q.DeleteOrgSource(c.Context(), "program", id, c.S.nowMs()); err != nil {
			return err
		}
		if err = q.DeleteProgram(c.Context(), id); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "program.deleted", "program", id, p, nil)
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}
func (c *Ctx) programExceptionWrite() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	id := c.R.PathValue("id")
	v := store.ProgramException{ProgramID: id}
	deleting := c.R.Method == "DELETE"
	if deleting {
		v.OnDate = c.R.URL.Query().Get("onDate")
	} else {
		raw, err := readBody(c, 1<<20)
		if err != nil {
			return err
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if !json.Valid(raw) || dec.Decode(&v) != nil {
			return badRequest("Invalid or unknown field")
		}
		v.ProgramID = id
	}
	if !orgDate(v.OnDate) {
		return badRequest("onDate is required (YYYY-MM-DD)")
	}
	if !deleting {
		if v.Kind != "skip" && v.Kind != "move" {
			return badRequest("Exception kind must be skip or move")
		}
		if v.Kind == "skip" {
			v.NewStartsAt, v.NewEndsAt, v.NewLocation = nil, nil, nil
		} else {
			if v.NewStartsAt == nil || v.NewEndsAt == nil || !orgInstant(*v.NewStartsAt) || !orgInstant(*v.NewEndsAt) {
				return badRequest("Moved session needs start and end instants")
			}
			a, _ := time.Parse(time.RFC3339Nano, *v.NewStartsAt)
			b, _ := time.Parse(time.RFC3339Nano, *v.NewEndsAt)
			if !b.After(a) {
				return badRequest("End must follow start")
			}
			if b.Sub(a) > 24*time.Hour {
				return badRequest("Moved session must be at most 24 hours")
			}
			if v.NewLocation != nil && utf8.RuneCountInString(*v.NewLocation) > 500 {
				return badRequest("Location must be at most 500 characters")
			}
		}
	}
	var out *store.Program
	err := c.officerWrite(func(q *store.Queries) error {
		p, err := q.Program(c.Context(), id)
		if err != nil {
			return err
		}
		d, _ := time.Parse("2006-01-02", v.OnDate)
		if v.OnDate < p.StartsOn || v.OnDate > p.EndsOn || int(d.Weekday()) != p.Weekday {
			return badRequest("onDate must be a scheduled program session")
		}
		if deleting {
			err = q.DeleteProgramException(c.Context(), id, v.OnDate)
		} else {
			err = q.SaveProgramException(c.Context(), v)
		}
		if err != nil {
			return err
		}
		p, err = q.Program(c.Context(), id)
		if err != nil {
			return err
		}
		if err = c.S.projectProgram(c.Context(), q, *p); err != nil {
			return err
		}
		if err = c.audit(c.Context(), q, "program.exception", "program", id, nil, map[string]any{
			"name": p.Name, "onDate": v.OnDate, "kind": v.Kind, "newStartsAt": v.NewStartsAt, "newEndsAt": v.NewEndsAt, "newLocation": v.NewLocation,
		}); err != nil {
			return err
		}
		out = p
		return nil
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, map[string]any{"program": out})
	return nil
}
