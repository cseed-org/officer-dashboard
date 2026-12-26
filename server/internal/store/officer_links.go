package store

import (
	"context"
	"database/sql"
	"errors"

	"officerdashboard/internal/cloudflare"
)

// Links between an officer account and a member record that an officer made by hand (migration
// 0067). They are the last source of the rule in officer_match.go, and nothing else reads them:
// never what an account may do, what Remove turns off or whose an address is.

// Why a link is paused. A paused link comes back only when an officer links again, or with the Undo
// of the removal that paused it.
const (
	LinkEmails          = "emails"
	LinkRemoved         = "removed"
	LinkRegisteredAgain = "registered_again"
	LinkReturned        = "returned"
)

// OfficerLink is one account's link.
type OfficerLink struct {
	UserID, MemberID, JoinDate string
	By                         *string
	At                         int64
	Paused                     *string
	PausedAt                   *int64
	Revision                   string
}

// LinkClaim is what a link says in the rule: Active links make the officer that member. The other
// ones are paused for the account's addresses, and only keep it from being anybody else.
type LinkClaim struct {
	MemberID string
	Active   bool
}

const newRevision = `lower(hex(randomblob(16)))`

// OfficerLink is the link of an account, paused or not; nil when it has none.
func (q *Queries) OfficerLink(ctx context.Context, userID string) (*OfficerLink, error) {
	links, err := q.officerLinks(ctx, ` WHERE user_id=?`, userID)
	if err != nil || len(links) == 0 {
		return nil, err
	}
	return &links[0], nil
}

func (q *Queries) officerLinks(ctx context.Context, where string, args ...any) (out []OfficerLink, err error) {
	err = iter(q.q.QueryContext(ctx, `SELECT user_id,person_id,join_date,linked_by,linked_at,paused,paused_at,revision FROM officer_links`+where, args...)).each(func(rows *sql.Rows) error {
		var l OfficerLink
		err := rows.Scan(&l.UserID, &l.MemberID, &l.JoinDate, &l.By, &l.At, &l.Paused, &l.PausedAt, &l.Revision)
		out = append(out, l)
		return err
	})
	return out, err
}

// LinkClaims are the links that count in the rule, by account.
func (q *Queries) LinkClaims(ctx context.Context) (map[string]LinkClaim, error) {
	out := map[string]LinkClaim{}
	err := iter(q.query(ctx, `SELECT user_id,person_id,active FROM officer_link_claim`)).each(func(rows *sql.Rows) error {
		var user string
		var l LinkClaim
		err := rows.Scan(&user, &l.MemberID, &l.Active)
		out[user] = l
		return err
	})
	return out, err
}

// SaveOfficerLink links an account to a member of the directory, in place of a link it had.
func (q *Queries) SaveOfficerLink(ctx context.Context, userID, memberID string, by *string, now int64) (revision string, err error) {
	err = q.q.QueryRowContext(ctx, `INSERT INTO officer_links(user_id,person_id,join_date,linked_by,linked_at,revision)
 SELECT ?,person_id,join_date,?,?,`+newRevision+` FROM members_mirror WHERE person_id=?
 ON CONFLICT(user_id) DO UPDATE SET person_id=excluded.person_id,join_date=excluded.join_date,linked_by=excluded.linked_by,linked_at=excluded.linked_at,paused=NULL,paused_at=NULL,revision=excluded.revision
 RETURNING revision`, userID, by, now, memberID).Scan(&revision)
	return revision, notFound(err)
}

// DeleteOfficerLink unlinks an account, if its link is still the one with this revision.
func (q *Queries) DeleteOfficerLink(ctx context.Context, userID, revision string) error {
	n, err := q.execCount(ctx, `DELETE FROM officer_links WHERE user_id=? AND revision=?`, userID, revision)
	if err == nil && n == 0 {
		return ErrOutdated
	}
	return err
}

// ResumeOfficerLinks brings back the links that a member's removal paused, once its Undo put the
// same registration back. newer: a newer registration stayed instead, so every link to the old one is
// paused for that, also one that was paused for the emails: it has no say over them any more.
// settleOfficerLinks then looks at them before this transaction commits, and pauses those whose
// account has another member's address by now.
func (q *Queries) ResumeOfficerLinks(ctx context.Context, memberID string, newer bool) error {
	if newer {
		return q.Exec(ctx, `UPDATE officer_links SET paused=?,paused_at=CAST(unixepoch('subsec')*1000 AS INTEGER),revision=`+newRevision+` WHERE person_id=? AND paused<>?`, LinkRegisteredAgain, memberID, LinkRegisteredAgain)
	}
	return q.Exec(ctx, `UPDATE officer_links SET paused=NULL,paused_at=NULL,revision=`+newRevision+`
 WHERE person_id=? AND paused='removed' AND join_date=(SELECT join_date FROM members_mirror m WHERE m.person_id=officer_links.person_id)`, memberID)
}

// ForgetOfficerLinks erases the links to a member who is deleted, or whose removal expired.
func (q *Queries) ForgetOfficerLinks(ctx context.Context, memberID string) error {
	return q.Exec(ctx, `DELETE FROM officer_links WHERE person_id=?`, memberID)
}

// settleOfficerLinks pauses the links that what this transaction changed has put in doubt. It runs
// before every commit, so a link can't be missed by a new way to change an address, and it is
// written down: the link stays paused when the reason goes away.
func (q *Queries) settleOfficerLinks(ctx context.Context) error {
	var due bool
	if err := q.q.QueryRowContext(ctx, `SELECT coalesce((SELECT due FROM officer_links_check WHERE id=1),1)`).Scan(&due); err != nil || !due {
		return err
	}
	// The addresses are looked up only for links that count, or that an Undo could bring back.
	if err := q.Exec(ctx, `WITH now AS (
  SELECT l.user_id, CASE
   WHEN l.paused='registered_again' OR m.join_date<>l.join_date THEN 'registered_again'
   WHEN l.paused IN ('emails','returned') THEN l.paused
   WHEN l.user_id IN (SELECT a.user_id FROM officer_address_member a JOIN officer_links o ON o.user_id=a.user_id WHERE a.person_id IS NOT o.person_id) THEN 'emails'
   WHEN m.person_id IS NULL THEN 'removed'
   WHEN l.paused='removed' THEN 'returned'
  END AS paused
  FROM officer_links l LEFT JOIN members_mirror m ON m.person_id=l.person_id)
 UPDATE officer_links SET paused=now.paused, paused_at=CAST(unixepoch('subsec')*1000 AS INTEGER), revision=`+newRevision+`
 FROM now WHERE now.user_id=officer_links.user_id AND now.paused IS NOT officer_links.paused`); err != nil {
		return err
	}
	return q.Exec(ctx, `INSERT INTO officer_links_check(id,due) VALUES(1,0) ON CONFLICT(id) DO UPDATE SET due=0`)
}

// LinkableMember is a member of the directory whom no removal or undo is still about; ErrNotFound
// for anybody else, so that a link can't tell that somebody was removed.
func (q *Queries) LinkableMember(ctx context.Context, id string) (cloudflare.Person, error) {
	p, err := q.Member(ctx, id)
	if err != nil {
		return p, err
	}
	var busy bool
	err = q.q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM member_status WHERE person_id=? AND state<>?)`, id, MemberExpired).Scan(&busy)
	if err == nil && busy {
		err = ErrNotFound
	}
	return p, err
}

// HostedEvents counts the events an account is a host of, as far as a profile lists them.
func (q *Queries) HostedEvents(ctx context.Context, userID string) (int, error) {
	var n int
	err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM event_host_officers h JOIN events e ON e.id=h.event_id
 WHERE h.user_id=? AND e.starts_at IS NOT NULL AND e.status<>'draft'`, userID).Scan(&n)
	return n, err
}

// AddressMember is what an account's addresses alone say, without its link.
func (q *Queries) AddressMember(ctx context.Context, userID string) (OfficerMatch, error) {
	var id *string
	err := q.q.QueryRowContext(ctx, `SELECT person_id FROM officer_address_member WHERE user_id=?`, userID).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return OfficerMatch{}, nil
	case err != nil:
		return OfficerMatch{}, err
	case id == nil:
		return OfficerMatch{Conflict: true}, nil
	}
	return OfficerMatch{MemberID: *id}, nil
}

// LinkChanges counts what happened to an account's link so far, also after it was ended.
func (q *Queries) LinkChanges(ctx context.Context, userID string) (int64, error) {
	var n int64
	err := q.q.QueryRowContext(ctx, `SELECT coalesce((SELECT changes FROM officer_link_changes WHERE user_id=?),0)`, userID).Scan(&n)
	return n, err
}
