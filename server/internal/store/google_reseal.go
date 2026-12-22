package store

import (
	"context"
	"database/sql"
	"errors"
)

// ResealGoogleTokens passes every stored Google token (officers' calendar accounts, the
// organization calendar account and the Drive account) through reseal and saves the ones
// it changed. It runs inside the caller's write transaction, so either every token moves
// to the new key or none does. It returns how many values changed, and how many accounts
// hold a refresh token reseal could not open (ok false): those accounts must reconnect.
func (q *Queries) ResealGoogleTokens(ctx context.Context, reseal func(sealed string) (out string, changed, ok bool)) (changed, lost int, err error) {
	tables := []struct{ table, key, refresh, access string }{
		{"google_calendar_tokens", "user_id", "sealed_refresh_token", "sealed_access_token"},
		{"org_google_account", "id", "sealed_refresh", "sealed_access"},
		{"drive_google_account", "id", "sealed_refresh", "sealed_access"},
	}
	for _, t := range tables {
		type row struct {
			key             any
			refresh, access sql.NullString
		}
		var all []row
		rows, err := q.q.QueryContext(ctx, `SELECT `+t.key+`,`+t.refresh+`,`+t.access+` FROM `+t.table)
		if err != nil {
			return changed, lost, err
		}
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.key, &r.refresh, &r.access); err != nil {
				rows.Close()
				return changed, lost, err
			}
			all = append(all, r)
		}
		if err := rows.Close(); err != nil {
			return changed, lost, err
		}
		if err := rows.Err(); err != nil {
			return changed, lost, err
		}
		for _, r := range all {
			refresh, a, ok := reseal(r.refresh.String)
			access, b, _ := reseal(r.access.String)
			if !ok {
				lost++
			}
			if !a && !b {
				continue
			}
			nr, na := r.refresh, r.access
			if a {
				nr.String = refresh
				changed++
			}
			if b {
				na.String = access
				changed++
			}
			if _, err := q.q.ExecContext(ctx, `UPDATE `+t.table+` SET `+t.refresh+`=?,`+t.access+`=? WHERE `+t.key+`=?`, nr, na, r.key); err != nil {
				return changed, lost, err
			}
		}
	}
	return changed, lost, nil
}

// sealedColumns are the columns holding sealed Google tokens.
var sealedColumns = []struct{ table, column string }{
	{"google_calendar_tokens", "sealed_refresh_token"}, {"google_calendar_tokens", "sealed_access_token"},
	{"org_google_account", "sealed_refresh"}, {"org_google_account", "sealed_access"},
	{"drive_google_account", "sealed_refresh"}, {"drive_google_account", "sealed_access"},
}

// ReplaceSealedToken stores resealed wherever old is still stored. A sealed value is
// unique (each has its own random nonce), so this moves exactly the row that was read to
// the new key, and does nothing when a concurrent write already replaced that value.
// It is idempotent: the lazy migration of a token read under the legacy key.
func (q *Queries) ReplaceSealedToken(ctx context.Context, old, resealed string) (int, error) {
	if old == "" || resealed == "" || old == resealed {
		return 0, nil
	}
	n := 0
	for _, c := range sealedColumns {
		res, err := q.q.ExecContext(ctx, `UPDATE `+c.table+` SET `+c.column+`=? WHERE `+c.column+`=?`, resealed, old)
		if err != nil {
			return n, err
		}
		k, _ := res.RowsAffected()
		n += int(k)
	}
	return n, nil
}

// grantTables are the tables of stored Google grants and the condition for a grant that
// is held (a refresh token, and for Drive not refused by Google).
var grantTables = []struct{ table, held string }{
	{"google_calendar_tokens", "sealed_refresh_token<>''"},
	{"org_google_account", "sealed_refresh<>''"},
	{"drive_google_account", "sealed_refresh<>'' AND revoked_at IS NULL"},
}

// AdoptGoogleGrants binds every held grant stored before the issuing client was recorded
// to clientID, the client in effect: that is the client which issued it.
func (q *Queries) AdoptGoogleGrants(ctx context.Context, clientID string) error {
	if clientID == "" {
		return nil
	}
	for _, t := range grantTables {
		if _, err := q.q.ExecContext(ctx, `UPDATE `+t.table+` SET oauth_client_id=? WHERE oauth_client_id IS NULL AND `+t.held, clientID); err != nil {
			return err
		}
	}
	return nil
}

func (q *Queries) countGoogleGrants(ctx context.Context, where string, args ...any) (int, error) {
	n := 0
	for _, t := range grantTables {
		var k int
		if err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM `+t.table+` WHERE `+t.held+` AND (`+where+`)`, args...).Scan(&k); err != nil {
			return n, err
		}
		n += k
	}
	return n, nil
}

// GoogleGrantsBoundTo counts the held grants issued by clientID.
func (q *Queries) GoogleGrantsBoundTo(ctx context.Context, clientID string) (int, error) {
	return q.countGoogleGrants(ctx, `oauth_client_id=?`, clientID)
}

// DormantGoogleGrantsNotFor counts, while no client is in effect, the held grants that
// clientID cannot use: those issued by another client and those whose client was never
// recorded. Grants already marked as needing reconnection (MarkUnrecordedGoogleGrants)
// are not counted again.
func (q *Queries) DormantGoogleGrantsNotFor(ctx context.Context, clientID string) (int, error) {
	return q.countGoogleGrants(ctx, `oauth_client_id IS NULL OR (oauth_client_id<>'' AND oauth_client_id<>?)`, clientID)
}

// MarkUnrecordedGoogleGrants marks the held grants whose client was never recorded as
// issued by an unknown client (”), so they report that they need reconnecting instead
// of being used with a client that may not have issued them.
func (q *Queries) MarkUnrecordedGoogleGrants(ctx context.Context) error {
	for _, t := range grantTables {
		if _, err := q.q.ExecContext(ctx, `UPDATE `+t.table+` SET oauth_client_id='' WHERE oauth_client_id IS NULL AND `+t.held); err != nil {
			return err
		}
	}
	return nil
}

// SealingKeyFingerprint is the recorded check value of the token sealing key, or
// ErrNotFound before a server first ran with one.
func (q *Queries) SealingKeyFingerprint(ctx context.Context) (string, error) {
	var fp string
	err := q.q.QueryRowContext(ctx, `SELECT fingerprint FROM token_sealing_key_check WHERE id=1`).Scan(&fp)
	return fp, notFound(err)
}

// SetSealingKeyFingerprint records the check value of the key in use.
func (q *Queries) SetSealingKeyFingerprint(ctx context.Context, fingerprint string, at int64) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO token_sealing_key_check(id,fingerprint,recorded_at) VALUES(1,?,?)
		ON CONFLICT(id) DO UPDATE SET fingerprint=excluded.fingerprint,recorded_at=excluded.recorded_at`, fingerprint, at)
	return err
}

// holdsGoogleTokens reports whether any Google token is stored at all.
func (q *Queries) holdsGoogleTokens(ctx context.Context) (bool, error) {
	for _, c := range sealedColumns {
		var one int
		err := q.q.QueryRowContext(ctx, `SELECT 1 FROM `+c.table+` WHERE coalesce(`+c.column+`,'')<>'' LIMIT 1`).Scan(&one)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
	}
	return false, nil
}

// CheckSealingKey compares fingerprint, the check value of the token sealing key in use,
// with the one the database recorded, in one durable transaction. It reports whether the
// stored tokens may be read and written with that key:
//   - no Google token is stored: nothing to protect, so it records nothing (and forgets a
//     recorded value, which belongs to no token) and reports a match;
//   - tokens are stored and nothing is recorded: it records fingerprint (the key in use
//     is the one they are sealed with) and reports a match;
//   - otherwise it reports whether the recorded value is fingerprint.
//
// Callers treat an error as a mismatch: a check that could not complete never lets a
// token be written under a key that may be the wrong one.
func (d *DB) CheckSealingKey(ctx context.Context, fingerprint string, now int64) (match bool, err error) {
	err = d.WriteDurable(ctx, func(q *Queries) error {
		held, err := q.holdsGoogleTokens(ctx)
		if err != nil {
			return err
		}
		recorded, err := q.SealingKeyFingerprint(ctx)
		switch {
		case !held:
			match = true
			if err == nil {
				_, err = q.q.ExecContext(ctx, `DELETE FROM token_sealing_key_check`)
				return err
			}
			if errors.Is(err, ErrNotFound) {
				return nil
			}
			return err
		case errors.Is(err, ErrNotFound):
			match = true
			return q.SetSealingKeyFingerprint(ctx, fingerprint, now)
		case err != nil:
			return err
		}
		match = recorded == fingerprint
		return nil
	})
	return match && err == nil, err
}

// UnopenableGoogleGrants counts the held grants whose refresh token opens cannot open.
func (q *Queries) UnopenableGoogleGrants(ctx context.Context, opens func(sealed string) bool) (int, error) {
	n := 0
	for _, t := range []struct{ table, refresh string }{
		{"google_calendar_tokens", "sealed_refresh_token"}, {"org_google_account", "sealed_refresh"}, {"drive_google_account", "sealed_refresh"},
	} {
		rows, err := q.q.QueryContext(ctx, `SELECT `+t.refresh+` FROM `+t.table+` WHERE `+t.refresh+`<>''`)
		if err != nil {
			return n, err
		}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				rows.Close()
				return n, err
			}
			if !opens(v) {
				n++
			}
		}
		if err := closeRows(rows); err != nil {
			return n, err
		}
	}
	return n, nil
}
