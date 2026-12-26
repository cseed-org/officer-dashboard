package store

import (
	"context"
	"database/sql"
	"errors"
)

// mergeStayNames say in words what a row of a section of MergeLocal is, and at which event.
var mergeStayNames = map[string]string{
	"confirmed": `SELECT ?1, NULL`,
	"builders":  `SELECT name, NULL FROM buildspace_launchpad_people WHERE id=?1`,
	"links":     `SELECT name, NULL FROM users WHERE id=?1`,
	"reviews":   `SELECT coalesce(nullif(guest_name,''),email), NULL FROM match_reviews WHERE id=?1`,
	// A visit is a row, or a row and the address in it.
	"guests": `SELECT CASE instr(?1,'/') WHEN 0 THEN coalesce(nullif(g.name,''),g.email) ELSE substr(?1,instr(?1,'/')+1) END, e.name FROM event_guests g JOIN events e ON e.id=g.event_id
	 WHERE g.id=CASE instr(?1,'/') WHEN 0 THEN ?1 ELSE substr(?1,1,instr(?1,'/')-1) END`,
	"dismissals": `SELECT coalesce((SELECT name FROM users WHERE id=d.a_id),(SELECT group_concat(first_name||' '||last_name,', ') FROM members_mirror WHERE person_id IN (d.a_id,d.b_id))), NULL FROM duplicate_dismissals d WHERE d.id=?1`,
}

// MergeStayName is what the row that an undo leaves is called, and its event; both are "" when it is
// gone or has no name. It can be an address.
func (q *Queries) MergeStayName(ctx context.Context, section, key string) (name, event string, err error) {
	query, ok := mergeStayNames[section]
	if !ok {
		return "", "", nil
	}
	var n, e *string
	err = q.q.QueryRowContext(ctx, query, key).Scan(&n, &e)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return deref(n), deref(e), err
}

// MergeReturn is what two members have after an undo: of the extra one, all there is, since they
// weren't listed before it.
type MergeReturn struct {
	Forms, Events, EventsJoined, Builders, OfficerLinks, Questions int
	// GuestVisits are all visits of guests, of whom an undo may bring some back.
	GuestVisits int
	// Addresses are confirmed for the extra member.
	Addresses []string
	// The marks of the two, empty without one.
	KeptMark, ExtraMark MemberFlag
}

// GuestVisits counts the visits of people who are no members.
func (q *Queries) GuestVisits(ctx context.Context) (n int, err error) {
	err = q.q.QueryRowContext(ctx, `SELECT count(*) FROM event_guests WHERE attendee_id IS NOT NULL`).Scan(&n)
	return n, err
}

// MergeReturned reads that inside the trial of an undo.
func (q *Queries) MergeReturned(ctx context.Context, keptID, extraID string) (out MergeReturn, err error) {
	if err := q.q.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM members_submissions_mirror WHERE person_id=?1),
	 (SELECT count(*) FROM event_guests WHERE member_id=?1),
	 (SELECT count(*) FROM event_guests g WHERE member_id=?1 AND EXISTS (SELECT 1 FROM event_guests k WHERE k.event_id=g.event_id AND k.member_id=?2)),
	 (SELECT count(*) FROM buildspace_launchpad_people WHERE member_id=?1),
	 (SELECT count(*) FROM officer_links WHERE person_id=?1),
	 (SELECT count(*) FROM match_reviews WHERE candidate_person_id=?1)`, extraID, keptID).
		Scan(&out.Forms, &out.Events, &out.EventsJoined, &out.Builders, &out.OfficerLinks, &out.Questions); err != nil {
		return out, err
	}
	if out.GuestVisits, err = q.GuestVisits(ctx); err != nil {
		return out, err
	}
	if out.Addresses, err = q.texts(ctx, `SELECT email FROM member_emails WHERE person_id=? ORDER BY email`, extraID); err != nil {
		return out, err
	}
	flags, err := q.MemberFlags(ctx)
	out.KeptMark, out.ExtraMark = flags[keptID], flags[extraID]
	return out, err
}
