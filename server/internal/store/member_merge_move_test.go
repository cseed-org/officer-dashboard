package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/cloudflare"
)

// The inventory of what a member merge does to everything the dashboard has about the two members:
// one subtest per row of it. m-kept and m-extra are one person, m-third is somebody else.

type moveLab struct {
	*peopleEnv
	move MergeMove
}

func person(id, uw, cs, personal, joined string) cloudflare.Person {
	opt := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	return cloudflare.Person{ID: id, FirstName: "Rowan", LastName: "Vale", UWEmail: opt(uw), CSEmail: opt(cs), PersonalEmail: opt(personal), JoinDate: joined}
}

// newMoveLab has the two records, which share a personal address, and a merge that takes the extra
// one's UW address and join date.
func newMoveLab(t *testing.T) *moveLab {
	t.Helper()
	l := &moveLab{peopleEnv: newPeopleEnv(t)}
	l.move = MergeMove{ID: "op-1", By: ptr("u-priya"), Now: 5000,
		WasKept:  person("m-kept", "rowan@uw.example", "", "shared@home.example", "2026-02-03"),
		WasExtra: person("m-extra", " Vale@uw.example", "vale@cs.example", "shared@home.example", "2025-10-01"),
		Kept:     person("m-kept", " Vale@uw.example", "", "shared@home.example", "2025-10-01"),
	}
	l.write(func(q *Queries) error {
		return errors.Join(q.SaveMember(l.ctx, l.move.WasKept), q.SaveMember(l.ctx, l.move.WasExtra))
	})
	l.memberCS("m-third", "Ida", "Moss", "ida@uw.example", "", "", "2026-01-01")
	return l
}

func (l *moveLab) officer(id string) {
	l.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,email) VALUES(?1,?1,?1,'officer',0,1,?1||'@desk.example')`, id)
}

func (l *moveLab) link(user, member string) {
	l.t.Helper()
	l.write(func(q *Queries) error { _, err := q.SaveOfficerLink(l.ctx, user, member, nil, 1); return err })
}

func ptr[T any](v T) *T { return &v }

func (l *moveLab) try() (out MergeLocal, err error) {
	return out, l.db.Write(l.ctx, func(q *Queries) error {
		return q.Trial(l.ctx, func() (err error) { out, err = q.MoveMerged(l.ctx, l.move); return err })
	})
}

// moved makes the merge, after a trial that has to leave no trace.
func (l *moveLab) moved() (out MergeLocal) {
	l.t.Helper()
	l.write(func(*Queries) error { return nil }) // settles what the test's own SQL left to check
	before := l.dump()
	forecast, err := l.try()
	if err != nil {
		l.t.Fatal(err)
	}
	if after := l.dump(); after != before {
		l.t.Fatalf("the trial left something:\n%s\nwas\n%s", after, before)
	}
	l.write(func(q *Queries) (err error) { out, err = q.MoveMerged(l.ctx, l.move); return err })
	if !reflect.DeepEqual(steady(l.t, forecast), steady(l.t, out)) {
		l.t.Errorf("the trial said\n%v\nand it was\n%v", steady(l.t, forecast), steady(l.t, out))
	}
	// The next sync finds nothing left to do.
	settled := l.rows(`SELECT id, member_id, attendee_id, email FROM event_guests ORDER BY id`)
	l.merge()
	l.want("after a sync", settled, `SELECT id, member_id, attendee_id, email FROM event_guests ORDER BY id`)
	return out
}

func (l *moveLab) refused(why string) {
	l.t.Helper()
	l.write(func(*Queries) error { return nil })
	before := l.dump()
	if _, err := l.try(); !errors.Is(err, ErrMergeAffects) {
		l.t.Errorf("%s: %v", why, err)
	}
	if l.dump() != before {
		l.t.Errorf("%s: something changed", why)
	}
}

// dump is every row of every table.
func (l *moveLab) dump() string {
	l.t.Helper()
	var out strings.Builder
	for _, table := range l.rows(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`) {
		rows := l.rows(`SELECT * FROM "` + table + `"`)
		slices.Sort(rows)
		fmt.Fprintln(&out, table, rows)
	}
	return out.String()
}

// steady is what changed without what is random each time.
func steady(t *testing.T, local MergeLocal) map[string]any {
	t.Helper()
	raw, err := json.Marshal(local.Sections)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	for _, end := range out["links"].(map[string]any) {
		for _, link := range end.(map[string]any) {
			delete(link.(map[string]any), "revision")
		}
	}
	return out
}

func TestMergeMovesEverything(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]func(t *testing.T, l *moveLab){
		"the directory and the forms": func(t *testing.T, l *moveLab) {
			l.exec(`INSERT INTO members_submissions_mirror VALUES('f-kept','m-kept','{}','1'),('f-extra','m-extra','{}','2'),('f-gone','m-extra','{}','3'),('f-third','m-third','{}','4')`)
			// f-new came since the last sync, and D1 no longer has f-gone.
			for _, id := range []string{"f-kept", "f-extra", "f-new"} {
				l.move.Submissions = append(l.move.Submissions, cloudflare.Submission{ID: id, PersonID: "m-kept", Payload: `{"now":1}`, ReceivedAt: "5"})
			}
			l.moved()
			l.want("members", []string{"m-kept| Vale@uw.example|2025-10-01", "m-third|ida@uw.example|2026-01-01"}, `SELECT person_id, uw_email, join_date FROM members_mirror ORDER BY 1`)
			l.want("forms", []string{"f-extra|m-kept|{\"now\":1}", "f-kept|m-kept|{\"now\":1}", "f-new|m-kept|{\"now\":1}", "f-third|m-third|{}"}, `SELECT submission_id, person_id, payload_json FROM members_submissions_mirror ORDER BY 1`)
		},
		"confirmed addresses": func(t *testing.T, l *moveLab) {
			l.exec(`INSERT INTO member_emails VALUES('old@mail.example','m-extra','u-priya',7),('ida@mail.example','m-third',NULL,8)`)
			out := l.moved()
			l.want("confirmed", []string{"ida@mail.example|m-third|-|8", "old@mail.example|m-kept|u-priya|7", "rowan@uw.example|m-kept|u-priya|5000", "vale@cs.example|m-kept|u-priya|5000"}, `SELECT * FROM member_emails ORDER BY 1`)
			s := out.Sections["confirmed"]
			if string(s.Original["old@mail.example"]) != `{"member":"m-extra","by":"u-priya","at":7}` || string(s.Original["rowan@uw.example"]) != "null" || len(s.Original) != 3 {
				t.Errorf("saved %s", s.Original)
			}
		},
		"events": func(t *testing.T, l *moveLab) {
			l.attach("ev-1", guest("rowan@uw.example", "Rowan Vale", "g-1", 0))
			l.attach("ev-1", guest("vale@uw.example", "Rowan Vale", "g-2", 60), guest("vale@cs.example", "Rowan Vale", "g-3", 0))
			l.attach("ev-2", guest("vale@uw.example", "Rowan Vale", "g-4", 70))
			l.attach("ev-3", guest("ida@uw.example", "Ida Moss", "g-5", 0))
			ids := l.rows(`SELECT id FROM event_guests WHERE event_id='ev-1' ORDER BY email`)
			out := l.moved()
			l.want("rows", []string{"ev-1|rowan@uw.example|m-kept|60", "ev-2|vale@uw.example|m-kept|70", "ev-3|ida@uw.example|m-third|-"}, `SELECT event_id, email, member_id, checked_in_at FROM event_guests ORDER BY 1`)
			l.want("registrations", []string{"rowan@uw.example|g-1|-", "vale@cs.example|g-3|-", "vale@uw.example|g-2|60"}, `SELECT email, luma_guest_id, checked_in_at FROM event_guest_addresses ORDER BY 1`)
			l.want("events", []string{"2|2"}, `SELECT count(*), sum(attended) FROM person_events WHERE person_id='m-kept'`)
			// Both parts of the joined row say whose they were, with every registration.
			for _, id := range ids {
				var was struct {
					EventID, MemberID string
					Registrations     []struct{ Email, LumaGuestID string }
				}
				if err := json.Unmarshal(out.Sections["guests"].Original[id], &was); err != nil {
					t.Fatal(err)
				}
				if was.EventID != "ev-1" || was.MemberID == "m-extra" && len(was.Registrations) != 2 || was.MemberID != "m-extra" && was.MemberID != "m-kept" {
					t.Errorf("saved %+v", was)
				}
			}
		},
		"visits the merge leaves as they are": func(t *testing.T, l *moveLab) {
			l.attach("ev-1", guest("rowan@uw.example", "Rowan Vale", "g-1", 60))
			l.attach("ev-1", guest("ida@uw.example", "Ida Moss", "g-2", 60))
			id := l.rows(`SELECT id FROM event_guests WHERE member_id='m-kept'`)[0]
			s := l.moved().Sections["guests"]
			// Undo has to know that this one was the kept member's, whatever its address is by then.
			if len(s.Original) != 1 || !strings.Contains(string(s.Original[id]), `"m-kept"`) || string(s.Original[id]) != string(s.Intended[id]) {
				t.Errorf("saved %s", s.Original)
			}
		},
		"an old visit of a member who was removed": func(t *testing.T, l *moveLab) {
			l.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('m-gone','removed',1,9,'{"person":{"person_id":"m-gone","first_name":"Ana","last_name":"Reed","uw_email":"rowan@uw.example"},"submissions":[]}')`)
			l.exec(`INSERT INTO event_guests(id,event_id,email,member_id,match) VALUES('g','ev-1','rowan@uw.example','m-gone','email')`)
			l.moved()
			l.want("still theirs", []string{"rowan@uw.example|m-gone|0|email"}, guestOwners, "ev-1")
		},
		"a guest under the address both had": func(t *testing.T, l *moveLab) {
			l.attach("ev-1", guest("shared@home.example", "Rowan Vale", "g-1", 50))
			l.want("nobody's before", []string{"shared@home.example|-|1|none"}, guestOwners, "ev-1")
			guest := l.rows(`SELECT id FROM attendees`)[0]
			out := l.moved()
			l.want("the kept member's", []string{"shared@home.example|m-kept|0|email"}, guestOwners, "ev-1")
			if !strings.Contains(string(out.Sections["attendees"].Original[guest]), "shared@home.example") {
				t.Errorf("the guest isn't saved: %s", out.Sections["attendees"].Original)
			}
		},
		"a guest who was set apart": func(t *testing.T, l *moveLab) {
			l.attach("ev-1", guest("shared@home.example", "Ana Reed", "g-1", 50))
			l.exec(`INSERT INTO guests_apart SELECT id FROM event_guests`)
			l.moved()
			l.want("still a guest", []string{"shared@home.example|-|1|none"}, guestOwners, "ev-1")
			l.want("still apart", []string{"1"}, `SELECT count(*) FROM guests_apart`)
		},
		"questions about guests": func(t *testing.T, l *moveLab) {
			for i, status := range []string{"confirmed", "rejected", "pending", "superseded"} {
				l.exec(`INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,status,created_at) VALUES(?,?,'G','m-extra',?,1)`, "e"+status, fmt.Sprintf("g%d@mail.example", i), status)
				l.exec(`INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,status,created_at) VALUES(?,?,'G','m-kept','rejected',1)`, "k"+status, fmt.Sprintf("g%d@mail.example", i))
			}
			l.exec(`INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,status,created_at) VALUES('alone','x@mail.example','G','m-extra','rejected',1),('ida','g0@mail.example','G','m-third','rejected',1)`)
			l.exec(`INSERT INTO member_emails VALUES('g0@mail.example','m-extra',NULL,1)`)
			// Confirmed once, and the address is no longer confirmed: "Not them" is the newer answer.
			l.exec(`INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,status,created_at) VALUES('eold','old@mail.example','G','m-extra','confirmed',1),('knew','old@mail.example','G','m-kept','rejected',1)`)
			out := l.moved()
			l.want("answers", []string{"alone|m-kept", "econfirmed|m-kept", "ida|m-third", "knew|m-kept", "kpending|m-kept", "krejected|m-kept", "ksuperseded|m-kept"}, `SELECT id, candidate_person_id FROM match_reviews ORDER BY 1`)
			if s := out.Sections["reviews"]; string(s.Intended["kconfirmed"]) != "null" || !strings.Contains(string(s.Original["kconfirmed"]), "rejected") || s.Original["ida"] != nil {
				t.Errorf("saved %s", s.Original)
			}
		},
		"Luma's list": func(t *testing.T, l *moveLab) {
			l.exec(`INSERT INTO luma_guests(event_id,guest_id,email,status,member_id,updated_at) VALUES('ev-1','g-1','vale@uw.example','approved','m-extra',1),('ev-1','g-2','ida@uw.example','approved','m-third',1)`)
			l.moved()
			l.want("guests", []string{"g-1|m-kept", "g-2|m-third"}, `SELECT guest_id, member_id FROM luma_guests ORDER BY 1`)
		},
		"hosted events": func(t *testing.T, l *moveLab) {
			l.exec(`INSERT INTO event_luma_hosts VALUES('ev-1','h-1','vale@cs.example','Rowan Vale')`)
			l.exec(`UPDATE users SET personal_email='vale@uw.example' WHERE id='u-priya'`)
			l.exec(`INSERT INTO event_host_officers(event_id,user_id) VALUES('ev-2','u-priya')`)
			l.moved()
			l.want("hosted", []string{"ev-1|m-kept|1", "ev-2|m-kept|1"}, `SELECT event_id, person_id, hosted FROM person_events ORDER BY 1`)
		},
		"erased guests, surveys and other sources": func(t *testing.T, l *moveLab) {
			l.exec(`INSERT INTO erased_guests VALUES('g-9')`)
			l.exec(`INSERT INTO reflections(id,event_id,email,submitted_at) VALUES('s-1','ev-1','vale@uw.example',1)`)
			before := l.rows(`SELECT * FROM reflections`)
			l.moved()
			l.want("surveys", before, `SELECT * FROM reflections`)
			if res := l.attach("ev-1", guest("vale@uw.example", "Rowan Vale", "g-9", 0)); res.Erased != 1 {
				t.Errorf("an erased guest came back: %+v", res)
			}
		},
		"builders": func(t *testing.T, l *moveLab) {
			l.exec(`INSERT OR IGNORE INTO buildspace_launchpad_cohorts(id,name,starts_on,created_at,updated_at) VALUES('c-1','Test','2026-01-01',1,1)`)
			l.exec(`INSERT INTO buildspace_launchpad_projects(id,name,track,stage,updated_at,cohort_id) VALUES('p-1','Lamp','Software','Building',1,'c-1')`)
			l.exec(`INSERT INTO buildspace_launchpad_people(id,name,member_id,project_id,joined_on,cohort_id) VALUES('b-1','Rowan','m-extra','p-1','2026-01-01','c-1'),('b-2','Ida','m-third','p-1','2026-01-01','c-1')`)
			l.moved()
			l.want("builders", []string{"b-1|m-kept", "b-2|m-third"}, `SELECT id, member_id FROM buildspace_launchpad_people ORDER BY 1`)
		},
		"alum marks": func(t *testing.T, l *moveLab) {
			long := strings.Repeat("n", 500)
			l.exec(`INSERT INTO member_flags VALUES('m-kept',1,'u-priya',?,NULL),('m-extra',2,'u-other','theirs',NULL)`, long)
			l.moved()
			l.want("both notes", []string{"m-kept|1|u-priya|" + long + "\n\ntheirs|-"}, `SELECT * FROM member_flags`)
		},
		"an alum mark on the extra record": func(t *testing.T, l *moveLab) {
			l.exec(`INSERT INTO member_flags VALUES('m-extra',2,'u-priya','theirs',NULL)`)
			l.moved()
			l.want("the mark", []string{"m-kept|2|u-priya|theirs|-"}, `SELECT * FROM member_flags`)
		},
		"officer links": func(t *testing.T, l *moveLab) {
			for _, id := range []string{"u-a", "u-b", "u-c"} {
				l.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,email) VALUES(?1,?1,?1,'officer',0,1,?1||'@desk.example')`, id)
			}
			l.write(func(q *Queries) error {
				_, a := q.SaveOfficerLink(l.ctx, "u-a", "m-kept", nil, 1)
				_, b := q.SaveOfficerLink(l.ctx, "u-b", "m-extra", nil, 1)
				_, c := q.SaveOfficerLink(l.ctx, "u-c", "m-extra", nil, 1)
				return errors.Join(a, b, c)
			})
			l.exec(`UPDATE officer_links SET join_date='2020-01-01',paused='registered_again',paused_at=1 WHERE user_id='u-c'`)
			l.moved()
			// The kept member's own link follows the join date that was picked.
			l.want("links", []string{"u-a|m-kept|2025-10-01|-", "u-b|m-kept|2025-10-01|-", "u-c|m-kept|2020-01-01|registered_again"}, `SELECT user_id, person_id, join_date, paused FROM officer_links ORDER BY 1`)
			l.want("officers", []string{"u-a|m-kept", "u-b|m-kept"}, `SELECT user_id, person_id FROM officer_member ORDER BY 1`)
		},
		"dismissals": func(t *testing.T, l *moveLab) {
			l.exec(`INSERT INTO duplicate_dismissals VALUES('d-1','officer_member','u-priya','m-extra','name',NULL,1),('d-2','officer_member','u-x','m-extra','name',NULL,1),('d-3','officer_member','u-x','m-kept','name',NULL,2),
			 ('d-4','members','m-extra','m-kept','name',NULL,1),('d-5','members','m-extra','m-third','name',NULL,1),('d-6','members','a-first','m-extra','email',NULL,1),
			 ('d-7','members','m-extra','m-z','email',NULL,1),('d-8','members','m-kept','m-z','email',NULL,2),('d-9','members','m-extra','m-z','name',NULL,1)`)
			out := l.moved()
			l.want("answers", []string{"d-1|u-priya|m-kept", "d-3|u-x|m-kept", "d-5|m-kept|m-third", "d-6|a-first|m-kept", "d-8|m-kept|m-z", "d-9|m-kept|m-z"}, `SELECT id, a_id, b_id FROM duplicate_dismissals ORDER BY 1`)
			if s := out.Sections["dismissals"]; string(s.Intended["d-4"]) != "null" || string(s.Intended["d-2"]) != "null" || s.Original["d-3"] != nil {
				t.Errorf("saved %s", s.Original)
			}
		},
		"accounts and what is unchanged": func(t *testing.T, l *moveLab) {
			l.exec(`UPDATE users SET school_email='vale@cs.example' WHERE id='u-priya'`)
			before := l.rows(`SELECT * FROM users ORDER BY id`)
			out := l.moved()
			l.want("accounts", before, `SELECT * FROM users ORDER BY id`)
			if s := out.Sections["accounts"]; len(s.Original) != 1 || s.Original["u-priya"] == nil {
				t.Errorf("matched %s", s.Original)
			}
		},
		"what an ID leads to that became the extra one": func(t *testing.T, l *moveLab) {
			l.exec(`INSERT INTO merged_members VALUES('m-older','2024-01-01','m-extra','2025-10-01','op-0',1,'{}'),('m-other','2024-01-01','m-extra','2020-01-01','op-0',1,'{}'),
			 ('m-kept','2023-01-01','m-extra','2025-10-01','op-0',1,'{}')`)
			l.moved()
			// m-kept's earlier registration can't point at m-kept. It is found through m-extra's own row.
			l.want("old IDs", []string{"m-extra|2025-10-01|m-kept|2025-10-01", "m-kept|2023-01-01|m-extra|2025-10-01", "m-older|2024-01-01|m-kept|2025-10-01", "m-other|2024-01-01|m-extra|2020-01-01"}, `SELECT old_id, old_joined, person_id, person_joined FROM merged_members ORDER BY 1`)
		},
		"what an old ID leads to": func(t *testing.T, l *moveLab) {
			l.exec(`INSERT INTO merged_members VALUES('m-older','2024-01-01','m-kept','2026-02-03','op-0',1,'{}'),('m-other','2024-01-01','m-kept','2020-01-01','op-0',1,'{}')`)
			l.moved()
			l.want("old IDs", []string{"m-extra|2025-10-01|m-kept|2025-10-01|op-1", "m-older|2024-01-01|m-kept|2025-10-01|op-0", "m-other|2024-01-01|m-kept|2020-01-01|op-0"}, `SELECT old_id, old_joined, person_id, person_joined, merge_id FROM merged_members ORDER BY 1`)
			l.want("the trace", []string{"m-kept|Rowan|rowan@uw.example||shared@home.example|", "m-extra|Rowan| Vale@uw.example|vale@cs.example|shared@home.example|"},
				`SELECT json_extract(p.value,'$.person_id'), json_extract(p.value,'$.first_name'), json_extract(p.value,'$.uw_email'), coalesce(json_extract(p.value,'$.cs_email'),''), json_extract(p.value,'$.personal_email'), json_extract(p.value,'$.join_date') FROM merged_members, json_each(trace_json,'$.people') p WHERE old_id='m-extra'`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			row(t, newMoveLab(t))
		})
	}
}

// Nobody else may lose or gain anything.
func TestMergeRefusesWhatIsSomebodyElses(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(l *moveLab){
		"an address that a third record has at a lower rank": func(l *moveLab) {
			l.memberCS("m-third", "Ida", "Moss", "ida@uw.example", "", "rowan@uw.example", "2026-01-01")
		},
		"an address that a third record shares at the same rank": func(l *moveLab) {
			l.memberCS("m-third", "Ida", "Moss", "ida@uw.example", "vale@cs.example", "", "2026-01-01")
		},
		"a picked address that is confirmed for somebody": func(l *moveLab) {
			l.exec(`INSERT INTO member_emails VALUES('new@mail.example','m-third',NULL,1)`)
			l.move.Kept.CSEmail = ptr("new@mail.example")
		},
		"the shared address, confirmed for somebody": func(l *moveLab) {
			l.exec(`INSERT INTO member_emails VALUES('shared@home.example','m-third',NULL,1)`)
		},
		"the shared address, on a removed member's saved copy": func(l *moveLab) {
			l.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('m-gone','removed',1,9,'{"person":{"person_id":"m-gone","first_name":"Ana","last_name":"Reed","personal_email":"shared@home.example"},"submissions":[]}')`)
		},
		"an officer whose addresses would name two members": func(l *moveLab) {
			l.exec(`UPDATE users SET personal_email='shared@home.example', school_email='ida@uw.example' WHERE id='u-priya'`)
		},
		"a link that the merge would put in doubt": func(l *moveLab) {
			l.write(func(q *Queries) error { _, err := q.SaveOfficerLink(l.ctx, "u-priya", "m-third", nil, 1); return err })
			l.exec(`UPDATE users SET personal_email='shared@home.example' WHERE id='u-priya'`)
		},
		"a visit under another member": func(l *moveLab) {
			l.exec(`INSERT INTO event_guests(id,event_id,email,member_id,match) VALUES('g','ev-1','shared@home.example','m-third','alias')`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newMoveLab(t)
			prepare(l)
			l.refused(name)
		})
	}
	// What a third member has that the merge doesn't touch is no obstacle.
	l := newMoveLab(t)
	l.exec(`INSERT INTO member_emails VALUES('ida@mail.example','m-third',NULL,1)`)
	l.attach("ev-1", guest("ida@mail.example", "Ida Moss", "g-1", 0))
	l.moved()
}

// Once D1 has the merge, an address that a third record has too is whose D1's records say, at the
// same rank as the extra record had it and at a lower one. What only the dashboard decides isn't.
func TestMergeAcceptsWhatD1Made(t *testing.T) {
	t.Parallel()
	for _, slot := range []string{"cs", "personal"} {
		l := newMoveLab(t)
		cs, personal := map[string]string{"cs": "vale@cs.example"}[slot], map[string]string{"personal": "vale@cs.example"}[slot]
		l.memberCS("m-new", "Vera", "Lane", "vera@uw.example", cs, personal, "2026-12-01")
		l.officer("u-new")
		l.exec(`UPDATE users SET personal_email='vale@cs.example' WHERE id='u-new'`)
		l.exec(`INSERT INTO event_guests(id,event_id,email,member_id,match) VALUES('g','ev-1','vale@cs.example','m-extra','email')`)
		l.refused(slot)
		l.move.Made = true
		l.write(func(q *Queries) error { _, err := q.MoveMerged(l.ctx, l.move); return err })
		l.want(slot, []string{"m-new"}, `SELECT person_id FROM member_email WHERE email='vale@cs.example'`)
		l.want(slot+": the account", []string{"m-new"}, `SELECT person_id FROM officer_member WHERE user_id='u-new'`)
		l.want(slot+": the merge", []string{"m-kept", "m-new", "m-third"}, `SELECT person_id FROM members_mirror ORDER BY 1`)
	}
	// An officer account can also be the third member's through one address and change through another,
	// that only the two have. With a link to them it is paused, as at a sync.
	for _, linked := range []bool{false, true} {
		l := newMoveLab(t)
		l.officer("u-new")
		l.exec(`UPDATE users SET school_email='vera@uw.example', personal_email='shared@home.example' WHERE id='u-new'`)
		l.memberCS("m-new", "Vera", "Lane", "vera@uw.example", "", "", "2026-12-01")
		if linked {
			l.link("u-new", "m-new")
		}
		l.refused("an account with an address of both")
		l.move.Made = true
		l.write(func(q *Queries) error { _, err := q.MoveMerged(l.ctx, l.move); return err })
		l.want("the shared address", []string{"m-kept"}, `SELECT person_id FROM member_email WHERE email='shared@home.example'`)
	}
	// A removed member's saved copy has the shared address: they signed up and left in the meantime.
	l := newMoveLab(t)
	l.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('m-gone','removed',1,9,'{"person":{"person_id":"m-gone","first_name":"Ana","last_name":"Reed","personal_email":"shared@home.example"},"submissions":[]}')`)
	l.move.Made = true
	l.write(func(q *Queries) error { _, err := q.MoveMerged(l.ctx, l.move); return err })
	// The merge confirms an address that nobody picked, which no sync would do: that still counts for an
	// account, whatever else of it D1 decides.
	l = newMoveLab(t)
	l.officer("u-new")
	l.exec(`UPDATE users SET school_email='vera@uw.example', personal_email='shared@home.example', email='vale@cs.example' WHERE id='u-new'`)
	l.memberCS("m-new", "Vera", "Lane", "vera@uw.example", "vale@cs.example", "", "2026-12-01")
	l.link("u-new", "m-new")
	l.move.Kept.PersonalEmail = nil
	l.move.Made = true
	l.refused("an account that only the dashboard takes away")
	for why, with := range map[string]string{
		"a confirmed address":          `INSERT INTO member_emails VALUES('shared@home.example','m-third',NULL,1)`,
		"a visit under another member": `INSERT INTO event_guests(id,event_id,email,member_id,match) VALUES('g','ev-1','shared@home.example','m-third','alias')`,
	} {
		l := newMoveLab(t)
		l.exec(with)
		l.move.Made = true
		l.refused(why)
	}
}
