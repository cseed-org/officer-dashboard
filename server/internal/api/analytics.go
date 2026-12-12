package api

import (
	"cmp"
	"context"
	"errors"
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

// AnalyticsTermDTO is a term to choose from.
type AnalyticsTermDTO struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Short   string `json:"short"`
	LastDay string `json:"lastDay"`
}

// AnalyticsScopeDTO is what a part covers and what it can't know.
type AnalyticsScopeDTO struct {
	Term        string             `json:"term"`
	CurrentTerm string             `json:"currentTerm"`
	Terms       []AnalyticsTermDTO `json:"terms"`
	// OfficersLeftOut is how many people the switch left out; null while it is off.
	OfficersLeftOut *int `json:"officersLeftOut"`
	// TermEvents are the term's past events, and TermCheckedIn those with a check-in.
	TermEvents    int `json:"termEvents"`
	TermCheckedIn int `json:"termCheckedIn"`
	// FirstCheckInOn is the date of the earliest visit the dashboard has; null without any.
	FirstCheckInOn *string `json:"firstCheckInOn"`
	// PendingMatches are attendees who may be a member until an officer decides.
	PendingMatches int `json:"pendingMatches"`
	// ErasedCheckIns belong to deleted people: in event totals, in no figure about people.
	ErasedCheckIns int `json:"erasedCheckIns"`
	// UndatedCheckIns are at events without a date, so in no term.
	UndatedCheckIns int `json:"undatedCheckIns"`
}

// AnalyticsShareDTO is n of a whole. Rate is null with fewer than 5 people to count.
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
	// Visits are all their check-ins, TermVisits those in the chosen term.
	Visits     int     `json:"visits"`
	TermVisits int     `json:"termVisits"`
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
	term    analytics.Term
	left    *int
	pending map[string]bool
	emails  map[string]analytics.PersonID // the addresses of every officer account
	users   []store.User
}

type analyticsQuery struct {
	term     string
	officers bool // leave them out
}

func readAnalyticsQuery(r *validate.Reader) analyticsQuery {
	return analyticsQuery{term: r.Str("term", validate.S{Max: 20}).V, officers: r.Str("officers", validate.S{Enum: []string{"out"}}).V == "out"}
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
	v.term = analytics.TermOf(in.Now.In(in.Loc))
	if f.term != "" {
		t, ok := analytics.ParseTerm(f.term)
		if !ok {
			return badRequest("Choose a term like fall-2026")
		}
		v.term = t
	}
	if v.users, err = v.q.Users(ctx); err != nil {
		return err
	}
	if v.emails, err = v.officerPeople(ctx); err != nil {
		return err
	}
	if f.officers {
		in.LeaveOut = map[analytics.PersonID]bool{}
		for i := range v.users {
			if u := &v.users[i]; u.Active {
				for _, e := range officerEmails(u) {
					if p, ok := v.emails[e]; ok {
						in.LeaveOut[p] = true
					}
				}
			}
		}
		n := len(in.LeaveOut)
		v.left = &n
	}
	if v.pending, err = v.q.PendingMatches(ctx); err != nil {
		return err
	}
	v.book = analytics.Open(in)
	out, err := fn(v)
	if err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, out)
	return nil
}

func officerEmails(u *store.User) []string {
	return foldEmails(deref(u.SchoolEmail), deref(u.PersonalEmail), deref(u.Email))
}

func (v *analyticsView) officerPeople(ctx context.Context) (map[string]analytics.PersonID, error) {
	all := []string{}
	for i := range v.users {
		all = append(all, officerEmails(&v.users[i])...)
	}
	return v.peopleByEmail(ctx, all)
}

// peopleByEmail finds whose addresses these are: a member's, or else the attendee's who has it
// (the person_events rule).
func (v *analyticsView) peopleByEmail(ctx context.Context, emails []string) (map[string]analytics.PersonID, error) {
	members, err := v.c.cachedMemberEmails(ctx, v.q)
	if err != nil {
		return nil, err
	}
	aliases, err := v.q.MemberAliases(ctx, emails)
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
	s := AnalyticsScopeDTO{Term: v.term.Key(), CurrentTerm: b.Current.Key(), Terms: []AnalyticsTermDTO{}, OfficersLeftOut: v.left,
		ErasedCheckIns: b.Erased, UndatedCheckIns: b.Undated}
	terms := b.Terms()
	if !slices.Contains(terms, v.term) {
		terms = append(terms, v.term)
		slices.Sort(terms)
	}
	for _, t := range terms {
		s.Terms = append(s.Terms, AnalyticsTermDTO{Key: t.Key(), Label: t.Label(), Short: t.Short(), LastDay: t.LastDay()})
	}
	for _, e := range b.PastEvents() {
		if b.TermOf(e) == v.term {
			s.TermEvents++
			if b.Score(e.ID).Attended > 0 {
				s.TermCheckedIn++
			}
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

func countKinds(people []*analytics.Person) map[string]any {
	m := 0
	for _, p := range people {
		if p.ID.Member {
			m++
		}
	}
	return map[string]any{"members": m, "attendees": len(people) - m}
}

const lapsedShown = 5

func (c *Ctx) analyticsAttendance() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var f analyticsQuery
	if err := c.query(func(r *validate.Reader) { f = readAnalyticsQuery(r) }); err != nil {
		return err
	}
	return c.analyticsView(f, func(v *analyticsView) (any, error) {
		b := v.book
		terms := []map[string]any{}
		for _, t := range b.Terms() {
			row := countKinds(b.Active(t))
			members, everyone := b.Retention(t)
			row["term"], row["from"] = t.Key(), (t - 1).Key()
			row["returned"] = map[string]any{"members": shareDTO(members), "everyone": shareDTO(everyone)}
			terms = append(terms, row)
		}
		frequency := []map[string]any{}
		for i, bucket := range analytics.VisitBuckets {
			row := countKinds(b.Frequency(v.term, i))
			row["visits"] = bucket.Key
			frequency = append(frequency, row)
		}
		lapsed := b.Lapsed()
		people, err := v.people(c.Context(), lapsed[:min(lapsedShown, len(lapsed))])
		if err != nil {
			return nil, err
		}
		return map[string]any{"scope": v.scope(), "terms": terms, "frequency": frequency, "lapsed": map[string]any{"total": len(lapsed), "people": people}}, nil
	})
}

func (c *Ctx) analyticsGrowth() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var f analyticsQuery
	if err := c.query(func(r *validate.Reader) { f = readAnalyticsQuery(r) }); err != nil {
		return err
	}
	return c.analyticsView(f, func(v *analyticsView) (any, error) {
		b := v.book
		never := map[analytics.Term]int{}
		for _, p := range b.NeverCame() {
			never[p.JoinTerm()]++
		}
		joined := map[analytics.Term]int{}
		for _, p := range b.Directory() {
			joined[p.JoinTerm()]++
		}
		terms, total := []map[string]any{}, 0
		for _, t := range b.Terms() {
			total += joined[t]
			conversion, already, open := b.Conversion(t)
			terms = append(terms, map[string]any{"term": t.Key(), "newMembers": joined[t], "members": total, "cameFirst": len(b.CameFirst(t)), "neverCame": never[t],
				"converted": shareDTO(conversion), "alreadyMembers": already, "openUntil": openUntil(t, open)})
		}
		_, msg, err := v.q.SyncStatus(c.Context(), "members")
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		return map[string]any{"scope": v.scope(), "terms": terms, "members": len(b.Directory()), "noJoinDate": b.NoDate, "syncFailed": msg != "",
			"neverCame": shareOfMembers(len(b.NeverCame()), len(b.Directory()), b), "neverCameNoDate": never[analytics.NoTerm]}, nil
	})
}

// openUntil is the last day somebody can still join and count; nil once it has passed.
func openUntil(t analytics.Term, open bool) *string {
	if !open {
		return nil
	}
	return strPtr((t + 1).LastDay())
}

// shareOfMembers has no rate before the first check-in: nobody could have come.
func shareOfMembers(n, of int, b *analytics.Book) AnalyticsShareDTO {
	s := AnalyticsShareDTO{N: n, Of: of}
	if len(b.Visits) > 0 && of >= analytics.MinForRate {
		s.Rate = ratio(n, of)
	}
	return s
}

// AnalyticsEventDTO is a row of the event scorecard.
type AnalyticsEventDTO struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	StartsAt   string `json:"startsAt"`
	Term       string `json:"term"`
	Registered int    `json:"registered"`
	// Attended is 0 with ShowUpRate null when no check-in was recorded: that is not known, not 0%.
	Attended   int      `json:"attended"`
	ShowUpRate *float64 `json:"showUpRate"`
}

// AnalyticsScoreDTO adds what only the scorecard shows.
type AnalyticsScoreDTO struct {
	AnalyticsEventDTO
	FirstTimers int      `json:"firstTimers"`
	MemberShare *float64 `json:"memberShare"`
	// Reflected are the checked-in guests who answered the survey; the rate is null without one.
	Reflected      int                `json:"reflected"`
	ReflectionRate *float64           `json:"reflectionRate"`
	Hosts          []AnalyticsHostDTO `json:"hosts"`
}

// AnalyticsHostDTO is a host. Kind and ID are null when no person in the dashboard is them.
type AnalyticsHostDTO struct {
	Name string  `json:"name"`
	Kind *string `json:"kind"`
	ID   *string `json:"id"`
}

func (c *Ctx) analyticsEvents() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var f analyticsQuery
	if err := c.query(func(r *validate.Reader) { f = readAnalyticsQuery(r) }); err != nil {
		return err
	}
	return c.analyticsView(f, func(v *analyticsView) (any, error) {
		ctx, b := c.Context(), v.book
		registered, err := v.q.EventRegistrations(ctx, b.LeaveOut)
		if err != nil {
			return nil, err
		}
		trend, scored, ids := []AnalyticsEventDTO{}, []AnalyticsEventDTO{}, []string{}
		attended, rsvps, counted := 0, 0, 0
		for _, e := range b.PastEvents() {
			t := b.TermOf(e)
			if t > v.term {
				continue
			}
			d := AnalyticsEventDTO{ID: e.ID, Name: e.Name, StartsAt: e.StartsAt, Term: t.Key(), Registered: registered[e.ID], Attended: b.Score(e.ID).Attended}
			if d.Attended > 0 {
				d.ShowUpRate = ratio(d.Attended, d.Registered)
				trend = append(trend, d)
			}
			if t == v.term {
				scored, ids = append(scored, d), append(ids, e.ID)
				if d.ShowUpRate != nil {
					attended, rsvps, counted = attended+d.Attended, rsvps+d.Registered, counted+1
				}
			}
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
		rows := []AnalyticsScoreDTO{}
		for _, d := range slices.Backward(scored) { // newest first
			s := b.Score(d.ID)
			row := AnalyticsScoreDTO{AnalyticsEventDTO: d, FirstTimers: s.FirstTimers, MemberShare: s.MemberShare, Hosts: hosts[d.ID]}
			for _, p := range reflected[d.ID] {
				if !b.LeaveOut[p] {
					row.Reflected++
				}
			}
			if surveyed[d.ID] {
				row.ReflectionRate = ratio(row.Reflected, d.Attended)
			}
			if row.Hosts == nil {
				row.Hosts = []AnalyticsHostDTO{}
			}
			rows = append(rows, row)
		}
		return map[string]any{"scope": v.scope(), "events": rows, "trend": trend, "showUpLine": analytics.ShowUpLine,
			"showUp": map[string]any{"events": counted, "attended": attended, "registered": rsvps, "rate": ratio(attended, rsvps)}}, nil
	})
}

// hosts are each event's host officers and Luma hosts, each person once. A Luma host who is no
// member and no attendee is nobody the dashboard knows, as in the person_events view.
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
	byEmail, err := v.peopleByEmail(ctx, emails)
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
	for i := range v.users {
		users[v.users[i].ID] = &v.users[i]
	}
	for _, id := range ids {
		if h := officers[id]; h != nil {
			for _, u := range h.Officers {
				if user := users[u]; user != nil {
					add(id, user.Name, v.personOfUser(user, current))
				}
			}
		}
	}
	for _, h := range luma {
		if p, ok := byEmail[h.Email]; ok {
			if name := cmp.Or(current[p.ID], names[p.ID]); name != "" {
				add(h.EventID, name, p)
			}
		}
	}
	return out, nil
}

// personOfUser is the member an officer is, or else the attendee.
func (v *analyticsView) personOfUser(u *store.User, current map[string]string) analytics.PersonID {
	var attendee analytics.PersonID
	for _, e := range officerEmails(u) {
		p := v.emails[e]
		if p.Member && current[p.ID] != "" {
			return p
		}
		if !p.Member && attendee.ID == "" {
			attendee = p
		}
	}
	return attendee
}

func personKind(p analytics.PersonID) string {
	if p.Member {
		return "member"
	}
	return "attendee"
}

// ─── the people behind a number ───

// The lists, by the figure they are behind. Those about one event name it.
var analyticsLists = []string{"active", "returned", "not-returned", "visits", "lapsed", "joined", "came-first", "members", "first-visit", "never-came",
	"event-registered", "event-attended", "event-no-show", "event-first-timers", "event-reflected"}

func (c *Ctx) analyticsPeople() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var f analyticsQuery
	var list, kind, visits, outcome, joined, event string
	var limit, offset int
	buckets := []string{}
	for _, b := range analytics.VisitBuckets {
		buckets = append(buckets, b.Key)
	}
	if err := c.query(func(r *validate.Reader) {
		f = readAnalyticsQuery(r)
		list = r.Str("list", validate.S{Req: true, Enum: analyticsLists}).V
		kind = r.Str("kind", validate.S{Enum: []string{"member", "attendee"}}).V
		visits = r.Str("visits", validate.S{Enum: buckets}).V
		outcome = r.Str("outcome", validate.S{Enum: []string{analytics.BecameMember, analytics.WasMember, analytics.NotMember}}).V
		joined = r.Str("joined", validate.S{Max: 20}).V
		event = r.Str("event", validate.S{Max: 200}).V
		limit = int(r.Int("limit", validate.I{Min: validate.Lo(1), Max: validate.Lo(200), HasDef: true, Def: 50}).V)
		offset = int(r.Int("offset", validate.I{Min: validate.Lo(0), Max: validate.Lo(1000000), HasDef: true, Def: 0}).V)
	}); err != nil {
		return err
	}
	if strings.HasPrefix(list, "event-") && event == "" {
		return badRequest("Name the event")
	}
	if list == "visits" && visits == "" {
		return badRequest("Say how many visits")
	}
	var joinTerm analytics.Term
	if joined != "" && joined != "unknown" {
		var ok bool
		if joinTerm, ok = analytics.ParseTerm(joined); !ok {
			return badRequest("Choose a term like fall-2026")
		}
	}
	ctx := c.Context()
	return c.analyticsView(f, func(v *analyticsView) (any, error) {
		b, t := v.book, v.term
		var people []*analytics.Person
		erased := 0
		var eventRef any
		switch list {
		case "active":
			people = b.Active(t)
		case "returned", "not-returned":
			people = b.Returned(t, list == "returned")
		case "visits":
			people = b.Frequency(t, slices.Index(buckets, visits))
		case "lapsed":
			people = b.Lapsed()
		case "joined":
			people = b.Joined(t)
		case "came-first":
			people = b.CameFirst(t)
		case "members":
			people = b.MembersBy(t)
		case "first-visit":
			people = b.Cohort(t, outcome)
		case "never-came":
			people = b.NeverCame()
			if joined != "" {
				people = slices.DeleteFunc(people, func(p *analytics.Person) bool { return p.JoinTerm() != joinTerm })
			}
		default:
			e, err := v.q.EventByID(ctx, event)
			if errors.Is(err, store.ErrNotFound) {
				return nil, notFoundErr("That event was not found")
			} else if err != nil {
				return nil, err
			}
			eventRef = map[string]any{"id": e.ID, "name": e.Name}
			if people, erased, err = v.eventPeople(ctx, list, event); err != nil {
				return nil, err
			}
		}
		if kind != "" {
			people = slices.DeleteFunc(people, func(p *analytics.Person) bool { return personKind(p.ID) != kind })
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
		items, err := v.people(ctx, page)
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
		return map[string]any{"term": t.Key(), "event": eventRef, "total": total, "named": len(people), "removed": past, "erased": erased, "limit": limit, "offset": offset, "items": items}, nil
	})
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
	byJoin := list == "joined" || list == "came-first" || list == "members" || list == "never-came"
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

func (v *analyticsView) people(ctx context.Context, people []*analytics.Person) ([]AnalyticsPersonDTO, error) {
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
		d := AnalyticsPersonDTO{Kind: personKind(p.ID), ID: p.ID.ID, Name: p.Name, Visits: len(p.Attended), MayBeMember: !p.ID.Member && v.pending[p.ID.ID]}
		for _, a := range p.Attended {
			if a.Term == v.term {
				d.TermVisits++
			}
		}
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
