package api

import (
	"context"
	"encoding/json"
	"errors"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// Capture: every account needs a sign-in email, and an account made before that was
// required (the bootstrap owner above all) has none. When a person makes a signed-in request
// that came through Cloudflare Access, the verified assertion names the address their
// one-time code went to, and the dashboard compares it with what it has:
//
//   - no school email: the address becomes their school email, and so their sign-in email;
//   - it is their sign-in email already: nothing to do;
//   - it is their personal email: "Use personal email for sign-in" is turned on;
//   - it is their school email (while the personal one is in use): nothing to do;
//   - anything else: a conflict entry in the audit log, and nothing changes.
//
// The email comes only from an assertion withAccess verified (signature, issuer, audience
// of the site application, expiry). A header, a token nobody verified, a service token and
// an agent's call never reach this code with an email. Capture never replaces a school or
// personal email someone has, and never takes an address another person or an open invite
// holds.

// accessEmailKey carries the verified Access email from withAccess to withAuth.
type accessEmailKey struct{}

// Audit actions, both on the user.
const (
	auditAccessEmailCaptured = "access_email.captured"
	auditAccessEmailConflict = "access_email.conflict"
)

// captureAccessEmail applies the mapping above for u. It is called on signed-in browser
// requests only. Failures are logged and never fail the request.
func (s *Server) captureAccessEmail(ctx context.Context, u *store.User, email string) {
	if u == nil || !u.Active || email == "" || (u.AccessEmail != nil && *u.AccessEmail == email) {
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
		if !me.Active {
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
		report := func(after map[string]any) error {
			reported, err := q.AccessEmailConflictReported(ctx, me.ID, email)
			if err != nil || reported {
				return err
			}
			after["accessEmail"], after["source"] = email, "cloudflare_access"
			return entry(auditAccessEmailConflict, after)
		}
		var patch store.UserPatch
		after := map[string]any{"accessEmail": email, "source": "cloudflare_access"}
		switch {
		case me.SchoolEmail == nil:
			patch.SchoolEmail = store.Opt[string]{Set: true, V: email}
			after["schoolEmail"] = email
		case me.AccessEmail != nil && *me.AccessEmail == email:
			return nil
		case me.PersonalEmail != nil && *me.PersonalEmail == email:
			patch.AccessUsePersonal = store.Opt[bool]{Set: true, V: true}
			after["usePersonalEmail"] = true
		case *me.SchoolEmail == email && me.AccessEmail != nil:
			return nil
		case *me.SchoolEmail == email:
			// Their school email could not become their sign-in email (someone else has
			// it): the conflict below is already on record from the migration or is new.
			fallthrough
		default:
			// Neither of their emails, or one that is taken. Leadership sees it on the
			// Officers page while the person has no sign-in email.
			held := map[string]any{"heldBy": "", "heldByName": ""}
			if kind, name, err := q.AccessEmailHolder(ctx, email, me.DiscordID); err == nil {
				held = map[string]any{"heldBy": kind, "heldByName": name}
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			return report(held)
		}
		// The address would become their sign-in email, unless they already use the other one.
		next := userEmails(me)
		if patch.SchoolEmail.Set {
			next.School = &email
		} else {
			next.UsePersonal = true
		}
		if eff := next.effective(); eff != nil && !sameEmail(eff, me.AccessEmail) {
			kind, name, err := q.AccessEmailHolder(ctx, *eff, me.DiscordID)
			switch {
			case err == nil:
				// Someone else, or an open invite, has this address. Nothing is overwritten;
				// leadership sees it on the Officers page and settles it by hand.
				return report(map[string]any{"heldBy": kind, "heldByName": name})
			case !errors.Is(err, store.ErrNotFound):
				return err
			}
		}
		if err := q.UpdateUser(ctx, me.ID, patch, now); err != nil {
			return err
		}
		captured = true
		// The users trigger (migration 0040) moves the sync's roster generation with this write.
		return entry(auditAccessEmailCaptured, after)
	})
	if err != nil {
		s.captureSeen.Delete(key)
		s.log.Warn("sign-in email capture failed", "user", u.ID, "error", err)
		return
	}
	if captured {
		if fresh, err := s.db.Read().UserByID(ctx, u.ID); err == nil {
			u.SchoolEmail, u.PersonalEmail, u.AccessUsePersonal, u.AccessEmail = fresh.SchoolEmail, fresh.PersonalEmail, fresh.AccessUsePersonal, fresh.AccessEmail
		}
		s.kickAccessSync()
	}
}
