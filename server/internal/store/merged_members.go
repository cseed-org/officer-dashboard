package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"officerdashboard/internal/cloudflare"
)

// What Remove, Delete and the end of 30 days do with the records merged into a member (migration
// 0069). A member is an ID and a join date here: the same ID with another date is somebody else.

// mergedWay lists every registration that became ?1 with join date ?2, however many merges ago.
const mergedWay = `WITH RECURSIVE every(id,joined) AS (SELECT ?1,?2
  UNION SELECT m.old_id,m.old_joined FROM every JOIN merged_members m ON m.person_id=every.id AND m.person_joined=every.joined),
 way AS (SELECT * FROM every WHERE id<>?1 OR joined<>?2) `

// MergedRecords is what is known of the records that were merged into a member.
type MergedRecords struct {
	// IDs are their old IDs, those apart that another registration has now. The member's own can be
	// one of them: an earlier registration of theirs.
	IDs, Reused []string
	// People are the names and emails they had.
	People []cloudflare.Person
	// Since: the member's own ID was somebody else's, whose record was merged into another one's.
	// Entries under it from before are not about them. 0 if not.
	Since int64
}

func (q *Queries) MergedRecords(ctx context.Context, id, joined string) (out MergedRecords, err error) {
	if err := iter(q.q.QueryContext(ctx, mergedWay+`SELECT m.old_id, m.trace_json, m.old_id<>?1 AND (EXISTS (SELECT 1 FROM members_mirror WHERE person_id=m.old_id) OR EXISTS (SELECT 1 FROM member_status WHERE person_id=m.old_id))
	 FROM way JOIN merged_members m ON m.old_id=way.id AND m.old_joined=way.joined ORDER BY m.merged_at, m.old_id`, id, joined)).each(func(rows *sql.Rows) error {
		var old, raw string
		var reused bool
		if err := rows.Scan(&old, &raw, &reused); err != nil {
			return err
		}
		var trace mergeTrace
		if err := json.Unmarshal([]byte(raw), &trace); err != nil {
			return err
		}
		out.People = append(out.People, trace.People...)
		if reused {
			out.Reused = append(out.Reused, old)
		} else if !slices.Contains(out.IDs, old) {
			out.IDs = append(out.IDs, old)
		}
		return nil
	}); err != nil || slices.Contains(out.IDs, id) {
		return out, err
	}
	// The merge's own entry is written a moment after it, and nobody registers again that fast.
	return out, q.q.QueryRowContext(ctx, `SELECT coalesce(max(merged_at)+60000,0) FROM merged_members WHERE old_id=? AND old_joined<>?`, id, joined).Scan(&out.Since)
}

// AuditTraces are the names and emails that the log has of a member and of what was merged into them.
func (q *Queries) AuditTraces(ctx context.Context, id string, m MergedRecords) (names, emails []string, err error) {
	since := map[string]int64{id: m.Since}
	for _, id := range append([]string{id}, m.IDs...) {
		n, err := q.MemberAuditNames(ctx, id, since[id])
		if err != nil {
			return nil, nil, err
		}
		e, err := q.MemberAuditEmails(ctx, id, since[id])
		if err != nil {
			return nil, nil, err
		}
		names, emails = append(names, n...), append(emails, e...)
	}
	return names, emails, nil
}

// ForgetMerged drops everything that is kept of the merges of a member who is deleted.
func (q *Queries) ForgetMerged(ctx context.Context, id, joined string) error {
	if err := q.Exec(ctx, `DELETE FROM member_merges WHERE kept_id=? AND state='merged'`, id); err != nil {
		return err
	}
	return q.Exec(ctx, mergedWay+`DELETE FROM merged_members WHERE (old_id,old_joined) IN way`, id, joined)
}

// expireMerged erases the names and emails with those of a removal whose 30 days are over. The old
// IDs stay for Delete, which needs the join date to find them.
func (q *Queries) expireMerged(ctx context.Context, id, joined string) error {
	n, err := q.execCount(ctx, mergedWay+`UPDATE merged_members SET trace_json='{}' WHERE (old_id,old_joined) IN way`, id, joined)
	if err != nil || n == 0 {
		return err
	}
	return q.Exec(ctx, `UPDATE member_status SET undo_json=json_set(undo_json,'$.joined',?) WHERE person_id=?`, joined, id)
}

// ExpireMemberMerges drops the private copies of merges that can't be undone any more. One that
// isn't settled stays, whatever its date: they may be the only copies.
func (q *Queries) ExpireMemberMerges(ctx context.Context, now int64) (int, error) {
	return q.execCount(ctx, `DELETE FROM member_merges WHERE state='merged' AND undo_until<=?`, now)
}
