package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"officerdashboard/internal/analytics"
)

// What People > Analytics reads: whole sets in a few queries, never one per person. The figures
// are worked out in internal/analytics.

// AnalyticsInput reads every event, check-in and current member. Times, the time zone and who to
// leave out are the caller's.
func (q *Queries) AnalyticsInput(ctx context.Context) (analytics.Input, error) {
	var in analytics.Input
	err := iter(q.q.QueryContext(ctx, `SELECT id, name, coalesce(starts_at,''), CASE WHEN coalesce(starts_at,'') <> '' THEN starts_at_ms END, status FROM events`)).each(func(rows *sql.Rows) error {
		var e analytics.Event
		var start *int64
		if err := rows.Scan(&e.ID, &e.Name, &e.StartsAt, &start, &e.Status); err != nil {
			return err
		}
		if start != nil {
			e.Start = time.UnixMilli(*start)
		}
		in.Events = append(in.Events, e)
		return nil
	})
	if err != nil {
		return in, err
	}
	n, visits, err := q.packed(ctx, `SELECT count(*), group_concat(`+pack("event_id")+`||CASE WHEN member_id IS NOT NULL THEN 'm'||`+pack("member_id")+` WHEN attendee_id IS NOT NULL THEN 'a'||`+pack("attendee_id")+` ELSE 'x' END||`+pack("checked_in_at")+`,'')
		FROM event_guests WHERE checked_in_at IS NOT NULL`)
	if err != nil {
		return in, err
	}
	in.Visits = make([]analytics.Visit, n)
	for i := range in.Visits {
		v := &in.Visits[i]
		v.EventID = visits.next()
		switch visits.byte() {
		case 'm':
			v.Person = analytics.PersonID{Member: true, ID: visits.next()}
		case 'a':
			v.Person.ID = visits.next()
		}
		at, err := strconv.ParseInt(visits.next(), 10, 64)
		if visits.err != nil {
			return in, visits.err
		}
		if err != nil {
			return in, fmt.Errorf("check-in time: %w", err)
		}
		v.CheckedIn = time.UnixMilli(at)
	}
	n, members, err := q.packed(ctx, `SELECT count(*), group_concat(`+pack("person_id")+`||`+pack("trim(first_name || ' ' || last_name)")+`||`+pack("join_date")+`,'') FROM members_mirror`)
	if err != nil {
		return in, err
	}
	in.Members = make([]analytics.Member, n)
	for i := range in.Members {
		in.Members[i] = analytics.Member{ID: members.next(), Name: members.next(), JoinDate: members.next()}
	}
	return in, members.err
}

// pack writes a value that isn't NULL so that packed can be read back: its length, a colon and the value.
func pack(value string) string { return `octet_length(` + value + `)||':'||` + value }

// packed is many rows in one text. Read one by one, a list of everybody makes a piece of memory for
// every value of every row; here the values are parts of the one text. When the text ends early or isn't
// what pack writes, err says so and every value after that is empty.
type packed struct {
	text string
	err  error
}

var errPacked = errors.New("a row has a value that can't be read")

// packed runs a query for one row: how many rows were packed, and the text (NULL for none).
func (q *Queries) packed(ctx context.Context, query string, args ...any) (n int, p packed, err error) {
	var text sql.NullString
	err = q.q.QueryRowContext(ctx, query, args...).Scan(&n, &text)
	return n, packed{text: text.String}, err
}

func (p *packed) byte() byte {
	if p.text == "" {
		p.err = errPacked
		return 0
	}
	b := p.text[0]
	p.text = p.text[1:]
	return b
}

func (p *packed) next() string {
	n, at := 0, 0
	for ; at < len(p.text) && p.text[at] != ':'; at++ {
		n = n*10 + int(p.text[at]-'0')
	}
	at++
	if n < 0 || at > len(p.text) || n > len(p.text)-at {
		p.text, p.err = "", errPacked
		return ""
	}
	v := p.text[at : at+n]
	p.text = p.text[at+n:]
	return v
}

func personID(member, attendee *string) analytics.PersonID {
	switch {
	case member != nil:
		return analytics.PersonID{Member: true, ID: *member}
	case attendee != nil:
		return analytics.PersonID{ID: *attendee}
	}
	return analytics.PersonID{} // deleted for good
}

// textMap runs a query for two text columns, by the first, for these keys (a JSON array).
func (q *Queries) textMap(ctx context.Context, query string, keys []string) (map[string]string, error) {
	raw, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	return q.textPairs(ctx, query, string(raw))
}

// textPairs runs a query for two text columns, by the first.
func (q *Queries) textPairs(ctx context.Context, query string, args ...any) (map[string]string, error) {
	out := map[string]string{}
	return out, iter(q.q.QueryContext(ctx, query, args...)).each(func(rows *sql.Rows) error {
		var key, value string
		err := rows.Scan(&key, &value)
		out[key] = value
		return err
	})
}

// textSet runs a query for one text column.
func (q *Queries) textSet(ctx context.Context, query string, args ...any) (map[string]bool, error) {
	texts, err := q.texts(ctx, query, args...)
	out := make(map[string]bool, len(texts))
	for _, s := range texts {
		out[s] = true
	}
	return out, err
}

// AttendeesWithEmail finds the attendees with one of these addresses (lower case).
func (q *Queries) AttendeesWithEmail(ctx context.Context, emails []string) (map[string]string, error) {
	return q.textMap(ctx, `SELECT email, id FROM attendees WHERE email IN (SELECT value FROM json_each(?))`, emails)
}

// MemberAliases maps the addresses an officer confirmed (member_emails) to their member, for
// these addresses.
func (q *Queries) MemberAliases(ctx context.Context, emails []string) (map[string]string, error) {
	return q.textMap(ctx, `SELECT email, person_id FROM member_emails WHERE email IN (SELECT value FROM json_each(?))`, emails)
}

// AttendeeNames are what to call these attendees: their name, or the address they used.
func (q *Queries) AttendeeNames(ctx context.Context, ids []string) (map[string]string, error) {
	return q.textMap(ctx, `SELECT id, coalesce(nullif(trim(name),''), email) FROM attendees WHERE id IN (SELECT value FROM json_each(?))`, ids)
}

// PendingMatches are the attendees who may be a member, until an officer says.
func (q *Queries) PendingMatches(ctx context.Context) (map[string]bool, error) {
	return q.textSet(ctx, `SELECT DISTINCT attendee_id FROM match_reviews WHERE status = 'pending' AND attendee_id IS NOT NULL`)
}

// EventRegistrations counts each event's guests who registered (the guest_rsvp rule: somebody who
// checked in always did), without these people.
func (q *Queries) EventRegistrations(ctx context.Context, leaveOut map[analytics.PersonID]bool) (map[string]int, error) {
	members, attendees := []string{}, []string{}
	for p := range leaveOut {
		if p.Member {
			members = append(members, p.ID)
		} else {
			attendees = append(attendees, p.ID)
		}
	}
	m, err := json.Marshal(members)
	if err != nil {
		return nil, err
	}
	a, err := json.Marshal(attendees)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	return out, iter(q.q.QueryContext(ctx, `SELECT event_id, sum(rsvp) FROM guest_rsvp
		WHERE (member_id IS NULL OR member_id NOT IN (SELECT value FROM json_each(?)))
		AND (attendee_id IS NULL OR attendee_id NOT IN (SELECT value FROM json_each(?))) GROUP BY event_id`, string(m), string(a))).each(func(rows *sql.Rows) error {
		var id string
		var n int
		err := rows.Scan(&id, &n)
		out[id] = n
		return err
	})
}

// EventRegistered lists who registered for an event.
func (q *Queries) EventRegistered(ctx context.Context, eventID string) ([]analytics.PersonID, error) {
	out := []analytics.PersonID{}
	err := iter(q.q.QueryContext(ctx, `SELECT member_id, attendee_id FROM guest_rsvp WHERE event_id = ? AND rsvp`, eventID)).each(func(rows *sql.Rows) error {
		var member, attendee *string
		err := rows.Scan(&member, &attendee)
		out = append(out, personID(member, attendee))
		return err
	})
	return out, err
}

// EventReflected lists the checked-in guests who answered each event's survey, matched as
// EventCounts does: by the address they registered with, or another they used at the event.
func (q *Queries) EventReflected(ctx context.Context, eventIDs []string) (map[string][]analytics.PersonID, error) {
	raw, err := json.Marshal(eventIDs)
	if err != nil {
		return nil, err
	}
	out := map[string][]analytics.PersonID{}
	return out, iter(q.q.QueryContext(ctx, `SELECT g.event_id, g.member_id, g.attendee_id FROM event_guests g WHERE g.checked_in_at IS NOT NULL AND g.id IN (
		SELECT coalesce((SELECT d.id FROM event_guests d WHERE d.event_id = r.event_id AND d.email = r.email),
			(SELECT min(a.guest_row_id) FROM event_guest_addresses a WHERE a.event_id = r.event_id AND a.email = r.email AND a.former = 0),
			(SELECT CASE WHEN count(*) = 1 THEN min(a.guest_row_id) END FROM event_guest_addresses a WHERE a.event_id = r.event_id AND a.email = r.email))
		FROM reflections r WHERE r.event_id IN (SELECT value FROM json_each(?)))`, string(raw))).each(func(rows *sql.Rows) error {
		var event string
		var member, attendee *string
		err := rows.Scan(&event, &member, &attendee)
		out[event] = append(out[event], personID(member, attendee))
		return err
	})
}

// EventsWithReflections are the events with a survey answer.
func (q *Queries) EventsWithReflections(ctx context.Context) (map[string]bool, error) {
	return q.textSet(ctx, `SELECT DISTINCT event_id FROM reflections`)
}

// HostEmail is a host as the Luma API lists them.
type HostEmail struct{ EventID, Email string }

// LumaHosts lists the Luma hosts of these events.
func (q *Queries) LumaHosts(ctx context.Context, eventIDs []string) ([]HostEmail, error) {
	raw, err := json.Marshal(eventIDs)
	if err != nil {
		return nil, err
	}
	out := []HostEmail{}
	err = iter(q.q.QueryContext(ctx, `SELECT event_id, email FROM event_luma_hosts WHERE event_id IN (SELECT value FROM json_each(?)) ORDER BY event_id, host_id`, string(raw))).each(func(rows *sql.Rows) error {
		var h HostEmail
		err := rows.Scan(&h.EventID, &h.Email)
		out = append(out, h)
		return err
	})
	return out, err
}
