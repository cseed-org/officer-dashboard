package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What deciding whose a guest is reads about the members (AttachGuests, MergeAttendees).

// plainMatchKey is MatchKey for ASCII text, which most names are; ok is false for any other.
func plainMatchKey(s string) (key string, ok bool) {
	b := make([]byte, 0, 64)
	space := false
	for i := range len(s) {
		c := s[i]
		switch {
		case c >= utf8.RuneSelf:
			return "", false
		case c == '\'' || c == '`':
			continue
		case 'A' <= c && c <= 'Z':
			c += 'a' - 'A'
		case (c < 'a' || c > 'z') && (c < '0' || c > '9'):
			space = len(b) > 0
			continue
		}
		if space {
			b = append(b, ' ')
			space = false
		}
		b = append(b, c)
	}
	return string(b), true
}

// MemberMatchesOf is MemberMatches for these emails and perhaps a few more. It has the rule of the
// member_email view, which can't be asked for some emails without working out all of them. SQLite
// folds only ASCII, so other addresses are always read. GLOB stops at a NUL, so for an
// email with one, which only a malformed one has, it is all of MemberMatches.
func (q *Queries) MemberMatchesOf(ctx context.Context, emails []string) (map[string]MemberMatch, error) {
	wanted := make([]string, 0, len(emails))
	for _, e := range emails {
		if strings.Contains(e, "\x00") {
			return q.MemberMatches(ctx)
		}
		wanted = append(wanted, Fold(e))
	}
	return q.memberMatches(ctx, `WITH held AS (
 SELECT email, person_id, rank FROM (
  SELECT lower(trim(uw_email, char(9,10,13,32))) AS email, person_id, 1 AS rank FROM members_mirror
  UNION ALL SELECT lower(trim(json_extract(record_json, '$.cs_email'), char(9,10,13,32))), person_id, 2 FROM members_mirror
  UNION ALL SELECT lower(trim(json_extract(record_json, '$.personal_email'), char(9,10,13,32))), person_id, 3 FROM members_mirror
 ) WHERE email <> '' AND (email IN (SELECT value FROM json_each(?1)) OR email GLOB '*[^ -~]*')
), claim AS MATERIALIZED (
 SELECT email, count(DISTINCT person_id) AS people, min(person_id) AS person_id
 FROM held h WHERE rank = (SELECT min(rank) FROM held WHERE email = h.email) GROUP BY email)
SELECT email, person_id, 'email' AS via FROM claim WHERE people = 1
UNION ALL
SELECT a.email, a.person_id, 'alias' FROM member_emails a LEFT JOIN claim c ON c.email = a.email
 WHERE coalesce(c.people, 0) <> 1 AND a.person_id IN (SELECT person_id FROM members_mirror)
 AND (a.email IN (SELECT value FROM json_each(?1)) OR a.email GLOB '*[^ -~]*')`, jsonList(wanted))
}

// namesakes are the members with one full name: one of them, and how many there are.
type namesakes struct {
	id string
	n  int
}

// hasName says that MatchKey leaves something of s.
func hasName(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// fullNames maps the match key of each member's full name to the members who have it.
func (q *Queries) fullNames(ctx context.Context) (map[string]namesakes, error) {
	out := map[string]namesakes{}
	err := iter(q.q.QueryContext(ctx, `SELECT person_id, first_name, last_name FROM members_mirror`)).each(func(rows *sql.Rows) error {
		var id, first, last string
		err := rows.Scan(&id, &first, &last)
		if hasName(first) && hasName(last) {
			key := MatchKey(first + " " + last)
			out[key] = namesakes{id, out[key].n + 1}
		}
		return err
	})
	return out, err
}

// matcher is what deciding who a guest is needs, read once per call.
type matcher struct {
	members map[string]MemberMatch
	names   map[string]namesakes
	asked   map[string]string // who each attendee with an open question may be
	expired map[string]bool   // members removed more than 30 days ago
	apart   map[string]bool   // guest rows that aren't a member's because of their address (guests_apart)
	away    map[string]bool   // emails of members who are removed and can still come back
	batch   *string
	now     int64
}

func (q *Queries) newMatcher(ctx context.Context, batch *string, now int64) (*matcher, error) {
	members, err := q.MemberMatches(ctx)
	if err != nil {
		return nil, err
	}
	return q.matcherWith(ctx, members, batch, now)
}

// matcherWith is newMatcher for guests whose emails members was read for.
func (q *Queries) matcherWith(ctx context.Context, members map[string]MemberMatch, batch *string, now int64) (*matcher, error) {
	m := &matcher{members: members, asked: map[string]string{}, expired: map[string]bool{}, apart: map[string]bool{}, away: map[string]bool{}, batch: batch, now: now}
	var err error
	if m.names, err = q.fullNames(ctx); err != nil {
		return nil, err
	}
	gone, err := q.RemovedMembers(ctx)
	if err != nil {
		return nil, err
	}
	listed, err := q.texts(ctx, `SELECT s.person_id FROM member_status s JOIN members_mirror m ON m.person_id = s.person_id`)
	if err != nil {
		return nil, err
	}
	for _, s := range gone {
		if slices.Contains(listed, s.PersonID) {
			continue
		}
		m.expired[s.PersonID] = s.State == MemberExpired
		people, _, err := s.people()
		if err != nil {
			return nil, err
		}
		for _, p := range people {
			for _, e := range p.Emails() {
				m.away[emailKey(e)] = true
			}
		}
	}
	apart, err := q.texts(ctx, `SELECT guest_row_id FROM guests_apart`)
	if err != nil {
		return nil, err
	}
	for _, id := range apart {
		m.apart[id] = true
	}
	return m, iter(q.q.QueryContext(ctx, `SELECT attendee_id, candidate_person_id FROM match_reviews WHERE status = 'pending' AND attendee_id IS NOT NULL`)).each(func(rows *sql.Rows) error {
		var id, person string
		err := rows.Scan(&id, &person)
		m.asked[id] = person
		return err
	})
}

// matcherFor is newMatcher for these guests, whose emails are lower case.
func (q *Queries) matcherFor(ctx context.Context, guests []GuestIn, batch *string, now int64) (*matcher, error) {
	emails := make([]string, 0, len(guests))
	for _, g := range guests {
		emails = append(emails, g.Email)
	}
	members, err := q.MemberMatchesOf(ctx, emails)
	if err != nil {
		return nil, err
	}
	return q.matcherWith(ctx, members, batch, now)
}

// setApart says that a guest isn't this member's, whatever the address says: an address they share
// with someone who was removed or deleted, and a name that isn't theirs.
func (m *matcher) setApart(ctx context.Context, q *Queries, row, email string, name *string, person string) (bool, error) {
	if !m.apart[row] && !m.away[emailKey(email)] {
		return false, nil
	}
	return q.somebodyElse(ctx, name, person)
}

// somebodyElse says that a name is there and isn't this member's, nor with the first name they go by.
func (q *Queries) somebodyElse(ctx context.Context, name *string, person string) (bool, error) {
	if name == nil || MatchKey(*name) == "" {
		return false, nil
	}
	var first, last, called string
	err := q.q.QueryRowContext(ctx, `SELECT first_name, last_name, coalesce(json_extract(record_json,'$.preferred_name'),'') FROM members_mirror WHERE person_id = ?`, person).Scan(&first, &last, &called)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return !hasName(last) || !slices.ContainsFunc([]string{first, called}, func(f string) bool { return hasName(f) && MatchKey(f+" "+last) == MatchKey(*name) }), err
}

// named is the one member with this full name, or "" when nobody or more than one has it.
func (m *matcher) named(name *string) string {
	if name != nil {
		if who := m.names[MatchKey(*name)]; who.n == 1 {
			return who.id
		}
	}
	return ""
}
