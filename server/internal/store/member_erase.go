package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"officerdashboard/internal/auth"
)

// What Delete erases of a member on past events (migrations 0058 and 0059). PlanErase decides,
// row by row, what is surely theirs; the same plan is shown to the officer before Delete, applied
// by Erase, and used by SettleAttendance when a removal's 30 days are over. Erasing is for good,
// so whatever may be another person's stays, and is named.

// MemberTrace is what is known about a member whose past events are looked up.
type MemberTrace struct {
	PersonID string
	Own      []string // the emails on their record, in every version of it
	Former   []string // emails their record had before, which can have been a mistake
	Record   []string // the emails on their record as it is now
	Names    []string // every full name their record had
	// Others are the people who also have one of those emails.
	Others []EmailHolder
	// Settled: their removal ran out. Their names are erased, and SettleAttendance filed under them
	// only rows with their name or none, so the names on those are theirs. No address is theirs
	// alone any more: it is only known from a row, and somebody else can use it too.
	Settled bool
}

// EmailHolder is another person with an email. Name is empty when it isn't known.
type EmailHolder struct {
	Email, Name string
	Removed     bool // a removed member
}

// Why a row that Delete looked at stays.
const (
	KeptInUse      = "in_use"          // another person has the email
	KeptRemoval    = "earlier_removal" // another removed member has it
	KeptOtherName  = "other_name"      // the row carries someone else's name
	KeptUnanswered = "unanswered"      // a guest with their name, and nobody said whether it's them
	KeptSameName   = "same_name"       // their name, under an email that isn't known to be theirs
	KeptAuditLog   = "audit_log"       // their name, in an entry about somebody else
)

// ErasedVisit is one line of what Delete erases: what one event, or one waiting file, has of them.
type ErasedVisit struct {
	EventID   *string // nil for a file whose event doesn't exist yet
	EventName string
	StartsAt  string
	// Kind: "guest", "survey" (no guest row), "host" or "file" (an import that waits for an answer).
	Kind   string
	Names  []string
	Emails []string
	// OtherName: a name on it isn't one their record had. Never set once their name isn't known.
	OtherName bool
}

// KeptVisits are the rows under one email that Delete leaves.
type KeptVisits struct {
	Email  string
	Names  []string // on those rows, sorted
	Rows   int
	Reason string
}

// ErasePlan is what PlanErase decided.
type ErasePlan struct {
	Visits []ErasedVisit
	Kept   []KeptVisits
	// Emails are all the emails it looked under, and those on the rows it erases.
	Emails []string

	t                          MemberTrace
	names                      map[string]bool     // their names
	members                    map[string][]string // every other current member's, with their ids
	own, strange               map[string]bool
	claimed                    map[string]bool // emails with another current member's name under them
	refused                    map[string]bool // emails an officer said aren't theirs: "Not them", or an Undo of "It's them"
	known                      map[string]bool // every email that is or was theirs: the ones looked under
	holders                    map[string][]EmailHolder
	apart                      map[[2]string]bool // email and name of guests an earlier Delete set apart (guests_apart)
	rows                       []*plannedRow
	shared                     []*guestRow // other people's rows that keep one of their old addresses
	surveys                    []eventEmail
	luma                       []plannedLuma
	hosts                      []plannedHost
	files                      []plannedFile
	reviews, audit, pairs, ids []string // ids: the Luma guest ids to remember
}

type plannedRow struct {
	g           *guestRow
	erase, stay []*registration
	why         []string // for stay
	others      bool     // it is another member's, who keeps what stays
}

type eventEmail struct{ event, email string }

type plannedLuma struct {
	event, guest, email string
	erase               bool
}

type plannedHost struct{ event, host, email string }

type plannedFile struct {
	id   string
	held heldRows // what stays
}

func emailKey(e string) string { return Fold(strings.TrimSpace(e)) }

// theirs says whether something under this email and name is the member's: "" when it is, or why
// it stays. owned means the row is filed under them. When in doubt it stays.
func (p *ErasePlan) theirs(email, name string, owned bool) string {
	key := MatchKey(name)
	// What is filed under them once their removal ran out was sorted while their record was known.
	refused := p.refused[email] && !(owned && p.t.Settled)
	if others := p.holders[email]; len(others) > 0 {
		// The address alone says nothing. A row with their name and not the other person's is theirs,
		// if it is filed under them or the address is one they are known to have.
		if !refused && (owned || p.known[email]) && p.names[key] && !slices.ContainsFunc(others, func(h EmailHolder) bool { return h.Name == "" || MatchKey(h.Name) == key }) {
			return ""
		}
		if slices.ContainsFunc(others, func(h EmailHolder) bool { return !h.Removed }) {
			return KeptInUse
		}
		return KeptRemoval
	}
	if refused {
		if p.foreign(name) {
			return KeptOtherName
		}
		return KeptSameName
	}
	own := p.own[email]
	if key == "" {
		own = own && !p.claimed[email] || !p.strange[email]
	} else {
		own = own && p.members[key] == nil && !p.apart[[2]string{email, key}] || p.names[key]
	}
	if own {
		return ""
	}
	return KeptOtherName
}

// foreign: the name is there and isn't theirs.
func (p *ErasePlan) foreign(name string) bool {
	key := MatchKey(name)
	return key != "" && !p.names[key]
}

// erasable: whatever has only this email, and no name, is theirs.
func (p *ErasePlan) erasable(email string) bool { return p.theirs(email, "", false) == "" }

func (p *ErasePlan) keep(email, name, reason string) {
	i := slices.IndexFunc(p.Kept, func(k KeptVisits) bool { return k.Email == email && k.Reason == reason })
	if i < 0 {
		i, p.Kept = len(p.Kept), append(p.Kept, KeptVisits{Email: email, Reason: reason})
	}
	p.Kept[i].add(name, 1)
}

func (k *KeptVisits) add(name string, rows int) {
	k.Rows += rows
	if name = strings.TrimSpace(name); name == "" {
		return
	}
	if i, found := slices.BinarySearch(k.Names, name); !found {
		k.Names = slices.Insert(k.Names, i, name)
	}
}

// planRow sorts a row's registrations. Each belongs to whoever its address and name say.
func (p *ErasePlan) planRow(g *guestRow) *plannedRow {
	out := &plannedRow{g: g}
	for _, r := range g.all() {
		why := p.theirs(r.Email, deref(r.Name), g.MemberID != nil)
		if why == KeptOtherName && p.t.Settled && g.MemberID != nil && !p.foreign(deref(r.Name)) {
			why = "" // SettleAttendance knew it was theirs
		}
		if why == "" {
			out.erase = append(out.erase, r)
		} else {
			out.stay, out.why = append(out.stay, r), append(out.why, why)
		}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// MemberEventEmails are the emails that past events and officers' answers give a member, beside
// those on their record: ask who else has them before planning.
func (q *Queries) MemberEventEmails(ctx context.Context, personID string) ([]string, error) {
	return q.texts(ctx, `SELECT email FROM member_emails WHERE person_id = ?1
	 UNION SELECT email FROM event_guests WHERE member_id = ?1
	 UNION SELECT a.email FROM event_guest_addresses a JOIN event_guests g ON g.id = a.guest_row_id WHERE g.member_id = ?1
	 UNION SELECT lower(email) FROM luma_guests WHERE member_id = ?1`, personID)
}

// OtherEmailHolders are the emails of every member but one, in the directory or removed, with
// their names, and the addresses officers confirmed for them.
func (q *Queries) OtherEmailHolders(ctx context.Context, personID string) ([]EmailHolder, error) {
	out := []EmailHolder{}
	err := iter(q.q.QueryContext(ctx, `WITH m AS (SELECT person_id, uw_email, json_extract(record_json,'$.cs_email') AS cs, json_extract(record_json,'$.personal_email') AS personal,
	  first_name||' '||last_name AS name, json_extract(record_json,'$.preferred_name')||' '||last_name AS preferred FROM members_mirror WHERE person_id <> ?1),
	 e AS (SELECT person_id, uw_email AS email FROM m UNION SELECT person_id, cs FROM m UNION SELECT person_id, personal FROM m UNION SELECT person_id, email FROM member_emails WHERE person_id <> ?1)
	 SELECT e.email, m.name, coalesce(m.preferred,'') FROM e JOIN m ON m.person_id = e.person_id WHERE trim(coalesce(e.email,'')) <> ''`, personID)).each(func(rows *sql.Rows) error {
		var email, name, preferred string
		if err := rows.Scan(&email, &name, &preferred); err != nil {
			return err
		}
		out = append(out, EmailHolder{Email: email, Name: name})
		if strings.TrimSpace(preferred) != "" {
			out = append(out, EmailHolder{Email: email, Name: preferred})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	all, err := q.RemovedMembers(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range all {
		if m.PersonID == personID {
			continue
		}
		people, emails, err := q.removedTrace(ctx, m)
		if err != nil {
			return nil, err
		}
		for _, e := range emails {
			if len(people) == 0 {
				out = append(out, EmailHolder{Email: e, Removed: true})
			}
			for _, n := range people {
				out = append(out, EmailHolder{Email: e, Name: n, Removed: true})
			}
		}
	}
	return out, nil
}

// removedTrace is the names and emails a removed member is still known by: from the saved copy, or
// once that is erased from the rows on past events that are theirs.
func (q *Queries) removedTrace(ctx context.Context, m MemberStatus) (names, emails []string, err error) {
	people, undo, err := m.people()
	if err != nil {
		return nil, nil, err
	}
	for _, p := range people {
		names = append(names, p.FirstName+" "+p.LastName)
		if n := deref(p.PreferredName); n != "" {
			names = append(names, n+" "+p.LastName)
		}
		emails = append(emails, p.Emails()...)
	}
	more, err := q.texts(ctx, `SELECT email FROM member_emails WHERE person_id = ?`, m.PersonID)
	if err != nil {
		return nil, nil, err
	}
	emails = append(emails, more...)
	if m.State != MemberExpired {
		return names, emails, nil
	}
	if more, err = q.MemberEventEmails(ctx, m.PersonID); err != nil {
		return nil, nil, err
	}
	emails = append(emails, more...)
	if more, err = q.AttendanceEmails(ctx, undo.Attendance); err != nil {
		return nil, nil, err
	}
	return names, append(emails, more...), nil
}

// PlanErase looks up everything past events, waiting files, Needs review and shared audit entries
// have about a member, and decides what is theirs. It only reads.
func (q *Queries) PlanErase(ctx context.Context, t MemberTrace) (*ErasePlan, error) {
	p := &ErasePlan{t: t, names: map[string]bool{}, own: map[string]bool{}, strange: map[string]bool{}, claimed: map[string]bool{}, refused: map[string]bool{}, holders: map[string][]EmailHolder{}, apart: map[[2]string]bool{}}
	named := func(name string) {
		if k := MatchKey(name); k != "" {
			p.names[k] = true
		}
	}
	for _, n := range t.Names {
		named(n)
	}
	var err error
	if p.members, err = q.memberNames(ctx, true); err != nil {
		return nil, err
	}
	for k, ids := range p.members {
		if ids = slices.DeleteFunc(ids, func(id string) bool { return id == t.PersonID }); len(ids) == 0 {
			delete(p.members, k)
		}
	}
	apart, err := q.guestRows(ctx, `id IN (SELECT guest_row_id FROM guests_apart)`)
	if err != nil {
		return nil, err
	}
	for _, g := range apart {
		for _, r := range g.all() {
			p.apart[[2]string{r.Email, MatchKey(deref(r.Name))}] = true
		}
	}
	for _, h := range t.Others {
		if e := emailKey(h.Email); e != "" {
			p.holders[e] = append(p.holders[e], h)
		}
	}
	// A guest with their name whom an officer told apart from them is somebody else, also when the
	// log still has the address as theirs. Only their record as it is now says otherwise.
	refused, err := q.texts(ctx, `SELECT email FROM match_reviews WHERE candidate_person_id = ?1 AND status = 'rejected'
	 AND email NOT IN (SELECT email FROM member_emails WHERE person_id = ?1)`, t.PersonID)
	if err != nil {
		return nil, err
	}
	for _, e := range refused {
		p.refused[emailKey(e)] = true
	}
	for _, e := range t.Record {
		delete(p.refused, emailKey(e))
	}
	look := map[string]bool{}
	add := func(own bool, emails ...string) {
		for _, e := range emails {
			if e = emailKey(e); e != "" && !p.refused[e] {
				look[e] = true
				p.own[e] = p.own[e] || own
			}
		}
	}
	add(!t.Settled, t.Own...)
	add(false, t.Former...)
	confirmed, err := q.texts(ctx, `SELECT email FROM member_emails WHERE person_id = ?`, t.PersonID)
	if err != nil {
		return nil, err
	}
	add(!t.Settled, confirmed...)
	mine, err := q.guestRows(ctx, `member_id = ?`, t.PersonID)
	if err != nil {
		return nil, err
	}
	for _, g := range mine {
		for _, r := range g.all() {
			add(false, r.Email)
			if t.Settled {
				named(deref(r.Name))
			}
		}
		add(false, g.former...)
	}
	// Visits of theirs went to another member because the address is that member's now. It says
	// nothing about a guest without a name.
	moved, err := q.texts(ctx, `SELECT e.value FROM audit_log a, json_each(a.after_json, '$.emails') e WHERE a.action = 'attendance.moved' AND a.entity_type = 'member' AND a.entity_id = ? AND a.after_json IS NOT NULL`, t.PersonID)
	if err != nil {
		return nil, err
	}
	for _, e := range moved {
		p.strange[emailKey(e)] = true
	}
	add(false, moved...)
	p.known = maps.Clone(look)
	for e := range look {
		p.Emails = append(p.Emails, e)
	}
	slices.Sort(p.Emails)
	raw, err := json.Marshal(p.Emails)
	if err != nil {
		return nil, err
	}
	emails := string(raw)

	const has = `(email IN (SELECT value FROM json_each(?1)) OR id IN (SELECT guest_row_id FROM event_guest_addresses WHERE email IN (SELECT value FROM json_each(?1))))`
	nobodys, err := q.guestRows(ctx, `member_id IS NULL AND `+has, emails)
	if err != nil {
		return nil, err
	}
	others, err := q.guestRows(ctx, `member_id IS NOT NULL AND member_id <> ?2 AND `+has, emails, t.PersonID)
	if err != nil {
		return nil, err
	}
	type lumaRow struct {
		plannedLuma
		name  string
		owned bool
	}
	var luma []lumaRow
	if err := iter(q.q.QueryContext(ctx, `SELECT event_id, guest_id, lower(trim(email)), coalesce(name,''), coalesce(member_id = ?2, 0) FROM luma_guests
		WHERE member_id = ?2 OR lower(trim(email)) IN (SELECT value FROM json_each(?1)) ORDER BY event_id, guest_id`, emails, t.PersonID)).each(func(rows *sql.Rows) error {
		var l lumaRow
		err := rows.Scan(&l.event, &l.guest, &l.email, &l.name, &l.owned)
		luma = append(luma, l)
		return err
	}); err != nil {
		return nil, err
	}
	type hostRow struct {
		plannedHost
		name string
	}
	var hosts []hostRow
	if err := iter(q.q.QueryContext(ctx, `SELECT event_id, host_id, email, coalesce(name,'') FROM event_luma_hosts WHERE email IN (SELECT value FROM json_each(?1)) ORDER BY event_id, host_id`, emails)).each(func(rows *sql.Rows) error {
		var h hostRow
		err := rows.Scan(&h.event, &h.host, &h.email, &h.name)
		hosts = append(hosts, h)
		return err
	}); err != nil {
		return nil, err
	}
	type file struct {
		plannedFile
		name, startAt string
	}
	var files []file
	if err := iter(q.q.QueryContext(ctx, `SELECT b.id, b.held_json, coalesce(h.incoming_name, ''), coalesce(h.incoming_starts_at, '') FROM import_batches b
		LEFT JOIN event_holds h ON h.batch_id = b.id WHERE b.held_json IS NOT NULL ORDER BY b.created_at, b.id`)).each(func(rows *sql.Rows) error {
		var f file
		var text string
		if err := rows.Scan(&f.id, &text, &f.name, &f.startAt); err != nil {
			return err
		}
		files = append(files, f)
		return json.Unmarshal([]byte(text), &files[len(files)-1].held)
	}); err != nil {
		return nil, err
	}

	// An address their record no longer has, or never had, can be someone else's: it is once
	// another name turns up under it.
	seen := func(email, name string) {
		if p.foreign(name) {
			e := emailKey(email)
			p.strange[e], p.claimed[e] = true, p.claimed[e] || p.members[MatchKey(name)] != nil
		}
	}
	for _, g := range slices.Concat(mine, nobodys, others) {
		for _, r := range g.all() {
			seen(r.Email, deref(r.Name))
		}
	}
	for _, l := range luma {
		seen(l.email, l.name)
	}
	for _, h := range hosts {
		seen(h.email, h.name)
	}
	for _, f := range files {
		for _, g := range f.held.Guests {
			seen(g.Email, deref(g.Name))
		}
	}

	events := map[string]EventRef{}
	if err := iter(q.q.QueryContext(ctx, `SELECT id, name, coalesce(starts_at,'') FROM events`)).each(func(rows *sql.Rows) error {
		var e EventRef
		err := rows.Scan(&e.ID, &e.Name, &e.StartsAt)
		events[e.ID] = e
		return err
	}); err != nil {
		return nil, err
	}
	// Surveys, the Luma list and hosts repeat an event's guest row, so they add a line of their own
	// only when there is none with that email.
	line := map[eventEmail]int{}
	show := func(event, kind string, row bool, names, addresses []string) {
		i, known := -1, false
		for _, a := range addresses {
			if i, known = line[eventEmail{event, a}]; known {
				break
			}
		}
		if !known || row {
			e := events[event]
			i = len(p.Visits)
			p.Visits = append(p.Visits, ErasedVisit{EventID: &e.ID, EventName: e.Name, StartsAt: e.StartsAt, Kind: kind})
		}
		p.Visits[i].add(p, names, addresses)
		for _, a := range addresses {
			line[eventEmail{event, a}] = i
		}
	}

	erased, stays := map[eventEmail]bool{}, map[eventEmail]string{}
	guestIDs := map[[2]string]bool{}
	plan := func(r *plannedRow) {
		g := r.g
		p.rows = append(p.rows, r)
		var names, addresses []string
		for _, reg := range r.erase {
			names, addresses = append(names, deref(reg.Name)), append(addresses, reg.Email)
			if id := strings.TrimSpace(deref(reg.GuestID)); id != "" { // an earlier release kept spaces around it
				p.ids = append(p.ids, id)
				guestIDs[[2]string{g.EventID, id}] = true
			}
		}
		for i, reg := range r.stay {
			stays[eventEmail{g.EventID, reg.Email}] = r.why[i]
			p.keep(reg.Email, deref(reg.Name), r.why[i])
		}
		if len(r.erase) > 0 {
			for _, f := range g.former {
				if len(p.holders[f]) == 0 && !p.refused[f] {
					addresses = append(addresses, f)
				}
			}
			for _, a := range addresses {
				erased[eventEmail{g.EventID, a}] = true
			}
			show(g.EventID, "guest", true, names, addresses)
		}
	}
	for _, g := range slices.Concat(mine, nobodys) {
		plan(p.planRow(g))
	}
	for _, g := range others {
		r := &plannedRow{g: g, others: true}
		for _, reg := range g.all() {
			key := MatchKey(deref(reg.Name))
			why := p.theirs(reg.Email, deref(reg.Name), false)
			switch {
			case !look[reg.Email]:
				r.stay = append(r.stay, reg)
			case why == "" && p.names[key] && p.members[key] == nil && !slices.ContainsFunc(t.Others, func(h EmailHolder) bool { return MatchKey(h.Name) == key }):
				r.erase = append(r.erase, reg) // put there by the address: the name says it is theirs
			default:
				if why == "" {
					why = KeptInUse // somebody's row all the same
				}
				r.stay = append(r.stay, reg)
				stays[eventEmail{g.EventID, reg.Email}] = why
				p.keep(reg.Email, deref(reg.Name), why)
			}
		}
		if len(r.erase) == 0 {
			p.shared = append(p.shared, g)
			continue
		}
		staying := r.stay
		r.stay = nil
		plan(r)
		r.stay = staying
	}

	// Luma can have had them under one more address, on a row that has one of these.
	for e := range erased {
		look[e.email] = true
		p.Emails = append(p.Emails, e.email)
	}
	slices.Sort(p.Emails)
	p.Emails = slices.Compact(p.Emails)
	if raw, err = json.Marshal(p.Emails); err != nil {
		return nil, err
	}
	emails = string(raw)
	if err := iter(q.q.QueryContext(ctx, `SELECT event_id, email FROM reflections WHERE email IN (SELECT value FROM json_each(?)) ORDER BY event_id, email`, emails)).each(func(rows *sql.Rows) error {
		var s eventEmail
		if err := rows.Scan(&s.event, &s.email); err != nil {
			return err
		}
		why, kept := stays[s]
		if !kept && !erased[s] {
			why = p.theirs(s.email, "", false)
		}
		if why != "" {
			p.keep(s.email, "", why)
			return nil
		}
		p.surveys = append(p.surveys, s)
		e := events[s.event]
		p.Visits = append(p.Visits, ErasedVisit{EventID: &e.ID, EventName: e.Name, StartsAt: e.StartsAt, Kind: "survey", Emails: []string{s.email}})
		if _, known := line[s]; !known {
			line[s] = len(p.Visits) - 1
		}
		return nil
	}); err != nil {
		return nil, err
	}
	for _, l := range luma {
		at := eventEmail{l.event, l.email}
		why := p.theirs(l.email, l.name, l.owned)
		if erased[at] && !p.foreign(l.name) || guestIDs[[2]string{l.event, l.guest}] {
			why = ""
		}
		l.erase = why == ""
		p.luma = append(p.luma, l.plannedLuma)
		if !l.erase {
			p.keep(l.email, l.name, why)
			continue
		}
		p.ids = append(p.ids, l.guest)
		show(l.event, "guest", false, []string{l.name}, []string{l.email})
	}
	for _, h := range hosts {
		if why := p.theirs(h.email, h.name, false); why != "" {
			p.keep(h.email, h.name, why)
			continue
		}
		p.hosts = append(p.hosts, h.plannedHost)
		show(h.event, "host", false, []string{h.name}, []string{h.email})
	}
	var waiting []namedRow
	for _, f := range files {
		v := ErasedVisit{EventName: f.name, StartsAt: f.startAt, Kind: "file"}
		changed := false
		stay := f.held
		stay.Guests = slices.DeleteFunc(slices.Clone(f.held.Guests), func(g GuestIn) bool {
			e := emailKey(g.Email)
			why := p.theirs(e, deref(g.Name), false)
			if (!look[e] || why != "") && (g.LumaGuestID == nil || !slices.Contains(p.ids, *g.LumaGuestID)) {
				if look[e] {
					p.keep(e, deref(g.Name), why)
				} else {
					waiting = append(waiting, namedRow{email: e, name: deref(g.Name), rows: 1})
				}
				return false
			}
			if g.LumaGuestID != nil && strings.TrimSpace(*g.LumaGuestID) != "" {
				p.ids = append(p.ids, *g.LumaGuestID)
			}
			v.add(p, []string{deref(g.Name)}, []string{e})
			changed = true
			return true
		})
		stay.Survey = slices.DeleteFunc(slices.Clone(f.held.Survey), func(r ReflectionIn) bool {
			e := emailKey(r.Email)
			if !look[e] {
				return false
			}
			if why := p.theirs(e, "", false); why != "" {
				p.keep(e, "", why)
				return false
			}
			v.add(p, nil, []string{e})
			changed = true
			return true
		})
		if changed {
			f.held = stay
			p.files = append(p.files, f.plannedFile)
			p.Visits = append(p.Visits, v)
		}
	}
	slices.SortStableFunc(p.Visits, func(a, b ErasedVisit) int { return strings.Compare(b.StartsAt, a.StartsAt) })
	asked, err := q.planReviews(ctx, p, emails)
	if err != nil {
		return nil, err
	}
	if err := q.planNames(ctx, p, waiting, asked); err != nil {
		return nil, err
	}
	slices.Sort(p.ids)
	p.ids = slices.Compact(p.ids)

	// Entries about them under somebody else: the visits that went from or to them, and answers
	// about them or their address.
	theirs := slices.DeleteFunc(slices.Clone(p.Emails), func(e string) bool { return !p.erasable(e) })
	if raw, err = json.Marshal(theirs); err != nil {
		return nil, err
	}
	p.audit, err = q.texts(ctx, `SELECT a.id FROM audit_log a WHERE a.action IN ('attendee.merged','attendance.moved','member_email.removed','match_review.confirmed','match_review.rejected')
	 AND NOT (a.entity_type = 'member' AND a.entity_id IS ?1) AND (a.before_json IS NOT NULL OR a.after_json IS NOT NULL)
	 AND (json_extract(a.before_json,'$.memberId') IS ?1 OR json_extract(a.after_json,'$.memberId') IS ?1
	  OR EXISTS (SELECT 1 FROM json_tree(json_array(json(a.before_json), json(a.after_json))) t WHERE t.type = 'text' AND lower(trim(t.value)) IN (SELECT value FROM json_each(?2)))) ORDER BY a.created_at, a.id`, t.PersonID, string(raw))
	if err != nil {
		return nil, err
	}
	if err := q.planAuditNames(ctx, p, asked); err != nil {
		return nil, err
	}
	slices.SortStableFunc(p.Kept, func(a, b KeptVisits) int { return strings.Compare(a.Email, b.Email) })
	return p, nil
}

// add puts names and emails on a line, without blanks and repeats.
func (v *ErasedVisit) add(p *ErasePlan, names, emails []string) {
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n != "" && !slices.Contains(v.Names, n) {
			v.Names = append(v.Names, n)
			v.OtherName = v.OtherName || len(p.names) > 0 && !p.names[MatchKey(n)]
		}
	}
	for _, e := range emails {
		if e != "" && !slices.Contains(v.Emails, e) {
			v.Emails = append(v.Emails, e)
		}
	}
}

// answers are what officers were asked and said about a member, by the guest's email.
type answers struct{ open, rejected map[string]bool }

// planReviews lists the "is this guest that member?" questions to delete: those about the member,
// and those with one of their addresses.
func (q *Queries) planReviews(ctx context.Context, p *ErasePlan, emails string) (answers, error) {
	said := answers{map[string]bool{}, map[string]bool{}}
	return said, iter(q.q.QueryContext(ctx, `SELECT r.id, r.email, r.guest_name, r.candidate_person_id = ?2, r.status
		FROM match_reviews r WHERE r.candidate_person_id = ?2 OR r.email IN (SELECT value FROM json_each(?1)) ORDER BY r.email, r.id`, emails, p.t.PersonID)).each(func(rows *sql.Rows) error {
		var id, email, name, status string
		var about bool
		if err := rows.Scan(&id, &email, &name, &about, &status); err != nil {
			return err
		}
		if about {
			said.open[email] = said.open[email] || status == "pending"
			said.rejected[email] = said.rejected[email] || status == "rejected"
		}
		if about || p.theirs(email, name, false) == "" {
			p.reviews = append(p.reviews, id)
		}
		return nil
	})
}

// namedRow is an email and a name somewhere Delete has no reason to erase.
type namedRow struct {
	email, name string
	member      bool // on another member's visit
	rows        int  // 0 for what only repeats a row
}

// mayStay says whether their name stays on a row and nothing on the list says so yet. A guest
// somebody said isn't them, or who has the same name and their own email, is another person.
func (p *ErasePlan) mayStay(email, name string, asked answers) bool {
	key := MatchKey(name)
	return (p.names[key] || asked.open[email]) && !asked.rejected[email] &&
		!slices.ContainsFunc(p.holders[email], func(h EmailHolder) bool { return MatchKey(h.Name) == key }) &&
		!slices.ContainsFunc(p.Kept, func(k KeptVisits) bool { return k.Email == email })
}

// planNames looks for their name everywhere else past events have one, and lists it as staying.
func (q *Queries) planNames(ctx context.Context, p *ErasePlan, all []namedRow, asked answers) error {
	if err := iter(q.q.QueryContext(ctx, `SELECT g.email, g.name, g.member_id IS NOT NULL, 1 FROM event_guests g WHERE g.member_id IS NOT ?1 AND g.name IS NOT NULL
		  AND NOT EXISTS (SELECT 1 FROM event_guest_addresses a WHERE a.guest_row_id = g.id AND a.former = 0)
		UNION ALL SELECT a.email, a.name, g.member_id IS NOT NULL, 1 FROM event_guest_addresses a JOIN event_guests g ON g.id = a.guest_row_id WHERE g.member_id IS NOT ?1 AND a.former = 0 AND a.name IS NOT NULL
		UNION ALL SELECT email, name, 0, 1 FROM luma_guests WHERE name IS NOT NULL
		UNION ALL SELECT email, name, 0, 1 FROM event_luma_hosts WHERE name IS NOT NULL
		UNION ALL SELECT email, name, 0, 0 FROM attendees WHERE name IS NOT NULL
		UNION ALL SELECT email, guest_name, 0, 0 FROM match_reviews WHERE candidate_person_id <> ?1`, p.t.PersonID)).each(func(rows *sql.Rows) error {
		var r namedRow
		err := rows.Scan(&r.email, &r.name, &r.member, &r.rows)
		r.email = emailKey(r.email)
		all = append(all, r)
		return err
	}); err != nil {
		return err
	}
	var found []KeptVisits
	for _, r := range all {
		why := KeptSameName
		switch {
		case !p.mayStay(r.email, r.name, asked):
			continue
		case p.known[r.email]:
			if why = p.theirs(r.email, r.name, false); why == "" {
				continue // it goes
			}
		case r.member:
			why = KeptInUse
		case asked.open[r.email]:
			why = KeptUnanswered
		}
		i := slices.IndexFunc(found, func(k KeptVisits) bool { return k.Email == r.email && k.Reason == why })
		if i < 0 {
			i, found = len(found), append(found, KeptVisits{Email: r.email, Reason: why})
		}
		found[i].add(r.name, r.rows)
	}
	for _, k := range found {
		k.Rows = max(k.Rows, 1)
		p.Kept = append(p.Kept, k)
	}
	return nil
}

// planAuditNames does the same for the entries about visits that changed hands, and about
// attendees: what is theirs by name and address is blanked, and the rest is about somebody else.
func (q *Queries) planAuditNames(ctx context.Context, p *ErasePlan, asked answers) error {
	var found []KeptVisits
	if err := iter(q.q.QueryContext(ctx, `SELECT DISTINCT a.id, json_extract(t.value,'$.email'), json_extract(t.value,'$.name') FROM audit_log a, json_tree(json_array(json(a.before_json), json(a.after_json))) t
		WHERE a.action IN ('attendee.merged','attendance.moved') AND (a.before_json IS NOT NULL OR a.after_json IS NOT NULL) AND NOT (a.entity_type = 'member' AND a.entity_id IS ?1)
		 AND t.type = 'object' AND json_extract(t.value,'$.email') IS NOT NULL AND json_extract(t.value,'$.name') IS NOT NULL ORDER BY 2, 1`, p.t.PersonID)).each(func(rows *sql.Rows) error {
		var id, email, name string
		if err := rows.Scan(&id, &email, &name); err != nil {
			return err
		}
		switch {
		case !p.names[MatchKey(name)] || slices.Contains(p.audit, id):
			return nil
		case p.known[email] && p.theirs(email, name, false) == "":
			p.audit = append(p.audit, id)
			return nil
		case !p.mayStay(email, name, asked):
			return nil
		}
		i := slices.IndexFunc(found, func(k KeptVisits) bool { return k.Email == email })
		if i < 0 {
			i, found = len(found), append(found, KeptVisits{Email: email, Reason: KeptAuditLog})
		}
		found[i].add(name, 1)
		return nil
	}); err != nil {
		return err
	}
	p.Kept = append(p.Kept, found...)
	return nil
}

// AuditIDs are the entries filed under somebody else that Erase's caller names in the deletion's
// own entry, so ScrubMemberAudit may blank them.
func (p *ErasePlan) AuditIDs() []string { return append([]string{}, p.audit...) }

// anonymousEmail is the address an erased guest gets. It differs for every row, so the rows can't
// be joined back into one person.
func anonymousEmail() (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "removed-" + hex.EncodeToString(raw) + "@removed.invalid", nil
}

// Erase applies a plan made in the same transaction, and returns how many guest rows it erased.
// Their status and check-in stay, so event totals don't move, and so does the link between a guest
// and their survey answer. A registration of somebody else that was filed under the member
// becomes an attendee's; run MergeAttendees once the member is gone to give it to its owner.
func (q *Queries) Erase(ctx context.Context, p *ErasePlan, now int64) (int, error) {
	n := 0
	as := map[eventEmail]string{} // the address that took an erased one's place
	surveys := map[eventEmail]bool{}
	for _, s := range p.surveys {
		surveys[s] = true
	}
	var lost []string // attendees who lost a row
	for _, r := range p.rows {
		g := r.g
		if r.others && len(r.stay) > 0 {
			// The other member keeps their row; what isn't theirs goes to one of its own first.
			one := &guestRow{ID: auth.UUID(), EventID: g.EventID, BatchID: g.BatchID, Source: g.Source, CreatedAt: g.CreatedAt, fresh: true}
			one.registration = *r.erase[0]
			if len(r.erase) > 1 {
				one.add(r.erase[1:]...)
			}
			for _, reg := range r.erase {
				g.take(reg.Email)
			}
			if err := q.saveGuestRow(ctx, g); err != nil {
				return 0, err
			}
			p.shared = append(p.shared, g)
			g, r.stay = one, nil
		}
		if len(r.erase) == 0 {
			if g.MemberID != nil {
				if err := q.releaseRows(ctx, g, r.stay, now); err != nil {
					return 0, err
				}
			}
			continue
		}
		n++
		if g.AttendeeID != nil {
			lost = append(lost, *g.AttendeeID)
		}
		anonymous, err := anonymousEmail()
		if err != nil {
			return 0, err
		}
		theirs := append([]string{}, g.former...)
		for _, reg := range r.erase {
			theirs = append(theirs, reg.Email)
		}
		for _, reg := range r.stay {
			g.take(reg.Email)
		}
		g.parts, g.former = nil, nil
		g.registration = registration{Email: anonymous, Status: g.Status, Registered: g.Registered, CheckedIn: g.CheckedIn}
		answered := false
		for _, e := range theirs {
			at := eventEmail{g.EventID, e}
			if as[at] = anonymous; !surveys[at] {
				continue
			}
			if answered { // a second survey answer needs an address of its own
				if as[at], err = anonymousEmail(); err != nil {
					return 0, err
				}
				g.former = append(g.former, as[at])
			}
			answered = true
		}
		g.MemberID, g.AttendeeID, g.Match = nil, nil, "none"
		save := q.saveGuestRow
		if g.fresh {
			save = q.insertGuestRow
		}
		if err := save(ctx, g); err != nil {
			return 0, err
		}
		for _, reg := range r.stay {
			if err := q.newAttendeeRow(ctx, g, reg, now); err != nil {
				return 0, err
			}
		}
	}
	// An address of theirs that another guest replaced on Luma only says whose a survey answer is.
	for _, r := range p.rows {
		if len(r.erase) == 0 {
			p.shared = append(p.shared, r.g)
		}
	}
	for _, g := range p.shared {
		for _, e := range g.former {
			at := eventEmail{g.EventID, e}
			if !slices.Contains(p.Emails, e) || !p.erasable(e) {
				continue
			}
			anonymous, err := anonymousEmail()
			if err != nil {
				return 0, err
			}
			if as[at] == "" {
				as[at] = anonymous
			}
			if err := q.Exec(ctx, `UPDATE event_guest_addresses SET email = ? WHERE guest_row_id = ? AND email = ?`, anonymous, g.ID, e); err != nil {
				return 0, err
			}
		}
	}
	place := func(event, email string) (string, error) {
		if a := as[eventEmail{event, email}]; a != "" {
			return a, nil
		}
		a, err := anonymousEmail()
		as[eventEmail{event, email}] = a
		return a, err
	}
	for _, s := range p.surveys {
		a, err := place(s.event, s.email)
		if err != nil {
			return 0, err
		}
		if err := q.Exec(ctx, `UPDATE reflections SET email = ? WHERE event_id = ? AND email = ?`, a, s.event, s.email); err != nil {
			return 0, err
		}
	}
	for _, l := range p.luma {
		if !l.erase {
			if err := q.Exec(ctx, `UPDATE luma_guests SET member_id = NULL WHERE event_id = ? AND guest_id = ? AND member_id = ?`, l.event, l.guest, p.t.PersonID); err != nil {
				return 0, err
			}
			continue
		}
		a, err := place(l.event, l.email)
		if err != nil {
			return 0, err
		}
		if err := q.Exec(ctx, `UPDATE luma_guests SET email = ?, name = NULL, member_id = NULL WHERE event_id = ? AND guest_id = ?`, a, l.event, l.guest); err != nil {
			return 0, err
		}
	}
	for _, h := range p.hosts {
		if err := q.Exec(ctx, `DELETE FROM event_luma_hosts WHERE event_id = ? AND host_id = ?`, h.event, h.host); err != nil {
			return 0, err
		}
		if err := q.Exec(ctx, `INSERT INTO erased_hosts(event_id, host_id) VALUES(?,?) ON CONFLICT DO NOTHING`, h.event, h.host); err != nil {
			return 0, err
		}
	}
	for _, id := range p.ids {
		if err := q.Exec(ctx, `INSERT INTO erased_guests(luma_guest_id) VALUES(?) ON CONFLICT DO NOTHING`, id); err != nil {
			return 0, err
		}
	}
	for _, f := range p.files {
		raw, err := json.Marshal(f.held)
		if err != nil {
			return 0, err
		}
		if err := q.Exec(ctx, `UPDATE import_batches SET held_json = ? WHERE id = ? AND held_json IS NOT NULL`, string(raw), f.id); err != nil {
			return 0, err
		}
	}
	for _, id := range p.reviews {
		if err := q.Exec(ctx, `DELETE FROM match_reviews WHERE id = ?`, id); err != nil {
			return 0, err
		}
	}
	if err := q.Exec(ctx, `UPDATE event_guests SET match = 'none' WHERE match = 'name_pending'
		AND NOT EXISTS (SELECT 1 FROM match_reviews r WHERE r.attendee_id = event_guests.attendee_id AND r.status = 'pending')`); err != nil {
		return 0, err
	}
	if err := q.Exec(ctx, `DELETE FROM member_emails WHERE person_id = ?`, p.t.PersonID); err != nil {
		return 0, err
	}
	if err := q.eraseAttendees(ctx, p); err != nil {
		return 0, err
	}
	if err := q.keepApart(ctx, p); err != nil {
		return 0, err
	}
	return n, q.dropUnseenAttendees(ctx, lost)
}

// keepApart marks the guests who stay under an address another member has too, with a name that
// isn't that member's: once the address is the other member's alone, it would put them in that
// member's history.
func (q *Queries) keepApart(ctx context.Context, p *ErasePlan) error {
	raw, err := json.Marshal(p.Emails)
	if err != nil {
		return err
	}
	left, err := q.guestRows(ctx, `member_id IS NULL AND email IN (SELECT value FROM json_each(?))`, string(raw))
	if err != nil {
		return err
	}
	for _, g := range left {
		key, holders := MatchKey(deref(g.Name)), p.holders[g.Email]
		if key == "" || len(holders) == 0 || slices.ContainsFunc(holders, func(h EmailHolder) bool { return MatchKey(h.Name) == key }) {
			continue
		}
		if err := q.Exec(ctx, `INSERT INTO guests_apart(guest_row_id) VALUES(?) ON CONFLICT DO NOTHING`, g.ID); err != nil {
			return err
		}
	}
	return nil
}

// eraseAttendees deletes the attendees who were the member. One who keeps rows is somebody else,
// so only the member's name goes from them.
func (q *Queries) eraseAttendees(ctx context.Context, p *ErasePlan) error {
	raw, err := json.Marshal(p.Emails)
	if err != nil {
		return err
	}
	var all []attendee
	if err := iter(q.q.QueryContext(ctx, `SELECT `+attendeeCols+` FROM attendees WHERE email IN (SELECT value FROM json_each(?))`, string(raw))).each(func(rows *sql.Rows) error {
		var a attendee
		err := a.scan(rows)
		all = append(all, a)
		return err
	}); err != nil {
		return err
	}
	for _, a := range all {
		var name *string
		var rows int
		if err := q.q.QueryRowContext(ctx, `SELECT count(*), max(name) FROM event_guests WHERE attendee_id = ?`, a.ID).Scan(&rows, &name); err != nil {
			return err
		}
		if rows == 0 && p.theirs(a.Email, deref(a.Name), false) == "" {
			if err := q.Exec(ctx, `DELETE FROM attendees WHERE id = ?`, a.ID); err != nil {
				return err
			}
		} else if p.names[MatchKey(deref(a.Name))] && p.theirs(a.Email, deref(a.Name), false) == "" {
			if err := q.Exec(ctx, `UPDATE attendees SET name = ? WHERE id = ?`, name, a.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// releaseRows gives a member's whole row to the attendees its registrations belong to.
func (q *Queries) releaseRows(ctx context.Context, g *guestRow, regs []*registration, now int64) error {
	own := *regs[0]
	g.registration, g.parts = own, nil
	if err := q.fileUnderAttendee(ctx, g, now); err != nil {
		return err
	}
	if err := q.saveGuestRow(ctx, g); err != nil {
		return err
	}
	for _, r := range regs[1:] {
		if err := q.newAttendeeRow(ctx, g, r, now); err != nil {
			return err
		}
	}
	return nil
}

// newAttendeeRow files one registration of a combined row on its own.
func (q *Queries) newAttendeeRow(ctx context.Context, from *guestRow, r *registration, now int64) error {
	g := &guestRow{ID: auth.UUID(), EventID: from.EventID, registration: *r, BatchID: from.BatchID, Source: from.Source, CreatedAt: from.CreatedAt}
	if err := q.fileUnderAttendee(ctx, g, now); err != nil {
		return err
	}
	return q.insertGuestRow(ctx, g)
}

func (q *Queries) fileUnderAttendee(ctx context.Context, g *guestRow, now int64) error {
	seen := now
	if g.Registered != nil {
		seen = min(seen, *g.Registered)
	}
	a, _, err := q.attendeeFor(ctx, g.Email, g.Name, seen, now)
	g.MemberID, g.AttendeeID, g.Match = nil, &a.ID, "none"
	return err
}

// SettleAttendance sorts a member's past events once, when the 30 days of their removal are over
// and their names and emails are about to be erased: afterwards the rows filed under them are
// theirs, and the names on those are all that says who they were. So only rows with their name, or
// none, are filed under them. Whatever else another person may own goes to an attendee, where Delete
// looks at it again.
func (q *Queries) SettleAttendance(ctx context.Context, t MemberTrace, now int64) error {
	p, err := q.PlanErase(ctx, t)
	if err != nil {
		return err
	}
	var lost []string
	for _, r := range p.rows {
		g := r.g
		if r.others {
			continue
		}
		if g.MemberID == nil {
			// From while they were away, or from before anyone knew whose it was.
			if len(r.stay) > 0 || !p.own[g.Email] || p.foreign(deref(g.Name)) {
				continue
			}
			if g.AttendeeID != nil {
				lost = append(lost, *g.AttendeeID)
			}
			if _, err := q.giveToMember(ctx, g, []string{g.Email}, MemberMatch{t.PersonID, "email"}); err != nil {
				return err
			}
			continue
		}
		var others []*registration
		for _, reg := range g.all() {
			if p.foreign(deref(reg.Name)) || p.theirs(reg.Email, deref(reg.Name), true) != "" {
				c := *reg
				others = append(others, &c)
			}
		}
		switch {
		case len(others) == 0:
		case len(others) == len(g.all()):
			// Their own old address goes too, unless it says whose a survey answer is: Delete finds it
			// by that answer.
			g.former = slices.DeleteFunc(g.former, func(e string) bool {
				return p.erasable(e) && !slices.Contains(p.surveys, eventEmail{g.EventID, e})
			})
			if err := q.releaseRows(ctx, g, others, now); err != nil {
				return err
			}
		default:
			for _, reg := range others {
				g.take(reg.Email)
			}
			if err := q.saveGuestRow(ctx, g); err != nil {
				return err
			}
			for _, reg := range others {
				if err := q.newAttendeeRow(ctx, g, reg, now); err != nil {
					return err
				}
			}
		}
	}
	if err := q.keepApart(ctx, p); err != nil {
		return err
	}
	return q.dropUnseenAttendees(ctx, lost)
}

// RejoinEvents gives a member who is back the events they were at while they were away.
func (q *Queries) RejoinEvents(ctx context.Context, personID string, who AuditEntry) (int, error) {
	moved, err := q.MergeAttendees(ctx, who)
	if err != nil {
		return 0, err
	}
	return moved, q.Exec(ctx, `UPDATE luma_guests SET member_id = ?1 WHERE member_id IS NULL AND lower(trim(email)) IN (SELECT email FROM member_email WHERE person_id = ?1)`, personID)
}

// ErasedGuests says which of these Luma guest ids are people Delete erased, compared trimmed: an earlier release kept spaces.
func (q *Queries) ErasedGuests(ctx context.Context, ids []string) (map[string]bool, error) {
	raw, err := json.Marshal(append([]string{}, ids...))
	if err != nil {
		return nil, err
	}
	found, err := q.texts(ctx, `SELECT trim(luma_guest_id, char(9,10,13,32)) AS id FROM erased_guests WHERE id IN (SELECT value FROM json_each(?))`, string(raw))
	out := make(map[string]bool, len(found))
	for _, id := range found {
		out[id] = true
	}
	return out, err
}

// AnonymousLumaEmail is the address the Luma guest list has for an erased guest, or a new one.
func (q *Queries) AnonymousLumaEmail(ctx context.Context, eventID, guestID string) (string, error) {
	var email string
	err := q.q.QueryRowContext(ctx, `SELECT email FROM luma_guests WHERE event_id = ? AND guest_id = ?`, eventID, guestID).Scan(&email)
	if err == nil && strings.HasSuffix(email, "@removed.invalid") {
		return email, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return anonymousEmail()
}
