package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/luma"
)

// Who each guest is (migration 0058). Every way guests arrive (CSV import, the ingest API,
// Luma Plus) goes through AttachGuests: an email finds a member, a full name only asks an
// officer, and everyone else is an attendee with a history of their own. MergeAttendees
// moves that history to the member once the email is theirs. Attendance never lands on a
// person by guesswork: an email or a name that could be two people's is nobody's.

// Where a guest row came from.
const (
	SourceCSV    = "csv"
	SourceAPI    = "api"
	SourceIngest = "ingest"
)

var plainLetters = func() map[rune]string {
	m := map[rune]string{'ß': "ss", 'æ': "ae", 'œ': "oe", 'þ': "th"}
	for plain, accented := range map[string]string{
		"a": "àáâãäåāăąǎ", "c": "çćĉċč", "d": "ďđð", "e": "èéêëēĕėęě", "g": "ĝğġģ", "h": "ĥħ", "i": "ìíîïĩīĭįıǐ",
		"j": "ĵ", "k": "ķ", "l": "ĺļľŀł", "n": "ñńņňŉ", "o": "òóôõöøōŏőơǒ", "r": "ŕŗř", "s": "śŝşšș", "t": "ţťŧț",
		"u": "ùúûüũūŭůűųưǔǖǘǚǜ", "w": "ŵ", "y": "ýÿŷ", "z": "źżž",
	} {
		for _, r := range accented {
			m[r] = plain
		}
	}
	// The Vietnamese letters U+1EA0..1EF9 are laid out by base letter.
	for _, v := range []struct {
		from, to rune
		plain    string
	}{{0x1ea0, 0x1eb7, "a"}, {0x1eb8, 0x1ec7, "e"}, {0x1ec8, 0x1ecb, "i"}, {0x1ecc, 0x1ee3, "o"}, {0x1ee4, 0x1ef1, "u"}, {0x1ef2, 0x1ef9, "y"}} {
		for r := v.from; r <= v.to; r++ {
			m[r] = v.plain
		}
	}
	return m
}()

// MatchKey reduces a person's name or an event title to what is compared: case, accents,
// punctuation and extra spaces do not count.
func MatchKey(s string) string {
	var b strings.Builder
	space := false
	for _, r := range Fold(s) {
		switch {
		case r == '\'' || r == '’' || r == '‘' || r == '`' || unicode.Is(unicode.Mn, r):
			continue // O'Brien is OBrien; a combining accent belongs to the letter before it
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		if p, ok := plainLetters[r]; ok {
			b.WriteString(p)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// MemberMatch is the member an email belongs to and how that is known: "email" (D1 holds it)
// or "alias" (an officer confirmed it, member_emails).
type MemberMatch struct{ PersonID, Via string }

// MemberMatches maps every folded email that is one member's to that member, by the rule in
// the member_email view. An email two members could claim is nobody's.
func (q *Queries) MemberMatches(ctx context.Context) (map[string]MemberMatch, error) {
	out := map[string]MemberMatch{}
	err := iter(q.q.QueryContext(ctx, `SELECT email, person_id, via FROM member_email`)).each(func(rows *sql.Rows) error {
		var email string
		var m MemberMatch
		if err := rows.Scan(&email, &m.PersonID, &m.Via); err != nil {
			return err
		}
		out[Fold(email)] = m
		return nil
	})
	return out, err
}

// memberNames maps the match key of each member's full name to the members who have it.
func (q *Queries) memberNames(ctx context.Context) (map[string][]string, error) {
	out := map[string][]string{}
	err := iter(q.q.QueryContext(ctx, `SELECT person_id, first_name, last_name FROM members_mirror`)).each(func(rows *sql.Rows) error {
		var id, first, last string
		if err := rows.Scan(&id, &first, &last); err != nil {
			return err
		}
		if MatchKey(first) != "" && MatchKey(last) != "" {
			key := MatchKey(first + " " + last)
			out[key] = append(out[key], id)
		}
		return nil
	})
	return out, err
}

// calledNames is the same with their preferred names too.
func (q *Queries) calledNames(ctx context.Context) (map[string][]string, error) {
	out := map[string][]string{}
	return out, iter(q.q.QueryContext(ctx, `SELECT person_id, first_name, last_name, coalesce(json_extract(record_json,'$.preferred_name'),'') FROM members_mirror`)).each(func(rows *sql.Rows) error {
		var id, first, last, preferred string
		err := rows.Scan(&id, &first, &last, &preferred)
		for _, f := range []string{first, preferred} {
			if key := MatchKey(f + " " + last); MatchKey(f) != "" && MatchKey(last) != "" && !slices.Contains(out[key], id) {
				out[key] = append(out[key], id)
			}
		}
		return err
	})
}

// registration is one sign-up for an event: one address, as it arrived.
type registration struct {
	Email                 string
	Name, GuestID, Status *string
	Registered, CheckedIn *int64
}

// guestRow is a stored event_guests row: one person at one event. Its own fields are the
// registration, or all of the person's registrations combined when parts holds several.
type guestRow struct {
	ID, EventID string
	registration
	MemberID, AttendeeID *string
	Match                string
	BatchID, Source      *string
	CreatedAt            int64
	parts                []*registration // every registration, when there is more than one
	former               []string        // addresses the guest replaced on Luma
	stored               bool            // event_guest_addresses has rows for it
	fresh                bool            // added by the running AttachGuests call
}

func (q *Queries) guestRows(ctx context.Context, where string, args ...any) ([]*guestRow, error) {
	var out []*guestRow
	byID := map[string]*guestRow{}
	err := iter(q.q.QueryContext(ctx, `SELECT id, event_id, email, name, luma_guest_id, approval_status, registered_at, checked_in_at, member_id, attendee_id, match, batch_id, source, created_at
		FROM event_guests WHERE `+where+` ORDER BY created_at, event_id, id`, args...)).each(func(rows *sql.Rows) error {
		g := &guestRow{}
		if err := rows.Scan(&g.ID, &g.EventID, &g.Email, &g.Name, &g.GuestID, &g.Status, &g.Registered, &g.CheckedIn, &g.MemberID, &g.AttendeeID, &g.Match, &g.BatchID, &g.Source, &g.CreatedAt); err != nil {
			return err
		}
		out, byID[g.ID] = append(out, g), g
		return nil
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	err = iter(q.q.QueryContext(ctx, `SELECT guest_row_id, email, former, name, luma_guest_id, approval_status, registered_at, checked_in_at FROM event_guest_addresses
		WHERE guest_row_id IN (SELECT id FROM event_guests WHERE `+where+`) ORDER BY email`, args...)).each(func(rows *sql.Rows) error {
		var id string
		var former bool
		r := &registration{}
		if err := rows.Scan(&id, &r.Email, &former, &r.Name, &r.GuestID, &r.Status, &r.Registered, &r.CheckedIn); err != nil {
			return err
		}
		g := byID[id]
		g.stored = true
		switch {
		case former:
			g.former = append(g.former, r.Email)
		case r.Email == g.Email:
			g.parts = append([]*registration{r}, g.parts...)
		default:
			g.parts = append(g.parts, r)
		}
		return nil
	})
	return out, err
}

func (q *Queries) insertGuestRow(ctx context.Context, g *guestRow) error {
	if err := q.Exec(ctx, `INSERT INTO event_guests(id, event_id, email, name, luma_guest_id, approval_status, registered_at, checked_in_at, member_id, attendee_id, match, batch_id, source, created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		g.ID, g.EventID, g.Email, g.Name, g.GuestID, g.Status, g.Registered, g.CheckedIn, g.MemberID, g.AttendeeID, g.Match, g.BatchID, g.Source, g.CreatedAt); err != nil {
		return err
	}
	return q.saveAddresses(ctx, g)
}

func (q *Queries) saveGuestRow(ctx context.Context, g *guestRow) error {
	if err := q.Exec(ctx, `UPDATE event_guests SET email=?, name=?, luma_guest_id=?, approval_status=?, registered_at=?, checked_in_at=?, member_id=?, attendee_id=?, match=? WHERE id=?`,
		g.Email, g.Name, g.GuestID, g.Status, g.Registered, g.CheckedIn, g.MemberID, g.AttendeeID, g.Match, g.ID); err != nil {
		return err
	}
	return q.saveAddresses(ctx, g)
}

func (q *Queries) saveAddresses(ctx context.Context, g *guestRow) error {
	if g.stored {
		if err := q.Exec(ctx, `DELETE FROM event_guest_addresses WHERE guest_row_id = ?`, g.ID); err != nil {
			return err
		}
	}
	g.stored = len(g.parts) > 0 || len(g.former) > 0
	for _, r := range g.parts {
		if err := q.Exec(ctx, `INSERT INTO event_guest_addresses(guest_row_id, event_id, email, name, luma_guest_id, approval_status, registered_at, checked_in_at) VALUES(?,?,?,?,?,?,?,?)`,
			g.ID, g.EventID, r.Email, r.Name, r.GuestID, r.Status, r.Registered, r.CheckedIn); err != nil {
			return err
		}
	}
	for _, email := range g.former {
		if err := q.Exec(ctx, `INSERT INTO event_guest_addresses(guest_row_id, event_id, email, former) VALUES(?,?,?,1)`, g.ID, g.EventID, email); err != nil {
			return err
		}
	}
	return nil
}

func (q *Queries) deleteGuestRow(ctx context.Context, g *guestRow) error {
	return q.Exec(ctx, `DELETE FROM event_guests WHERE id = ?`, g.ID)
}

// all lists the row's registrations.
func (g *guestRow) all() []*registration {
	if len(g.parts) > 0 {
		return g.parts
	}
	return []*registration{&g.registration}
}

func (g *guestRow) byEmail(email string) *registration {
	for _, r := range g.all() {
		if r.Email == email {
			return r
		}
	}
	return nil
}

func (g *guestRow) byGuestID(id string) *registration {
	for _, r := range g.all() {
		if r.GuestID != nil && *r.GuestID == id {
			return r
		}
	}
	return nil
}

// combine works the row out again from its registrations: the first address, the earliest
// registration, any check-in, and a status that counts as registered if one does.
func (g *guestRow) combine() {
	if len(g.parts) == 0 {
		return
	}
	g.registration = *g.parts[0]
	for _, r := range g.parts[1:] {
		g.absorb(r)
	}
}

// add brings in more registrations of the same person at the event.
func (g *guestRow) add(rs ...*registration) {
	if len(g.parts) == 0 {
		own := g.registration
		g.parts = []*registration{&own}
	}
	for _, r := range rs {
		c := *r
		g.parts = append(g.parts, &c)
	}
	g.combine()
}

// take removes one of several registrations.
func (g *guestRow) take(email string) {
	g.parts = slices.DeleteFunc(g.parts, func(r *registration) bool { return r.Email == email })
	g.combine()
	if len(g.parts) == 1 {
		g.parts = nil
	}
}

// remember keeps addresses the guest no longer uses.
func (g *guestRow) remember(emails ...string) {
	for _, e := range emails {
		if !slices.Contains(g.former, e) {
			g.former = append(g.former, e)
		}
	}
	g.former = slices.DeleteFunc(g.former, func(e string) bool { return g.byEmail(e) != nil })
}

func (r *registration) absorb(o *registration) {
	if !luma.IsRegistered(r.Status, r.CheckedIn != nil) && luma.IsRegistered(o.Status, o.CheckedIn != nil) {
		r.Status = o.Status
	}
	r.Registered, r.CheckedIn = earliest(r.Registered, o.Registered), earliest(r.CheckedIn, o.CheckedIn)
	if r.Name == nil {
		r.Name = o.Name
	}
	if r.GuestID == nil {
		r.GuestID = o.GuestID
	}
}

func earliest(a, b *int64) *int64 {
	if a == nil || (b != nil && *b < *a) {
		return b
	}
	return a
}

// GuestIn is one guest to attach. Nil fields keep the stored value; names in Clear are set
// to NULL (an explicit JSON null from the ingest API).
type GuestIn struct {
	ID             string   `json:"-"` // empty: a new id
	Email          string   `json:"email"`
	Name           *string  `json:"name,omitempty"`
	LumaGuestID    *string  `json:"lumaGuestId,omitempty"`
	ApprovalStatus *string  `json:"approvalStatus,omitempty"`
	RegisteredAt   *int64   `json:"registeredAt,omitempty"`
	CheckedInAt    *int64   `json:"checkedInAt,omitempty"`
	Clear          []string `json:"-"` // name | lumaGuestId | approvalStatus | registeredAt | checkedInAt
}

// merge writes the incoming values over the stored ones.
func (r *registration) merge(in GuestIn) {
	set(&r.Name, in.Name)
	set(&r.GuestID, in.LumaGuestID)
	set(&r.Status, in.ApprovalStatus)
	set(&r.Registered, in.RegisteredAt)
	set(&r.CheckedIn, in.CheckedInAt)
	for _, field := range in.Clear {
		switch field {
		case "name":
			r.Name = nil
		case "lumaGuestId":
			r.GuestID = nil
		case "approvalStatus":
			r.Status = nil
		case "registeredAt":
			r.Registered = nil
		case "checkedInAt":
			r.CheckedIn = nil
		}
	}
}

func set[T any](dst **T, v *T) {
	if v != nil {
		*dst = v
	}
}

// GuestSource says how guests arrived. BatchID is the import_batches row of a CSV. Who is the
// actor for the audit entry of a visit that changes hands; nobody when Luma sent the guests.
type GuestSource struct {
	Kind    string
	BatchID *string
	Who     AuditEntry
}

// AttachResult counts what AttachGuests did. Members, Reviews, AttendeesNew, AttendeesKnown
// and AlreadyImported sort every guest into one group; Matches are the reviews of this call.
type AttachResult struct {
	Created, Updated             int
	Members, Reviews             int
	AttendeesNew, AttendeesKnown int
	AlreadyImported              int
	Erased                       int // left out: a member with this Luma guest id was deleted for good
	Matches                      []MatchReview
	Shared                       []SharedName
}

// withoutErased is a copy of the list without the people Delete erased, and how many that were.
func (q *Queries) withoutErased(ctx context.Context, guests []GuestIn) ([]GuestIn, int, error) {
	var ids []string
	for _, g := range guests {
		if g.LumaGuestID != nil {
			ids = append(ids, strings.TrimSpace(*g.LumaGuestID))
		}
	}
	erased, err := q.ErasedGuests(ctx, ids)
	out := slices.DeleteFunc(slices.Clone(guests), func(g GuestIn) bool { return g.LumaGuestID != nil && erased[strings.TrimSpace(*g.LumaGuestID)] })
	return out, len(guests) - len(out), err
}

// SharedName is a new attendee with a name several members have, so nobody is asked about them.
type SharedName struct {
	GuestName, Email string
	Members          int
}

// matcher is what deciding who a guest is needs, read once per call.
type matcher struct {
	members map[string]MemberMatch
	names   map[string][]string
	asked   map[string]string // who each attendee with an open question may be
	expired map[string]bool   // members removed more than 30 days ago
	apart   map[string]bool   // guest rows that aren't a member's because of their address (guests_apart)
	away    map[string]bool   // emails of members who are removed and can still come back
	called  map[string][]string
	batch   *string
	now     int64
}

func (q *Queries) newMatcher(ctx context.Context, batch *string, now int64) (*matcher, error) {
	m := &matcher{asked: map[string]string{}, expired: map[string]bool{}, apart: map[string]bool{}, away: map[string]bool{}, batch: batch, now: now}
	var err error
	if m.members, err = q.MemberMatches(ctx); err != nil {
		return nil, err
	}
	if m.names, err = q.memberNames(ctx); err != nil {
		return nil, err
	}
	gone, err := q.RemovedMembers(ctx)
	if err != nil {
		return nil, err
	}
	listed, err := q.texts(ctx, `SELECT s.person_id FROM member_status s JOIN members_mirror m ON m.person_id = s.person_id`)
	if err != nil {
		return nil, err
	}
	for _, s := range gone {
		if slices.Contains(listed, s.PersonID) {
			continue
		}
		m.expired[s.PersonID] = s.State == MemberExpired
		people, _, err := s.people()
		if err != nil {
			return nil, err
		}
		for _, p := range people {
			for _, e := range p.Emails() {
				m.away[emailKey(e)] = true
			}
		}
	}
	apart, err := q.texts(ctx, `SELECT guest_row_id FROM guests_apart`)
	if err != nil {
		return nil, err
	}
	for _, id := range apart {
		m.apart[id] = true
	}
	if m.called, err = q.calledNames(ctx); err != nil {
		return nil, err
	}
	return m, iter(q.q.QueryContext(ctx, `SELECT attendee_id, candidate_person_id FROM match_reviews WHERE status = 'pending' AND attendee_id IS NOT NULL`)).each(func(rows *sql.Rows) error {
		var id, person string
		err := rows.Scan(&id, &person)
		m.asked[id] = person
		return err
	})
}

// setApart says that a guest isn't this member's, whatever the address says: an address they share
// with someone who was removed or deleted, and a name that isn't theirs.
func (m *matcher) setApart(row, email string, name *string, person string) bool {
	return (m.apart[row] || m.away[emailKey(email)]) && m.somebodyElse(name, person)
}

// somebodyElse says that a name is there and isn't this member's.
func (m *matcher) somebodyElse(name *string, person string) bool {
	return name != nil && MatchKey(*name) != "" && !slices.Contains(m.called[MatchKey(*name)], person)
}

// named is the one member with this full name, or "" when nobody or more than one has it.
func (m *matcher) named(name *string) string {
	if name != nil {
		if ids := m.names[MatchKey(*name)]; len(ids) == 1 {
			return ids[0]
		}
	}
	return ""
}

// guestIndex finds an event's rows by what identifies a guest.
type guestIndex struct{ email, guest, member map[string]*guestRow }

func (x *guestIndex) put(g *guestRow) {
	for _, r := range g.all() {
		x.email[r.Email] = g
		if r.GuestID != nil {
			x.guest[*r.GuestID] = g
		}
	}
	if g.MemberID != nil {
		x.member[*g.MemberID] = g
	}
}

func (x *guestIndex) drop(g *guestRow) {
	for _, r := range g.all() {
		delete(x.email, r.Email)
		if r.GuestID != nil {
			delete(x.guest, *r.GuestID)
		}
	}
	if g.MemberID != nil && x.member[*g.MemberID] == g {
		delete(x.member, *g.MemberID)
	}
}

// takenLast puts a guest who gives up an address on Luma before the one who takes it over, so
// neither is mistaken for the other. Guests who trade addresses with each other in one pass
// have no such order: no check-in is lost, but one can show on both, and the audit log has
// only the first move.
func (x *guestIndex) takenLast(guests []GuestIn) []GuestIn {
	at := map[string]int{}
	for i, g := range guests {
		if g.LumaGuestID != nil {
			at[*g.LumaGuestID] = i
		}
	}
	out, done := make([]GuestIn, 0, len(guests)), make([]bool, len(guests))
	var add func(i int)
	add = func(i int) {
		if done[i] {
			return
		}
		done[i] = true
		if row := x.email[guests[i].Email]; row != nil {
			if id := row.byEmail(guests[i].Email).GuestID; id != nil {
				if holder, ok := at[*id]; ok {
					add(holder)
				}
			}
		}
		out = append(out, guests[i])
	}
	for i := range guests {
		add(i)
	}
	return out
}

// AttachGuests adds guests to an event or updates the rows it has, and says whose each row
// is. A guest is the same registration by Luma guest id or by email, and the same row when
// they are the same member under another of their addresses, so repeating a call changes
// nothing. A member keeps their rows, with one exception: a guest who changes their address on
// Luma to another member's takes the visit along, with an attendance.moved entry.
func (q *Queries) AttachGuests(ctx context.Context, eventID string, guests []GuestIn, src GuestSource, now int64) (AttachResult, error) {
	var res AttachResult
	if len(guests) == 0 {
		return res, nil
	}
	m, err := q.newMatcher(ctx, src.BatchID, now)
	if err != nil {
		return res, err
	}
	stored, err := q.guestRows(ctx, `event_id = ?`, eventID)
	if err != nil {
		return res, err
	}
	index := &guestIndex{map[string]*guestRow{}, map[string]*guestRow{}, map[string]*guestRow{}}
	for _, g := range stored {
		index.put(g)
	}
	for _, g := range stored {
		for _, r := range g.all() {
			// An earlier release kept the spaces around an id. Two rows can't have the same one.
			if id := strings.TrimSpace(deref(r.GuestID)); id != "" && index.guest[id] == nil {
				delete(index.guest, *r.GuestID)
				r.GuestID, index.guest[id] = &id, g
			}
		}
	}
	guests, res.Erased, err = q.withoutErased(ctx, guests)
	if err != nil {
		return res, err
	}
	listed := map[string]bool{} // the Luma guest ids in this list
	for i := range guests {
		in := &guests[i]
		in.Email = strings.ToLower(strings.TrimSpace(in.Email))
		if in.LumaGuestID != nil && strings.TrimSpace(*in.LumaGuestID) == "" {
			in.LumaGuestID = nil
		}
		if in.LumaGuestID != nil {
			listed[*in.LumaGuestID] = true
		}
	}
	var left []string // attendees who lost this visit
	var moves moveLog
	for _, in := range index.takenLast(guests) {
		owner, owned := m.members[Fold(in.Email)]
		if owned && m.setApart("", in.Email, in.Name, owner.PersonID) {
			owner, owned = MemberMatch{}, false
		}
		f, err := q.followGuest(ctx, index, in, owner.PersonID, m.expired)
		if err != nil {
			return res, err
		}
		left = append(left, f.gone...)

		row, created := f.row, false
		switch {
		case row != nil:
			index.drop(row)
			r := row.byEmail(in.Email)
			if in.LumaGuestID != nil && r.GuestID != nil && *r.GuestID != *in.LumaGuestID && !listed[*r.GuestID] &&
				luma.IsRegistered(r.Status, false) && !luma.IsRegistered(in.ApprovalStatus, false) {
				// Another Luma listing of the event does not have them as registered. The one that
				// does is still right, and its guest id stays so that it can take that back.
				in.LumaGuestID, in.ApprovalStatus = nil, nil
			}
			if row.MemberID != nil && m.expired[*row.MemberID] {
				// The names on their rows are all that still says who they were: see PlanErase.
				in.Name, in.Clear = nil, slices.DeleteFunc(slices.Clone(in.Clear), func(f string) bool { return f == "name" })
			}
			r.merge(in)
			row.combine()
		default:
			g := f.split
			if g == nil {
				g, created = &guestRow{fresh: true}, true
			}
			g.Email = in.Email
			g.registration.merge(in)
			if owned {
				row = index.member[owner.PersonID]
			}
			if row != nil { // a member's second address at this event
				created = false
				index.drop(row)
				row.add(&g.registration)
				row.remember(g.former...)
				break
			}
			row = g
			row.ID, row.EventID, row.Match, row.BatchID, row.Source, row.CreatedAt = in.ID, eventID, "none", src.BatchID, &src.Kind, now
			if row.ID == "" {
				row.ID = auth.UUID()
			}
			if err := q.insertGuestRow(ctx, row); err != nil {
				return res, err
			}
		}
		if created {
			res.Created++
		} else {
			res.Updated++
		}

		if owned && row.MemberID == nil && m.setApart(row.ID, in.Email, row.Name, owner.PersonID) {
			owned = false
		}
		was := row.AttendeeID
		var review *MatchReview
		known := false
		switch {
		case owned && (row.MemberID == nil || f.renamed && *row.MemberID != owner.PersonID):
			if twin := index.member[owner.PersonID]; twin != nil { // they are at this event already
				index.drop(twin)
				if err := q.deleteGuestRow(ctx, row); err != nil {
					return res, err
				}
				twin.add(row.all()...)
				twin.remember(row.former...)
				row = twin
			} else {
				row.MemberID, row.AttendeeID, row.Match = &owner.PersonID, nil, owner.Via
			}
		case row.MemberID != nil:
			// Already a member's row: it stays theirs if they left the member list, or if their
			// address on Luma is nobody's now.
		default:
			seen := now
			if row.Registered != nil {
				seen = min(seen, *row.Registered)
			}
			var a attendee
			if a, known, err = q.attendeeFor(ctx, row.Email, row.Name, seen, now); err != nil {
				return res, err
			}
			row.AttendeeID = &a.ID
			if review, row.Match, err = q.proposeMember(ctx, m, a); err != nil {
				return res, err
			}
		}
		if err := q.saveGuestRow(ctx, row); err != nil {
			return res, err
		}
		index.put(row)
		if was != nil && (row.AttendeeID == nil || *row.AttendeeID != *was) {
			left = append(left, *was)
		}
		if f.from != "" && row.MemberID != nil && *row.MemberID != f.from {
			moves.add(f.from, *row.MemberID, []string{in.Email}, movedRow{EventID: eventID, GuestRow: row.ID, Was: f.was, Kept: f.kept})
		}

		switch {
		case !row.fresh:
			res.AlreadyImported++
		case row.MemberID != nil:
			res.Members++
		case row.Match == "name_pending":
			res.Reviews++
			if review != nil {
				res.Matches = append(res.Matches, *review)
			}
		case known:
			res.AttendeesKnown++
		default:
			res.AttendeesNew++
		}
		if row.fresh && row.MemberID == nil && row.Name != nil {
			if n := len(m.names[MatchKey(*row.Name)]); n > 1 {
				res.Shared = append(res.Shared, SharedName{*row.Name, row.Email, n})
			}
		}
	}
	who := src.Who
	who.CreatedAt = Ms(now)
	if err := q.auditMoves(ctx, who, moves, "luma"); err != nil {
		return res, err
	}
	return res, q.dropUnseenAttendees(ctx, left)
}

// followed is the row an incoming guest has, and what a change of address on Luma did to it.
type followed struct {
	row     *guestRow      // nil when the event does not have the guest yet
	split   *guestRow      // a registration that left a member's combined row for another member
	renamed bool           // whose the row is must be decided again
	gone    []string       // attendees whose row was joined to another
	from    string         // a member whose visit this was and may now be another's
	was     map[string]any // that member's row as it was
	kept    map[string]any // the row the visit may join, as it was
}

// followGuest finds the row an incoming guest has, after following an address change on Luma
// (the same guest id under another email). A member's visit stays with them when the new
// address is theirs or nobody's: Luma says it is the same guest. Not when their removal has
// expired and the name is new too: then the registration was passed on.
func (q *Queries) followGuest(ctx context.Context, index *guestIndex, in GuestIn, owner string, expired map[string]bool) (followed, error) {
	f := followed{row: index.email[in.Email]}
	if in.LumaGuestID == nil {
		return f, nil
	}
	row, had := f.row, index.guest[*in.LumaGuestID]
	var reg *registration
	if had != nil {
		if reg = had.byGuestID(*in.LumaGuestID); reg.Email == in.Email {
			return f, nil
		}
	}
	passed := had != nil && had.MemberID != nil && expired[*had.MemberID] && in.Name != nil && MatchKey(*in.Name) != "" && MatchKey(*in.Name) != MatchKey(deref(reg.Name))
	stays := had != nil && had.MemberID != nil && (owner == "" || owner == *had.MemberID) && !passed
	if had != nil && had.MemberID != nil && !stays {
		f.from, f.was = *had.MemberID, had.snapshot()
		if kept := index.member[owner]; kept != nil {
			f.kept = kept.snapshot()
		}
	} else if stays && row != nil && row != had && row.MemberID != nil {
		f.from, f.was, f.kept = *row.MemberID, row.snapshot(), had.snapshot()
	}
	// Another guest id may be stored for this address. It stays the same person, with their
	// check-in: a second Luma listing of the event gives everyone a new id, and nothing stored
	// tells that from an address passed to someone else. takenLast settles the certain case.
	if had == nil {
		return f, nil
	}

	old, left := *reg, []string{reg.Email}
	index.drop(had)
	if passed {
		left = nil // it says nothing about the new guest
		if len(had.parts) == 0 {
			had.MemberID, had.former = nil, nil
		}
	}
	switch {
	case row == nil && (len(had.parts) == 0 || stays):
		reg.Email = in.Email
		had.combine()
		had.remember(left...)
		f.row, f.renamed = had, true
		return f, nil
	case row == had:
		had.take(old.Email)
		row.byEmail(in.Email).absorb(&old)
		row.combine()
		row.remember(old.Email)
		index.put(row)
		return f, nil
	case stays: // the new address is registered too: that registration is the member's
		index.drop(row)
		other := *row.byEmail(in.Email)
		if len(row.parts) == 0 {
			if row.AttendeeID != nil {
				f.gone = append(f.gone, *row.AttendeeID)
			}
			had.remember(row.former...)
			if err := q.deleteGuestRow(ctx, row); err != nil {
				return f, err
			}
		} else {
			row.take(in.Email)
			if err := q.saveGuestRow(ctx, row); err != nil {
				return f, err
			}
			index.put(row)
		}
		reg.Email = in.Email
		reg.absorb(&other)
		had.combine()
		had.remember(old.Email)
		f.row = had
		return f, nil
	case row != nil && len(had.parts) == 0: // the new address is registered too: they are one guest
		if had.AttendeeID != nil {
			f.gone = append(f.gone, *had.AttendeeID)
		}
		row.byEmail(in.Email).absorb(&old)
		row.combine()
		row.remember(append(had.former, left...)...)
		return f, q.deleteGuestRow(ctx, had)
	}
	had.take(old.Email)
	if err := q.saveGuestRow(ctx, had); err != nil {
		return f, err
	}
	index.put(had)
	if row == nil {
		f.split = &guestRow{registration: old, former: left}
		return f, nil
	}
	row.byEmail(in.Email).absorb(&old)
	row.combine()
	row.remember(left...)
	return f, nil
}

type attendee struct {
	ID, Email              string
	Name                   *string
	FirstSeenAt, CreatedAt int64
}

const attendeeCols = `id, email, name, first_seen_at, created_at`

func (a *attendee) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&a.ID, &a.Email, &a.Name, &a.FirstSeenAt, &a.CreatedAt)
}

// attendeeFor finds or adds the attendee with this email; known says they were there before.
func (q *Queries) attendeeFor(ctx context.Context, email string, name *string, seen, now int64) (a attendee, known bool, err error) {
	err = a.scan(q.q.QueryRowContext(ctx, `SELECT `+attendeeCols+` FROM attendees WHERE email = ?`, email))
	if errors.Is(err, sql.ErrNoRows) {
		a = attendee{auth.UUID(), email, name, seen, now}
		return a, false, q.Exec(ctx, `INSERT INTO attendees(`+attendeeCols+`) VALUES(?,?,?,?,?)`, a.ID, a.Email, a.Name, a.FirstSeenAt, a.CreatedAt)
	}
	if err != nil {
		return a, true, err
	}
	set(&a.Name, name)
	a.FirstSeenAt = min(a.FirstSeenAt, seen)
	return a, true, q.Exec(ctx, `UPDATE attendees SET name = ?, first_seen_at = ? WHERE id = ?`, a.Name, a.FirstSeenAt, a.ID)
}

// dropUnseenAttendees deletes those of the given attendees who have no event left, as a guest
// or as a host, with the questions about them. "Not them" answers stay, so a pair is never
// asked twice.
func (q *Queries) dropUnseenAttendees(ctx context.Context, ids []string) error {
	for _, where := range []string{
		`NOT EXISTS (SELECT 1 FROM event_guests g WHERE g.attendee_id = attendees.id)`,
		`id NOT IN (SELECT person_id FROM person_events WHERE person_kind = 'attendee')`, // the slow one, for the few left
	} {
		if len(ids) == 0 {
			return nil
		}
		raw, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		ids = nil
		if err := iter(q.q.QueryContext(ctx, `SELECT id FROM attendees WHERE id IN (SELECT value FROM json_each(?)) AND `+where, string(raw))).each(func(rows *sql.Rows) error {
			var id string
			err := rows.Scan(&id)
			ids = append(ids, id)
			return err
		}); err != nil {
			return err
		}
	}
	for _, id := range ids {
		if err := q.Exec(ctx, `DELETE FROM match_reviews WHERE email = (SELECT email FROM attendees WHERE id = ?) AND status IN ('pending','superseded')`, id); err != nil {
			return err
		}
		if err := q.Exec(ctx, `DELETE FROM attendees WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

// proposeMember asks an officer whether an attendee is the one member with their full name,
// and closes a question that no longer fits: the guest's name changed, the member left, or a
// second member has the name now. A pair someone answered "not them" to is never asked again.
// It returns the open question, if any, and the match value the attendee's rows carry.
func (q *Queries) proposeMember(ctx context.Context, m *matcher, a attendee) (*MatchReview, string, error) {
	person := m.named(a.Name)
	if person == "" && m.asked[a.ID] == "" {
		return nil, "none", nil
	}
	if err := q.Exec(ctx, `UPDATE match_reviews SET status = 'superseded', decided_at = ? WHERE attendee_id = ? AND status = 'pending' AND candidate_person_id <> ?`, m.now, a.ID, person); err != nil {
		return nil, "", err
	}
	if person != "" {
		// A question settled another way can come back: the member left the list and returned.
		if err := q.Exec(ctx, `INSERT INTO match_reviews(id, attendee_id, email, guest_name, candidate_person_id, batch_id, created_at) VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(email, candidate_person_id) DO UPDATE SET status = 'pending', attendee_id = excluded.attendee_id, guest_name = excluded.guest_name,
			  batch_id = excluded.batch_id, decided_by = NULL, decided_at = NULL WHERE status IN ('superseded','confirmed')`,
			auth.UUID(), a.ID, a.Email, *a.Name, person, m.batch, m.now); err != nil {
			return nil, "", err
		}
	}
	open, err := q.reviews(ctx, `r.status = 'pending' AND r.attendee_id = ?`, a.ID)
	if err != nil {
		return nil, "", err
	}
	match, review := "none", (*MatchReview)(nil)
	if len(open) > 0 {
		match, review = "name_pending", &open[0]
	}
	m.asked[a.ID] = ""
	if review != nil {
		m.asked[a.ID] = review.MemberID
	}
	return review, match, q.Exec(ctx, `UPDATE event_guests SET match = ? WHERE attendee_id = ? AND match <> ?`, match, a.ID, match)
}

// MergeAttendees runs after members change. An attendee whose email is now a member's has
// their history moved to that member and is deleted; the rest are compared by name. A visit
// recorded for one member under an address that is now another's moves to the other: an
// officer corrected a record, or the person registered again under a new id. who carries the
// audit actor and time. It returns how many events moved from one person to another.
func (q *Queries) MergeAttendees(ctx context.Context, who AuditEntry) (int, error) {
	if err := q.dropContradictedAliases(ctx, who); err != nil {
		return 0, err
	}
	m, err := q.newMatcher(ctx, nil, int64(who.CreatedAt))
	if err != nil {
		return 0, err
	}
	var all []attendee
	if err := iter(q.q.QueryContext(ctx, `SELECT `+attendeeCols+` FROM attendees ORDER BY email`)).each(func(rows *sql.Rows) error {
		var a attendee
		err := a.scan(rows)
		all = append(all, a)
		return err
	}); err != nil {
		return 0, err
	}
	type visit struct{ person, event string }
	visits := map[visit]bool{} // a person who registered twice for an event still moves one
	for _, a := range all {
		if member, ok := m.members[Fold(a.Email)]; ok {
			rows, err := q.mergeAttendee(ctx, m, a, member, "", who)
			if err != nil {
				return 0, err
			}
			for _, r := range rows {
				visits[visit{member.PersonID, r.EventID}] = true
			}
		} else if m.named(a.Name) == m.asked[a.ID] { // nobody to ask about, or asked already
			continue
		} else if _, _, err := q.proposeMember(ctx, m, a); err != nil {
			return 0, err
		}
	}
	moved, err := q.moveMisplaced(ctx, m, who)
	for person, rows := range moved {
		for _, r := range rows {
			visits[visit{person, r.EventID}] = true
		}
	}
	return len(visits), err
}

// dropContradictedAliases forgets an address an officer confirmed for one member once D1 says
// it is another's. Kept, it would hand the address back when the other member leaves.
func (q *Queries) dropContradictedAliases(ctx context.Context, who AuditEntry) error {
	type alias struct {
		email, from, to string
		by              *string
		at              int64
	}
	var all []alias
	if err := iter(q.q.QueryContext(ctx, `SELECT a.email, a.person_id, o.person_id, a.confirmed_by, a.confirmed_at FROM member_emails a JOIN member_email o ON o.email = a.email
		WHERE o.via = 'email' AND o.person_id <> a.person_id ORDER BY a.email`)).each(func(rows *sql.Rows) error {
		var a alias
		err := rows.Scan(&a.email, &a.from, &a.to, &a.by, &a.at)
		all = append(all, a)
		return err
	}); err != nil {
		return err
	}
	for _, a := range all {
		if err := q.Exec(ctx, `DELETE FROM member_emails WHERE email = ?`, a.email); err != nil {
			return err
		}
		if err := q.auditAs(ctx, who, "member_email.removed", "member", a.from,
			map[string]any{"email": a.email, "memberId": a.from, "confirmedBy": a.by, "confirmedAt": a.at}, map[string]any{"memberId": a.to}); err != nil {
			return err
		}
	}
	return nil
}

// moveMisplaced moves every registration kept under one member whose address is another's.
// An address that is nobody's now stays where it is, and so does a removed member's history while
// their removal can still be undone. It returns what each member was given.
func (q *Queries) moveMisplaced(ctx context.Context, m *matcher, who AuditEntry) (map[string][]movedRow, error) {
	rows, err := q.guestRows(ctx, `member_id NOT IN (SELECT s.person_id FROM member_status s WHERE s.state <> 'expired' AND NOT EXISTS (SELECT 1 FROM members_mirror m WHERE m.person_id = s.person_id)) AND id IN (
		SELECT g.id FROM event_guests g JOIN member_email o ON o.email = g.email WHERE o.person_id <> g.member_id
		UNION SELECT a.guest_row_id FROM event_guest_addresses a JOIN event_guests g ON g.id = a.guest_row_id JOIN member_email o ON o.email = a.email WHERE a.former = 0 AND o.person_id <> g.member_id)`)
	if err != nil {
		return nil, err
	}
	var moves moveLog
	given := map[string][]movedRow{}
	for _, listed := range rows {
		// An earlier move may have joined a visit to this row, or emptied it: read it again.
		now, err := q.guestRows(ctx, `id = ? AND member_id IS NOT NULL`, listed.ID)
		if err != nil {
			return nil, err
		}
		if len(now) == 0 {
			continue
		}
		g := now[0]
		from, emails := *g.MemberID, map[MemberMatch][]string{}
		var owners []MemberMatch
		for _, r := range g.all() {
			// After 30 days the name on a removed member's row is all that says whose it is.
			if o, ok := m.members[Fold(r.Email)]; ok && o.PersonID != from && !(m.expired[from] && m.somebodyElse(r.Name, o.PersonID)) {
				if emails[o] == nil {
					owners = append(owners, o)
				}
				emails[o] = append(emails[o], r.Email)
			}
		}
		for _, o := range owners {
			moved, err := q.giveToMember(ctx, g, emails[o], o)
			if err != nil {
				return nil, err
			}
			moves.add(from, o.PersonID, emails[o], moved)
			given[o.PersonID] = append(given[o.PersonID], moved)
		}
	}
	for _, c := range moves {
		for _, e := range c.emails {
			if err := q.Exec(ctx, `UPDATE luma_guests SET member_id = ? WHERE email = ?`, c.to, e); err != nil {
				return nil, err
			}
		}
	}
	return given, q.auditMoves(ctx, who, moves, "member_record")
}

// moveLog collects the visits that went from one member to another, one entry per pair.
type moveLog []*movedVisits

type movedVisits struct {
	from, to string
	emails   []string // the addresses the visits are under now
	rows     []movedRow
}

func (l *moveLog) add(from, to string, emails []string, r movedRow) {
	i := slices.IndexFunc(*l, func(c *movedVisits) bool { return c.from == from && c.to == to })
	if i < 0 {
		i = len(*l)
		*l = append(*l, &movedVisits{from: from, to: to})
	}
	c := (*l)[i]
	c.rows = append(c.rows, r)
	for _, e := range emails {
		if !slices.Contains(c.emails, e) {
			c.emails = append(c.emails, e)
		}
	}
}

// auditMoves writes an attendance.moved entry per pair of members. cause is "member_record"
// (an address is another member's now) or "luma" (the guest changed theirs to one that is).
func (q *Queries) auditMoves(ctx context.Context, who AuditEntry, moves moveLog, cause string) error {
	for _, c := range moves {
		if err := q.auditAs(ctx, who, "attendance.moved", "member", c.from, map[string]any{"memberId": c.from},
			map[string]any{"memberId": c.to, "cause": cause, "emails": c.emails, "rows": c.rows}); err != nil {
			return err
		}
	}
	return nil
}

// EventsLeftUnder counts the member's events recorded under these addresses, leaving out an
// address that is a member's. They stay: the address being taken out of one record does not
// say whose the visits are.
func (q *Queries) EventsLeftUnder(ctx context.Context, person string, emails []string) (n int, err error) {
	if len(emails) == 0 {
		return 0, nil
	}
	raw, err := json.Marshal(emails)
	if err != nil {
		return 0, err
	}
	err = q.q.QueryRowContext(ctx, `SELECT count(DISTINCT event_id) FROM (
		SELECT event_id, email FROM event_guests WHERE member_id = ?1
		UNION SELECT a.event_id, a.email FROM event_guests g JOIN event_guest_addresses a ON a.guest_row_id = g.id AND a.former = 0 WHERE g.member_id = ?1)
		WHERE email IN (SELECT value FROM json_each(?2)) AND email NOT IN (SELECT email FROM member_email)`, person, string(raw)).Scan(&n)
	return n, err
}

// SharedEmail is an address that another member's record has too.
type SharedEmail struct {
	Email  string `json:"email"`
	Member string `json:"member"` // their name
}

// EmailsAlsoOn finds these addresses on the records of members other than person.
func (q *Queries) EmailsAlsoOn(ctx context.Context, person string, emails []string) ([]SharedEmail, error) {
	out := []SharedEmail{}
	if len(emails) == 0 {
		return out, nil
	}
	raw, err := json.Marshal(emails)
	if err != nil {
		return nil, err
	}
	err = iter(q.q.QueryContext(ctx, `SELECT e.value, m.first_name || ' ' || m.last_name FROM json_each(?1) e JOIN members_mirror m ON m.person_id <> ?2
		AND e.value IN (lower(trim(m.uw_email, char(9,10,13,32))), lower(trim(json_extract(m.record_json, '$.cs_email'), char(9,10,13,32))), lower(trim(json_extract(m.record_json, '$.personal_email'), char(9,10,13,32))))
		ORDER BY e.key, m.person_id`, string(raw), person)).each(func(rows *sql.Rows) error {
		var s SharedEmail
		err := rows.Scan(&s.Email, &s.Member)
		out = append(out, s)
		return err
	})
	return out, err
}

// movedRow is what undoing one event of a move needs: where the visit is now (GuestRow), the
// row it came from as it was, and, when the member had a row there already, that row as it was.
type movedRow struct {
	EventID  string         `json:"eventId"`
	GuestRow string         `json:"guestRow"`
	Was      map[string]any `json:"was"`
	Kept     map[string]any `json:"kept,omitempty"`
}

// snapshot is a stored row in full, for the audit log.
func (g *guestRow) snapshot() map[string]any {
	reg := func(r *registration) map[string]any {
		return map[string]any{"email": r.Email, "name": r.Name, "lumaGuestId": r.GuestID, "approvalStatus": r.Status, "registeredAt": r.Registered, "checkedInAt": r.CheckedIn}
	}
	out := reg(&g.registration)
	for k, v := range map[string]any{"id": g.ID, "memberId": g.MemberID, "attendeeId": g.AttendeeID, "match": g.Match, "batchId": g.BatchID, "source": g.Source, "createdAt": g.CreatedAt} {
		out[k] = v
	}
	if len(g.parts) > 0 {
		list := []map[string]any{}
		for _, r := range g.parts {
			list = append(list, reg(r))
		}
		out["registrations"] = list
	}
	if len(g.former) > 0 {
		out["formerEmails"] = slices.Clone(g.former)
	}
	return out
}

// giveToMember moves the registrations under these addresses, all of a row's or some, to a
// member, joining the row the member has at the event if there is one.
func (q *Queries) giveToMember(ctx context.Context, g *guestRow, emails []string, to MemberMatch) (movedRow, error) {
	out := movedRow{EventID: g.EventID, GuestRow: g.ID, Was: g.snapshot()}
	theirs, err := q.guestRows(ctx, `event_id = ? AND member_id = ?`, g.EventID, to.PersonID)
	if err != nil {
		return out, err
	}
	moving := &guestRow{ID: auth.UUID(), EventID: g.EventID, BatchID: g.BatchID, Source: g.Source, CreatedAt: g.CreatedAt}
	if len(emails) == len(g.all()) {
		if len(theirs) == 0 {
			g.MemberID, g.AttendeeID, g.Match = &to.PersonID, nil, to.Via
			return out, q.saveGuestRow(ctx, g)
		}
		moving.registration, moving.parts, moving.former = g.registration, g.parts, g.former
		if err := q.deleteGuestRow(ctx, g); err != nil {
			return out, err
		}
	} else {
		var regs []*registration
		for _, e := range emails {
			r := *g.byEmail(e)
			regs = append(regs, &r)
		}
		for _, e := range emails {
			g.take(e)
		}
		if err := q.saveGuestRow(ctx, g); err != nil {
			return out, err
		}
		moving.registration = *regs[0]
		if len(regs) > 1 {
			moving.add(regs[1:]...)
		}
	}
	if len(theirs) == 0 {
		moving.MemberID, moving.Match, out.GuestRow = &to.PersonID, to.Via, moving.ID
		return out, q.insertGuestRow(ctx, moving)
	}
	kept := theirs[0]
	out.GuestRow, out.Kept = kept.ID, kept.snapshot()
	kept.add(moving.all()...)
	kept.remember(moving.former...)
	return out, q.saveGuestRow(ctx, kept)
}

// mergeAttendee moves one attendee's history to a member and deletes the attendee, inside the
// caller's transaction. The audit entry holds all that Undo merge needs; review is the answer
// that caused it, if one did. Guests who were set apart (guests_apart) stay, and the attendee with
// them. It returns what moved.
func (q *Queries) mergeAttendee(ctx context.Context, m *matcher, a attendee, member MemberMatch, review string, who AuditEntry) ([]movedRow, error) {
	rows, err := q.guestRows(ctx, `attendee_id = ?`, a.ID)
	if err != nil {
		return nil, err
	}
	all := len(rows)
	rows = slices.DeleteFunc(rows, func(g *guestRow) bool { return m.setApart(g.ID, g.Email, g.Name, member.PersonID) })
	stays := len(rows) < all
	if stays && len(rows) == 0 {
		return nil, nil
	}
	list := []movedRow{}
	for _, g := range rows {
		moved, err := q.giveToMember(ctx, g, []string{g.Email}, member)
		if err != nil {
			return nil, err
		}
		list = append(list, moved)
	}
	if err := q.Exec(ctx, `UPDATE luma_guests SET member_id = ?1 WHERE email = ?2 AND NOT EXISTS (SELECT 1 FROM event_guests g
		WHERE g.member_id IS NULL AND g.event_id = luma_guests.event_id AND g.email = ?2)`, member.PersonID, a.Email); err != nil {
		return nil, err
	}
	if !stays {
		if err := q.Exec(ctx, `UPDATE match_reviews SET status = 'superseded', decided_at = ? WHERE attendee_id = ? AND status = 'pending'`, int64(who.CreatedAt), a.ID); err != nil {
			return nil, err
		}
		if err := q.Exec(ctx, `DELETE FROM attendees WHERE id = ?`, a.ID); err != nil {
			return nil, err
		}
	}
	after := map[string]any{"memberId": member.PersonID, "via": member.Via, "rows": list}
	if review != "" {
		after["reviewId"] = review
	}
	return list, q.auditAs(ctx, who, "attendee.merged", "attendee", a.ID,
		map[string]any{"email": a.Email, "name": a.Name, "firstSeenAt": a.FirstSeenAt, "createdAt": a.CreatedAt}, after)
}

func (q *Queries) auditAs(ctx context.Context, who AuditEntry, action, entityType, entityID string, before, after any) error {
	who.ID, who.Action, who.EntityType, who.EntityID = auth.UUID(), action, entityType, &entityID
	for _, v := range []struct {
		dst **string
		val any
	}{{&who.BeforeJSON, before}, {&who.AfterJSON, after}} {
		if v.val == nil {
			continue
		}
		b, err := json.Marshal(v.val)
		if err != nil {
			return err
		}
		s := string(b)
		*v.dst = &s
	}
	return q.InsertAudit(ctx, who)
}

// MatchReview is an open "is this guest that member?" question.
type MatchReview struct {
	ID, Email, GuestName string
	AttendeeID           *string
	Events               int // the attendee's events, as a guest or a Luma host, which move to the member on a yes
	MemberID, MemberName string
	MemberEmail          *string
	MemberJoined         string
	CreatedAt            int64
}

func (q *Queries) reviews(ctx context.Context, where string, args ...any) ([]MatchReview, error) {
	out := []MatchReview{}
	err := iter(q.q.QueryContext(ctx, `SELECT r.id, r.email, r.guest_name, r.attendee_id, (SELECT count(*) FROM (SELECT event_id FROM event_guests WHERE attendee_id = r.attendee_id UNION SELECT event_id FROM event_luma_hosts WHERE email = r.email)),
		m.person_id, m.first_name || ' ' || m.last_name, coalesce(nullif(m.uw_email,''), nullif(json_extract(m.record_json,'$.cs_email'),''), nullif(json_extract(m.record_json,'$.personal_email'),'')), m.join_date, r.created_at
		FROM match_reviews r JOIN members_mirror m ON m.person_id = r.candidate_person_id WHERE `+where+` ORDER BY r.created_at DESC, r.guest_name, r.id`, args...)).each(func(rows *sql.Rows) error {
		var r MatchReview
		if err := rows.Scan(&r.ID, &r.Email, &r.GuestName, &r.AttendeeID, &r.Events, &r.MemberID, &r.MemberName, &r.MemberEmail, &r.MemberJoined, &r.CreatedAt); err != nil {
			return err
		}
		out = append(out, r)
		return nil
	})
	return out, err
}

// PendingReviews lists the name matches waiting for an officer.
func (q *Queries) PendingReviews(ctx context.Context) ([]MatchReview, error) {
	return q.reviews(ctx, `r.status = 'pending'`)
}

// ErrDecided means a review or hold was answered already.
var ErrDecided = errors.New("already decided")

// ErrOutdated means a question no longer fits: the name is not exactly that one member's now.
var ErrOutdated = errors.New("question is out of date")

// DecideReview answers a name match. "It's them" records the guest's email as the member's
// and moves the attendee's history; "Not them" leaves an attendee and is never asked again.
func (q *Queries) DecideReview(ctx context.Context, id string, confirm bool, who AuditEntry) error {
	var email, person, status string
	err := q.q.QueryRowContext(ctx, `SELECT email, candidate_person_id, status FROM match_reviews WHERE id = ?`, id).Scan(&email, &person, &status)
	if err != nil {
		return notFound(err)
	}
	if status != "pending" {
		return ErrDecided
	}
	var a attendee
	if err := a.scan(q.q.QueryRowContext(ctx, `SELECT `+attendeeCols+` FROM attendees WHERE email = ?`, email)); errors.Is(err, sql.ErrNoRows) {
		return ErrOutdated
	} else if err != nil {
		return err
	}
	decided := func(to string) error {
		return q.Exec(ctx, `UPDATE match_reviews SET status = ?, decided_by = ?, decided_at = ? WHERE id = ?`, to, who.ActorUserID, int64(who.CreatedAt), id)
	}
	if !confirm {
		if err := decided("rejected"); err != nil {
			return err
		}
		if err := q.auditAs(ctx, who, "match_review.rejected", "match_review", id, nil, map[string]any{"email": email, "memberId": person}); err != nil {
			return err
		}
		return q.Exec(ctx, `UPDATE event_guests SET match = 'none' WHERE match = 'name_pending' AND attendee_id = ?
			AND NOT EXISTS (SELECT 1 FROM match_reviews r WHERE r.attendee_id = event_guests.attendee_id AND r.status = 'pending')`, a.ID)
	}
	m, err := q.newMatcher(ctx, nil, int64(who.CreatedAt))
	if err != nil {
		return err
	}
	if m.named(a.Name) != person {
		return ErrOutdated
	}
	if err := decided("confirmed"); err != nil {
		return err
	}
	// An address confirmed for someone who has left is taken over; the audit entry says whose it was.
	var before any
	var old string
	var by *string
	var at int64
	switch err := q.q.QueryRowContext(ctx, `SELECT person_id, confirmed_by, confirmed_at FROM member_emails WHERE email = ?`, email).Scan(&old, &by, &at); {
	case err == nil:
		before = map[string]any{"email": email, "memberId": old, "confirmedBy": by, "confirmedAt": at}
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if err := q.auditAs(ctx, who, "match_review.confirmed", "match_review", id, before, map[string]any{"email": email, "memberId": person}); err != nil {
		return err
	}
	if err := q.Exec(ctx, `INSERT INTO member_emails(email, person_id, confirmed_by, confirmed_at) VALUES(?,?,?,?)
		ON CONFLICT(email) DO UPDATE SET person_id = excluded.person_id, confirmed_by = excluded.confirmed_by, confirmed_at = excluded.confirmed_at`, email, person, who.ActorUserID, int64(who.CreatedAt)); err != nil {
		return err
	}
	_, err = q.mergeAttendee(ctx, m, a, MemberMatch{person, "alias"}, id, who)
	return err
}

// What an uploaded file holds.
const (
	KindGuests = "luma_guests"
	KindSurvey = "reflections"
)

// ImportBatch is one uploaded file.
type ImportBatch struct {
	ID, SHA256, FileName string
	Kind                 string
	EventID              *string
	Rows                 int
	Status               string // held | applied | duplicate
	DuplicateOf          *string
	Guests               []GuestIn      // a guest file's rows
	Survey               []ReflectionIn // a survey file's rows
	CreatedBy            *string
	CreatedByName        *string // read only
	CreatedAt            int64
}

// Emails lists the distinct addresses in the file.
func (b ImportBatch) Emails() []string {
	var out []string
	for _, g := range b.Guests {
		out = append(out, g.Email)
	}
	for _, r := range b.Survey {
		out = append(out, r.Email)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

type heldRows struct {
	Guests []GuestIn      `json:"guests,omitempty"`
	Survey []ReflectionIn `json:"survey,omitempty"`
}

// InsertImportBatch records a CSV upload.
func (q *Queries) InsertImportBatch(ctx context.Context, b ImportBatch) error {
	var held *string
	if b.Status == "held" {
		raw, err := json.Marshal(heldRows{b.Guests, b.Survey})
		if err != nil {
			return err
		}
		s := string(raw)
		held = &s
	}
	return q.Exec(ctx, `INSERT INTO import_batches(id, event_id, source, kind, file_sha256, file_name, rows_total, status, duplicate_of, held_json, created_by, created_at) VALUES(?,?,'csv',?,?,?,?,?,?,?,?,?)`,
		b.ID, b.EventID, b.Kind, b.SHA256, b.FileName, b.Rows, b.Status, b.DuplicateOf, held, b.CreatedBy, b.CreatedAt)
}

// FinishImportBatch marks a held batch applied to an event, or a duplicate of an earlier one.
func (q *Queries) FinishImportBatch(ctx context.Context, id, eventID string, duplicateOf *string) error {
	status := "applied"
	if duplicateOf != nil {
		status = "duplicate"
	}
	return q.Exec(ctx, `UPDATE import_batches SET event_id = ?, status = ?, duplicate_of = ?, held_json = NULL WHERE id = ?`, eventID, status, duplicateOf, id)
}

// SetBatchCounts keeps what an import did.
func (q *Queries) SetBatchCounts(ctx context.Context, id string, counts any) error {
	raw, err := json.Marshal(counts)
	if err != nil {
		return err
	}
	return q.Exec(ctx, `UPDATE import_batches SET counts_json = ? WHERE id = ?`, string(raw), id)
}

// AppliedBatch is the import that already applied this file to the event, or ErrNotFound.
func (q *Queries) AppliedBatch(ctx context.Context, eventID, sha string) (*ImportBatch, error) {
	b := &ImportBatch{EventID: &eventID, SHA256: sha, Status: "applied"}
	err := q.q.QueryRowContext(ctx, `SELECT b.id, coalesce(b.file_name,''), b.rows_total, b.created_by, u.name, b.created_at FROM import_batches b LEFT JOIN users u ON u.id = b.created_by
		WHERE b.event_id = ? AND b.file_sha256 = ? AND b.status = 'applied'`, eventID, sha).Scan(&b.ID, &b.FileName, &b.Rows, &b.CreatedBy, &b.CreatedByName, &b.CreatedAt)
	return b, notFound(err)
}

// EventRef names an event.
type EventRef struct{ ID, Name, StartsAt string }

// LikelyDuplicates lists the events with the same title on the same day in the club's zone,
// cancelled ones aside. Two real events can share both, so the caller asks an officer.
func (q *Queries) LikelyDuplicates(ctx context.Context, name, startsAt string, zone *time.Location) ([]EventRef, error) {
	key := MatchKey(name)
	if key == "" {
		return nil, nil
	}
	all, err := q.eventsOnDay(ctx, startsAt, zone)
	return slices.DeleteFunc(all, func(e EventRef) bool { return MatchKey(e.Name) != key }), err
}

// SharedGuests is the event on that day with the most of these addresses among its guests,
// when that is at least half of them: likely the same event under another title. It is nil
// when there is none.
func (q *Queries) SharedGuests(ctx context.Context, emails []string, startsAt string, zone *time.Location) (*EventRef, int, error) {
	all, err := q.eventsOnDay(ctx, startsAt, zone)
	if err != nil || len(all) == 0 || len(emails) == 0 {
		return nil, 0, err
	}
	raw, err := json.Marshal(emails)
	if err != nil {
		return nil, 0, err
	}
	var best *EventRef
	most := 0
	for i := range all {
		var n int
		if err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT DISTINCT value AS email FROM json_each(?1)) f
			WHERE f.email IN (SELECT email FROM event_guests WHERE event_id = ?2 UNION ALL SELECT email FROM event_guest_addresses WHERE event_id = ?2)`, string(raw), all[i].ID).Scan(&n); err != nil {
			return nil, 0, err
		}
		if n > most && 2*n >= len(emails) {
			best, most = &all[i], n
		}
	}
	return best, most, nil
}

// eventsOnDay lists the events on the same day in the club's zone, cancelled ones aside.
func (q *Queries) eventsOnDay(ctx context.Context, startsAt string, zone *time.Location) ([]EventRef, error) {
	start, err := luma.ParseInstant(startsAt)
	if err != nil {
		return nil, nil
	}
	day := start.In(zone).Format(time.DateOnly)
	var out []EventRef
	err = iter(q.q.QueryContext(ctx, `SELECT id, name, starts_at FROM events WHERE coalesce(starts_at,'') <> '' AND status <> 'cancelled' ORDER BY created_at, id`)).each(func(rows *sql.Rows) error {
		var e EventRef
		if err := rows.Scan(&e.ID, &e.Name, &e.StartsAt); err != nil {
			return err
		}
		if t, err := luma.ParseInstant(e.StartsAt); err == nil && t.In(zone).Format(time.DateOnly) == day {
			out = append(out, e)
		}
		return nil
	})
	return out, err
}

// EventHold asks an officer whether a new event already exists. A file waits for the answer
// (BatchID); an event the ingest API made does not (Made), and is only listed.
type EventHold struct {
	ID, Kind               string
	BatchID                *string
	Made                   *string    // the event the ingest API made
	Candidates             []EventRef // the events it may be, without those deleted or cancelled since
	LumaID, Name, StartsAt string
	Status                 string
	SameAs                 *string // the event a "same event" answer named
	FileName, SHA256       string
	Rows                   int
	CreatedByName          *string
	CreatedAt              int64
}

func (q *Queries) holds(ctx context.Context, where string, args ...any) ([]EventHold, error) {
	out := []EventHold{}
	err := iter(q.q.QueryContext(ctx, `SELECT h.id, h.kind, h.batch_id, h.event_id, h.incoming_luma_id, coalesce(e.name, h.incoming_name), coalesce(e.starts_at, h.incoming_starts_at), h.status, h.merged_into, coalesce(b.file_name,''), coalesce(b.file_sha256,''), coalesce(b.rows_total,0), u.name, h.created_at
		FROM event_holds h LEFT JOIN import_batches b ON b.id = h.batch_id LEFT JOIN events e ON e.id = h.event_id LEFT JOIN users u ON u.id = b.created_by `+where, args...)).each(func(rows *sql.Rows) error {
		var h EventHold
		if err := rows.Scan(&h.ID, &h.Kind, &h.BatchID, &h.Made, &h.LumaID, &h.Name, &h.StartsAt, &h.Status, &h.SameAs, &h.FileName, &h.SHA256, &h.Rows, &h.CreatedByName, &h.CreatedAt); err != nil {
			return err
		}
		out = append(out, h)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range out {
		if err := iter(q.q.QueryContext(ctx, `SELECT e.id, e.name, coalesce(e.starts_at,'') FROM event_hold_candidates c JOIN events e ON e.id = c.event_id WHERE c.hold_id = ? AND e.status <> 'cancelled' ORDER BY e.created_at, e.id`, out[i].ID)).each(func(rows *sql.Rows) error {
			var e EventRef
			err := rows.Scan(&e.ID, &e.Name, &e.StartsAt)
			out[i].Candidates = append(out[i].Candidates, e)
			return err
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// PendingHolds lists what waits for an officer. An event the ingest API made leaves the list
// when it or the events it resembles are deleted or cancelled.
func (q *Queries) PendingHolds(ctx context.Context) ([]EventHold, error) {
	all, err := q.holds(ctx, `WHERE h.status = 'pending' AND coalesce(e.status,'') <> 'cancelled' ORDER BY h.created_at DESC, h.id`)
	return slices.DeleteFunc(all, func(h EventHold) bool { return h.Made != nil && len(h.Candidates) == 0 }), err
}

// HoldsFor lists the files waiting for an answer about one Luma event.
func (q *Queries) HoldsFor(ctx context.Context, lumaID string) ([]EventHold, error) {
	return q.holds(ctx, `WHERE h.status = 'pending' AND h.batch_id IS NOT NULL AND h.incoming_luma_id = ? ORDER BY h.kind, h.id`, lumaID)
}

// EventHold reads one hold.
func (q *Queries) EventHold(ctx context.Context, id string) (*EventHold, error) {
	l, err := q.holds(ctx, `WHERE h.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, ErrNotFound
	}
	return &l[0], nil
}

// HoldImport keeps a file back until an officer decides. A newer guest file for the same Luma
// event takes the place of the one waiting, and so does a newer survey file.
func (q *Queries) HoldImport(ctx context.Context, b ImportBatch, lumaID, name, startsAt string, like []EventRef) (*EventHold, error) {
	for _, stale := range []string{
		`DELETE FROM import_batches WHERE status = 'held' AND id IN (SELECT batch_id FROM event_holds WHERE status = 'pending' AND incoming_luma_id = ? AND kind = ?)`,
		`DELETE FROM event_holds WHERE status = 'pending' AND incoming_luma_id = ? AND kind = ?`,
	} {
		if err := q.Exec(ctx, stale, lumaID, b.Kind); err != nil {
			return nil, err
		}
	}
	b.Status = "held"
	if err := q.InsertImportBatch(ctx, b); err != nil {
		return nil, err
	}
	id, err := q.insertHold(ctx, EventHold{Kind: b.Kind, BatchID: &b.ID, LumaID: lumaID, Name: name, StartsAt: startsAt, CreatedAt: b.CreatedAt, Candidates: like})
	if err != nil {
		return nil, err
	}
	return q.EventHold(ctx, id)
}

// FlagDuplicate lists an event the ingest API made that looks like others. A file waiting for
// an answer about the same Luma event already asks, so then nothing is added.
func (q *Queries) FlagDuplicate(ctx context.Context, made EventRef, lumaID string, like []EventRef, now int64) error {
	if len(like) == 0 {
		return nil
	}
	_, err := q.insertHold(ctx, EventHold{Kind: KindGuests, Made: &made.ID, LumaID: lumaID, Name: made.Name, StartsAt: made.StartsAt, CreatedAt: now, Candidates: like})
	return err
}

func (q *Queries) insertHold(ctx context.Context, h EventHold) (string, error) {
	id := auth.UUID()
	res, err := q.q.ExecContext(ctx, `INSERT INTO event_holds(id, kind, batch_id, event_id, incoming_luma_id, incoming_name, incoming_starts_at, created_at) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
		id, h.Kind, h.BatchID, h.Made, h.LumaID, h.Name, h.StartsAt, h.CreatedAt)
	if err != nil {
		return "", err
	}
	if n, err := res.RowsAffected(); n == 0 {
		return "", err
	}
	for _, e := range h.Candidates {
		if err := q.Exec(ctx, `INSERT INTO event_hold_candidates(hold_id, event_id) VALUES(?,?)`, id, e.ID); err != nil {
			return "", err
		}
	}
	return id, nil
}

// HeldImport is the batch behind a hold, with its rows.
func (q *Queries) HeldImport(ctx context.Context, batchID string) (*ImportBatch, error) {
	b := &ImportBatch{ID: batchID}
	var held *string
	if err := q.q.QueryRowContext(ctx, `SELECT kind, file_sha256, coalesce(file_name,''), rows_total, status, held_json, created_by, created_at FROM import_batches WHERE id = ?`, batchID).
		Scan(&b.Kind, &b.SHA256, &b.FileName, &b.Rows, &b.Status, &held, &b.CreatedBy, &b.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	if held == nil {
		return b, nil
	}
	var rows heldRows
	err := json.Unmarshal([]byte(*held), &rows)
	b.Guests, b.Survey = rows.Guests, rows.Survey
	return b, err
}

// CloseHold records the officer's answer: the event it is the same as, or nil for a different one.
func (q *Queries) CloseHold(ctx context.Context, id string, sameAs, by *string, now int64) error {
	status := "separate"
	if sameAs != nil {
		status = "merged"
	}
	return q.Exec(ctx, `UPDATE event_holds SET status = ?, merged_into = ?, decided_by = ?, decided_at = ? WHERE id = ?`, status, sameAs, by, now, id)
}

// RememberSame records that an officer imported a Luma event's file into this event, as
// answering "same event" does, so the next import finds it. No file may be waiting for an
// answer about that Luma event.
func (q *Queries) RememberSame(ctx context.Context, b ImportBatch, lumaID string, e *Event) error {
	id, err := q.insertHold(ctx, EventHold{Kind: b.Kind, BatchID: &b.ID, LumaID: lumaID, Name: e.Name, StartsAt: e.StartsAt, CreatedAt: b.CreatedAt})
	if err != nil {
		return err
	}
	if id == "" {
		return errors.New("a question about this Luma event is still open")
	}
	return q.CloseHold(ctx, id, &e.ID, b.CreatedBy, b.CreatedAt)
}

// DiscardHeld deletes a held file, its rows and its question.
func (q *Queries) DiscardHeld(ctx context.Context, batchID string) error {
	return q.Exec(ctx, `DELETE FROM import_batches WHERE id = ? AND status = 'held'`, batchID)
}

// SameAnswer is an officer's answer that a Luma event is one the dashboard has.
type SameAnswer struct {
	HoldID, EventID string
	By              *string // the officer's name
	At              int64
}

// SameAnswerFor is the answer about a Luma event that counts, or ErrNotFound.
func (q *Queries) SameAnswerFor(ctx context.Context, lumaID string) (*SameAnswer, error) {
	a := &SameAnswer{}
	err := q.q.QueryRowContext(ctx, `SELECT h.id, h.merged_into, u.name, coalesce(h.decided_at, h.created_at) FROM event_holds h LEFT JOIN users u ON u.id = h.decided_by
		WHERE h.status = 'merged' AND h.incoming_luma_id = ? AND h.merged_into IS NOT NULL ORDER BY h.decided_at DESC, h.id LIMIT 1`, lumaID).Scan(&a.HoldID, &a.EventID, &a.By, &a.At)
	return a, notFound(err)
}

// ForgetSame takes back every "same event" answer about a Luma event, with the Luma id an
// answer gave the event. What was imported stays where it is.
func (q *Queries) ForgetSame(ctx context.Context, lumaID string, by *string, now int64) error {
	if err := q.Exec(ctx, `UPDATE events SET luma_id = NULL WHERE luma_id = ?1 AND id IN (SELECT merged_into FROM event_holds WHERE status = 'merged' AND incoming_luma_id = ?1)`, lumaID); err != nil {
		return err
	}
	return q.Exec(ctx, `UPDATE event_holds SET status = 'separate', merged_into = NULL, decided_by = ?, decided_at = ? WHERE status = 'merged' AND incoming_luma_id = ?`, by, now, lumaID)
}

// KeepLumaID gives an event the Luma id an import found it by, unless it has one: its own, or
// the one Luma Plus links it to.
func (q *Queries) KeepLumaID(ctx context.Context, e *Event, lumaID string, now int64) error {
	if e.LumaID != nil {
		return nil
	}
	var linked bool
	if err := q.q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM luma_links WHERE event_id = ? AND no_luma = 0 AND luma_event_id <> ?)`, e.ID, lumaID).Scan(&linked); err != nil || linked {
		return err
	}
	return q.UpdateEvent(ctx, e.ID, EventPatch{LumaID: Opt[string]{Set: true, V: lumaID}}, now)
}

// EventByLumaLink is the event Luma Plus linked to a Luma event id, or ErrNotFound.
func (q *Queries) EventByLumaLink(ctx context.Context, lumaID string) (*Event, error) {
	return q.eventWhere(ctx, `SELECT event_id FROM luma_links WHERE luma_event_id = ? AND no_luma = 0`, lumaID)
}

func (q *Queries) eventWhere(ctx context.Context, query string, args ...any) (*Event, error) {
	var id string
	if err := q.q.QueryRowContext(ctx, query, args...).Scan(&id); err != nil {
		return nil, notFound(err)
	}
	return q.EventByID(ctx, id)
}

// LumaHost is a host the Luma API lists for an event.
type LumaHost struct{ ID, Email, Name string }

// SetLumaHosts replaces an event's Luma hosts, without those Delete erased there. An attendee
// with no other event than the one they no longer host goes too.
func (q *Queries) SetLumaHosts(ctx context.Context, eventID string, hosts []LumaHost) error {
	before, err := q.attendeesAt(ctx, eventID)
	if err != nil {
		return err
	}
	if err := q.Exec(ctx, `DELETE FROM event_luma_hosts WHERE event_id = ?`, eventID); err != nil {
		return err
	}
	for _, h := range hosts {
		email := strings.ToLower(strings.TrimSpace(h.Email))
		if h.ID == "" || email == "" {
			continue
		}
		if err := q.Exec(ctx, `INSERT INTO event_luma_hosts(event_id, host_id, email, name) SELECT ?1,?2,?3,nullif(?4,'')
			WHERE NOT EXISTS (SELECT 1 FROM erased_hosts WHERE event_id = ?1 AND host_id = ?2) ON CONFLICT DO NOTHING`, eventID, h.ID, email, h.Name); err != nil {
			return err
		}
	}
	return q.dropUnseenAttendees(ctx, before)
}

// attendeesAt lists the attendees an event has as guests or Luma hosts.
func (q *Queries) attendeesAt(ctx context.Context, eventID string) (ids []string, err error) {
	err = iter(q.q.QueryContext(ctx, `SELECT attendee_id FROM event_guests WHERE event_id = ?1 AND attendee_id IS NOT NULL
		UNION SELECT a.id FROM event_luma_hosts h JOIN attendees a ON a.email = h.email WHERE h.event_id = ?1`, eventID)).each(func(rows *sql.Rows) error {
		var id string
		err := rows.Scan(&id)
		ids = append(ids, id)
		return err
	})
	return ids, err
}
