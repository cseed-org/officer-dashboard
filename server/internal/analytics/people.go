package analytics

import (
	"cmp"
	"slices"
	"time"
)

// The thresholds of the approved definitions.
const (
	LapsedVisits = 3    // a regular has this many check-ins
	LapsedDays   = 60   // and has lapsed with none in this many days
	ShowUpLine   = 0.72 // 1 minus the 28% median no-show rate of free events
	// MinForRate is the fewest people a percentage is given for: below it, only the counts.
	MinForRate = 10
	// DefaultMonths is the period the page opens on; officers change it a month at a time.
	DefaultMonths = 3
	MaxMonths     = 24
)

// PersonID names a person: a member by D1 person_id, or an attendee by attendees.id.
type PersonID struct {
	Member bool
	ID     string
}

// Event is an event as the figures need it.
type Event struct {
	ID, Name, StartsAt, Status string
	Start                      time.Time // zero without a date
}

// Visit is one check-in. Nobody's (an empty ID) is a person deleted for good: it counts in
// the event's totals and is nobody in every other figure.
type Visit struct {
	EventID   string
	Person    PersonID
	CheckedIn time.Time
}

// Member is a current member. Removed members are not in the directory, so not here.
type Member struct {
	ID, Name, JoinDate string
}

// Input is everything the figures are worked out from.
type Input struct {
	Now     time.Time
	Loc     *time.Location
	Events  []Event
	Visits  []Visit
	Members []Member
	// LeaveOut are the people the "Leave out officers" switch takes out of every figure.
	LeaveOut map[PersonID]bool
}

// Attended is one of a person's check-ins.
type Attended struct {
	EventID string
	When    time.Time // the event's start, or the check-in at an event without a date
	In      time.Time // the check-in
	Term    Term      // NoTerm at an event without a date
}

// Person is somebody with a check-in, a membership or both.
type Person struct {
	ID PersonID
	// Past: a member who was removed or has left the directory. Their visits still happened, so
	// they count as a member in attendance, unnamed. They are in no growth figure.
	Past     bool
	Name     string // members only
	Joined   *Joined
	Attended []Attended // oldest first
	visits   int
}

// In counts a person's check-ins at events in a span. Those at events without a date are in none.
func (p *Person) In(s Span) int {
	n := 0
	for _, a := range p.Attended {
		if a.Term != NoTerm && s.Has(a.When) {
			n++
		}
	}
	return n
}

func (p *Person) current() bool { return p.ID.Member && !p.Past }

// MemberBy: a member before a moment. Somebody is a member from their join date on, that day
// included, and was a guest until then. Without a join date to go by, a member always was one.
func (p *Person) MemberBy(end time.Time) bool {
	return p.ID.Member && (p.Joined == nil || p.Joined.At.Before(end))
}

// Book is the input sorted by person.
type Book struct {
	Input
	People  []*Person
	byID    map[PersonID]*Person
	events  map[string]*Event
	checked map[string][]*Person // who checked in at each event; nil is a deleted person
	Erased  int                  // check-ins of deleted people
	Undated int                  // check-ins at events without a date: in no term
	NoDate  int                  // members whose join date can't be read, or has yet to come
	Current Term
	end     time.Time // the end of today, where every period ends
}

// Open sorts the input.
func Open(in Input) *Book {
	b := &Book{Input: in, byID: make(map[PersonID]*Person, len(in.Members)), events: make(map[string]*Event, len(in.Events)), checked: make(map[string][]*Person, len(in.Events)), Current: TermOf(in.Now.In(in.Loc))}
	b.end = b.ago(0)
	for i := range in.Events {
		e := &b.Events[i]
		b.events[e.ID] = e
	}
	people, joined := make([]Person, len(in.Members)), make([]Joined, len(in.Members))
	b.People = make([]*Person, 0, len(in.Members))
	for i, m := range in.Members {
		id := PersonID{true, m.ID}
		if in.LeaveOut[id] {
			continue
		}
		p := &people[i]
		p.ID, p.Name = id, m.Name
		if j, ok := ParseJoined(m.JoinDate, in.Loc); ok && j.At.Before(b.end) {
			joined[i] = j
			p.Joined = &joined[i]
		} else {
			b.NoDate++
		}
		b.byID[id] = p
		b.People = append(b.People, p)
	}
	b.checkIns(in)
	for _, p := range b.People {
		slices.SortFunc(p.Attended, func(x, y Attended) int {
			return cmp.Or(x.When.Compare(y.When), x.In.Compare(y.In), cmp.Compare(x.EventID, y.EventID))
		})
	}
	return b
}

// checkIns gives every check-in to its event and its person. It counts each person's first, so that
// all of them fit in one list that is made once.
func (b *Book) checkIns(in Input) {
	who := make([]*Person, len(in.Visits)) // nil for a check-in that is nobody's here
	for i, v := range in.Visits {
		e := b.events[v.EventID]
		if e == nil || in.LeaveOut[v.Person] {
			continue
		}
		if v.Person.ID == "" {
			b.Erased++
			b.checked[e.ID] = append(b.checked[e.ID], nil)
			continue
		}
		p := b.byID[v.Person]
		if p == nil {
			p = &Person{ID: v.Person, Past: v.Person.Member}
			b.byID[v.Person] = p
			b.People = append(b.People, p)
		}
		b.checked[e.ID] = append(b.checked[e.ID], p)
		who[i] = p
		p.visits++
	}
	all, terms := make([]Attended, len(in.Visits)), make(map[*Event]Term, len(in.Events))
	for _, p := range b.People {
		p.Attended, all = all[:0:p.visits], all[p.visits:]
	}
	for i := range in.Events {
		terms[&b.Events[i]] = b.TermOf(&b.Events[i])
	}
	for i, v := range in.Visits {
		p := who[i]
		if p == nil {
			continue
		}
		e := b.events[v.EventID]
		a := Attended{EventID: e.ID, When: e.Start, In: v.CheckedIn, Term: terms[e]}
		if a.Term == NoTerm {
			a.When = v.CheckedIn
			b.Undated++
		}
		p.Attended = append(p.Attended, a)
	}
}

// TermOf is an event's term: its start date in the club's time zone.
func (b *Book) TermOf(e *Event) Term {
	if e.Start.IsZero() {
		return NoTerm
	}
	return TermOf(e.Start.In(b.Loc))
}

// Happened: an event that has started and was not a draft or cancelled, or that somebody
// checked in to.
func (b *Book) Happened(e *Event) bool {
	if len(b.checked[e.ID]) > 0 {
		return true
	}
	return !e.Start.IsZero() && !e.Start.After(b.Now) && e.Status != "draft" && e.Status != "cancelled"
}

// ago is the end of today, months earlier. A day the month doesn't have is its last one.
func (b *Book) ago(months int) time.Time {
	y, m, d := b.Now.In(b.Loc).Date()
	end := time.Date(y, m, d+1, 0, 0, 0, 0, b.Loc)
	first := time.Date(end.Year(), end.Month()-time.Month(months), 1, 0, 0, 0, 0, b.Loc)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(end.Day(), last)-1)
}

// Period is the last so many months, up to and with today.
func (b *Book) Period(months int) Span { return Span{b.ago(months), b.end} }

// Steps are the calendar months a period touches, oldest first. The first starts with the period
// and the last ends with it, so either can be part of a month.
func (b *Book) Steps(months int) []Span {
	out, s := []Span{}, b.Period(months)
	for from := s.From; from.Before(s.To); {
		to := time.Date(from.Year(), from.Month()+1, 1, 0, 0, 0, 0, b.Loc)
		if to.After(s.To) {
			to = s.To
		}
		out = append(out, Span{from, to})
		from = to
	}
	return out
}

// Terms are the terms a period touches, oldest first, up to the current one.
func (b *Book) Terms(s Span) []Term {
	out := []Term{}
	for t := TermOf(s.From); t <= b.Current; t++ {
		out = append(out, t)
	}
	return out
}

// Split counts members and attendees.
type Split struct{ Members, Attendees int }

// Total is both.
func (s Split) Total() int { return s.Members + s.Attendees }

// SplitBy counts who of the people were members before a moment, and who were not.
func SplitBy(people []*Person, end time.Time) Split {
	var s Split
	for _, p := range people {
		if p.MemberBy(end) {
			s.Members++
		} else {
			s.Attendees++
		}
	}
	return s
}

func (b *Book) where(keep func(*Person) bool) []*Person {
	out := []*Person{}
	for _, p := range b.People {
		if keep(p) {
			out = append(out, p)
		}
	}
	return out
}

// Share is part of a whole. Rate is nil with nothing to count, or too few to give a share for.
type Share struct {
	Of, N int
	Rate  *float64
}

// ShareOf is n of a whole.
func ShareOf(n, of int) Share {
	s := Share{Of: of, N: n}
	if of >= MinForRate {
		r := float64(n) / float64(of)
		s.Rate = &r
	}
	return s
}

// ─── attendance and retention ───

// Active: the distinct people with a check-in at an event in the span, a term or the period.
func (b *Book) Active(s Span) []*Person {
	return b.where(func(p *Person) bool { return p.In(s) > 0 })
}

// Returned: the people who came in the term before, by whether they came in this one too.
func (b *Book) Returned(t Term, back bool) []*Person {
	before, now := (t - 1).Span(b.Loc), t.Span(b.Loc)
	return b.where(func(p *Person) bool { return p.In(before) > 0 && (p.In(now) > 0) == back })
}

// Retention is term-to-term retention, for everyone and for those who were members in the term before.
func (b *Book) Retention(t Term) (members, everyone Share) {
	joined := t.Start(b.Loc)
	back, gone := SplitBy(b.Returned(t, true), joined), SplitBy(b.Returned(t, false), joined)
	return ShareOf(back.Members, back.Members+gone.Members), ShareOf(back.Total(), back.Total()+gone.Total())
}

// VisitBuckets are the visit-frequency groups: 1, 2, 3 to 5, and 6 or more check-ins.
var VisitBuckets = []struct {
	Key      string
	Min, Max int
}{{"1", 1, 1}, {"2", 2, 2}, {"3-5", 3, 5}, {"6+", 6, 1 << 30}}

// Frequency: the people with that many check-ins in the span.
func (b *Book) Frequency(s Span, bucket int) []*Person {
	v := VisitBuckets[bucket]
	return b.where(func(p *Person) bool { n := p.In(s); return n >= v.Min && n <= v.Max })
}

// Lapsed regulars: 3 or more check-ins ever and none in the last 60 days, the longest
// away first. People who were removed are nobody to follow up, so they are left out.
func (b *Book) Lapsed() []*Person {
	since := b.Now.In(b.Loc).AddDate(0, 0, -LapsedDays).Format(time.DateOnly)
	out := b.where(func(p *Person) bool {
		return !p.Past && len(p.Attended) >= LapsedVisits && p.last().When.In(b.Loc).Format(time.DateOnly) < since
	})
	slices.SortStableFunc(out, func(x, y *Person) int {
		return cmp.Or(x.last().When.Compare(y.last().When), cmp.Compare(x.ID.ID, y.ID.ID))
	})
	return out
}

func (p *Person) last() Attended { return p.Attended[len(p.Attended)-1] }

// ─── membership growth: current members only ───

// Joined: the members who joined in the span.
func (b *Book) Joined(s Span) []*Person {
	return b.where(func(p *Person) bool { return p.current() && p.Joined != nil && s.Has(p.Joined.At) })
}

// Directory is the current members.
func (b *Book) Directory() []*Person { return b.where((*Person).current) }

// NeverCame: the current members with no check-in at all.
func (b *Book) NeverCame() []*Person {
	return b.where(func(p *Person) bool { return p.current() && len(p.Attended) == 0 })
}

// ─── events ───

// Score is an event's attendance: the check-ins, and who they were.
type Score struct {
	Attended    int
	FirstTimers int
	Members     Share // who were members that day, of the check-ins, deleted people aside
}

// Score works out an event's attendance.
func (b *Book) Score(eventID string) Score {
	s := Score{Attended: len(b.checked[eventID]), FirstTimers: len(b.FirstTimers(eventID))}
	who := SplitBy(b.CheckedIn(eventID), b.DayAfter(eventID))
	s.Members = ShareOf(who.Members, who.Total())
	return s
}

// DayAfter is the end of an event's day. For one without a date it is the end of today.
func (b *Book) DayAfter(eventID string) time.Time {
	e := b.events[eventID]
	if e == nil || e.Start.IsZero() {
		return b.end
	}
	y, m, d := e.Start.In(b.Loc).Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, b.Loc)
}

// CheckedIn are the people who checked in at an event; FirstTimers those on their first visit.
func (b *Book) CheckedIn(eventID string) []*Person {
	return slices.DeleteFunc(slices.Clone(b.checked[eventID]), func(p *Person) bool { return p == nil })
}

// FirstTimers: the event was their first check-in.
func (b *Book) FirstTimers(eventID string) []*Person {
	return slices.DeleteFunc(b.CheckedIn(eventID), func(p *Person) bool { return p.Attended[0].EventID != eventID })
}

// Person finds somebody, or makes an entry for a guest who never checked in.
func (b *Book) Person(id PersonID) *Person {
	if p := b.byID[id]; p != nil {
		return p
	}
	return &Person{ID: id, Past: id.Member}
}

// PastEvents are the span's events that happened, oldest first.
func (b *Book) PastEvents(s Span) []*Event {
	out := []*Event{}
	for i := range b.Events {
		if e := &b.Events[i]; !e.Start.IsZero() && s.Has(e.Start) && b.Happened(e) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(x, y *Event) int { return cmp.Or(x.Start.Compare(y.Start), cmp.Compare(x.ID, y.ID)) })
	return out
}
