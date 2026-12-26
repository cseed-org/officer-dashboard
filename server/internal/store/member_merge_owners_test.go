package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"strings"
	"testing"
)

// A merge reads whose things are without the views member_email and officer_member. In 300 made-up
// clubs, where few addresses are shared by many, it has to find what the views say.
func TestMergeOwnersFollowTheViews(t *testing.T) {
	t.Parallel()
	l, undo := newPeopleEnv(t), errors.New("the next club")
	const both = `["m-0","m-1"]`
	kinds := map[string]int{}
	for seed := range uint64(300) {
		if err := l.db.Write(l.ctx, func(q *Queries) error {
			if err := oddClub(l.ctx, q, seed); err != nil {
				return err
			}
			got, err := q.mergeOwners(l.ctx, both)
			if err != nil {
				return err
			}
			emails, vias := map[string]string{}, map[string]string{}
			for e, o := range got.emails {
				emails[e], vias[e] = o.person, o.match().Via
			}
			for _, c := range []struct {
				what, view string
				got        map[string]string
				args       []any
			}{
				{"addresses", `SELECT email, person_id FROM member_email`, emails, nil},
				{"sources", `SELECT email, via FROM member_email`, vias, nil},
				{"officers", `SELECT user_id, coalesce(person_id,'') FROM officer_member`, got.officers, nil},
				{"visits", `SELECT g.id||'/'||r.email, g.member_id FROM member_email o
				 JOIN (SELECT id AS row, email FROM event_guests UNION SELECT guest_row_id, email FROM event_guest_addresses WHERE former = 0) r ON r.email = o.email
				 JOIN event_guests g ON g.id = r.row
				 WHERE o.person_id IN (SELECT value FROM json_each(?1)) AND g.member_id NOT IN (SELECT value FROM json_each(?1))`, got.visits, []any{both}},
			} {
				want, err := q.textPairs(l.ctx, c.view, c.args...)
				if err != nil {
					return err
				}
				if !maps.Equal(c.got, want) {
					t.Errorf("club %d: %s are %v, and the view says %v", seed, c.what, c.got, want)
				}
				kinds[c.what] += len(want)
			}
			all, err := q.MemberMatches(l.ctx)
			if err != nil {
				return err
			}
			whose, err := q.visitOwners(l.ctx)
			for _, e := range []string{"a@x.example", "B@x.example", "É@x.example", "é@x.example", "nobody@x.example"} {
				if err == nil && whose(e) != all[Fold(e)] {
					t.Errorf("club %d: %s is %v, and MemberMatches says %v", seed, e, whose(e), all[Fold(e)])
				}
			}
			return errors.Join(err, undo)
		}); !errors.Is(err, undo) {
			t.Fatalf("club %d: %v", seed, err)
		}
	}
	for _, what := range []string{"addresses", "sources", "officers", "visits"} {
		if kinds[what] < 100 {
			t.Errorf("only %d %s were compared", kinds[what], what)
		}
	}
}

// The clubs above can't show a rule they have no example of, such as one more address field. So the
// text of the views whose rule member_merge_owners.go repeats is held too.
func TestMergeOwnersKnowTheViews(t *testing.T) {
	t.Parallel()
	l := newPeopleEnv(t)
	for view, known := range map[string]string{
		"member_email":           "8cf175832dd15260",
		"officer_address_member": "13414d892c042217",
		"officer_member":         "e37d402782d9eef3",
	} {
		var text string
		if err := l.db.R.QueryRowContext(l.ctx, `SELECT sql FROM sqlite_master WHERE type = 'view' AND name = ?`, view).Scan(&text); err != nil {
			t.Fatalf("%s: %v", view, err)
		}
		if is := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(strings.Fields(text), " "))))[:16]; is != known {
			t.Errorf("the view %s has changed: update member_merge_owners.go to the same rule, give oddClub an example of it, and then put %q here", view, is)
		}
	}
}

// oddClub is a small club whose members, officers and guests share a few addresses.
func oddClub(ctx context.Context, q *Queries, seed uint64) error {
	rnd := rand.New(rand.NewPCG(seed, 2)) //nolint:gosec // the same every time
	// b's has a NUL, which a broken client could send.
	name := func(i int) string {
		return []string{"a", "b\x00b", "c", "d", "e", "f", "g", "h", "i"}[i] + "@x.example"
	}
	email := func() string { return name(rnd.IntN(9)) }
	plain := func(e string) string { return strings.ReplaceAll(e, "\x00", "") } // an account's can't
	written := func() string {
		return []string{"", "", email(), " " + email() + "\t", "B@X.example", "É@x.example", email() + "\u00a0", " "}[rnd.IntN(8)]
	}
	var failed error
	do := func(query string, args ...any) { failed = errors.Join(failed, q.Exec(ctx, query, args...)) }
	for i := range 6 {
		failed = errors.Join(failed, q.SaveMember(ctx, person(fmt.Sprintf("m-%d", i), written(), written(), written(), "2026-01-01")))
		do(`INSERT OR IGNORE INTO member_emails(email,person_id,confirmed_at) VALUES(?,?,1)`, email(), fmt.Sprintf("m-%d", rnd.IntN(7)))
		user := fmt.Sprintf("o-%d", i)
		do(`INSERT INTO users(id,discord_id,name,role,is_owner,active,email,personal_email) VALUES(?1,?1,?1,'officer',0,1,?2,?3)`, user, plain(email()), plain(email()))
		if rnd.IntN(2) == 0 {
			paused := []any{nil, nil, LinkEmails, LinkRemoved}[rnd.IntN(4)]
			do(`INSERT INTO officer_links(user_id,person_id,join_date,linked_at,paused,paused_at,revision) VALUES(?1,?2,?3,1,?4,iif(?4 IS NULL,NULL,1),'r')`, user, fmt.Sprintf("m-%d", rnd.IntN(7)), []string{"2026-01-01", "2025-01-01"}[rnd.IntN(4)/3], paused)
		}
		row, of := fmt.Sprintf("g-%d", i), any(nil)
		if rnd.IntN(4) > 0 {
			of = fmt.Sprintf("m-%d", i)
		}
		do(`INSERT INTO attendees(id,email,first_seen_at,created_at) VALUES(?1,?1||'@y.example',1,1)`, row)
		do(`INSERT INTO event_guests(id,event_id,email,member_id,attendee_id,created_at) VALUES(?1,'ev-1',?2,?3,iif(?3 IS NULL,?1,NULL),1)`, row, name(i), of)
		do(`INSERT INTO event_guest_addresses(guest_row_id,event_id,email,former) VALUES(?,'ev-1',?,?)`, row, email(), rnd.IntN(2))
	}
	return failed
}
