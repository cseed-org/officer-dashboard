package api

import (
	"cmp"
	"context"
	"time"

	"officerdashboard/internal/luma"
	"officerdashboard/internal/store"
)

// EventsListItem is an event in the list, with how much of its guest list is in.
type EventsListItem struct {
	EventListItem
	GuestData string `json:"guestData"`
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
