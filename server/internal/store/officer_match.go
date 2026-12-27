package store

import (
	"context"
	"encoding/json"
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
// When they name nobody, the officer is the member somebody linked them to (officer_links.go). A
// link never outvotes an address: when the two disagree the officer is no member either.
//
// This says who somebody is, in lists, history and figures. It has no say over accounts: what
// Remove and Delete turn off goes by the addresses on the member's own record.

// OfficerMatch is what the rule says of one account.
type OfficerMatch struct {
	MemberID string // "" when no member, or more than one
	Conflict bool   // the addresses name different members, or another one than the link
}

// None: neither an address nor a link makes the account a member's.
func (m OfficerMatch) None() bool { return m.MemberID == "" && !m.Conflict }

// asciiLower is SQLite's lower(), which leaves other letters than A to Z alone.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}, s)
}

// MatchKeyEmail writes an address as the member_email and officer_address views do.
func MatchKeyEmail(e string) string { return asciiLower(strings.Trim(e, "\t\n\r ")) }

// OfficerEmails are an account's addresses as the views write them, the school email first.
func OfficerEmails(u User) []string {
	out := []string{}
	for _, e := range []*string{u.SchoolEmail, u.PersonalEmail, u.Email} {
		if e == nil {
			continue
		}
		if v := MatchKeyEmail(*e); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// MemberOf is the member_email view as a function: whose record has an address (MemberIDsByEmail),
// or else for whom it is confirmed (ConfirmedMembers).
func MemberOf(onRecord, confirmed map[string]string) func(email string) string {
	return func(e string) string {
		if id, ok := onRecord[e]; ok {
			return id
		}
		return confirmed[e]
	}
}

// MatchOfficer applies the rule. member says whose an address is, or "" (MemberOf); link is the
// account's own of LinkClaims.
func MatchOfficer(u User, member func(email string) string, link LinkClaim) OfficerMatch {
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
	switch {
	case m.MemberID == "" && link.Active:
		m.MemberID = link.MemberID
	case m.MemberID != "" && link.MemberID != "" && link.MemberID != m.MemberID:
		return OfficerMatch{Conflict: true}
	}
	return m
}

// ConfirmedMembers maps those of these addresses that an officer confirmed to their member, while
// the member is one. An address on a member's own record beats it (see member_email).
func (q *Queries) ConfirmedMembers(ctx context.Context, emails []string) (map[string]string, error) {
	return q.textMap(ctx, `SELECT email, person_id FROM member_emails WHERE email IN (SELECT value FROM json_each(?)) AND person_id IN (SELECT person_id FROM members_mirror)`, emails)
}

// MembersWithEmails are the members with one of these addresses (OfficerEmails) in any field of their
// record, also an address that several records have, which the member_email view gives to one or none.
func (q *Queries) MembersWithEmails(ctx context.Context, emails []string) (map[string]bool, error) {
	raw, err := json.Marshal(emails)
	if err != nil {
		return nil, err
	}
	// The list is read once per field, not once per member.
	const listed = ` IN (SELECT value FROM json_each(?1))`
	return q.textSet(ctx, `SELECT person_id FROM members_mirror WHERE `+memberUWKey+listed+` OR `+memberCSKey+listed+` OR `+memberPersonalKey+listed, string(raw))
}

// MarkedMembersWithEmail are the members marked as former officers with this address in any field.
func (q *Queries) MarkedMembersWithEmail(ctx context.Context, email string) ([]string, error) {
	return q.texts(ctx, `SELECT person_id FROM members_mirror WHERE has_been_officer=1 AND ?1 IN (`+memberUWKey+`,`+memberCSKey+`,`+memberPersonalKey+`)`, email)
}

// RemovedClaims maps addresses to the people who are no members now and had them confirmed.
func (q *Queries) RemovedClaims(ctx context.Context) (map[string]string, error) {
	return q.textPairs(ctx, `SELECT email, person_id FROM member_emails WHERE person_id NOT IN (SELECT person_id FROM members_mirror)`)
}
