// Package analytics works out the People > Analytics figures from who checked in where and who
// joined when. It only calculates: internal/store reads the rows and internal/api serves them.
// The definitions are the approved ones (docs/api.md, People analytics).
package analytics

import (
	"fmt"
	"regexp"
	"strconv"
	"time"

	"officerdashboard/internal/luma"
)

// Term counts academic terms: three a year, so the term before is one less. Zero is no term.
// Spring is January to May, Summer June to August, Fall September to December.
type Term int

// NoTerm is the term of an event without a date.
const NoTerm Term = 0

var seasons = [3]string{"Spring", "Summer", "Fall"}
var seasonKeys = [3]string{"spring", "summer", "fall"}
var seasonShort = [3]string{"Sp", "Su", "F"}
var seasonStart = [3]time.Month{time.January, time.June, time.September}

// TermOf is the term a moment falls in, by the calendar of its own location.
func TermOf(t time.Time) Term {
	season := 2
	if t.Month() <= time.May {
		season = 0
	} else if t.Month() <= time.August {
		season = 1
	}
	return Term(t.Year()*3 + season)
}

// Key is the term in an address: fall-2026.
func (t Term) Key() string { return fmt.Sprintf("%s-%d", seasonKeys[t%3], int(t)/3) }

// Label is the term in full: Fall 2026.
func (t Term) Label() string { return fmt.Sprintf("%s %d", seasons[t%3], int(t)/3) }

// Short is the term under a bar: F26.
func (t Term) Short() string { return fmt.Sprintf("%s%02d", seasonShort[t%3], int(t)/3%100) }

// Start is the term's first moment.
func (t Term) Start(loc *time.Location) time.Time {
	return time.Date(int(t)/3, seasonStart[t%3], 1, 0, 0, 0, 0, loc)
}

// Span is the term's first moment to the next term's.
func (t Term) Span(loc *time.Location) Span { return Span{t.Start(loc), (t + 1).Start(loc)} }

// Span is a stretch of time that starts with From and ends before To.
type Span struct{ From, To time.Time }

// Has: the moment is in the span.
func (s Span) Has(t time.Time) bool { return !t.Before(s.From) && t.Before(s.To) }

// Dates are the span's first and last dates.
func (s Span) Dates() (first, last string) {
	return s.From.Format(time.DateOnly), s.To.AddDate(0, 0, -1).Format(time.DateOnly)
}

// LastDay is the term's last date.
func (t Term) LastDay() string {
	return (t + 1).Start(time.UTC).AddDate(0, 0, -1).Format(time.DateOnly)
}

var termKey = regexp.MustCompile(`^(spring|summer|fall)-(20\d\d)$`)

// ParseTerm reads a Key.
func ParseTerm(s string) (Term, bool) {
	m := termKey.FindStringSubmatch(s)
	if m == nil {
		return NoTerm, false
	}
	year, _ := strconv.Atoi(m[2])
	for i, k := range seasonKeys {
		if k == m[1] {
			return Term(year*3 + i), true
		}
	}
	return NoTerm, false
}

// Joined is when a member joined. D1 holds a date or a moment.
type Joined struct{ At time.Time }

// ParseJoined reads a join_date. A date no club could have (a typing error) is no date.
func ParseJoined(s string, loc *time.Location) (Joined, bool) {
	j := Joined{}
	var err error
	if j.At, err = time.ParseInLocation(time.DateOnly, s, loc); err == nil {
		return j, plausible(j.At)
	}
	if j.At, err = luma.ParseInstant(s); err == nil {
		j.At = j.At.In(loc)
	} else if j.At, err = time.ParseInLocation(time.DateTime, s, time.UTC); err == nil { // SQLite's own
		j.At = j.At.In(loc)
	}
	return j, err == nil && plausible(j.At)
}

func plausible(t time.Time) bool { return t.Year() >= 2000 && t.Year() < 2100 }
