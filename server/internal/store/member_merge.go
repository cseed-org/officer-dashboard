package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"officerdashboard/internal/cloudflare"
)

// Member merges (migration 0065): two D1 records of one person made one. internal/cfsync/merge.go
// has the rules; these are only the reads and writes.

// Merge states. Merging and Undoing are saved before D1 is called and stay until D1 is shown to
// hold one end of the plan.
const (
	MergeMerging = "merging"
	MergeMerged  = "merged"
	MergeUndoing = "undoing"
)

// MemberMerge is a member_merges row. It holds private data: never log it or put it in an answer.
type MemberMerge struct {
	ID, KeptID, ExtraID string
	State               string
	StartedAt           int64
	StartedBy           *string
	UndoUntil           int64
	// Plan is the merge. Its first state is both original records, its last the intended result.
	Plan cloudflare.MergePlan
	// Local is what the merge was to change in the dashboard itself when it was asked for, Moved what
	// it did change; nil until it has.
	Local MergeLocal
	Moved *MergeLocal
	// Undo is the undo under way, nil when there is none.
	Undo *cloudflare.MergePlan
	// ExpiresAt is when, by D1's own clock in seconds, the statements last sent there stop
	// matching; nil when none were.
	ExpiresAt *int64
	// Revision goes up with every change of the row.
	Revision int64
	// Tries counts the recovery looks since D1 last answered one that could be decided.
	Tries int
	// Problem is why a person has to look at it, nil when nobody has to.
	Problem *string
}

// ErrMergeTaken means somebody else changed the merge since it was read: another process on the
// same database.
var ErrMergeTaken = errors.New("the member merge was changed by another process")

// MergeLocalVersion is the newest layout of MergeLocal this version reads and writes.
const MergeLocalVersion = 1

// MergeLocal is what a merge changes in the dashboard's own tables, in one section per feature. A
// section that is missing means the feature didn't exist when the merge was made, so nobody looked;
// one without entries means there was nothing.
type MergeLocal struct {
	Version  int                     `json:"version"`
	Sections map[string]MergeSection `json:"sections"`
}

// MergeSection has a feature's rows before the merge and as the merge means them to be, each by an
// ID that stays the same whatever the merge does.
type MergeSection struct {
	Original map[string]json.RawMessage `json:"original"`
	Intended map[string]json.RawMessage `json:"intended"`
}

// Section returns a feature's section; ok is false when the feature didn't exist at the merge. It
// fails on a layout from a newer version instead of guessing what that means.
func (l MergeLocal) Section(name string) (s MergeSection, ok bool, err error) {
	if l.Version != MergeLocalVersion {
		return s, false, fmt.Errorf("a member merge has local changes in layout %d, and this version reads %d", l.Version, MergeLocalVersion)
	}
	s, ok = l.Sections[name]
	return s, ok, nil
}

// Settled means D1 is known to hold the merge.
func (m MemberMerge) Settled() bool { return m.State == MergeMerged }

// Names means the merge is about this member.
func (m MemberMerge) Names(personID string) bool {
	return m.KeptID == personID || m.ExtraID == personID
}

const memberMergeCols = `id,kept_id,extra_id,state,started_at,started_by,undo_until,plan_json,local_json,undo_json,expires_at,revision,tries,problem,moved_json`

// InsertMemberMerge saves a new merge. What was there before it (Plan, Local) never changes after.
func (q *Queries) InsertMemberMerge(ctx context.Context, m MemberMerge) error {
	plan, err := json.Marshal(m.Plan)
	if err != nil {
		return err
	}
	local, err := json.Marshal(m.Local)
	if err != nil {
		return err
	}
	return q.Exec(ctx, `INSERT INTO member_merges(`+memberMergeCols+`) VALUES(?,?,?,?,?,?,?,?,?,NULL,?,?,?,?,NULL)`,
		m.ID, m.KeptID, m.ExtraID, m.State, m.StartedAt, m.StartedBy, m.UndoUntil, string(plan), string(local), m.ExpiresAt, m.Revision, m.Tries, m.Problem)
}

// UpdateMemberMerge saves how far a merge or its undo is, unless somebody else has changed it since
// it was read: ErrMergeTaken.
func (q *Queries) UpdateMemberMerge(ctx context.Context, m *MemberMerge) error {
	var undo, moved *string
	if m.Undo != nil {
		raw, err := json.Marshal(m.Undo)
		if err != nil {
			return err
		}
		text := string(raw)
		undo = &text
	}
	if m.Moved != nil {
		raw, err := json.Marshal(m.Moved)
		if err != nil {
			return err
		}
		text := string(raw)
		moved = &text
	}
	n, err := q.execCount(ctx, `UPDATE member_merges SET state=?,undo_json=?,moved_json=?,expires_at=?,tries=?,problem=?,revision=revision+1 WHERE id=? AND revision=?`, m.State, undo, moved, m.ExpiresAt, m.Tries, m.Problem, m.ID, m.Revision)
	if err == nil && n != 1 {
		return ErrMergeTaken
	}
	m.Revision++
	return err
}

// DeleteMemberMerge forgets a merge that didn't happen or was undone, under the same condition.
func (q *Queries) DeleteMemberMerge(ctx context.Context, m MemberMerge) error {
	n, err := q.execCount(ctx, `DELETE FROM member_merges WHERE id=? AND revision=?`, m.ID, m.Revision)
	if err == nil && n != 1 {
		return ErrMergeTaken
	}
	return err
}

// MemberMerges lists every merge, the oldest first.
func (q *Queries) MemberMerges(ctx context.Context) ([]MemberMerge, error) {
	return q.memberMerges(ctx, `1`)
}

// UnsettledMerges lists the merges and undos that D1 isn't known to have finished.
func (q *Queries) UnsettledMerges(ctx context.Context) ([]MemberMerge, error) {
	return q.memberMerges(ctx, `state<>'merged'`)
}

func (q *Queries) memberMerges(ctx context.Context, where string) ([]MemberMerge, error) {
	out := []MemberMerge{}
	err := iter(q.q.QueryContext(ctx, `SELECT `+memberMergeCols+` FROM member_merges WHERE `+where+` ORDER BY started_at,id`)).each(func(rows *sql.Rows) error {
		var m MemberMerge
		var plan, local string
		var undo, moved *string
		if err := rows.Scan(&m.ID, &m.KeptID, &m.ExtraID, &m.State, &m.StartedAt, &m.StartedBy, &m.UndoUntil, &plan, &local, &undo, &m.ExpiresAt, &m.Revision, &m.Tries, &m.Problem, &moved); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(plan), &m.Plan); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(local), &m.Local); err != nil {
			return err
		}
		if undo != nil {
			if err := json.Unmarshal([]byte(*undo), &m.Undo); err != nil {
				return err
			}
		}
		if moved != nil {
			if err := json.Unmarshal([]byte(*moved), &m.Moved); err != nil {
				return err
			}
		}
		out = append(out, m)
		return nil
	})
	return out, err
}

// AnswerMembers are the members that an answer about a guest is about: a question (match_reviews) or
// the entry of a guest who was merged, and whoever has the guest's address, on their record or confirmed.
func (q *Queries) AnswerMembers(ctx context.Context, id string) ([]string, error) {
	return q.texts(ctx, `WITH about AS (SELECT email, candidate_person_id AS member FROM match_reviews WHERE id=?1
	  UNION ALL SELECT json_extract(before_json,'$.email'), json_extract(after_json,'$.memberId') FROM audit_log WHERE id=?1 AND action='attendee.merged')
	 SELECT member FROM about WHERE member IS NOT NULL UNION SELECT e.person_id FROM about JOIN member_emails e ON e.email=about.email
	 UNION SELECT r.person_id FROM about JOIN (`+recordEmails+`) r ON r.email=about.email`, id)
}

// StuckMerges are the kept members of the merges and undos a person has to look at. connected: D1 can be
// asked. Without it nothing settles by itself, so every unsettled one counts.
func (q *Queries) StuckMerges(ctx context.Context, connected bool) ([]string, error) {
	return q.texts(ctx, `SELECT kept_id FROM member_merges WHERE problem IS NOT NULL OR state<>'merged' AND NOT ? ORDER BY started_at,id`, connected)
}

// MemberMergeUnsettled says whether an unsettled merge or undo is about this member, and whether it
// waits for a person.
func (q *Queries) MemberMergeUnsettled(ctx context.Context, personID string) (unsettled, stuck bool, err error) {
	var n, problems int
	err = q.q.QueryRowContext(ctx, `SELECT count(*),count(problem) FROM member_merges WHERE state<>'merged' AND ? IN (kept_id,extra_id)`, personID).Scan(&n, &problems)
	return n > 0, problems > 0, err
}

// unsettledMembers are both members of every unsettled merge. It reads no private copy, so a sync
// can always leave them alone.
func (q *Queries) unsettledMembers(ctx context.Context) ([]string, error) {
	return q.texts(ctx, `SELECT kept_id FROM member_merges WHERE state<>'merged' UNION SELECT extra_id FROM member_merges WHERE state<>'merged'`)
}

// MergedMember is the member that this ID's last merged record is now. It is ErrNotFound when there
// is none, or when that member is no longer listed as the same registration.
func (q *Queries) MergedMember(ctx context.Context, oldID string) (string, error) {
	return q.mergedMember(ctx, `SELECT person_id,person_joined FROM merged_members WHERE old_id=?1 ORDER BY merged_at DESC LIMIT 1`, oldID)
}

// memberSince is who a member that something named at a time is now: they, unless their record has
// been merged since.
func (q *Queries) memberSince(ctx context.Context, id string, at int64) (string, error) {
	merged, err := q.exists(ctx, `merged_members WHERE old_id=? AND merged_at>=?`, id, at)
	if err != nil || !merged {
		return id, err
	}
	return q.mergedMember(ctx, `SELECT person_id,person_joined FROM merged_members WHERE old_id=?1 AND merged_at>=?2 ORDER BY merged_at LIMIT 1`, id, at)
}

// mergedMember follows a first step to where it ends, by ID and join date: one ID can have been
// several people.
func (q *Queries) mergedMember(ctx context.Context, first string, args ...any) (id string, err error) {
	err = q.q.QueryRowContext(ctx, `WITH RECURSIVE way(id,joined,step) AS (SELECT *,1 FROM (`+first+`)
	  UNION SELECT m.person_id,m.person_joined,step+1 FROM way JOIN merged_members m ON m.old_id=way.id AND m.old_joined=way.joined WHERE step<100)
	 SELECT p.person_id FROM (SELECT * FROM way ORDER BY step DESC LIMIT 1) w JOIN members_mirror p ON p.person_id=w.id AND p.join_date=w.joined`, args...).Scan(&id)
	return id, notFound(err)
}
