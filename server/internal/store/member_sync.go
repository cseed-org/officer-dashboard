package store

import (
	"context"
	"encoding/json"

	"officerdashboard/internal/cloudflare"
)

// The rows of a sync (ReplaceMembers). Most days D1 has what the mirror has, so a row that is there
// already isn't written again: SQLite compares it, and nothing is read back.

// syncMemberRows makes the mirror these people, with the held ones left as they are.
func (q *Queries) syncMemberRows(ctx context.Context, people []cloudflare.Person, held []string) error {
	written, err := q.writeRows(ctx, saveMember+` WHERE (first_name,last_name,uw_email,major,grad_year,campus,join_date,has_been_officer,record_json)
 IS NOT (excluded.first_name,excluded.last_name,excluded.uw_email,excluded.major,excluded.grad_year,excluded.campus,excluded.join_date,excluded.has_been_officer,excluded.record_json)`,
		len(people), func(i int) ([]any, error) {
			raw, err := json.Marshal(people[i])
			return memberValues(people[i], string(raw)), err
		})
	if err != nil {
		return err
	}
	if unchanged := int64(len(people)) - written; unchanged > 0 {
		// What the triggers on members_mirror do when a row is written: a sync counts as a change to
		// every listed member, and has the officer links looked at.
		if err := q.Exec(ctx, `UPDATE members_generation SET generation=generation+? WHERE id=1`, unchanged); err != nil {
			return err
		}
		if err := q.Exec(ctx, `UPDATE officer_links_check SET due=1 WHERE due=0`); err != nil {
			return err
		}
	}
	return q.Exec(ctx, `DELETE FROM members_mirror WHERE person_id NOT IN (SELECT value FROM json_each(?) UNION ALL SELECT value FROM json_each(?))`,
		idList(len(people), func(i int) string { return people[i].ID }), jsonList(held))
}

// syncSubmissionRows makes the forms of everyone but the held members these. Call it once the members
// are in step: the forms of those who are gone went with them, and a new one of anybody not listed fails.
func (q *Queries) syncSubmissionRows(ctx context.Context, forms []cloudflare.Submission, held []string) error {
	if err := q.Exec(ctx, `DELETE FROM members_submissions_mirror WHERE person_id NOT IN (SELECT value FROM json_each(?)) AND submission_id NOT IN (SELECT value FROM json_each(?))`,
		jsonList(held), idList(len(forms), func(i int) string { return forms[i].ID })); err != nil {
		return err
	}
	// One can be there already for a member of an unsettled merge, and D1 says whose it is.
	_, err := q.writeRows(ctx, `INSERT INTO members_submissions_mirror(submission_id,person_id,payload_json,received_at) VALUES(?,?,?,?) ON CONFLICT(submission_id) DO UPDATE SET person_id=excluded.person_id,payload_json=excluded.payload_json,received_at=excluded.received_at
 WHERE (person_id,payload_json,received_at) IS NOT (excluded.person_id,excluded.payload_json,excluded.received_at)`,
		len(forms), func(i int) ([]any, error) {
			s := &forms[i]
			return []any{s.ID, s.PersonID, s.Payload, s.ReceivedAt}, nil
		})
	return err
}

// idList is jsonList of n IDs.
func idList(n int, id func(i int) string) string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = id(i)
	}
	return jsonList(ids)
}

// writeRows runs one statement for each of n rows and says how many rows that wrote.
func (q *Queries) writeRows(ctx context.Context, query string, n int, values func(i int) ([]any, error)) (written int64, err error) {
	stmt, err := q.q.PrepareContext(ctx, query)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	for i := range n {
		args, err := values(i)
		if err != nil {
			return written, err
		}
		res, err := stmt.ExecContext(ctx, args...)
		if err != nil {
			return written, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return written, err
		}
		written += n
	}
	return written, nil
}
