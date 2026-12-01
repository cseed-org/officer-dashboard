package api

import (
	"context"
	"errors"
	"strings"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// The sign-in email is where Cloudflare Access sends a person's one-time code each time
// they sign in. Nobody types it as such: it is the person's school email, unless an admin
// has ticked "Use personal email for sign-in" for them, in which case it is their personal
// email. The store keeps the result in access_email (store/access_email.go) and the Access
// sync reads it there.
//
// A school email is required wherever a person or an invite is created, and it can be
// changed but never emptied while the person is active or the invite is open. The personal
// email is optional, and cannot be emptied while the flag is on. The flag is set only by
// someone who may change that person's sign-in email (canSetAccessEmail). Nobody but an
// owner changes their own sign-in address (userEmailPatch). In their own profile a person
// cannot change the email that decides it (officers.go).
//
// For one release, writes still accept accessEmail as another name for schoolEmail.

const (
	schoolEmailRequiredMsg = "Required: they will receive a one-time code at their school email each time they sign in"
	schoolEmailKeepMsg     = "A school email can be changed but not removed: it is where their one-time code goes"
	personalEmailKeepMsg   = "Their personal email is their sign-in email. Untick \"Use personal email for sign-in\" before removing it"
	usePersonalNeedsMsg    = "Add a personal email before using it for sign-in"
	ownSignInEmailMsg      = "This is your sign-in email. Ask an admin to change it."
)

func fieldIssue(key, msg string) error {
	issues := &validate.Issues{}
	issues.Add(key, msg)
	return validationError(issues)
}

// emailChange is what a request asks to change about a person's emails.
type emailChange struct {
	School      validate.Field[string]
	Personal    validate.Field[string]
	UsePersonal validate.Field[bool]
	// schoolKey is the body field the school email came in: schoolEmail, or the older
	// accessEmail. Errors about it are reported on that field.
	schoolKey string
}

func emailField(r *validate.Reader, key string) validate.Field[string] {
	f := r.Str(key, validate.S{Null: true, Trim: true, Format: "email", Max: 254})
	if f.Has() {
		f.V = strings.ToLower(f.V)
	}
	// An empty string means none, like null.
	if f.Set && !f.Null && f.V == "" {
		f.Null = true
	}
	return f
}

// emailChangeFields reads schoolEmail (or its alias accessEmail), personalEmail and
// usePersonalEmail. Each handler decides what leaving one out means.
func emailChangeFields(r *validate.Reader) emailChange {
	ch := emailChange{schoolKey: "schoolEmail"}
	if !r.Has("schoolEmail") && r.Has("accessEmail") {
		ch.schoolKey = "accessEmail"
	}
	ch.School = emailField(r, ch.schoolKey)
	ch.Personal = emailField(r, "personalEmail")
	ch.UsePersonal = r.BoolField("usePersonalEmail")
	return ch
}

// signInEmails are the three inputs of a sign-in email.
type signInEmails struct {
	School      *string
	Personal    *string
	UsePersonal bool
}

func (e signInEmails) effective() *string {
	return store.AccessEmailOf(e.School, e.Personal, e.UsePersonal)
}

func userEmails(u *store.User) signInEmails {
	return signInEmails{School: u.SchoolEmail, Personal: u.PersonalEmail, UsePersonal: u.AccessUsePersonal}
}

func inviteEmails(i *store.Invite) signInEmails {
	return signInEmails{School: i.SchoolEmail, Personal: i.PersonalEmail, UsePersonal: i.AccessUsePersonal}
}

func emailPtr(f validate.Field[string]) *string {
	if !f.Has() || f.V == "" {
		return nil
	}
	v := f.V
	return &v
}

// apply returns before with the change applied, and whether anything differs.
func (ch emailChange) apply(before signInEmails) (after signInEmails, changed bool) {
	after = before
	if ch.School.Set {
		after.School = emailPtr(ch.School)
	}
	if ch.Personal.Set {
		after.Personal = emailPtr(ch.Personal)
	}
	if ch.UsePersonal.Has() {
		after.UsePersonal = ch.UsePersonal.V
	}
	changed = !sameEmail(after.School, before.School) || !sameEmail(after.Personal, before.Personal) || after.UsePersonal != before.UsePersonal
	return after, changed
}

// check applies the rules that hold for every person and invite. mustHaveSchool: the
// person is (or is becoming) active, or the invite is open.
func (ch emailChange) check(before, after signInEmails, mustHaveSchool bool) error {
	if mustHaveSchool && after.School == nil && (ch.School.Set || before.School != nil) {
		if before.School == nil {
			return fieldIssue(ch.schoolKey, schoolEmailRequiredMsg)
		}
		return fieldIssue(ch.schoolKey, schoolEmailKeepMsg)
	}
	if after.UsePersonal && after.Personal == nil {
		if before.UsePersonal && before.Personal != nil {
			return fieldIssue("personalEmail", personalEmailKeepMsg)
		}
		return fieldIssue("usePersonalEmail", usePersonalNeedsMsg)
	}
	return nil
}

// userEmailPatch checks a change to a person's emails and returns it as a patch for
// UpdateUser, which recomputes the sign-in email. mustHaveSchool is whether the person is
// active after this request. It reloads the caller inside the write, like the other admin
// checks.
//
// An administrator's write enrols: for an account whose school email is on record but
// unconfirmed (no sign-in address yet), naming its emails again, unchanged, confirms it.
//
// Nobody changes their own sign-in address, with one exception: an owner, because an install
// may have a single owner and no other admin. With Cloudflare Access verification on, an
// owner's own new address must be the one this request was verified for (proof of the
// mailbox).
func (c *Ctx) userEmailPatch(ctx context.Context, q *store.Queries, target *store.User, ch emailChange, mustHaveSchool bool) (store.UserPatch, bool, error) {
	var patch store.UserPatch
	before := userEmails(target)
	after, changed := ch.apply(before)
	named := ch.School.Set || ch.Personal.Set || ch.UsePersonal.Has()
	confirm := named && target.AccessEmail == nil && after.effective() != nil
	if !changed && !confirm {
		return patch, false, nil
	}
	if err := ch.check(before, after, mustHaveSchool); err != nil {
		return patch, false, err
	}
	if err := c.canSetAccessEmail(q, target); err != nil {
		return patch, false, err
	}
	eff := after.effective()
	moves := !sameEmail(eff, target.AccessEmail)
	if moves && target.ID == c.User.ID {
		if !target.IsOwner {
			return patch, false, forbidden("You cannot change your own sign-in email. Ask another admin.")
		}
		if c.S.cfg.Access != nil {
			proof, _ := c.R.Context().Value(accessEmailKey{}).(string)
			if eff == nil || proof == "" || *eff != proof {
				return patch, false, forbidden("Cloudflare sign-in checks are on, so you can change your own sign-in email only to the address you are signed in with. Sign in through Cloudflare with the new address, then save again.")
			}
		}
	}
	if moves {
		if err := checkAccessEmailFree(ctx, q, eff, target.DiscordID); err != nil {
			return patch, false, err
		}
	}
	patch.SchoolEmail = store.Opt[string]{Set: true, Null: after.School == nil, V: deref(after.School)}
	patch.PersonalEmail = store.Opt[string]{Set: true, Null: after.Personal == nil, V: deref(after.Personal)}
	patch.AccessUsePersonal = store.Opt[bool]{Set: true, V: after.UsePersonal}
	patch.Enrol = true
	return patch, true, nil
}

// signInUses names which of a person's two emails is their sign-in email: "school",
// "personal", or "" when they have none.
func signInUses(e signInEmails) string {
	switch {
	case e.effective() == nil:
		return ""
	case e.UsePersonal:
		return "personal"
	default:
		return "school"
	}
}

// checkAccessEmailFree refuses a sign-in email another account or pending invite already
// uses. discordID is the person being saved, whose own account or invite never clashes.
// Naming the holder tells the caller nothing new: admins may see every account and invite,
// and a person saving their own profile is told only that the address is taken.
func checkAccessEmailFree(ctx context.Context, q *store.Queries, email *string, discordID string) error {
	if email == nil {
		return nil
	}
	kind, name, err := q.AccessEmailHolder(ctx, *email, discordID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if kind == "invite" {
		return conflict("That email is the sign-in email on the pending invite for " + name + ". Use a different email, or change or revoke that invite first.")
	}
	return conflict("That email is already the sign-in email of " + name + ". Each person needs their own.")
}

// canSetAccessEmail applies who may change whose sign-in email (their school email, their
// personal email, or which of the two is used): directors for officers, leadership for
// directors and leadership, and only an owner for an owner. It reloads the caller inside
// the write, like the other admin checks.
func (c *Ctx) canSetAccessEmail(q *store.Queries, target *store.User) error {
	if target.IsOwner {
		_, err := c.ownerIn(q)
		return err
	}
	if auth.HasRole(target.Role, auth.RoleDirector) {
		_, err := c.requireLeadershipIn(q)
		return err
	}
	return nil
}

func sameEmail(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
