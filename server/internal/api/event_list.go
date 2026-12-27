package api

import (
	"cmp"
	"context"
	"time"

	"officerdashboard/internal/luma"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// EventsListItem is an event in the list, with how much of its guest list is in.
type EventsListItem struct {
	EventListItem
	GuestData string `json:"guestData"`
}

func (c *Ctx) eventsList() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var p page[EventsListItem]
	rows, next, err := c.eventsPage()
	if err != nil {
		return err
	}
	ctx := c.Context()
	q := c.S.db.Read()
	cat, err := loadEventCatalog(ctx, q)
	if err != nil {
		return err
	}
	if p.Items, err = c.eventsListItems(ctx, q, cat, rows); err != nil {
		return err
	}
	p.NextCursor = next
	writeJSON(c.W, 200, p)
	return nil
}

// eventsPage reads the events that the query (EventsListQuery) asks for, newest first, and the cursor
// of the next page. Its days are in the caller's time zone, or the club's without a caller.
func (c *Ctx) eventsPage() (rows []store.Event, next *string, err error) {
	var when string
	var qtext, from, to validate.Field[string]
	var cursor string
	var limit int
	if err := c.query(func(r *validate.Reader) {
		cursor, limit = pageQuery(r)
		when = r.Str("when", validate.S{Enum: []string{"upcoming", "past", "all"}, HasDef: true, Default: "all"}).V
		qtext = r.Str("q", validate.S{Max: 100})
		from = r.Str("from", validate.S{Format: "date"})
		to = r.Str("to", validate.S{Format: "date"})
	}); err != nil {
		return nil, nil, err
	}
	ctx := c.Context()
	f := store.EventFilter{When: when, Search: qtext.V, Limit: limit + 1, Now: c.S.now()}
	if from.V != "" || to.V != "" {
		zone := c.S.clubZone(ctx)
		if c.User != nil {
			zone = c.S.effectiveZone(ctx, c.User.ID)
		}
		if from.V != "" {
			day, _ := time.ParseInLocation("2006-01-02", from.V, zone)
			f.From = &day
		}
		if to.V != "" {
			day, _ := time.ParseInLocation("2006-01-02", to.V, zone)
			end := day.AddDate(0, 0, 1)
			f.To = &end
		}
	}
	if cursor != "" {
		f.CursorMs, f.CursorID, err = parseCursor(cursor)
		if err != nil || cursorKey(f.CursorMs, f.CursorID) != cursor {
			// Preserve the lexical cursors older clients could send. Canonical cursors
			// use the indexed tuple comparison.
			f.CursorRaw = cursor
		} else {
			f.HasCursor = true
		}
	}
	if rows, err = c.S.db.Read().EventPage(ctx, f); err != nil {
		return nil, nil, err
	}
	if len(rows) > limit {
		last := eventKey(rows[limit-1])
		next, rows = &last, rows[:limit]
	}
	return rows, next, nil
}

func (c *Ctx) eventsListItems(ctx context.Context, q *store.Queries, cat *catalog, events []store.Event) ([]EventsListItem, error) {
	ids := make([]string, len(events))
	for i := range events {
		ids[i] = events[i].ID
	}
	counts, err := q.EventCounts(ctx, "", ids)
	if err != nil {
		return nil, err
	}
	hosts, err := q.EventHostsFor(ctx, ids)
	if err != nil {
		return nil, err
	}
	guests, err := q.EventGuestLists(ctx, ids)
	if err != nil {
		return nil, err
	}
	if err := cat.loadFormer(ctx, c.S, q); err != nil {
		return nil, err
	}
	zone := c.S.clubZone(ctx)
	out := make([]EventsListItem, 0, len(events))
	for i := range events {
		e := &events[i]
		out = append(out, EventsListItem{eventItem(cat, *e, counts[e.ID], hosts[e.ID]), guestData(e, guests[e.ID], zone)})
	}
	return out, nil
}

// guestData is "final" once someone is checked in or the list was read after the event. A list from
// before it can't have the check-ins yet, so it is "early".
func guestData(e *store.Event, g store.GuestList, zone *time.Location) string {
	switch {
	case g.NoLuma:
		return "notNeeded"
	case !g.HasGuests:
		return "none"
	case g.CheckedIn:
		return "final"
	}
	if end, err := eventEnd(e, zone); err == nil && g.ReadAt >= end.UnixMilli() {
		return "final"
	}
	return "early"
}

// eventEnd is when the event is over: its end, else its start, else the end of the last day it could be on.
func eventEnd(e *store.Event, zone *time.Location) (time.Time, error) {
	if e.StartsAt == "" && e.TentativeFrom != nil {
		last := *cmp.Or(e.TentativeTo, e.TentativeFrom)
		day, err := time.ParseInLocation(time.DateOnly, last, zone)
		return day.AddDate(0, 0, 1), err
	}
	return luma.ParseInstant(*cmp.Or(e.EndsAt, &e.StartsAt))
}
