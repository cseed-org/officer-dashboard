package store

import (
	"database/sql"
	"reflect"
	"testing"
	"time"

	"officerdashboard/internal/analytics"
)

// The input is what the rows say, in the order of the rows.
func TestAnalyticsInputIsTheRows(t *testing.T) {
	t.Parallel()
	for seed := range uint64(8) {
		e := mixUp(t, seed)
		if seed == 0 { // nobody at all
			e.exec(`DELETE FROM event_guests`)
			e.exec(`DELETE FROM members_mirror`)
		} else {
			e.exec(`UPDATE event_guests SET member_id=NULL, attendee_id=NULL WHERE rowid%7=0`) // deleted for good
			e.exec(`UPDATE members_mirror SET first_name=' Renée:12:', last_name='' WHERE person_id='m-3'`)
			e.exec(`UPDATE event_guests SET checked_in_at=-5 WHERE rowid%5=0`)
		}
		visits, members := []analytics.Visit{}, []analytics.Member{}
		if err := iter(e.db.R.Query(`SELECT event_id, member_id, attendee_id, checked_in_at FROM event_guests WHERE checked_in_at IS NOT NULL`)).each(func(rows *sql.Rows) error {
			var v analytics.Visit
			var member, attendee *string
			var at int64
			err := rows.Scan(&v.EventID, &member, &attendee, &at)
			v.Person, v.CheckedIn = personID(member, attendee), time.UnixMilli(at)
			visits = append(visits, v)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := iter(e.db.R.Query(`SELECT person_id, trim(first_name || ' ' || last_name), join_date FROM members_mirror`)).each(func(rows *sql.Rows) error {
			var m analytics.Member
			err := rows.Scan(&m.ID, &m.Name, &m.JoinDate)
			members = append(members, m)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		in, err := e.db.Read().AnalyticsInput(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(in.Visits) != len(visits) || len(visits) > 0 && !reflect.DeepEqual(in.Visits, visits) {
			t.Errorf("seed %d: visits\n got %v\nwant %v", seed, in.Visits, visits)
		}
		if len(in.Members) != len(members) || len(members) > 0 && !reflect.DeepEqual(in.Members, members) {
			t.Errorf("seed %d: members\n got %v\nwant %v", seed, in.Members, members)
		}
		if seed > 0 && (len(visits) == 0 || len(members) == 0) {
			t.Error("the data tests nothing")
		}
	}
}
