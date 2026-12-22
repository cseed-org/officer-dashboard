package store

import (
	"context"
	"officerdashboard/internal/cloudflare"
	"testing"
	"time"
)

func TestMemberSignupISOCountsAndSearch(t *testing.T) {
	t.Parallel()
	db, err := OpenReady(t.TempDir() + "/members.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	personal := "ada@example.org"
	cs := "ada@cs.washington.example"
	err = db.Write(ctx, func(q *Queries) error {
		for _, p := range []cloudflare.Person{{ID: "today", FirstName: "Áda", LastName: "Member", JoinDate: "2026-11-01T10:00:00Z", CSEmail: &cs, PersonalEmail: &personal}, {ID: "future", FirstName: "Future", LastName: "Member", JoinDate: "2026-11-02T10:00:00Z"}, {ID: "old", FirstName: "Old", LastName: "Member", JoinDate: "2026-01-01T10:00:00Z"}} {
			if e := q.SaveMember(ctx, p); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	counts, err := db.Read().MemberSignupCounts(ctx, at)
	if err != nil || counts["today"] != 1 || counts["last7Days"] != 1 || counts["last30Days"] != 1 || counts["members"] != 3 {
		t.Fatalf("counts %v %v", counts, err)
	}
	for _, needle := range []string{"ÁDA", "ada@example.org", "ada@cs.washington.example"} {
		_, n, e := db.Read().Members(ctx, MemberFilter{Search: needle, Limit: 25})
		if e != nil || n != 1 {
			t.Errorf("search %q total=%d err=%v", needle, n, e)
		}
	}
	_, n, err := db.Read().Members(ctx, MemberFilter{Search: "%' OR 1=1 --", Limit: 25})
	if err != nil || n != 0 {
		t.Fatalf("literal search total=%d err=%v", n, err)
	}
}

const builderLinks = `SELECT id, member_id FROM buildspace_launchpad_people ORDER BY id`

// linkBuilders adds a member and a builder linked to them for each ID.
func (e *peopleEnv) linkBuilders(ids ...string) {
	e.t.Helper()
	e.exec(`INSERT INTO buildspace_launchpad_cohorts(id,name,starts_on,status,created_at,updated_at) VALUES('c','C','2026-09-01','active',1,1)`)
	e.exec(`INSERT INTO buildspace_launchpad_projects(id,name,track,stage,updated_at,cohort_id) VALUES('p','P','Software','Building',1,'c')`)
	for _, id := range ids {
		e.member(id, "Ada", "Osei", id+"@uw.example", "")
		e.exec(`INSERT INTO buildspace_launchpad_people(id,name,member_id,project_id,joined_on,cohort_id) VALUES('b-'||?1,'B',?1,'p','2026-09-01','c')`, id)
	}
}

func TestReplaceMembersKeepsABuildersMember(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.linkBuilders("m-ada")
	for _, name := range []string{"Ada", "Adaeze"} {
		e.write(func(q *Queries) error {
			return q.ReplaceMembers(e.ctx, []cloudflare.Person{{ID: "m-ada", FirstName: name, LastName: "Osei", JoinDate: "2026-01-01"}}, nil, 1)
		})
		e.want("synced", []string{name}, `SELECT first_name FROM members_mirror`)
		e.want("still linked", []string{"b-m-ada|m-ada"}, builderLinks)
	}
}

func TestReplaceMembersDropsWhoIsNotListed(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.linkBuilders("m-gone", "m-removed", "m-stays")
	e.exec(`INSERT INTO members_submissions_mirror VALUES('s-old','m-stays','{}','2026-01-01')`)
	e.write(func(q *Queries) error {
		return q.SaveMemberStatus(e.ctx, MemberStatus{PersonID: "m-removed", State: MemberRemoved, RemovedAt: 1, UndoUntil: 1 << 40, Snapshot: `{}`})
	})
	generation := func() int64 {
		t.Helper()
		n, err := e.db.Read().MemberGeneration(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	sync := func(people []cloudflare.Person, submissions []cloudflare.Submission) {
		t.Helper()
		before := generation()
		e.write(func(q *Queries) error { return q.ReplaceMembers(e.ctx, people, submissions, 1) })
		if generation() == before {
			t.Error("the list changed and its generation did not")
		}
	}
	sync([]cloudflare.Person{{ID: "m-removed", JoinDate: "2026-01-01"}, {ID: "m-stays", JoinDate: "2026-01-01"}},
		[]cloudflare.Submission{{ID: "s-new", PersonID: "m-stays", Payload: "{}", ReceivedAt: "2026-01-02"}})
	e.want("members", []string{"m-stays"}, `SELECT person_id FROM members_mirror`)
	e.want("links", []string{"b-m-gone|-", "b-m-removed|-", "b-m-stays|m-stays"}, builderLinks)
	e.want("submissions", []string{"s-new"}, `SELECT submission_id FROM members_submissions_mirror`)

	sync(nil, nil)
	e.want("an empty list", []string{"0|0"}, `SELECT (SELECT count(*) FROM members_mirror), (SELECT count(*) FROM members_submissions_mirror)`)
	e.want("no links", []string{"b-m-gone|-", "b-m-removed|-", "b-m-stays|-"}, builderLinks)
}
