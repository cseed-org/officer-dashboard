package store

import (
	"context"
	"database/sql"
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
