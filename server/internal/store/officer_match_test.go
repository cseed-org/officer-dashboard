package store

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

// The rule is written twice, in MatchOfficer and in the officer_member view. Every way three
// addresses can point at members gets the same answer from both.
func TestOfficerMatchIsOneRule(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.memberCS("m-1", "First", "Sample", "one@uw.example", "ONE@cs.example ", "", "2025-01-01")
	e.memberCS("m-2", "Second", "Sample", "two@uw.example", "", "tie@home.example", "2025-01-01")
	e.memberCS("m-3", "Third", "Sample", "", "", "tie@home.example", "2025-01-01")
	e.memberCS("m-4", "Fourth", "Sample", "", "", "settled@home.example", "2025-01-01")
	e.memberCS("m-5", "Fifth", "Sample", "", "", "settled@home.example", "2025-01-01")
	for email, member := range map[string]string{"said-one@home.example": "m-1", "said-two@home.example": "m-2", "said-gone@home.example": "m-gone", "settled@home.example": "m-1", "two@uw.example": "m-1"} {
		e.exec(`INSERT INTO member_emails(email,person_id,confirmed_at) VALUES(?,?,1)`, email, member)
	}
	e.exec(`INSERT INTO attendees(id,email,first_seen_at,created_at) VALUES('a-1','guest@home.example',1,1)`)
	addresses := []string{"", " One@UW.example\t", "one@cs.example", "two@uw.example", "tie@home.example", "settled@home.example", "said-one@home.example", "said-two@home.example",
		"said-gone@home.example", "guest@home.example", "nobody@home.example"}
	e.write(func(q *Queries) error {
		n := 0
		for _, school := range addresses {
			for _, personal := range addresses {
				for _, legacy := range addresses {
					n++
					if err := q.Exec(e.ctx, `INSERT INTO users(id,discord_id,name,role,is_owner,active,school_email,personal_email,email) VALUES(?,?,?,'officer',0,1,nullif(?,''),nullif(?,''),nullif(?,''))`,
						fmt.Sprint("u", n), fmt.Sprint(200000000000000000+n), strings.Join([]string{school, personal, legacy}, " / "), Fold(strings.TrimSpace(school)), Fold(strings.TrimSpace(personal)), legacy); err != nil {
						return err
					}
				}
			}
		}
		return q.Exec(e.ctx, `INSERT INTO event_host_officers(event_id,user_id) SELECT 'ev-1', id FROM users`)
	})
	view := map[string]OfficerMatch{}
	if err := iter(e.db.R.Query(`SELECT user_id, person_id FROM officer_member`)).each(func(rows *sql.Rows) error {
		var user string
		var member sql.NullString
		err := rows.Scan(&user, &member)
		view[user] = OfficerMatch{member.String, !member.Valid}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	users, err := e.db.Read().Users(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	members, err := e.db.Read().MemberMatches(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[OfficerMatch]int{}
	for _, u := range users {
		got := MatchOfficer(u, func(e string) string { return members[e].PersonID })
		seen[got]++
		if got != view[u.ID] {
			t.Errorf("%s: MatchOfficer %+v, officer_member %+v", u.Name, got, view[u.ID])
		}
	}
	for _, m := range []OfficerMatch{{}, {MemberID: "m-1"}, {MemberID: "m-2"}, {Conflict: true}} {
		if seen[m] == 0 {
			t.Errorf("no account is %+v", m)
		}
	}
	// Whoever hosts by these accounts: the two members, and the attendee no member's account has.
	e.want("person_events", []string{"attendee|a-1", "member|m-1", "member|m-2"}, `SELECT person_kind, person_id FROM person_events WHERE event_id = 'ev-1' AND hosted ORDER BY person_id`)
}
