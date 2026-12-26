package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/analytics"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// People > Analytics: three read-only parts and the list of people behind each number. Every
// officer sees all of it (docs/api.md, People analytics). Each request reads whole sets in a
// fixed number of queries and works the figures out in internal/analytics.

// AnalyticsScopeDTO is what a part covers and what it can't know.
type AnalyticsScopeDTO struct {
	// The period: so many months, from its first date to today.
	Months      int    `json:"months"`
	From        string `json:"from"`
	To          string `json:"to"`
	CurrentTerm string `json:"currentTerm"`
	// MinPeople is the fewest people a percentage is given for.
	MinPeople int `json:"minPeople"`
	// OfficersLeftOut is how many officers the switch left out; null while it is off.
	OfficersLeftOut *int `json:"officersLeftOut"`
	// Events are the period's past events, and CheckedIn those with a check-in.
	Events    int `json:"events"`
	CheckedIn int `json:"checkedIn"`
	// FirstCheckInOn is the date of the earliest visit the dashboard has; null without any.
	FirstCheckInOn *string `json:"firstCheckInOn"`
	// PendingMatches are attendees who may be a member until an officer decides.
	PendingMatches int `json:"pendingMatches"`
	// ErasedCheckIns belong to deleted people: in event totals, in no figure about people.
	ErasedCheckIns int `json:"erasedCheckIns"`
	// UndatedCheckIns are at events without a date, so in no term and no period.
	UndatedCheckIns int `json:"undatedCheckIns"`
}

// AnalyticsShareDTO is n of a whole. Rate is null with fewer than 10 people to count.
type AnalyticsShareDTO struct {
	N    int      `json:"n"`
	Of   int      `json:"of"`
	Rate *float64 `json:"rate"`
}

// AnalyticsPersonDTO is a person in a list behind a number.
type AnalyticsPersonDTO struct {
	Kind string `json:"kind"` // member | attendee
	ID   string `json:"id"`
	Name string `json:"name"`
	// Visits are all their check-ins, VisitsThen those in the list's own period or term.
	Visits     int     `json:"visits"`
	VisitsThen int     `json:"visitsThen"`
	LastVisit  *string `json:"lastVisit"`
	JoinedOn   *string `json:"joinedOn"`
	// MayBeMember: an attendee whose name match waits for an officer.
	MayBeMember bool `json:"mayBeMember"`
	// PotentialAlum is null for people who may not mark one, and for attendees.
	PotentialAlum *bool `json:"potentialAlum"`
}

type analyticsView struct {
	c       *Ctx
	q       *store.Queries
	book    *analytics.Book
	months  int
	period  analytics.Span
	left    *int
	pending map[string]bool
	emails  map[string]analytics.PersonID // the addresses of every officer account
	members map[string]store.OfficerMatch // which member each officer account is
	users   []store.User
}

type analyticsQuery struct {
	months   int
	officers bool // leave them out
}

// analyticsQuery lets officers in and reads the page's filters; more reads a part's own.
func (c *Ctx) analyticsQuery(more func(r *validate.Reader)) (f analyticsQuery, err error) {
	if _, err = c.officer(); err != nil {
		return f, err
	}
	err = c.query(func(r *validate.Reader) {
		f.months = int(r.Int("months", validate.I{Min: validate.Lo(1), Max: validate.Lo(analytics.MaxMonths), HasDef: true, Def: analytics.DefaultMonths}).V)
		f.officers = r.Str("officers", validate.S{Enum: []string{"out"}}).V == "out"
		if more != nil {
			more(r)
		}
	})
	return f, err
}

// analyticsView reads what every part needs, from one moment of the database.
func (c *Ctx) analyticsView(f analyticsQuery, fn func(v *analyticsView) (any, error)) error {
	ctx := c.Context()
	tx, err := c.S.db.R.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v := &analyticsView{c: c, q: store.On(tx)}
	in, err := v.q.AnalyticsInput(ctx)
	if err != nil {
		return err
	}
	in.Now, in.Loc = c.S.now(), c.S.clubLocation(ctx, v.q)
	if v.users, err = v.q.Users(ctx); err != nil {
		return err
	}
	if v.emails, err = v.officerPeople(ctx); err != nil {
		return err
	}
	if v.members, err = c.officerMatches(ctx, v.q, v.users); err != nil {
		return err
	}
	if f.officers {
		in.LeaveOut = map[analytics.PersonID]bool{}
		// An officer can be two people here, a member and an attendee by another address.
		n := 0
		for i := range v.users {
			if u := &v.users[i]; u.Active {
				p := v.personOfUser(u)
				found := p.ID != ""
				if p.Member {
					in.LeaveOut[p] = true
				}
				for _, e := range store.OfficerEmails(*u) {
					if p, ok := v.emails[e]; ok && !p.Member {
						in.LeaveOut[p], found = true, true
					}
				}
				if found {
					n++
				}
			}
		}
		v.left = &n
	}
	if v.pending, err = v.q.PendingMatches(ctx); err != nil {
		return err
	}
	v.book, v.months = analytics.Open(in), f.months
	v.period = v.book.Period(f.months)
	out, err := fn(v)
	if err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, out)
	return nil
}

func (v *analyticsView) officerPeople(ctx context.Context) (map[string]analytics.PersonID, error) {
	all := []string{}
	for i := range v.users {
		all = append(all, store.OfficerEmails(v.users[i])...)
	}
	return v.peopleByEmail(ctx, all, v.q.ConfirmedMembers)
}

// peopleByEmail finds whose addresses these are: a member's, or else the attendee's who has it
// (the person_events rule). confirmed reads which of them an officer confirmed for a member.
func (v *analyticsView) peopleByEmail(ctx context.Context, emails []string, confirmed func(context.Context, []string) (map[string]string, error)) (map[string]analytics.PersonID, error) {
	members, err := v.c.cachedMemberEmails(ctx, v.q)
	if err != nil {
		return nil, err
	}
	aliases, err := confirmed(ctx, emails)
	if err != nil {
		return nil, err
	}
	attendees, err := v.q.AttendeesWithEmail(ctx, emails)
	if err != nil {
		return nil, err
	}
	out := map[string]analytics.PersonID{}
	for _, e := range emails {
		if id, ok := members[e]; ok {
			out[e] = analytics.PersonID{Member: true, ID: id}
		} else if id, ok := aliases[e]; ok {
			out[e] = analytics.PersonID{Member: true, ID: id}
		} else if id, ok := attendees[e]; ok {
			out[e] = analytics.PersonID{ID: id}
		}
	}
	return out, nil
}

func (v *analyticsView) scope() AnalyticsScopeDTO {
	b := v.book
	s := AnalyticsScopeDTO{Months: v.months, CurrentTerm: b.Current.Key(), MinPeople: analytics.MinForRate, OfficersLeftOut: v.left, ErasedCheckIns: b.Erased, UndatedCheckIns: b.Undated}
	s.From, s.To = v.period.Dates()
	for _, e := range b.PastEvents(v.period) {
		s.Events++
		if b.Score(e.ID).Attended > 0 {
			s.CheckedIn++
		}
	}
	var first time.Time
	for _, p := range b.People {
		if len(p.Attended) > 0 {
			if when := p.Attended[0].When; first.IsZero() || when.Before(first) {
				first = when
			}
		}
		if !p.ID.Member && v.pending[p.ID.ID] {
			s.PendingMatches++
		}
	}
	if !first.IsZero() {
		s.FirstCheckInOn = strPtr(first.In(b.Loc).Format(time.DateOnly))
	}
	return s
}

func shareDTO(s analytics.Share) AnalyticsShareDTO {
	return AnalyticsShareDTO{N: s.N, Of: s.Of, Rate: s.Rate}
}

// countKinds counts who were members by a moment, and who were not.
func countKinds(people []*analytics.Person, by time.Time) map[string]any {
	n := analytics.SplitBy(people, by)
	return map[string]any{"members": n.Members, "attendees": n.Attendees}
}

const lapsedShown = 5

func (c *Ctx) analyticsAttendance() error {
	f, err := c.analyticsQuery(nil)
	if err != nil {
		return err
	}
	return c.analyticsView(f, func(v *analyticsView) (any, error) {
		b := v.book
		terms := []map[string]any{}
		for _, t := range b.Terms(v.period) {
			row := countKinds(b.Active(t.Span(b.Loc)), t.Span(b.Loc).To)
			members, everyone := b.Retention(t)
			row["term"], row["from"] = t.Key(), (t - 1).Key()
			row["returned"] = map[string]any{"members": shareDTO(members), "everyone": shareDTO(everyone)}
			terms = append(terms, row)
		}
		frequency := []map[string]any{}
		for i, bucket := range analytics.VisitBuckets {
			row := countKinds(b.Frequency(v.period, i), v.period.To)
			row["visits"] = bucket.Key
			frequency = append(frequency, row)
		}
		lapsed := b.Lapsed()
		people, err := v.people(c.Context(), lapsed[:min(lapsedShown, len(lapsed))], v.period)
		if err != nil {
			return nil, err
		}
		return map[string]any{"scope": v.scope(), "active": countKinds(b.Active(v.period), v.period.To), "terms": terms, "frequency": frequency, "lapsed": map[string]any{"total": len(lapsed), "people": people}}, nil
	})
}

func (c *Ctx) analyticsGrowth() error {
	f, err := c.analyticsQuery(nil)
	if err != nil {
		return err
	}
	return c.analyticsView(f, func(v *analyticsView) (any, error) {
		b := v.book
		never, undated := b.NeverCame(), 0
		for _, p := range never {
			if p.Joined == nil {
				undated++
			}
		}
		months, total := []map[string]any{}, len(b.Joined(analytics.Span{To: v.period.From}))
		for _, s := range b.Steps(v.months) {
			joined := b.Joined(s)
			total += len(joined)
			from, to := s.Dates()
			months = append(months, map[string]any{"from": from, "to": to, "newMembers": len(joined), "members": total, "neverCame": len(joinedIn(never, s))})
		}
		_, msg, err := v.q.SyncStatus(c.Context(), "members")
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		return map[string]any{"scope": v.scope(), "months": months, "members": len(b.Directory()), "noJoinDate": b.NoDate, "syncFailed": msg != "",
			"neverCame": shareOfMembers(len(never), len(b.Directory()), b), "neverCameNoDate": undated}, nil
	})
}

func joinedIn(people []*analytics.Person, s analytics.Span) []*analytics.Person {
	return slices.DeleteFunc(slices.Clone(people), func(p *analytics.Person) bool { return p.Joined == nil || !s.Has(p.Joined.At) })
}

// shareOfMembers has no rate before the first check-in: nobody could have come.
func shareOfMembers(n, of int, b *analytics.Book) AnalyticsShareDTO {
	s := shareDTO(analytics.ShareOf(n, of))
	if len(b.Visits) == 0 {
		s.Rate = nil
	}
	return s
}

// AnalyticsEventDTO is a row of the event scorecard.
type AnalyticsEventDTO struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	StartsAt   string `json:"startsAt"`
	Registered int    `json:"registered"`
	Attended   int    `json:"attended"`
	// ShowUp is null when no check-in was recorded: that is not known, not 0%.
	ShowUp      *AnalyticsShareDTO `json:"showUp"`
	FirstTimers int                `json:"firstTimers"`
	// Members are the check-ins by people who were a member that day; null without check-ins.
	Members *AnalyticsShareDTO `json:"members"`
	// Reflected are the checked-in guests who answered the survey; null without an answer.
	Reflected *AnalyticsShareDTO `json:"reflected"`
	Hosts     []AnalyticsHostDTO `json:"hosts"`
}

// AnalyticsHostDTO is a host. Kind and ID are null when no person in the dashboard is them.
type AnalyticsHostDTO struct {
	Name string  `json:"name"`
	Kind *string `json:"kind"`
	ID   *string `json:"id"`
}

func (c *Ctx) analyticsEvents() error {
	f, err := c.analyticsQuery(nil)
	if err != nil {
		return err
	}
	return c.analyticsView(f, func(v *analyticsView) (any, error) {
		ctx, b := c.Context(), v.book
		registered, err := v.q.EventRegistrations(ctx, b.LeaveOut)
		if err != nil {
			return nil, err
		}
		rows, ids := []AnalyticsEventDTO{}, []string{}
		attended, rsvps, counted := 0, 0, 0
		for _, e := range slices.Backward(b.PastEvents(v.period)) { // newest first
			s := b.Score(e.ID)
			d := AnalyticsEventDTO{ID: e.ID, Name: e.Name, StartsAt: e.StartsAt, Registered: registered[e.ID], Attended: s.Attended, FirstTimers: s.FirstTimers, Hosts: []AnalyticsHostDTO{}}
			if d.Attended > 0 {
				showUp, members := shareDTO(analytics.ShareOf(d.Attended, d.Registered)), shareDTO(s.Members)
				d.ShowUp, d.Members = &showUp, &members
				attended, rsvps, counted = attended+d.Attended, rsvps+d.Registered, counted+1
			}
			rows, ids = append(rows, d), append(ids, e.ID)
		}
		reflected, err := v.q.EventReflected(ctx, ids)
		if err != nil {
			return nil, err
		}
		surveyed, err := v.q.EventsWithReflections(ctx)
		if err != nil {
			return nil, err
		}
		hosts, err := v.hosts(ctx, ids)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			d := &rows[i]
			if surveyed[d.ID] && d.Attended > 0 {
				n := 0
				for _, p := range reflected[d.ID] {
					if !b.LeaveOut[p] {
						n++
					}
				}
				share := shareDTO(analytics.ShareOf(n, d.Attended))
				d.Reflected = &share
			}
			if h := hosts[d.ID]; h != nil {
				d.Hosts = h
			}
		}
		return map[string]any{"scope": v.scope(), "events": rows, "showUpLine": analytics.ShowUpLine,
			"showUp": map[string]any{"events": counted, "attended": attended, "registered": rsvps, "rate": analytics.ShareOf(attended, rsvps).Rate}}, nil
	})
}

// hosts are each event's host officers and Luma hosts, each person once. A Luma host who is no
// member and no attendee is nobody the dashboard knows, as in the person_events view. Removing or
// deleting a member turns their account off and keeps its name, so a host whose account is off is
// named only while they are a current member, whichever way they are listed.
func (v *analyticsView) hosts(ctx context.Context, ids []string) (map[string][]AnalyticsHostDTO, error) {
	officers, err := v.q.EventHostsFor(ctx, ids)
	if err != nil {
		return nil, err
	}
	luma, err := v.q.LumaHosts(ctx, ids)
	if err != nil {
		return nil, err
	}
	emails := []string{}
	for _, h := range luma {
		emails = append(emails, h.Email)
	}
	byEmail, err := v.peopleByEmail(ctx, emails, v.q.MemberAliases)
	if err != nil {
		return nil, err
	}
	current := map[string]string{}
	for _, m := range v.book.Members {
		current[m.ID] = m.Name
	}
	attendees := []string{}
	for _, p := range byEmail {
		if !p.Member {
			attendees = append(attendees, p.ID)
		}
	}
	names, err := v.q.AttendeeNames(ctx, attendees)
	if err != nil {
		return nil, err
	}
	out := map[string][]AnalyticsHostDTO{}
	seen := map[string]map[analytics.PersonID]bool{}
	add := func(event, name string, p analytics.PersonID) {
		if seen[event] == nil {
			seen[event] = map[analytics.PersonID]bool{}
		}
		if p.ID != "" && seen[event][p] {
			return
		}
		seen[event][p] = true
		d := AnalyticsHostDTO{Name: name}
		if p.ID != "" {
			d.Kind, d.ID = strPtr(personKind(p)), strPtr(p.ID)
		}
		out[event] = append(out[event], d)
	}
	users := map[string]*store.User{}
	unnamedUsers, err := v.c.S.formerOfficers(ctx, v.q, v.users)
	if err != nil {
		return nil, err
	}
	former := map[string]string{} // the addresses of former officers, by account
	for i := range v.users {
		u := &v.users[i]
		users[u.ID] = u
		if unnamedUsers[u.ID] {
			for _, e := range accountEmails(*u) {
				former[e] = u.ID
			}
		}
	}
	unnamed := map[string]map[string]bool{}
	addFormer := func(event, user string) {
		if unnamed[event] == nil {
			unnamed[event] = map[string]bool{}
		}
		unnamed[event][user] = true
	}
	for _, id := range ids {
		if h := officers[id]; h != nil {
			for _, u := range h.Officers {
				if user := users[u]; user != nil {
					if unnamedUsers[u] {
						addFormer(id, user.ID)
					} else {
						add(id, user.Name, v.personOfUser(user))
					}
				}
			}
		}
	}
	for _, h := range luma {
		if user, ok := former[h.Email]; ok && current[byEmail[h.Email].ID] == "" {
			addFormer(h.EventID, user)
			continue
		}
		if p, ok := byEmail[h.Email]; ok {
			if name := cmp.Or(current[p.ID], names[p.ID]); name != "" {
				add(h.EventID, name, p)
			}
		}
	}
	for event, who := range unnamed {
		name := store.FormerOfficer
		if len(who) > 1 {
			name = fmt.Sprintf("%d former officers", len(who))
		}
		add(event, name, analytics.PersonID{})
	}
	return out, nil
}

// personOfUser is the member an officer is, or else the attendee. One whose addresses name different
// members is nobody the figures know.
func (v *analyticsView) personOfUser(u *store.User) analytics.PersonID {
	m := v.members[u.ID]
	if !m.None() {
		return analytics.PersonID{Member: m.MemberID != "", ID: m.MemberID}
	}
	for _, e := range store.OfficerEmails(*u) {
		if p := v.emails[e]; p.ID != "" && !p.Member {
			return p
		}
	}
	return analytics.PersonID{}
}

func personKind(p analytics.PersonID) string {
	if p.Member {
		return "member"
	}
	return "attendee"
}

// The lists, by the figure they are behind. Those about one event name it.
var analyticsLists = []string{"active", "returned", "not-returned", "visits", "lapsed", "joined", "members", "never-came",
	"event-registered", "event-attended", "event-no-show", "event-first-timers", "event-reflected"}

func (c *Ctx) analyticsPeople() error {
	var list, kind, visits, term, joined, event string
	var from, to string
	var limit, offset int
	buckets := []string{}
	for _, b := range analytics.VisitBuckets {
		buckets = append(buckets, b.Key)
	}
	f, err := c.analyticsQuery(func(r *validate.Reader) {
		list = r.Str("list", validate.S{Req: true, Enum: analyticsLists}).V
		kind = r.Str("kind", validate.S{Enum: []string{"member", "attendee"}}).V
		visits = r.Str("visits", validate.S{Enum: buckets}).V
		term = r.Str("term", validate.S{Max: 20}).V
		joined = r.Str("joined", validate.S{Enum: []string{"unknown"}}).V
		from = r.Str("from", validate.S{Max: 10}).V
		to = r.Str("to", validate.S{Max: 10}).V
		event = r.Str("event", validate.S{Max: 200}).V
		limit = int(r.Int("limit", validate.I{Min: validate.Lo(1), Max: validate.Lo(200), HasDef: true, Def: 50}).V)
		offset = int(r.Int("offset", validate.I{Min: validate.Lo(0), Max: validate.Lo(1000000), HasDef: true, Def: 0}).V)
	})
	if err != nil {
		return err
	}
	if strings.HasPrefix(list, "event-") && event == "" {
		return badRequest("Name the event")
	}
	if list == "visits" && visits == "" {
		return badRequest("Say how many visits")
	}
	t, ok := analytics.ParseTerm(term)
	if term != "" && !ok {
		return badRequest("Choose a term like fall-2026")
	}
	for _, d := range []string{from, to} {
		if _, err := time.Parse(time.DateOnly, d); d != "" && err != nil {
			return badRequest("Choose dates like 2026-10-31")
		}
	}
	ctx := c.Context()
	return c.analyticsView(f, func(v *analyticsView) (any, error) {
		// then is the list's own period or term, and by the moment that says who was a member.
		b, then := v.book, v.period
		if term != "" {
			then = t.Span(b.Loc)
		} else {
			t = b.Current
		}
		by := then.To
		var people []*analytics.Person
		erased := 0
		var eventRef any
		switch list {
		case "active":
			people = b.Active(then)
		case "returned", "not-returned":
			people, then = b.Returned(t, list == "returned"), t.Span(b.Loc)
			by = then.From // a member in the term before, as the share counts
		case "visits":
			people = b.Frequency(then, slices.Index(buckets, visits))
		case "lapsed":
			people = b.Lapsed()
		case "joined":
			people = b.Joined(v.joinSpan(from, to, true))
		case "members":
			people = b.Joined(v.joinSpan("", to, false))
		case "never-came":
			people = b.NeverCame()
			if joined == "unknown" {
				people = slices.DeleteFunc(people, func(p *analytics.Person) bool { return p.Joined != nil })
			} else if from != "" || to != "" {
				people = joinedIn(people, v.joinSpan(from, to, false))
			}
		default:
			e, err := v.q.EventByID(ctx, event)
			if errors.Is(err, store.ErrNotFound) {
				return nil, notFoundErr("That event was not found")
			} else if err != nil {
				return nil, err
			}
			by = b.DayAfter(e.ID)
			eventRef = map[string]any{"id": e.ID, "name": e.Name}
			if people, erased, err = v.eventPeople(ctx, list, event); err != nil {
				return nil, err
			}
		}
		if kind != "" {
			people = slices.DeleteFunc(people, func(p *analytics.Person) bool { return p.MemberBy(by) != (kind == "member") })
			erased = 0
		}
		total := len(people) + erased
		// Somebody who was removed is counted and never named: their record is private now.
		people = slices.DeleteFunc(people, func(p *analytics.Person) bool { return p.Past })
		past := total - erased - len(people)
		if err := v.sort(ctx, list, people); err != nil {
			return nil, err
		}
		page := people[min(offset, len(people)):min(offset+limit, len(people))]
		items, err := v.people(ctx, page, then)
		if err != nil {
			return nil, err
		}
		if offset > 0 {
			// As on the Members page: paging on is how a list of people is copied, so it leaves a trace.
			if err := c.S.db.Write(ctx, func(w *store.Queries) error {
				return c.audit(ctx, w, "members.paged", "members", "", nil, map[string]any{"analytics": list, "offset": offset, "limit": limit, "returned": len(items)})
			}); err != nil {
				return nil, err
			}
		}
		return map[string]any{"event": eventRef, "total": total, "named": len(people), "removed": past, "erased": erased, "limit": limit, "offset": offset, "items": items}, nil
	})
}

// joinSpan is the join dates a list is about: from and to are dates, and may be left out. With
// period, a list without dates is about the page's period.
func (v *analyticsView) joinSpan(from, to string, period bool) analytics.Span {
	s := analytics.Span{To: v.period.To}
	if period && from == "" && to == "" {
		return v.period
	}
	if d, err := time.ParseInLocation(time.DateOnly, from, v.book.Loc); err == nil {
		s.From = d
	}
	if d, err := time.ParseInLocation(time.DateOnly, to, v.book.Loc); err == nil {
		s.To = d.AddDate(0, 0, 1)
	}
	return s
}

func (v *analyticsView) eventPeople(ctx context.Context, list, event string) (people []*analytics.Person, erased int, err error) {
	b := v.book
	switch list {
	case "event-attended":
		people = b.CheckedIn(event)
		return people, b.Score(event).Attended - len(people), nil
	case "event-first-timers":
		return b.FirstTimers(event), 0, nil
	}
	var ids []analytics.PersonID
	if list == "event-reflected" {
		all, err := v.q.EventReflected(ctx, []string{event})
		if err != nil {
			return nil, 0, err
		}
		ids = all[event]
	} else if ids, err = v.q.EventRegistered(ctx, event); err != nil {
		return nil, 0, err
	}
	came := map[analytics.PersonID]bool{}
	for _, p := range b.CheckedIn(event) {
		came[p.ID] = true
	}
	for _, id := range ids {
		switch {
		case b.LeaveOut[id] || list == "event-no-show" && came[id]:
		case id.ID == "":
			erased++
		default:
			people = append(people, b.Person(id))
		}
	}
	if list == "event-no-show" { // the deleted people who did check in
		erased -= b.Score(event).Attended - len(b.CheckedIn(event))
	}
	return people, erased, nil
}

// sort puts a list in the order its figure reads: lapsed regulars come sorted, new members and
// members who never came by join date, and everyone else by name.
func (v *analyticsView) sort(ctx context.Context, list string, people []*analytics.Person) error {
	if list == "lapsed" {
		return nil
	}
	if err := v.name(ctx, people); err != nil {
		return err
	}
	byJoin := list == "joined" || list == "members" || list == "never-came"
	keys := make(map[*analytics.Person]string, len(people))
	for _, p := range people {
		keys[p] = store.MatchKey(p.Name)
	}
	slices.SortFunc(people, func(x, y *analytics.Person) int {
		if byJoin && x.Joined != nil && y.Joined != nil && !x.Joined.At.Equal(y.Joined.At) {
			return y.Joined.At.Compare(x.Joined.At)
		}
		if byJoin && (x.Joined == nil) != (y.Joined == nil) {
			if x.Joined == nil {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(keys[x], keys[y]), cmp.Compare(x.ID.ID, y.ID.ID))
	})
	return nil
}

// name fills in the attendees' names; members have theirs.
func (v *analyticsView) name(ctx context.Context, people []*analytics.Person) error {
	ids := []string{}
	for _, p := range people {
		if !p.ID.Member && p.Name == "" {
			ids = append(ids, p.ID.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	names, err := v.q.AttendeeNames(ctx, ids)
	if err != nil {
		return err
	}
	for _, p := range people {
		if !p.ID.Member && p.Name == "" {
			p.Name = names[p.ID.ID]
		}
	}
	return nil
}

func (v *analyticsView) people(ctx context.Context, people []*analytics.Person, then analytics.Span) ([]AnalyticsPersonDTO, error) {
	if err := v.name(ctx, people); err != nil {
		return nil, err
	}
	alums, err := v.c.potentialAlums(ctx, v.q)
	if err != nil {
		return nil, err
	}
	admin := v.c.has(auth.Admin)
	out := []AnalyticsPersonDTO{}
	for _, p := range people {
		d := AnalyticsPersonDTO{Kind: personKind(p.ID), ID: p.ID.ID, Name: p.Name, Visits: len(p.Attended), VisitsThen: p.In(then), MayBeMember: !p.ID.Member && v.pending[p.ID.ID]}
		if n := len(p.Attended); n > 0 {
			d.LastVisit = strPtr(isoMs(p.Attended[n-1].When.UnixMilli()))
		}
		if p.Joined != nil {
			d.JoinedOn = strPtr(p.Joined.At.Format(time.DateOnly))
		}
		if admin && p.ID.Member {
			_, marked := slices.BinarySearch(alums, p.ID.ID)
			d.PotentialAlum = &marked
		}
		out = append(out, d)
	}
	return out, nil
}
