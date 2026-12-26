package store

import (
	"database/sql"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func (e *peopleEnv) erase(t MemberTrace) *ErasePlan {
	e.t.Helper()
	var p *ErasePlan
	e.write(func(q *Queries) (err error) {
		if t.Others, err = q.OtherEmailHolders(e.ctx, t.PersonID); err != nil {
			return err
		}
		if p, err = q.PlanErase(e.ctx, t); err != nil {
			return err
		}
		if _, err = q.Erase(e.ctx, p, 3000); err != nil {
			return err
		}
		if err = q.DeleteMember(e.ctx, t.PersonID); err != nil {
			return err
		}
		_, err = q.MergeAttendees(e.ctx, AuditEntry{CreatedAt: 3000})
		return err
	})
	return p
}

// anonymous shows a removed address without its random part.
const anonymous = `CASE WHEN email LIKE 'removed-%@removed.invalid' THEN 'erased' ELSE email END`

// A row can hold several registrations of more than one person: only the member's go.
func TestEraseSplitsARowOfTwoPeople(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-ada", "Ada", "Lovell", "ada@uw.example", "house@home.example")
	e.attach("ev-1", guest("ada@uw.example", "Ada Lovell", "g-1", 50), guest("house@home.example", "Ada Lovell", "g-2", 0))
	// The address was a flatmate's all along, and is now on their record.
	e.member("m-ida", "Ida", "Moss", "ida@uw.example", "house@home.example")
	p := e.erase(MemberTrace{PersonID: "m-ada", Own: []string{"ada@uw.example", "house@home.example"}, Names: []string{"Ada Lovell"}})
	// Filed under Ada with Ada's name on both, so both are Ada's.
	if len(p.Visits) != 1 || len(p.Kept) != 0 {
		t.Errorf("plan: %+v %+v", p.Visits, p.Kept)
	}
	e.want("one erased row", []string{"erased|-|-|-|50"}, `SELECT `+anonymous+`, name, member_id, attendee_id, checked_in_at FROM event_guests`)
	e.want("no second address left", []string{"0"}, `SELECT count(*) FROM event_guest_addresses`)
	e.want("both guests are remembered", []string{"g-1", "g-2"}, `SELECT luma_guest_id FROM erased_guests ORDER BY 1`)

	e = newPeopleEnv(t)
	e.member("m-ada", "Ada", "Lovell", "ada@uw.example", "house@home.example")
	e.attach("ev-1", guest("ada@uw.example", "Ada Lovell", "g-1", 50), guest("house@home.example", "Ida Moss", "g-2", 60))
	e.member("m-ida", "Ida", "Moss", "ida@uw.example", "house@home.example")
	p = e.erase(MemberTrace{PersonID: "m-ada", Own: []string{"ada@uw.example", "house@home.example"}, Names: []string{"Ada Lovell"}})
	if len(p.Visits) != 1 || len(p.Kept) != 1 || p.Kept[0].Reason != KeptInUse {
		t.Errorf("plan: %+v %+v", p.Visits, p.Kept)
	}
	e.want("each has their own", []string{"erased|-|-|50", "house@home.example|Ida Moss|m-ida|60"}, `SELECT `+anonymous+`, name, member_id, checked_in_at FROM event_guests ORDER BY checked_in_at`)
	e.want("only Ada is remembered", []string{"g-1"}, `SELECT luma_guest_id FROM erased_guests`)
}

// A guest with their name whom a review said is not them is somebody else, and stays.
func TestEraseLeavesARejectedGuest(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-ada", "Ada", "Lovell", "ada@uw.example", "")
	e.attach("ev-1", guest("al@mail.example", "Ada Lovell", "g-1", 50))
	review := e.rows(`SELECT id FROM match_reviews`)[0]
	e.write(func(q *Queries) error {
		return q.DecideReview(e.ctx, review, false, AuditEntry{ActorUserID: strp("u-priya"), CreatedAt: 2000})
	})
	p := e.erase(MemberTrace{PersonID: "m-ada", Own: []string{"ada@uw.example"}, Names: []string{"Ada Lovell"}})
	if len(p.Visits) != 0 || len(p.Kept) != 0 {
		t.Errorf("plan: %+v %+v", p.Visits, p.Kept)
	}
	e.want("the other Ada", []string{"al@mail.example|Ada Lovell|1"}, `SELECT email, name, attendee_id IS NOT NULL FROM event_guests`)
	if len(p.AuditIDs()) != 1 {
		t.Errorf("the answer names the member: %v", p.AuditIDs())
	}
	e.want("no question left", []string{"0"}, `SELECT count(*) FROM match_reviews`)
}

// An attendee who was the member goes, also one without visits; one who is somebody else too only
// loses the member's name.
func TestEraseCleansUpAttendees(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.attach("ev-1", guest("desk@home.example", "Grace Okafor", "g-1", 50))
	e.attach("ev-2", guest("desk@home.example", "Ada Lovell", "g-2", 50))
	e.exec(`INSERT INTO attendees(id,email,name,first_seen_at,created_at) VALUES('a-old','ada@home.example','Ada Lovell',1,1)`)
	e.exec(`UPDATE attendees SET name='Ada Lovell'`)
	p := e.erase(MemberTrace{PersonID: "m-ada", Own: []string{"ada@uw.example", "ada@home.example"}, Former: []string{"desk@home.example"}, Names: []string{"Ada Lovell"}})
	if len(p.Visits) != 1 || len(p.Kept) != 1 || p.Kept[0].Reason != KeptOtherName {
		t.Errorf("plan: %+v %+v", p.Visits, p.Kept)
	}
	e.want("attendees", []string{"desk@home.example|Grace Okafor"}, `SELECT email, name FROM attendees`)
	e.want("guest rows", []string{"desk@home.example|Grace Okafor", "erased|-"}, `SELECT `+anonymous+`, name FROM event_guests ORDER BY event_id`)
}

// Every answer of an erased guest stays an answer from someone who came, once.
func TestEraseKeepsSurveyMatches(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-ada", "Ada", "Lovell", "ada@uw.example", "ada@home.example")
	e.attach("ev-1", guest("ada@uw.example", "Ada Lovell", "g-1", 50), guest("ada@home.example", "Ada Lovell", "g-2", 0), guest("bo@mail.example", "Bo", "g-3", 50))
	e.exec(`INSERT INTO reflections(id,event_id,email,submitted_at) VALUES('s1','ev-1','ada@uw.example',1),('s2','ev-1','ada@home.example',2),('s3','ev-1','bo@mail.example',3)`)
	counts := func() Counts {
		all, err := e.db.Read().EventCounts(e.ctx, "ev-1")
		if err != nil || all["ev-1"] == nil {
			t.Fatal(all, err)
		}
		return *all["ev-1"]
	}
	before := counts()
	e.erase(MemberTrace{PersonID: "m-ada", Own: []string{"ada@uw.example", "ada@home.example"}, Names: []string{"Ada Lovell"}})
	if after := counts(); !reflect.DeepEqual(after, before) {
		t.Errorf("counts %+v, were %+v", after, before)
	}
	e.want("no answer says whose it was", []string{"erased", "erased", "bo@mail.example"}, `SELECT `+anonymous+` FROM reflections ORDER BY submitted_at`)
	e.want("and they don't share an address", []string{"2"}, `SELECT count(DISTINCT email) FROM reflections WHERE email LIKE 'removed-%'`)
}

// An address that D1 gave them for a while is in no edit, only where visits changed hands.
func TestMemberAuditEmailsFollowTheVisits(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-ida", "Ida", "Moss", "shared@uw.example", "")
	e.attach("ev-1", guest("old@home.example", "Ada Lovell", "g-1", 50), guest("shared@uw.example", "Ada Lovell", "g-2", 50), guest("bo@mail.example", "Bo", "g-3", 50))
	e.member("m-ida", "Ida", "Moss", "ida@uw.example", "")
	e.member("m-ada", "Ada", "Lovell", "shared@uw.example", "old@home.example")
	e.merge()
	e.member("m-ada", "Ada", "Lovell", "ada@uw.example", "")
	got, err := e.db.Read().MemberAuditEmails(e.ctx, "m-ada", 0)
	if err != nil || strings.Join(got, " ") != "old@home.example shared@uw.example" {
		t.Fatalf("emails %v %v", got, err)
	}
	if got, err := e.db.Read().MemberAuditEmails(e.ctx, "m-ida", 0); err != nil || len(got) != 0 {
		t.Fatalf("the other member's: %v %v", got, err)
	}
	// A survey answer has nothing but the address to go by.
	e.exec(`INSERT INTO reflections(id,event_id,email,submitted_at) VALUES('s1','ev-2','old@home.example',1)`)
	e.erase(MemberTrace{PersonID: "m-ada", Own: []string{"ada@uw.example"}, Former: got, Names: []string{"Ada Lovell"}})
	e.want("the answer", []string{"erased"}, `SELECT `+anonymous+` FROM reflections`)
}

func TestErasedGuestsAndHostsStayAway(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.exec(`INSERT INTO erased_guests(luma_guest_id) VALUES('g-1')`)
	e.exec(`INSERT INTO erased_hosts(event_id,host_id) VALUES('ev-1','h-1')`)
	res := e.attach("ev-1", guest("ada@uw.example", "Ada Lovell", "g-1", 50), guest("bo@mail.example", "Bo", "g-2", 0))
	if res.Erased != 1 || res.AttendeesNew != 1 {
		t.Errorf("result %+v", res)
	}
	e.want("only the other guest", []string{"bo@mail.example"}, `SELECT email FROM event_guests`)
	hosts := []LumaHost{{ID: "h-1", Email: "ada@uw.example", Name: "Ada Lovell"}, {ID: "h-2", Email: "bo@mail.example", Name: "Bo"}}
	for _, ev := range []string{"ev-1", "ev-2"} {
		e.write(func(q *Queries) error { return q.SetLumaHosts(e.ctx, ev, hosts) })
	}
	// The mark is for the event it was on: the same Luma account can host another one.
	e.want("hosts", []string{"ev-1|h-2", "ev-2|h-1", "ev-2|h-2"}, `SELECT event_id, host_id FROM event_luma_hosts ORDER BY 1, 2`)
}

// While a removal can be undone its history waits; once it can't, the address decides.
func TestMoveMisplacedWaitsForUndo(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-ada", "Ada", "Lovell", "ada@uw.example", "")
	e.attach("ev-1", guest("ada@uw.example", "Ada Lovell", "g-1", 50))
	e.write(func(q *Queries) error {
		if err := q.SaveMemberStatus(e.ctx, MemberStatus{PersonID: "m-ada", State: MemberRemoved, RemovedAt: 1, UndoUntil: 2000, Snapshot: `{"person":{"person_id":"m-ada","first_name":"Ada","last_name":"Lovell","uw_email":"ada@uw.example"},"submissions":[]}`}); err != nil {
			return err
		}
		return q.DeleteMember(e.ctx, "m-ada")
	})
	e.member("m-new", "Ada", "Lovell", "ada@uw.example", "")
	e.merge()
	e.want("during the 30 days", []string{"m-ada"}, `SELECT member_id FROM event_guests`)
	e.write(func(q *Queries) error { _, err := q.ExpireRemovedMembers(e.ctx, 3000); return err })
	e.merge()
	e.want("after them", []string{"m-new"}, `SELECT member_id FROM event_guests`)
}

// A visit that may be another removed member's is kept, and the plan names it.
func TestErasePlanNamesSomeoneElsesRemovedMember(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-ada", "Ada", "Lovell", "ada@uw.example", "")
	e.attach("ev-1", guest("ada@uw.example", "", "g-1", 50))
	e.write(func(q *Queries) error {
		return q.SaveMemberStatus(e.ctx, MemberStatus{PersonID: "m-old", State: MemberRemoved, RemovedAt: 1, UndoUntil: 2000, Snapshot: `{"person":{"person_id":"m-old","first_name":"Ada","last_name":"Lovell","uw_email":"ada@uw.example"},"submissions":[]}`})
	})
	p := e.erase(MemberTrace{PersonID: "m-ada", Own: []string{"ada@uw.example"}, Names: []string{"Ada Lovell"}})
	if len(p.Visits) != 0 || len(p.Kept) != 1 || p.Kept[0].Reason != KeptRemoval {
		t.Errorf("plan: %+v %+v", p.Visits, p.Kept)
	}
	if got := e.rows(`SELECT email FROM event_guests`)[0]; strings.HasPrefix(got, "removed-") {
		t.Error("erased a visit that can be the other removal's")
	}
}

// Random lists, address swaps on Luma and edits of three members who share addresses. Whatever the
// order, Delete loses nobody else's registration without showing it, and leaves nothing of the
// deleted member that it doesn't name.
func TestEraseRandomHistories(t *testing.T) {
	t.Parallel()
	type reg struct{ event, email, name string }
	for seed := range uint64(25) {
		rnd := rand.New(rand.NewPCG(seed, 7))
		e := newPeopleEnv(t)
		pool := []string{"s1@mail.example", "s2@mail.example", "s3@mail.example", "x@mail.example", ""}
		people := [][3]string{{"m-ada", "Ada", "Lovell"}, {"m-ida", "Ida", "Moss"}, {"m-bo", "Bo", "Ferrow"}}
		adas := map[string]bool{}
		personal := make([]string, len(people))
		save := func(i int) {
			personal[i] = pool[rnd.IntN(len(pool))]
			if i == 0 && personal[i] != "" {
				adas[personal[i]] = true
			}
			e.member(people[i][0], people[i][1], people[i][2], people[i][0]+"@uw.example", personal[i])
		}
		for i := range people {
			save(i)
		}
		for range 12 {
			switch rnd.IntN(5) {
			case 0:
				save(rnd.IntN(len(people)))
				e.merge()
			case 1:
				e.exec(`INSERT INTO reflections(id,event_id,email,submitted_at) VALUES(?,?,?,1) ON CONFLICT DO NOTHING`, fmt.Sprint("s", rnd.Int()), fmt.Sprint("ev-", 1+rnd.IntN(3)), pool[rnd.IntN(4)])
			default:
				p, email := people[rnd.IntN(len(people))], pool[rnd.IntN(4)]
				if rnd.IntN(3) == 0 {
					email = p[0] + "@uw.example"
				}
				name := p[1] + " " + p[2]
				if rnd.IntN(6) == 0 {
					name = ""
				}
				e.attach(fmt.Sprint("ev-", 1+rnd.IntN(3)), guest(email, name, fmt.Sprint("g-", rnd.IntN(9)), int64(rnd.IntN(2)*50)))
			}
		}
		regs := func() map[reg]bool {
			out := map[reg]bool{}
			for _, q := range []string{`SELECT event_id,email,coalesce(name,'') FROM event_guests g WHERE email NOT LIKE 'removed-%' AND NOT EXISTS (SELECT 1 FROM event_guest_addresses a WHERE a.guest_row_id=g.id AND a.former=0)`,
				`SELECT g.event_id,a.email,coalesce(a.name,'') FROM event_guest_addresses a JOIN event_guests g ON g.id=a.guest_row_id WHERE a.former=0`} {
				if err := iter(e.db.R.Query(q)).each(func(r *sql.Rows) error {
					var x reg
					err := r.Scan(&x.event, &x.email, &x.name)
					out[x] = true
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			return out
		}
		before := regs()

		trace := MemberTrace{PersonID: "m-ada", Own: []string{"m-ada@uw.example"}, Names: []string{"Ada Lovell"}}
		if personal[0] != "" {
			trace.Own = append(trace.Own, personal[0])
		}
		for a := range adas {
			trace.Former = append(trace.Former, a)
		}
		p := e.erase(trace)
		shown := func(x reg) bool {
			return slices.ContainsFunc(p.Visits, func(v ErasedVisit) bool {
				return v.EventID != nil && *v.EventID == x.event && slices.Contains(v.Emails, x.email) && (x.name == "" || slices.Contains(v.Names, x.name)) && (x.name == "" || x.name == "Ada Lovell" || v.OtherName)
			})
		}
		after := regs()
		for x := range before {
			if !after[x] && !after[reg{x.event, x.email, ""}] && !shown(x) {
				t.Errorf("seed %d: lost %+v, not on the list", seed, x)
			}
			if !after[x] && x.name != "" && x.name != "Ada Lovell" && x.email != "m-ada@uw.example" && x.email != personal[0] {
				t.Errorf("seed %d: erased %+v", seed, x)
			}
		}
		for x := range after {
			if x.name == "Ada Lovell" && !slices.ContainsFunc(p.Kept, func(k KeptVisits) bool { return k.Email == x.email }) {
				t.Errorf("seed %d: left %+v without saying so", seed, x)
			}
		}
		e.want(fmt.Sprint("seed ", seed, ": rows of nobody"), []string{"0"}, `SELECT count(*) FROM event_guests g WHERE member_id='m-ada' OR member_id IS NULL AND attendee_id IS NULL AND email NOT LIKE 'removed-%'
			OR attendee_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM attendees a WHERE a.id=g.attendee_id)`)
		// Unless it stays because another member's name is on it, and the list says so.
		if slices.ContainsFunc(p.Kept, func(k KeptVisits) bool { return k.Email == "m-ada@uw.example" && k.Reason == KeptOtherName }) {
			continue
		}
		e.want(fmt.Sprint("seed ", seed, ": own address"), []string{"0"}, `SELECT (SELECT count(*) FROM event_guests WHERE email='m-ada@uw.example') + (SELECT count(*) FROM event_guest_addresses WHERE email='m-ada@uw.example')
			+ (SELECT count(*) FROM attendees WHERE email='m-ada@uw.example') + (SELECT count(*) FROM reflections WHERE email='m-ada@uw.example')`)
		if t.Failed() {
			return
		}
	}
}

func strp(s string) *string { return &s }
