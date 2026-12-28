package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"officerdashboard/internal/cloudflare"
)

// The dashboard's own side of a member merge: everything here that belongs to the extra member goes
// to the kept one, in the transaction that records that D1 has the merge. The same function runs
// before D1 is asked, in a savepoint that is rolled back (Trial), to see what the merge would do.
//
// Only what is about these two members changes. A merge that would take an address, a visit or an
// officer account from somebody else, or give them one, is ErrMergeAffects.

// ErrMergeAffects means the merge would change whose something is for somebody else.
var ErrMergeAffects = errors.New("the member merge would change something of somebody else")

// MergeAffects is that error with what it is about, for the page of an unsettled merge.
type MergeAffects struct{ Things []MergeThing }

func (e *MergeAffects) Error() string { return ErrMergeAffects.Error() }
func (e *MergeAffects) Unwrap() error { return ErrMergeAffects }

// MergeThing is something in the way of a merge or its undo.
type MergeThing struct {
	// Kind is address, visit, officer, alum, structure or other.
	Kind string
	// Key is the address (of the visit), the officer account's ID or, for other, the saved reason.
	Key string
	// PersonID is the other member it is about, "" when there is none for certain.
	PersonID string
}

// MergeMove is a merge as D1 has it.
type MergeMove struct {
	ID  string
	By  *string
	Now int64
	// WasKept and WasExtra are the two records from before, Kept is the merged one.
	WasKept, WasExtra, Kept cloudflare.Person
	// Submissions are all the kept member has now.
	Submissions []cloudflare.Submission
	// Made: D1 has the merge already, so an address of a third member's record is whose D1 says.
	Made bool
}

func (m MergeMove) both() string { return jsonList([]string{m.WasKept.ID, m.WasExtra.ID}) }

// Trial runs fn and takes back everything it wrote. The transaction goes on.
func (q *Queries) Trial(ctx context.Context, fn func() error) error {
	if err := q.Exec(ctx, `SAVEPOINT trial`); err != nil {
		return err
	}
	err := fn()
	undo := context.WithoutCancel(ctx)
	return errors.Join(err, q.Exec(undo, `ROLLBACK TO trial`), q.Exec(undo, `RELEASE trial`))
}

// MoveMerged gives the kept member what the extra one had, and returns every row it changed, and
// every visit of the two, as it was and as it is now. The caller has the write transaction.
func (q *Queries) MoveMerged(ctx context.Context, m MergeMove) (MergeLocal, error) {
	var out MergeLocal
	record := memberKeys(m.WasKept, m.WasExtra)
	// Every address the merge can have a say over: on a record, confirmed, or in a question.
	asked, err := q.texts(ctx, `SELECT email FROM member_emails WHERE person_id IN (SELECT value FROM json_each(?1))
	 UNION SELECT email FROM match_reviews WHERE candidate_person_id IN (SELECT value FROM json_each(?1))`, m.both())
	if err != nil {
		return out, err
	}
	emails := jsonList(slices.Concat(record, memberKeys(m.Kept), asked))
	accounts, err := q.texts(ctx, `SELECT DISTINCT a.user_id FROM officer_address a JOIN users u ON u.id = a.user_id
	 WHERE u.active = 1 AND a.email IN (SELECT value FROM json_each(?)) ORDER BY 1`, jsonList(record))
	if err != nil {
		return out, err
	}
	owners, err := q.mergeOwners(ctx, m.both())
	if err != nil {
		return out, err
	}
	// Undo has to know whose each visit was, also of those that stay as they are.
	visits, err := q.texts(ctx, `SELECT id FROM event_guests WHERE member_id IN (SELECT value FROM json_each(?))`, m.both())
	if err != nil {
		return out, err
	}
	before, err := q.mergeRowsNow(ctx, m.both(), emails)
	if err != nil {
		return out, err
	}
	for _, step := range []func() error{
		func() error { return q.moveRecord(ctx, m) },
		func() error { return q.moveAddresses(ctx, m, record) },
		func() error { return q.moveAnswers(ctx, m) },
		func() error { return q.moveAlumMark(ctx, m) },
		func() error { return q.moveVisits(ctx, m, emails) },
		func() error { return q.rememberMerged(ctx, m) },
		// It runs before every commit, and a trial has none.
		func() error { return q.settleOfficerLinks(ctx) },
	} {
		if err := step(); err != nil {
			return out, err
		}
	}
	if err := q.checkOwners(ctx, m.both(), owners, m.Made, func(from, to string) bool {
		return from == to || from == m.WasExtra.ID && to == m.Kept.ID
	}, &m.Kept.ID); err != nil {
		return out, err
	}
	after, err := q.mergeRowsNow(ctx, m.both(), emails)
	if err != nil {
		return out, err
	}
	out = MergeLocal{Version: MergeLocalVersion, Sections: map[string]MergeSection{}}
	for name := range before {
		out.Sections[name] = changedRows(before[name], after[name], visits)
	}
	matched := map[string]json.RawMessage{}
	for _, id := range accounts {
		matched[id] = json.RawMessage("true")
	}
	out.Sections["accounts"] = MergeSection{Original: matched, Intended: matched}
	return out, nil
}

// memberKeys are the emails on these records, as the member_email view writes them.
func memberKeys(people ...cloudflare.Person) []string {
	out := []string{}
	for _, p := range people {
		for _, e := range p.Emails() {
			if e = MatchKeyEmail(e); !slices.Contains(out, e) {
				out = append(out, e)
			}
		}
	}
	return out
}

// saveRecords writes these records of the two members (both), and exactly these forms of theirs.
func (q *Queries) saveRecords(ctx context.Context, both string, forms []cloudflare.Submission, people ...cloudflare.Person) error {
	for _, p := range people {
		if err := q.SaveMember(ctx, p); err != nil {
			return err
		}
	}
	ids := []string{}
	for _, s := range forms {
		ids = append(ids, s.ID)
		if err := q.Exec(ctx, `INSERT INTO members_submissions_mirror(submission_id,person_id,payload_json,received_at) VALUES(?,?,?,?)
		 ON CONFLICT(submission_id) DO UPDATE SET person_id=excluded.person_id,payload_json=excluded.payload_json,received_at=excluded.received_at`, s.ID, s.PersonID, s.Payload, s.ReceivedAt); err != nil {
			return err
		}
	}
	return q.Exec(ctx, `DELETE FROM members_submissions_mirror WHERE person_id IN (SELECT value FROM json_each(?)) AND submission_id NOT IN (SELECT value FROM json_each(?))`, both, jsonList(ids))
}

// moveRecord makes the directory what D1 has, and moves what hangs on the extra member's row first:
// deleting that takes the forms along and clears the builders.
func (q *Queries) moveRecord(ctx context.Context, m MergeMove) error {
	if err := q.saveRecords(ctx, m.both(), m.Submissions, m.Kept); err != nil {
		return err
	}
	for _, query := range []string{
		`UPDATE buildspace_launchpad_people SET member_id=? WHERE member_id=?`,
		`UPDATE member_discord SET person_id=? WHERE person_id=?`,
	} {
		if err := q.Exec(ctx, query, m.Kept.ID, m.WasExtra.ID); err != nil {
			return err
		}
	}
	// A link names the registration by its join date, and the merge can change that of either. One
	// that was made for yet another registration keeps its own date, and stays paused.
	for _, was := range []cloudflare.Person{m.WasKept, m.WasExtra} {
		if err := q.Exec(ctx, `UPDATE officer_links SET person_id=?1, join_date=CASE join_date WHEN ?2 THEN ?3 ELSE join_date END, revision=`+newRevision+`
		 WHERE person_id=?4 AND (person_id<>?1 OR join_date=?2 AND ?2<>?3)`, m.Kept.ID, was.JoinDate, m.Kept.JoinDate, was.ID); err != nil {
			return err
		}
	}
	return q.DeleteMember(ctx, m.WasExtra.ID)
}

// moveAddresses moves the confirmed addresses, and confirms those that neither record has any more:
// the person still has them. One that somebody else's record has too is left alone, and checkOwners
// refuses when that makes it theirs.
func (q *Queries) moveAddresses(ctx context.Context, m MergeMove, record []string) error {
	if err := q.Exec(ctx, `UPDATE member_emails SET person_id=? WHERE person_id=?`, m.Kept.ID, m.WasExtra.ID); err != nil {
		return err
	}
	for _, email := range record {
		if err := q.Exec(ctx, `INSERT INTO member_emails(email,person_id,confirmed_by,confirmed_at)
		 SELECT ?1,?2,(SELECT id FROM users WHERE id=?3),?4 WHERE NOT EXISTS (SELECT 1 FROM members_mirror WHERE ?1 IN (lower(trim(uw_email,char(9,10,13,32))),
		  lower(trim(json_extract(record_json,'$.cs_email'),char(9,10,13,32))),lower(trim(json_extract(record_json,'$.personal_email'),char(9,10,13,32))))) ON CONFLICT DO NOTHING`, email, m.Kept.ID, m.By, m.Now); err != nil {
			return err
		}
	}
	return nil
}

// moveAnswers moves what officers answered about the extra member. Where both members have an answer
// to the same question one stays, and MergeLocal has the other: for a guest, "It's them" before "Not
// them" before an open question; for a pair, the kept member's. An "It's them" whose address is no
// longer confirmed for either is outdated, and comes last.
func (q *Queries) moveAnswers(ctx context.Context, m MergeMove) error {
	const rank = `CASE %.status WHEN 'confirmed' THEN iif(EXISTS (SELECT 1 FROM member_emails c WHERE c.email=%.email AND c.person_id IN (?1,?2)),0,3) WHEN 'rejected' THEN 1 WHEN 'pending' THEN 2 ELSE 3 END`
	kept, extra := strings.ReplaceAll(rank, "%", "k"), strings.ReplaceAll(rank, "%", "e")
	for _, query := range []string{
		`DELETE FROM match_reviews WHERE id IN (SELECT CASE WHEN ` + extra + ` < ` + kept + ` THEN k.id ELSE e.id END
		  FROM match_reviews e JOIN match_reviews k ON k.email=e.email WHERE e.candidate_person_id=?2 AND k.candidate_person_id=?1)`,
		`UPDATE match_reviews SET candidate_person_id=?1 WHERE candidate_person_id=?2`,
		`UPDATE event_guests SET match='none' WHERE match='name_pending' AND attendee_id IN (SELECT a.id FROM attendees a JOIN match_reviews r ON r.email=a.email WHERE r.candidate_person_id=?1)
		  AND NOT EXISTS (SELECT 1 FROM match_reviews r WHERE r.attendee_id=event_guests.attendee_id AND r.status='pending')`,
		`UPDATE OR IGNORE duplicate_dismissals SET b_id=?1 WHERE pair='officer_member' AND b_id=?2`,
		// That these two aren't the same person has just been answered again.
		`DELETE FROM duplicate_dismissals WHERE pair='members' AND a_id=min(?1,?2) AND b_id=max(?1,?2)`,
		`UPDATE OR IGNORE duplicate_dismissals SET a_id=min(?1,CASE a_id WHEN ?2 THEN b_id ELSE a_id END),b_id=max(?1,CASE a_id WHEN ?2 THEN b_id ELSE a_id END)
		  WHERE pair='members' AND ?2 IN (a_id,b_id)`,
		`DELETE FROM duplicate_dismissals WHERE b_id=?2 OR pair='members' AND a_id=?2`,
	} {
		if err := q.Exec(ctx, query, m.Kept.ID, m.WasExtra.ID); err != nil {
			return err
		}
	}
	return nil
}

// moveAlumMark: a mark on either record stays. With two, the kept member's has both notes in full.
func (q *Queries) moveAlumMark(ctx context.Context, m MergeMove) error {
	flags, err := q.MemberFlags(ctx)
	if err != nil {
		return err
	}
	extra, marked := flags[m.WasExtra.ID]
	if !marked {
		return nil
	}
	flag, both := flags[m.Kept.ID]
	if !both {
		flag = extra
		flag.PersonID = m.Kept.ID
	} else if a, b := deref(flag.Note), deref(extra.Note); b != "" && a != b {
		note := strings.TrimPrefix(a+"\n\n"+b, "\n\n")
		flag.Note = &note
	}
	if err := q.SaveMemberFlag(ctx, flag); err != nil {
		return err
	}
	return q.DeleteMemberFlag(ctx, m.WasExtra.ID)
}

// moveVisits moves the extra member's events, joining the two rows where both were at one. A guest
// with an address that was nobody's while both records had it is the kept member now.
func (q *Queries) moveVisits(ctx context.Context, m MergeMove, emails string) error {
	who := AuditEntry{ActorUserID: m.By, CreatedAt: Ms(m.Now)}
	whose, err := q.visitOwners(ctx)
	if err != nil {
		return err
	}
	rows, err := q.guestRows(ctx, `member_id = ?`, m.WasExtra.ID)
	if err != nil {
		return err
	}
	for _, g := range rows {
		var theirs []string
		for _, r := range g.all() {
			theirs = append(theirs, r.Email)
		}
		to := MemberMatch{m.Kept.ID, g.Match}
		if o := whose(g.Email); o.PersonID == m.Kept.ID {
			to.Via = o.Via
		}
		if _, err := q.giveToMember(ctx, g, theirs, to); err != nil {
			return err
		}
	}
	if err := q.Exec(ctx, `UPDATE luma_guests SET member_id=? WHERE member_id=?`, m.Kept.ID, m.WasExtra.ID); err != nil {
		return err
	}
	var guests []attendee
	if err := iter(q.q.QueryContext(ctx, `SELECT `+attendeeCols+` FROM attendees WHERE email IN (SELECT value FROM json_each(?)) ORDER BY email`, emails)).each(func(rows *sql.Rows) error {
		var a attendee
		err := a.scan(rows)
		guests = append(guests, a)
		return err
	}); err != nil {
		return err
	}
	var match *matcher // most merges have no such guest
	for _, a := range guests {
		if o := whose(a.Email); o.PersonID == m.Kept.ID {
			if match == nil {
				if match, err = q.newMatcher(ctx, nil, m.Now); err != nil {
					return err
				}
			}
			if _, err := q.mergeAttendee(ctx, match, a, o, "", who); err != nil {
				return err
			}
		}
	}
	return nil
}

// mergeTrace is what is still known of a merged record: the names and emails of both, as they were.
// It is empty once the member they became was removed and their 30 days are over.
type mergeTrace struct {
	People []cloudflare.Person `json:"people"`
}

func (q *Queries) rememberMerged(ctx context.Context, m MergeMove) error {
	trace := mergeTrace{}
	for _, p := range []cloudflare.Person{m.WasKept, m.WasExtra} {
		trace.People = append(trace.People, cloudflare.Person{ID: p.ID, FirstName: p.FirstName, LastName: p.LastName, PreferredName: p.PreferredName, UWEmail: p.UWEmail, CSEmail: p.CSEmail, PersonalEmail: p.PersonalEmail})
	}
	raw, err := json.Marshal(trace)
	if err != nil {
		return err
	}
	// Records merged into the kept one earlier still became this registration.
	if err := q.Exec(ctx, `UPDATE merged_members SET person_joined=? WHERE person_id=? AND person_joined=?`, m.Kept.JoinDate, m.Kept.ID, m.WasKept.JoinDate); err != nil {
		return err
	}
	// So did those that had become the extra one. An earlier registration of the kept member's own ID
	// can't point at that ID: it stays with the extra one, and is found through the row below.
	if err := q.Exec(ctx, `UPDATE merged_members SET person_id=?1, person_joined=?2 WHERE person_id=?3 AND person_joined=?4 AND old_id<>?1`, m.Kept.ID, m.Kept.JoinDate, m.WasExtra.ID, m.WasExtra.JoinDate); err != nil {
		return err
	}
	return q.Exec(ctx, `INSERT OR REPLACE INTO merged_members(old_id,old_joined,person_id,person_joined,merge_id,merged_at,trace_json) VALUES(?,?,?,?,?,?,?)`,
		m.WasExtra.ID, m.WasExtra.JoinDate, m.Kept.ID, m.Kept.JoinDate, m.ID, m.Now, string(raw))
}
