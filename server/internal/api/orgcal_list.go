package api

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// orgRange reads ?from=&to=, two dates.
func orgRange(v url.Values) (from, to string, err error) {
	from, to = v.Get("from"), v.Get("to")
	if !orgDate(from) || !orgDate(to) || from >= to {
		return "", "", badRequest("from and to must be dates in increasing order (to is exclusive)")
	}
	a, _ := time.Parse("2006-01-02", from)
	b, _ := time.Parse("2006-01-02", to)
	if b.Sub(a) > 366*24*time.Hour {
		return "", "", badRequest("Calendar range must be at most 366 days")
	}
	return from, to, nil
}

func (c *Ctx) orgEvents() error {
	if err := c.orgOfficer(false); err != nil {
		return err
	}
	v := c.R.URL.Query()
	from, to, err := orgRange(v)
	if err != nil {
		return err
	}
	keys := map[string]bool{}
	if raw := v.Get("cal"); raw != "" {
		for _, k := range strings.Split(raw, ",") {
			if k != "internal" && k != "external" && k != "programs" && k != "events" {
				return badRequest("Unknown calendar")
			}
			keys[k] = true
		}
	}
	out, err := c.orgOccurrences(from, to, keys)
	if err != nil {
		return err
	}
	if err := c.orgFillAttendees(out); err != nil {
		return err
	}
	if v.Get("mine") == "1" {
		mine := out[:0]
		for _, e := range out {
			if e.MyStatus != nil || (e.Kind == "deadline" && len(e.Invitees) == 0) {
				mine = append(mine, e)
			}
		}
		out = mine
	}
	writeJSON(c.W, 200, map[string]any{"events": out, "timezone": "America/Los_Angeles"})
	return nil
}

// orgOccurrences lists what is on the calendars with these keys (all of them for none) from one
// date to another, each date of a repeating item on its own.
func (c *Ctx) orgOccurrences(from, to string, keys map[string]bool) ([]store.OrgEvent, error) {
	all, err := c.S.db.Read().OrgEventsNear(c.Context(), from, to)
	if err != nil {
		return nil, err
	}
	out := []store.OrgEvent{}
	var programs []store.Program
	for _, e := range all {
		if len(keys) > 0 && !keys[e.CalendarKey] {
			continue
		}
		// Every occurrence below is a copy of e, so all carry the master's times.
		e = withSeries(e)
		if e.SourceKind == "program" && e.SourceID != nil {
			if programs == nil {
				if programs, err = c.S.db.Read().Programs(c.Context()); err != nil {
					return nil, err
				}
			}
			i := slices.IndexFunc(programs, func(p store.Program) bool { return p.ID == *e.SourceID })
			if i < 0 {
				return nil, store.ErrNotFound
			}
			p := programs[i]
			for _, v := range expandOrgEvent(e, from, to) {
				date := (*v.StartsAt)[:10]
				skip := false
				for _, ex := range p.Exceptions {
					if ex.OnDate == date {
						skip = true
						break
					}
				}
				if !skip {
					out = append(out, v)
				}
			}
			for _, ex := range p.Exceptions {
				if ex.Kind != "move" {
					continue
				}
				v := e
				v.RRule = nil
				v.StartsAt = ex.NewStartsAt
				v.EndsAt = ex.NewEndsAt
				if ex.NewLocation != nil {
					v.Location = *ex.NewLocation
				}
				out = append(out, expandOrgEvent(v, from, to)...)
			}
		} else {
			items := expandOrgEvent(e, from, to)
			master := e.GoogleEventID
			if e.Origin == "inbound" {
				master = e.InboundGoogleID // overrides from the org account's own calendar
			}
			// A series an older version stored without a start lists as its date range only.
			if master != nil && orgRepeats(e) {
				overrides, err := c.S.db.Read().OrgOverrides(c.Context(), e.CalendarKey, *master)
				if err != nil {
					return nil, err
				}
				for _, o := range overrides {
					var g orgcal.Event
					if err = json.Unmarshal([]byte(o.Payload), &g); err != nil {
						return nil, err
					}
					keep := items[:0]
					for _, v := range items {
						matches := *v.StartsAt == o.OriginalStart
						if !matches && !e.AllDay {
							a, ea := time.Parse(time.RFC3339Nano, *v.StartsAt)
							b, eb := time.Parse(time.RFC3339Nano, o.OriginalStart)
							matches = ea == nil && eb == nil && a.Equal(b)
						}
						if !matches {
							keep = append(keep, v)
						}
					}
					items = keep
					if g.Status != "cancelled" {
						v := e
						v.RRule, v.Recurrence = nil, nil
						v.Title = g.Summary
						v.Location = g.Location
						v.Description = g.Description
						if g.Start.Date != "" {
							v.AllDay = true
							v.StartsAt = &g.Start.Date
							v.EndsAt = &g.End.Date
						} else {
							v.AllDay = false
							v.StartsAt = &g.Start.DateTime
							v.EndsAt = &g.End.DateTime
						}
						items = append(items, expandOrgEvent(v, from, to)...)
					}
				}
			}
			out = append(out, items...)
		}
	}
	return out, nil
}
