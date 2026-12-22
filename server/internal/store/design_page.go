package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

func (q *Queries) designRows(ctx context.Context, where string, args ...any) ([]DesignRequest, error) {
	out := []DesignRequest{}
	err := iter(q.query(ctx, `SELECT `+designCols+` FROM design_requests `+where, args...)).each(func(rows *sql.Rows) error {
		d, err := scanDesign(rows)
		if err != nil {
			return err
		}
		out = append(out, *d)
		return nil
	})
	return out, err
}

// DesignBoard retains every active card. Completed work has a separate cursor.
func (q *Queries) DesignBoard(ctx context.Context) ([]DesignRequest, error) {
	return q.designRows(ctx, `WHERE stage<>'delivered' ORDER BY updated_at DESC,id`)
}

func (q *Queries) DesignDeliveredTotal(ctx context.Context) (int, error) {
	var total int
	err := q.queryRow(ctx, `SELECT count(*) FROM design_requests WHERE stage='delivered'`).Scan(&total)
	return total, err
}

func (q *Queries) DesignDeliveredPage(ctx context.Context, hasCursor bool, at int64, id string, limit int) ([]DesignRequest, int, error) {
	where := `WHERE stage='delivered'`
	var args []any
	if hasCursor {
		where += ` AND (updated_at < ? OR (updated_at=? AND id>?))`
		args = append(args, at, at, id)
	}
	args = append(args, limit)
	out := []DesignRequest{}
	total := 0
	err := iter(q.query(ctx, `SELECT (SELECT count(*) FROM design_requests WHERE stage='delivered'),`+designCols+` FROM design_requests `+where+` ORDER BY updated_at DESC,id LIMIT ?`, args...)).each(func(rows *sql.Rows) error {
		d, err := scanDesign(rows, &total)
		if err != nil {
			return err
		}
		out = append(out, *d)
		return nil
	})
	if err == nil && len(out) == 0 {
		total, err = q.DesignDeliveredTotal(ctx)
	}
	return out, total, err
}

func (q *Queries) DesignRequestsForEvents(ctx context.Context, ids []string) ([]DesignRequest, error) {
	if len(ids) == 0 {
		return []DesignRequest{}, nil
	}
	raw, _ := json.Marshal(ids)
	out := []DesignRequest{}
	// The rail needs summaries, not briefs/references. Retain all active links and
	// six delivered links per event; the board's history cursor covers the rest.
	err := iter(q.query(ctx, `WITH ranked AS (
 SELECT id,title,event_id,stage,assignee_id,created_at,updated_at,
 row_number() OVER(PARTITION BY event_id,(stage='delivered') ORDER BY updated_at DESC,id) rn
 FROM design_requests WHERE event_id IN (SELECT value FROM json_each(?))
 ) SELECT id,title,event_id,stage,assignee_id,created_at FROM ranked WHERE stage<>'delivered' OR rn<=6 ORDER BY updated_at DESC,id`, string(raw))).each(func(rows *sql.Rows) error {
		var d DesignRequest
		err := rows.Scan(&d.ID, &d.Title, &d.EventID, &d.Stage, &d.AssigneeID, &d.CreatedAt)
		out = append(out, d)
		return err
	})
	return out, err
}
