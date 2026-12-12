package analytics

import (
	"fmt"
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
	for _, c := range []struct{ at, key, short, last string }{
		{"2026-01-01T00:00:00-08:00", "spring-2026", "Sp26", "2026-05-31"},
		{"2026-05-31T23:30:00-07:00", "spring-2026", "Sp26", "2026-05-31"}, // June 1 in UTC
		{"2026-06-01T00:00:00-07:00", "summer-2026", "Su26", "2026-08-31"},
		{"2026-08-31T23:59:00-07:00", "summer-2026", "Su26", "2026-08-31"},
		{"2026-09-01T00:00:00-07:00", "fall-2026", "F26", "2026-12-31"},
		{"2026-12-31T23:59:00-08:00", "fall-2026", "F26", "2026-12-31"},
	} {
		at, err := time.Parse(time.RFC3339, c.at)
		if err != nil {
			t.Fatal(err)
		}
		got := TermOf(at.In(pacific))
		if got.Key() != c.key || got.Short() != c.short || got.LastDay() != c.last {
			t.Errorf("%s: %s %s %s", c.at, got.Key(), got.Short(), got.LastDay())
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

func TestJoinDates(t *testing.T) {
	visit := time.Date(2026, 4, 10, 18, 0, 0, 0, pacific)
	for _, c := range []struct {
		date      string
		ok, after bool
	}{
		{"2026-04-09", true, false},
		{"2026-04-10", true, true}, // only a date: they signed up at the event
		{"2026-04-11", true, true},
		{"2026-04-11T00:59:00Z", true, false}, // 5:59 PM the day of the event
		{"2026-04-11T01:01:00.000Z", true, true},
		{"2026-04-11 01:01:00", true, true}, // SQLite's own, in UTC
		{"", false, false},
		{"April", false, false},
		{"0026-04-10", false, false},
	} {
		j, ok := ParseJoined(c.date, pacific)
		if ok != c.ok || ok && j.After(visit) != c.after {
			t.Errorf("%q: read %v, after %v", c.date, ok, ok && j.After(visit))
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
	b := Open(in)
	fall, _ := ParseTerm("fall-2026")
	for i, want := range []int{1, 1, 4, 2} { // 1 · 2 · 3, 4, 5 and recent · 6, 7
		if got := len(b.Frequency(fall, i)); got != want {
			t.Errorf("%s visits: %d people, want %d", VisitBuckets[i].Key, got, want)
		}
	}
	lapsed := b.Lapsed()
	if len(lapsed) != 5 { // 3 to 7; "recent" came 60 days ago
		t.Fatalf("%d lapsed", len(lapsed))
	}
	for _, p := range lapsed {
		if p.ID.ID == "recent" || p.ID.ID == "p2" {
			t.Errorf("%s has not lapsed", p.ID.ID)
		}
	}
}

func TestShareNeedsFivePeople(t *testing.T) {
	if share(0, 0).Rate != nil || share(2, 4).Rate != nil {
		t.Error("a share of fewer than five people")
	}
	if r := share(0, 5).Rate; r == nil || *r != 0 {
		t.Error("none of five is a real 0%")
	}
}
