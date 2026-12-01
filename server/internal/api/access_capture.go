package api

import (
	"context"
	"encoding/json"
	"errors"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// Capture: every account needs a sign-in email, and an account made before that was
// required (the bootstrap owner above all) has none. When such a person makes a signed-in
// request that came through Cloudflare Access, the verified assertion already names the
// address their one-time code went to, so the dashboard keeps it.
//
// The email comes only from an assertion withAccess verified (signature, issuer, audience
// of the site application, expiry). A header, a token nobody verified, a service token and
// an agent's call never reach this code with an email. Capture only fills an empty field:
// it never changes an email someone has, and never takes one another person or an open
// invite holds.

// accessEmailKey carries the verified Access email from withAccess to withAuth.
type accessEmailKey struct{}

// Audit actions, both on the user.
const (
	auditAccessEmailCaptured = "access_email.captured"
	auditAccessEmailConflict = "access_email.conflict"
)

// captureAccessEmail stores email for u when u has none. It is called on signed-in browser
// requests only. Failures are logged and never fail the request.
func (s *Server) captureAccessEmail(ctx context.Context, u *store.User, email string) {
	if u == nil || !u.Active || u.AccessEmail != nil || email == "" {
		return
	}
	// One attempt per person and address per process: a conflict would otherwise open a
	// write transaction on every request they make.
	key := u.ID + "\x00" + email
	if _, seen := s.captureSeen.LoadOrStore(key, struct{}{}); seen {
		return
	}
	captured := false
	ctx = context.WithoutCancel(ctx)
	err := s.db.Write(ctx, func(q *store.Queries) error {
		me, err := q.UserByID(ctx, u.ID)
		if err != nil {
			return err
		}
		if !me.Active || me.AccessEmail != nil {
			return nil
		}
		now := s.nowMs()
		entry := func(action string, after map[string]any) error {
			raw, err := json.Marshal(after)
			if err != nil {
				return err
			}
			text := string(raw)
			return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), ActorUserID: &me.ID, Action: action, EntityType: "user", EntityID: &me.ID, AfterJSON: &text, CreatedAt: store.Ms(now)})
		}
		kind, name, err := q.AccessEmailHolder(ctx, email, me.DiscordID)
		switch {
		case err == nil:
			// Someone else, or an open invite, has this address. Nothing is overwritten;
			// leadership sees it on the Officers page and settles it by hand.
			reported, err := q.AccessEmailConflictReported(ctx, me.ID, email)
			if err != nil || reported {
				return err
			}
			return entry(auditAccessEmailConflict, map[string]any{"accessEmail": email, "heldBy": kind, "heldByName": name, "source": "cloudflare_access"})
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
		if err := q.UpdateUser(ctx, me.ID, store.UserPatch{AccessEmail: store.Opt[string]{Set: true, V: email}}, now); err != nil {
			return err
		}
		captured = true
		// The users trigger (migration 0040) moves the sync's roster generation with this write.
		return entry(auditAccessEmailCaptured, map[string]any{"accessEmail": email, "source": "cloudflare_access"})
	})
	if err != nil {
		s.captureSeen.Delete(key)
		s.log.Warn("sign-in email capture failed", "user", u.ID, "error", err)
		return
	}
	if captured {
		u.AccessEmail = &email
		s.kickAccessSync()
	}
}
