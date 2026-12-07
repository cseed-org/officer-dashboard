package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// The personal Google Calendar sync is retired (0.21): the org calendar invites officers
// instead. These queries serve the job that revokes the stored grants; the legacy tables
// are dropped in the next release.

// GoogleTokens lists the personal grants still stored.
func (q *Queries) GoogleTokens(ctx context.Context) ([]GoogleToken, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT user_id,account_sub,account_email,sealed_refresh_token,sealed_access_token,access_expires_at,connected_at,oauth_client_id FROM google_calendar_tokens ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GoogleToken
	for rows.Next() {
		var t GoogleToken
		var exp *Ms
		var at Ms
		if err := rows.Scan(&t.UserID, &t.AccountSub, &t.AccountEmail, &t.SealedRefresh, &t.SealedAccess, &exp, &at, &t.ClientID); err != nil {
			return nil, err
		}
		t.AccessExpires, t.ConnectedAt = msPtr(exp), int64(at)
		out = append(out, t)
	}
	return out, rows.Err()
}

// FirstAuditAt is when action was first logged for the entity, or nil.
func (q *Queries) FirstAuditAt(ctx context.Context, action, entityID string) (*int64, error) {
	var at sql.NullInt64
	err := q.q.QueryRowContext(ctx, `SELECT min(created_at) FROM audit_log WHERE action=? AND entity_id=?`, action, entityID).Scan(&at)
	if err != nil || !at.Valid {
		return nil, err
	}
	return &at.Int64, nil
}

// RetiredGoogle is the newest calendar.google_retired entry for a user: the account the
// retire job disconnected and when.
type RetiredGoogle struct {
	AccountEmail *string
	At           int64
}

// LatestGoogleRetired reads the user's newest calendar.google_retired audit entry.
func (q *Queries) LatestGoogleRetired(ctx context.Context, userID string) (*RetiredGoogle, error) {
	var after sql.NullString
	var at int64
	err := q.q.QueryRowContext(ctx, `SELECT after_json, created_at FROM audit_log WHERE action='calendar.google_retired' AND entity_id=? ORDER BY created_at DESC, id DESC LIMIT 1`, userID).Scan(&after, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := &RetiredGoogle{At: at}
	if after.Valid {
		var v struct {
			AccountEmail *string `json:"accountEmail"`
		}
		if json.Unmarshal([]byte(after.String), &v) == nil {
			out.AccountEmail = v.AccountEmail
		}
	}
	return out, nil
}
