package store

import (
	"context"
	"net/url"

	"officerdashboard/internal/money"
)

var purchaseStatusLabel = map[string]string{"draft": "draft", "submitted": "pending", "approved": "approved", "fulfilling": "buying", "fulfilled": "bought", "reimbursed": "paid out", "closed": "closed"}

// Drafts are visible only to the requester and purchase approvers.
func loadPurchaseDeadlines(ctx context.Context, q *Queries, window CalendarRange) ([]CalendarItem, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT id,number,title,needed_by,status,total_cents FROM purchase_requests
 WHERE needed_by IS NOT NULL AND needed_by>=? AND needed_by<?
 AND (status IN ('submitted','approved','fulfilling','fulfilled','reimbursed','closed') OR (status='draft' AND (?=1 OR requester_id=?)))
 ORDER BY needed_by,id`, window.FirstDate, window.EndDate, window.Director, window.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CalendarItem{}
	for rows.Next() {
		var v CalendarItem
		var number string
		var cents int64
		if err := rows.Scan(&v.ID, &number, &v.Title, &v.Date, &v.Type, &cents); err != nil {
			return nil, err
		}
		v.Done = v.Type == "fulfilled" || v.Type == "reimbursed" || v.Type == "closed"
		detail := "#" + number + " · " + money.Format(cents) + " · " + purchaseStatusLabel[v.Type]
		v.Detail = &detail
		v.Href = "/finance?id=" + url.QueryEscape(v.ID)
		out = append(out, v)
	}
	return out, rows.Err()
}
