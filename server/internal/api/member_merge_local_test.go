package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/store"
)

// The dashboard's own side of a merge, with D1 (cfsync/merge_local.go). What moves is tested row by
// row in store/member_merge_move_test.go.

func (l *mergeLab) visit(id, email string, member any) {
	l.t.Helper()
	l.exec(`INSERT OR IGNORE INTO events(id,name,starts_at,status,created_at,updated_at) VALUES('ev-merge','Test night','2026-10-01T18:00:00-07:00','published',1,1)`)
	l.exec(`INSERT INTO event_guests(id,event_id,email,member_id,match) VALUES(?,'ev-merge',?,?,'email')`, id, email, member)
}

func (l *mergeLab) member(id string) int64 {
	l.t.Helper()
	return l.scalar(`SELECT count(*) FROM members_mirror WHERE person_id=?`, id).(int64)
}

// lostAnswer merges, D1 does all of it, and the answer never comes; then runs first.
func (l *mergeLab) lostAnswer(then func()) {
	l.t.Helper()
	l.once(func(w http.ResponseWriter, body string) {
		l.d1.later(body)
		then()
		dropD1(w, body)
	})
	// The look right after it isn't answered either.
	if err := l.merge(); err != nil && !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
		l.t.Fatal(err)
	}
}

// Guests and forms go on arriving while D1 hasn't answered: they move too, and what was agreed to
// stays as it was.
func TestMergeMovesWhatArrivesMeanwhile(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	l.visit("g-early", "rvale@uw.example", extraID)
	l.lostAnswer(func() {
		l.exec(`INSERT INTO events(id,name,starts_at,status,created_at,updated_at) VALUES('ev-late','Late night','2026-10-02T18:00:00-07:00','published',1,1)`)
		l.exec(`INSERT INTO event_guests(id,event_id,email,member_id,match) VALUES('g-late','ev-late','vale@cs.example','m-vale','email')`)
	})
	if l.state() != store.MergeMerged {
		l.settle()
	}
	m := l.merges()[0]
	if m.State != store.MergeMerged || m.Moved == nil {
		t.Fatalf("%q, moved %v", m.State, m.Moved)
	}
	agreed, _, _ := m.Local.Section("guests")
	moved, _, _ := m.Moved.Section("guests")
	if len(agreed.Original) != 1 || len(moved.Original) != 2 || moved.Original["g-late"] == nil {
		t.Fatalf("agreed %v, moved %v", agreed.Original, moved.Original)
	}
	if n := l.scalar(`SELECT count(*) FROM event_guests WHERE member_id=?`, keptID); n != int64(2) || l.member(extraID) != 0 {
		t.Fatalf("%v visits, %d extra", n, l.member(extraID))
	}
	entry := fmt.Sprint(l.scalar(`SELECT after_json FROM audit_log WHERE action='member.merged'`))
	if !strings.Contains(entry, `"guests":2`) || strings.Contains(entry, "example") {
		t.Fatalf("the log has %s", entry)
	}
}

func TestMergeRefusesLocally(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(l *mergeLab){
		"changed in D1 since the last sync": func(l *mergeLab) {
			l.d1.exec(`UPDATE People SET major='Art' WHERE person_id='m-vale'`)
		},
		"a visit that is another member's": func(l *mergeLab) {
			l.visit("g-1", "rvale@uw.example", "m-plain") // nobody's while both records have it
		},
		"the kept member was removed and has expired": func(l *mergeLab) {
			l.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES(?,'expired',1,2,'{}')`, keptID)
		},
		"the extra member was removed and has expired": func(l *mergeLab) {
			l.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES(?,'expired',1,2,'{}')`, extraID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newMergeLab(t, mergeKinds[3])
			prepare(l)
			before := l.d1.dump()
			var refused *cfsync.MergeRefused
			if err := l.merge(); !errors.As(err, &refused) || strings.Contains(err.Error(), "example") {
				t.Fatalf("%v", err)
			}
			if l.d1.dump() != before || l.state() != "" || l.member(extraID) != 1 {
				t.Fatalf("state %q, D1 has\n%s", l.state(), l.d1.dump())
			}
		})
	}
}

// D1 has the merge, and by then moving would take a visit from somebody else: a person is asked at
// once, and nothing here has moved.
func TestMergeStopsForSomebodyElse(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[3])
	l.visit("g-1", "vale@cs.example", extraID)
	l.once(func(w http.ResponseWriter, body string) {
		l.exec(`UPDATE event_guests SET email='rvale@uw.example', member_id='m-plain' WHERE id='g-1'`)
		l.d1.later(body)
		dropD1(w, body)
	})
	if err := l.merge(); err == nil {
		t.Fatal("it said it worked")
	}
	l.settle()
	m := l.merges()[0]
	if m.State != store.MergeMerging || m.Problem == nil || m.Moved != nil || l.member(extraID) != 1 || strings.Contains(*m.Problem, "example") {
		t.Fatalf("%+v", m)
	}
	if n := l.scalar(`SELECT count(*) FROM merged_members`); n != int64(0) {
		t.Fatalf("%v old IDs", n)
	}
}

// Between D1's merge and the dashboard's, a sync brought somebody with an address of the extra record.
func TestMergeFinishesDespiteAThirdMember(t *testing.T) {
	t.Parallel()
	for _, slot := range []string{"cs_email", "personal_email"} {
		l := newMergeLab(t, mergeKinds[0])
		l.lostAnswer(func() {
			l.exec(`INSERT INTO members_mirror SELECT 'm-new',first_name,last_name,'new@uw.example',major,grad_year,campus,join_date,has_been_officer,json_set(record_json,'$.person_id','m-new','$.uw_email','new@uw.example','$.personal_email',NULL,'$.cs_email',NULL,'$.` + slot + `','vale@cs.example') FROM members_mirror WHERE person_id='m-rowan'`)
		})
		l.settle()
		if l.state() != store.MergeMerged || l.member(extraID) != 0 || l.scalar(`SELECT person_id FROM member_email WHERE email='vale@cs.example'`) != any("m-new") {
			t.Fatalf("%s: state %q, %d extra", slot, l.state(), l.member(extraID))
		}
	}
}

// Moving fails again and again: it is tried at each look, a person is asked after some of them, and
// it works once the cause is gone.
func TestMergeTriesTheMoveAgain(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	l.once(func(w http.ResponseWriter, body string) {
		l.exec(`CREATE TRIGGER no_move BEFORE INSERT ON merged_members BEGIN SELECT RAISE(ABORT,'disk'); END`)
		l.d1.later(body)
		dropD1(w, body)
	})
	if err := l.merge(); err == nil {
		t.Fatal("it said it worked")
	}
	looks := 0
	for ; l.merges()[0].Problem == nil && looks < 20; looks++ {
		l.settle()
	}
	m := l.merges()[0]
	if m.Problem == nil || m.State != store.MergeMerging || m.Moved != nil || l.member(extraID) != 1 {
		t.Fatalf("after %d looks: %+v", looks, m)
	}
	if n := l.auditCount("member.merge_unfinished", keptID); n != 1 {
		t.Fatalf("logged %d times", n)
	}
	l.exec(`DROP TRIGGER no_move`)
	l.settle()
	if m := l.merges()[0]; m.State != store.MergeMerged || m.Problem != nil || m.Moved == nil || l.member(extraID) != 0 {
		t.Fatalf("%+v", m)
	}
}

// While a merge isn't settled nobody changes what it is about to move.
func TestMergeHoldsAnswersAboutBoth(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	for i, member := range []string{keptID, extraID, "m-plain"} {
		l.exec(`INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,created_at) VALUES(?,?,'Guest',?,1)`, "r-"+member, fmt.Sprintf("guest%d@mail.example", i), member)
		l.exec(`INSERT INTO audit_log(id,action,entity_type,entity_id,before_json,after_json,created_at) VALUES(?,'attendee.merged','attendee','a',?,json_object('memberId',?),1)`, "undo-"+member, fmt.Sprintf(`{"email":"other%d@mail.example"}`, i), member)
	}
	l.once(func(w http.ResponseWriter, body string) { l.some(body, 3); dropD1(w, body) })
	if err := l.merge(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
		t.Fatal(err)
	}
	owner := l.owner()
	// A question about somebody else, with an address on a record of the two: "It's them" would confirm it.
	l.exec(`INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,created_at) VALUES('r-address','rowan@home.example','Guest','m-plain',1)`)
	if r := l.post("/api/people/reviews/r-address", map[string]any{"decision": "confirm"}, owner); r.Status != 409 || !strings.Contains(string(r.Raw), "a merge of this member's records") {
		t.Errorf("an answer about an address of the two: %d %s", r.Status, r.Raw)
	}
	// Other refusals are 409 too, so the reason counts.
	for _, id := range []string{keptID, extraID, "m-plain"} {
		for what, r := range map[string]reply{
			"alum":   l.do("PUT", "/api/members/"+id+"/potential-alum", map[string]any{}, owner),
			"answer": l.post("/api/people/reviews/r-"+id, map[string]any{"decision": "reject"}, owner),
			"undo":   l.post("/api/people/merges/undo-"+id+"/undo", map[string]any{}, owner),
		} {
			held := r.Status == 409 && strings.Contains(string(r.Raw), "a merge of this member's records")
			if held != (id != "m-plain") {
				t.Errorf("%s %s: %d %s", what, id, r.Status, r.Raw)
			}
		}
	}
}
