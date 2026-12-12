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
// Restored is undone while a delete D1 never answered may still run: the copy stays until a sync
// finds every row in D1. Expired is a removal past its 30 days: the private copy is erased, and
// what is left only keeps Delete possible.
const (
	MemberRemoving = "removing"
	MemberRemoved  = "removed"
	MemberRestored = "restored"
	MemberExpired  = "expired"
)

// What the last sync found when D1 and a removal disagree.
const (
	MismatchBack = "back" // D1 has a removed member again, as they were
	MismatchGone = "gone" // D1 lacks rows of a restored member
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
	// UnansweredAt is when a delete was sent to D1 that it never answered, nil when there is none.
	UnansweredAt *int64
	// Mismatch is MismatchBack, MismatchGone or nil.
	Mismatch *string
}

// Settled means no delete sent for this removal can still run in D1.
func (m MemberStatus) Settled(now int64) bool {
	sent := m.UnansweredAt
	if sent == nil && m.State == MemberRemoving {
		sent = &m.RemovedAt
	}
	return sent == nil || *sent+RemovalSettles.Milliseconds() <= now
}

const memberStatusCols = `person_id,state,removed_at,removed_by,undo_until,snapshot_json,undo_json,registered_again,unanswered_at,mismatch`

func scanMemberStatus(s interface{ Scan(...any) error }) (MemberStatus, error) {
	var m MemberStatus
	err := s.Scan(&m.PersonID, &m.State, &m.RemovedAt, &m.RemovedBy, &m.UndoUntil, &m.Snapshot, &m.Undo, &m.RegisteredAgain, &m.UnansweredAt, &m.Mismatch)
	return m, err
}

// SaveMemberStatus adds or replaces a member's removal.
func (q *Queries) SaveMemberStatus(ctx context.Context, m MemberStatus) error {
	return q.Exec(ctx, `INSERT INTO member_status(`+memberStatusCols+`) VALUES(?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(person_id) DO UPDATE SET state=excluded.state,removed_at=excluded.removed_at,removed_by=excluded.removed_by,undo_until=excluded.undo_until,snapshot_json=excluded.snapshot_json,undo_json=excluded.undo_json,registered_again=excluded.registered_again,unanswered_at=excluded.unanswered_at,mismatch=excluded.mismatch`,
		m.PersonID, m.State, m.RemovedAt, m.RemovedBy, m.UndoUntil, m.Snapshot, m.Undo, m.RegisteredAgain, m.UnansweredAt, m.Mismatch)
}

// SetMemberMismatch records what a sync found, or clears it with nil.
func (q *Queries) SetMemberMismatch(ctx context.Context, personID string, mismatch *string) error {
	return q.Exec(ctx, `UPDATE member_status SET mismatch=? WHERE person_id=? AND mismatch IS NOT ?`, mismatch, personID, mismatch)
}

// UpdateKeptMember puts an edited People row in the saved copy of a member who is in the
// directory, so the copy stays what D1 has. It does so only when the row is the saved person in
// every column the edit didn't change: the copy may be all that is left of another registration.
// Nothing happens for a member without one.
func (q *Queries) UpdateKeptMember(ctx context.Context, personID string, row json.RawMessage, edited []string) error {
	st, err := q.MemberStatus(ctx, personID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil || st.State != MemberRemoving && st.State != MemberRestored {
		return err
	}
	var rec cloudflare.MemberRecord
	if err := json.Unmarshal([]byte(st.Snapshot), &rec); err != nil {
		return err
	}
	if same, err := cloudflare.Holds(row, rec.Person, edited...); err != nil || !same {
		return err
	}
	return q.Exec(ctx, `UPDATE member_status SET snapshot_json=json_set(snapshot_json,'$.person',json(?)) WHERE person_id=?`, string(row), personID)
}

// LostUndo is when the last Undo that D1 never answered was asked for, if that was after since:
// D1 may still make it. One with no outcome at all, after a restart, counts too.
func (q *Queries) LostUndo(ctx context.Context, personID string, since int64) (*int64, error) {
	var at *int64
	err := q.q.QueryRowContext(ctx, `SELECT max(r.created_at) FROM audit_log r WHERE r.entity_type='member' AND r.entity_id=? AND r.action='member.restore_requested' AND r.created_at>?
 AND NOT EXISTS (SELECT 1 FROM audit_log o WHERE o.entity_type='member' AND o.entity_id=r.entity_id AND o.action IN ('member.restored','member.restore_failed')
 AND json_extract(o.after_json,'$.operation')=json_extract(r.after_json,'$.operation'))`, personID, since).Scan(&at)
	return at, err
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
		// An earlier removal of the same ID may have left some too.
		undo, err := m.undone()
		if err != nil {
			return n, err
		}
		emails := p.Emails()
		for _, v := range undo.Versions {
			emails = append(emails, v.Emails()...)
		}
		rows, err := q.AttendanceRows(ctx, emails)
		if err != nil {
			return n, err
		}
		raw, err := json.Marshal(append(undo.Attendance, rows...))
		if err != nil {
			return n, err
		}
		if err := q.Exec(ctx, `UPDATE member_flags SET name=? WHERE person_id=?`, strings.TrimSpace(p.FirstName+" "+p.LastName), m.PersonID); err != nil {
			return n, err
		}
		if err := q.Exec(ctx, `UPDATE member_status SET state=?,snapshot_json='{}',undo_json=json_remove(json_set(coalesce(undo_json,'{}'),'$.attendance',json(?)),'$.versions'),registered_again=NULL,unanswered_at=NULL,mismatch=NULL WHERE person_id=?`, MemberExpired, string(raw), m.PersonID); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// undone is the part of undo_json the store reads: the attendance rows known to be theirs, and the
// names and emails of other versions of the person that the removal took.
type undone struct {
	Attendance []AttendanceRow     `json:"attendance"`
	Versions   []cloudflare.Person `json:"versions"`
}

func (m MemberStatus) undone() (undone, error) {
	var u undone
	if m.Undo == nil {
		return u, nil
	}
	err := json.Unmarshal([]byte(*m.Undo), &u)
	return u, err
}

// RemovalSettles is how long a delete D1 hasn't answered may still be running there. Only after
// it does "D1 still has them" mean the delete never ran, and is an unfinished removal worth a
// reminder.
const RemovalSettles = 15 * time.Minute

// UnfinishedRemovals counts the removals and undos that won't finish by themselves.
func (q *Queries) UnfinishedRemovals(ctx context.Context, now int64) (int, error) {
	all, err := q.RemovedMembers(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range all {
		unfinished := m.Mismatch != nil || m.State == MemberRemoving && m.Settled(now)
		if m.State == MemberRestored && !unfinished {
			back, err := q.RestoredIsBack(ctx, m)
			if err != nil {
				return 0, err
			}
			unfinished = !back
		}
		if unfinished {
			n++
		}
	}
	return n, nil
}

// RestoredIsBack means a restored member is an ordinary one to everybody: in the directory, with
// nothing for an officer to settle.
func (q *Queries) RestoredIsBack(ctx context.Context, m MemberStatus) (bool, error) {
	if m.State != MemberRestored || m.Mismatch != nil || m.RegisteredAgain != nil {
		return false, nil
	}
	_, err := q.Member(ctx, m.PersonID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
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

// MemberAuditNames are the full names a member's own audit entries say they had, with the first
// and with the preferred name. Read them before ScrubMemberAudit.
func (q *Queries) MemberAuditNames(ctx context.Context, personID string) ([]string, error) {
	return q.texts(ctx, `WITH record AS (SELECT t.value AS v FROM audit_log a, json_each(json_array(a.before_json,a.after_json)) j, json_tree(j.value) t
 WHERE a.entity_type='member' AND a.entity_id=? AND j.value IS NOT NULL AND t.type='object' AND json_extract(t.value,'$.last_name') IS NOT NULL)
 SELECT json_extract(v,'$.first_name')||' '||json_extract(v,'$.last_name') AS name FROM record WHERE name IS NOT NULL
 UNION SELECT json_extract(v,'$.preferred_name')||' '||json_extract(v,'$.last_name') AS name FROM record WHERE name IS NOT NULL`, personID)
}

// MemberAuditEmails are the emails a member's own audit entries say they had, so Delete also finds
// what is kept under an email that was changed since. Read them before ScrubMemberAudit.
func (q *Queries) MemberAuditEmails(ctx context.Context, personID string) ([]string, error) {
	return q.texts(ctx, `SELECT DISTINCT t.value FROM audit_log a, json_each(json_array(a.before_json,a.after_json)) j, json_tree(j.value) t
 WHERE a.entity_type='member' AND a.entity_id=? AND j.value IS NOT NULL AND t.key IN ('uw_email','cs_email','personal_email') AND t.type='text' AND t.value<>''`, personID)
}

// texts runs a query for one text column.
func (q *Queries) texts(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := q.q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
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

// EventAttendance is what one email has at one event.
type EventAttendance struct {
	EventID string
	// Rows counts the attendance, survey and Luma guest rows.
	Rows int
	// Names are the names on them, without blanks.
	Names []string
}

// AttendanceByEvent lists where an email turns up.
func (q *Queries) AttendanceByEvent(ctx context.Context, email string) ([]EventAttendance, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT event_id,coalesce(trim(name),'') FROM event_guests WHERE email=?1
 UNION ALL SELECT event_id,'' FROM reflections WHERE email=?1
 UNION ALL SELECT event_id,coalesce(trim(name),'') FROM luma_guests WHERE lower(email)=?1 ORDER BY 1`, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EventAttendance{}
	for rows.Next() {
		var event, name string
		if err := rows.Scan(&event, &name); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].EventID != event {
			out = append(out, EventAttendance{EventID: event})
		}
		e := &out[len(out)-1]
		e.Rows++
		if name != "" {
			e.Names = append(e.Names, name)
		}
	}
	return out, rows.Err()
}

// AnonymizeAttendance replaces a deleted member's name and email at one event with a random
// address, and returns how many event_guests rows it changed. The rows, their status and
// check-in stay, so event totals don't move. One address is used per person per event, in the
// attendance, survey and Luma guest rows alike, so "survey answers from people who came" still
// matches; it differs between events, so the rows can't be joined back into one person.
func (q *Queries) AnonymizeAttendance(ctx context.Context, email, event string) (int, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return 0, err
	}
	anonymous := "removed-" + hex.EncodeToString(raw) + "@removed.invalid"
	n, err := q.execCount(ctx, `UPDATE event_guests SET email=?,name=NULL,luma_guest_id=NULL WHERE event_id=? AND email=?`, anonymous, event, email)
	if err != nil {
		return 0, err
	}
	if err := q.Exec(ctx, `UPDATE reflections SET email=? WHERE event_id=? AND email=?`, anonymous, event, email); err != nil {
		return 0, err
	}
	return n, q.Exec(ctx, `UPDATE luma_guests SET email=?,name=NULL,member_id=NULL WHERE event_id=? AND lower(email)=?`, anonymous, event, email)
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

// OtherRemovedEmails are the emails of every other removed member: from the saved copy, or once
// that is erased from the attendance rows known to be theirs. They aren't in the directory, but
// their history is still theirs.
func (q *Queries) OtherRemovedEmails(ctx context.Context, personID string) ([]string, error) {
	all, err := q.RemovedMembers(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, m := range all {
		if m.PersonID == personID {
			continue
		}
		undo, err := m.undone()
		if err != nil {
			return nil, err
		}
		if m.State != MemberExpired {
			var rec cloudflare.MemberRecord
			if err := json.Unmarshal([]byte(m.Snapshot), &rec); err != nil {
				return nil, err
			}
			p, err := rec.Member()
			if err != nil {
				return nil, err
			}
			out = append(out, p.Emails()...)
			for _, v := range undo.Versions {
				out = append(out, v.Emails()...)
			}
			continue
		}
		emails, err := q.AttendanceEmails(ctx, undo.Attendance)
		if err != nil {
			return nil, err
		}
		out = append(out, emails...)
	}
	return out, nil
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
