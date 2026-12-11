package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/luma"
)

// Who each guest is (migration 0058). Every way guests arrive (CSV import, the ingest API,
// Luma Plus) goes through AttachGuests: an email finds a member, a full name only asks an
// officer, and everyone else is an attendee with a history of their own. MergeAttendees
// moves that history to the member once the email is theirs.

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

// MemberMatches maps every folded email known to be a member's to that member.
func (q *Queries) MemberMatches(ctx context.Context) (map[string]MemberMatch, error) {
	d1, err := q.MemberIDsByEmail(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]MemberMatch, len(d1))
	err = iter(q.q.QueryContext(ctx, `SELECT email, person_id FROM member_emails`)).each(func(rows *sql.Rows) error {
		var email, id string
		if err := rows.Scan(&email, &id); err != nil {
			return err
		}
		out[Fold(email)] = MemberMatch{id, "alias"}
		return nil
	})
	for email, id := range d1 {
		out[email] = MemberMatch{id, "email"}
	}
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

// guestRow is a stored event_guests row.
type guestRow struct {
	ID                    string
	EventID               string
	Email                 string
	Name, GuestID, Status *string
	Registered, CheckedIn *int64
	MemberID, AttendeeID  *string
	Match                 string
	fresh                 bool // added by the running AttachGuests call
}

func (q *Queries) guestRows(ctx context.Context, where string, args ...any) ([]*guestRow, error) {
	var out []*guestRow
	err := iter(q.q.QueryContext(ctx, `SELECT id, event_id, email, name, luma_guest_id, approval_status, registered_at, checked_in_at, member_id, attendee_id, match FROM event_guests WHERE `+where+` ORDER BY created_at, id`, args...)).each(func(rows *sql.Rows) error {
		g := &guestRow{}
		if err := rows.Scan(&g.ID, &g.EventID, &g.Email, &g.Name, &g.GuestID, &g.Status, &g.Registered, &g.CheckedIn, &g.MemberID, &g.AttendeeID, &g.Match); err != nil {
			return err
		}
		out = append(out, g)
		return nil
	})
	return out, err
}

func (q *Queries) saveGuestRow(ctx context.Context, g *guestRow) error {
	return q.Exec(ctx, `UPDATE event_guests SET email=?, name=?, luma_guest_id=?, approval_status=?, registered_at=?, checked_in_at=?, member_id=?, attendee_id=?, match=? WHERE id=?`,
		g.Email, g.Name, g.GuestID, g.Status, g.Registered, g.CheckedIn, g.MemberID, g.AttendeeID, g.Match, g.ID)
}

// absorb folds a second registration of the same person at the same event into g: the
// earliest registration, any check-in, and the status that counts as registered.
func (g *guestRow) absorb(o *guestRow) {
	if !luma.IsRegistered(g.Status, g.CheckedIn != nil) && luma.IsRegistered(o.Status, o.CheckedIn != nil) {
		g.Status = o.Status
	}
	g.Registered, g.CheckedIn = earliest(g.Registered, o.Registered), earliest(g.CheckedIn, o.CheckedIn)
	if g.Name == nil {
		g.Name = o.Name
	}
	if g.GuestID == nil {
		g.GuestID = o.GuestID
	}
}

func earliest(a, b *int64) *int64 {
	if a == nil || (b != nil && *b < *a) {
		return b
	}
	return a
}

// collapse keeps one of two stored rows for one person at one event. A survey response
// under the dropped address follows, so it still matches the check-in.
func (q *Queries) collapse(ctx context.Context, keep, drop *guestRow) error {
	if err := q.Exec(ctx, `DELETE FROM event_guests WHERE id = ?`, drop.ID); err != nil {
		return err
	}
	if err := q.Exec(ctx, `UPDATE OR IGNORE reflections SET email = ? WHERE event_id = ? AND email = ?`, keep.Email, keep.EventID, drop.Email); err != nil {
		return err
	}
	keep.absorb(drop)
	return q.saveGuestRow(ctx, keep)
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
func (g *guestRow) merge(in GuestIn) {
	set(&g.Name, in.Name)
	set(&g.GuestID, in.LumaGuestID)
	set(&g.Status, in.ApprovalStatus)
	set(&g.Registered, in.RegisteredAt)
	set(&g.CheckedIn, in.CheckedInAt)
	for _, field := range in.Clear {
		switch field {
		case "name":
			g.Name = nil
		case "lumaGuestId":
			g.GuestID = nil
		case "approvalStatus":
			g.Status = nil
		case "registeredAt":
			g.Registered = nil
		case "checkedInAt":
			g.CheckedIn = nil
		}
	}
}

func set[T any](dst **T, v *T) {
	if v != nil {
		*dst = v
	}
}

// GuestSource says how guests arrived. BatchID is the import_batches row of a CSV.
type GuestSource struct {
	Kind    string
	BatchID *string
}

// AttachResult counts what AttachGuests did. Members, Reviews, AttendeesNew, AttendeesKnown
// and AlreadyImported sort every guest into one group; Matches are the reviews of this call.
type AttachResult struct {
	Created, Updated             int
	Members, Reviews             int
	AttendeesNew, AttendeesKnown int
	AlreadyImported              int
	Matches                      []MatchReview
}

// matcher is what deciding who a guest is needs, read once per call.
type matcher struct {
	members map[string]MemberMatch
	names   map[string][]string
	batch   *string
	now     int64
}

func (q *Queries) newMatcher(ctx context.Context, batch *string, now int64) (*matcher, error) {
	members, err := q.MemberMatches(ctx)
	if err != nil {
		return nil, err
	}
	names, err := q.memberNames(ctx)
	return &matcher{members, names, batch, now}, err
}

// AttachGuests adds guests to an event or updates the rows it has, and says whose each row
// is. A guest is the same row by Luma guest id, by email, or by being the same member under
// another of their addresses, so repeating a call changes nothing.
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
	byEmail, byGuest, byMember := map[string]*guestRow{}, map[string]*guestRow{}, map[string]*guestRow{}
	index := func(g *guestRow) {
		byEmail[g.Email] = g
		if g.GuestID != nil {
			byGuest[*g.GuestID] = g
		}
		if g.MemberID != nil {
			byMember[*g.MemberID] = g
		}
	}
	forget := func(g *guestRow) {
		if byEmail[g.Email] == g {
			delete(byEmail, g.Email)
		}
		if g.GuestID != nil && byGuest[*g.GuestID] == g {
			delete(byGuest, *g.GuestID)
		}
		if g.MemberID != nil && byMember[*g.MemberID] == g {
			delete(byMember, *g.MemberID)
		}
	}
	for _, g := range stored {
		index(g)
	}
	for _, in := range guests {
		in.Email = strings.ToLower(strings.TrimSpace(in.Email))
		if in.LumaGuestID != nil && strings.TrimSpace(*in.LumaGuestID) == "" {
			in.LumaGuestID = nil
		}
		member, isMember := m.members[Fold(in.Email)]
		row := byEmail[in.Email]
		var same, twin *guestRow // the same Luma guest, the same member
		if in.LumaGuestID != nil {
			same = byGuest[*in.LumaGuestID]
		}
		if isMember {
			twin = byMember[member.PersonID]
		}
		formerAttendee, created := "", false
		switch {
		case row == nil && same != nil:
			row = same
			forget(row)
			if row != twin { // the guest changed their address on Luma: decide again whose row it is
				if row.AttendeeID != nil {
					formerAttendee = *row.AttendeeID
				}
				row.Email, row.MemberID, row.AttendeeID = in.Email, nil, nil
			}
			row.merge(in)
		case row == nil && twin != nil: // a member's second address at this event
			row = twin
			forget(row)
			row.absorb(&guestRow{Name: in.Name, GuestID: in.LumaGuestID, Status: in.ApprovalStatus, Registered: in.RegisteredAt, CheckedIn: in.CheckedInAt})
		case row == nil:
			row = &guestRow{ID: in.ID, EventID: eventID, Email: in.Email, Match: "none", fresh: true}
			if row.ID == "" {
				row.ID = auth.UUID()
			}
			if err := q.Exec(ctx, `INSERT INTO event_guests(id, event_id, email, batch_id, source, created_at) VALUES(?,?,?,?,?,?)`, row.ID, eventID, row.Email, src.BatchID, src.Kind, now); err != nil {
				return res, err
			}
			row.merge(in)
			created = true
		default:
			forget(row)
			if same != nil && same != row { // the guest's new address already has a row
				forget(same)
				if err := q.collapse(ctx, row, same); err != nil {
					return res, err
				}
				if same.AttendeeID != nil {
					formerAttendee = *same.AttendeeID
				}
			}
			row.merge(in)
		}
		if created {
			res.Created++
		} else {
			res.Updated++
		}

		var review *MatchReview
		known := false
		switch {
		case isMember:
			row.MemberID, row.AttendeeID, row.Match = &member.PersonID, nil, member.Via
		case row.MemberID != nil:
			// Already a member's row: it stays theirs if they left the member list.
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
		if twin != nil && isMember && twin != row && byMember[member.PersonID] == twin {
			forget(twin)
			if err := q.collapse(ctx, twin, row); err != nil {
				return res, err
			}
			row = twin
		} else if err := q.saveGuestRow(ctx, row); err != nil {
			return res, err
		}
		index(row)
		if formerAttendee != "" && (row.AttendeeID == nil || *row.AttendeeID != formerAttendee) {
			if err := q.dropUnseenAttendee(ctx, formerAttendee); err != nil {
				return res, err
			}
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
	}
	return res, nil
}

type attendee struct {
	ID, Email   string
	Name        *string
	FirstSeenAt int64
}

// attendeeFor finds or adds the attendee with this email; known says they were there before.
func (q *Queries) attendeeFor(ctx context.Context, email string, name *string, seen, now int64) (a attendee, known bool, err error) {
	err = q.q.QueryRowContext(ctx, `SELECT id, email, name, first_seen_at FROM attendees WHERE email = ?`, email).Scan(&a.ID, &a.Email, &a.Name, &a.FirstSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		a = attendee{auth.UUID(), email, name, seen}
		return a, false, q.Exec(ctx, `INSERT INTO attendees(id, email, name, first_seen_at, created_at) VALUES(?,?,?,?,?)`, a.ID, a.Email, a.Name, a.FirstSeenAt, now)
	}
	if err != nil {
		return a, true, err
	}
	set(&a.Name, name)
	a.FirstSeenAt = min(a.FirstSeenAt, seen)
	return a, true, q.Exec(ctx, `UPDATE attendees SET name = ?, first_seen_at = ? WHERE id = ?`, a.Name, a.FirstSeenAt, a.ID)
}

// dropUnseenAttendee deletes an attendee with no event left (their guest changed address).
func (q *Queries) dropUnseenAttendee(ctx context.Context, id string) error {
	var n int
	if err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM event_guests WHERE attendee_id = ?`, id).Scan(&n); err != nil || n > 0 {
		return err
	}
	if err := q.Exec(ctx, `UPDATE match_reviews SET status = 'superseded' WHERE attendee_id = ? AND status = 'pending'`, id); err != nil {
		return err
	}
	return q.Exec(ctx, `DELETE FROM attendees WHERE id = ?`, id)
}

// proposeMember asks an officer whether an attendee is the one member with their full name.
// A pair someone answered "not them" to is never asked again. It returns the question, if one
// is open, and the match value the attendee's rows carry.
func (q *Queries) proposeMember(ctx context.Context, m *matcher, a attendee) (*MatchReview, string, error) {
	if a.Name != nil {
		if ids := m.names[MatchKey(*a.Name)]; len(ids) == 1 {
			// A question settled another way can come back: the member left the list and returned.
			res, err := q.q.ExecContext(ctx, `INSERT INTO match_reviews(id, attendee_id, email, guest_name, candidate_person_id, batch_id, created_at) VALUES(?,?,?,?,?,?,?)
				ON CONFLICT(email, candidate_person_id) DO UPDATE SET status = 'pending', attendee_id = excluded.attendee_id, guest_name = excluded.guest_name,
				  batch_id = excluded.batch_id, decided_by = NULL, decided_at = NULL WHERE status IN ('superseded','confirmed')`,
				auth.UUID(), a.ID, a.Email, *a.Name, ids[0], m.batch, m.now)
			if err != nil {
				return nil, "", err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				if err := q.Exec(ctx, `UPDATE event_guests SET match = 'name_pending' WHERE attendee_id = ?`, a.ID); err != nil {
					return nil, "", err
				}
			}
		}
	}
	open, err := q.reviews(ctx, `r.status = 'pending' AND r.attendee_id = ?`, a.ID)
	if err != nil || len(open) == 0 {
		return nil, "none", err
	}
	return &open[0], "name_pending", nil
}

// MergeAttendees runs after members change: an attendee whose email is now a member's has
// their history moved to that member and is deleted, and the rest are compared by name. who
// carries the audit actor and time. It returns how many attendees became members.
func (q *Queries) MergeAttendees(ctx context.Context, who AuditEntry) (int, error) {
	m, err := q.newMatcher(ctx, nil, int64(who.CreatedAt))
	if err != nil {
		return 0, err
	}
	var all []attendee
	if err := iter(q.q.QueryContext(ctx, `SELECT id, email, name, first_seen_at FROM attendees ORDER BY email`)).each(func(rows *sql.Rows) error {
		var a attendee
		if err := rows.Scan(&a.ID, &a.Email, &a.Name, &a.FirstSeenAt); err != nil {
			return err
		}
		all = append(all, a)
		return nil
	}); err != nil {
		return 0, err
	}
	// A question about someone who left the member list is closed; it is asked again if they return.
	if err := q.Exec(ctx, `UPDATE event_guests SET match = 'none' WHERE match = 'name_pending' AND attendee_id IN (
		SELECT attendee_id FROM match_reviews WHERE status = 'pending' AND candidate_person_id NOT IN (SELECT person_id FROM members_mirror))`); err != nil {
		return 0, err
	}
	if err := q.Exec(ctx, `UPDATE match_reviews SET status = 'superseded' WHERE status = 'pending' AND candidate_person_id NOT IN (SELECT person_id FROM members_mirror)`); err != nil {
		return 0, err
	}
	merged := 0
	for _, a := range all {
		if member, ok := m.members[Fold(a.Email)]; ok {
			if err := q.mergeAttendee(ctx, a, member, who); err != nil {
				return merged, err
			}
			merged++
		} else if _, match, err := q.proposeMember(ctx, m, a); err != nil {
			return merged, err
		} else if match == "name_pending" {
			if err := q.Exec(ctx, `UPDATE event_guests SET match = 'name_pending' WHERE attendee_id = ? AND match <> 'name_pending'`, a.ID); err != nil {
				return merged, err
			}
		}
	}
	return merged, nil
}

// mergeAttendee moves one attendee's history to a member and deletes the attendee, inside the
// caller's transaction. The audit entry holds every moved row, and collapsed rows in full.
func (q *Queries) mergeAttendee(ctx context.Context, a attendee, member MemberMatch, who AuditEntry) error {
	rows, err := q.guestRows(ctx, `attendee_id = ?`, a.ID)
	if err != nil {
		return err
	}
	type moved struct {
		EventID   string         `json:"eventId"`
		GuestRow  string         `json:"guestRow"`
		Collapsed map[string]any `json:"collapsed,omitempty"`
	}
	list := []moved{}
	for _, g := range rows {
		twins, err := q.guestRows(ctx, `event_id = ? AND member_id = ?`, g.EventID, member.PersonID)
		if err != nil {
			return err
		}
		if len(twins) > 0 {
			if err := q.collapse(ctx, twins[0], g); err != nil {
				return err
			}
			list = append(list, moved{g.EventID, twins[0].ID, map[string]any{"id": g.ID, "email": g.Email, "name": g.Name, "lumaGuestId": g.GuestID,
				"approvalStatus": g.Status, "registeredAt": g.Registered, "checkedInAt": g.CheckedIn}})
			continue
		}
		g.MemberID, g.AttendeeID, g.Match = &member.PersonID, nil, member.Via
		if err := q.saveGuestRow(ctx, g); err != nil {
			return err
		}
		list = append(list, moved{EventID: g.EventID, GuestRow: g.ID})
	}
	if err := q.Exec(ctx, `UPDATE luma_guests SET member_id = ? WHERE email = ?`, member.PersonID, a.Email); err != nil {
		return err
	}
	if err := q.Exec(ctx, `UPDATE match_reviews SET status = 'superseded', decided_at = ? WHERE attendee_id = ? AND status = 'pending'`, int64(who.CreatedAt), a.ID); err != nil {
		return err
	}
	if err := q.Exec(ctx, `DELETE FROM attendees WHERE id = ?`, a.ID); err != nil {
		return err
	}
	return q.auditAs(ctx, who, "attendee.merged", "attendee", a.ID,
		map[string]any{"email": a.Email, "name": a.Name, "firstSeenAt": a.FirstSeenAt},
		map[string]any{"memberId": member.PersonID, "via": member.Via, "rows": list})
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
	Events               int // the attendee's events, which move to the member on a yes
	MemberID, MemberName string
	MemberEmail          *string
	MemberJoined         string
	CreatedAt            int64
}

func (q *Queries) reviews(ctx context.Context, where string, args ...any) ([]MatchReview, error) {
	out := []MatchReview{}
	err := iter(q.q.QueryContext(ctx, `SELECT r.id, r.email, r.guest_name, (SELECT count(*) FROM event_guests g WHERE g.attendee_id = r.attendee_id),
		m.person_id, m.first_name || ' ' || m.last_name, coalesce(nullif(m.uw_email,''), nullif(json_extract(m.record_json,'$.cs_email'),''), nullif(json_extract(m.record_json,'$.personal_email'),'')), m.join_date, r.created_at
		FROM match_reviews r JOIN members_mirror m ON m.person_id = r.candidate_person_id WHERE `+where+` ORDER BY r.created_at DESC, r.guest_name, r.id`, args...)).each(func(rows *sql.Rows) error {
		var r MatchReview
		if err := rows.Scan(&r.ID, &r.Email, &r.GuestName, &r.Events, &r.MemberID, &r.MemberName, &r.MemberEmail, &r.MemberJoined, &r.CreatedAt); err != nil {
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
	to := "rejected"
	if confirm {
		to = "confirmed"
	}
	if err := q.Exec(ctx, `UPDATE match_reviews SET status = ?, decided_by = ?, decided_at = ? WHERE id = ?`, to, who.ActorUserID, int64(who.CreatedAt), id); err != nil {
		return err
	}
	if err := q.auditAs(ctx, who, "match_review."+to, "match_review", id, nil, map[string]any{"email": email, "memberId": person}); err != nil {
		return err
	}
	if !confirm {
		return q.Exec(ctx, `UPDATE event_guests SET match = 'none' WHERE match = 'name_pending' AND attendee_id IN (SELECT attendee_id FROM match_reviews WHERE id = ?)
			AND NOT EXISTS (SELECT 1 FROM match_reviews r WHERE r.attendee_id = event_guests.attendee_id AND r.status = 'pending')`, id)
	}
	if _, err := q.Member(ctx, person); err != nil { // they left the member list since
		return err
	}
	if err := q.Exec(ctx, `INSERT INTO member_emails(email, person_id, confirmed_by, confirmed_at) VALUES(?,?,?,?)
		ON CONFLICT(email) DO UPDATE SET person_id = excluded.person_id, confirmed_by = excluded.confirmed_by, confirmed_at = excluded.confirmed_at`, email, person, who.ActorUserID, int64(who.CreatedAt)); err != nil {
		return err
	}
	var a attendee
	err = q.q.QueryRowContext(ctx, `SELECT id, email, name, first_seen_at FROM attendees WHERE email = ?`, email).Scan(&a.ID, &a.Email, &a.Name, &a.FirstSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return q.mergeAttendee(ctx, a, MemberMatch{person, "alias"}, who)
}

// ImportBatch is one uploaded guest file.
type ImportBatch struct {
	ID, SHA256, FileName string
	EventID              *string
	Rows                 int
	Status               string // held | applied | duplicate
	DuplicateOf          *string
	Held                 []GuestIn // the guests of a held file
	CreatedBy            *string
	CreatedByName        *string // read only
	CreatedAt            int64
}

// InsertImportBatch records a CSV upload.
func (q *Queries) InsertImportBatch(ctx context.Context, b ImportBatch) error {
	var held *string
	if b.Status == "held" {
		raw, err := json.Marshal(b.Held)
		if err != nil {
			return err
		}
		s := string(raw)
		held = &s
	}
	return q.Exec(ctx, `INSERT INTO import_batches(id, event_id, source, file_sha256, file_name, rows_total, status, duplicate_of, held_json, created_by, created_at) VALUES(?,?,'csv',?,?,?,?,?,?,?,?)`,
		b.ID, b.EventID, b.SHA256, b.FileName, b.Rows, b.Status, b.DuplicateOf, held, b.CreatedBy, b.CreatedAt)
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

// LikelyDuplicate is an event with the same title on the same day in the club's zone, or
// ErrNotFound. Two real events can share both, so the caller asks an officer.
func (q *Queries) LikelyDuplicate(ctx context.Context, name, startsAt string, zone *time.Location) (*Event, error) {
	key := MatchKey(name)
	start, err := luma.ParseInstant(startsAt)
	if err != nil || key == "" {
		return nil, ErrNotFound
	}
	day := start.In(zone).Format(time.DateOnly)
	found := ""
	err = iter(q.q.QueryContext(ctx, `SELECT id, name, starts_at FROM events WHERE coalesce(starts_at,'') <> '' ORDER BY luma_id IS NOT NULL, created_at, id`)).each(func(rows *sql.Rows) error {
		var id, title, starts string
		if err := rows.Scan(&id, &title, &starts); err != nil {
			return err
		}
		if t, err := luma.ParseInstant(starts); err == nil && found == "" && t.In(zone).Format(time.DateOnly) == day && MatchKey(title) == key {
			found = id
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if found == "" {
		return nil, ErrNotFound
	}
	return q.EventByID(ctx, found)
}

// EventHold is an import waiting for an officer to say whether its event already exists.
type EventHold struct {
	ID, BatchID                string
	CandidateID, CandidateName *string
	CandidateStarts            *string
	LumaID, Name, StartsAt     string
	Status                     string
	FileName                   string
	Rows                       int
	CreatedByName              *string
	CreatedAt                  int64
}

const holdSelect = `SELECT h.id, h.batch_id, e.id, e.name, e.starts_at, h.incoming_luma_id, h.incoming_name, h.incoming_starts_at, h.status, coalesce(b.file_name,''), b.rows_total, u.name, h.created_at
	FROM event_holds h JOIN import_batches b ON b.id = h.batch_id LEFT JOIN events e ON e.id = h.candidate_event_id LEFT JOIN users u ON u.id = b.created_by `

func (q *Queries) holds(ctx context.Context, where string, args ...any) ([]EventHold, error) {
	out := []EventHold{}
	err := iter(q.q.QueryContext(ctx, holdSelect+where, args...)).each(func(rows *sql.Rows) error {
		var h EventHold
		if err := rows.Scan(&h.ID, &h.BatchID, &h.CandidateID, &h.CandidateName, &h.CandidateStarts, &h.LumaID, &h.Name, &h.StartsAt, &h.Status, &h.FileName, &h.Rows, &h.CreatedByName, &h.CreatedAt); err != nil {
			return err
		}
		out = append(out, h)
		return nil
	})
	return out, err
}

// PendingHolds lists the imports waiting for an officer.
func (q *Queries) PendingHolds(ctx context.Context) ([]EventHold, error) {
	return q.holds(ctx, `WHERE h.status = 'pending' ORDER BY h.created_at DESC, h.id`)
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

// HoldImport keeps a file back until an officer decides. A newer upload for the same Luma
// event takes the place of the one waiting, so there is one question per event.
func (q *Queries) HoldImport(ctx context.Context, b ImportBatch, candidateID, lumaID, name, startsAt string) (*EventHold, error) {
	if err := q.Exec(ctx, `DELETE FROM import_batches WHERE status = 'held' AND id IN (SELECT batch_id FROM event_holds WHERE status = 'pending' AND incoming_luma_id = ?)`, lumaID); err != nil {
		return nil, err
	}
	b.Status = "held"
	if err := q.InsertImportBatch(ctx, b); err != nil {
		return nil, err
	}
	id := auth.UUID()
	if err := q.Exec(ctx, `INSERT INTO event_holds(id, batch_id, candidate_event_id, incoming_luma_id, incoming_name, incoming_starts_at, created_at) VALUES(?,?,?,?,?,?,?)`,
		id, b.ID, candidateID, lumaID, name, startsAt, b.CreatedAt); err != nil {
		return nil, err
	}
	return q.EventHold(ctx, id)
}

// HeldImport is the batch behind a hold, with its guests.
func (q *Queries) HeldImport(ctx context.Context, batchID string) (*ImportBatch, error) {
	b := &ImportBatch{ID: batchID}
	var held *string
	if err := q.q.QueryRowContext(ctx, `SELECT file_sha256, coalesce(file_name,''), rows_total, status, held_json, created_by, created_at FROM import_batches WHERE id = ?`, batchID).
		Scan(&b.SHA256, &b.FileName, &b.Rows, &b.Status, &held, &b.CreatedBy, &b.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	if held == nil {
		return b, nil
	}
	return b, json.Unmarshal([]byte(*held), &b.Held)
}

// CloseHold records the officer's answer: the same event, or a different one.
func (q *Queries) CloseHold(ctx context.Context, id string, same bool, by *string, now int64) error {
	status := "separate"
	if same {
		status = "merged"
	}
	return q.Exec(ctx, `UPDATE event_holds SET status = ?, decided_by = ?, decided_at = ? WHERE id = ?`, status, by, now, id)
}

// EventMergedFrom is the event an officer said a Luma event id is the same as, or ErrNotFound.
func (q *Queries) EventMergedFrom(ctx context.Context, lumaID string) (*Event, error) {
	var id string
	err := q.q.QueryRowContext(ctx, `SELECT candidate_event_id FROM event_holds WHERE status = 'merged' AND incoming_luma_id = ? AND candidate_event_id IS NOT NULL ORDER BY decided_at DESC LIMIT 1`, lumaID).Scan(&id)
	if err != nil {
		return nil, notFound(err)
	}
	return q.EventByID(ctx, id)
}

// LumaHost is a host the Luma API lists for an event.
type LumaHost struct{ ID, Email, Name string }

// SetLumaHosts replaces an event's Luma hosts.
func (q *Queries) SetLumaHosts(ctx context.Context, eventID string, hosts []LumaHost) error {
	if err := q.Exec(ctx, `DELETE FROM event_luma_hosts WHERE event_id = ?`, eventID); err != nil {
		return err
	}
	for _, h := range hosts {
		email := strings.ToLower(strings.TrimSpace(h.Email))
		if h.ID == "" || email == "" {
			continue
		}
		if err := q.Exec(ctx, `INSERT INTO event_luma_hosts(event_id, host_id, email, name) VALUES(?,?,?,nullif(?,'')) ON CONFLICT DO NOTHING`, eventID, h.ID, email, h.Name); err != nil {
			return err
		}
	}
	return nil
}
