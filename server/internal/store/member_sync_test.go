package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"officerdashboard/internal/cloudflare"
)

// replaceMembersPlainly is ReplaceMembers as it was when it wrote every row on every sync. What the
// sync leaves behind must stay what this leaves behind.
func (q *Queries) replaceMembersPlainly(ctx context.Context, people []cloudflare.Person, submissions []cloudflare.Submission, now int64) error {
	held, err := q.clearSubmissionsPlainly(ctx)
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

// clearSubmissionsPlainly empties the submissions mirror, apart from the members it returns: those of an
// unsettled merge.
func (q *Queries) clearSubmissionsPlainly(ctx context.Context) (held []string, err error) {
	if held, err = q.unsettledMembers(ctx); err != nil {
		return nil, err
	}
	ids, err := json.Marshal(held)
	if err != nil {
		return nil, err
	}
	return held, q.Exec(ctx, `DELETE FROM members_submissions_mirror WHERE person_id NOT IN (SELECT value FROM json_each(?))`, string(ids))
}

// mirrorTables is everything a sync may change. The time and the revision of a link are left out:
// they are the clock's and random.
var mirrorTables = []string{
	`SELECT * FROM members_mirror ORDER BY person_id`,
	`SELECT * FROM members_submissions_mirror ORDER BY submission_id`,
	`SELECT * FROM member_status ORDER BY person_id`,
	`SELECT * FROM members_generation`,
	`SELECT * FROM officer_links_check`,
	`SELECT user_id,person_id,join_date,paused FROM officer_links ORDER BY user_id`,
	`SELECT * FROM officer_link_changes ORDER BY user_id`,
	builderLinks,
	`SELECT * FROM cloudflare_sync_state ORDER BY kind`,
}

// syncPair is two databases that get the same made-up syncs.
type syncPair struct {
	t                 *testing.T
	rnd               *rand.Rand
	envs              [2]*peopleEnv
	people            []cloudflare.Person
	forms             []cloudflare.Submission
	failed, unchanged int
}

func (s *syncPair) run(fn func(q *Queries) error) {
	s.t.Helper()
	for _, e := range s.envs {
		e.write(fn)
	}
}

func (s *syncPair) member(i int) cloudflare.Person {
	uw, about := fmt.Sprintf("net%d@uw.edu", i), fmt.Sprintf(`{"why":"<b>&%d\u2028"}`, s.rnd.IntN(2))
	p := cloudflare.Person{ID: fmt.Sprint("m-", i), FirstName: fmt.Sprint("Zoë", s.rnd.IntN(3)), LastName: "O'Last", UWEmail: &uw, Demographics: &about,
		JoinDate: fmt.Sprintf("2026-01-0%d", 1+s.rnd.IntN(4)/3), HasBeenOfficer: s.rnd.IntN(8) / 7}
	for _, field := range []**string{&p.Major, &p.GradYear, &p.Campus, &p.PersonalEmail} {
		if v := []string{"", "A"}; s.rnd.IntN(3) > 0 {
			*field = &v[s.rnd.IntN(2)]
		}
	}
	return p
}

func (s *syncPair) form(id, person int) cloudflare.Submission {
	return cloudflare.Submission{ID: fmt.Sprint("s-", id), PersonID: fmt.Sprint("m-", person), Payload: fmt.Sprintf(`{"n":%d}`, s.rnd.IntN(2)), ReceivedAt: "2026-01-02"}
}

// remove gives a member a removal in any state, or ends one.
func (s *syncPair) remove(at int) {
	state := []string{MemberRemoving, MemberRemoved, MemberRestored, MemberExpired, ""}[s.rnd.IntN(5)]
	person, _ := json.Marshal(s.people[at])
	snapshot, _ := json.Marshal(cloudflare.MemberRecord{Person: person})
	if state == MemberExpired {
		snapshot = []byte("{}")
	}
	s.run(func(q *Queries) error {
		if state == "" {
			return q.Exec(context.Background(), `DELETE FROM member_status WHERE person_id=?`, s.people[at].ID)
		}
		return q.SaveMemberStatus(context.Background(), MemberStatus{PersonID: s.people[at].ID, State: state, RemovedAt: 1, UndoUntil: 1 << 40, Snapshot: string(snapshot)})
	})
}

// merge starts or ends a merge.
func (s *syncPair) merge(at int) {
	s.run(func(q *Queries) error {
		return q.Exec(context.Background(), `INSERT INTO member_merges(id,kept_id,extra_id,state,started_at,undo_until,plan_json,local_json) VALUES('mg',?,?,'merging',1,1,'{}','{}')
			ON CONFLICT(id) DO UPDATE SET state=CASE state WHEN 'merging' THEN 'merged' ELSE 'merging' END`, s.people[at].ID, s.people[(at+1)%20].ID)
	})
}

// officer is what an officer does here between syncs.
func (s *syncPair) officer(at, round int) {
	s.run(func(q *Queries) error {
		if err := q.Exec(context.Background(), `INSERT INTO users(id,discord_id,name,role,is_owner,active,school_email) VALUES(?1,?1,?1,'officer',0,1,?2)`, fmt.Sprint("u-", round), fmt.Sprintf("net%d@uw.edu", at)); err != nil {
			return err
		}
		return q.Exec(context.Background(), `INSERT INTO officer_links(user_id,person_id,join_date,linked_at,revision) VALUES(?1,?2,?3,1,'r') ON CONFLICT DO NOTHING`, fmt.Sprint("u-", round), s.people[at].ID, s.people[at].JoinDate)
	})
	s.run(func(q *Queries) error {
		return q.Exec(context.Background(), `UPDATE buildspace_launchpad_people SET member_id=?1 WHERE id='b-'||?1 AND EXISTS (SELECT 1 FROM members_mirror WHERE person_id=?1)`, s.people[at].ID)
	})
}

// next is what D1 has in the next sync.
func (s *syncPair) next(round int) ([]cloudflare.Person, []cloudflare.Submission) {
	list, papers := slices.Clone(s.people), slices.Clone(s.forms)
	at := s.rnd.IntN(len(list))
	switch s.rnd.IntN(12) {
	case 0, 1: // the usual sync
		s.unchanged++
	case 2:
		list[at] = s.member(at)
		s.people = list
	case 3: // only a field that is nowhere but in the record
		about := fmt.Sprintf(`{"why":"round %d"}`, round)
		list[at].Demographics = &about
		s.people = list
	case 4: // gone for this sync, and back in the next one
		list, papers = slices.Delete(list, at, at+1), slices.Delete(papers, at, at+1)
	case 5: // a removal in any state, or the end of one
		s.remove(at)
	case 6: // a merge starts or ends
		s.merge(at)
	case 7: // a form changes hands
		papers[at] = s.form(at, s.rnd.IntN(20))
		s.forms = papers
	case 8: // a form of nobody listed: the sync fails
		list = slices.Delete(list, at, at+1)
	case 9: // the same ID twice: the last one counts
		list, papers = append(list, s.member(at)), append(papers, s.form(at, at))
	case 10:
		papers[at].Payload = "not JSON"
	case 11: // what an officer does here meanwhile
		s.officer(at, round)
	}
	return list, papers
}

// sync runs one sync both ways and compares what they leave.
func (s *syncPair) sync(round int) {
	s.t.Helper()
	ctx := context.Background()
	list, papers := s.next(round)
	got := s.envs[0].db.Write(ctx, func(q *Queries) error { return q.ReplaceMembers(ctx, list, papers, int64(round)) })
	want := s.envs[1].db.Write(ctx, func(q *Queries) error { return q.replaceMembersPlainly(ctx, list, papers, int64(round)) })
	if fmt.Sprint(got) != fmt.Sprint(want) {
		s.t.Fatalf("round %d: error %v, want %v", round, got, want)
	}
	if want != nil {
		s.failed++
	}
	for _, table := range mirrorTables {
		if got, want := s.envs[0].rows(table), s.envs[1].rows(table); !reflect.DeepEqual(got, want) {
			s.t.Fatalf("round %d: %s\n got %q\nwant %q", round, table, got, want)
		}
	}
}

// TestReplaceMembersLeavesWhatRewritingEveryRowDid runs the same made-up syncs through both on two
// databases: members who are new, unchanged, edited, gone and back, removals in every state, an
// unsettled merge, forms that change hands, IDs listed twice, and syncs that must fail.
func TestReplaceMembersLeavesWhatRewritingEveryRowDid(t *testing.T) {
	t.Parallel()
	for seed := range uint64(12) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			s := &syncPair{t: t, rnd: rand.New(rand.NewPCG(seed, 7)), envs: [2]*peopleEnv{newPeopleEnv(t), newPeopleEnv(t)}}
			for _, e := range s.envs {
				e.linkBuilders("m-0", "m-1", "m-2", "m-3", "m-4", "m-5", "m-6", "m-7")
			}
			for i := range 20 {
				s.people, s.forms = append(s.people, s.member(i)), append(s.forms, s.form(i, i))
			}
			for round := range 40 {
				s.sync(round)
			}
			if s.failed == 0 || s.unchanged == 0 {
				t.Fatalf("%d syncs failed and %d changed nothing: the test must have both", s.failed, s.unchanged)
			}
		})
	}
}
