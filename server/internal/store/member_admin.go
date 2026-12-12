package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"officerdashboard/internal/cloudflare"
)

// Member admin (migration 0059): removed members and the potential alum mark. The rules live
// in internal/api/member_admin.go; these are only the reads and writes.

// Member states. Removing is written before D1 is called and becomes Removed once D1 confirms.
// Expired is a removal past its 30 days: the private copy is erased, and what is left only keeps
// Delete possible.
const (
	MemberRemoving = "removing"
	MemberRemoved  = "removed"
	MemberExpired  = "expired"
)

// MemberStatus is a member_status row: a removed member.
type MemberStatus struct {
	PersonID  string
	State     string
	RemovedAt int64
	RemovedBy *string
	UndoUntil int64
	// Snapshot is the member's D1 row and submissions, as JSON; "{}" once expired.
	Snapshot string
	// Undo is what else the removal changed, as JSON; nil until it is confirmed.
	Undo *string
	// RegisteredAgain is the join date of a different record D1 has under this ID since.
	RegisteredAgain *string
}

const memberStatusCols = `person_id,state,removed_at,removed_by,undo_until,snapshot_json,undo_json,registered_again`

func scanMemberStatus(s interface{ Scan(...any) error }) (MemberStatus, error) {
	var m MemberStatus
	err := s.Scan(&m.PersonID, &m.State, &m.RemovedAt, &m.RemovedBy, &m.UndoUntil, &m.Snapshot, &m.Undo, &m.RegisteredAgain)
	return m, err
}

// SaveMemberStatus adds or replaces a member's removal.
func (q *Queries) SaveMemberStatus(ctx context.Context, m MemberStatus) error {
	return q.Exec(ctx, `INSERT INTO member_status(`+memberStatusCols+`) VALUES(?,?,?,?,?,?,?,?)
 ON CONFLICT(person_id) DO UPDATE SET state=excluded.state,removed_at=excluded.removed_at,removed_by=excluded.removed_by,undo_until=excluded.undo_until,snapshot_json=excluded.snapshot_json,undo_json=excluded.undo_json,registered_again=excluded.registered_again`,
		m.PersonID, m.State, m.RemovedAt, m.RemovedBy, m.UndoUntil, m.Snapshot, m.Undo, m.RegisteredAgain)
}

// SetMemberRegisteredAgain records (or, with nil, clears) that D1 has a different record under a
// removed member's ID.
func (q *Queries) SetMemberRegisteredAgain(ctx context.Context, personID string, joined *string) error {
	return q.Exec(ctx, `UPDATE member_status SET registered_again=? WHERE person_id=? AND registered_again IS NOT ?`, joined, personID, joined)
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

// ExpireRemovedMembers ends Undo for the removals whose 30 days are over and erases their private
// copies. What stays is the ID, who removed them and when, which accounts went off, and which
// attendance rows are theirs (by row, not by email), so Delete can still erase those. A potential
// alum mark keeps the name. A removal D1 never confirmed is left alone: its copy may be the only one.
func (q *Queries) ExpireRemovedMembers(ctx context.Context, now int64) (int, error) {
	all, err := q.RemovedMembers(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range all {
		if m.State != MemberRemoved || m.UndoUntil > now {
			continue
		}
		var rec cloudflare.MemberRecord
		if err := json.Unmarshal([]byte(m.Snapshot), &rec); err != nil {
			return n, err
		}
		p, err := rec.Member()
		if err != nil {
			return n, err
		}
		rows, err := q.AttendanceRows(ctx, p.Emails())
		if err != nil {
			return n, err
		}
		// An earlier removal of the same ID may have left some too.
		var undo struct {
			Attendance []AttendanceRow `json:"attendance"`
		}
		if m.Undo != nil {
			if err := json.Unmarshal([]byte(*m.Undo), &undo); err != nil {
				return n, err
			}
		}
		raw, err := json.Marshal(append(undo.Attendance, rows...))
		if err != nil {
			return n, err
		}
		if err := q.Exec(ctx, `UPDATE member_flags SET name=? WHERE person_id=?`, strings.TrimSpace(p.FirstName+" "+p.LastName), m.PersonID); err != nil {
			return n, err
		}
		if err := q.Exec(ctx, `UPDATE member_status SET state=?,snapshot_json='{}',undo_json=json_set(coalesce(undo_json,'{}'),'$.attendance',json(?)),registered_again=NULL WHERE person_id=?`, MemberExpired, string(raw), m.PersonID); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// RemovalSettles is how long a removal D1 hasn't confirmed may still be running there. Only after
// it does "D1 still has them" mean the delete never ran, and is an unfinished removal worth a
// reminder.
const RemovalSettles = 15 * time.Minute

// UnfinishedRemovals counts the removals D1 hasn't confirmed and won't by itself.
func (q *Queries) UnfinishedRemovals(ctx context.Context, now int64) (int, error) {
	var n int
	err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM member_status WHERE state=? AND removed_at<=?`, MemberRemoving, now-RemovalSettles.Milliseconds()).Scan(&n)
	return n, err
}

// AttendanceRow points at a row that holds an attendee's email.
type AttendanceRow struct {
	Table string `json:"table"`
	ID    string `json:"id"`
}

// attendanceRows is every row that holds an attendee's email, with an ID that outlives the email.
const attendanceRows = `SELECT 'event_guests' AS tbl,id,lower(email) AS email FROM event_guests
 UNION ALL SELECT 'reflections',id,lower(email) FROM reflections
 UNION ALL SELECT 'luma_guests',event_id||'/'||guest_id,lower(email) FROM luma_guests`

// AttendanceRows lists the attendance, survey and Luma guest rows with any of these emails.
func (q *Queries) AttendanceRows(ctx context.Context, emails []string) ([]AttendanceRow, error) {
	out := []AttendanceRow{}
	for _, email := range emails {
		rows, err := q.q.QueryContext(ctx, `SELECT tbl,id FROM (`+attendanceRows+`) WHERE email=? ORDER BY tbl,id`, strings.ToLower(strings.TrimSpace(email)))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var r AttendanceRow
			if err := rows.Scan(&r.Table, &r.ID); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AttendanceEmails reads the emails on those rows as they are now.
func (q *Queries) AttendanceEmails(ctx context.Context, refs []AttendanceRow) ([]string, error) {
	out := []string{}
	for _, r := range refs {
		var email *string
		err := q.q.QueryRowContext(ctx, `SELECT email FROM (`+attendanceRows+`) WHERE tbl=? AND id=?`, r.Table, r.ID).Scan(&email)
		if errors.Is(err, sql.ErrNoRows) || err == nil && email == nil {
			continue // the event was deleted since
		}
		if err != nil {
			return nil, err
		}
		out = append(out, *email)
	}
	return out, nil
}

// MemberAuditEmails are the emails a member's own audit entries say they had, so Delete also finds
// what is kept under an email that was changed since. Read them before ScrubMemberAudit.
func (q *Queries) MemberAuditEmails(ctx context.Context, personID string) ([]string, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT DISTINCT t.value FROM audit_log a, json_each(json_array(a.before_json,a.after_json)) j, json_tree(j.value) t
 WHERE a.entity_type='member' AND a.entity_id=? AND j.value IS NOT NULL AND t.key IN ('uw_email','cs_email','personal_email') AND t.type='text' AND t.value<>''`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			return nil, err
		}
		out = append(out, email)
	}
	return out, rows.Err()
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
	// Name is set when a removal expires, so the mark still says who it is about.
	Name *string
}

// SaveMemberFlag adds or replaces a member's flags.
func (q *Queries) SaveMemberFlag(ctx context.Context, f MemberFlag) error {
	return q.Exec(ctx, `INSERT INTO member_flags(person_id,potential_alum_at,potential_alum_by,note,name) VALUES(?,?,?,?,?)
 ON CONFLICT(person_id) DO UPDATE SET potential_alum_at=excluded.potential_alum_at,potential_alum_by=excluded.potential_alum_by,note=excluded.note,name=excluded.name`,
		f.PersonID, f.PotentialAlumAt, f.PotentialAlumBy, f.Note, f.Name)
}

// MemberFlags maps every flagged member's id to their flags.
func (q *Queries) MemberFlags(ctx context.Context) (map[string]MemberFlag, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT person_id,potential_alum_at,potential_alum_by,note,name FROM member_flags`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]MemberFlag{}
	for rows.Next() {
		var f MemberFlag
		if err := rows.Scan(&f.PersonID, &f.PotentialAlumAt, &f.PotentialAlumBy, &f.Note, &f.Name); err != nil {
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
