package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"officerdashboard/internal/auth"
)

// One person's page: their events, the addresses that are theirs, and the guests who were
// merged into them, with the Undo for those.

// Attendee is someone who came to events and isn't a member.
type Attendee struct {
	ID, Email   string
	Name        *string
	FirstSeenAt int64
}

func (q *Queries) Attendee(ctx context.Context, id string) (Attendee, error) {
	var a attendee
	err := a.scan(q.q.QueryRowContext(ctx, `SELECT `+attendeeCols+` FROM attendees WHERE id = ?`, id))
	return Attendee{a.ID, a.Email, a.Name, a.FirstSeenAt}, notFound(err)
}

// MergedInto is the member an attendee became, so that an old link to the attendee still works.
func (q *Queries) MergedInto(ctx context.Context, attendeeID string) (string, error) {
	var to sql.NullString
	var at int64
	err := q.q.QueryRowContext(ctx, `SELECT json_extract(after_json,'$.memberId'), created_at FROM audit_log
		WHERE entity_type = 'attendee' AND entity_id = ? AND action = 'attendee.merged' ORDER BY created_at DESC, rowid DESC LIMIT 1`, attendeeID).Scan(&to, &at)
	if err == nil && !to.Valid {
		return "", ErrNotFound
	}
	if err != nil {
		return "", notFound(err)
	}
	return q.memberSince(ctx, to.String, at)
}

// PersonEvent is one event of one person.
type PersonEvent struct {
	ID, Name, StartsAt, Status string
	EndsAt, Location           *string
	RSVP, Attended, Hosted     bool
	CheckIns                   bool // somebody was checked in at the event
}

// PersonEvents is one person's history, newest first, without drafts and events that have no date
// yet. A host is found by the member list, so for a removed member give the emails of their kept
// record; an address that is another member's now is left out. accounts are the officer accounts that
// are a removed member's. This is what the person_events view says of one person, without working it out for
// everybody (TestAddressLookupsFollowTheView). onRecord is MemberIDsByEmail.
func (q *Queries) PersonEvents(ctx context.Context, kind, id string, emails, accounts []string, onRecord map[string]string) ([]PersonEvent, error) {
	hosts, addresses, err := q.hostsAs(ctx, kind, id, emails, onRecord)
	if err != nil {
		return nil, err
	}
	column := "member_id IS NULL AND attendee_id"
	if kind == "member" {
		column = "member_id"
	}
	out := []PersonEvent{}
	err = iter(q.q.QueryContext(ctx, `WITH mine AS (
		 SELECT event_id, rsvp, attended, 0 AS hosted FROM guest_rsvp WHERE `+column+` = ?1
		 UNION ALL SELECT event_id, 0, 0, 1 FROM event_luma_hosts WHERE email IN (SELECT value FROM json_each(?2))
		 UNION ALL SELECT event_id, 0, 0, 1 FROM event_host_officers WHERE user_id IN (SELECT value FROM json_each(?3)))
		SELECT e.id, e.name, e.starts_at, e.status, e.ends_at, e.location, max(m.rsvp), max(m.attended), max(m.hosted),
		 EXISTS (SELECT 1 FROM event_guests g WHERE g.event_id = e.id AND g.checked_in_at IS NOT NULL)
		FROM mine m JOIN events e ON e.id = m.event_id WHERE e.starts_at IS NOT NULL AND e.status <> 'draft'
		GROUP BY e.id HAVING max(m.rsvp) + max(m.attended) + max(m.hosted) > 0 ORDER BY instant_ms(e.starts_at) DESC, e.id`, id, jsonList(addresses), jsonList(append(hosts, accounts...)))).each(func(rows *sql.Rows) error {
		var e PersonEvent
		err := rows.Scan(&e.ID, &e.Name, &e.StartsAt, &e.Status, &e.EndsAt, &e.Location, &e.RSVP, &e.Attended, &e.Hosted, &e.CheckIns)
		out = append(out, e)
		return err
	})
	return out, err
}

// hostsAs finds what makes somebody a host: the officer accounts that are theirs, and the addresses
// that are, as a Luma host has them. onRecord is MemberIDsByEmail.
func (q *Queries) hostsAs(ctx context.Context, kind, id string, kept []string, onRecord map[string]string) (accounts, addresses []string, err error) {
	member := kind == "member"
	source := `SELECT email FROM attendees WHERE id = ?1`
	if member {
		source = `SELECT email FROM (SELECT ` + memberUWKey + ` AS email FROM members_mirror WHERE person_id = ?1 UNION SELECT ` + memberCSKey + ` FROM members_mirror WHERE person_id = ?1
			UNION SELECT ` + memberPersonalKey + ` FROM members_mirror WHERE person_id = ?1 UNION SELECT email FROM member_emails WHERE person_id = ?1) WHERE email IS NOT NULL`
	}
	own, err := q.texts(ctx, source, id)
	if err != nil {
		return nil, nil, err
	}
	luma, err := q.texts(ctx, `SELECT DISTINCT email FROM event_luma_hosts WHERE email IN (SELECT value FROM json_each(?))`, jsonList(own))
	if err != nil {
		return nil, nil, err
	}
	confirmed := map[string]string{}
	if addresses = append(luma, kept...); len(addresses) > 0 {
		if confirmed, err = q.ConfirmedMembers(ctx, addresses); err != nil {
			return nil, nil, err
		}
	}
	owner := MemberOf(onRecord, confirmed)
	addresses = slices.DeleteFunc(addresses, func(e string) bool {
		who := owner(e)
		return who != id && (who != "" || member && !slices.Contains(kept, e))
	})
	accounts, err = q.accountsOf(ctx, member, id, own, onRecord)
	return accounts, addresses, err
}

// accountsOf finds the officer accounts of a member, or of an attendee: those that are no member's
// and whose first address that an attendee has is this one's.
func (q *Queries) accountsOf(ctx context.Context, member bool, id string, own []string, onRecord map[string]string) ([]string, error) {
	may, err := q.textSet(ctx, `SELECT user_id FROM officer_address WHERE email IN (SELECT value FROM json_each(?1)) UNION SELECT user_id FROM officer_link_claim WHERE person_id = ?2`, jsonList(own), id)
	if err != nil || len(may) == 0 {
		return nil, err
	}
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	emails := []string{}
	for _, u := range users {
		if may[u.ID] {
			emails = append(emails, OfficerEmails(u)...)
		}
	}
	confirmed, err := q.ConfirmedMembers(ctx, emails)
	if err != nil {
		return nil, err
	}
	attendees, err := q.AttendeesWithEmail(ctx, emails)
	if err != nil {
		return nil, err
	}
	links, err := q.LinkClaims(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, u := range users {
		if !may[u.ID] {
			continue
		}
		m := MatchOfficer(u, MemberOf(onRecord, confirmed), links[u.ID])
		theirs := m.MemberID == id
		if !member {
			at := slices.IndexFunc(OfficerEmails(u), func(e string) bool { return attendees[e] != "" })
			theirs = m.None() && at >= 0 && attendees[OfficerEmails(u)[at]] == id
		}
		if theirs {
			out = append(out, u.ID)
		}
	}
	return out, nil
}

// PersonEmail is an address of a member that isn't on their record: one an officer confirmed, or
// one their event registrations still have.
type PersonEmail struct {
	Email       string
	ConfirmedBy *string // a user id
	ConfirmedAt *int64
	Events      int
}

// MemberOtherEmails lists a member's addresses beside those on their record (known).
func (q *Queries) MemberOtherEmails(ctx context.Context, personID string, known []string) ([]PersonEmail, error) {
	out := []PersonEmail{}
	err := iter(q.q.QueryContext(ctx, `WITH used AS (
		 SELECT g.event_id, g.email FROM event_guests g WHERE g.member_id = ?1 AND NOT EXISTS (SELECT 1 FROM event_guest_addresses a WHERE a.guest_row_id = g.id AND a.former = 0)
		 UNION SELECT a.event_id, a.email FROM event_guests g JOIN event_guest_addresses a ON a.guest_row_id = g.id AND a.former = 0 WHERE g.member_id = ?1)
		SELECT e.email, c.confirmed_by, c.confirmed_at, (SELECT count(*) FROM used u WHERE u.email = e.email)
		FROM (SELECT email FROM used UNION SELECT email FROM member_emails WHERE person_id = ?1) e
		LEFT JOIN member_emails c ON c.email = e.email AND c.person_id = ?1 ORDER BY c.email IS NULL, e.email`, personID)).each(func(rows *sql.Rows) error {
		var e PersonEmail
		err := rows.Scan(&e.Email, &e.ConfirmedBy, &e.ConfirmedAt, &e.Events)
		if !slices.Contains(known, emailKey(e.Email)) {
			out = append(out, e)
		}
		return err
	})
	return out, err
}

// Why a merge can't be undone now.
const (
	MergeOnRecord   = "on_record"   // the member's own record has the address, so the next sync would merge it again
	MergeMemberAway = "member_away" // the member was removed
	MergeMovedOn    = "moved_on"    // the visits aren't under the member any more
)

// ErrMergeBlocked means a merge can't be undone as things are; PersonMerges says why.
var ErrMergeBlocked = errors.New("merge cannot be undone")

// PersonMerge is a guest who was made part of a member.
type PersonMerge struct {
	ID      string // the audit entry
	Email   string
	Name    *string
	By      *string // a user id; nil when a sync did it
	At      int64
	Answer  bool   // an officer said "It's them"
	Events  int    // the member's events under the address now
	Blocked string // "" when it can be undone

	attendee attendee
	member   string
	review   *string
	rows     []mergedRow
}

// mergedRow is what UndoMerge takes from an audit entry: the registrations themselves are read
// from the rows as they are now.
type mergedRow struct {
	EventID string `json:"eventId"`
	Was     struct {
		BatchID      *string  `json:"batchId"`
		Source       *string  `json:"source"`
		CreatedAt    int64    `json:"createdAt"`
		FormerEmails []string `json:"formerEmails"`
	} `json:"was"`
}

func (q *Queries) merges(ctx context.Context, where string, args ...any) ([]PersonMerge, error) {
	all, out := []PersonMerge{}, []PersonMerge{}
	err := iter(q.q.QueryContext(ctx, `SELECT a.id, a.entity_id, a.actor_user_id, a.created_at, a.before_json, a.after_json FROM audit_log a
		WHERE a.entity_type = 'attendee' AND a.action = 'attendee.merged' AND a.before_json IS NOT NULL AND a.after_json IS NOT NULL AND `+where+`
		 AND NOT EXISTS (SELECT 1 FROM audit_log u WHERE u.entity_type = 'attendee' AND u.entity_id = a.entity_id AND u.action = 'attendee.unmerged' AND json_extract(u.before_json,'$.mergeId') = a.id)
		ORDER BY a.created_at DESC, a.rowid DESC`, args...)).each(func(rows *sql.Rows) error {
		var m PersonMerge
		var before, after string
		if err := rows.Scan(&m.ID, &m.attendee.ID, &m.By, &m.At, &before, &after); err != nil {
			return err
		}
		var was struct {
			Email                  string
			Name                   *string
			FirstSeenAt, CreatedAt int64
		}
		var is struct {
			MemberID, Via string
			ReviewID      *string
			Rows          []mergedRow
		}
		if err := errors.Join(json.Unmarshal([]byte(before), &was), json.Unmarshal([]byte(after), &is)); err != nil {
			return err
		}
		m.Email, m.Name, m.member, m.review, m.rows, m.Answer = was.Email, was.Name, is.MemberID, is.ReviewID, is.Rows, is.Via == "alias"
		m.attendee.Email, m.attendee.Name, m.attendee.FirstSeenAt, m.attendee.CreatedAt = was.Email, was.Name, was.FirstSeenAt, was.CreatedAt
		all = append(all, m)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, m := range all {
		if m.member, err = q.memberSince(ctx, m.member, m.At); errors.Is(err, ErrNotFound) {
			continue
		} else if err != nil {
			return nil, err
		}
		// One address can be merged twice; the newest entry stands for both.
		if !slices.ContainsFunc(out, func(o PersonMerge) bool { return o.Email == m.Email && o.member == m.member }) {
			out = append(out, m)
		}
	}
	return out, nil
}

// PersonMerges lists the guests merged into a member, newest first, and whether each can be undone.
func (q *Queries) PersonMerges(ctx context.Context, personID string) ([]PersonMerge, error) {
	out, err := q.merges(ctx, `json_extract(a.after_json,'$.memberId') IN (WITH RECURSIVE ids(id) AS (SELECT ? UNION SELECT m.old_id FROM merged_members m JOIN ids ON m.person_id=ids.id) SELECT id FROM ids)`, personID)
	if err != nil {
		return nil, err
	}
	out = slices.DeleteFunc(out, func(m PersonMerge) bool { return m.member != personID })
	for i := range out {
		if _, err := q.mergeRows(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// mergeRows finds the member's event rows with the merged address, and sets Events and Blocked.
func (q *Queries) mergeRows(ctx context.Context, m *PersonMerge) ([]*guestRow, error) {
	rows, err := q.guestRows(ctx, `member_id = ?1 AND (email = ?2 OR id IN (SELECT guest_row_id FROM event_guest_addresses WHERE email = ?2 AND former = 0))`, m.member, m.Email)
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(g *guestRow) bool { return g.byEmail(m.Email) == nil })
	m.Events, m.Blocked = len(rows), ""
	var listed, alias, record bool
	if err := q.q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM members_mirror WHERE person_id = ?1), EXISTS (SELECT 1 FROM member_emails WHERE person_id = ?1 AND email = ?2),
		EXISTS (SELECT 1 FROM member_email WHERE person_id = ?1 AND email = ?2 AND via = 'email')`, m.member, m.Email).Scan(&listed, &alias, &record); err != nil {
		return nil, err
	}
	switch {
	case !listed:
		m.Blocked = MergeMemberAway
	case record:
		m.Blocked = MergeOnRecord
	case len(rows) == 0 && !alias:
		m.Blocked = MergeMovedOn
	}
	return rows, nil
}

// MergeUndone says where the visits went: back to an attendee, or to the member who has the
// address by now. Neither is set when no event was left to give back.
type MergeUndone struct {
	From, AttendeeID, MemberID string
	Events                     int
}

// UndoMerge takes a guest out of a member again (docs/integrations.md, "What an Undo merge
// needs"). It splits the rows as they are now, so check-ins and events that arrived since go with
// the address. The pair is "not them" from then on.
func (q *Queries) UndoMerge(ctx context.Context, id string, who AuditEntry) (MergeUndone, error) {
	var res MergeUndone
	found, err := q.merges(ctx, `a.id = ?`, id)
	if err != nil {
		return res, err
	}
	if len(found) == 0 {
		var done bool
		if err := q.q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM audit_log WHERE entity_type = 'attendee' AND action = 'attendee.unmerged' AND json_extract(before_json,'$.mergeId') = ?)`, id).Scan(&done); err != nil {
			return res, err
		}
		if done {
			return res, ErrDecided
		}
		return res, ErrNotFound
	}
	m := found[0]
	res.From = m.member
	rows, err := q.mergeRows(ctx, &m)
	if err != nil {
		return res, err
	}
	if m.Blocked != "" {
		return res, ErrMergeBlocked
	}
	if err := q.releaseAddress(ctx, &m); err != nil {
		return res, err
	}
	members, err := q.MemberMatches(ctx)
	if err != nil {
		return res, err
	}
	owner, owned := members[Fold(m.Email)]
	events := []string{}
	if owned {
		var moves moveLog
		for _, g := range rows {
			moved, err := q.giveToMember(ctx, g, []string{m.Email}, owner)
			if err != nil {
				return res, err
			}
			moves.add(m.member, owner.PersonID, []string{m.Email}, moved)
			events = append(events, g.EventID)
		}
		if err := q.auditMoves(ctx, who, moves, "merge_undone"); err != nil {
			return res, err
		}
		res.MemberID = owner.PersonID
	} else {
		a, err := q.returnAttendee(ctx, m.attendee)
		if err != nil {
			return res, err
		}
		for _, g := range rows {
			if err := q.giveToAttendee(ctx, g, &m, a, members); err != nil {
				return res, err
			}
			events = append(events, g.EventID)
		}
		res.AttendeeID = a.ID
	}
	res.Events = len(events)
	if err := q.Exec(ctx, `UPDATE luma_guests SET member_id = ? WHERE lower(trim(email)) = ? AND member_id = ?`, nz(res.MemberID), m.Email, m.member); err != nil {
		return res, err
	}
	if err := q.rejectPair(ctx, &m, res.AttendeeID, who); err != nil {
		return res, err
	}
	// Ids only: the log keeps this entry when Delete erases one of them.
	if err := q.auditAs(ctx, who, "attendee.unmerged", "attendee", m.attendee.ID,
		map[string]any{"memberId": m.member, "mergeId": m.ID}, map[string]any{"attendeeId": nz(res.AttendeeID), "memberId": nz(res.MemberID), "eventIds": events}); err != nil {
		return res, err
	}
	if res.AttendeeID == "" {
		return res, nil
	}
	if err := q.dropUnseenAttendees(ctx, []string{res.AttendeeID}); err != nil {
		return res, err
	}
	if _, err := q.Attendee(ctx, res.AttendeeID); errors.Is(err, ErrNotFound) {
		res.AttendeeID = ""
	} else if err != nil {
		return res, err
	}
	return res, nil
}

// releaseAddress takes the confirmed address from the member, or gives it back to whoever had it
// before the answer.
func (q *Queries) releaseAddress(ctx context.Context, m *PersonMerge) error {
	n, err := q.execCount(ctx, `DELETE FROM member_emails WHERE email = ? AND person_id = ?`, m.Email, m.member)
	if err != nil || n == 0 || m.review == nil {
		return err
	}
	var raw sql.NullString
	err = q.q.QueryRowContext(ctx, `SELECT before_json FROM audit_log WHERE entity_type = 'match_review' AND entity_id = ? AND action = 'match_review.confirmed' ORDER BY created_at DESC, rowid DESC LIMIT 1`, *m.review).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !raw.Valid {
		return nil
	}
	if err != nil {
		return err
	}
	var old struct {
		MemberID    string
		ConfirmedBy *string
		ConfirmedAt int64
	}
	if err := json.Unmarshal([]byte(raw.String), &old); err != nil || old.MemberID == "" || old.MemberID == m.member {
		return err
	}
	return q.Exec(ctx, `INSERT INTO member_emails(email, person_id, confirmed_by, confirmed_at) VALUES(?,?,(SELECT id FROM users WHERE id = ?),?) ON CONFLICT DO NOTHING`, m.Email, old.MemberID, old.ConfirmedBy, old.ConfirmedAt)
}

// returnAttendee brings the attendee back under the same id, or finds the one who has the email
// by now.
func (q *Queries) returnAttendee(ctx context.Context, was attendee) (attendee, error) {
	var a attendee
	err := a.scan(q.q.QueryRowContext(ctx, `SELECT `+attendeeCols+` FROM attendees WHERE email = ?`, was.Email))
	if !errors.Is(err, sql.ErrNoRows) {
		return a, err
	}
	return was, q.Exec(ctx, `INSERT INTO attendees(`+attendeeCols+`) VALUES(?,?,?,?,?)`, was.ID, was.Email, was.Name, was.FirstSeenAt, was.CreatedAt)
}

// giveToAttendee takes the merged address out of a member's row.
func (q *Queries) giveToAttendee(ctx context.Context, g *guestRow, m *PersonMerge, a attendee, members map[string]MemberMatch) error {
	if len(g.all()) == 1 {
		g.MemberID, g.AttendeeID, g.Match = nil, &a.ID, "none"
		return q.saveGuestRow(ctx, g)
	}
	back := &guestRow{ID: auth.UUID(), EventID: g.EventID, registration: *g.byEmail(m.Email), AttendeeID: &a.ID, Match: "none", BatchID: g.BatchID, Source: g.Source, CreatedAt: g.CreatedAt}
	if i := slices.IndexFunc(m.rows, func(r mergedRow) bool { return r.EventID == g.EventID }); i >= 0 {
		// What the visit had of its own: where it came from, and older addresses that say whose a
		// survey answer is.
		was := m.rows[i].Was
		back.Source, back.CreatedAt = was.Source, was.CreatedAt
		back.former = slices.DeleteFunc(was.FormerEmails, func(e string) bool { return !slices.Contains(g.former, e) })
		g.former = slices.DeleteFunc(g.former, func(e string) bool { return slices.Contains(back.former, e) })
		if was.BatchID != nil {
			if err := q.q.QueryRowContext(ctx, `SELECT (SELECT id FROM import_batches WHERE id = ?)`, *was.BatchID).Scan(&back.BatchID); err != nil {
				return err
			}
		}
	}
	g.take(m.Email)
	// The row may have been there only because of the address that leaves.
	if o, ok := members[Fold(g.Email)]; ok && o.PersonID == m.member {
		g.Match = o.Via
	}
	if err := q.saveGuestRow(ctx, g); err != nil {
		return err
	}
	return q.insertGuestRow(ctx, back)
}

// rejectPair records "not them", so that neither a sync nor an import asks about the pair again.
func (q *Queries) rejectPair(ctx context.Context, m *PersonMerge, attendeeID string, who AuditEntry) error {
	return q.Exec(ctx, `INSERT INTO match_reviews(id, attendee_id, email, guest_name, candidate_person_id, status, decided_by, decided_at, created_at) VALUES(?,?,?,?,?,'rejected',?,?,?)
		ON CONFLICT(email, candidate_person_id) DO UPDATE SET status = 'rejected', attendee_id = excluded.attendee_id, decided_by = excluded.decided_by, decided_at = excluded.decided_at`,
		auth.UUID(), nz(attendeeID), m.Email, deref(m.Name), m.member, who.ActorUserID, int64(who.CreatedAt), int64(who.CreatedAt))
}
