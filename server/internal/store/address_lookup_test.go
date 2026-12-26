package store

import (
	"database/sql"
	"reflect"
	"slices"
	"testing"
)

func TestAddressLookupsFollowTheView(t *testing.T) {
	t.Parallel()
	seeds := []uint64{0, 1, 2, 3, 4, 5, 50, 58} // 50 and 58 have an empty address confirmed for a member
	for _, seed := range seeds {
		e := mixUp(t, seed)
		q := e.db.Read()

		users, err := q.Users(e.ctx)
		if err != nil {
			t.Fatal(err)
		}

		// Whose each address on a record is.
		byEmail, err := q.textPairs(e.ctx, `SELECT email, person_id FROM member_email WHERE via = 'email'`)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := q.MemberIDsByEmail(e.ctx); err != nil || !reflect.DeepEqual(got, byEmail) {
			t.Errorf("seed %d: by email\n got %v, %v\nwant %v", seed, got, err, byEmail)
		}

		// Which members have one of the addresses at all.
		asked := addressesOf(users[:4])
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
}
