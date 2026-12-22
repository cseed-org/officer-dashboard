package store

import (
	"context"
	"fmt"
)

// The sign-in email (users.access_email, invites.access_email) is derived: the school email,
// or the personal email while access_use_personal is on. The column is the stored result the
// Access sync reads. It may also be NULL while the inputs say otherwise: an account whose
// school email the person typed themself (migration 0046 does not enrol those) has no
// sign-in address until an administrator confirms it or a verified Cloudflare sign-in proves
// the mailbox. Such an account is filled only by a write that enrols (enrol below). recomputeAccessEmail is the only code that writes it; every write of
// one of the three inputs calls it in the same transaction (InsertUser, UpdateUser,
// InsertInvite, ReissueInvite, SetInviteEmails). TestOnlyOneFunctionWritesAccessEmail holds
// the rest of the server to that.

// AccessEmailOf is the rule itself, for code that needs the result before it is stored.
func AccessEmailOf(school, personal *string, usePersonal bool) *string {
	if usePersonal {
		return personal
	}
	return school
}

// recomputeAccessEmail stores the derived sign-in email of one users or invites row. A row
// with no sign-in address is filled only when enrol is true: an administrator's write, an
// invite, or a verified capture, never a person's own profile save. The unique index and the
// clash triggers of migration 0039 still apply to the result.
func (q *Queries) recomputeAccessEmail(ctx context.Context, table, id string, enrol bool) error {
	if table != "users" && table != "invites" {
		return fmt.Errorf("recomputeAccessEmail: unknown table %q", table)
	}
	_, err := q.q.ExecContext(ctx, `UPDATE `+table+` SET access_email = CASE WHEN access_use_personal = 1 THEN personal_email ELSE school_email END
 WHERE id = ? AND (access_email IS NOT NULL OR ?) AND access_email IS NOT (CASE WHEN access_use_personal = 1 THEN personal_email ELSE school_email END)`, id, enrol)
	return err
}

// UserByAccessEmail is the account with this sign-in email (ErrNotFound for none).
func (q *Queries) UserByAccessEmail(ctx context.Context, email string) (*User, error) {
	u, err := scanUser(q.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE access_email = ?`, email))
	return u, notFound(err)
}

// InviteEmails are the three inputs of an invite's sign-in email.
type InviteEmails struct {
	SchoolEmail   *string
	PersonalEmail *string
	UsePersonal   bool
}

// SetInviteEmails changes the emails of an invite nobody has accepted yet.
func (q *Queries) SetInviteEmails(ctx context.Context, id string, e InviteEmails) error {
	res, err := q.q.ExecContext(ctx, `UPDATE invites SET school_email=?, personal_email=?, access_use_personal=? WHERE id=? AND accepted_at IS NULL`, e.SchoolEmail, e.PersonalEmail, e.UsePersonal, id)
	if err := oneRow(res, err); err != nil {
		return err
	}
	return q.recomputeAccessEmail(ctx, "invites", id, true)
}
