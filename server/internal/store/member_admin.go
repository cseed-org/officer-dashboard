package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"

	"officerdashboard/internal/cloudflare"
)

// Member admin (migration 0059): removed members and the potential alum mark. The rules live
// in internal/api/member_admin.go; these are only the reads and writes.

// Member states. Removing is written before D1 is called and becomes Removed once D1 confirms.
const (
	MemberRemoving = "removing"
	MemberRemoved  = "removed"
)

// MemberStatus is a member_status row: a member removed in the last 30 days.
type MemberStatus struct {
	PersonID  string
	State     string
	RemovedAt int64
	RemovedBy *string
	UndoUntil int64
	// Snapshot is the member's D1 row and submissions, as JSON.
	Snapshot string
	// Undo is what else the removal changed, as JSON; nil until it is confirmed.
	Undo *string
}

const memberStatusCols = `person_id,state,removed_at,removed_by,undo_until,snapshot_json,undo_json`

func scanMemberStatus(s interface{ Scan(...any) error }) (MemberStatus, error) {
	var m MemberStatus
	err := s.Scan(&m.PersonID, &m.State, &m.RemovedAt, &m.RemovedBy, &m.UndoUntil, &m.Snapshot, &m.Undo)
	return m, err
}

// SaveMemberStatus adds or replaces a member's removal.
func (q *Queries) SaveMemberStatus(ctx context.Context, m MemberStatus) error {
	return q.Exec(ctx, `INSERT INTO member_status(`+memberStatusCols+`) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(person_id) DO UPDATE SET state=excluded.state,removed_at=excluded.removed_at,removed_by=excluded.removed_by,undo_until=excluded.undo_until,snapshot_json=excluded.snapshot_json,undo_json=excluded.undo_json`,
		m.PersonID, m.State, m.RemovedAt, m.RemovedBy, m.UndoUntil, m.Snapshot, m.Undo)
}

// MemberStatus returns ErrNotFound for a member who isn't removed.
func (q *Queries) MemberStatus(ctx context.Context, personID string) (MemberStatus, error) {
	m, err := scanMemberStatus(q.q.QueryRowContext(ctx, `SELECT `+memberStatusCols+` FROM member_status WHERE person_id=?`, personID))
	return m, notFound(err)
}

// RemovedMembers lists every removal still kept, newest first.
func (q *Queries) RemovedMembers(ctx context.Context) ([]MemberStatus, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT `+memberStatusCols+` FROM member_status ORDER BY removed_at DESC,person_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MemberStatus{}
	for rows.Next() {
		m, err := scanMemberStatus(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteMemberStatus forgets a removal (undone, refused by D1, or the member was deleted).
func (q *Queries) DeleteMemberStatus(ctx context.Context, personID string) error {
	return q.Exec(ctx, `DELETE FROM member_status WHERE person_id=?`, personID)
}

// PurgeExpiredMemberStatus erases the private snapshots whose 30 days are over.
func (q *Queries) PurgeExpiredMemberStatus(ctx context.Context, now int64) (int, error) {
	return q.execCount(ctx, `DELETE FROM member_status WHERE undo_until<=?`, now)
}

func (q *Queries) execCount(ctx context.Context, query string, args ...any) (int, error) {
	res, err := q.q.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// DeleteMember drops a member (and, by cascade, their submissions) from the local mirror.
func (q *Queries) DeleteMember(ctx context.Context, personID string) error {
	return q.Exec(ctx, `DELETE FROM members_mirror WHERE person_id=?`, personID)
}

// MemberFlag is a member_flags row.
type MemberFlag struct {
	PersonID        string
	PotentialAlumAt *int64
	PotentialAlumBy *string
	Note            *string
}

// SaveMemberFlag adds or replaces a member's flags.
func (q *Queries) SaveMemberFlag(ctx context.Context, f MemberFlag) error {
	return q.Exec(ctx, `INSERT INTO member_flags(person_id,potential_alum_at,potential_alum_by,note) VALUES(?,?,?,?)
 ON CONFLICT(person_id) DO UPDATE SET potential_alum_at=excluded.potential_alum_at,potential_alum_by=excluded.potential_alum_by,note=excluded.note`,
		f.PersonID, f.PotentialAlumAt, f.PotentialAlumBy, f.Note)
}

// MemberFlags maps every flagged member's id to their flags.
func (q *Queries) MemberFlags(ctx context.Context) (map[string]MemberFlag, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT person_id,potential_alum_at,potential_alum_by,note FROM member_flags`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]MemberFlag{}
	for rows.Next() {
		var f MemberFlag
		if err := rows.Scan(&f.PersonID, &f.PotentialAlumAt, &f.PotentialAlumBy, &f.Note); err != nil {
			return nil, err
		}
		out[f.PersonID] = f
	}
	return out, rows.Err()
}

// DeleteMemberFlag clears a member's flags.
func (q *Queries) DeleteMemberFlag(ctx context.Context, personID string) error {
	return q.Exec(ctx, `DELETE FROM member_flags WHERE person_id=?`, personID)
}

// AnonymizeMemberEventGuests replaces a deleted member's name and emails at every event with a
// random address, and returns how many event_guests rows it changed. The rows, their status and
// check-in stay, so event totals don't move. One address is used per person per event, in the
// attendance, survey and Luma guest rows alike, so "survey answers from people who came" still
// matches; it differs between events, so the rows can't be joined back into one person.
func (q *Queries) AnonymizeMemberEventGuests(ctx context.Context, emails []string) (int, error) {
	total := 0
	for _, email := range emails {
		email = strings.ToLower(strings.TrimSpace(email))
		if email == "" {
			continue
		}
		rows, err := q.q.QueryContext(ctx, `SELECT event_id FROM event_guests WHERE email=?1
 UNION SELECT event_id FROM reflections WHERE email=?1 UNION SELECT event_id FROM luma_guests WHERE lower(email)=?1`, email)
		if err != nil {
			return 0, err
		}
		events := []string{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return 0, err
			}
			events = append(events, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, err
		}
		for _, event := range events {
			raw := make([]byte, 12)
			if _, err := rand.Read(raw); err != nil {
				return 0, err
			}
			anonymous := "removed-" + hex.EncodeToString(raw) + "@removed.invalid"
			n, err := q.execCount(ctx, `UPDATE event_guests SET email=?,name=NULL,luma_guest_id=NULL WHERE event_id=? AND email=?`, anonymous, event, email)
			if err != nil {
				return 0, err
			}
			total += n
			if err := q.Exec(ctx, `UPDATE reflections SET email=? WHERE event_id=? AND email=?`, anonymous, event, email); err != nil {
				return 0, err
			}
			if err := q.Exec(ctx, `UPDATE luma_guests SET email=?,name=NULL,member_id=NULL WHERE event_id=? AND lower(email)=?`, anonymous, event, email); err != nil {
				return 0, err
			}
		}
	}
	return total, nil
}

// ScrubMemberAudit blanks the record snapshots in a deleted member's audit entries, leaving who
// did what to which id and when. The schema allows it only once a 'member.deleted' entry for
// that member is in the log (migration 0059); every other audit update still fails.
func (q *Queries) ScrubMemberAudit(ctx context.Context, personID string) (int, error) {
	return q.execCount(ctx, `UPDATE audit_log SET before_json=NULL,after_json=NULL
 WHERE entity_type='member' AND entity_id=? AND action<>'member.deleted' AND (before_json IS NOT NULL OR after_json IS NOT NULL)`, personID)
}

// SaveMemberSubmission puts a submission back in the local mirror.
func (q *Queries) SaveMemberSubmission(ctx context.Context, s cloudflare.Submission) error {
	return q.Exec(ctx, `INSERT INTO members_submissions_mirror(submission_id,person_id,payload_json,received_at) VALUES(?,?,?,?) ON CONFLICT(submission_id) DO NOTHING`, s.ID, s.PersonID, s.Payload, s.ReceivedAt)
}

// MemberSubmissions lists a member's submissions in the local mirror.
func (q *Queries) MemberSubmissions(ctx context.Context, personID string) ([]cloudflare.Submission, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT submission_id,person_id,payload_json,received_at FROM members_submissions_mirror WHERE person_id=? ORDER BY submission_id`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cloudflare.Submission{}
	for rows.Next() {
		var s cloudflare.Submission
		if err := rows.Scan(&s.ID, &s.PersonID, &s.Payload, &s.ReceivedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// OtherMemberEmails is the set of folded emails on every mirrored member but one, so removing a
// duplicate record never touches what still belongs to the person's other record.
func (q *Queries) OtherMemberEmails(ctx context.Context, personID string) (map[string]bool, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT coalesce(uw_email,''),coalesce(json_extract(record_json,'$.cs_email'),''),coalesce(json_extract(record_json,'$.personal_email'),'') FROM members_mirror WHERE person_id<>?`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var emails [3]string
		if err := rows.Scan(&emails[0], &emails[1], &emails[2]); err != nil {
			return nil, err
		}
		for _, e := range emails {
			if e = Fold(strings.TrimSpace(e)); e != "" {
				out[e] = true
			}
		}
	}
	return out, rows.Err()
}
