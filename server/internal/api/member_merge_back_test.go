package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// The dashboard's own side of undoing a merge, with D1. What goes back is tested row by row in
// store/member_merge_undo_test.go.

func (l *mergeLab) leaves() (stays []store.MergeStay, err error) {
	l.t.Helper()
	return stays, l.locked(func(s *cfsync.Service) (err error) {
		stays, err = s.UndoLeaves(l.t.Context(), l.merges()[0].ID)
		return err
	})
}

// mergedLab is merged, with a visit and a confirmed address of the extra member.
func mergedLab(t *testing.T) *mergeLab {
	t.Helper()
	l := newMergeLab(t, mergeKinds[0])
	l.visit("g-1", "vale@cs.example", extraID)
	l.exec(`INSERT INTO member_emails(email,person_id,confirmed_at) VALUES('a1@mail.example','m-vale',1)`)
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestMergeUndoMovesBack(t *testing.T) {
	t.Parallel()
	l := mergedLab(t)
	owner := l.owner()
	if got := l.mustOK(l.get("/api/people/"+extraID, owner)).str("id"); got != keptID {
		t.Fatalf("the old profile leads to %q", got)
	}
	l.exec(`UPDATE member_emails SET confirmed_at=5 WHERE email='a1@mail.example'`)
	before := l.scalar(`SELECT group_concat(id||member_id) FROM event_guests`)
	stays, err := l.leaves()
	if err != nil || len(stays) != 1 || stays[0] != (store.MergeStay{Section: "confirmed", Key: "a1@mail.example"}) {
		t.Fatalf("%v %v", stays, err)
	}
	if l.state() != store.MergeMerged || l.member(extraID) != 0 || l.scalar(`SELECT group_concat(id||member_id) FROM event_guests`) != before {
		t.Fatal("looking changed something")
	}
	if err := l.undoAs(cfsync.UndoRequest{ID: l.merges()[0].ID, By: "user-leadership", Seen: stays}); err != nil {
		t.Fatal(err)
	}
	if l.state() != "" || l.member(extraID) != 1 || l.scalar(`SELECT member_id FROM event_guests WHERE id='g-1'`) != any(extraID) || l.scalar(`SELECT person_id FROM member_emails WHERE email='a1@mail.example'`) != any(keptID) {
		t.Fatalf("state %q, %d extra", l.state(), l.member(extraID))
	}
	if n := l.scalar(`SELECT count(*) FROM members_submissions_mirror WHERE person_id=?`, extraID); n != int64(2) {
		t.Fatalf("%v forms", n)
	}
	if got := l.mustOK(l.get("/api/people/"+extraID, owner)).str("id"); got != extraID {
		t.Fatalf("their profile leads to %q", got)
	}
	if entry := l.scalar(`SELECT after_json FROM audit_log WHERE action='member.merge_undone'`).(string); !strings.Contains(entry, `"stayed":1`) || strings.Contains(entry, "example") {
		t.Fatalf("the log has %s", entry)
	}
}

func TestMergeUndoRefusesBeforeD1(t *testing.T) {
	t.Parallel()
	for name, do := range map[string]func(l *mergeLab){
		"the alum mark was edited": func(l *mergeLab) { l.exec(`UPDATE member_flags SET note='edited'`) },
		"somebody has the other's address": func(l *mergeLab) {
			l.d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement,cs_email) VALUES('m-new','new@uw.example','Vera','Lane','2026-12-01',1,'vale@cs.example')`)
			syncMembers(l.t, l.testEnv)
		},
		"the kept ID is another registration": func(l *mergeLab) {
			// The merge left the join date alone, so nothing else would notice.
			l.d1.exec(`UPDATE People SET join_date='2026-12-05' WHERE person_id='m-rowan'`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newMergeLab(t, mergeKinds[0])
			l.exec(`INSERT INTO member_flags(person_id,potential_alum_at,note) VALUES('m-vale',1,'theirs')`)
			r := l.request()
			delete(r.Changes, "join_date")
			if err := l.locked(func(s *cfsync.Service) error { _, err := s.Merge(t.Context(), r); return err }); err != nil {
				t.Fatal(err)
			}
			do(l)
			before := l.d1.dump()
			var refused *cfsync.MergeRefused
			if _, err := l.leaves(); !errors.As(err, &refused) {
				t.Errorf("looking: %v", err)
			}
			if err := l.undo(); !errors.As(err, &refused) || strings.Contains(err.Error(), "example") {
				t.Fatalf("%v", err)
			}
			if refused.AlumMark != (name == "the alum mark was edited") {
				t.Errorf("about an alum mark: %v", refused.AlumMark)
			}
			if l.d1.dump() != before || l.state() != store.MergeMerged || l.member(extraID) != 0 {
				t.Fatalf("state %q, D1 has\n%s", l.state(), l.d1.dump())
			}
		})
	}
}

// What the officer saw, and what the caller checks, hold in the transaction that saves it.
func TestMergeIsWhatWasAgreedTo(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	l.visit("g-1", "vale@cs.example", extraID)
	before, no := l.d1.dump(), errors.New("no")
	r := l.request()
	r.Agreed = func(q *store.Queries, plan cloudflare.MergePlan, local store.MergeLocal) error {
		if _, err := q.Member(t.Context(), extraID); err != nil || len(plan.States) < 2 || local.Sections["guests"].Intended["g-1"] == nil {
			t.Errorf("%v, %d states, moves %v", err, len(plan.States), local.Sections["guests"])
		}
		return no
	}
	merge := func() error {
		return l.locked(func(s *cfsync.Service) error { _, err := s.Merge(t.Context(), r); return err })
	}
	if err := merge(); err != no || l.state() != "" || l.d1.dump() != before {
		t.Fatalf("%v, state %q", err, l.state())
	}
	r.Agreed = func(*store.Queries, cloudflare.MergePlan, store.MergeLocal) error { return nil }
	if err := merge(); err != nil {
		t.Fatal(err)
	}
	merged := l.d1.dump()
	seen, err := l.leaves()
	if err != nil || len(seen) != 0 {
		t.Fatalf("%v %v", seen, err)
	}
	undo := cfsync.UndoRequest{ID: l.merges()[0].ID, By: "user-leadership", Seen: seen, Agreed: func(*store.Queries) error { return no }}
	if err := l.undoAs(undo); err != no {
		t.Fatalf("%v", err)
	}
	// A guest moves to the kept member's address after the officer looked.
	l.exec(`UPDATE event_guests SET email='rowan@home.example' WHERE id='g-1'`)
	undo.Agreed = nil
	var refused *cfsync.MergeRefused
	if err := l.undoAs(undo); !errors.As(err, &refused) || l.d1.dump() != merged || l.state() != store.MergeMerged {
		t.Fatalf("%v, state %q", err, l.state())
	}
	if undo.Seen, err = l.leaves(); err != nil || len(undo.Seen) != 1 {
		t.Fatalf("%v %v", undo.Seen, err)
	}
	if err := l.undoAs(undo); err != nil || l.member(extraID) != 1 {
		t.Fatal(err)
	}
}

// Between D1's undo and the dashboard's, a sync brought somebody with one of their addresses.
func TestMergeUndoFinishesDespiteATie(t *testing.T) {
	t.Parallel()
	l := mergedLab(t)
	l.once(func(w http.ResponseWriter, body string) {
		l.d1.later(body)
		l.exec(`INSERT INTO members_mirror SELECT 'm-new',first_name,last_name,'new@uw.example',major,grad_year,campus,join_date,has_been_officer,json_set(record_json,'$.person_id','m-new','$.uw_email','new@uw.example','$.personal_email',NULL,'$.cs_email','vale@cs.example') FROM members_mirror WHERE person_id='m-rowan'`)
		dropD1(w, body)
	})
	if err := l.undo(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) && err != nil {
		t.Fatal(err)
	}
	l.settle()
	if l.state() != "" || l.member(extraID) != 1 || l.scalar(`SELECT count(*) FROM member_email WHERE email='vale@cs.example'`) != int64(0) {
		t.Fatalf("state %q, %d extra", l.state(), l.member(extraID))
	}
}

// D1 has undone it and the dashboard can't follow at first: the merge row, and with it what has to
// go back, stays until it can.
func TestMergeUndoTriesAgain(t *testing.T) {
	t.Parallel()
	l := mergedLab(t)
	l.once(func(w http.ResponseWriter, body string) {
		l.exec(`CREATE TRIGGER no_back BEFORE DELETE ON merged_members BEGIN SELECT RAISE(ABORT,'disk'); END`)
		l.d1.later(body)
		dropD1(w, body)
	})
	if err := l.undo(); err == nil {
		t.Fatal("it said it worked")
	}
	l.settle()
	if m := l.merges()[0]; m.State != store.MergeUndoing || m.Moved == nil || l.member(extraID) != 0 {
		t.Fatalf("state %q, %d extra", m.State, l.member(extraID))
	}
	l.exec(`DROP TRIGGER no_back`)
	l.settle()
	if l.state() != "" || l.member(extraID) != 1 || l.scalar(`SELECT member_id FROM event_guests WHERE id='g-1'`) != any(extraID) {
		t.Fatalf("state %q, %d extra", l.state(), l.member(extraID))
	}
}
