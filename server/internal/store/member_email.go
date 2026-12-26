package store

import (
	"context"
	"strings"
)

// An address as the member_email view writes it, by where a member's record has it.
const (
	memberUWKey       = `lower(trim(uw_email, char(9,10,13,32)))`
	memberCSKey       = `lower(trim(json_extract(record_json, '$.cs_email'), char(9,10,13,32)))`
	memberPersonalKey = `lower(trim(json_extract(record_json, '$.personal_email'), char(9,10,13,32)))`
)

// currentMemberEmails says which of these addresses, folded and without spaces around them, are one
// current member's. onRecord is MemberIDsByEmail.
func (q *Queries) currentMemberEmails(ctx context.Context, emails []string, onRecord map[string]string) (map[string]bool, error) {
	// SQLite folds only ASCII. An address with other letters can be the same as one of these only after
	// folding, so all of those are looked at.
	confirmed, err := q.texts(ctx, `SELECT email FROM member_emails WHERE (email IN (SELECT value FROM json_each(?)) OR length(email) <> octet_length(email))
		AND person_id IN (SELECT person_id FROM members_mirror)`, jsonList(emails))
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(emails))
	for _, e := range confirmed {
		out[Fold(e)] = true
	}
	for e := range onRecord {
		if strings.ContainsFunc(e, func(r rune) bool { return r > 127 }) {
			out[Fold(e)] = true
		}
	}
	for _, e := range emails {
		if _, ok := onRecord[e]; ok {
			out[e] = true
		}
	}
	return out, nil
}
