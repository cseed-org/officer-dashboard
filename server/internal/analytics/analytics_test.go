package analytics

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var pacific = func() *time.Location {
	l, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		panic(err)
	}
	return l
}()

func TestTerms(t *testing.T) {
	for _, c := range []struct{ at, key, first, last string }{
		{"2026-01-01T00:00:00-08:00", "spring-2026", "2026-01-01", "2026-05-31"},
		{"2026-05-31T23:30:00-07:00", "spring-2026", "2026-01-01", "2026-05-31"}, // June 1 in UTC
		{"2026-06-01T00:00:00-07:00", "summer-2026", "2026-06-01", "2026-08-31"},
		{"2026-08-31T23:59:00-07:00", "summer-2026", "2026-06-01", "2026-08-31"},
		{"2026-09-01T00:00:00-07:00", "fall-2026", "2026-09-01", "2026-12-31"},
		{"2026-12-31T23:59:00-08:00", "fall-2026", "2026-09-01", "2026-12-31"},
	} {
		at, err := time.Parse(time.RFC3339, c.at)
		if err != nil {
			t.Fatal(err)
		}
		got := TermOf(at.In(pacific))
		if first, last := got.Span(pacific).Dates(); got.Key() != c.key || first != c.first || last != c.last {
			t.Errorf("%s: %s %s %s", c.at, got.Key(), first, last)
		}
		if back, ok := ParseTerm(c.key); !ok || back != got {
			t.Errorf("%s does not read back", c.key)
		}
	}
	if fall, _ := ParseTerm("fall-2025"); (fall + 1).Label() != "Spring 2026" {
		t.Error("Spring follows Fall")
	}
	for _, bad := range []string{"", "winter-2026", "fall-26", "fall-1999", "Fall 2026"} {
		if _, ok := ParseTerm(bad); ok {
			t.Errorf("%q is a term", bad)
		}
	}
}

// Somebody is a member from their join date on, that day included: at an event on April 10.
func TestMemberFromTheJoinDateOn(t *testing.T) {
	for _, c := range []struct {
		date             string
		readable, member bool
	}{
		{"2026-04-09", true, true},
		{"2026-04-10", true, true},
		{"2026-04-11", true, false},
		{"2026-04-11T01:01:00.000Z", true, true}, // 6:01 PM on the 10th, during the event
		{"2026-04-11 06:59:00", true, true},      // SQLite's own, in UTC: a minute before midnight
		{"2026-04-11T07:01:00Z", true, false},
		{"", false, true}, // nothing to go by: a member
		{"April", false, true},
		{"0026-04-10", false, true},
	} {
		start := time.Date(2026, 4, 10, 18, 0, 0, 0, pacific)
		who := PersonID{Member: true, ID: "m"}
		b := Open(Input{Now: start.AddDate(0, 1, 0), Loc: pacific, Members: []Member{{ID: "m", JoinDate: c.date}},
			Events: []Event{{ID: "e", Start: start, Status: "published"}}, Visits: []Visit{{"e", who, start}}})
		if (b.Person(who).Joined != nil) != c.readable || b.Score("e").Members.N == 1 != c.member {
			t.Errorf("%q: join date %v, members %d", c.date, b.Person(who).Joined, b.Score("e").Members.N)
		}
	}
}

// Somebody with each number of check-ins from 1 to 7, one event a day up to 60 days ago or 61.
func TestVisitBucketsAndLapsedAtTheirEdges(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, pacific)
	in := Input{Now: now, Loc: pacific}
	for i := range 8 {
		day := time.Date(2026, 10, 11-i, 18, 0, 0, 0, pacific) // i = 0 is exactly 60 days ago
		in.Events = append(in.Events, Event{ID: fmt.Sprint("e", i), Start: day, Status: "published"})
	}
	for n := 1; n <= 7; n++ {
		for i := 1; i <= n; i++ {
			in.Visits = append(in.Visits, Visit{fmt.Sprint("e", i), PersonID{ID: fmt.Sprint("p", n)}, in.Events[i].Start})
		}
	}
	for _, i := range []int{0, 1, 2} {
		in.Visits = append(in.Visits, Visit{fmt.Sprint("e", i), PersonID{ID: "recent"}, in.Events[i].Start})
	}
	for _, i := range []int{4, 5, 6} {
		in.Visits = append(in.Visits, Visit{fmt.Sprint("e", i), PersonID{ID: "away"}, in.Events[i].Start})
	}
	b := Open(in)
	for i, want := range []int{1, 1, 5, 2} { // 1 · 2 · 3, 4, 5, recent and away · 6, 7
		if got := len(b.Frequency(b.Period(3), i)); got != want {
			t.Errorf("%s visits: %d people, want %d", VisitBuckets[i].Key, got, want)
		}
	}
	lapsed := b.Lapsed()
	if len(lapsed) != 6 { // 3 to 7 and away; "recent" came 60 days ago
		t.Fatalf("%d lapsed", len(lapsed))
	}
	if lapsed[0].ID.ID != "away" {
		t.Errorf("%s comes before the one away the longest", lapsed[0].ID.ID)
	}
	for _, p := range lapsed {
		if p.ID.ID == "recent" || p.ID.ID == "p2" {
			t.Errorf("%s has not lapsed", p.ID.ID)
		}
	}
}

// The period ends today and goes back a month at a time, whatever the length of the months.
func TestPeriods(t *testing.T) {
	for _, c := range []struct {
		now         string
		months      int
		first, last string
		steps       string
	}{
		{"2026-12-12T23:30:00-08:00", 3, "2026-09-13", "2026-12-12", "2026-09-13 2026-10-01 2026-11-01 2026-12-01"}, // December 13 in UTC
		{"2026-10-31T11:00:00-07:00", 3, "2026-08-01", "2026-10-31", "2026-08-01 2026-09-01 2026-10-01"},
		{"2026-03-30T11:00:00-07:00", 2, "2026-01-31", "2026-03-30", "2026-01-31 2026-02-01 2026-03-01"}, // February has no 31st
		{"2028-02-28T11:00:00-08:00", 24, "2026-02-28", "2028-02-28", ""},
		{"2026-01-01T11:00:00-08:00", 1, "2025-12-02", "2026-01-01", "2025-12-02 2026-01-01"},
	} {
		now, err := time.Parse(time.RFC3339, c.now)
		if err != nil {
			t.Fatal(err)
		}
		b := Open(Input{Now: now, Loc: pacific})
		if first, last := b.Period(c.months).Dates(); first != c.first || last != c.last {
			t.Errorf("%s, %d months: %s to %s", c.now, c.months, first, last)
		}
		steps, at := []string{}, b.Period(c.months).From
		for _, s := range b.Steps(c.months) {
			if !s.From.Equal(at) || !s.To.After(s.From) {
				t.Errorf("%s: a gap at %s", c.now, s.From)
			}
			first, _ := s.Dates()
			steps, at = append(steps, first), s.To
		}
		if !at.Equal(b.Period(c.months).To) || c.steps != "" && strings.Join(steps, " ") != c.steps {
			t.Errorf("%s: steps %v", c.now, steps)
		}
	}
}

// A month's column holds those who joined in that calendar month: September 1 is in September,
// though a period that ends on the 12th starts on the 13th.
func TestNewMembersSitInTheMonthTheyJoined(t *testing.T) {
	in := Input{Now: time.Date(2026, 12, 12, 12, 0, 0, 0, pacific), Loc: pacific}
	for _, d := range []string{"2025-12-12", "2025-12-13", "2025-12-31", "2026-08-31", "2026-09-01", "2026-09-30", "2026-12-12"} {
		in.Members = append(in.Members, Member{ID: d, JoinDate: d})
	}
	b, got := Open(in), []string{}
	for _, s := range b.Steps(12) {
		if from, to := s.Dates(); from[:7] != to[:7] {
			t.Errorf("%s to %s is more than one month", from, to)
		}
		for _, p := range b.Joined(s) {
			from, to := s.Dates()
			if p.ID.ID[:7] != from[:7] {
				t.Errorf("joined %s, in the column of %s to %s", p.ID.ID, from, to)
			}
			got = append(got, p.ID.ID)
		}
	}
	if len(b.Steps(12)) != 13 || len(got) != 6 { // December twice, in part; not who joined before it
		t.Errorf("%d columns hold %v", len(b.Steps(12)), got)
	}
}

func TestShareNeedsTenPeople(t *testing.T) {
	if ShareOf(0, 0).Rate != nil || ShareOf(4, 9).Rate != nil {
		t.Error("a percentage of fewer than ten people")
	}
	if r := ShareOf(0, 10).Rate; r == nil || *r != 0 {
		t.Error("none of ten is a real 0%")
	}
}
