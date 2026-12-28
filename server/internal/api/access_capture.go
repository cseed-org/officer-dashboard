package api

import (
	"context"
	"encoding/json"
	"errors"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// Capture: every account needs a sign-in email, and an account made before that was
// required (the bootstrap owner above all) may have none. A verified Cloudflare Access
// assertion proves which mailbox the person holds. It never carries authority to choose or
// change which address lets them through Cloudflare: that is an administrator's choice
// (the school email, or "Use personal email for sign-in"). So capture only ever fills an
// account that has no sign-in address at all (enrolment), decided inside the write
// transaction on the row as it is then:
//
//   - the account has a sign-in address: nothing changes. An address that is not it is
//     recorded as a conflict, which people with Approve sign-in changes see on the Officers page;
//   - no sign-in address and no school email: the address becomes the school email, or,
//     when it is the personal email on record, that is used for sign-in;
//   - no sign-in address, and the address is the school email (one the migration could
//     not use because someone else had it then): it is used, once it is free;
//   - no sign-in address, and the address is the personal email: that is used;
//   - anything else, or an address another account or an open invite holds: a conflict.
//
// The email comes only from an assertion withAccess verified (signature, issuer, audience
// of the site application, expiry). A header, a token nobody verified, a service token and
// an agent's call never reach this code with an email. Capture never replaces a school or
// personal email someone has.

// accessEmailKey carries the verified Access email from withAccess to withAuth.
type accessEmailKey struct{}

// accessASCIIEmailKey carries the same email when it was ASCII as it came: what joining a group
// goes by, where the email decides who someone is.
type accessASCIIEmailKey struct{}

// Audit actions, both on the user.
const (
	auditAccessEmailCaptured = "access_email.captured"
	auditAccessEmailConflict = "access_email.conflict"
)

// captureAccessEmail applies the rules above for u. It is called on signed-in browser
// requests only. Failures are logged and never fail the request.
func (s *Server) captureAccessEmail(ctx context.Context, u *store.User, email string) {
	if u == nil || !u.Active || email == "" || (u.AccessEmail != nil && *u.AccessEmail == email) {
		return
	}
	// One attempt per person and address until the roster changes, which may free the address:
	// a conflict would otherwise open a write transaction on every request they make.
	key := u.ID + "\x00" + email
	ctx = context.WithoutCancel(ctx)
	gen, err := s.db.Read().AccessSyncGeneration(ctx)
	if err != nil {
		s.log.Warn("sign-in email capture failed", "user", u.ID, "error", err)
		return
	}
	if tried, _ := s.captureSeen.Swap(key, gen); tried == gen {
		return
	}
	captured := false
	err = s.db.Write(ctx, func(q *store.Queries) error {
		// Everything below is decided on the row as it is inside this transaction, never on
		// the session's copy.
		me, err := q.UserByID(ctx, u.ID)
		if err != nil {
			return err
		}
		if !me.Active || (me.AccessEmail != nil && *me.AccessEmail == email) {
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
		report := func() error {
			reported, err := q.AccessEmailConflictReported(ctx, me.ID, email)
			if err != nil || reported {
				return err
			}
			after := map[string]any{"accessEmail": email, "source": "cloudflare_access", "heldBy": "", "heldByName": "", "signInEmail": me.AccessEmail}
			if kind, name, err := q.AccessEmailHolder(ctx, email, me.DiscordID); err == nil {
				after["heldBy"], after["heldByName"] = kind, name
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			return entry(auditAccessEmailConflict, after)
		}
		// Enrolled already: a verified mailbox never changes the administrator's choice.
		if me.AccessEmail != nil {
			return report()
		}
		var patch store.UserPatch
		next := userEmails(me)
		after := map[string]any{"accessEmail": email, "source": "cloudflare_access"}
		isPersonal := me.PersonalEmail != nil && *me.PersonalEmail == email
		switch {
		case me.AccessUsePersonal:
			// Personal sign-in chosen, yet no address: leave it to an administrator.
			return report()
		case isPersonal:
			patch.AccessUsePersonal = store.Opt[bool]{Set: true, V: true}
			next.UsePersonal = true
			after["usePersonalEmail"] = true
		case me.SchoolEmail == nil:
			patch.SchoolEmail = store.Opt[string]{Set: true, V: email}
			next.School = &email
			after["schoolEmail"] = email
		case *me.SchoolEmail == email:
			// Setting the same school email recomputes the sign-in email from it.
			patch.SchoolEmail = store.Opt[string]{Set: true, V: email}
		default:
			return report()
		}
		if eff := next.effective(); eff == nil || *eff != email {
			return report()
		}
		if _, _, err := q.AccessEmailHolder(ctx, email, me.DiscordID); err == nil {
			// Someone else, or an open invite, has this address. Nothing is overwritten;
			// people with Approve sign-in changes see it on the Officers page, and
			// someone with Edit officers settles it by hand.
			return report()
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		patch.Enrol = true // the verified mailbox is the proof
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
