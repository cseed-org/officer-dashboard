package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/auth"
)

// The ways a removal could lose a member's data, each reproduced in review of #245. The rule they
// hold: the saved copy is never dropped until D1 is shown to hold every row in it.

// d1Proxy sits between the dashboard and the fake D1, so a test can script one request.
type d1Proxy struct {
	*httptest.Server
	d1   *fakeD1
	mu   sync.Mutex
	hook func(w http.ResponseWriter, body string, pass func()) bool // true = handled
	ran  int                                                        // hooks that returned or dropped the connection
}

func proxyD1(t *testing.T, e *testEnv, d1 *fakeD1) *d1Proxy {
	p := &d1Proxy{d1: d1}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		pass := func() { d1.serve(w, httptest.NewRequest("POST", r.URL.Path, bytes.NewReader(raw))) }
		p.mu.Lock()
		h := p.hook
		p.mu.Unlock()
		// A dropped connection orders nothing for the race detector: this lets the next hook see what this one set.
		defer func() { p.mu.Lock(); p.ran++; p.mu.Unlock() }()
		if h == nil || !h(w, string(raw), pass) {
			pass()
		}
	}))
	t.Cleanup(p.Close)
	e.srv.cfg.Cloudflare.Client.BaseURL = p.URL
	return p
}

func (p *d1Proxy) on(h func(w http.ResponseWriter, body string, pass func()) bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hook = h
}

// later runs a request D1 had received but not finished.
func (f *fakeD1) later(body string) {
	f.serve(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body)))
}

func (f *fakeD1) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(q, args...); err != nil {
		f.t.Fatal(err)
	}
}

const (
	deletePeople = "DELETE FROM People"
	priyaAgain   = `INSERT INTO People(person_id,uw_email,first_name,last_name,major,join_date,agreed_to_membership_agreement) VALUES('m-priya','priya@uw.example','Priya','Newname','Physics','2026-11-01',1)`
)

// The connection drops, the read-back still sees the member, and D1 runs the delete afterwards.
func TestMemberRemoveKeepsTheCopyWhenD1RunsTheDeleteLate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	var late string
	p.on(func(w http.ResponseWriter, body string, pass func()) bool {
		if strings.Contains(body, deletePeople) {
			late = body
			panic(http.ErrAbortHandler)
		}
		return false
	})
	r := e.post("/api/members/m-priya/remove", map[string]any{}, owner)
	if r.Status != 502 || strings.Contains(r.str("error", "message"), "nothing was changed") || !strings.Contains(r.str("error", "message"), "did not confirm") {
		t.Fatalf("an unanswered delete must be reported as unconfirmed: %d %s", r.Status, r.Raw)
	}
	p.on(nil)
	// A sync minutes later sees the member still there. The delete can still run, so the copy stays.
	syncMembers(t, e)
	if e.scalar(`SELECT count(*) FROM member_status WHERE person_id='m-priya' AND state='removing'`) != int64(1) {
		t.Fatal("a sync right after the lost answer dropped the saved copy")
	}
	d1.later(late)
	if d1.person("m-priya") != 0 {
		t.Fatal("setup: the late delete didn't run")
	}
	syncMembers(t, e)
	// Removing again finishes it, and Undo brings every row back.
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	if e.scalar(`SELECT active FROM users WHERE id='user-ava'`) != int64(1) {
		t.Fatal("another account was turned off")
	}
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 2 {
		t.Fatal("the member was lost")
	}
}

// A refusal isn't final: D1 can still run what it refused. The copy stays until it can't any more.
func TestMemberRefusedDeleteCanStillRun(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"remove", "delete"} {
		for _, late := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, late %v", action, late), func(t *testing.T) {
				e := newEnv(t)
				d1 := withD1(t, e)
				p := proxyD1(t, e, d1)
				owner := e.owner()
				sent := ""
				p.on(func(w http.ResponseWriter, body string, _ func()) bool {
					if !strings.Contains(body, deletePeople) {
						return false
					}
					sent = body
					refuseD1(w)
					return true
				})
				wantRefusal(t, action, e.act("m-priya", action, map[string]any{"confirmName": "Priya Member"}, owner), 502, "If they are still there after that, press Sync now.")
				p.on(nil)
				e.clock = e.clock.Add(14 * time.Minute)
				e.srv.MemberUpkeep(t.Context())
				syncMembers(t, e)
				if savedCopies(e) == "none" {
					t.Fatal("the copy is gone while D1 could still delete them")
				}
				if late {
					d1.later(sent)
				}
				e.clock = e.clock.Add(2 * time.Minute)
				e.srv.MemberUpkeep(t.Context())
				list := e.mustOK(e.get("/api/members", owner))
				if !late {
					// Closed by itself: they are a member again, and can be removed.
					if savedCopies(e) != "none" || list.num("unfinishedRemovals") != 0 {
						t.Fatalf("not closed: %s", savedCopies(e))
					}
					e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
				} else if d1.person("m-priya") != 0 || list.num("unfinishedRemovals") != 1 {
					t.Fatalf("nobody is told: %s", list.Raw)
				}
				e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
				if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 2 {
					t.Fatal("the member was lost")
				}
			})
		}
	}
}

// The refused delete found them gone, and they are back by Undo. Then D1 runs it after all.
func TestMemberRefusedDeleteAfterAnUndo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	sent := ""
	p.on(func(w http.ResponseWriter, body string, pass func()) bool {
		if strings.Contains(body, deletePeople) {
			sent = body
			d1.later(body)
			refuseD1(w)
			return true
		}
		return false
	})
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	p.on(nil)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	d1.later(sent)
	syncMembers(t, e)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 2 {
		t.Fatal("the member was lost")
	}
}

// They are still on the site after a refusal, so they can change their details there. That isn't
// another registration, and doesn't keep the removal open.
func TestMemberRefusedRemovalOfSomeoneWhoEdits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	owner := e.owner()
	d1.refuse, d1.reason = deletePeople, "D1 is busy"
	expectStatus(t, "refused", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
	// The second refusal doesn't promise less than the first.
	wantRefusal(t, "again", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502, "they are an ordinary member again")
	d1.refuse = ""
	d1.exec(`UPDATE People SET major='Art' WHERE person_id='m-priya'`)
	syncMembers(t, e)
	if got := e.mustOK(e.get("/api/members/m-priya", owner)); got.str("removal", "state") != "removing" || got.at("removal", "registeredAgainOn") != nil {
		t.Fatalf("early: %s", got.Raw)
	}
	e.clock = e.clock.Add(16 * time.Minute)
	e.srv.MemberUpkeep(t.Context())
	if savedCopies(e) != "none" || d1.count(`SELECT count(*) FROM People WHERE person_id='m-priya' AND major='Art'`) != 1 {
		t.Fatalf("not closed: %s", savedCopies(e))
	}
}

// The 30 days of a removal end while a refused Delete could still take their new registration.
func TestMemberRefusedDeleteOutlivesTheThirtyDays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, e.owner()))
	d1.exec(priyaAgain)
	e.clock = e.clock.Add(30*24*time.Hour - 5*time.Minute)
	owner := e.owner()
	d1.refuse, d1.reason = deletePeople, "D1 is busy"
	wantRefusal(t, "refused", e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member", "registeredAgain": true}, owner), 502, "try again in 20 minutes")
	d1.refuse = ""
	for _, step := range []struct {
		wait time.Duration
		want string
	}{{6 * time.Minute, "removed"}, {10 * time.Minute, "expired"}} {
		e.clock = e.clock.Add(step.wait)
		e.srv.MemberUpkeep(t.Context())
		if got := e.scalar(`SELECT state FROM member_status`); got != step.want {
			t.Fatalf("%v later: %v, want %s", step.wait, got, step.want)
		}
		if got := e.mustOK(e.get("/api/members?removed=yes", owner)); (listed(got) == "m-priya") != (step.want == "removed") {
			t.Fatalf("%v later: %s", step.wait, got.Raw)
		}
	}
}

// What an expired removal knew outlives a refused one, and Undo doesn't turn its accounts on.
func TestMemberRefusedRemovalKeepsAnExpiredOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	const old = `{"accounts":[{"userId":"user-priya","wasOwner":false}],"attendance":[{"table":"reflections","id":"r-old"}],"joined":"2024-01-01"}`
	e.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json,undo_json) VALUES('m-priya','expired',1,2,'{}',?)`, old)
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	refused := func() {
		d1.refuse, d1.reason = deletePeople, "D1 is busy"
		expectStatus(t, "refused", e.post("/api/members/m-priya/remove", map[string]any{}, e.owner()), 502)
		d1.refuse = ""
	}
	refused()
	refused()
	e.clock = e.clock.Add(16 * time.Minute)
	e.srv.MemberUpkeep(t.Context())
	if got := e.scalar(`SELECT state||snapshot_json||undo_json FROM member_status`); got != "expired{}"+old {
		t.Fatalf("left: %v", got)
	}
	refused()
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, e.owner()))
	if e.scalar(`SELECT active FROM users WHERE id='user-priya'`) != int64(0) {
		t.Fatal("Undo turned an account on that this removal never turned off")
	}
}

// Closing the tab must not cancel the D1 call half way.
func TestMemberRemoveSurvivesAClosedTab(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	ctx, cancel := context.WithCancel(context.Background())
	p.on(func(w http.ResponseWriter, body string, pass func()) bool {
		if strings.Contains(body, deletePeople) {
			cancel()                           // the tab is closed
			time.Sleep(200 * time.Millisecond) // and D1 is still working on it
		}
		return false
	})
	req := httptest.NewRequest("POST", "http://localhost:8090/api/members/m-priya/remove", strings.NewReader("{}")).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(owner.cookie)
	e.h.ServeHTTP(httptest.NewRecorder(), req)
	if d1.person("m-priya") != 0 {
		t.Fatal("the removal was abandoned")
	}
	if e.scalar(`SELECT state FROM member_status WHERE person_id='m-priya'`) != "removed" {
		t.Fatal("the removal was not finished here")
	}
	p.on(nil)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 2 {
		t.Fatal("the member was lost")
	}
}

// The submissions went, the person was refused, and the read-back was refused too: no proof that
// nothing ran.
func TestMemberRemoveKeepsTheCopyWhenTheReadBackIsRefused(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"remove", "delete"} {
		t.Run(action, func(t *testing.T) {
			e := newEnv(t)
			d1 := withD1(t, e)
			p := proxyD1(t, e, d1)
			owner := e.owner()
			deleted := false
			p.on(func(w http.ResponseWriter, body string, pass func()) bool {
				if strings.Contains(body, deletePeople) {
					deleted = true
					d1.refuse, d1.reason = deletePeople, "FOREIGN KEY constraint failed"
					pass()
					d1.refuse = ""
					return true
				}
				if deleted {
					w.WriteHeader(429)
					_, _ = io.WriteString(w, `{"success":false,"errors":[{"message":"rate limited"}]}`)
				}
				return deleted
			})
			r := e.act("m-priya", action, map[string]any{"confirmName": "Priya Member"}, owner)
			if r.Status != 502 || !strings.Contains(r.str("error", "message"), "did not confirm") {
				t.Fatalf("%d %s", r.Status, r.Raw)
			}
			p.on(nil)
			if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 0 {
				t.Fatal("setup: only the submissions should be gone")
			}
			// Trying again reads a member with no submissions: the saved ones must not be replaced.
			e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
			e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
			if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 2 {
				t.Fatalf("submissions lost: %d left", d1.submissions("m-priya"))
			}
		})
	}
}

// A refusal drops the copy only when D1 shows every row, not merely as many rows.
func TestMemberRemoveRefusedKeepsTheCopyWhenRowsDiffer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	p.on(func(w http.ResponseWriter, body string, pass func()) bool {
		switch {
		case strings.Contains(body, deletePeople):
			d1.refuse, d1.reason = deletePeople, "D1 is read-only"
			pass()
			d1.refuse = ""
			// Two other submissions arrive, and the old ones can't be written back.
			d1.exec(`INSERT INTO Membership_submissions VALUES('n1','m-priya','{}','2026-11-01'),('n2','m-priya','{}','2026-11-02')`)
			d1.refuse, d1.reason = "INSERT", "D1 is read-only"
			return true
		}
		return false
	})
	r := e.post("/api/members/m-priya/remove", map[string]any{}, e.owner())
	if r.Status != 502 || strings.Contains(r.str("error", "message"), "nothing was changed") {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	if !strings.Contains(e.scalar(`SELECT snapshot_json FROM member_status WHERE person_id='m-priya'`).(string), `"s1"`) {
		t.Fatal("the only copy of their submissions was dropped")
	}
}

// A submission that lands between the snapshot and the delete is in the saved copy.
func TestMemberRemoveKeepsWhatArrivedInBetween(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	p.on(func(w http.ResponseWriter, body string, pass func()) bool {
		if strings.Contains(body, deletePeople) {
			d1.exec(`INSERT INTO Membership_submissions VALUES('s-mid','m-priya','{"mid":1}','2026-12-01')`)
			d1.exec(`UPDATE People SET major='Physics' WHERE person_id='m-priya'`)
		}
		return false
	})
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	p.on(nil)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.count(`SELECT count(*) FROM Membership_submissions WHERE submission_id='s-mid' AND payload_json='{"mid":1}'`) != 1 || d1.submissions("m-priya") != 3 {
		t.Fatal("a submission that arrived in between is gone for good")
	}
	if d1.count(`SELECT count(*) FROM People WHERE person_id='m-priya' AND major='Physics'`) != 1 {
		t.Fatal("an edit made in between was undone")
	}
}

// Someone registers again under the same ID while removed. The directory says so, and neither Undo
// nor Delete goes ahead until the officer has said what happens to the new registration.
func TestMemberRegisteredAgainNeedsAChoice(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*testEnv, *fakeD1, actor) {
		e := newEnv(t)
		d1 := withD1(t, e)
		owner := e.owner()
		e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		d1.exec(priyaAgain)
		d1.exec(`INSERT INTO Membership_submissions VALUES('n1','m-priya','{"new":1}','2026-11-01'),('n2','m-priya','{"new":2}','2026-11-02')`)
		return e, d1, owner
	}
	blocked := func(t *testing.T, e *testEnv, d1 *fakeD1, r reply) {
		t.Helper()
		if r.Status != 409 || !strings.Contains(r.str("error", "message"), "registered again") {
			t.Fatalf("want a conflict: %d %s", r.Status, r.Raw)
		}
		if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 2 {
			t.Fatal("D1 was changed")
		}
		if !strings.Contains(e.scalar(`SELECT snapshot_json FROM member_status WHERE person_id='m-priya' AND state='removed'`).(string), `"s1"`) {
			t.Fatal("the saved copy changed")
		}
	}
	t.Run("undo", func(t *testing.T) {
		e, d1, owner := setup(t)
		// Before any sync noticed, the server's own check still catches it, and flags it.
		blocked(t, e, d1, e.post("/api/members/m-priya/restore", map[string]any{}, owner))
		if got := e.mustOK(e.get("/api/members?removed=yes", owner)).str("removals", 0, "registeredAgainOn"); got != "2026-11-01" {
			t.Fatalf("registeredAgainOn = %q", got)
		}
		r := e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{"registeredAgain": true}, owner))
		if r.str("member", "last_name") != "Newname" {
			t.Fatalf("the directory must show what D1 has: %s", r.Raw)
		}
		if d1.count(`SELECT count(*) FROM People WHERE person_id='m-priya' AND last_name='Newname' AND major='Physics'`) != 1 {
			t.Fatal("the new registration was overwritten")
		}
		if d1.count(`SELECT count(*) FROM Membership_submissions WHERE submission_id IN ('s1','s2','n1','n2')`) != 4 {
			t.Fatal("the earlier submissions were not put back")
		}
		if e.scalar(`SELECT last_name FROM members_mirror WHERE person_id='m-priya'`) != "Newname" || e.scalar(`SELECT count(*) FROM members_submissions_mirror WHERE person_id='m-priya'`) != int64(4) {
			t.Fatal("the local directory doesn't match D1")
		}
	})
	t.Run("delete", func(t *testing.T) {
		e, d1, owner := setup(t)
		body := map[string]any{"confirmName": "Priya Member"}
		blocked(t, e, d1, e.deleteMember("m-priya", body, owner))
		body["registeredAgain"] = true
		e.mustOK(e.deleteMember("m-priya", body, owner))
		if d1.person("m-priya") != 0 || d1.submissions("m-priya") != 0 || e.scalar(`SELECT count(*) FROM member_status`) != int64(0) {
			t.Fatal("not deleted")
		}
	})
	t.Run("sync", func(t *testing.T) {
		e, d1, owner := setup(t)
		syncMembers(t, e)
		list := e.mustOK(e.get("/api/members?removed=yes", owner))
		if list.str("removals", 0, "registeredAgainOn") != "2026-11-01" {
			t.Fatalf("the sync didn't flag it: %s", list.Raw)
		}
		if got := listed(e.mustOK(e.get("/api/members?officer=no", owner))); got != "m-plain" {
			t.Fatalf("directory: %q", got)
		}
		d1.exec(`DELETE FROM Membership_submissions WHERE person_id='m-priya'`)
		d1.exec(`DELETE FROM People WHERE person_id='m-priya'`)
		syncMembers(t, e)
		if list := e.mustOK(e.get("/api/members?removed=yes", owner)); list.at("removals", 0, "registeredAgainOn") != nil {
			t.Fatalf("still flagged: %s", list.Raw)
		}
	})
}

// Undo is checked row by row: a submission D1 didn't take keeps the copy, whatever D1 answered.
func TestMemberUndoKeepsTheCopyUntilEveryRowIsBack(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	owner := e.owner()
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	// Another member's submission took one of the IDs.
	d1.exec(`INSERT INTO Membership_submissions VALUES('s1','m-plain','{"other":1}','2026-11-01')`)
	r := e.post("/api/members/m-priya/restore", map[string]any{}, owner)
	if r.Status == 200 || e.scalar(`SELECT count(*) FROM member_status WHERE person_id='m-priya' AND state='removed'`) != int64(1) {
		t.Fatalf("Undo said it worked with a submission missing: %d %s", r.Status, r.Raw)
	}
	if e.scalar(`SELECT count(*) FROM members_mirror WHERE person_id='m-priya'`) != int64(0) {
		t.Fatal("shown as restored")
	}
	d1.exec(`DELETE FROM Membership_submissions WHERE submission_id='s1'`)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.count(`SELECT count(*) FROM Membership_submissions WHERE person_id='m-priya' AND submission_id='s1' AND payload_json='{"q":"why?"}'`) != 1 {
		t.Fatal("not restored")
	}
}

// Remove never starts what Undo couldn't finish.
func TestMemberRemoveChecksUndoIsPossible(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		ddl    []string
		refuse string // "" = Remove and Undo both work
	}{
		"reserved word":    {[]string{`ALTER TABLE People ADD COLUMN "group" TEXT`, `UPDATE People SET "group"='blue'`}, ""},
		"space and quote":  {[]string{`ALTER TABLE People ADD COLUMN "shirt ""size" TEXT`, `UPDATE People SET "shirt ""size"='blue'`}, ""},
		"generated column": {[]string{`ALTER TABLE People ADD COLUMN full_name TEXT GENERATED ALWAYS AS (first_name||' '||last_name) VIRTUAL`}, "full_name"},
		"cascading table":  {[]string{`CREATE TABLE Site_rsvps(id TEXT PRIMARY KEY, person_id TEXT REFERENCES "people"(person_id) ON DELETE CASCADE)`, `INSERT INTO Site_rsvps VALUES('x','m-priya')`}, "Site_rsvps"},
		"set null":         {[]string{`CREATE TABLE Site_rsvps(id TEXT PRIMARY KEY, person_id TEXT REFERENCES People ON DELETE SET NULL)`, `INSERT INTO Site_rsvps VALUES('x','m-priya')`}, "Site_rsvps"},
		"plain reference":  {[]string{`CREATE TABLE Site_rsvps(id TEXT PRIMARY KEY, person_id TEXT REFERENCES People(person_id))`, `INSERT INTO Site_rsvps VALUES('x','m-plain')`}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			d1 := withD1(t, e)
			for _, q := range tc.ddl {
				d1.exec(q)
			}
			owner := e.owner()
			r := e.post("/api/members/m-priya/remove", map[string]any{}, owner)
			if tc.refuse == "" {
				e.mustOK(r)
				e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
				if strings.Contains(tc.ddl[0], "ADD COLUMN") && d1.count(`SELECT count(*) FROM People WHERE person_id='m-priya' AND `+strings.TrimSuffix(strings.Split(tc.ddl[0], "ADD COLUMN ")[1], " TEXT")+`='blue'`) != 1 {
					t.Fatal("the column was not restored")
				}
				return
			}
			if r.Status != 409 || !strings.Contains(r.str("error", "message"), tc.refuse) {
				t.Fatalf("%d %s", r.Status, r.Raw)
			}
			if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 2 || e.scalar(`SELECT count(*) FROM member_status`) != int64(0) {
				t.Fatal("a refused removal changed something")
			}
		})
	}
}

// The officer is told which account goes off, and when one stays on.
func TestMemberRemoveNamesTheAccounts(t *testing.T) {
	t.Parallel()
	account := func(r reply, path ...any) string {
		return r.str(append(path, 0, "id")...) + " " + r.str(append(path, 0, "state")...)
	}
	t.Run("another record has the email", func(t *testing.T) {
		e := newEnv(t)
		d1 := withD1(t, e)
		e.exec(`UPDATE users SET school_email='priya@uw.example',access_email='priya@uw.example' WHERE id='user-priya'`)
		d1.exec(`INSERT INTO People(person_id,personal_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-x','priya@uw.example','Someone','Else','2026-03-01',1)`)
		syncMembers(t, e)
		owner := e.owner()
		if got := account(e.mustOK(e.get("/api/members/m-priya", owner)), "accounts"); got != "user-priya shared" {
			t.Fatalf("before: %q", got)
		}
		r := e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		if e.scalar(`SELECT active FROM users WHERE id='user-priya'`) != int64(1) {
			t.Fatal("the account went off")
		}
		if r.str("removal", "access", "state") != "kept" || !strings.Contains(r.str("removal", "access", "message"), "stays on: another member record uses the same email") {
			t.Fatalf("the officer is told: %s", r.Raw)
		}
		if got := account(r, "removal", "accounts"); got != "user-priya shared" {
			t.Fatalf("after: %q", got)
		}
	})
	t.Run("a junk signup lists an officer's email", func(t *testing.T) {
		e := newEnv(t)
		d1 := withD1(t, e)
		e.exec(`UPDATE users SET school_email='ava@uw.example' WHERE id='user-ava'`)
		d1.exec(`INSERT INTO People(person_id,personal_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-spam','ava@uw.example','Spam','Signup','2026-03-01',1)`)
		syncMembers(t, e)
		owner := e.owner()
		name := e.scalar(`SELECT name FROM users WHERE id='user-ava'`).(string)
		before := e.mustOK(e.get("/api/members/m-spam", owner))
		if account(before, "accounts") != "user-ava on" || before.str("accounts", 0, "name") != name {
			t.Fatalf("before: %s", before.Raw)
		}
		if n := len(e.mustOK(e.get("/api/members/m-spam", e.officer())).list("accounts")); n != 0 {
			t.Fatal("accounts are shown to people who can't act on them")
		}
		r := e.mustOK(e.post("/api/members/m-spam/remove", map[string]any{}, owner))
		if account(r, "removal", "accounts") != "user-ava off" || r.str("removal", "accounts", 0, "name") != name {
			t.Fatalf("after: %s", r.Raw)
		}
		d := e.mustOK(e.deleteMember("m-spam", map[string]any{"confirmName": "Spam Signup"}, owner))
		if account(d, "accounts") != "user-ava off" {
			t.Fatalf("delete: %s", d.Raw)
		}
	})
}

// Delete finds attendance under an email the member no longer has, but not someone else's.
func TestMemberDeleteErasesFormerEmails(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	owner := e.owner()
	event := e.scalar(`SELECT id FROM events LIMIT 1`).(string)
	e.exec(`UPDATE users SET school_email='ava@uw.example' WHERE id='user-ava'`)
	e.exec(`INSERT INTO event_guests(id,event_id,email,name) VALUES('g-old',?,'priya@home.example','Priya Member'),('g-ava',?,'ava@uw.example','Ava')`, event, event)
	// Their record once listed an officer's email by mistake, and then a new one of their own.
	for _, email := range []string{"ava@uw.example", "priya@new.example"} {
		e.mustOK(e.do("PATCH", "/api/members/m-priya", map[string]any{"personal_email": email, "auditNote": "asked"}, owner))
	}
	e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner))
	if got := e.scalar(`SELECT email||coalesce(name,'') FROM event_guests WHERE id='g-old'`).(string); !strings.HasSuffix(got, "@removed.invalid") {
		t.Errorf("attendance under a former email: %s", got)
	}
	if got := e.scalar(`SELECT email FROM event_guests WHERE id='g-ava'`); got != "ava@uw.example" {
		t.Errorf("an officer's attendance was anonymised: %v", got)
	}
	if e.scalar(`SELECT active FROM users WHERE id='user-ava'`) != int64(1) {
		t.Error("an officer's account went off")
	}
}

// The log keeps which accounts went off, whichever action did it.
func TestMemberDeleteAfterRemoveKeepsTheAccounts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	owner := e.owner()
	e.exec(`UPDATE users SET school_email='priya@uw.example' WHERE id='user-priya'`)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner))
	if got := e.scalar(`SELECT json_extract(after_json,'$.accounts[0].userId')||json_array_length(after_json,'$.accounts') FROM audit_log WHERE entity_id='m-priya' AND action='member.deleted'`); got != "user-priya1" {
		t.Fatalf("accounts in member.deleted: %v", got)
	}
}

// Delete can't reach what the log says about the member list, so a search is logged without its text.
func TestMemberSearchesAreLoggedWithoutTheirText(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	owner := e.owner()
	e.mustOK(e.get("/api/members?q=priya@uw.example&campus=Seattle&offset=1", owner))
	expectStatus(t, "export", e.get("/api/members/export?q=priya@uw.example", owner), 200)
	log := e.scalar(`SELECT group_concat(after_json) FROM audit_log WHERE entity_type='members' AND action IN ('members.paged','members.exported')`).(string)
	if strings.Contains(log, "priya") || strings.Count(log, `"searched":true`) != 2 || !strings.Contains(log, "Seattle") {
		t.Fatalf("log: %s", log)
	}
}

func TestMemberRemoveYourselfIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	me := grant(t, e, auth.EditOfficers, auth.DeactivateAccounts)
	e.exec(`UPDATE users SET school_email='plain@uw.example' WHERE id='user-marcus'`)
	for _, action := range []string{"remove", "delete"} {
		r := e.act("m-plain", action, map[string]any{"confirmName": "Plain O'Member"}, me)
		if r.Status != 409 || !strings.Contains(r.str("error", "message"), "your own") {
			t.Fatalf("%s: %d %s", action, r.Status, r.Raw)
		}
	}
	if d1.person("m-plain") != 1 || e.scalar(`SELECT active FROM users WHERE id='user-marcus'`) != int64(1) {
		t.Fatal("something changed")
	}
}

// A refused second try says nothing about the first, which D1 may still run: the copy stays.
func TestMemberRefusedRetryKeepsTheUnconfirmedCopy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	first := ""
	p.on(func(w http.ResponseWriter, body string, pass func()) bool {
		if strings.Contains(body, deletePeople) {
			first = body
			panic(http.ErrAbortHandler)
		}
		return false
	})
	expectStatus(t, "unanswered", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
	p.on(func(w http.ResponseWriter, body string, pass func()) bool {
		if strings.Contains(body, deletePeople) {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"success":false,"errors":[{"code":7500,"message":"D1 is read-only"}]}`)
			return true
		}
		return false
	})
	expectStatus(t, "refused", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
	p.on(nil)
	d1.later(first)
	if d1.person("m-priya") != 0 || e.scalar(`SELECT count(*) FROM member_status WHERE person_id='m-priya' AND snapshot_json LIKE '%priya@uw.example%'`) != int64(1) {
		t.Fatal("the first delete ran late and no copy is left")
	}
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.person("m-priya") != 1 {
		t.Fatal("not restored")
	}
}

// An unconfirmed removal is settled by a sync only once D1 can't still be working on it, and only
// when D1 holds every saved row.
func TestMemberSyncSettlesAnUnconfirmedRemoval(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	p.on(func(w http.ResponseWriter, body string, pass func()) bool {
		if strings.Contains(body, deletePeople) {
			panic(http.ErrAbortHandler)
		}
		return false
	})
	expectStatus(t, "unanswered", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
	p.on(nil)
	kept := func(want int64, label string) {
		t.Helper()
		syncMembers(t, e)
		if got := e.scalar(`SELECT count(*) FROM member_status WHERE person_id='m-priya'`); got != want {
			t.Fatalf("%s: %v saved copies, want %d", label, got, want)
		}
	}
	kept(1, "right away")
	if e.mustOK(e.get("/api/members", owner)).num("unfinishedRemovals") != 0 {
		t.Error("reminded while D1 may still be working")
	}
	e.clock = e.clock.Add(16 * time.Minute)
	if e.mustOK(e.get("/api/members", owner)).num("unfinishedRemovals") != 1 || e.mustOK(e.get("/api/members", e.officer())).num("unfinishedRemovals") != 0 {
		t.Error("the unfinished removal isn't shown to the people who can finish it, or is shown to others")
	}
	d1.exec(`DELETE FROM Membership_submissions WHERE submission_id='s1'`)
	kept(1, "a submission is missing")
	d1.exec(`INSERT INTO Membership_submissions VALUES('s1','m-priya','{"q":"why?"}','2026-01-02')`)
	kept(0, "D1 holds every row")
	if e.scalar(`SELECT count(*) FROM audit_log WHERE entity_id='m-priya' AND action='member.remove_settled'`) != int64(1) {
		t.Error("not in the audit log")
	}
}

// After 30 days the private copy is gone and Undo with it. Delete still works by ID, and a
// potential alum is still somebody with a name.
func TestMemberDeleteAfterThirtyDays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	owner := e.owner()
	event := e.scalar(`SELECT id FROM events LIMIT 1`).(string)
	e.exec(`UPDATE users SET school_email='priya@uw.example' WHERE id='user-priya'`)
	e.exec(`INSERT INTO event_guests(id,event_id,email,name) VALUES('g-p',?,'priya@uw.example','Priya Member')`, event)
	e.mustOK(e.do("PATCH", "/api/members/m-priya", map[string]any{"major": "Math", "auditNote": "asked"}, owner))
	e.mustOK(e.do("PUT", "/api/members/m-priya/potential-alum", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-plain/remove", map[string]any{}, owner))
	e.clock = e.clock.Add(30 * 24 * time.Hour)
	owner = e.owner()
	e.srv.MemberUpkeep(context.Background())
	if got := e.scalar(`SELECT group_concat(snapshot_json||coalesce(undo_json,'')) FROM member_status`).(string); strings.Contains(got, "example") || strings.Contains(got, "Priya") {
		t.Fatalf("the private copy is still here: %s", got)
	}
	if e.scalar(`SELECT email FROM event_guests WHERE id='g-p'`) != "priya@uw.example" {
		t.Fatal("expiry erased more than the private copy")
	}
	list := e.mustOK(e.get("/api/members?removed=yes", owner))
	if listed(list) != "" || len(list.list("pastRemovals")) != 2 {
		t.Fatalf("list: %s", list.Raw)
	}
	if got := e.mustOK(e.get("/api/members?removed=yes&q=priya", owner)); len(got.list("pastRemovals")) != 1 || got.str("pastRemovals", 0, "name") != "Priya Member" || got.at("pastRemovals", 0, "potentialAlum") != true {
		t.Fatalf("the mark lost its name: %s", got.Raw)
	}
	// The name is the mark's, so it is Admin's to see.
	editor := grant(t, e, auth.EditOfficers)
	if got := e.mustOK(e.get("/api/members?removed=yes", editor)); len(got.list("pastRemovals")) != 2 || strings.Contains(string(got.Raw), "Priya") {
		t.Fatalf("to an editor: %s", got.Raw)
	}
	expectStatus(t, "undo", e.post("/api/members/m-priya/restore", map[string]any{}, owner), 404)
	expectStatus(t, "open", e.get("/api/members/m-priya", owner), 404)
	expectStatus(t, "wrong name", e.deleteMember("m-priya", map[string]any{"confirmName": "Plain"}, owner), 400)
	expectStatus(t, "never a member", e.deleteMember("nobody", map[string]any{"confirmName": "nobody"}, owner), 404)
	e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner))
	e.mustOK(e.deleteMember("m-plain", map[string]any{"confirmName": "m-plain"}, editor))
	if got := e.scalar(`SELECT email||coalesce(name,'') FROM event_guests WHERE id='g-p'`).(string); !strings.HasSuffix(got, "@removed.invalid") {
		t.Errorf("attendance: %s", got)
	}
	if e.scalar(`SELECT count(*) FROM member_status`) != int64(0) || e.scalar(`SELECT count(*) FROM member_flags`) != int64(0) {
		t.Error("something is left")
	}
	if got := e.scalar(`SELECT group_concat(coalesce(before_json,'')||coalesce(after_json,'')) FROM audit_log WHERE entity_type='member' AND entity_id='m-priya'`).(string); strings.Contains(got, "Priya") || !strings.Contains(got, "user-priya") {
		t.Errorf("audit log: %s", got)
	}
	if len(e.mustOK(e.get("/api/members?removed=yes", owner)).list("pastRemovals")) != 0 {
		t.Error("still listed")
	}
}

// Back in the directory after the 30 days: an ordinary member again.
func TestMemberBackAfterThirtyDays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	owner := e.owner()
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.clock = e.clock.Add(31 * 24 * time.Hour)
	owner = e.owner()
	e.srv.MemberUpkeep(context.Background())
	d1.exec(priyaAgain)
	r := e.deleteMember("m-priya", map[string]any{"confirmName": "m-priya"}, owner)
	if r.Status != 409 || !strings.Contains(r.str("error", "message"), "Run a sync") || d1.person("m-priya") != 1 {
		t.Fatalf("deleted a registration nobody has seen: %d %s", r.Status, r.Raw)
	}
	syncMembers(t, e)
	if got := e.mustOK(e.get("/api/members?removed=yes", owner)); len(got.list("pastRemovals")) != 0 {
		t.Fatalf("listed as removed: %s", got.Raw)
	}
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.count(`SELECT count(*) FROM People WHERE person_id='m-priya' AND last_name='Newname'`) != 1 {
		t.Fatal("not restored")
	}
}

// Nobody is reminded about a removal that ran, and once a day about one that didn't.
func TestMemberUpkeepRemindsAboutUnfinishedRemovals(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	sent := 0
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "Priya") || strings.Contains(string(raw), "m-priya") {
			t.Errorf("the reminder names them: %s", raw)
		}
		sent++
		w.WriteHeader(204)
	}))
	defer hook.Close()
	e.srv.cfg.Alerts.SetURL(hook.URL)
	e.srv.cfg.Alerts.Now = func() time.Time { return e.clock }
	e.mustOK(e.post("/api/members/m-plain/remove", map[string]any{}, e.owner()))
	e.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('m-priya','removing',?,?,'{"person":{"person_id":"m-priya"},"submissions":[]}')`, e.clock.UnixMilli(), e.clock.Add(time.Hour).UnixMilli())
	for _, step := range []struct {
		after time.Duration
		want  int
	}{{0, 0}, {time.Hour, 1}, {time.Hour, 1}, {24 * time.Hour, 2}, {40 * 24 * time.Hour, 3}} {
		e.clock = e.clock.Add(step.after)
		e.srv.MemberUpkeep(context.Background())
		if sent != step.want {
			t.Fatalf("after %s: %d reminders, want %d", step.after, sent, step.want)
		}
	}
	if e.scalar(`SELECT snapshot_json FROM member_status WHERE person_id='m-priya'`) == "{}" {
		t.Fatal("the only copy of an unconfirmed removal was erased")
	}
}

// An agent acting for someone with Edit officers doesn't get the private copies.
func TestMemberRemovedIsHiddenFromAgents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	_, tokens := connectAgent(t, e, "user-leadership", "Agent")
	agent := tokens.str("access_token")
	if text, isErr := toolCall(e, agent, "get_member", map[string]any{"id": "m-priya"}); isErr || !strings.Contains(text, "priya@uw.example") {
		t.Fatalf("setup: %s", text)
	}
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, e.owner()))
	if text, isErr := toolCall(e, agent, "get_member", map[string]any{"id": "m-priya"}); !isErr || strings.Contains(text, "priya@uw.example") {
		t.Errorf("get_member: %s", text)
	}
	for _, tool := range []string{"list_members", "export_members_csv"} {
		if text, isErr := toolCall(e, agent, tool, map[string]any{"removed": "yes"}); !isErr || strings.Contains(text, "priya@uw.example") {
			t.Errorf("%s: %s", tool, text)
		}
	}
}

func TestMemberRemoveDoubleClick(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	owner := e.owner()
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = e.post("/api/members/m-priya/remove", map[string]any{}, owner).Status
		}()
	}
	wg.Wait()
	ok := 0
	for _, c := range codes {
		if c == 200 {
			ok++
		}
	}
	if ok != 1 || e.scalar(`SELECT count(*) FROM audit_log WHERE entity_id='m-priya' AND action='member.removed'`) != int64(1) {
		t.Fatalf("not exactly one removal: %v", codes)
	}
}
