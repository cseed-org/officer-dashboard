package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Rarer ways to lose or erase data, found when #245 was rechecked. "Late" means D1 runs a request
// after its connection dropped.

const priyaNewID = `INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-new','priya@uw.example','Priya','Member','2026-11-01',1)`

// dropDeletes drops the connection on every delete without running it, and keeps the last one.
// With deaf, nothing that follows is answered either, so the read-back fails too.
func (p *d1Proxy) dropDeletes(deaf bool) *string {
	body := ""
	p.on(func(w http.ResponseWriter, b string, pass func()) bool {
		if strings.Contains(b, deletePeople) {
			body = b
			panic(http.ErrAbortHandler)
		}
		if deaf && body != "" {
			panic(http.ErrAbortHandler)
		}
		return false
	})
	return &body
}

// loseDelete runs the delete and answers nothing from then on.
func (p *d1Proxy) loseDelete() {
	lost := false
	p.on(func(w http.ResponseWriter, b string, pass func()) bool {
		if strings.Contains(b, deletePeople) {
			p.d1.later(b)
			lost = true
		}
		if lost {
			panic(http.ErrAbortHandler)
		}
		return false
	})
}

func savedCopies(e *testEnv) string {
	return fmt.Sprint(e.scalar(`SELECT coalesce(group_concat(person_id||':'||snapshot_json),'none') FROM member_status`))
}

func undoTwice(t *testing.T, start func(e *testEnv, p *d1Proxy, owner actor) (late string)) {
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	late := start(e, p, owner)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	// Undo is done for everyone: an ordinary member, who can be edited.
	if got := e.mustOK(e.get("/api/members/m-priya", owner)); got.at("removal") != nil {
		t.Fatalf("still removed: %s", got.Raw)
	}
	if got := listed(e.mustOK(e.get("/api/members?removed=yes", owner))); got != "" {
		t.Fatalf("still listed as removed: %s", got)
	}
	e.mustOK(e.do("PATCH", "/api/members/m-priya", map[string]any{"major": "Math", "auditNote": "asked"}, owner))
	if late == "" {
		// Nothing arrives late: a sync drops the copy, but only once nothing can.
		syncMembers(t, e)
		if savedCopies(e) == "none" {
			t.Fatal("the copy was dropped while the first delete can still run")
		}
		e.clock = e.clock.Add(16 * time.Minute)
		syncMembers(t, e)
		if got := savedCopies(e); got != "none" {
			t.Fatalf("the copy outlived its use: %s", got)
		}
		return
	}
	d1.later(late)
	if d1.person("m-priya") != 0 || !strings.Contains(savedCopies(e), `"s1"`) || !strings.Contains(savedCopies(e), "Math") {
		t.Fatalf("no full copy is left: %s", savedCopies(e))
	}
	syncMembers(t, e)
	got := e.mustOK(e.get("/api/members?removed=yes", owner))
	if listed(got) != "m-priya" || got.str("removals", 0, "state") != "restored" || got.str("removals", 0, "mismatch") != "gone" || got.num("unfinishedRemovals") != 1 {
		t.Fatalf("nobody is told: %s", got.Raw)
	}
	e.clock = e.clock.Add(16 * time.Minute)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 2 || savedCopies(e) != "none" {
		t.Fatalf("not put back: %s", savedCopies(e))
	}
}

// Undo doesn't make the officer wait, but the copy stays while an unanswered delete can still run.
func TestMemberUndoKeepsTheCopyWhileADeleteCanRunLate(t *testing.T) {
	t.Parallel()
	retried := func(e *testEnv, p *d1Proxy, owner actor) string {
		late := p.dropDeletes(false)
		expectStatus(e.t.(*testing.T), "unanswered", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
		p.on(nil)
		e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner)) // mustn't clear the first
		return *late
	}
	t.Run("removed twice", func(t *testing.T) { undoTwice(t, retried) })
	t.Run("nothing arrives late", func(t *testing.T) {
		undoTwice(t, func(e *testEnv, p *d1Proxy, owner actor) string {
			retried(e, p, owner)
			return ""
		})
	})
	t.Run("delete, then undo instead", func(t *testing.T) {
		undoTwice(t, func(e *testEnv, p *d1Proxy, owner actor) string {
			e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
			late := p.dropDeletes(true)
			expectStatus(e.t.(*testing.T), "unanswered", e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner), 502)
			p.on(nil)
			return *late
		})
	})
	t.Run("undo instead of removing again", func(t *testing.T) {
		undoTwice(t, func(e *testEnv, p *d1Proxy, owner actor) string {
			late := p.dropDeletes(false)
			expectStatus(e.t.(*testing.T), "unanswered", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
			p.on(nil)
			return *late
		})
	})
}

// A member whose copy is still kept after an Undo can be removed or deleted like any other.
func TestMemberActionsWhileTheCopyIsKept(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"remove", "delete"} {
		e := newEnv(t)
		d1 := withD1(t, e)
		p := proxyD1(t, e, d1)
		owner := e.owner()
		p.dropDeletes(false)
		expectStatus(t, "unanswered", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
		p.on(nil)
		e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
		if r := e.post("/api/members/m-priya/restore", map[string]any{}, owner); r.Status != 409 {
			t.Errorf("a second Undo: %d", r.Status)
		}
		// Officers without Edit officers see an ordinary member.
		e.mustOK(e.get("/api/members/m-priya", e.officer()))
		// Refused: D1 may still run it, so they are unsettled until a sync.
		d1.refuse, d1.reason = deletePeople, "D1 is busy"
		expectStatus(t, "refused", e.act("m-priya", action, map[string]any{"confirmName": "Priya Member"}, owner), 502)
		d1.refuse = ""
		if got := e.mustOK(e.get("/api/members/m-priya", owner)); got.str("removal", "state") != "removing" || savedCopies(e) == "none" || d1.submissions("m-priya") != 2 {
			t.Fatalf("after a refusal: %s", got.Raw)
		}
		e.mustOK(e.act("m-priya", action, map[string]any{"confirmName": "Priya Member"}, owner))
		if d1.person("m-priya") != 0 || (savedCopies(e) == "none") != (action == "delete") {
			t.Fatalf("%s: %s", action, savedCopies(e))
		}
	}
}

// Delete erases names and emails for good, so it has to be sure whose they are.
func TestMemberDeleteLeavesOtherPeoplesAttendance(t *testing.T) {
	t.Parallel()
	guest := func(e *testEnv, id, email string, name any) {
		e.exec(`INSERT INTO event_guests(id,event_id,email,name) SELECT ?,id,?,? FROM events LIMIT 1 OFFSET ?`, id, email, name, e.scalar(`SELECT count(*) FROM event_guests WHERE email=?`, email))
	}
	is := func(e *testEnv, id string) string {
		return fmt.Sprint(e.scalar(`SELECT email FROM event_guests WHERE id=?`, id))
	}
	t.Run("another removed member", func(t *testing.T) {
		e := newEnv(t)
		d1 := withD1(t, e)
		owner := e.owner()
		guest(e, "g-plain", "plain@uw.example", "Plain O'Member")
		d1.exec(`UPDATE People SET personal_email='plain@uw.example' WHERE person_id='m-priya'`)
		syncMembers(t, e)
		e.mustOK(e.post("/api/members/m-plain/remove", map[string]any{}, owner))
		r := e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner))
		if is(e, "g-plain") != "plain@uw.example" {
			t.Error("erased the attendance of a removed member who can still be undone")
		}
		if len(r.list("attendanceKept")) != 1 || r.str("attendanceKept", 0, "email") != "plain@uw.example" || r.str("attendanceKept", 0, "reason") != "earlier_removal" {
			t.Errorf("not said: %s", r.Raw)
		}
	})
	t.Run("a new ID the dashboard hasn't seen", func(t *testing.T) {
		e := newEnv(t)
		d1 := withD1(t, e)
		owner := e.owner()
		guest(e, "g-p", "priya@uw.example", "Priya Member")
		e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		d1.exec(priyaNewID)
		e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner))
		if is(e, "g-p") != "priya@uw.example" {
			t.Error("erased the attendance of the new record")
		}
	})
	t.Run("D1 can't say", func(t *testing.T) {
		e := newEnv(t)
		d1 := withD1(t, e)
		p := proxyD1(t, e, d1)
		owner := e.owner()
		guest(e, "g-p", "priya@uw.example", "Priya Member")
		p.on(func(w http.ResponseWriter, b string, pass func()) bool {
			if strings.Contains(b, "lower(trim(uw_email))") {
				panic(http.ErrAbortHandler)
			}
			return false
		})
		expectStatus(t, "delete", e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner), 502)
		if is(e, "g-p") != "priya@uw.example" {
			t.Error("erased without knowing")
		}
		p.on(nil)
		e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner))
		if !strings.HasSuffix(is(e, "g-p"), "@removed.invalid") {
			t.Error("the second try left it")
		}
	})
	t.Run("a corrected typo", func(t *testing.T) {
		e := newEnv(t)
		withD1(t, e)
		owner := e.owner()
		// Pat's, with one event where no name came along; and Priya's own former address.
		guest(e, "g-pat", "p.member@home.example", "Pat Member")
		guest(e, "g-pat2", "p.member@home.example", nil)
		guest(e, "g-old", "old.priya@home.example", " priya  MEMBER")
		guest(e, "g-old2", "old.priya@home.example", "Pri Member")
		guest(e, "g-blank", "blank@home.example", nil)
		for _, email := range []string{"p.member@home.example", "old.priya@home.example", "blank@home.example", "priya.m@home.example"} {
			e.mustOK(e.do("PATCH", "/api/members/m-priya", map[string]any{"personal_email": email, "auditNote": "typo"}, owner))
		}
		r := e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner))
		if is(e, "g-pat") != "p.member@home.example" || is(e, "g-pat2") != "p.member@home.example" {
			t.Error("erased a stranger's attendance")
		}
		for _, id := range []string{"g-old", "g-old2", "g-blank"} {
			if !strings.HasSuffix(is(e, id), "@removed.invalid") {
				t.Errorf("%s is theirs and was left: %s", id, is(e, id))
			}
		}
		if len(r.list("attendanceKept")) != 1 || r.str("attendanceKept", 0, "email") != "p.member@home.example" || r.num("attendanceKept", 0, "rows") != 2 || r.str("attendanceKept", 0, "reason") != "other_name" {
			t.Errorf("not said: %s", r.Raw)
		}
		if log := fmt.Sprint(e.scalar(`SELECT after_json FROM audit_log WHERE action='member.deleted'`)); strings.Contains(log, "p.member") || !strings.Contains(log, `"attendanceRowsKept":2`) {
			t.Errorf("audit log: %s", log)
		}
	})
}

// D1 made the first delete, nobody heard, and they registered again before it was finished.
func TestMemberRegisteredAgainWhileUnconfirmed(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T) (*testEnv, *fakeD1, actor) {
		e := newEnv(t)
		d1 := withD1(t, e)
		p := proxyD1(t, e, d1)
		owner := e.owner()
		p.loseDelete()
		expectStatus(t, "unheard", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
		p.on(nil)
		d1.exec(priyaAgain)
		d1.exec(`INSERT INTO Membership_submissions VALUES('n1','m-priya','{"new":1}','2026-11-01')`)
		return e, d1, owner
	}
	for _, action := range []string{"remove", "delete"} {
		t.Run(action, func(t *testing.T) {
			e, d1, owner := start(t)
			r := e.act("m-priya", action, map[string]any{"confirmName": "Priya Member"}, owner)
			if r.Status != 409 || !strings.Contains(r.str("error", "message"), "registered again") || d1.person("m-priya") != 1 {
				t.Fatalf("not asked: %d %s", r.Status, r.Raw)
			}
			r = e.mustOK(e.act("m-priya", action, map[string]any{"confirmName": "Priya Member", "registeredAgain": true}, owner))
			if d1.person("m-priya") != 0 {
				t.Fatal("not removed")
			}
			if action == "delete" {
				return
			}
			// The earlier details are what Undo promises; every form they sent is in the copy.
			if got := savedCopies(e); !strings.Contains(got, `"last_name":"Member"`) || !strings.Contains(got, `"s1"`) || !strings.Contains(got, `"n1"`) {
				t.Fatalf("the copy: %s", got)
			}
			e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
			if d1.count(`SELECT count(*) FROM People WHERE person_id='m-priya' AND last_name='Member'`) != 1 || d1.submissions("m-priya") != 3 {
				t.Fatal("the earlier details didn't come back")
			}
		})
	}
	t.Run("sync flags it, undo keeps the new one", func(t *testing.T) {
		e, d1, owner := start(t)
		syncMembers(t, e)
		if got := e.mustOK(e.get("/api/members?removed=yes", owner)); got.str("removals", 0, "registeredAgainOn") != "2026-11-01" {
			t.Fatalf("not flagged: %s", got.Raw)
		}
		expectStatus(t, "unasked", e.post("/api/members/m-priya/restore", map[string]any{}, owner), 409)
		e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{"registeredAgain": true}, owner))
		if d1.count(`SELECT count(*) FROM People WHERE person_id='m-priya' AND last_name='Newname'`) != 1 || d1.submissions("m-priya") != 3 {
			t.Fatal("not merged")
		}
		e.clock = e.clock.Add(16 * time.Minute)
		syncMembers(t, e)
		if savedCopies(e) != "none" {
			t.Fatal("not settled")
		}
	})
}

// A refusal puts back what D1 had, not what the copy has. The copy then has both.
func TestMemberRefusedDeleteWritesNothingOldBack(t *testing.T) {
	t.Parallel()
	for _, refuse := range []string{"DELETE FROM Membership_submissions", deletePeople} {
		e := newEnv(t)
		d1 := withD1(t, e)
		owner := e.owner()
		e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		d1.exec(priyaAgain)
		d1.exec(`INSERT INTO Membership_submissions VALUES('n1','m-priya','{"new":1}','2026-11-01')`)
		d1.refuse, d1.reason = refuse, "D1 is busy"
		r := e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member", "registeredAgain": true}, owner)
		d1.refuse = ""
		if r.Status != 502 || !strings.Contains(r.str("error", "message"), "Nothing is known to have changed") {
			t.Fatalf("%d %s", r.Status, r.Raw)
		}
		if d1.submissions("m-priya") != 1 || d1.count(`SELECT count(*) FROM Membership_submissions WHERE submission_id='n1'`) != 1 {
			t.Errorf("%s refused: D1 has %d submissions", refuse, d1.submissions("m-priya"))
		}
		if got := e.scalar(`SELECT state||snapshot_json FROM member_status`).(string); !strings.HasPrefix(got, "removed") || !strings.Contains(got, `"s1"`) || !strings.Contains(got, `"n1"`) {
			t.Errorf("%s refused: the copy is %s", refuse, got)
		}
	}
}

// After an Undo that didn't finish, D1 has them and the dashboard says removed. The sync says so.
func TestMemberSyncFlagsAnUnfinishedUndo(t *testing.T) {
	t.Parallel()
	for name, breakUndo := range map[string]func(e *testEnv, d1 *fakeD1, p *d1Proxy, undo func() reply){
		"late": func(e *testEnv, d1 *fakeD1, p *d1Proxy, undo func() reply) {
			late := ""
			p.on(func(w http.ResponseWriter, b string, pass func()) bool {
				if strings.Contains(b, "INSERT INTO People") {
					late = b
					panic(http.ErrAbortHandler)
				}
				return false
			})
			expectStatus(e.t.(*testing.T), "late", undo(), 502)
			p.on(nil)
			d1.later(late)
		},
		"partly refused": func(e *testEnv, d1 *fakeD1, p *d1Proxy, undo func() reply) {
			d1.refuse, d1.reason = "INSERT INTO Membership_submissions", "D1 is busy"
			r := undo()
			d1.refuse = ""
			if r.Status != 502 || !strings.Contains(r.str("error", "message"), "part of their record") {
				e.t.Errorf("%d %s", r.Status, r.Raw)
			}
		},
		"restarted": func(e *testEnv, d1 *fakeD1, p *d1Proxy, undo func() reply) {
			e.exec(`CREATE TRIGGER boom BEFORE INSERT ON audit_log WHEN NEW.action='member.restored' BEGIN SELECT RAISE(ABORT,'restart'); END`)
			r := undo()
			e.exec(`DROP TRIGGER boom`)
			// Remove leaves an account on when it stops half way; Undo leaves it off.
			if r.Status != 502 || !strings.Contains(r.str("error", "message"), "may still be off") {
				e.t.Errorf("%d %s", r.Status, r.Raw)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			d1 := withD1(t, e)
			p := proxyD1(t, e, d1)
			owner := e.owner()
			e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
			breakUndo(e, d1, p, func() reply { return e.post("/api/members/m-priya/restore", map[string]any{}, owner) })
			if d1.person("m-priya") != 1 {
				t.Fatal("setup: D1 doesn't have them")
			}
			syncMembers(t, e)
			got := e.mustOK(e.get("/api/members?removed=yes", owner))
			if listed(got) != "m-priya" || got.str("removals", 0, "mismatch") != "back" || got.at("removals", 0, "registeredAgainOn") != nil || got.num("unfinishedRemovals") != 1 {
				t.Fatalf("nobody is told: %s", got.Raw)
			}
			e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
			if d1.submissions("m-priya") != 2 || e.mustOK(e.get("/api/members", owner)).num("unfinishedRemovals") != 0 {
				t.Fatal("Undo didn't finish it")
			}
		})
	}
}

// A trigger can change rows nobody has a copy of, or stop a delete without an error.
func TestMemberRemoveRefusesTriggers(t *testing.T) {
	t.Parallel()
	for name, ddl := range map[string]string{
		"wipe":     `CREATE TRIGGER wipe AFTER DELETE ON People BEGIN DELETE FROM Site_rsvps WHERE person_id=OLD.person_id; END`,
		"keep all": `CREATE TRIGGER "keep all" BEFORE DELETE ON people BEGIN SELECT RAISE(IGNORE); END`,
		"archive":  `CREATE TRIGGER archive AFTER INSERT ON "Membership_submissions" BEGIN DELETE FROM Site_rsvps; END`,
	} {
		for _, action := range []string{"remove", "delete"} {
			e := newEnv(t)
			d1 := withD1(t, e)
			d1.exec(`CREATE TABLE Site_rsvps(id TEXT PRIMARY KEY, person_id TEXT)`)
			d1.exec(`INSERT INTO Site_rsvps VALUES('x','m-priya')`)
			d1.exec(ddl)
			r := e.act("m-priya", action, map[string]any{"confirmName": "Priya Member"}, e.owner())
			if r.Status != 409 || !strings.Contains(r.str("error", "message"), "“"+name+"”") || d1.person("m-priya") != 1 || d1.count(`SELECT count(*) FROM Site_rsvps`) != 1 || savedCopies(e) != "none" {
				t.Errorf("%s with %s: %d %s", action, name, r.Status, r.Raw)
			}
		}
	}
	// One on a table of its own is none of our business.
	e := newEnv(t)
	d1 := withD1(t, e)
	d1.exec(`CREATE TABLE Site_rsvps(id TEXT PRIMARY KEY)`)
	d1.exec(`CREATE TRIGGER other AFTER DELETE ON Site_rsvps BEGIN SELECT 1; END`)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, e.owner()))
}

// Added after the check: D1 says OK and still has them, so it isn't "removed".
func TestMemberRemoveChecksTheyAreGone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	p.on(func(w http.ResponseWriter, b string, pass func()) bool {
		if strings.Contains(b, deletePeople) {
			d1.exec(`CREATE TRIGGER keep BEFORE DELETE ON People BEGIN SELECT RAISE(IGNORE); END`)
		}
		return false
	})
	r := e.post("/api/members/m-priya/remove", map[string]any{}, e.owner())
	if r.Status != 502 || d1.person("m-priya") != 1 || !strings.Contains(savedCopies(e), `"s1"`) {
		t.Fatalf("%d %s, copy %s", r.Status, r.Raw, savedCopies(e))
	}
}

// Their email is on another record now, so D1 can't take the old one back.
func TestMemberUndoNamesTheRecordInTheWay(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	owner := e.owner()
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	d1.exec(priyaNewID)
	r := e.post("/api/members/m-priya/restore", map[string]any{}, owner)
	msg := r.str("error", "message")
	if r.Status != 409 || !strings.Contains(msg, "Priya Member") || !strings.Contains(msg, "m-new") || strings.Contains(msg, "UNIQUE") || savedCopies(e) == "none" {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
}

// D1 says OK but didn't write every row: Undo has to look, not trust it.
func TestMemberUndoDoesNotTrustAnOK(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	p.on(func(w http.ResponseWriter, b string, pass func()) bool {
		if !strings.Contains(b, "INSERT INTO People") {
			return false
		}
		var body struct{ Batch []json.RawMessage }
		_ = json.Unmarshal([]byte(b), &body)
		first, _ := json.Marshal(map[string]any{"batch": body.Batch[:1]})
		d1.later(string(first))
		results := []any{}
		for range body.Batch {
			results = append(results, map[string]any{"success": true, "results": []any{}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": results, "errors": []any{}})
		return true
	})
	expectStatus(t, "undo", e.post("/api/members/m-priya/restore", map[string]any{}, owner), 502)
	if !strings.Contains(savedCopies(e), `"s2"`) {
		t.Fatal("the copy was dropped")
	}
}

// A lost answer can hide a row that arrived just before the delete, so the log says it was lost.
func TestMemberAuditSaysTheAnswerWasLost(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	owner := e.owner()
	d1.lose = deletePeople
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	d1.lose = ""
	e.mustOK(e.post("/api/members/m-plain/remove", map[string]any{}, owner))
	for id, want := range map[string]bool{"m-priya": true, "m-plain": false} {
		log := fmt.Sprint(e.scalar(`SELECT after_json FROM audit_log WHERE action='member.removed' AND entity_id=?`, id))
		if strings.Contains(log, `"d1":"answer lost"`) != want {
			t.Errorf("%s: %s", id, log)
		}
	}
	// Unanswered, though it ran: Undo keeps the copy, as another delete may be on its way.
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if savedCopies(e) == "none" {
		t.Error("the copy was dropped")
	}
	e.srv.MemberUpkeep(context.Background())
}
