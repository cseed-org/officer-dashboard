package api

import (
	"context"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/store"
)

func saveGoogleToken(ctx context.Context, q *store.Queries, t store.GoogleToken) error {
	return q.Exec(ctx, `INSERT INTO google_calendar_tokens(user_id,account_sub,account_email,sealed_refresh_token,sealed_access_token,access_expires_at,connected_at,oauth_client_id) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET account_sub=excluded.account_sub,account_email=excluded.account_email,sealed_refresh_token=excluded.sealed_refresh_token,
		sealed_access_token=excluded.sealed_access_token,access_expires_at=excluded.access_expires_at,connected_at=excluded.connected_at,oauth_client_id=excluded.oauth_client_id`,
		t.UserID, t.AccountSub, t.AccountEmail, t.SealedRefresh, t.SealedAccess, t.AccessExpires, t.ConnectedAt, t.ClientID)
}

// googleAccess returns a live access token for a personal grant, refreshing and re-sealing it
// when needed. Nothing delivers with these grants since 0.21; the sealing and race tests read
// stored ones through it.
func (s *Server) googleAccess(ctx context.Context, userID string) (string, error) {
	t, err := s.db.Read().GoogleTokenFor(ctx, userID)
	if err != nil {
		return "", err
	}
	now := s.nowMs()
	sl, g := s.sealer(), s.google() // each read once: an owner can replace or remove them
	if !grantBound(t.ClientID, g) {
		return "", calendar.ErrGoogleRevoked // issued by another OAuth client: reconnect
	}
	if t.SealedAccess != nil && t.AccessExpires != nil && *t.AccessExpires-60_000 > now {
		if a, err := s.openToken(ctx, sl, *t.SealedAccess); err == nil {
			return a, nil
		}
	}
	refresh, err := s.openToken(ctx, sl, t.SealedRefresh)
	if err != nil {
		return "", err
	}
	if g == nil {
		return "", errGoogleNotConfigured
	}
	tok, err := g.Refresh(ctx, refresh)
	if err != nil {
		return "", err
	}
	exp := now + tok.ExpiresIn*1000
	err = s.sealedWrite(ctx, func(sl *calendar.Sealer, q *store.Queries) error {
		return q.Exec(ctx, `UPDATE google_calendar_tokens SET sealed_access_token=?,access_expires_at=? WHERE user_id=?`, sl.Seal(tok.AccessToken), exp, userID)
	})
	return tok.AccessToken, err
}
