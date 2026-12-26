package store

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// mixedAddresses is small, so that members, officers, hosts and guests keep meeting: every way to
// write an address that SQLite and Go could see differently is in it.
var mixedAddresses = []string{"", "ann@uw.example", " Ann@UW.example\t", "bo@uw.example", "BO@uw.example", "cy@home.example", "\vcy@home.example", "di@home.example",
	"\u00a0di@home.example", "ren\u00e9e@home.example", "REN\u00c9E@home.example", "kay@home.example", "\u212aay@home.example", "eve@home.example", "fay@home.example", "gus@home.example"}

// mixUp fills a database with random people whose addresses collide.
func mixUp(t *testing.T, seed uint64) *peopleEnv {
	t.Helper()
	e, r := newPeopleEnv(t), rand.New(rand.NewPCG(seed, 7))
	pick := func() string { return mixedAddresses[r.IntN(len(mixedAddresses))] }
	orNil := func(s string) any {
		if s == "" && r.IntN(2) == 0 {
			return nil
		}
		return s
	}
	for i := range 9 {
		record := map[string]any{"cs_email": orNil(pick()), "personal_email": orNil(pick())}
		raw, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		e.exec(`INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES(?,'A','B',?,'2025-01-01',0,?)`, fmt.Sprint("m-", i), orNil(pick()), string(raw))
	}
	stored := func(s string) string { return asciiLower(strings.Trim(s, " ")) }
	for range 5 {
		e.exec(`INSERT OR IGNORE INTO member_emails(email,person_id,confirmed_at) VALUES(?,?,1)`, asciiLower(pick()), fmt.Sprint("m-", r.IntN(11)))
	}
	for i := range 6 {
		e.exec(`INSERT OR IGNORE INTO attendees(id,email,first_seen_at,created_at) VALUES(?,?,1,1)`, fmt.Sprint("a-", i), asciiLower(pick()))
	}
	for i := range 10 {
		id := fmt.Sprint("u-", i)
		e.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,school_email,personal_email,email) VALUES(?,?,?,'officer',0,?,nullif(?,''),nullif(?,''),?)`,
			id, fmt.Sprint(200000000000000000+i), id, r.IntN(2), stored(pick()), stored(pick()), orNil(pick()))
		if r.IntN(2) == 0 {
			paused := []any{nil, nil, LinkEmails, LinkReturned}[r.IntN(4)]
			e.exec(`INSERT INTO officer_links(user_id,person_id,join_date,linked_at,paused,paused_at,revision) VALUES(?1,?2,?3,1,?4,CASE WHEN ?4 IS NOT NULL THEN 1 END,'r')`,
				id, fmt.Sprint("m-", r.IntN(10)), []string{"2025-01-01", "2025-01-01", "2024-01-01"}[r.IntN(3)], paused)
		}
	}
	for i := range 8 {
		ev := fmt.Sprint("mix-", i)
		starts, status := any(fmt.Sprintf("2026-10-%02dT18:00:00-07:00", i/2+1)), "published"
		switch i {
		case 6:
			starts = nil
		case 7:
			status = "draft"
		}
		e.exec(`INSERT INTO events(id,name,starts_at,status,tentative_from,tentative_to) VALUES(?,?,?,?,'2026-10-01','2026-10-02')`, ev, "Event "+ev, starts, status)
		for range 2 {
			e.exec(`INSERT OR IGNORE INTO event_host_officers(event_id,user_id) VALUES(?,?)`, ev, fmt.Sprint("u-", r.IntN(10)))
			e.exec(`INSERT OR IGNORE INTO event_luma_hosts(event_id,host_id,email) VALUES(?,?,?)`, ev, fmt.Sprint("h-", r.IntN(9)), asciiLower(pick()))
		}
		for g := range 4 {
			member, attendee := any(fmt.Sprint("m-", r.IntN(9))), any(nil)
			var known int
			if err := e.db.W.QueryRow(`SELECT count(*) FROM attendees`).Scan(&known); err != nil {
				t.Fatal(err)
			}
			if r.IntN(2) == 0 {
				member = nil
				if err := e.db.W.QueryRow(`SELECT id FROM attendees ORDER BY id LIMIT 1 OFFSET ?`, r.IntN(known)).Scan(&attendee); err != nil {
					t.Fatal(err)
				}
			}
			e.exec(`INSERT INTO event_guests(id,event_id,email,member_id,attendee_id,approval_status,checked_in_at) VALUES(?,?,?,?,?,?,?)`, fmt.Sprint(ev, "-", g), ev, fmt.Sprint("g", g, "@guest.example"),
				member, attendee, []any{nil, "approved", "Declined", "pending approval"}[r.IntN(4)], []any{nil, nil, 5}[r.IntN(3)])
		}
	}
	return e
}
