package store

import (
	"context"
	"slices"
	"strings"
)

// Which member an officer is. The rule is here and, for SQL, in the officer_member view
// (migration 0066); TestOfficerMatchIsOneRule holds the two together.
//
// Every address of the account is looked up in member_email: the one member whose record has it, or
// else the one an officer confirmed it for. When the addresses name one member, the officer is that
// member. When they name different ones, nobody guesses: the officer is no member until somebody
// corrects an address.
//
// This says who somebody is, in lists, history and figures. It has no say over accounts: what
// Remove and Delete turn off goes by the addresses on the member's own record.

// OfficerMatch is what the rule says of one account.
type OfficerMatch struct {
	MemberID string // "" when no member, or more than one
	Conflict bool   // the addresses name different members
}

// None: none of the account's addresses is a member's.
func (m OfficerMatch) None() bool { return m.MemberID == "" && !m.Conflict }

// OfficerEmails are an account's addresses, folded, the school email first.
func OfficerEmails(u User) []string {
	out := []string{}
	for _, e := range []*string{u.SchoolEmail, u.PersonalEmail, u.Email} {
		if e == nil {
			continue
		}
		if v := Fold(strings.TrimSpace(*e)); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// MatchOfficer applies the rule. member is the member_email view: whose a folded address is, or "".
func MatchOfficer(u User, member func(email string) string) OfficerMatch {
	var m OfficerMatch
	for _, e := range OfficerEmails(u) {
		switch id := member(e); {
		case id == "" || id == m.MemberID:
		case m.MemberID != "":
			return OfficerMatch{Conflict: true}
		default:
			m.MemberID = id
		}
	}
	return m
}

// ConfirmedMembers maps those of these addresses that an officer confirmed to their member, while
// the member is one. An address on a member's own record beats it (see member_email).
func (q *Queries) ConfirmedMembers(ctx context.Context, emails []string) (map[string]string, error) {
	return q.textMap(ctx, `SELECT email, person_id FROM member_emails WHERE email IN (SELECT value FROM json_each(?)) AND person_id IN (SELECT person_id FROM members_mirror)`, emails)
}
