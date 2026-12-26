package store

import (
	"context"
	"slices"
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

// EmailsOfOthers says which of these addresses (folded, without spaces around them) are also on the
// record of another member than this one, so removing a duplicate record never touches what still
// belongs to the person's other record.
func (q *Queries) EmailsOfOthers(ctx context.Context, personID string, emails []string) (map[string]bool, error) {
	// Go cuts more off the ends than the space that SQLite's trim() does: the rest of it in ASCII is
	// named here, and an address with anything beyond ASCII is compared below in any case.
	key := func(field string) string {
		return `lower(trim(coalesce(` + field + `,''), char(9,10,11,12,13,32)))`
	}
	asked := func(k string) string {
		return k + ` IN (SELECT value FROM json_each(?2)) OR length(` + k + `) <> octet_length(` + k + `)`
	}
	// The LIMIT keeps SQLite from working the addresses out again at each place that uses them.
	found, err := q.texts(ctx, `WITH other AS MATERIALIZED (
	 SELECT uw, cs, personal FROM (SELECT `+key(`uw_email`)+` AS uw, `+key(`json_extract(record_json,'$.cs_email')`)+` AS cs, `+key(`json_extract(record_json,'$.personal_email')`)+` AS personal
	  FROM members_mirror WHERE person_id<>?1 LIMIT -1) WHERE `+asked("uw")+` OR `+asked("cs")+` OR `+asked("personal")+`)
	SELECT uw FROM other UNION ALL SELECT cs FROM other UNION ALL SELECT personal FROM other`, personID, jsonList(emails))
	out := map[string]bool{}
	for _, e := range found {
		if e = Fold(strings.TrimSpace(e)); e != "" && slices.Contains(emails, e) {
			out[e] = true
		}
	}
	return out, err
}
