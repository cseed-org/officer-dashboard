package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Cases from the second recheck of #245: what happens around a saved copy while it is kept.

// priyaElsewhere is a new registration under the same ID with an email of its own.
var priyaElsewhere = strings.Replace(priyaAgain, "'priya@uw.example'", "'pri.new@uw.example'", 1)

// unheardRemoval: D1 made the delete, nobody heard, and they registered again since.
func unheardRemoval(t *testing.T, registered string) (*testEnv, *fakeD1, *d1Proxy, actor) {
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	p.loseDelete()
	expectStatus(t, "unheard", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
	p.on(nil)
	d1.exec(registered)
	return e, d1, p, owner
}

// An edit of the new record mustn't replace the only copy of the earlier one.
func TestMemberEditLeavesTheCopyOfAnotherRecord(t *testing.T) {
	t.Parallel()
	for _, synced := range []bool{false, true} {
		e, _, _, owner := unheardRemoval(t, priyaAgain)
		if synced {
			syncMembers(t, e)
		}
		e.mustOK(e.do("PATCH", "/api/members/m-priya", map[string]any{"major": "History", "auditNote": "asked"}, owner))
		if got := savedCopies(e); !strings.Contains(got, `"last_name":"Member"`) || strings.Contains(got, "History") {
			t.Errorf("synced %v: the edit changed the copy: %s", synced, got)
		}
		syncMembers(t, e)
		if got := e.mustOK(e.get("/api/members?removed=yes", owner)); got.str("removals", 0, "registeredAgainOn") != "2026-11-01" {
			t.Errorf("synced %v: nobody is asked any more: %s", synced, got.Raw)
		}
	}
}

// The registration an action takes along has emails of its own. They have to survive a try that
// stops after D1 deleted it, or the account stays on and their name stays on past events.
func TestMemberRetryRemembersTheNewRegistration(t *testing.T) {
	t.Parallel()
	own := func(t *testing.T, e *testEnv) {
		e.exec(`UPDATE users SET school_email='pri.new@uw.example' WHERE id='user-priya'`)
		e.exec(`INSERT INTO event_guests(id,event_id,email,name) SELECT 'g-n',id,'pri.new@uw.example','Priya Newname' FROM events LIMIT 1`)
	}
	off := func(t *testing.T, e *testEnv, r reply) {
		t.Helper()
		e.mustOK(r)
		if e.scalar(`SELECT active FROM users WHERE id='user-priya'`) != int64(0) {
			t.Errorf("the officer account is still on: %s", r.Raw)
		}
	}
	erased := func(t *testing.T, e *testEnv) {
		t.Helper()
		if got := fmt.Sprint(e.scalar(`SELECT email||coalesce(name,'') FROM event_guests WHERE id='g-n'`)); !strings.HasSuffix(got, "@removed.invalid") {
			t.Errorf("their name is still on a past event: %s", got)
		}
	}
	both := map[string]any{"confirmName": "Priya Member", "registeredAgain": true}
	again := map[string]any{"confirmName": "Priya Member"}
	fail := func(e *testEnv, action string) {
		e.exec(`CREATE TRIGGER boom BEFORE INSERT ON audit_log WHEN NEW.action='` + action + `' BEGIN SELECT RAISE(ABORT,'restart'); END`)
	}

	for _, how := range []string{"restart", "lost"} {
		t.Run("delete, "+how, func(t *testing.T) {
			e := newEnv(t)
			d1 := withD1(t, e)
			p := proxyD1(t, e, d1)
			owner := e.owner()
			own(t, e)
			e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
			d1.exec(priyaElsewhere)
			if how == "lost" {
				p.loseDelete()
			} else {
				fail(e, "member.deleted")
			}
			expectStatus(t, "first", e.deleteMember("m-priya", both, owner), 502)
			p.on(nil)
			e.exec(`DROP TRIGGER IF EXISTS boom`)
			r := e.deleteMember("m-priya", again, owner)
			off(t, e, r)
			erased(t, e)
			if len(r.list("accounts")) != 1 {
				t.Errorf("the account isn't named: %s", r.Raw)
			}
		})
	}

	t.Run("remove, restart", func(t *testing.T) {
		e, _, _, owner := unheardRemoval(t, priyaElsewhere)
		own(t, e)
		fail(e, "member.removed")
		expectStatus(t, "first", e.post("/api/members/m-priya/remove", both, owner), 502)
		e.exec(`DROP TRIGGER boom`)
		off(t, e, e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		// Later, and even once the copy has expired, Delete still knows that email.
		e.clock = e.clock.Add(31 * 24 * time.Hour)
		owner = e.owner()
		e.srv.MemberUpkeep(context.Background())
		if got := fmt.Sprint(e.scalar(`SELECT undo_json FROM member_status`)); strings.Contains(got, "pri.new") || strings.Contains(got, "Newname") {
			t.Errorf("kept after 30 days: %s", got)
		}
		e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "m-priya"}, owner))
		erased(t, e)
	})

	// Who else has these emails is asked first, so a failed read changes nothing.
	t.Run("emails unread", func(t *testing.T) {
		e := newEnv(t)
		d1 := withD1(t, e)
		p := proxyD1(t, e, d1)
		owner := e.owner()
		own(t, e)
		e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		d1.exec(priyaElsewhere)
		before := savedCopies(e)
		p.on(func(w http.ResponseWriter, b string, pass func()) bool {
			if strings.Contains(b, "lower(trim(uw_email))") {
				panic(http.ErrAbortHandler)
			}
			return false
		})
		r := e.deleteMember("m-priya", both, owner)
		p.on(nil)
		if r.Status != 502 || !strings.Contains(r.str("error", "message"), "nothing was changed") || d1.person("m-priya") != 1 || savedCopies(e) != before {
			t.Fatalf("%d %s", r.Status, r.Raw)
		}
		off(t, e, e.deleteMember("m-priya", both, owner))
		erased(t, e)
	})
}

// Remove, Undo and Delete only send DELETE and INSERT, so a trigger that can't run for those, or
// that only checks a new row, is harmless.
func TestMemberRemoveAllowsHarmlessTriggers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	d1.exec(`CREATE TABLE Other(person_id TEXT)`)
	for _, tc := range []struct {
		ok  bool
		ddl string
	}{
		{true, `CREATE TRIGGER check_new BEFORE INSERT ON People WHEN NEW.uw_email NOT LIKE '%@uw.example' BEGIN SELECT RAISE(ABORT,'domain'); END`},
		{true, `CREATE TRIGGER IF NOT EXISTS check_case BEFORE INSERT ON People FOR EACH ROW BEGIN SELECT CASE WHEN NEW.uw_email IS NULL THEN RAISE(FAIL,'x') END; END`},
		{true, `create trigger check_upd before update of uw_email on People begin select raise(abort,'domain'); end`},
		{true, `CREATE TRIGGER stamp AFTER UPDATE ON People BEGIN UPDATE People SET site_only='now' WHERE person_id=NEW.person_id; END`},
		{true, `CREATE TRIGGER "check, AFTER DELETE" BEFORE INSERT ON Membership_submissions BEGIN SELECT RAISE(ABORT,'no') WHERE NEW.person_id IS NULL; END`},
		{false, `CREATE TRIGGER wipe AFTER DELETE ON People BEGIN DELETE FROM Other WHERE person_id=OLD.person_id; END`},
		{false, `CREATE TRIGGER keep BEFORE DELETE ON People BEGIN SELECT RAISE(IGNORE); END`},
		{false, `CREATE TRIGGER stamp_new AFTER INSERT ON People BEGIN UPDATE People SET site_only='now' WHERE person_id=NEW.person_id; END`},
		{false, `CREATE TRIGGER copy_new AFTER INSERT ON People BEGIN INSERT INTO Other VALUES(NEW.person_id); END`},
		{false, `CREATE TRIGGER "x BEFORE UPDATE ON People" AFTER DELETE ON People BEGIN DELETE FROM Other; END`},
		{false, `CREATE TRIGGER /* BEFORE UPDATE */ sneaky AFTER DELETE ON People BEGIN DELETE FROM Other; END`},
		{false, `CREATE TRIGGER commented /* x */ BEFORE UPDATE ON People BEGIN SELECT 1; END`},
		{false, `CREATE TRIGGER implied DELETE ON People BEGIN DELETE FROM Other; END`},
		{false, `CREATE TRIGGER 'quoted' AFTER INSERT ON People BEGIN REPLACE INTO Other VALUES('x'); END`},
	} {
		d1.exec(tc.ddl)
		var name string
		if err := d1.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='trigger'`).Scan(&name); err != nil {
			t.Fatal(err)
		}
		structure, err := e.srv.cfg.Cloudflare.Client.Structure(context.Background())
		effect := structure.Blocked
		if err != nil || (effect == "") != tc.ok || !tc.ok && !strings.Contains(effect, "“"+name+"”") {
			t.Errorf("allowed should be %v, got %q %v: %s", tc.ok, effect, err, tc.ddl)
		}
		d1.exec(`DROP TRIGGER "` + name + `"`)
	}
	// With a check and a timestamp on updates, as a real site has: all the way there and back.
	d1.exec(`CREATE TRIGGER domain BEFORE INSERT ON People WHEN NEW.uw_email NOT LIKE '%@uw.example' BEGIN SELECT RAISE(ABORT,'domain'); END`)
	d1.exec(`CREATE TRIGGER stamp AFTER UPDATE ON People BEGIN INSERT INTO Other VALUES('ran'); END`)
	owner := e.owner()
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.submissions("m-priya") != 2 || d1.count(`SELECT count(*) FROM Other`) != 0 {
		t.Error("not put back as they were")
	}
}

// undoneEarly removes with a delete that never gets there, and undoes it: the copy is kept.
func undoneEarly(t *testing.T) (*testEnv, *fakeD1, *d1Proxy, actor) {
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	p.dropDeletes(false)
	expectStatus(t, "unanswered", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
	p.on(nil)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	return e, d1, p, owner
}

// Once an Undo is done, a member who edits their own details on the site hasn't registered again.
func TestMemberSiteEditAfterUndoIsNotARegistration(t *testing.T) {
	t.Parallel()
	e, d1, _, owner := undoneEarly(t)
	d1.exec(`UPDATE People SET major='Physics' WHERE person_id='m-priya'`)
	syncMembers(t, e)
	if got := e.mustOK(e.get("/api/members?removed=yes", owner)); listed(got) != "" || got.num("unfinishedRemovals") != 0 || savedCopies(e) == "none" {
		t.Fatalf("before 15 minutes: %s", got.Raw)
	}
	e.clock = e.clock.Add(16 * time.Minute)
	syncMembers(t, e)
	got := e.mustOK(e.get("/api/members/m-priya", owner))
	if savedCopies(e) != "none" || got.at("removal") != nil || got.str("member", "major") != "Physics" {
		t.Fatalf("not settled: %s; %s", got.Raw, savedCopies(e))
	}

	// Remove doesn't ask either, and Undo then brings back the details they chose.
	e, d1, _, owner = undoneEarly(t)
	d1.exec(`UPDATE People SET major='Physics' WHERE person_id='m-priya'`)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.count(`SELECT count(*) FROM People WHERE major='Physics'`) != 1 {
		t.Error("their own edit was lost")
	}

	// A row went missing as well: Undo puts it back without asking.
	e, d1, _, owner = undoneEarly(t)
	d1.exec(`UPDATE People SET major='Physics' WHERE person_id='m-priya'`)
	d1.exec(`DELETE FROM Membership_submissions WHERE submission_id='s1'`)
	syncMembers(t, e)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.submissions("m-priya") != 2 || d1.count(`SELECT count(*) FROM People WHERE major='Physics'`) != 1 {
		t.Error("the missing row isn't back, or their edit is lost")
	}

	// Another join date is another registration.
	e, d1, _, owner = undoneEarly(t)
	d1.exec(`UPDATE People SET join_date='2026-11-01' WHERE person_id='m-priya'`)
	e.clock = e.clock.Add(16 * time.Minute)
	syncMembers(t, e)
	if got := e.mustOK(e.get("/api/members?removed=yes", owner)); listed(got) != "m-priya" || got.str("removals", 0, "registeredAgainOn") != "2026-11-01" {
		t.Fatalf("not asked: %s", got.Raw)
	}
	expectStatus(t, "remove unasked", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 409)
}

// One person, two IDs: the first was removed before, so its email isn't "someone else's".
func TestMemberDeleteNamesAnEarlierRemoval(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	owner := e.owner()
	e.exec(`INSERT INTO event_guests(id,event_id,email,name) SELECT 'g-1',id,'priya@uw.example','Priya Member' FROM events LIMIT 1`)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.clock = e.clock.Add(24 * time.Hour)
	owner = e.owner()
	d1.exec(priyaNewID)
	syncMembers(t, e)
	r := e.mustOK(e.deleteMember("m-new", map[string]any{"confirmName": "Priya Member"}, owner))
	if len(r.list("attendanceKept")) != 1 || r.str("attendanceKept", 0, "reason") != "earlier_removal" {
		t.Errorf("the reason: %s", r.Raw)
	}
	r = e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner))
	if got := fmt.Sprint(e.scalar(`SELECT email FROM event_guests WHERE id='g-1'`)); len(r.list("attendanceKept")) != 0 || !strings.HasSuffix(got, "@removed.invalid") {
		t.Errorf("deleting both left it: %s %s", got, r.Raw)
	}
}

// The daily sync alone could take a day to notice a late delete or to drop the copy.
func TestMemberUpkeepSyncsOnceAfterAnUndoThatKeptItsCopy(t *testing.T) {
	t.Parallel()
	e, _, p, owner := undoneEarly(t)
	var pulls atomic.Int32
	count := func(answer bool) {
		p.on(func(w http.ResponseWriter, b string, pass func()) bool {
			if strings.Contains(b, "FROM People") {
				pulls.Add(1)
				if !answer {
					panic(http.ErrAbortHandler)
				}
			}
			return false
		})
	}
	count(true)
	e.clock = e.clock.Add(14 * time.Minute)
	e.srv.MemberUpkeep(context.Background())
	if pulls.Load() != 0 {
		t.Fatal("synced while the delete can still run")
	}
	e.clock = e.clock.Add(2 * time.Minute)
	e.srv.MemberUpkeep(context.Background())
	if pulls.Load() == 0 || savedCopies(e) != "none" || e.mustOK(e.get("/api/members/m-priya", owner)).at("removal") != nil {
		t.Fatalf("not settled after %d reads: %s", pulls.Load(), savedCopies(e))
	}
	pulls.Store(0)
	e.srv.MemberUpkeep(context.Background())
	if pulls.Load() != 0 {
		t.Error("synced again with nothing to settle")
	}

	// When Cloudflare doesn't answer, the daily sync takes over: no retry every few minutes.
	e, _, p, _ = undoneEarly(t)
	pulls.Store(0)
	count(false)
	e.clock = e.clock.Add(16 * time.Minute)
	e.srv.MemberUpkeep(context.Background())
	first := pulls.Load()
	e.clock = e.clock.Add(5 * time.Minute)
	e.srv.MemberUpkeep(context.Background())
	if first == 0 || pulls.Load() != first {
		t.Errorf("%d reads, then %d", first, pulls.Load()-first)
	}
}

// An Undo that was never answered can still put them back, so Delete waits until it can't.
func TestMemberDeleteWaitsForALostUndo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))

	// Nothing was sent when D1 couldn't even be read, so there is nothing to wait for.
	p.on(func(w http.ResponseWriter, b string, pass func()) bool { panic(http.ErrAbortHandler) })
	r := e.post("/api/members/m-priya/restore", map[string]any{}, owner)
	if r.Status != 502 || !strings.Contains(r.str("error", "message"), "could not be read") {
		t.Errorf("unread: %d %s", r.Status, r.Raw)
	}
	var late atomic.Value
	p.on(func(w http.ResponseWriter, b string, pass func()) bool {
		if strings.Contains(b, "INSERT INTO People") {
			late.Store(b)
			panic(http.ErrAbortHandler)
		}
		return false
	})
	e.clock = e.clock.Add(time.Minute)
	expectStatus(t, "lost undo", e.post("/api/members/m-priya/restore", map[string]any{}, owner), 502)
	p.on(nil)
	body := map[string]any{"confirmName": "Priya Member"}
	r = e.deleteMember("m-priya", body, owner)
	// The clock starts at 11:00 in Seattle; the Undo was a minute later.
	if r.Status != 409 || !strings.Contains(r.str("error", "message"), "11:16 AM") || savedCopies(e) == "none" {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	e.mustOK(e.do("PUT", "/api/club/settings", map[string]any{"location": "New York", "clubTimezone": "America/New_York"}, owner))
	if r = e.deleteMember("m-priya", body, owner); !strings.Contains(r.str("error", "message"), "2:16 PM") {
		t.Errorf("not in the club's time zone: %s", r.Raw)
	}
	d1.later(late.Load().(string))
	e.clock = e.clock.Add(15 * time.Minute)
	e.mustOK(e.deleteMember("m-priya", body, owner))
	if d1.person("m-priya") != 0 {
		t.Error("still in D1")
	}

	// Without a lost Undo there is no wait, also right after one that worked.
	e = newEnv(t)
	withD1(t, e)
	owner = e.owner()
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	e.mustOK(e.deleteMember("m-priya", body, owner))
}
