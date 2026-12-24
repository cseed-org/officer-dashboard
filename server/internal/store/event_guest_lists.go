package store

import (
	"context"
	"database/sql"
)

// GuestList says how much of an event's guest list the dashboard has.
type GuestList struct {
	// NoLuma marks an event that has no guest list to import.
	NoLuma    bool
	HasGuests bool
	CheckedIn bool
	// ReadAt is when the list was last imported or read from Luma, in epoch milliseconds.
	ReadAt int64
}

// EventGuestLists reads the guest list state of these events in one query.
func (q *Queries) EventGuestLists(ctx context.Context, ids []string) (map[string]GuestList, error) {
	out := make(map[string]GuestList, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	// Importing a file again changes guests in place, so the guests' own dates are not enough. The
	// ingest API records no batch, so the batches are not enough either.
	// From Luma, only a read of the whole list counts. It writes every row, so the oldest row is from
	// then or was changed alone since, by an approval or a webhook. ok_at moves with each good status,
	// also when the guests failed. The earlier of the two holds for both. A guest Luma added alone
	// (source 'api') says nothing about the list.
	err := iter(q.q.QueryContext(ctx, `WITH ids AS (SELECT value AS id FROM json_each(?))
		SELECT ids.id, coalesce(l.no_luma, 0), g.event_id IS NOT NULL, coalesce(g.checked_in, 0), max(coalesce(g.read_at, 0), coalesce(b.read_at, 0), min(coalesce(ls.ok_at, 0), coalesce(s.read_at, 0)))
		FROM ids
		LEFT JOIN luma_links l ON l.event_id = ids.id
		LEFT JOIN (SELECT event_id, max(checked_in_at IS NOT NULL) AS checked_in, max(iif(source IS 'api', 0, created_at)) AS read_at FROM event_guests
			WHERE event_id IN (SELECT id FROM ids) GROUP BY event_id) g ON g.event_id = ids.id
		LEFT JOIN (SELECT event_id, max(created_at) AS read_at FROM import_batches
			WHERE kind = 'luma_guests' AND status IN ('applied', 'duplicate') AND event_id IN (SELECT id FROM ids) GROUP BY event_id) b ON b.event_id = ids.id
		LEFT JOIN luma_status ls ON ls.event_id = ids.id
		LEFT JOIN (SELECT event_id, min(updated_at) AS read_at FROM luma_guests
			WHERE event_id IN (SELECT id FROM ids) GROUP BY event_id) s ON s.event_id = ids.id`, jsonList(ids))).each(func(rows *sql.Rows) error {
		var id string
		var g GuestList
		if err := rows.Scan(&id, &g.NoLuma, &g.HasGuests, &g.CheckedIn, &g.ReadAt); err != nil {
			return err
		}
		out[id] = g
		return nil
	})
	return out, err
}
