package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"officerdashboard/internal/analytics"
	"officerdashboard/internal/cloudflare"
	"reflect"
	"slices"
	"strings"
	"time"
)

type MemberFilter struct {
	Search, Campus, GradYear, Officer string
	Limit, Offset                     int
	// FoundOfficerIDs are member rows matched to active officers that Search finds.
	FoundOfficerIDs []string
	// CurrentOfficerIDs are member rows matched to active officers; display-time only, so they
	// count as officers for the yes/no filter even when the mirror flag is stale.
	CurrentOfficerIDs []string
	// Removed asks for the members removed in the last 30 days instead (RemovedMembers).
	Removed bool
	// MembersOnly leaves out the rows of officers who are no member.
	MembersOnly bool
}

func memberWhere(f MemberFilter) (string, []any) {
	where := " WHERE 1=1"
	args := []any{}
	if f.Search != "" {
		where += " AND (instr(" + folded("text") + ",?)>0"
		args = append(args, Fold(f.Search))
		if len(f.FoundOfficerIDs) > 0 {
			where += " OR person_id IN (SELECT value FROM json_each(?))"
			args = append(args, jsonList(f.FoundOfficerIDs))
		}
		where += ")"
	}
	for _, v := range []struct{ k, v string }{{"campus", f.Campus}, {"grad_year", f.GradYear}} {
		if v.v != "" {
			where += " AND " + v.k + "=?"
			args = append(args, v.v)
		}
	}
	if f.Officer != "" {
		current, others := "", ""
		if len(f.CurrentOfficerIDs) > 0 {
			current = " OR person_id IN (SELECT value FROM json_each(?))"
			others = " AND person_id NOT IN (SELECT value FROM json_each(?))"
			args = append(args, jsonList(f.CurrentOfficerIDs))
		}
		if f.Officer == "yes" {
			where += " AND (has_been_officer=1" + current + ")"
		} else {
			where += " AND has_been_officer=0" + others
		}
	}
	return where, args
}

// memberTexts is members_mirror with what a search looks in as text. The LIMIT keeps SQLite from
// working text out again at each place that uses it.
const memberTexts = `(SELECT *, first_name||' '||last_name||' '||coalesce(uw_email,'')||' '||coalesce(json_extract(record_json,'$.cs_email'),'')||' '||coalesce(json_extract(record_json,'$.personal_email'),'')||' '||coalesce(json_extract(record_json,'$.preferred_name'),'') AS text FROM members_mirror LIMIT -1)`

// searchMembers finds the members a search is for and counts them in one reading of the directory.
// The one row there always is has the count, also past the last page.
func (q *Queries) searchMembers(ctx context.Context, f MemberFilter) ([]cloudflare.Person, int, error) {
	where, args := memberWhere(f)
	out, total := []cloudflare.Person{}, 0
	err := iter(q.q.QueryContext(ctx, `WITH hit AS MATERIALIZED (SELECT person_id, join_date FROM `+memberTexts+where+`)
		SELECT n.total, m.record_json FROM (SELECT count(*) AS total FROM hit) n
		LEFT JOIN (SELECT person_id, join_date FROM hit ORDER BY join_date DESC, person_id LIMIT ? OFFSET ?) p
		LEFT JOIN members_mirror m ON m.person_id = p.person_id ORDER BY p.join_date DESC, p.person_id`, append(args, f.Limit, f.Offset)...)).each(func(rows *sql.Rows) error {
		var raw sql.RawBytes
		if err := rows.Scan(&total, &raw); err != nil || raw == nil {
			return err
		}
		var p cloudflare.Person
		err := json.Unmarshal(raw, &p)
		out = append(out, p)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// Members lists the members a filter leaves, the newest first, and counts them all.
func (q *Queries) Members(ctx context.Context, f MemberFilter) ([]cloudflare.Person, int, error) {
	if f.Search != "" {
		return q.searchMembers(ctx, f)
	}
	where, args := memberWhere(f)
	var total int
	if err := q.q.QueryRowContext(ctx, "SELECT count(*) FROM members_mirror"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, f.Limit, f.Offset)
	out := []cloudflare.Person{}
	err := iter(q.q.QueryContext(ctx, "SELECT record_json FROM members_mirror"+where+" ORDER BY join_date DESC,person_id LIMIT ? OFFSET ?", args...)).each(func(rows *sql.Rows) error {
		var raw string
		var p cloudflare.Person
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return err
		}
		out = append(out, p)
		return nil
	})
	return out, total, err
}
func (q *Queries) Member(ctx context.Context, id string) (cloudflare.Person, error) {
	var p cloudflare.Person
	var raw string
	err := q.q.QueryRowContext(ctx, "SELECT record_json FROM members_mirror WHERE person_id=?", id).Scan(&raw)
	if err != nil {
		return p, notFound(err)
	}
	err = json.Unmarshal([]byte(raw), &p)
	return p, err
}

// MarkedFormerMembers are the members of the directory whose record says they have been an officer.
func (q *Queries) MarkedFormerMembers(ctx context.Context) ([]cloudflare.Person, error) {
	out := []cloudflare.Person{}
	err := iter(q.q.QueryContext(ctx, `SELECT record_json FROM members_mirror WHERE has_been_officer=1 ORDER BY first_name,last_name,person_id`)).each(func(rows *sql.Rows) error {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		var p cloudflare.Person
		err := json.Unmarshal([]byte(raw), &p)
		out = append(out, p)
		return err
	})
	return out, err
}

func (q *Queries) SaveMember(ctx context.Context, p cloudflare.Person) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return q.Exec(ctx, `INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,major,grad_year,campus,join_date,has_been_officer,record_json) VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(person_id) DO UPDATE SET first_name=excluded.first_name,last_name=excluded.last_name,uw_email=excluded.uw_email,major=excluded.major,grad_year=excluded.grad_year,campus=excluded.campus,join_date=excluded.join_date,has_been_officer=excluded.has_been_officer,record_json=excluded.record_json`, p.ID, p.FirstName, p.LastName, p.UWEmail, p.Major, p.GradYear, p.Campus, p.JoinDate, p.HasBeenOfficer, string(raw))
}

// ReplaceMembers runs inside one write transaction, so failed pulls never erase the mirror.
// Listed members keep their row: deleting it would clear the builders linked to them.
// A removed member is left out while their removal stands, even if D1 lists them again: the
// removal then says they are back, or registered again when D1's record isn't the one that was
// removed. A removal that was never confirmed, or was undone, hides nobody; its saved copy is
// kept (cfsync settles those), and a different record is flagged there too.
// Both members of an unsettled merge stay as they were: D1 may be half way.
func (q *Queries) ReplaceMembers(ctx context.Context, people []cloudflare.Person, submissions []cloudflare.Submission, now int64) error {
	held, err := q.clearSubmissions(ctx)
	if err != nil {
		return err
	}
	statuses, err := q.RemovedMembers(ctx)
	if err != nil {
		return err
	}
	kept, again, back := map[string]MemberStatus{}, map[string]*string{}, map[string]*string{}
	for _, s := range statuses {
		if s.State != MemberExpired {
			kept[s.PersonID] = s
		}
	}
	listed := slices.Clone(held)
	free := slices.DeleteFunc(slices.Clone(people), func(p cloudflare.Person) bool { return slices.Contains(held, p.ID) })
	for _, p := range free {
		if s, ok := kept[p.ID]; ok {
			var rec cloudflare.MemberRecord
			if err := json.Unmarshal([]byte(s.Snapshot), &rec); err != nil {
				return err
			}
			saved, err := rec.Member()
			// Not confirmed or undone, they can still edit their own details: only another join date counts.
			same := err == nil && (reflect.DeepEqual(saved, p) || s.State != MemberRemoved && saved.JoinDate == p.JoinDate)
			if !same {
				again[p.ID] = &p.JoinDate
			} else if mismatch := MismatchBack; s.State == MemberRemoved {
				back[p.ID] = &mismatch
			}
			if s.State == MemberRemoved {
				continue
			}
		}
		if err := q.SaveMember(ctx, p); err != nil {
			return err
		}
		listed = append(listed, p.ID)
	}
	ids, err := json.Marshal(listed)
	if err != nil {
		return err
	}
	if err := q.Exec(ctx, `DELETE FROM members_mirror WHERE person_id NOT IN (SELECT value FROM json_each(?))`, string(ids)); err != nil {
		return err
	}
	for id, s := range kept {
		if err := q.SetMemberRegisteredAgain(ctx, id, again[id]); err != nil {
			return err
		}
		if s.State == MemberRemoved {
			if err := q.SetMemberMismatch(ctx, id, back[id]); err != nil {
				return err
			}
		}
	}
	for _, s := range submissions {
		if kept[s.PersonID].State == MemberRemoved || slices.Contains(held, s.PersonID) {
			continue
		}
		// The only one that can be there already is held for an unsettled merge, and D1 says whose it is.
		if err := q.Exec(ctx, "INSERT INTO members_submissions_mirror(submission_id,person_id,payload_json,received_at) VALUES(?,?,?,?) ON CONFLICT(submission_id) DO UPDATE SET person_id=excluded.person_id,payload_json=excluded.payload_json,received_at=excluded.received_at", s.ID, s.PersonID, s.Payload, s.ReceivedAt); err != nil {
			return err
		}
	}
	return q.SyncState(ctx, "members", &now, "")
}

// clearSubmissions empties the submissions mirror, apart from the members it returns: those of an
// unsettled merge.
func (q *Queries) clearSubmissions(ctx context.Context) (held []string, err error) {
	if held, err = q.unsettledMembers(ctx); err != nil {
		return nil, err
	}
	ids, err := json.Marshal(held)
	if err != nil {
		return nil, err
	}
	return held, q.Exec(ctx, `DELETE FROM members_submissions_mirror WHERE person_id NOT IN (SELECT value FROM json_each(?))`, string(ids))
}

func (q *Queries) SyncState(ctx context.Context, kind string, success *int64, message string) error {
	return q.Exec(ctx, `INSERT INTO cloudflare_sync_state(kind,last_success,last_error) VALUES(?,?,?) ON CONFLICT(kind) DO UPDATE SET last_success=coalesce(excluded.last_success,cloudflare_sync_state.last_success),last_error=excluded.last_error`, kind, success, message)
}
func (q *Queries) SyncStatus(ctx context.Context, kind string) (*int64, string, error) {
	var last *int64
	var msg *string
	err := q.q.QueryRowContext(ctx, "SELECT last_success,last_error FROM cloudflare_sync_state WHERE kind=?", kind).Scan(&last, &msg)
	if err != nil {
		return nil, "", notFound(err)
	}
	if msg == nil {
		return last, "", nil
	}
	return last, *msg, nil
}
func (q *Queries) SaveSnapshot(ctx context.Context, kind, day string, raw json.RawMessage, now int64) error {
	if err := q.Exec(ctx, `INSERT INTO cloudflare_snapshots(kind,day,data_json,synced_at) VALUES(?,?,?,?) ON CONFLICT(kind,day) DO UPDATE SET data_json=excluded.data_json,synced_at=excluded.synced_at`, kind, day, string(raw), now); err != nil {
		return err
	}
	return q.SyncState(ctx, kind, &now, "")
}
func (q *Queries) Snapshot(ctx context.Context, kind string) (json.RawMessage, error) {
	var raw string
	err := q.q.QueryRowContext(ctx, "SELECT data_json FROM cloudflare_snapshots WHERE kind=? ORDER BY day DESC LIMIT 1", kind).Scan(&raw)
	return json.RawMessage(raw), notFound(err)
}
func (q *Queries) MemberFacets(ctx context.Context) (map[string][]string, error) {
	out := map[string][]string{}
	for _, col := range []string{"campus", "grad_year"} {
		out[col] = []string{}
		if err := iter(q.q.QueryContext(ctx, "SELECT DISTINCT "+col+" FROM members_mirror WHERE "+col+" IS NOT NULL ORDER BY "+col)).each(func(rows *sql.Rows) error {
			var v string
			err := rows.Scan(&v)
			if strings.TrimSpace(v) != "" {
				out[col] = append(out[col], v)
			}
			return err
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// MemberSignupCounts uses the last successful sync as the reporting boundary, and the calendar
// days of at's zone.
func (q *Queries) MemberSignupCounts(ctx context.Context, at time.Time) (map[string]int, error) {
	counts := map[string]int{"today": 0, "members": 0, "last7Days": 0, "last30Days": 0}
	since := map[string]time.Time{}
	for key, days := range map[string]int{"today": 0, "last7Days": 6, "last30Days": 29} {
		since[key] = time.Date(at.Year(), at.Month(), at.Day()-days, 0, 0, 0, 0, at.Location())
	}
	err := iter(q.q.QueryContext(ctx, `SELECT join_date FROM members_mirror`)).each(func(rows *sql.Rows) error {
		var date string
		if err := rows.Scan(&date); err != nil {
			return err
		}
		counts["members"]++
		joined, ok := analytics.ParseJoined(date, at.Location())
		if !ok || joined.At.After(at) {
			return nil
		}
		for key, from := range since {
			if !joined.At.Before(from) {
				counts[key]++
			}
		}
		return nil
	})
	return counts, err
}

// MemberIDsByEmail maps every member email in D1 (UW, CS, personal) that is one member's to its
// person ID, as the member_email view writes it, so officers can be matched to an existing member
// row without copying any member data.
func (q *Queries) MemberIDsByEmail(ctx context.Context) (map[string]string, error) {
	fields := pack("person_id")
	for _, key := range []string{memberUWKey, memberCSKey, memberPersonalKey} {
		fields += `||` + pack(`coalesce(`+key+`,'')`)
	}
	n, rows, err := q.packed(ctx, `SELECT count(*), group_concat(`+fields+`,'') FROM members_mirror`)
	if err != nil {
		return nil, err
	}
	// The strongest field that has an address says whose it is, unless two members have it there.
	type claim struct {
		id    string
		field int
		twice bool
	}
	claims := make(map[string]claim, 2*n)
	for range n {
		id := rows.next()
		for field := range 3 {
			email := rows.next()
			if email == "" {
				continue
			}
			switch c, ok := claims[email]; {
			case !ok || field < c.field:
				claims[email] = claim{id, field, false}
			case field == c.field && !c.twice:
				c.twice = true
				claims[email] = c
			}
		}
	}
	if rows.err != nil {
		return nil, rows.err
	}
	out := make(map[string]string, len(claims))
	for email, c := range claims {
		if !c.twice {
			out[email] = c.id
		}
	}
	return out, nil
}
