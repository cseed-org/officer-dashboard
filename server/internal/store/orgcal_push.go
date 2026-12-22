package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// OrgChannel is a Google push channel on one watched calendar (an org calendar key, or
// "inbox" for the org account's own calendar).
type OrgChannel struct {
	CalendarRef, ChannelID, ResourceID, TokenHash, Address string
	ExpiresAt, CreatedAt                                   int64
	ConfirmedAt, LastMessageAt                             *int64
}

// OrgOldChannel is a channel replaced during renewal: still accepted until StopAfter, when
// the loop stops it at Google and deletes it.
type OrgOldChannel struct {
	ChannelID, CalendarRef, ResourceID, TokenHash string
	StopAfter                                     int64
}

func (q *Queries) OrgChannels(ctx context.Context) ([]OrgChannel, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT calendar_ref,channel_id,resource_id,token_hash,address,expires_at,created_at,confirmed_at,last_message_at FROM org_cal_channels ORDER BY calendar_ref`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OrgChannel{}
	for rows.Next() {
		var c OrgChannel
		if err := rows.Scan(&c.CalendarRef, &c.ChannelID, &c.ResourceID, &c.TokenHash, &c.Address, &c.ExpiresAt, &c.CreatedAt, &c.ConfirmedAt, &c.LastMessageAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ReplaceOrgChannel stores c as its calendar's channel. The channel it replaces (if any)
// moves to org_cal_old_channels and is still accepted until stopAfter.
func (q *Queries) ReplaceOrgChannel(ctx context.Context, c OrgChannel, stopAfter int64) error {
	if _, err := q.q.ExecContext(ctx, `INSERT OR REPLACE INTO org_cal_old_channels(channel_id,calendar_ref,resource_id,token_hash,stop_after) SELECT channel_id,calendar_ref,resource_id,token_hash,? FROM org_cal_channels WHERE calendar_ref=?`, stopAfter, c.CalendarRef); err != nil {
		return err
	}
	_, err := q.q.ExecContext(ctx, `INSERT OR REPLACE INTO org_cal_channels(calendar_ref,channel_id,resource_id,token_hash,address,expires_at,created_at) VALUES(?,?,?,?,?,?,?)`, c.CalendarRef, c.ChannelID, c.ResourceID, c.TokenHash, c.Address, c.ExpiresAt, c.CreatedAt)
	return err
}

// RetireOrgChannel moves a calendar's channel to the old channels, to be stopped at once.
func (q *Queries) RetireOrgChannel(ctx context.Context, ref string, stopAfter int64) error {
	if _, err := q.q.ExecContext(ctx, `INSERT OR REPLACE INTO org_cal_old_channels(channel_id,calendar_ref,resource_id,token_hash,stop_after) SELECT channel_id,calendar_ref,resource_id,token_hash,? FROM org_cal_channels WHERE calendar_ref=?`, stopAfter, ref); err != nil {
		return err
	}
	_, err := q.q.ExecContext(ctx, `DELETE FROM org_cal_channels WHERE calendar_ref=?`, ref)
	return err
}

// OrgChannelByID finds a current or replaced channel by its id.
func (q *Queries) OrgChannelByID(ctx context.Context, id string) (ref, resourceID, tokenHash string, err error) {
	err = q.q.QueryRowContext(ctx, `SELECT calendar_ref,resource_id,token_hash FROM org_cal_channels WHERE channel_id=?
 UNION ALL SELECT calendar_ref,resource_id,token_hash FROM org_cal_old_channels WHERE channel_id=? LIMIT 1`, id, id).Scan(&ref, &resourceID, &tokenHash)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

// MarkOrgChannel records a verified message: "sync" confirms the channel, anything else is
// a change notice. Replaced channels have no timestamps to keep.
func (q *Queries) MarkOrgChannel(ctx context.Context, id string, sync bool, at int64) error {
	col := "last_message_at"
	if sync {
		col = "confirmed_at"
	}
	_, err := q.q.ExecContext(ctx, `UPDATE org_cal_channels SET `+col+`=? WHERE channel_id=?`, at, id)
	return err
}

// DueOrgOldChannels lists replaced channels whose overlap has ended.
func (q *Queries) DueOrgOldChannels(ctx context.Context, now int64) ([]OrgOldChannel, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT channel_id,calendar_ref,resource_id,token_hash,stop_after FROM org_cal_old_channels WHERE stop_after<=? ORDER BY stop_after`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OrgOldChannel{}
	for rows.Next() {
		var c OrgOldChannel
		if err := rows.Scan(&c.ChannelID, &c.CalendarRef, &c.ResourceID, &c.TokenHash, &c.StopAfter); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (q *Queries) DeleteOrgOldChannel(ctx context.Context, id string) error {
	_, err := q.q.ExecContext(ctx, `DELETE FROM org_cal_old_channels WHERE channel_id=?`, id)
	return err
}

// OrgAllChannels lists every channel, current and replaced, for stopping on disconnect.
func (q *Queries) OrgAllChannels(ctx context.Context) ([]OrgOldChannel, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT channel_id,calendar_ref,resource_id,token_hash,0 FROM org_cal_channels UNION ALL SELECT channel_id,calendar_ref,resource_id,token_hash,stop_after FROM org_cal_old_channels`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OrgOldChannel{}
	for rows.Next() {
		var c OrgOldChannel
		if err := rows.Scan(&c.ChannelID, &c.CalendarRef, &c.ResourceID, &c.TokenHash, &c.StopAfter); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// OrgInboxLastImport is when the org account's own calendar was last read (nil: never).
func (q *Queries) OrgInboxLastImport(ctx context.Context) (*int64, error) {
	var at *int64
	err := q.q.QueryRowContext(ctx, `SELECT last_import_at FROM org_cal_inbox_state WHERE id=1`).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return at, err
}

// OrgInboxSyncToken is the incremental sync token of the org account's own calendar.
func (q *Queries) OrgInboxSyncToken(ctx context.Context) (string, error) {
	var token *string
	err := q.q.QueryRowContext(ctx, `SELECT sync_token FROM org_cal_inbox_state WHERE id=1`).Scan(&token)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil || token == nil {
		return "", err
	}
	return *token, nil
}

// SetOrgInboxState records a finished read of the org account's own calendar.
func (q *Queries) SetOrgInboxState(ctx context.Context, token string, at int64) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO org_cal_inbox_state(id,sync_token,last_import_at) VALUES(1,nullif(?,''),?) ON CONFLICT(id) DO UPDATE SET sync_token=excluded.sync_token,last_import_at=excluded.last_import_at`, token, at)
	return err
}

// OrgEventByInbound finds the row imported from an invitation on the org account's calendar.
func (q *Queries) OrgEventByInbound(ctx context.Context, googleID string) (*OrgEvent, error) {
	var id string
	if err := q.q.QueryRowContext(ctx, `SELECT id FROM org_cal_events WHERE inbound_google_id=?`, googleID).Scan(&id); err != nil {
		return nil, notFound(err)
	}
	return q.OrgEvent(ctx, id)
}

// ClearOrgInboundOverrides forgets the stored instance overrides of every imported series
// (a full re-read of the org account's calendar stores them again).
func (q *Queries) ClearOrgInboundOverrides(ctx context.Context) error {
	_, err := q.q.ExecContext(ctx, `DELETE FROM org_cal_overrides WHERE master_google_id IN (SELECT inbound_google_id FROM org_cal_events WHERE inbound_google_id IS NOT NULL)`)
	return err
}

// MoveOrgInboundOverrides keeps an imported series' overrides with it when it is
// reclassified between Internal and External.
func (q *Queries) MoveOrgInboundOverrides(ctx context.Context, master, key string) error {
	_, err := q.q.ExecContext(ctx, `UPDATE OR REPLACE org_cal_overrides SET calendar_key=? WHERE master_google_id=?`, key, master)
	return err
}

// OrgInboxFullResync removes imported rows the org account's calendar no longer has, also when
// a guest add still waits: it has no invitation to go to.
func (q *Queries) OrgInboxFullResync(ctx context.Context, seen []string, now int64) error {
	raw, _ := json.Marshal(seen)
	if err := q.Exec(ctx, `UPDATE org_cal_events SET deleted_at=?,updated_at=? WHERE origin='inbound' AND deleted_at IS NULL AND inbound_google_id NOT IN (SELECT value FROM json_each(?))`, now, now, string(raw)); err != nil {
		return err
	}
	return q.Exec(ctx, `DELETE FROM org_cal_outbox WHERE event_id IN (SELECT id FROM org_cal_events WHERE origin='inbound' AND deleted_at IS NOT NULL)`)
}
