package store

import (
	"context"
	"database/sql"
	"errors"
)

// HostedEvent is the newest event a user hosted.
type HostedEvent struct {
	ID       string
	Name     string
	StartsAt string
}

// HostingStats are one user's own hosting numbers.
type HostingStats struct {
	EventsHosted int
	Attendees    int
	LastEvent    *HostedEvent
}

// hostedWhere defines "hosted": the user is the event's lead or one of its host officers, the
// event is published or completed (not a draft or cancelled) and it has already started.
// Tentative events (no fixed start) are left out of every time-based count.
const hostedWhere = `e.starts_at IS NOT NULL AND ? IN (SELECT e.host_user_id UNION ALL SELECT h.user_id FROM event_host_officers h WHERE h.event_id = e.id) AND e.status IN ('published','completed') AND julianday(e.starts_at) <= julianday(?, 'unixepoch')`

// MyHostingStats returns events hosted, checked-in attendees across them and the most recent
// one. nowMs is the current time in Unix milliseconds.
func (q *Queries) MyHostingStats(ctx context.Context, userID string, nowMs int64) (HostingStats, error) {
	var s HostingStats
	nowSec := float64(nowMs) / 1000
	err := q.q.QueryRowContext(ctx, `SELECT count(*),
		coalesce(sum((SELECT count(*) FROM event_guests g WHERE g.event_id = e.id AND g.checked_in_at IS NOT NULL)), 0)
		FROM events e WHERE `+hostedWhere, userID, nowSec).Scan(&s.EventsHosted, &s.Attendees)
	if err != nil {
		return s, err
	}
	if s.EventsHosted == 0 {
		return s, nil
	}
	var h HostedEvent
	err = q.q.QueryRowContext(ctx, `SELECT e.id, e.name, e.starts_at FROM events e WHERE `+hostedWhere+` ORDER BY julianday(e.starts_at) DESC, e.id LIMIT 1`, userID, nowSec).Scan(&h.ID, &h.Name, &h.StartsAt)
	if errors.Is(err, sql.ErrNoRows) { // the event vanished between the two reads
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.LastEvent = &h
	return s, nil
}
