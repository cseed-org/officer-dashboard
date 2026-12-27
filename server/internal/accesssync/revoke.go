package accesssync

import (
	"context"
	"net/http"

	"officerdashboard/internal/store"
)

// revokes sends the queued session revokes. A revoke is queued only once the dashboard's
// own group no longer holds the email, so a revoked person can't ask for a new PIN.
func (s *Service) revokes(ctx context.Context, wanted map[string]Person) {
	list, err := s.DB.Read().AccessRevocations(ctx)
	if err != nil {
		return
	}
	for _, r := range list {
		now := s.now()
		if r.NextAttemptAt > now.UnixMilli() || ctx.Err() != nil {
			continue
		}
		ref := r.Group
		if p, back := wanted[r.Email]; back {
			if g := p.group(); g != nil {
				ref = g
			}
			// Turned back on before the revoke went out: their access is wanted again.
			_ = s.DB.Write(ctx, func(w *store.Queries) error {
				if err := w.DeleteAccessRevocation(ctx, r.Email); err != nil {
					return err
				}
				return s.auditEmail(ctx, w, "access.revoke_cancelled", r.Email, ref, map[string]any{}, now.UnixMilli())
			})
			continue
		}
		if st, err := s.DB.Read().AccessSyncState(ctx); err != nil || pausedCheck(st) {
			return
		}
		result, err := s.Client.RevokeUser(ctx, r.Email)
		if serr := s.step("revoke"); serr != nil {
			return
		}
		status := statusOf(err)
		switch {
		case err == nil:
			_ = s.DB.Write(ctx, func(w *store.Queries) error {
				if err := w.DeleteAccessRevocation(ctx, r.Email); err != nil {
					return err
				}
				return s.auditEmail(ctx, w, "access.revoked", r.Email, ref, map[string]any{"result": result}, now.UnixMilli())
			})
		case status == http.StatusForbidden:
			// Expected: the sync token has Access: Groups Edit only, so it may not end sessions.
			// Skip it, audit it, log it at info; never ask for more, and raise no notice or alert
			// (the group write already took the person out, which is what decides access).
			_ = s.DB.Write(ctx, func(w *store.Queries) error {
				if err := w.DeleteAccessRevocation(ctx, r.Email); err != nil {
					return err
				}
				return s.auditEmail(ctx, w, "access.revoke_skipped", r.Email, ref, map[string]any{"reason": "The sync token can't end sessions (HTTP 403 on revoke_user)"}, now.UnixMilli())
			})
			s.Log.Info("access sync: revoke_user refused (HTTP 403), as expected for a Groups Edit token; the session ends when it expires")
		default:
			attempts := r.Attempts + 1
			permanent := status >= 400 && status < 500 && status != http.StatusTooManyRequests && status != http.StatusUnauthorized
			if permanent && attempts >= 5 {
				_ = s.DB.Write(ctx, func(w *store.Queries) error {
					if err := w.DeleteAccessRevocation(ctx, r.Email); err != nil {
						return err
					}
					return s.auditEmail(ctx, w, "access.revoke_failed", r.Email, ref, map[string]any{"error": err.Error(), "attempts": attempts}, now.UnixMilli())
				})
				s.alert(ctx, "access-revoke-failed", "Cloudflare kept refusing to end a removed officer's session. They are out of the group; the audit log has the error.")
				continue
			}
			wait := backoffFor(attempts)
			if ra := retryAfter(err); ra > wait {
				wait = ra
			}
			_ = s.DB.Write(ctx, func(w *store.Queries) error {
				return w.AccessRevocationFailed(ctx, r.Email, now.Add(wait).UnixMilli(), err.Error())
			})
		}
	}
}
