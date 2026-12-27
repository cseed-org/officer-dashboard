package store

import (
	"context"
	"database/sql"
	"errors"
)

// Dobby is the club's Discord bot; its routes are in internal/api/dobby*.go.

// DobbyRequest is a change Dobby made for an officer, by its Idempotency-Key.
type DobbyRequest struct {
	UserID, Key, Fingerprint, ResultID string
	CreatedAt                          int64
}

// dobbyRequestDays is how long a retry still answers with what the first request made.
const dobbyRequestDays = 30

// DobbyRequest returns ErrNotFound for a key the officer hasn't used.
func (q *Queries) DobbyRequest(ctx context.Context, userID, key string) (*DobbyRequest, error) {
	r := DobbyRequest{UserID: userID, Key: key}
	err := q.q.QueryRowContext(ctx, `SELECT fingerprint, result_id, created_at FROM dobby_requests WHERE user_id = ? AND key = ?`, userID, key).
		Scan(&r.Fingerprint, &r.ResultID, &r.CreatedAt)
	if err != nil {
		return nil, notFound(err)
	}
	return &r, nil
}

// InsertDobbyRequest records a change with the change itself, and drops the old ones.
func (q *Queries) InsertDobbyRequest(ctx context.Context, r DobbyRequest) error {
	if err := q.Exec(ctx, `DELETE FROM dobby_requests WHERE created_at < ?`, r.CreatedAt-dobbyRequestDays*24*60*60*1000); err != nil {
		return err
	}
	return q.Exec(ctx, `INSERT INTO dobby_requests(user_id, key, fingerprint, result_id, created_at) VALUES(?,?,?,?,?)`,
		r.UserID, r.Key, r.Fingerprint, r.ResultID, r.CreatedAt)
}

// AuditChange is an audit row as a pointer to what changed: no names, snapshots or actors.
type AuditChange struct {
	ID, EntityType string
	EntityID       *string
	// PurchaseID and DesignID are the request the row is about, while it exists. A purchase job's row
	// is about its purchase.
	PurchaseID, DesignID *string
	Status, RequesterID  *string
	// EventID is the event the request is linked to, and EventBefore a design request's before this row.
	EventID, EventBefore *string
}

// AuditChangesAfter lists up to limit audit rows written after the row with this id, oldest first.
// Rows are only ever added, one writer at a time, so rowid is the order they were committed in.
// ErrNotFound: the log has no such row.
func (q *Queries) AuditChangesAfter(ctx context.Context, id string, limit int) ([]AuditChange, error) {
	var after int64
	if err := q.q.QueryRowContext(ctx, `SELECT rowid FROM audit_log WHERE id = ?`, id).Scan(&after); err != nil {
		return nil, notFound(err)
	}
	var out []AuditChange
	err := iter(q.q.QueryContext(ctx, `SELECT a.id, a.entity_type, a.entity_id, p.id, d.id, p.status,
 coalesce(p.requester_id, d.requester_id), coalesce(p.event_id, d.event_id),
 CASE WHEN a.entity_type = 'design_request' THEN json_extract(a.before_json, '$.eventId') END
FROM (SELECT rowid AS n, id, entity_type, entity_id, before_json FROM audit_log WHERE rowid > ? ORDER BY rowid LIMIT ?) a
LEFT JOIN fulfillment_jobs j ON a.entity_type = 'fulfillment_job' AND j.id = a.entity_id
LEFT JOIN purchase_requests p ON a.entity_type IN ('purchase_request', 'fulfillment_job') AND p.id = coalesce(j.request_id, a.entity_id)
LEFT JOIN design_requests d ON a.entity_type = 'design_request' AND d.id = a.entity_id
ORDER BY a.n`, after, limit)).each(func(rows *sql.Rows) error {
		var c AuditChange
		err := rows.Scan(&c.ID, &c.EntityType, &c.EntityID, &c.PurchaseID, &c.DesignID, &c.Status, &c.RequesterID, &c.EventID, &c.EventBefore)
		out = append(out, c)
		return err
	})
	return out, err
}

// LastAuditID is the newest audit row's id, "" for an empty log.
func (q *Queries) LastAuditID(ctx context.Context) (string, error) {
	var id string
	err := q.q.QueryRowContext(ctx, `SELECT id FROM audit_log ORDER BY rowid DESC LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// EventPurchase is how far a purchase request for an event is.
type EventPurchase struct {
	EventID, Status string
	NeededBy        *string
}

// EventPurchases lists the purchase requests of these events, without drafts, which are private.
func (q *Queries) EventPurchases(ctx context.Context, ids []string) ([]EventPurchase, error) {
	var out []EventPurchase
	err := iter(q.q.QueryContext(ctx, `SELECT event_id, status, needed_by FROM purchase_requests
 WHERE status <> 'draft' AND event_id IN (SELECT value FROM json_each(?))`, jsonList(ids))).each(func(rows *sql.Rows) error {
		var p EventPurchase
		err := rows.Scan(&p.EventID, &p.Status, &p.NeededBy)
		out = append(out, p)
		return err
	})
	return out, err
}

// DesignRequestsBy lists an officer's own design requests, most recently updated first.
func (q *Queries) DesignRequestsBy(ctx context.Context, requesterID string, limit int) ([]DesignRequest, error) {
	return q.designRows(ctx, `WHERE requester_id = ? ORDER BY updated_at DESC, id LIMIT ?`, requesterID, limit)
}
