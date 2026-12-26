package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/store"
)

// Merging two records of one person in D1, and undoing it (cfsync/merge.go). Nothing in the
// dashboard calls either yet, so these tests call the service.

const (
	keptID  = "m-rowan"
	extraID = "m-vale"
)

// mergeKind is one way the membership database can be.
type mergeKind struct {
	name string
	// unique: uw_email has to be unique, so the two records have different ones.
	unique bool
	// marked: the kept record is marked as a duplicate of the extra one.
	marked bool
	// atomic: a batch that fails half way is undone.
	atomic bool
	// site: it has the membership site's own tables, and the two signed up there; see siteLab.
	site string
}

var mergeKinds = []mergeKind{
	{name: "unique", unique: true},
	{name: "unique marked", unique: true, marked: true},
	{name: "unique atomic", unique: true, atomic: true},
	{name: "not unique"},
	{name: "not unique marked", marked: true},
	{name: "not unique atomic", atomic: true},
}

// mergeLab is a dashboard and a fake D1 with two records of one person in it.
type mergeLab struct {
	*testEnv
	t    *testing.T
	kind mergeKind
	d1   *fakeD1
	p    *d1Proxy
	// mu is held while a hook runs, see heard.
	mu sync.Mutex
}

// on scripts the requests to D1.
func (l *mergeLab) on(hook func(w http.ResponseWriter, body string, pass func()) bool) {
	l.p.on(func(w http.ResponseWriter, body string, pass func()) bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return hook(w, body, pass)
	})
}

// heard orders the test after a request that D1 dropped: no answer does that.
func (l *mergeLab) heard() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.d1.mu.Lock()
	defer l.d1.mu.Unlock()
}

func newMergeLab(t *testing.T, kind mergeKind) *mergeLab {
	t.Helper()
	if kind.site != "" {
		return newSiteLab(t, kind)
	}
	e, d1 := newEnv(t), newFakeD1(t)
	d1.atomic, d1.clock = kind.atomic, func() time.Time { return e.clock }
	d1.exec(`CREATE TABLE Alt_contacts(contact TEXT PRIMARY KEY NOT NULL, person_id TEXT NOT NULL REFERENCES People(person_id))`)
	d1.exec(`ALTER TABLE People ADD COLUMN duplicate_person TEXT REFERENCES People(person_id)`)
	theirs := "rowan@uw.example"
	if !kind.unique {
		theirs = " RVale@uw.example"
		d1.replaceIn("People", "uw_email TEXT UNIQUE", "uw_email TEXT")
	}
	d1.exec(`INSERT INTO People VALUES
 ('m-vale','rvale@uw.example','Rowan','Vale','Ro','Physics','2028','they/them','extra private','vale@cs.example','2025-10-01','Bothell',NULL,1,1,'extra only',NULL),
 ('m-rowan',?,'Rowan','Vale',NULL,'Math','2027',NULL,'kept private',NULL,'2026-02-03','Seattle','rowan@home.example',1,0,'kept “only” 7',?)`,
		theirs, map[bool]any{true: extraID}[kind.marked])
	d1.exec(`INSERT INTO Membership_submissions VALUES('r1','m-rowan','{"q":"kept"}','2026-02-03'),('v1','m-vale','{"q":"it''s “extra”"}','2025-10-01'),('v2','m-vale','{}','2025-11-01')`)
	d1.exec(`INSERT INTO Alt_contacts VALUES('rowan.alt@mail.example','m-rowan')`)
	connectD1(t, e, d1)
	return &mergeLab{testEnv: e, t: t, kind: kind, d1: d1, p: proxyD1(t, e, d1)}
}

// replaceIn changes a table's own CREATE statement, keeping its rows.
func (f *fakeD1) replaceIn(table, old, with string) {
	f.t.Helper()
	made := fmt.Sprint(f.rows(`SELECT sql FROM sqlite_master WHERE type='table' AND name=?`, table)[0][0])
	if !strings.Contains(made, old) {
		f.t.Fatalf("%q isn't in %s", old, made)
	}
	f.exec(`PRAGMA foreign_keys=OFF`)
	f.exec(`CREATE TABLE spare AS SELECT * FROM "` + table + `"`)
	f.exec(`DROP TABLE "` + table + `"`)
	f.exec(strings.Replace(made, old, with, 1))
	f.exec(`INSERT INTO "` + table + `" SELECT * FROM spare`)
	f.exec(`DROP TABLE spare`)
	f.exec(`PRAGMA foreign_keys=ON`)
}

func (l *mergeLab) svc() *cfsync.Service { return l.srv.cfg.Cloudflare }

// locked runs a call the way a handler does: under the lock the sync shares.
func (l *mergeLab) locked(f func(s *cfsync.Service) error) error {
	l.t.Helper()
	s := l.svc()
	if !s.Lock() {
		l.t.Fatal("the lock is taken")
	}
	defer s.Unlock()
	defer l.heard()
	return f(s)
}

func (l *mergeLab) request() cfsync.MergeRequest {
	if l.kind.site != "" {
		return l.siteRequest()
	}
	return cfsync.MergeRequest{KeptID: keptID, ExtraID: extraID, By: "user-leadership", Changes: map[string]any{
		"uw_email": "rvale@uw.example", "preferred_name": "Ro", "major": nil, "join_date": "2025-10-01",
	}}
}

func (l *mergeLab) merge() error {
	return l.locked(func(s *cfsync.Service) error { _, err := s.Merge(l.t.Context(), l.request()); return err })
}

func (l *mergeLab) undo() error {
	rows := l.merges()
	if len(rows) != 1 {
		l.t.Fatalf("%d merges to undo", len(rows))
	}
	return l.undoAs(cfsync.UndoRequest{ID: rows[0].ID, By: "user-leadership"})
}

func (l *mergeLab) undoAs(r cfsync.UndoRequest) error {
	l.t.Helper()
	return l.locked(func(s *cfsync.Service) error { return s.UndoMerge(l.t.Context(), r) })
}

func (l *mergeLab) merges() []store.MemberMerge {
	l.t.Helper()
	all, err := l.db.Read().MemberMerges(l.t.Context())
	if err != nil {
		l.t.Fatal(err)
	}
	return all
}

// state is the merge's state, "" when there is none.
func (l *mergeLab) state() string {
	if all := l.merges(); len(all) > 0 {
		return all[0].State
	}
	return ""
}

// restart is a new process on the same database.
func (l *mergeLab) restart() {
	l.srv.cfg.Cloudflare = l.second(l.p.URL)
}

// settle waits until nothing sent can still run, and lets the upkeep look.
func (l *mergeLab) settle() {
	l.t.Helper()
	l.clock = l.clock.Add(16 * time.Minute)
	l.srv.MemberUpkeep(l.t.Context())
	l.heard()
}

func isMergeWrite(body string) bool { return strings.Contains(body, "json_extract(") }

func batchOf(t *testing.T, body string) []json.RawMessage {
	t.Helper()
	var b struct{ Batch []json.RawMessage }
	if err := json.Unmarshal([]byte(body), &b); err != nil || len(b.Batch) == 0 {
		t.Fatalf("not a batch: %v %s", err, body)
	}
	return b.Batch
}

// some runs the first n statements of a batch, as an API that isn't all or nothing could.
func (l *mergeLab) some(body string, n int) {
	if n == 0 {
		return
	}
	raw, _ := json.Marshal(map[string]any{"batch": batchOf(l.t, body)[:n]})
	l.d1.later(string(raw))
}

// once handles the next write of a merge; ones after it pass. It returns the body it saw.
func (l *mergeLab) once(handle func(w http.ResponseWriter, body string)) *string {
	seen := new(string)
	l.on(func(w http.ResponseWriter, body string, pass func()) bool {
		if *seen != "" || !isMergeWrite(body) {
			return false
		}
		*seen = body
		handle(w, body)
		return true
	})
	return seen
}

func refuseD1(w http.ResponseWriter) {
	w.WriteHeader(400)
	_, _ = io.WriteString(w, `{"success":false,"errors":[{"message":"no"}]}`)
}

// kept fails unless every original row is in D1 or in the private copy.
func (l *mergeLab) kept(when string) {
	l.t.Helper()
	copies := fmt.Sprint(l.scalar(`SELECT coalesce(group_concat(plan_json),'') FROM member_merges`))
	if l.kind.site != "" {
		l.keptSiteRows(when, copies)
		return
	}
	for _, id := range []string{"r1", "v1", "v2"} {
		if l.d1.count(`SELECT count(*) FROM Membership_submissions WHERE submission_id=?`, id) == 0 && !strings.Contains(copies, `"`+id+`"`) {
			l.t.Fatalf("%s: lost the form %s", when, id)
		}
	}
	for id, only := range map[string]string{keptID: "kept private", extraID: "extra private"} {
		if l.d1.count(`SELECT count(*) FROM People WHERE person_id=? AND demographics=?`, id, only) == 0 && !strings.Contains(copies, only) {
			l.t.Fatalf("%s: lost %s", when, id)
		}
	}
}

// mergeEnds are D1 before and after a merge that nothing disturbs.
func mergeEnds(t *testing.T, kind mergeKind) (before, after string, steps, undoSteps int) {
	t.Helper()
	l := newMergeLab(t, kind)
	before = l.d1.dump()
	count := func(n *int) {
		l.on(func(_ http.ResponseWriter, body string, _ func()) bool {
			if isMergeWrite(body) {
				*n = len(batchOf(t, body))
			}
			return false
		})
	}
	count(&steps)
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
	after = l.d1.dump()
	count(&undoSteps)
	if err := l.undo(); err != nil {
		t.Fatal(err)
	}
	if got := l.d1.dump(); got != before {
		t.Fatalf("after the undo D1 has\n%s\nwant\n%s", got, before)
	}
	return before, after, steps, undoSteps
}

func eachMergeKind(t *testing.T, f func(t *testing.T, kind mergeKind)) {
	for _, kind := range slices.Concat(mergeKinds, siteKinds) {
		t.Run(kind.name, func(t *testing.T) {
			t.Parallel()
			f(t, kind)
		})
	}
}

func TestMergeThereAndBack(t *testing.T) {
	t.Parallel()
	eachMergeKind(t, func(t *testing.T, kind mergeKind) {
		l := newMergeLab(t, kind)
		before := l.d1.dump()
		l.on(func(_ http.ResponseWriter, body string, _ func()) bool {
			if isMergeWrite(body) && (l.state() == "" || l.merges()[0].ExpiresAt == nil) {
				t.Error("sent before it and its deadline were saved")
			}
			return false
		})
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		only, forms := `site_only='kept “only” 7' AND personal_email='rowan@home.example' AND duplicate_person IS NULL`, 3
		if kind.site != "" {
			only, forms = `duplicate_of IS NULL`, 1
		}
		r := l.request().Changes
		if got := l.d1.count(`SELECT count(*) FROM People WHERE person_id='m-rowan' AND uw_email=? AND preferred_name='Ro' AND major IS NULL AND grad_year='2027' AND join_date=?
 AND has_been_cseed_officer=1 AND demographics='kept private' AND `+only, r["uw_email"], r["join_date"]); got != 1 {
			t.Fatalf("the merged record is wrong:\n%s", l.d1.dump())
		}
		if l.d1.person(extraID) != 0 || l.d1.submissions(keptID) != forms {
			t.Fatalf("the extra record is still there:\n%s", l.d1.dump())
		}
		if without(without(l.d1.dump(), keptID), extraID) != without(without(before, keptID), extraID) {
			t.Fatal("somebody else changed")
		}
		if l.state() != store.MergeMerged {
			t.Fatalf("state %q", l.state())
		}
		if err := l.undo(); err != nil {
			t.Fatal(err)
		}
		if got := l.d1.dump(); got != before {
			t.Fatalf("after the undo:\n%s\nwant\n%s", got, before)
		}
		if l.state() != "" {
			t.Fatal("the private copies are still there")
		}
		// The log has IDs and counts, nothing private.
		for _, action := range []string{"member.merge_requested", "member.merged", "member.merge_undo_requested", "member.merge_undone"} {
			if l.scalar(`SELECT count(*) FROM audit_log WHERE action=? AND entity_id='m-rowan' AND actor_user_id='user-leadership'`, action) != int64(1) {
				t.Errorf("%s isn't in the audit log", action)
			}
		}
		text := fmt.Sprint(l.scalar(`SELECT group_concat(coalesce(before_json,'')||after_json) FROM audit_log WHERE action LIKE 'member.merge%'`))
		for _, private := range []string{"example", "private", "Vale", "Rowan", "only", "Physics"} {
			if strings.Contains(text, private) {
				t.Errorf("the audit log has %q: %s", private, text)
			}
		}
	})
}

// D1 stops after each statement: it refuses the next one, its answer is lost, or it runs later. A
// refusal isn't final either: D1 may still run what it refused.
func TestMergeStopsAfterEachStatement(t *testing.T) {
	t.Parallel()
	eachMergeKind(t, func(t *testing.T, kind mergeKind) {
		eachMergeStep(t, kind, func(s mergeStep) {
			for _, how := range []string{"refused", "refused late", "lost", "late"} {
				if kind.atomic && s.k > 0 && s.k < s.n || how == "refused" && s.k == s.n && s.undo || strings.HasSuffix(how, "late") && s.k > 0 {
					continue
				}
				t.Run(fmt.Sprintf("%s %s", s, how), func(t *testing.T) {
					t.Parallel()
					s.stop(t, how)
				})
			}
		})
	})
}

// mergeStep is a merge, or an undo, of which D1 runs the first k of its n statements.
type mergeStep struct {
	kind            mergeKind
	undo            bool
	k, n            int
	from, to, after string // D1 before it, when it is done, and when the merge is
}

func (s mergeStep) String() string {
	return map[bool]string{false: "merge", true: "undo"}[s.undo] + fmt.Sprintf(" after %d", s.k)
}

func eachMergeStep(t *testing.T, kind mergeKind, f func(s mergeStep)) {
	t.Helper()
	before, after, steps, undoSteps := mergeEnds(t, kind)
	for k := 0; k <= steps; k++ {
		f(mergeStep{kind, false, k, steps, before, after, after})
	}
	for k := 0; k <= undoSteps; k++ {
		f(mergeStep{kind, true, k, undoSteps, after, before, after})
	}
}

// start is a dashboard where the merge or undo can be made now.
func (s mergeStep) start(t *testing.T) (l *mergeLab, act func() error) {
	t.Helper()
	l = newMergeLab(t, s.kind)
	if !s.undo {
		return l, l.merge
	}
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
	return l, l.undo
}

func (s mergeStep) stop(t *testing.T, how string) {
	l, act := s.start(t)
	body := l.once(func(w http.ResponseWriter, body string) {
		l.some(body, s.k)
		if strings.HasPrefix(how, "refused") {
			refuseD1(w)
			return
		}
		panic(http.ErrAbortHandler)
	})
	err := act()
	l.kept("at once")
	if how == "refused" && s.k > 0 {
		// The rest is asked for at once. A merge still waits: undone now, it could run once more.
		if l.d1.dump() != s.to || s.undo && err != nil {
			t.Fatalf("%v; D1 has\n%s\nwant\n%s", err, l.d1.dump(), s.to)
		}
		if s.undo {
			return
		}
	}
	if !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
		t.Fatalf("answer: %v", err)
	}
	l.unsettled(s.undo)
	l.restart()
	l.clock = l.clock.Add(4 * time.Minute)
	l.srv.MemberUpkeep(t.Context()) // too early
	l.unsettled(s.undo)
	if strings.HasSuffix(how, "late") {
		l.d1.later(*body)
	}
	l.settle()
	want := s.to
	if s.k == 0 && !strings.HasSuffix(how, "late") {
		want = s.from
	}
	if got := l.d1.dump(); got != want {
		t.Fatalf("settled:\n%s\nwant\n%s", got, want)
	}
	if got := l.state(); got != map[bool]string{true: store.MergeMerged}[want == s.after] {
		t.Fatalf("settled as %q", got)
	}
	l.kept("settled")
}

// unsettled: the record is there, and nothing else may touch either member.
func (l *mergeLab) unsettled(undo bool) {
	l.t.Helper()
	want := map[bool]string{false: store.MergeMerging, true: store.MergeUndoing}[undo]
	if l.state() != want {
		l.t.Fatalf("state %q, want %q", l.state(), want)
	}
	before, owner := l.d1.dump(), l.owner()
	var refused *cfsync.MergeRefused
	if err := l.merge(); !errors.As(err, &refused) {
		l.t.Fatalf("a second merge: %v", err)
	}
	if err := l.undo(); !errors.As(err, &refused) {
		l.t.Fatalf("the opposite: %v", err)
	}
	for _, id := range []string{keptID, extraID} {
		expectStatus(l.t, "edit "+id, l.do("PATCH", "/api/members/"+id, map[string]any{"major": "Art", "auditNote": "asked"}, owner), 409)
		expectStatus(l.t, "remove "+id, l.post("/api/members/"+id+"/remove", map[string]any{}, owner), 409)
		expectStatus(l.t, "restore "+id, l.post("/api/members/"+id+"/restore", map[string]any{}, owner), 409)
		expectStatus(l.t, "delete "+id, l.post("/api/members/"+id+"/delete", map[string]any{"fingerprint": "x", "confirmName": "Rowan Vale"}, owner), 409)
	}
	if l.d1.dump() != before {
		l.t.Fatal("something was written to D1")
	}
}

// When D1 never takes a step, the ones before it are taken back.
func TestMergeTakenBackWhenAStepIsRefused(t *testing.T) {
	t.Parallel()
	eachMergeKind(t, func(t *testing.T, kind mergeKind) {
		for _, refuse := range append(kind.formStep(), "DELETE FROM People", `UPDATE People SET "has_been_cseed_officer"`) {
			l := newMergeLab(t, kind)
			before := l.d1.dump()
			l.d1.refuse, l.d1.reason = refuse, "CHECK constraint failed"
			if err := l.merge(); !errors.Is(err, cfsync.ErrMergeRefusedByD1) || l.state() != store.MergeMerging {
				t.Fatalf("%s: state %q, %v", refuse, l.state(), err)
			}
			l.settle()
			if l.d1.dump() != before || l.state() != "" {
				t.Fatalf("%s: state %q, D1 has\n%s", refuse, l.state(), l.d1.dump())
			}
		}
		l := newMergeLab(t, kind)
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		after := l.d1.dump()
		l.d1.refuse, l.d1.reason = "INSERT INTO People", "CHECK constraint failed"
		if err := l.undo(); !errors.Is(err, cfsync.ErrMergeRefusedByD1) || l.state() != store.MergeUndoing {
			t.Fatalf("undo: state %q, %v", l.state(), err)
		}
		l.settle()
		if l.d1.dump() != after || l.state() != store.MergeMerged {
			t.Fatalf("undo: state %q, D1 has\n%s", l.state(), l.d1.dump())
		}
		l.d1.refuse = ""
		if err := l.undo(); err != nil {
			t.Fatal(err)
		}
	})
}

// A merge nobody heard back from is given up, made again and undone. Then the first one runs, on
// exactly the rows it was written for. Its deadline has passed.
func TestMergeLateStatementsNeverMatchAgain(t *testing.T) {
	t.Parallel()
	eachMergeKind(t, func(t *testing.T, kind mergeKind) {
		l := newMergeLab(t, kind)
		before := l.d1.dump()
		drop := func(w http.ResponseWriter, _ string) { panic(http.ErrAbortHandler) }
		lateMerge := l.once(drop)
		if err := l.merge(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
			t.Fatal(err)
		}
		l.settle()
		if l.state() != "" {
			t.Fatalf("not given up: %q", l.state())
		}
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		after := l.d1.dump()
		lateUndo := l.once(drop)
		if err := l.undo(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
			t.Fatal(err)
		}
		l.settle()
		if l.state() != store.MergeMerged {
			t.Fatalf("state %q", l.state())
		}
		l.d1.later(*lateMerge)
		if l.d1.dump() != after {
			t.Fatal("a late merge changed the merged record")
		}
		if err := l.undo(); err != nil {
			t.Fatal(err)
		}
		l.d1.later(*lateMerge)
		if l.d1.dump() != before {
			t.Fatalf("a late merge ran again:\n%s", l.d1.dump())
		}
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		l.d1.later(*lateUndo)
		if l.d1.dump() != after {
			t.Fatalf("a late undo ran again:\n%s", l.d1.dump())
		}
		// Without its deadline it would have: the rows are the ones it was written for.
		l.d1.clock = func() time.Time { return testNow }
		l.d1.later(*lateUndo)
		if l.d1.dump() != before {
			t.Fatal("the late undo doesn't match even in time, so this test shows nothing")
		}
	})
}

// mergeArrivals are what somebody else could write to D1 between two statements: the write, a
// condition that it is still there, and the way back.
type mergeArrival struct{ name, do, still, away string }

var mergeArrivals = []mergeArrival{
	{"a form of the kept member", `INSERT INTO Membership_submissions VALUES('n1','m-rowan','{"new":1}','2026-12-01')`, `Membership_submissions WHERE submission_id='n1' AND person_id='m-rowan'`, `DELETE FROM Membership_submissions WHERE submission_id='n1'`},
	{"a form of the extra member", `INSERT INTO Membership_submissions VALUES('n1','m-vale','{"new":1}','2026-12-01')`, `Membership_submissions WHERE submission_id='n1' AND person_id='m-vale'`, `DELETE FROM Membership_submissions WHERE submission_id='n1'`},
	{"an edit of the kept member", `UPDATE People SET site_only='edited' WHERE person_id='m-rowan'`, `People WHERE person_id='m-rowan' AND site_only='edited'`, `UPDATE People SET site_only='kept “only” 7' WHERE person_id='m-rowan'`},
	{"an edit of the extra member", `UPDATE People SET site_only='edited' WHERE person_id='m-vale'`, `People WHERE person_id='m-vale' AND site_only='edited'`, `UPDATE People SET site_only='extra only' WHERE person_id='m-vale'`},
	{"a row linked to the extra member", `INSERT INTO Alt_contacts VALUES('new@mail.example','m-vale')`, `Alt_contacts WHERE contact='new@mail.example' AND person_id='m-vale'`, `DELETE FROM Alt_contacts WHERE contact='new@mail.example'`},
	{"a record that points at the extra member", `UPDATE People SET duplicate_person='m-vale' WHERE person_id='m-plain'`, `People WHERE person_id='m-plain' AND duplicate_person='m-vale'`, `UPDATE People SET duplicate_person=NULL WHERE person_id='m-plain'`},
	{"a new registration under the extra ID", `INSERT INTO People(person_id,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-vale','Wren','Else','2026-12-01',1)`, `People WHERE person_id='m-vale' AND first_name='Wren'`, `DELETE FROM People WHERE person_id='m-vale' AND first_name='Wren'`},
	{"a new registration with the address", `INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-new','rvale@uw.example','Rowan','Vale','2026-12-01',1)`, `People WHERE person_id='m-new' AND uw_email='rvale@uw.example'`, `DELETE FROM People WHERE person_id='m-new'`},
	{"an edit of a form", `UPDATE Membership_submissions SET payload_json='{"edited":1}' WHERE submission_id='v2'`, `Membership_submissions WHERE submission_id='v2' AND payload_json='{"edited":1}'`, `UPDATE Membership_submissions SET payload_json='{}' WHERE submission_id='v2'`},
}

// Something else is written to D1 between two statements. It is never overwritten or lost, both
// originals are kept, and once it is out of the way again the merge or undo settles.
func TestMergeLeavesWhatArrivesInBetween(t *testing.T) {
	t.Parallel()
	for _, kind := range []mergeKind{mergeKinds[1], mergeKinds[4], siteKinds[1], siteKinds[2], {name: "site: one form, one by one", site: "form"}} {
		t.Run(kind.name, func(t *testing.T) {
			t.Parallel()
			eachMergeStep(t, kind, func(s mergeStep) {
				for i, a := range arrivalsOf(kind) {
					for _, lost := range []bool{true, false} {
						if kind.site != "" && lost == ((s.k+i)%2 == 0) {
							continue // these are many: each takes one of the two
						}
						t.Run(fmt.Sprintf("%s: %s lost=%v", s, a.name, lost), func(t *testing.T) {
							t.Parallel()
							s.arrives(t, a, lost)
						})
					}
				}
			})
		})
	}
}

func (s mergeStep) arrives(t *testing.T, a mergeArrival, lost bool) {
	l, act := s.start(t)
	arrived := false
	l.once(func(w http.ResponseWriter, body string) {
		l.some(body, s.k)
		if _, err := l.d1.db.Exec(a.do); err == nil {
			arrived = l.d1.count(`SELECT count(*) FROM `+a.still) == 1
		}
		if !lost {
			refuseD1(w)
			return
		}
		// The rest runs after it.
		raw, _ := json.Marshal(map[string]any{"batch": batchOf(t, body)[s.k:]})
		if s.k < s.n {
			l.d1.later(string(raw))
		}
		panic(http.ErrAbortHandler)
	})
	err := act()
	if !arrived {
		t.Skip("it can't happen there")
	}
	check := func(when string) {
		t.Helper()
		if l.d1.count(`SELECT count(*) FROM `+a.still) != 1 {
			t.Fatalf("%s: overwrote it (%v):\n%s", when, err, l.d1.dump())
		}
		l.kept(when)
		if l.state() == "" && l.d1.person(extraID) == 0 {
			t.Fatalf("%s: dropped the copies of a merge D1 has", when)
		}
	}
	check("at once")
	l.settle()
	check("settled")
	l.clock = l.clock.Add(16 * time.Minute)
	syncMembers(t, l.testEnv)
	check("synced")
	s.outOfTheWay(t, l, a)
}

// outOfTheWay: a merge that stopped because of it says so, and settles once it is gone.
func (s mergeStep) outOfTheWay(t *testing.T, l *mergeLab, a mergeArrival) {
	t.Helper()
	if l.state() == "" || l.state() == store.MergeMerged {
		return
	}
	if l.merges()[0].Problem == nil {
		t.Fatal("stuck without a word")
	}
	if a.away == "" { // nobody can say what it was
		return
	}
	l.d1.exec(a.away)
	l.clock = l.clock.Add(16 * time.Minute)
	syncMembers(t, l.testEnv)
	if got := l.d1.dump(); got != map[string]string{"": map[bool]string{true: s.to, false: s.from}[s.undo], store.MergeMerged: s.after}[l.state()] {
		t.Fatalf("out of the way, and still %q:\n%s", l.state(), got)
	}
}

// By themselves, without a foreign key or a unique rule to help, the statements that are left change
// nothing once something else has arrived. Only a new row that names the extra member may come
// before the delete, which then doesn't happen.
func TestMergeGuardsStandAlone(t *testing.T) {
	t.Parallel()
	for _, kind := range []mergeKind{mergeKinds[4], siteKinds[1], siteKinds[2]} {
		t.Run(kind.name, func(t *testing.T) {
			t.Parallel()
			eachMergeStep(t, kind, func(s mergeStep) {
				for i, a := range arrivalsOf(kind) {
					names := i == 4 || i == 5
					if s.k < s.n && (!names || !s.undo) {
						t.Run(fmt.Sprintf("%s: %s", s, a.name), func(t *testing.T) {
							t.Parallel()
							s.alone(t, a, names)
						})
					}
				}
			})
		})
	}
}

func (s mergeStep) alone(t *testing.T, a mergeArrival, names bool) {
	l, act := s.start(t)
	l.d1.exec(`PRAGMA foreign_keys=OFF`)
	l.once(func(_ http.ResponseWriter, body string) {
		l.some(body, s.k)
		if _, err := l.d1.db.Exec(a.do); err != nil || l.d1.count(`SELECT count(*) FROM `+a.still) != 1 {
			panic(http.ErrAbortHandler) // it can't happen there
		}
		there, before := l.d1.person(extraID), l.d1.dump()
		raw, _ := json.Marshal(map[string]any{"batch": batchOf(t, body)[s.k:]})
		l.d1.later(string(raw))
		if names {
			if l.d1.person(extraID) != there {
				t.Error("deleted a member that something names")
			}
		} else if l.d1.dump() != before {
			t.Errorf("wrote after it:\n%s\nbefore\n%s", l.d1.dump(), before)
		}
		panic(http.ErrAbortHandler)
	})
	if err := act(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
		t.Fatal(err)
	}
}

// An OK proves nothing: D1 is read back, and only what it holds counts.
func TestMergeDoesNotTrustAnOK(t *testing.T) {
	t.Parallel()
	ok := func(w http.ResponseWriter) {
		_, _ = io.WriteString(w, `{"success":true,"result":[{"success":true,"results":[],"meta":{"changes":1}}],"errors":[]}`)
	}
	l := newMergeLab(t, mergeKinds[1])
	before := l.d1.dump()
	l.once(func(w http.ResponseWriter, _ string) { ok(w) })
	var not *cfsync.MergeNotMade
	if err := l.merge(); !errors.As(err, &not) || l.d1.dump() != before || l.state() != "" {
		t.Fatalf("nothing ran: %v, state %q", err, l.state())
	}
	l.once(func(w http.ResponseWriter, body string) {
		l.some(body, 3)
		l.d1.exec(`UPDATE People SET major='Art' WHERE person_id='m-rowan'`)
		ok(w)
	})
	if err := l.merge(); !errors.Is(err, cfsync.ErrMergeStuck) || l.state() != store.MergeMerging {
		t.Fatalf("half of it ran, then an edit: %v, state %q", err, l.state())
	}
	l.kept("stuck")
}

// D1 made the change and the dashboard's own commit fails: the next look finishes it.
func TestMergeLocalCommitFails(t *testing.T) {
	t.Parallel()
	eachMergeKind(t, func(t *testing.T, kind mergeKind) {
		l := newMergeLab(t, kind)
		before := l.d1.dump()
		l.exec(`CREATE TRIGGER no_merge BEFORE UPDATE ON member_merges WHEN NEW.state='merged' BEGIN SELECT RAISE(ABORT,'disk'); END`)
		if err := l.merge(); err == nil {
			t.Fatal("it said it worked")
		}
		l.unsettled(false)
		l.exec(`DROP TRIGGER no_merge`)
		l.restart()
		l.settle()
		if l.state() != store.MergeMerged {
			t.Fatalf("state %q", l.state())
		}
		l.exec(`CREATE TRIGGER no_undo BEFORE DELETE ON member_merges BEGIN SELECT RAISE(ABORT,'disk'); END`)
		if err := l.undo(); err == nil {
			t.Fatal("it said it worked")
		}
		l.unsettled(true)
		l.exec(`DROP TRIGGER no_undo`)
		l.settle()
		if l.state() != "" || l.d1.dump() != before {
			t.Fatalf("state %q, D1 has\n%s", l.state(), l.d1.dump())
		}
		// Not saved, not sent.
		l.exec(`CREATE TRIGGER no_start BEFORE INSERT ON member_merges BEGIN SELECT RAISE(ABORT,'disk'); END`)
		if err := l.merge(); err == nil || l.d1.dump() != before {
			t.Fatalf("sent without a saved copy: %v", err)
		}
	})
}

// What a merge can't undo is refused before anything is written, here or in D1.
func TestMergeRefusesBeforeWriting(t *testing.T) {
	t.Parallel()
	d1Says := func(q ...string) func(l *mergeLab) {
		return func(l *mergeLab) {
			for _, s := range q {
				l.d1.exec(s)
			}
		}
	}
	unheard := func(l *mergeLab, state string, record string) {
		l.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES(?,?,?,?,?)`, "m-gone", state, l.clock.UnixMilli(), l.clock.Add(time.Hour).UnixMilli(), record)
	}
	for name, prepare := range map[string]func(l *mergeLab){
		"an UPDATE trigger on People":      d1Says(`CREATE TRIGGER u AFTER UPDATE OF major ON People BEGIN SELECT 1; END`),
		"an UPDATE trigger on submissions": d1Says(`CREATE TRIGGER u BEFORE UPDATE ON Membership_submissions BEGIN SELECT 1; END`),
		"an INSERT trigger that copies":    d1Says(`CREATE TABLE Copies(name TEXT)`, `CREATE TRIGGER i AFTER INSERT ON People BEGIN INSERT INTO Copies VALUES(NEW.first_name); END`),
		"a DELETE trigger that copies":     d1Says(`CREATE TABLE Copies(name TEXT)`, `CREATE TRIGGER d AFTER DELETE ON People BEGIN INSERT INTO Copies VALUES(OLD.first_name); END`),
		"a cascading key":                  d1Says(`CREATE TABLE Badges(id TEXT PRIMARY KEY, person_id TEXT REFERENCES People(person_id) ON DELETE CASCADE)`),
		"a key that follows updates":       d1Says(`CREATE TABLE Badges(id TEXT PRIMARY KEY, person_id TEXT REFERENCES People(person_id) ON UPDATE CASCADE)`),
		"submissions that cascade": func(l *mergeLab) {
			l.d1.replaceIn("Membership_submissions", "REFERENCES People(person_id)", "REFERENCES People(person_id) ON DELETE CASCADE")
		},
		"an UPDATE trigger that skips":          d1Says(`CREATE TRIGGER u BEFORE UPDATE ON People WHEN NEW.major IS NULL BEGIN SELECT RAISE(IGNORE); END`),
		"an UPDATE trigger that stops half way": d1Says(`CREATE TRIGGER u BEFORE UPDATE ON Membership_submissions WHEN NEW.submission_id='v2' BEGIN SELECT RAISE(FAIL,'no'); END`),
		"an UPDATE trigger that also skips":     d1Says(`CREATE TRIGGER u BEFORE UPDATE ON People BEGIN SELECT RAISE(ABORT,'no') WHERE NEW.major='x'; SELECT RAISE/**/(IGNORE) WHERE NEW.major='y'; END`),
		"an UPDATE trigger that copies":         d1Says(`CREATE TABLE Copies(name TEXT)`, `CREATE TRIGGER u AFTER UPDATE ON People BEGIN INSERT INTO Copies VALUES(NEW.first_name); END`),
		"an UPDATE trigger that counts members": d1Says(`CREATE TRIGGER u AFTER UPDATE OF major ON People BEGIN UPDATE Alt_contacts SET contact = contact; END`),
		"a linked table with one row a member":  d1Says(`CREATE UNIQUE INDEX one_contact ON Alt_contacts(person_id)`, `INSERT INTO Alt_contacts VALUES('vale.alt@mail.example','m-vale')`),
		"a linked table with a rule in part":    d1Says(`CREATE UNIQUE INDEX one_contact ON Alt_contacts(contact) WHERE person_id='m-vale'`, `INSERT INTO Alt_contacts VALUES('vale.alt@mail.example','m-vale')`),
		"a linked table with the ID in its key": d1Says(`CREATE TABLE Badges(badge TEXT, person_id TEXT NOT NULL REFERENCES People(person_id), PRIMARY KEY(badge,person_id)) WITHOUT ROWID`, `INSERT INTO Badges VALUES('b','m-vale')`),
		"a linked table with a trigger":         d1Says(`CREATE TABLE Copies(name TEXT)`, `CREATE TRIGGER u AFTER UPDATE ON Alt_contacts BEGIN INSERT INTO Copies VALUES(NEW.contact); END`, `INSERT INTO Alt_contacts VALUES('vale.alt@mail.example','m-vale')`),
		"a linked table with a computed column": d1Says(`ALTER TABLE Alt_contacts ADD COLUMN whose TEXT AS (person_id||'!')`, `INSERT INTO Alt_contacts VALUES('vale.alt@mail.example','m-vale')`),
		"a third record that points at it":      d1Says(`UPDATE People SET duplicate_person='m-vale' WHERE person_id='m-plain'`),
		"another unique column":                 d1Says(`CREATE UNIQUE INDEX one_personal ON People(personal_email)`),
		"a unique pair":                         d1Says(`CREATE UNIQUE INDEX one_name ON People(uw_email,join_date)`),
		"a unique expression":                   d1Says(`CREATE UNIQUE INDEX one_cs ON People(lower(cs_email))`),
		"one form a day":                        d1Says(`CREATE UNIQUE INDEX one_form ON Membership_submissions(person_id,received_at)`),
		"a unique rule that replaces": func(l *mergeLab) {
			l.d1.replaceIn("People", "uw_email TEXT", "uw_email TEXT UNIQUE ON CONFLICT REPLACE")
		},
		"a computed column":  d1Says(`ALTER TABLE People ADD COLUMN initial TEXT AS (substr(first_name,1,1))`),
		"an odd column name": d1Says(`ALTER TABLE People ADD COLUMN "odd'name" TEXT`),
		"no extra record":    d1Says(`DELETE FROM Membership_submissions WHERE person_id='m-vale'`, `DELETE FROM People WHERE person_id='m-vale'`),
		"no kept record":     d1Says(`DELETE FROM Alt_contacts`, `DELETE FROM Membership_submissions WHERE person_id='m-rowan'`, `DELETE FROM People WHERE person_id='m-rowan'`),
		"an unread database": func(l *mergeLab) { l.d1.deaf = true },
		"a saved copy that points at it": func(l *mergeLab) {
			unheard(l, "removed", `{"person":{"person_id":"m-gone","duplicate_person":"m-vale"},"submissions":[],"self":["duplicate_person"]}`)
		},
		"an unsettled removal": func(l *mergeLab) {
			l.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('m-vale','restored',1,2,'{}')`)
		},
		"an Undo that may still run": func(l *mergeLab) {
			l.exec(`INSERT INTO audit_log(id,action,entity_type,entity_id,after_json,created_at) VALUES('late','member.restore_requested','member','m-vale','{"operation":"o"}',?)`, l.clock.UnixMilli())
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newMergeLab(t, mergeKind{})
			prepare(l)
			before := l.d1.dump()
			l.d1.seen = nil
			var refused *cfsync.MergeRefused
			if err := l.merge(); !errors.As(err, &refused) || refused.Reason == "" {
				t.Fatalf("not refused: %v", err)
			}
			if l.d1.dump() != before || slices.ContainsFunc(l.d1.seen, isMergeWrite) || l.state() != "" {
				t.Fatalf("something was written: %q", l.d1.seen)
			}
		})
	}
	l := newMergeLab(t, mergeKind{})
	for name, change := range map[string]func(r *cfsync.MergeRequest){
		"the same record twice":  func(r *cfsync.MergeRequest) { r.ExtraID = r.KeptID },
		"a column that isn't up": func(r *cfsync.MergeRequest) { r.Changes["demographics"] = "x" },
		"no first name":          func(r *cfsync.MergeRequest) { r.Changes["first_name"] = nil },
		"a number":               func(r *cfsync.MergeRequest) { r.Changes["major"] = 7 },
	} {
		r := l.request()
		change(&r)
		var refused *cfsync.MergeRefused
		if err := l.locked(func(s *cfsync.Service) error { _, err := s.Merge(t.Context(), r); return err }); !errors.As(err, &refused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Triggers that only check or count, and unique addresses in any case, are fine.
	l = newMergeLab(t, mergeKind{unique: true})
	l.d1.exec(`CREATE TABLE Tally(one INTEGER PRIMARY KEY, n INTEGER)`)
	l.d1.exec(`CREATE TRIGGER d AFTER DELETE ON People BEGIN UPDATE Tally SET n = n + 1 WHERE one = 1; END`)
	l.d1.exec(`CREATE UNIQUE INDEX one_uw ON People(uw_email COLLATE NOCASE)`)
	l.d1.exec(`CREATE TRIGGER u AFTER UPDATE OF major, "uw_email" ON People FOR EACH ROW BEGIN UPDATE Tally SET n = n + 1 WHERE one = 1; END`)
	l.d1.exec(`CREATE TRIGGER c BEFORE UPDATE ON Membership_submissions WHEN NOT json_valid(NEW.payload_json) BEGIN SELECT RAISE ( abort, 'Not a form' ); END`)
	// A linked table that a merge can't touch doesn't matter while the extra record has nothing there.
	l.d1.exec(`CREATE UNIQUE INDEX one_contact ON Alt_contacts(person_id)`)
	before := l.d1.dump()
	if err := errors.Join(l.merge(), l.undo()); err != nil || l.d1.dump() != before {
		t.Fatalf("%v; D1 has\n%s", err, l.d1.dump())
	}
	for _, m := range l.merges() {
		t.Errorf("left: %v", m.ID)
	}
}

// Undo puts back what the merge changed, and only that.
func TestMergeUndoKeepsLaterChanges(t *testing.T) {
	t.Parallel()
	merged := func(t *testing.T) *mergeLab {
		l := newMergeLab(t, mergeKinds[1])
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		return l
	}
	t.Run("other details and new forms stay", func(t *testing.T) {
		l := merged(t)
		l.d1.exec(`UPDATE People SET grad_year='2029', site_only='newer' WHERE person_id='m-rowan'`)
		l.d1.exec(`INSERT INTO Membership_submissions VALUES('n1','m-rowan','{}','2026-12-01')`)
		if err := l.undo(); err != nil {
			t.Fatal(err)
		}
		if l.d1.count(`SELECT count(*) FROM People WHERE person_id='m-rowan' AND grad_year='2029' AND site_only='newer' AND major='Math' AND uw_email='rowan@uw.example' AND duplicate_person='m-vale'`) != 1 ||
			l.d1.count(`SELECT count(*) FROM Membership_submissions WHERE person_id='m-rowan' AND submission_id IN ('r1','n1')`) != 2 || l.d1.submissions(extraID) != 2 {
			t.Fatalf("D1 has\n%s", l.d1.dump())
		}
	})
	for name, c := range map[string]struct {
		do      string
		columns []string
	}{
		"an edit of what the merge changed": {`UPDATE People SET major='Art', uw_email='third@uw.example' WHERE person_id='m-rowan'`, []string{"major", "uw_email"}},
		"registered under the old ID":       {`INSERT INTO People(person_id,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-vale','Wren','Else','2026-12-01',1)`, nil},
		"somebody has the address now":      {`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-new','ROWAN@uw.example','R','V','2026-12-01',1)`, nil},
		"the kept record is gone":           {`DELETE FROM Membership_submissions WHERE person_id='m-rowan'; DELETE FROM Alt_contacts; DELETE FROM People WHERE person_id='m-rowan'`, nil},
		"a new trigger":                     {`CREATE TRIGGER u AFTER UPDATE ON People BEGIN SELECT 1; END`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			l := merged(t)
			l.d1.exec(c.do)
			before := l.d1.dump()
			var refused *cfsync.MergeRefused
			if err := l.undo(); !errors.As(err, &refused) || !slices.Equal(refused.Columns, c.columns) {
				t.Fatalf("%v %+v", err, refused)
			}
			if l.d1.dump() != before || l.state() != store.MergeMerged {
				t.Fatal("something changed")
			}
		})
	}
	t.Run("the 30 days are over", func(t *testing.T) {
		l := merged(t)
		l.clock = l.clock.Add(30 * 24 * time.Hour)
		var refused *cfsync.MergeRefused
		if err := l.undo(); !errors.As(err, &refused) {
			t.Fatal(err)
		}
	})
}

// While D1 may be half way, the directory keeps both members as they were. The sync settles first.
func TestMergeAndTheDailySync(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[1])
	owner := l.owner()
	mirror := func() string {
		return fmt.Sprint(l.scalar(`SELECT group_concat(x,' ') FROM (SELECT person_id||':'||coalesce(uw_email,'') AS x FROM members_mirror WHERE person_id IN ('m-rowan','m-vale') UNION ALL SELECT submission_id||':'||person_id FROM members_submissions_mirror WHERE person_id IN ('m-rowan','m-vale') ORDER BY 1)`))
	}
	before := mirror()
	l.once(func(_ http.ResponseWriter, body string) { l.some(body, 3); panic(http.ErrAbortHandler) })
	if err := l.merge(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
		t.Fatal(err)
	}
	l.d1.exec(`UPDATE People SET major='History' WHERE person_id='m-plain'`)
	l.d1.exec(`INSERT INTO Membership_submissions VALUES('n1','m-rowan','{}','2026-12-01')`)
	syncMembers(t, l.testEnv)
	if got := mirror(); got != before {
		t.Fatalf("half way, the directory has %s, want %s", got, before)
	}
	if got := l.mustOK(l.get("/api/members/m-plain", owner)).str("member", "major"); got != "History" {
		t.Fatalf("the others weren't synced: %q", got)
	}
	l.d1.exec(`DELETE FROM Membership_submissions WHERE submission_id='n1'`)
	l.clock = l.clock.Add(16 * time.Minute)
	syncMembers(t, l.testEnv)
	if l.state() != store.MergeMerged {
		t.Fatalf("state %q", l.state())
	}
	if got := mirror(); got != "m-rowan:rvale@uw.example r1:m-rowan v1:m-rowan v2:m-rowan" {
		t.Fatalf("settled, the directory has %s", got)
	}
}

// A merge that needs a person is said so once a day, without a name, and never expires.
func TestMergeUpkeepAsksForAPerson(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[1])
	l.once(func(_ http.ResponseWriter, body string) {
		l.some(body, 3)
		l.d1.exec(`UPDATE People SET site_only='edited' WHERE person_id='m-rowan'`)
		panic(http.ErrAbortHandler)
	})
	if err := l.merge(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
		t.Fatal(err)
	}
	l.settle()
	if m := l.merges()[0]; m.Problem == nil || strings.Contains(*m.Problem, "example") {
		t.Fatalf("problem: %v", m.Problem)
	}
	noted := l.auditCount("member.merge_unfinished", keptID)
	l.clock = l.clock.Add(60 * 24 * time.Hour)
	for range 3 {
		l.srv.MemberUpkeep(t.Context())
		syncMembers(t, l.testEnv)
	}
	if l.state() != store.MergeMerging || l.d1.count(`SELECT count(*) FROM People WHERE site_only='edited'`) != 1 {
		t.Fatal("the only copy is gone, or the edit is")
	}
	if noted != 1 || l.auditCount("member.merge_unfinished", keptID) != 1 {
		t.Fatal("the log doesn't say so exactly once")
	}
	if n, err := l.db.Read().StuckMerges(t.Context(), true); err != nil || len(n) != 1 {
		t.Fatalf("%v stuck, %v", n, err)
	}
	l.unsettled(false)
}

// Local changes are saved with the merge before D1 hears of it, and stay as they were.
func TestMergeSavesLocalChangesFirst(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	r := l.request()
	l.exec(`INSERT INTO member_emails(email,person_id,confirmed_at) VALUES('a1@mail.example','m-vale',1)`)
	look := func(when string) {
		t.Helper()
		got := l.merges()[0].Local
		confirmed, ok, err := got.Section("confirmed")
		if err != nil || !ok || string(confirmed.Original["a1@mail.example"]) != `{"member":"m-vale","by":null,"at":1}` || string(confirmed.Intended["a1@mail.example"]) != `{"member":"m-rowan","by":null,"at":1}` {
			t.Errorf("%s: %+v %v %v", when, confirmed, ok, err)
		}
		if marks, ok, err := got.Section("alum"); err != nil || !ok || len(marks.Original) != 0 {
			t.Errorf("%s: an empty section reads as %+v %v %v", when, marks, ok, err)
		}
		if _, ok, err := got.Section("later"); err != nil || ok {
			t.Errorf("%s: a feature that didn't exist reads as %v %v", when, ok, err)
		}
	}
	l.on(func(_ http.ResponseWriter, body string, _ func()) bool {
		if isMergeWrite(body) {
			look("before the first attempt")
		}
		return false
	})
	if err := l.locked(func(s *cfsync.Service) error { _, err := s.Merge(t.Context(), r); return err }); err != nil {
		t.Fatal(err)
	}
	look("merged")
}

// D1 makes a merge and says it refused. The officer undoes it at once, and D1 runs the same request
// again.
func TestMergeRefusedUndoneAndRunAgain(t *testing.T) {
	t.Parallel()
	eachMergeKind(t, func(t *testing.T, kind mergeKind) {
		l := newMergeLab(t, kind)
		before := l.d1.dump()
		body := l.once(func(w http.ResponseWriter, body string) {
			l.some(body, len(batchOf(t, body)))
			refuseD1(w)
		})
		_ = l.merge()
		_ = l.undo()
		l.d1.later(*body)
		l.kept("run again at once")
		l.settle()
		if err := l.undo(); err != nil {
			t.Fatal(err)
		}
		l.d1.later(*body)
		if l.state() != "" || l.d1.dump() != before {
			t.Fatalf("state %q, D1 has\n%s", l.state(), l.d1.dump())
		}
	})
}

// Random merges, undos, syncs and failing D1 calls. At every moment both originals are in D1 or in
// the private copy, and once D1 answers again it holds one end or the other.
func TestMergeRandomFailuresLoseNothing(t *testing.T) {
	t.Parallel()
	seeds, kinds := 100, slices.Concat(mergeKinds, siteKinds)
	if testing.Short() {
		seeds = 10
	}
	for seed := range seeds {
		kind := kinds[seed%len(kinds)]
		t.Run(fmt.Sprintf("%d %s", seed, kind.name), func(t *testing.T) {
			c := &mergeChaos{mergeLab: newMergeLab(t, kind), rng: rand.New(rand.NewSource(int64(seed)))}
			c.before = c.d1.dump()
			c.on(c.fail)
			for range 14 {
				c.step()
			}
			c.flush()
			c.p.on(nil)
			c.settle()
			if s := c.state(); s != "" && s != store.MergeMerged {
				t.Fatalf("still %s: %s", s, strings.Join(c.trace, " "))
			}
		})
	}
}

type mergeChaos struct {
	*mergeLab
	rng            *rand.Rand
	before, after  string
	trace, pending []string // what happened, and the requests that D1 may still run
}

// fail is what D1 does with one request.
func (c *mergeChaos) fail(w http.ResponseWriter, body string, _ func()) bool {
	how := c.rng.Intn(10)
	if !isMergeWrite(body) {
		if how == 0 {
			panic(http.ErrAbortHandler)
		}
		return false
	}
	c.trace = append(c.trace, fmt.Sprint(how))
	n := len(batchOf(c.t, body))
	some := c.rng.Intn(n + 1)
	if c.kind.atomic && some < n {
		some = 0
	}
	switch {
	case how < 4:
		return false
	case how < 6:
		c.some(body, some)
		panic(http.ErrAbortHandler)
	case how < 8:
		c.pending = append(c.pending, body)
		panic(http.ErrAbortHandler)
	case how == 8: // refused, and run later, or now and then once more
		c.some(body, some)
		c.pending = append(c.pending, body)
	case !c.kind.atomic:
		c.some(body, min(some, n-1))
	}
	refuseD1(w)
	return true
}

func (c *mergeChaos) flush() {
	for _, body := range c.pending {
		c.d1.later(body)
	}
	c.pending = nil
}

func (c *mergeChaos) step() {
	c.t.Helper()
	op := []string{"merge", "undo", "sync", "wait", "flush", "restart"}[c.rng.Intn(6)]
	c.trace = append(c.trace, op)
	switch op {
	case "merge":
		if c.merge() == nil && c.state() != store.MergeMerged {
			c.t.Fatalf("said it worked: %s", strings.Join(c.trace, " "))
		}
	case "undo":
		if c.state() != "" && c.undo() == nil && c.state() != "" {
			c.t.Fatalf("said it worked: %s", strings.Join(c.trace, " "))
		}
	case "sync":
		_ = c.svc().Run(context.Background(), nil)
		c.heard()
	case "wait":
		c.flush()
		c.settle()
	case "flush":
		c.flush()
	case "restart":
		c.restart()
	}
	c.kept(strings.Join(c.trace, " "))
	switch c.state() {
	case "":
		if c.d1.dump() != c.before {
			c.t.Fatalf("no merge, and D1 has\n%s\n%s", c.d1.dump(), strings.Join(c.trace, " "))
		}
	case store.MergeMerged:
		if c.after == "" {
			c.after = c.d1.dump()
		}
		if c.d1.dump() != c.after || c.d1.person(extraID) != 0 {
			c.t.Fatalf("merged, and D1 has\n%s\n%s", c.d1.dump(), strings.Join(c.trace, " "))
		}
	}
}
