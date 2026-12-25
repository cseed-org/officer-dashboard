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

// mergedChains has alive: the merged registrations that lead to a member who is listed or removed.
const mergedChains = `WITH RECURSIVE chain(old_id,old_joined,id,joined,step) AS (SELECT old_id,old_joined,person_id,person_joined,1 FROM merged_members
  UNION SELECT c.old_id,c.old_joined,m.person_id,m.person_joined,c.step+1 FROM chain c JOIN merged_members m ON m.old_id=c.id AND m.old_joined=c.joined WHERE c.step<100),
 alive AS (SELECT old_id,old_joined FROM chain c WHERE EXISTS (SELECT 1 FROM members_mirror p WHERE p.person_id=c.id AND p.join_date=c.joined)
  OR EXISTS (SELECT 1 FROM member_status s WHERE s.person_id=c.id AND s.state<>'expired')) `

// mergedWay adds way, every registration that became ?1 with join date ?2, however many merges ago,
// and past, those that became ?1 with another date: the ID was registered again, or the date was
// corrected.
const mergedWay = mergedChains + `, every(id,joined) AS (SELECT ?1,?2
  UNION SELECT m.old_id,m.old_joined FROM every JOIN merged_members m ON m.person_id=every.id AND m.person_joined=every.joined),
 other(id,joined) AS (SELECT person_id,person_joined FROM merged_members WHERE person_id=?1 AND person_joined<>?2
  UNION SELECT m.old_id,m.old_joined FROM other JOIN merged_members m ON m.person_id=other.id AND m.person_joined=other.joined),
 way AS (SELECT * FROM every WHERE id<>?1 OR joined<>?2),
 past AS (SELECT * FROM other EXCEPT SELECT * FROM every) `

// MergedRecords is what is known of the records that were merged into a member.
type MergedRecords struct {
	// IDs are their old IDs. The member's own can be one of them: an earlier registration of theirs.
	IDs []string
	// Reused are old IDs that another registration has now, and Shared those that somebody else's
	// merged record had too. What is about whom isn't clear there.
	Reused, Shared []string
	// Past are the old IDs of what was merged into an earlier registration of the member's ID. Delete
	// blanks their entries, as it does those of that registration, and looks for nothing by them.
	Past []string
	// People are the names they had, with the addresses that are still confirmed for the member. Any
	// other is on the member's record, or was taken off it.
	People []cloudflare.Person
	// Since: the member's own ID was somebody else's, whose record was merged into another one's.
	// Entries under it from before are not about them. 0 if not.
	Since int64
	// Blank is Since for blanking entries: 0 once that other member is gone too.
	Blank int64
}

// Erased are the old IDs whose entries go with the member.
func (m MergedRecords) Erased() []string { return slices.Concat(m.IDs, m.Past) }

func (q *Queries) MergedRecords(ctx context.Context, id, joined string) (out MergedRecords, err error) {
	confirmed, err := q.texts(ctx, `SELECT email FROM member_emails WHERE person_id=?`, id)
	if err != nil {
		return out, err
	}
	if err := iter(q.q.QueryContext(ctx, mergedWay+`SELECT m.old_id, m.trace_json, w.past,
	  m.old_id<>?1 AND (EXISTS (SELECT 1 FROM members_mirror WHERE person_id=m.old_id) OR EXISTS (SELECT 1 FROM member_status WHERE person_id=m.old_id)),
	  m.old_id<>?1 AND EXISTS (SELECT 1 FROM alive a WHERE a.old_id=m.old_id AND (a.old_id,a.old_joined) NOT IN (SELECT * FROM way UNION SELECT * FROM past))
	 FROM (SELECT id,joined,0 AS past FROM way UNION ALL SELECT id,joined,1 FROM past) w JOIN merged_members m ON m.old_id=w.id AND m.old_joined=w.joined ORDER BY w.past, m.merged_at, m.old_id`, id, joined)).each(func(rows *sql.Rows) error {
		var old, raw string
		var past, reused, shared bool
		if err := rows.Scan(&old, &raw, &past, &reused, &shared); err != nil {
			return err
		}
		switch {
		case past && (reused || shared || old == id || slices.Contains(out.Erased(), old)):
			return nil
		case past:
			out.Past = append(out.Past, old)
			return nil
		case reused:
			out.Reused = append(out.Reused, old)
		case shared:
			out.Shared = append(out.Shared, old)
		case !slices.Contains(out.IDs, old):
			out.IDs = append(out.IDs, old)
		}
		var trace mergeTrace
		if err := json.Unmarshal([]byte(raw), &trace); err != nil {
			return err
		}
		for _, p := range trace.People {
			for _, e := range []**string{&p.UWEmail, &p.CSEmail, &p.PersonalEmail} {
				if *e != nil && !slices.Contains(confirmed, emailKey(**e)) {
					*e = nil
				}
			}
			out.People = append(out.People, p)
		}
		return nil
	}); err != nil || slices.Contains(out.IDs, id) {
		return out, err
	}
	// The merge's own entry is written a moment after it, and nobody registers again that fast.
	return out, q.q.QueryRowContext(ctx, mergedChains+`SELECT coalesce(max(merged_at)+60000,0), coalesce(max(iif((old_id,old_joined) IN alive,merged_at+60000,0)),0)
	 FROM merged_members WHERE old_id=? AND old_joined<>?`, id, joined).Scan(&out.Since, &out.Blank)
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
func (q *Queries) ForgetMerged(ctx context.Context, id, joined string, m MergedRecords) error {
	if err := q.Exec(ctx, `DELETE FROM member_merges WHERE kept_id=? AND state='merged'`, id); err != nil {
		return err
	}
	return q.Exec(ctx, mergedWay+`DELETE FROM merged_members WHERE (old_id,old_joined) IN way
	 OR (old_id,old_joined) IN past AND (old_id=?1 OR old_id IN (SELECT value FROM json_each(?3)))`, id, joined, jsonList(m.Past))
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

// ForgetTraces erases the names and emails with merged records that lead to nobody any more: the
// member they became left the membership database, or their ID is another registration.
func (q *Queries) ForgetTraces(ctx context.Context) error {
	return q.Exec(ctx, mergedChains+`UPDATE merged_members SET trace_json='{}' WHERE trace_json<>'{}' AND (old_id,old_joined) NOT IN alive AND merge_id NOT IN (SELECT id FROM member_merges)`)
}
