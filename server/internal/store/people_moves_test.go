package store

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Visits that change hands: none is lost, each ends with the owner of its address, and a
// member never loses one without an attendance.moved entry.

// visits lists every registration: event, address, its member ("-" for an attendee), check-in.
const visits = `SELECT event_id, email, member_id, checked_in_at FROM event_guests g WHERE NOT EXISTS (SELECT 1 FROM event_guest_addresses a WHERE a.guest_row_id = g.id AND a.former = 0)
	UNION ALL SELECT a.event_id, a.email, g.member_id, a.checked_in_at FROM event_guest_addresses a JOIN event_guests g ON g.id = a.guest_row_id WHERE a.former = 0 ORDER BY 1, 2`

// numbered gives guests row ids in order, because rows are read by id when the times are equal.
func numbered(guests []GuestIn) []GuestIn {
	out := slices.Clone(guests)
	for i := range out {
		out[i].ID = fmt.Sprintf("row-%d", i)
	}
	return out
}

// Two records hold each other's personal email, and an officer or a sync puts them right.
func TestCorrectingSwappedEmailsKeepsEveryVisit(t *testing.T) {
	t.Parallel()
	const ann, bob = "ann@uw.example", "bob@uw.example"
	one, two, third := guest("e1@mail.example", "One", "g1", 11), guest("e2@mail.example", "Two", "g2", 22), guest(ann, "Ann", "g3", 0)
	for _, edits := range []string{"one sync", "two edits"} {
		for name, came := range map[string][]GuestIn{
			"both": {one, two}, "both, other order": {two, one},
			"with a third address": {third, one, two}, "third address last": {two, one, third},
		} {
			t.Run(edits+"/"+name, func(t *testing.T) {
				e := newPeopleEnv(t)
				set := func(id, uw, personal string) { e.memberCS(id, id, "X", uw, "", personal, "2025-01-01") }
				set("m-a", ann, "e1@mail.example")
				set("m-b", bob, "e2@mail.example")
				e.attach("ev-1", numbered(came)...)
				set("m-a", ann, "e2@mail.example")
				if edits == "two edits" {
					e.merge()
				}
				set("m-b", bob, "e1@mail.example")
				e.merge()
				want := []string{"ev-1|e1@mail.example|m-b|11", "ev-1|e2@mail.example|m-a|22"}
				if len(came) == 3 {
					want = slices.Insert(want, 0, "ev-1|"+ann+"|m-a|-")
				}
				e.want("each visit with its owner", want, visits)
				e.want("one row each", []string{"m-a|1|22", "m-b|1|11"}, `SELECT member_id, count(*), min(checked_in_at) FROM event_guests GROUP BY member_id`)
			})
		}
	}
}

// Ann's address becomes Bob's and Bob's becomes Cat's. All three came.
func TestAChainOfEmailChangesKeepsEveryVisit(t *testing.T) {
	t.Parallel()
	came := []GuestIn{guest("e1@mail.example", "One", "g1", 11), guest("e2@mail.example", "Two", "g2", 22), guest("c@uw.example", "Cat", "g3", 33)}
	for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		e := newPeopleEnv(t)
		e.memberCS("m-a", "Ann", "A", "a@uw.example", "", "e1@mail.example", "2025-01-01")
		e.memberCS("m-b", "Bob", "B", "", "", "e2@mail.example", "2025-01-01")
		e.memberCS("m-c", "Cat", "C", "c@uw.example", "", "", "2025-01-01")
		e.attach("ev-1", numbered([]GuestIn{came[order[0]], came[order[1]], came[order[2]]})...)
		e.memberCS("m-a", "Ann", "A", "a@uw.example", "", "", "2025-01-01")
		e.memberCS("m-b", "Bob", "B", "", "", "e1@mail.example", "2025-01-01")
		e.memberCS("m-c", "Cat", "C", "c@uw.example", "", "e2@mail.example", "2025-01-01")
		e.merge()
		e.want(fmt.Sprint("each visit with its owner ", order), []string{"ev-1|c@uw.example|m-c|33", "ev-1|e1@mail.example|m-b|11", "ev-1|e2@mail.example|m-c|22"}, visits)
	}
}

// Random edits, answers, address changes on Luma, and imports from two Luma listings of each
// event, which give one person two guest ids. What was registered is the truth: nothing is
// lost, who came has come, and an address with an owner is the owner's.
func TestRandomChangesLoseNoVisit(t *testing.T) {
	t.Parallel()
	const events, addresses = 2, 6
	for seed := range int64(60) {
		r := rand.New(rand.NewSource(seed))
		e := newPeopleEnv(t)
		type reg struct {
			guest   string
			checked int64
		}
		truth := map[string]reg{} // "event|address"
		came := map[string]bool{} // "event|person"
		var log []string
		address := func() string {
			if r.Intn(4) == 0 {
				return ""
			}
			return fmt.Sprintf("e%d@mail.example", r.Intn(addresses))
		}
		for step := range 20 {
			switch r.Intn(6) {
			case 0, 1:
				for range 1 + r.Intn(2) {
					id, uw, cs, personal := r.Intn(4), address(), address(), address()
					e.memberCS(fmt.Sprintf("m%d", id), fmt.Sprintf("N%d", id), "Last", uw, cs, personal, "2025-01-01")
					log = append(log, fmt.Sprintf("m%d=%s/%s/%s", id, uw, cs, personal))
				}
			case 2, 3, 4:
				ev, n := fmt.Sprintf("ev-%d", 1+r.Intn(events)), r.Intn(addresses)
				gid := fmt.Sprintf("%s%d", []string{"first", "second"}[r.Intn(2)], n) // the listing's own id
				email, checked := fmt.Sprintf("e%d@mail.example", n), int64(r.Intn(2)*(100+step))
				if r.Intn(4) == 0 { // the guest changed their address to one nobody has
					email = fmt.Sprintf("new%d@mail.example", n)
				}
				e.attach(ev, guest(email, fmt.Sprintf("N%d Last", r.Intn(5)), gid, checked))
				log = append(log, fmt.Sprintf("%s %s %s %d", ev, gid, email, checked))
				if checked > 0 {
					came[fmt.Sprintf("%s|%d", ev, n)] = true
				} else if checked = truth[ev+"|"+email].checked; true {
					for key, was := range truth { // the same guest under the address they had
						if key != ev+"|"+email && strings.HasPrefix(key, ev+"|") && was.guest == gid && was.checked > 0 && (checked == 0 || was.checked < checked) {
							checked = was.checked
						}
					}
				}
				for key, was := range truth {
					if strings.HasPrefix(key, ev+"|") && was.guest == gid {
						delete(truth, key)
					}
				}
				truth[ev+"|"+email] = reg{gid, checked}
			case 5:
				if open := e.pending(); len(open) > 0 {
					_ = e.decide(open[0].ID, r.Intn(2) == 0)
					log = append(log, "answered "+open[0].Email)
				}
			}
			e.merge()
			log = append(log, "merge")

			owners := map[string]string{}
			for _, line := range e.rows(`SELECT email, person_id FROM member_email`) {
				email, owner, _ := strings.Cut(line, "|")
				owners[email] = owner
			}
			got := e.rows(visits)
			fail := func(format string, args ...any) {
				t.Fatalf("seed %d: %s\nstored %q\n%s", seed, fmt.Sprintf(format, args...), got, strings.Join(log, "; "))
			}
			if len(got) != len(truth) {
				fail("%d registrations stored, %d made", len(got), len(truth))
			}
			for who := range came {
				ev, n, _ := strings.Cut(who, "|")
				if !slices.ContainsFunc(got, func(line string) bool {
					f := strings.Split(line, "|")
					return f[0] == ev && (f[1] == "e"+n+"@mail.example" || f[1] == "new"+n+"@mail.example") && f[3] != "-"
				}) {
					fail("person %s no longer came to %s", n, ev)
				}
			}
			for key, want := range truth {
				_, email, _ := strings.Cut(key, "|")
				checked := "-"
				if want.checked > 0 {
					checked = fmt.Sprint(want.checked)
				}
				i := slices.IndexFunc(got, func(line string) bool { return strings.HasPrefix(line, key+"|") })
				if i < 0 {
					fail("%s is gone", key)
				}
				f := strings.Split(got[i], "|")
				if f[3] != checked {
					fail("%s: check-in %s, want %s", key, f[3], checked)
				}
				if owner := owners[email]; owner != "" && f[2] != owner {
					fail("%s is with %s, its address is %s's", key, f[2], owner)
				}
			}
			for what, query := range map[string]string{
				"a member twice at an event":              `SELECT event_id, member_id FROM event_guests WHERE member_id IS NOT NULL GROUP BY 1, 2 HAVING count(*) > 1`,
				"a row without one owner":                 `SELECT id FROM event_guests WHERE (member_id IS NULL) = (attendee_id IS NULL)`,
				"a row that disagrees with its check-ins": `SELECT g.id FROM event_guests g JOIN event_guest_addresses a ON a.guest_row_id = g.id AND a.former = 0 GROUP BY g.id HAVING g.checked_in_at IS NOT min(a.checked_in_at)`,
				"an attendee without an event":            `SELECT email FROM attendees a WHERE NOT EXISTS (SELECT 1 FROM event_guests g WHERE g.attendee_id = a.id)`,
			} {
				if bad := e.rows(query); len(bad) > 0 {
					fail("%s: %q", what, bad)
				}
			}
			audits := e.rows(`SELECT count(*) FROM audit_log`)
			if n := e.merge(); n != 0 || !reflect.DeepEqual(got, e.rows(visits)) || !reflect.DeepEqual(audits, e.rows(`SELECT count(*) FROM audit_log`)) {
				fail("a second merge changed something")
			}
		}
		e.db.Close()
	}
}

// movedEntry is an attendance.moved audit entry.
type movedEntry struct {
	MemberID, Cause string
	Emails          []string
	Rows            []struct {
		EventID, GuestRow string
		Was, Kept         *struct {
			Email       string
			MemberID    *string
			CheckedInAt *int64
		}
	}
}

func (e *peopleEnv) movedEntries(from string) []movedEntry {
	e.t.Helper()
	var out []movedEntry
	for _, raw := range e.rows(`SELECT after_json FROM audit_log WHERE action = 'attendance.moved' AND entity_id = ? ORDER BY rowid`, from) {
		var m movedEntry
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

// Ann's Luma guest gets an address no member has: Luma says it is the same guest, so the
// visit stays hers.
func TestAnAddressChangeOnLumaKeepsTheMembersVisit(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) *peopleEnv {
		e := newPeopleEnv(t)
		e.memberCS("m-ann", "Ann", "Lee", "ann@uw.example", "", "", "2025-01-01")
		e.attach("ev-1", guest("ann@uw.example", "Ann Lee", "g1", 11))
		return e
	}
	unmoved := func(e *peopleEnv, want ...string) {
		e.t.Helper()
		for range 2 {
			e.want("Ann's", want, visits)
			e.want("nothing moved, no attendee left", []string{"0|0"}, `SELECT (SELECT count(*) FROM audit_log), (SELECT count(*) FROM attendees)`)
			e.merge()
			e.attach("ev-1", guest("ann@home.example", "Annie", "g1", 0)) // the next pass
		}
	}
	t.Run("a new address", func(t *testing.T) {
		e := setup(t)
		e.attach("ev-1", guest("ann@home.example", "Annie", "g1", 11))
		unmoved(e, "ev-1|ann@home.example|m-ann|11")
		e.survey("ev-1", "ann@uw.example")
		e.counts("ev-1", 1, 1, 1, 1)
	})
	t.Run("an address that registered too", func(t *testing.T) {
		e := setup(t)
		e.attach("ev-1", guest("ann@home.example", "Annie", "", 0))
		e.attach("ev-1", guest("ann@home.example", "Annie", "g1", 0))
		unmoved(e, "ev-1|ann@home.example|m-ann|11")
	})
	t.Run("her second address", func(t *testing.T) {
		e := setup(t)
		e.memberCS("m-ann", "Ann", "Lee", "ann@uw.example", "ann@cs.example", "", "2025-01-01")
		e.attach("ev-1", guest("ann@cs.example", "Ann", "g2", 0))
		e.attach("ev-1", guest("ann@home.example", "Annie", "g1", 11))
		unmoved(e, "ev-1|ann@cs.example|m-ann|-", "ev-1|ann@home.example|m-ann|11")
	})
}

// The new address is Bob's: the visit becomes his, and the audit log says whose it was.
func TestAnAddressChangeOnLumaToAnotherMemberIsAudited(t *testing.T) {
	t.Parallel()
	for _, bobCame := range []bool{false, true} {
		for _, second := range []bool{false, true} {
			t.Run(fmt.Sprintf("Bob came %v, Ann registered twice %v", bobCame, second), func(t *testing.T) {
				e := newPeopleEnv(t)
				e.memberCS("m-ann", "Ann", "Lee", "ann@uw.example", "ann@cs.example", "", "2025-01-01")
				e.memberCS("m-bob", "Bob", "Ray", "bob@uw.example", "", "bob@home.example", "2025-01-01")
				e.attach("ev-1", guest("ann@uw.example", "Ann Lee", "g1", 11))
				want := []string{"ev-1|bob@uw.example|m-bob|11"}
				if second {
					e.attach("ev-1", guest("ann@cs.example", "Ann Lee", "g2", 0))
					want = slices.Insert(want, 0, "ev-1|ann@cs.example|m-ann|-")
				}
				if bobCame {
					e.attach("ev-1", guest("bob@home.example", "Bob Ray", "g3", 0))
					want = slices.Insert(want, len(want)-1, "ev-1|bob@home.example|m-bob|-")
				}
				e.attach("ev-1", guest("bob@uw.example", "Bob", "g1", 11))
				e.merge()
				e.want("Bob's visit", want, visits)
				got := e.movedEntries("m-ann")
				if len(got) != 1 || got[0].MemberID != "m-bob" || got[0].Cause != "luma" || !slices.Equal(got[0].Emails, []string{"bob@uw.example"}) || len(got[0].Rows) != 1 {
					t.Fatalf("entries %+v", got)
				}
				row := got[0].Rows[0]
				if row.EventID != "ev-1" || row.Was == nil || *row.Was.MemberID != "m-ann" || *row.Was.CheckedInAt != 11 || (row.Kept != nil) != bobCame {
					t.Errorf("row %+v was %+v kept %+v", row, row.Was, row.Kept)
				}
				e.want("the row it is in now", []string{"m-bob"}, `SELECT member_id FROM event_guests WHERE id = ?`, row.GuestRow)
			})
		}
	}
}

// Quin gives up an address on Luma and Pat takes it. Only Quin came. One guest list that shows
// both is certain about that, in any order.
func TestAReusedAddressBringsNoCheckIn(t *testing.T) {
	t.Parallel()
	quin, pat := guest("q@mail.example", "Quin", "g2", 11), guest("p@mail.example", "Pat", "g1", 0)
	quinNow, patNow := guest("r@mail.example", "Quin", "g2", 0), guest("q@mail.example", "Pat", "g1", 0)
	want := []string{"ev-1|q@mail.example|-|-", "ev-1|r@mail.example|-|11"}
	for _, pass := range [][]GuestIn{{quinNow, patNow}, {patNow, quinNow}} {
		e := newPeopleEnv(t)
		e.attach("ev-1", quin, pat)
		e.attach("ev-1", pass...)
		e.want("only Quin came", want, visits)
	}
	// They trade addresses in one list. That has no first and second, so Quin's check-in may
	// show on both, but it is not lost.
	e := newPeopleEnv(t)
	e.attach("ev-1", quin, pat)
	e.attach("ev-1", guest("p@mail.example", "Quin", "g2", 11), patNow)
	e.want("Quin still came", []string{"ev-1|p@mail.example|-|11"}, visits+` LIMIT 1`)

	// Nobody is dropped when the one who takes the address is on the waitlist.
	trade := []GuestIn{guest("p@mail.example", "Quin", "g2", 11), rsvp(patNow, "waitlist")}
	for _, pass := range [][]GuestIn{trade, {trade[1], trade[0]}} {
		e = newPeopleEnv(t)
		e.attach("ev-1", quin, rsvp(pat, "waitlist"))
		e.attach("ev-1", pass...)
		e.want("both are still there", []string{"p@mail.example|g2", "q@mail.example|g1"}, `SELECT email, luma_guest_id FROM event_guests ORDER BY email`)
	}

	// The same when Quin is a member whose visit it is.
	e = newPeopleEnv(t)
	e.memberCS("m-quin", "Quin", "Q", "q@mail.example", "", "", "2025-01-01")
	e.attach("ev-1", quin, pat)
	e.memberCS("m-quin", "Quin", "Q", "quin@uw.example", "", "", "2025-01-01")
	e.merge()
	e.attach("ev-1", patNow, quinNow)
	e.want("Quin keeps the visit", []string{"ev-1|q@mail.example|-|-", "ev-1|r@mail.example|m-quin|11"}, visits)
}

// A second Luma listing of the same event gives the same person another guest id. What it says
// about who came adds to what is stored, and never takes a check-in away.
func TestASecondListingKeepsTheCheckIn(t *testing.T) {
	t.Parallel()
	first, second := guest("maya@uw.example", "Maya Osei", "first-1", 11), guest("maya@uw.example", "Maya Osei", "second-1", 0)
	for name, imports := range map[string][]GuestIn{
		"first listing, then second": {first, second}, "second, then first": {second, first}, "first again": {first, second, guest("maya@uw.example", "Maya Osei", "first-1", 0)},
	} {
		for _, member := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, member %v", name, member), func(t *testing.T) {
				e, owner := newPeopleEnv(t), "-"
				if member {
					e.memberCS("m-maya", "Maya", "Osei", "maya@uw.example", "", "", "2025-01-01")
					owner = "m-maya"
				}
				for _, in := range imports {
					e.attach("ev-1", in)
				}
				e.want("Maya came", []string{"ev-1|maya@uw.example|" + owner + "|11"}, visits)
				e.survey("ev-1", "maya@uw.example")
				e.counts("ev-1", 1, 1, 1, 1)
			})
		}
	}
}

func rsvp(g GuestIn, status string) GuestIn {
	g.ApprovalStatus = &status
	return g
}

// Sam is approved on one listing and only waitlisted on the other: the registration stands
// until the listing that approved Sam takes it back.
func TestAnotherListingsWaitlistKeepsTheRegistration(t *testing.T) {
	t.Parallel()
	first, second := guest("sam@uw.example", "Sam Kim", "first-1", 0), rsvp(guest("sam@uw.example", "Sam Kim", "second-1", 0), "waitlist")
	for name, imports := range map[string][]GuestIn{"approved, then waitlisted": {first, second}, "waitlisted, then approved": {second, first}, "twice": {first, second, second}} {
		e := newPeopleEnv(t)
		for _, in := range imports {
			e.attach("ev-1", in)
		}
		e.counts("ev-1", 1, 0, 0, 0)
		if e.attach("ev-1", rsvp(first, "declined")); t.Failed() {
			t.Fatal(name)
		}
		e.counts("ev-1", 0, 0, 0, 0)
	}
}

// Whole guest lists from two listings of one event, in any order. An event has everyone who is
// registered or came by either list. Left out: a guest both listings approved and one declines,
// because only one listing's guest id is stored.
func TestTwoListingsNeverLowerEachOther(t *testing.T) {
	t.Parallel()
	type said struct {
		status  string
		checked int64
	}
	for seed := range int64(60) {
		r := rand.New(rand.NewSource(seed))
		e := newPeopleEnv(t)
		for i := range 2 { // members, who may use another address on the second listing
			e.memberCS(fmt.Sprintf("m%d", i), fmt.Sprintf("N%d", i), "Last", fmt.Sprintf("e%d@mail.example", i), "", fmt.Sprintf("home%d@mail.example", i), "2025-01-01")
		}
		lists := [2]map[int]*said{{}, {}}
		var log []string
		for step := range 12 {
			l := r.Intn(2)
			mine, other := lists[l], lists[1-l]
			var guests []GuestIn
			line := fmt.Sprintf("list %d:", l)
			for p := range 5 {
				s := mine[p]
				switch {
				case s == nil && r.Intn(2) == 0:
					continue
				case s == nil:
					s = &said{status: []string{"approved", "approved", "waitlist"}[r.Intn(3)]}
					mine[p] = s
				case r.Intn(5) > 0:
				case s.status != "approved":
					s.status = "approved"
				case other[p] == nil || other[p].status != "approved":
					s.status = "declined"
				}
				if s.status == "approved" && s.checked == 0 && r.Intn(4) == 0 {
					s.checked = int64(100 + step)
				}
				email := fmt.Sprintf("e%d@mail.example", p)
				if l == 1 && p < 2 && seed%2 == 0 {
					email = fmt.Sprintf("home%d@mail.example", p)
				}
				guests = append(guests, rsvp(guest(email, fmt.Sprintf("P%d", p), fmt.Sprintf("list%d-%d", l, p), s.checked), s.status))
				line += fmt.Sprintf(" %d=%s/%d", p, s.status, s.checked)
			}
			if len(guests) == 0 {
				continue
			}
			log = append(log, line)
			r.Shuffle(len(guests), func(i, j int) { guests[i], guests[j] = guests[j], guests[i] })
			e.attach("ev-1", guests...)
			e.merge()
			registered, came := 0, 0
			for p := range 5 {
				in, checked := false, false
				for _, list := range lists {
					if s := list[p]; s != nil {
						in, checked = in || s.status == "approved", checked || s.checked > 0
					}
				}
				if checked {
					came++
				}
				if in || checked {
					registered++
				}
			}
			if e.counts("ev-1", registered, came, 0, 0); t.Failed() {
				t.Fatalf("seed %d\n%s", seed, strings.Join(log, "\n"))
			}
		}
		e.db.Close()
	}
}
