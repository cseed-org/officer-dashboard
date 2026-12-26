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

// TestReplaceMembersLeavesWhatRewritingEveryRowDid runs the same made-up syncs through both on two
// databases: members who are new, unchanged, edited, gone and back, removals in every state, an
// unsettled merge, forms that change hands, IDs listed twice, and syncs that must fail.
func TestReplaceMembersLeavesWhatRewritingEveryRowDid(t *testing.T) {
	t.Parallel()
	for seed := range uint64(12) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			rnd := rand.New(rand.NewPCG(seed, 7))
			envs := [2]*peopleEnv{newPeopleEnv(t), newPeopleEnv(t)}
			run := func(fn func(q *Queries) error) {
				t.Helper()
				for _, e := range envs {
					e.write(fn)
				}
			}
			for _, e := range envs {
				e.linkBuilders("m-0", "m-1", "m-2", "m-3", "m-4", "m-5", "m-6", "m-7")
			}
			ctx := context.Background()
			member := func(i int) cloudflare.Person {
				uw, about := fmt.Sprintf("net%d@uw.edu", i), fmt.Sprintf(`{"why":"<b>&%d\u2028"}`, rnd.IntN(2))
				p := cloudflare.Person{ID: fmt.Sprint("m-", i), FirstName: fmt.Sprint("Zoë", rnd.IntN(3)), LastName: "O'Last", UWEmail: &uw, Demographics: &about,
					JoinDate: fmt.Sprintf("2026-01-0%d", 1+rnd.IntN(4)/3), HasBeenOfficer: rnd.IntN(8) / 7}
				for _, field := range []**string{&p.Major, &p.GradYear, &p.Campus, &p.PersonalEmail} {
					if v := []string{"", "A"}; rnd.IntN(3) > 0 {
						*field = &v[rnd.IntN(2)]
					}
				}
				return p
			}
			form := func(id, person int) cloudflare.Submission {
				return cloudflare.Submission{ID: fmt.Sprint("s-", id), PersonID: fmt.Sprint("m-", person), Payload: fmt.Sprintf(`{"n":%d}`, rnd.IntN(2)), ReceivedAt: "2026-01-02"}
			}
			people, forms := []cloudflare.Person{}, []cloudflare.Submission{}
			for i := range 20 {
				people, forms = append(people, member(i)), append(forms, form(i, i))
			}
			failed, unchanged := 0, 0
			for round := range 40 {
				list, papers := slices.Clone(people), slices.Clone(forms)
				at := rnd.IntN(len(list))
				switch rnd.IntN(12) {
				case 0, 1: // the usual sync
					unchanged++
				case 2:
					list[at] = member(at)
					people = list
				case 3: // only a field that is nowhere but in the record
					about := fmt.Sprintf(`{"why":"round %d"}`, round)
					list[at].Demographics = &about
					people = list
				case 4: // gone for this sync, and back in the next one
					list, papers = slices.Delete(list, at, at+1), slices.Delete(papers, at, at+1)
				case 5: // a removal in any state, or the end of one
					state := []string{MemberRemoving, MemberRemoved, MemberRestored, MemberExpired, ""}[rnd.IntN(5)]
					person, _ := json.Marshal(people[at])
					snapshot, _ := json.Marshal(cloudflare.MemberRecord{Person: person})
					if state == MemberExpired {
						snapshot = []byte("{}")
					}
					run(func(q *Queries) error {
						if state == "" {
							return q.Exec(ctx, `DELETE FROM member_status WHERE person_id=?`, people[at].ID)
						}
						return q.SaveMemberStatus(ctx, MemberStatus{PersonID: people[at].ID, State: state, RemovedAt: 1, UndoUntil: 1 << 40, Snapshot: string(snapshot)})
					})
				case 6: // a merge starts or ends
					run(func(q *Queries) error {
						return q.Exec(ctx, `INSERT INTO member_merges(id,kept_id,extra_id,state,started_at,undo_until,plan_json,local_json) VALUES('mg',?,?,'merging',1,1,'{}','{}')
							ON CONFLICT(id) DO UPDATE SET state=CASE state WHEN 'merging' THEN 'merged' ELSE 'merging' END`, people[at].ID, people[(at+1)%20].ID)
					})
				case 7: // a form changes hands
					papers[at] = form(at, rnd.IntN(20))
					forms = papers
				case 8: // a form of nobody listed: the sync fails
					list = slices.Delete(list, at, at+1)
				case 9: // the same ID twice: the last one counts
					list, papers = append(list, member(at)), append(papers, form(at, at))
				case 10:
					papers[at].Payload = "not JSON"
				case 11: // what an officer does here meanwhile
					run(func(q *Queries) error {
						if err := q.Exec(ctx, `INSERT INTO users(id,discord_id,name,role,is_owner,active,school_email) VALUES(?1,?1,?1,'officer',0,1,?2)`, fmt.Sprint("u-", round), fmt.Sprintf("net%d@uw.edu", at)); err != nil {
							return err
						}
						return q.Exec(ctx, `INSERT INTO officer_links(user_id,person_id,join_date,linked_at,revision) VALUES(?1,?2,?3,1,'r') ON CONFLICT DO NOTHING`, fmt.Sprint("u-", round), people[at].ID, people[at].JoinDate)
					})
					run(func(q *Queries) error {
						return q.Exec(ctx, `UPDATE buildspace_launchpad_people SET member_id=?1 WHERE id='b-'||?1 AND EXISTS (SELECT 1 FROM members_mirror WHERE person_id=?1)`, people[at].ID)
					})
				}
				got := envs[0].db.Write(ctx, func(q *Queries) error { return q.ReplaceMembers(ctx, list, papers, int64(round)) })
				want := envs[1].db.Write(ctx, func(q *Queries) error { return q.replaceMembersPlainly(ctx, list, papers, int64(round)) })
				if fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("round %d: error %v, want %v", round, got, want)
				}
				if want != nil {
					failed++
				}
				for _, table := range mirrorTables {
					if got, want := envs[0].rows(table), envs[1].rows(table); !reflect.DeepEqual(got, want) {
						t.Fatalf("round %d: %s\n got %q\nwant %q", round, table, got, want)
					}
				}
			}
			if failed == 0 || unchanged == 0 {
				t.Fatalf("%d syncs failed and %d changed nothing: the test must have both", failed, unchanged)
			}
		})
	}
}
