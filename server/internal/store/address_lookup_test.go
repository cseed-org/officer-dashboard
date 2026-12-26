package store

import (
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// oldPersonEvents asks the person_events view, which works out everybody's events.
const oldPersonEvents = `WITH kept AS (SELECT value AS email FROM json_each(?3) WHERE value NOT IN (SELECT email FROM member_email WHERE person_id <> ?2)),
	mine AS (
	 SELECT event_id, rsvp, attended, hosted FROM person_events WHERE person_kind = ?1 AND person_id = ?2
	 UNION ALL SELECT event_id, 0, 0, 1 FROM event_luma_hosts WHERE email IN (SELECT email FROM kept)
	 UNION ALL SELECT event_id, 0, 0, 1 FROM event_host_officers WHERE user_id IN (SELECT value FROM json_each(?4)))
	SELECT e.id, e.name, e.starts_at, e.status, e.ends_at, e.location, max(m.rsvp), max(m.attended), max(m.hosted),
	 EXISTS (SELECT 1 FROM event_guests g WHERE g.event_id = e.id AND g.checked_in_at IS NOT NULL)
	FROM mine m JOIN events e ON e.id = m.event_id WHERE e.starts_at IS NOT NULL AND e.status <> 'draft'
	GROUP BY e.id HAVING max(m.rsvp) + max(m.attended) + max(m.hosted) > 0 ORDER BY instant_ms(e.starts_at) DESC, e.id`

func TestAddressLookupsFollowTheView(t *testing.T) {
	t.Parallel()
	hosted, former, kept := 0, 0, 0
	seeds := []uint64{0, 1, 2, 3, 4, 5, 50, 58} // 50 and 58 have an empty address confirmed for a member
	for _, seed := range seeds {
		e := mixUp(t, seed)
		q := e.db.Read()

		users, err := q.Users(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		former += checkFormerOfficers(t, e, seed, users)

		// Whose each address on a record is.
		byEmail, err := q.textPairs(e.ctx, `SELECT email, person_id FROM member_email WHERE via = 'email'`)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := q.MemberIDsByEmail(e.ctx); err != nil || !reflect.DeepEqual(got, byEmail) {
			t.Errorf("seed %d: by email\n got %v, %v\nwant %v", seed, got, err, byEmail)
		}

		checkMembersWithEmails(t, e, seed, addressesOf(users[:4]))

		// One person's events.
		people := [][2]string{{"member", "m-gone"}, {"attendee", "a-gone"}, {"member", "a-1"}, {"attendee", "m-1"}}
		for i := range 9 {
			people = append(people, [2]string{"member", fmt.Sprint("m-", i)}, [2]string{"attendee", fmt.Sprint("a-", i)})
		}
		for _, p := range people {
			h, k := checkPersonEvents(t, e, seed, p, byEmail)
			hosted, kept = hosted+h, kept+k
		}
	}
	if hosted == 0 || former == 0 || kept == 0 {
		t.Errorf("the data tests nothing: %d hosted, %d former, %d kept", hosted, former, kept)
	}
}

// checkFormerOfficers checks whose name an event may show, and counts those it may not.
func checkFormerOfficers(t *testing.T, e *peopleEnv, seed uint64, users []User) (former int) {
	t.Helper()
	q := e.db.Read()
	matches, err := q.MemberMatches(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, u := range users {
		want[u.ID] = !u.Active
		for _, a := range []*string{u.SchoolEmail, u.PersonalEmail, u.Email} {
			if a != nil && matches[Fold(strings.TrimSpace(*a))].PersonID != "" {
				want[u.ID] = false
			}
		}
		if want[u.ID] {
			former++
		}
	}
	got, err := q.FormerOfficers(e.ctx, users)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("seed %d: former officers\n got %v\nwant %v", seed, got, want)
	}
	return former
}

// checkMembersWithEmails checks which members have one of the addresses at all.
func checkMembersWithEmails(t *testing.T, e *peopleEnv, seed uint64, asked []string) {
	t.Helper()
	q := e.db.Read()
	some := map[string]bool{}
	if err := iter(e.db.R.Query(`SELECT person_id, coalesce(uw_email,''), coalesce(json_extract(record_json,'$.cs_email'),''), coalesce(json_extract(record_json,'$.personal_email'),'') FROM members_mirror`)).each(func(rows *sql.Rows) error {
		var id string
		var on [3]string
		err := rows.Scan(&id, &on[0], &on[1], &on[2])
		for _, a := range on {
			if a != "" && slices.Contains(asked, MatchKeyEmail(a)) {
				some[id] = true
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := q.MembersWithEmails(e.ctx, asked); err != nil || !reflect.DeepEqual(got, some) {
		t.Errorf("seed %d: members with %q\n got %v, %v\nwant %v", seed, asked, got, err, some)
	}
}

// checkPersonEvents checks one person's events, and counts those they hosted, also by what a removed
// member had.
func checkPersonEvents(t *testing.T, e *peopleEnv, seed uint64, p [2]string, byEmail map[string]string) (hosted, kept int) {
	t.Helper()
	q := e.db.Read()
	for _, had := range [][2][]string{{nil, nil}, {mixedAddresses[1:8], {"u-1", "u-2"}}, {{}, {}}} {
		want := []PersonEvent{}
		if err := iter(e.db.R.Query(oldPersonEvents, p[0], p[1], jsonList(had[0]), jsonList(had[1]))).each(func(rows *sql.Rows) error {
			var v PersonEvent
			err := rows.Scan(&v.ID, &v.Name, &v.StartsAt, &v.Status, &v.EndsAt, &v.Location, &v.RSVP, &v.Attended, &v.Hosted, &v.CheckIns)
			want = append(want, v)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		got, err := q.PersonEvents(e.ctx, p[0], p[1], had[0], had[1], byEmail)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("seed %d: events of %v, kept %q\n got %+v\nwant %+v", seed, p, had, got, want)
		}
		for _, v := range want {
			if v.Hosted && had[0] == nil {
				hosted++
			} else if v.Hosted {
				kept++
			}
		}
	}
	return hosted, kept
}
