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
	// MinForRate is the fewest people a share is given for: below it, only the counts.
	MinForRate = 5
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
}

func (p *Person) in(t Term) int {
	n := 0
	for _, a := range p.Attended {
		if a.Term == t {
			n++
		}
	}
	return n
}

func (p *Person) current() bool { return p.ID.Member && !p.Past }

// Book is the input sorted by person.
type Book struct {
	Input
	People  []*Person
	byID    map[PersonID]*Person
	events  map[string]*Event
	checked map[string][]*Person // who checked in at each event; nil is a deleted person
	Erased  int                  // check-ins of deleted people
	Undated int                  // check-ins at events without a date: in no term
	NoDate  int                  // members whose join date can't be read
	First   Term                 // the earliest term with a check-in, a past event or a new member
	Current Term
}

// Open sorts the input.
func Open(in Input) *Book {
	b := &Book{Input: in, byID: map[PersonID]*Person{}, events: map[string]*Event{}, checked: map[string][]*Person{}, Current: TermOf(in.Now.In(in.Loc))}
	b.First = b.Current
	for i := range in.Events {
		e := &b.Events[i]
		b.events[e.ID] = e
	}
	for _, m := range in.Members {
		id := PersonID{true, m.ID}
		if in.LeaveOut[id] {
			continue
		}
		p := &Person{ID: id, Name: m.Name}
		if j, ok := ParseJoined(m.JoinDate, in.Loc); ok {
			p.Joined = &j
			b.First = min(b.First, TermOf(j.At))
		} else {
			b.NoDate++
		}
		b.byID[id] = p
		b.People = append(b.People, p)
	}
	for _, v := range in.Visits {
		e := b.events[v.EventID]
		if e == nil || in.LeaveOut[v.Person] {
			continue
		}
		if v.Person.ID == "" {
			b.Erased++
			b.checked[v.EventID] = append(b.checked[v.EventID], nil)
			continue
		}
		p := b.byID[v.Person]
		if p == nil {
			p = &Person{ID: v.Person, Past: v.Person.Member}
			b.byID[v.Person] = p
			b.People = append(b.People, p)
		}
		a := Attended{EventID: e.ID, When: e.Start, In: v.CheckedIn, Term: b.TermOf(e)}
		if a.Term == NoTerm {
			a.When = v.CheckedIn
			b.Undated++
		}
		p.Attended = append(p.Attended, a)
		b.checked[e.ID] = append(b.checked[e.ID], p)
	}
	for _, p := range b.People {
		slices.SortFunc(p.Attended, func(x, y Attended) int {
			return cmp.Or(x.When.Compare(y.When), x.In.Compare(y.In), cmp.Compare(x.EventID, y.EventID))
		})
	}
	for i := range b.Events {
		if e := &b.Events[i]; b.Happened(e) && b.TermOf(e) != NoTerm {
			b.First = min(b.First, b.TermOf(e))
		}
	}
	return b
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

// Terms are the terms to choose from, oldest first, up to the current one.
func (b *Book) Terms() []Term {
	out := []Term{}
	for t := b.First; t <= b.Current; t++ {
		out = append(out, t)
	}
	return out
}

// Split counts members and attendees.
type Split struct{ Members, Attendees int }

// Total is both.
func (s Split) Total() int { return s.Members + s.Attendees }

func split(people []*Person) Split {
	var s Split
	for _, p := range people {
		if p.ID.Member {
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

func share(n, of int) Share {
	s := Share{Of: of, N: n}
	if of >= MinForRate {
		r := float64(n) / float64(of)
		s.Rate = &r
	}
	return s
}

// ─── attendance and retention ───

// Active: the distinct people with a check-in at an event in the term.
func (b *Book) Active(t Term) []*Person {
	return b.where(func(p *Person) bool { return p.in(t) > 0 })
}

// Returned: the people who came in the term before, by whether they came in this one too.
func (b *Book) Returned(t Term, back bool) []*Person {
	return b.where(func(p *Person) bool { return p.in(t-1) > 0 && (p.in(t) > 0) == back })
}

// Retention is term-to-term retention, for members and for everyone.
func (b *Book) Retention(t Term) (members, everyone Share) {
	back, gone := split(b.Returned(t, true)), split(b.Returned(t, false))
	return share(back.Members, back.Members+gone.Members), share(back.Total(), back.Total()+gone.Total())
}

// VisitBuckets are the visit-frequency groups: 1, 2, 3 to 5, and 6 or more check-ins.
var VisitBuckets = []struct {
	Key      string
	Min, Max int
}{{"1", 1, 1}, {"2", 2, 2}, {"3-5", 3, 5}, {"6+", 6, 1 << 30}}

// Frequency: the people with that many check-ins in the term.
func (b *Book) Frequency(t Term, bucket int) []*Person {
	v := VisitBuckets[bucket]
	return b.where(func(p *Person) bool { n := p.in(t); return n >= v.Min && n <= v.Max })
}

// Lapsed regulars: 3 or more check-ins ever and none in the last 60 days, the most recently
// seen first. People who were removed are nobody to follow up, so they are left out.
func (b *Book) Lapsed() []*Person {
	since := b.Now.In(b.Loc).AddDate(0, 0, -LapsedDays).Format(time.DateOnly)
	out := b.where(func(p *Person) bool {
		return !p.Past && len(p.Attended) >= LapsedVisits && p.last().When.In(b.Loc).Format(time.DateOnly) < since
	})
	slices.SortStableFunc(out, func(x, y *Person) int {
		return cmp.Or(y.last().When.Compare(x.last().When), cmp.Compare(x.ID.ID, y.ID.ID))
	})
	return out
}

func (p *Person) last() Attended { return p.Attended[len(p.Attended)-1] }

// ─── membership growth: current members only ───

// Joined: the members who joined in the term.
func (b *Book) Joined(t Term) []*Person {
	return b.where(func(p *Person) bool { return p.current() && p.Joined != nil && TermOf(p.Joined.At) == t })
}

// MembersBy: the members who had joined by the end of the term.
func (b *Book) MembersBy(t Term) []*Person {
	return b.where(func(p *Person) bool { return p.current() && p.Joined != nil && TermOf(p.Joined.At) <= t })
}

// CameFirst: the members who joined in the term after a check-in.
func (b *Book) CameFirst(t Term) []*Person {
	return slices.DeleteFunc(b.Joined(t), func(p *Person) bool { return !p.joinedAfterVisit() })
}

func (p *Person) joinedAfterVisit() bool {
	return len(p.Attended) > 0 && p.Joined != nil && p.Joined.After(p.Attended[0].In)
}

// What became of somebody whose first check-in was in a term.
const (
	BecameMember = "joined"  // joined after it, by the end of the next term
	WasMember    = "already" // was a member before it
	NotMember    = "not"     // has not joined, or joined later than that
)

// Cohort: the people whose first check-in was in the term, or those of one outcome ("" is all).
// Removed members are in no growth figure, so not here either.
func (b *Book) Cohort(t Term, outcome string) []*Person {
	return b.where(func(p *Person) bool {
		return !p.Past && len(p.Attended) > 0 && p.Attended[0].Term == t && (outcome == "" || p.outcome(t) == outcome)
	})
}

func (p *Person) outcome(t Term) string {
	switch {
	case !p.ID.Member || p.Joined == nil:
		return NotMember
	case !p.joinedAfterVisit():
		return WasMember
	case TermOf(p.Joined.At) <= t+1:
		return BecameMember
	}
	return NotMember
}

// Conversion is attendee to member: of everyone whose first check-in was in the term, the share
// who then joined by the end of the next term. Open until that term is over.
func (b *Book) Conversion(t Term) (s Share, already int, open bool) {
	return share(len(b.Cohort(t, BecameMember)), len(b.Cohort(t, ""))), len(b.Cohort(t, WasMember)), b.Current <= t+1
}

// Directory is the current members.
func (b *Book) Directory() []*Person { return b.where((*Person).current) }

// NeverCame: the current members with no check-in at all.
func (b *Book) NeverCame() []*Person {
	return b.where(func(p *Person) bool { return p.current() && len(p.Attended) == 0 })
}

// JoinTerm is the term a member joined, or NoTerm.
func (p *Person) JoinTerm() Term {
	if p.Joined == nil {
		return NoTerm
	}
	return TermOf(p.Joined.At)
}

// ─── events ───

// Score is an event's attendance: the check-ins, and who they were.
type Score struct {
	Attended    int
	FirstTimers int
	MemberShare *float64 // of the check-ins, deleted people aside; nil without any
}

// Score works out an event's attendance.
func (b *Book) Score(eventID string) Score {
	s := Score{Attended: len(b.checked[eventID])}
	known, members := 0, 0
	for _, p := range b.checked[eventID] {
		if p == nil {
			continue
		}
		known++
		if p.ID.Member {
			members++
		}
		if p.Attended[0].EventID == eventID {
			s.FirstTimers++
		}
	}
	if known > 0 {
		v := float64(members) / float64(known)
		s.MemberShare = &v
	}
	return s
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

// PastEvents are the events with a date that happened, oldest first.
func (b *Book) PastEvents() []*Event {
	out := []*Event{}
	for i := range b.Events {
		if e := &b.Events[i]; !e.Start.IsZero() && b.Happened(e) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(x, y *Event) int { return cmp.Or(x.Start.Compare(y.Start), cmp.Compare(x.ID, y.ID)) })
	return out
}
