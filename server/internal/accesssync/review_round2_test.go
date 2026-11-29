package accesssync

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/accesssync/accessfake"
	"officerdashboard/internal/store"
)

// Regression tests for the second review pass of PR #132 (fix round 2).

// R-1: a panic inside a pass's write transaction pauses the sync (internal_error), and the
// rest of the dashboard can still write: the writer connection is given back.
func TestAPanicInsideAPassWritePausesAndWritesStillWork(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.svc.hook = func(step string) error {
		if step == "bookkeeping" {
			panic("a bug inside the bookkeeping write")
		}
		return nil
	}
	done := make(chan struct{})
	go func() { e.svc.safeRun(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("safeRun hung after a panic inside a write")
	}
	st := e.state()
	if !st.Paused || st.PausedReason == nil || *st.PausedReason != "internal_error" || !e.alerts.has("access-sync-paused") {
		t.Fatalf("state %+v alerts %v", st, e.alerts.keys())
	}
	wrote := make(chan error, 1)
	go func() {
		wrote <- e.db.Write(context.Background(), func(w *store.Queries) error {
			return w.Exec(context.Background(), `UPDATE users SET title='still writable' WHERE id='user-ava'`)
		})
	}()
	select {
	case err := <-wrote:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("other writes are blocked after the panic")
	}
}

// R-2 (the reviewer's P8): restore, retype, then Cloudflare fails while the person is turned
// off. The chip never says "No access" while the email may still be in the group.
func TestNoAccessIsNeverClaimedWithoutAReadOfTheGroup(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	backup := t.TempDir() + "/backup.db"
	if _, err := e.db.W.Exec(`VACUUM INTO '` + backup + `'`); err != nil {
		t.Fatal(err)
	}
	e.setEmail("user-marcus", "marcus@example.org")
	_ = e.pass()
	old, err := store.Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(old.Close)
	e.db = old
	e.svc = e.service()
	_ = e.pass()
	e.setEmail("user-marcus", "marcus@example.org")
	_ = e.pass() // in the group, not recorded: byHand
	email := "marcus@example.org"

	// Turned off while the last plan still lists the email as by-hand: still in the group.
	e.later(time.Hour)
	e.fake.Fail(accessfake.Failure{Op: "get", Status: 503, Times: 50})
	e.exec(`UPDATE users SET active=0 WHERE id='user-marcus'`)
	_ = e.pass()
	if !has(e.fake.Emails(), email) {
		t.Fatal("setup: the email left the group")
	}
	x, _ := Index(context.Background(), e.db.Read(), e.svc, e.clock)
	if st := x.For(&email, false); st.State != PersonUnmanaged {
		t.Fatalf("Cloudflare failing, last plan has it by hand: chip %+v", st)
	}

	// After a restart, with Cloudflare still down, there is no plan at all.
	e.svc = e.service()
	x, _ = Index(context.Background(), e.db.Read(), e.svc, e.clock)
	if st := x.For(&email, false); st.State != PersonNotChecked {
		t.Fatalf("no read yet: chip %+v", st)
	}
	_ = e.pass() // fails: the state now records the failure
	x, _ = Index(context.Background(), e.db.Read(), e.svc, e.clock)
	if st := x.For(&email, false); st.State == PersonNone {
		t.Fatalf("Cloudflare failing, no plan: chip %+v", st)
	}
	// An email the dashboard really removed reads "none" only once a read vouched for it.
	other := "nobody@example.org"
	if st := x.For(&other, false); st.State == PersonNone {
		t.Fatalf("without a read, nobody should read \"No access\": %+v", st)
	}
}

// R-3 (the reviewer's P10): only removals of account emails count toward the hold, and the
// 24-hour part holds only those: invite emails leave and new officers come in while it waits.
func TestOnlyAccountRemovalsAreHeldAndTheRestGoesOn(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	for i := 0; i < 4; i++ {
		exp := e.clock.Add(time.Duration(i+1) * time.Hour).UnixMilli()
		e.exec(`INSERT INTO invites(id,name,discord_id,subteam_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 SELECT ?,'Inv',?,id,'user-director','link',?,?,?,? FROM subteams LIMIT 1`, fmt.Sprintf("pi%d", i), fmt.Sprintf("10000000000000090%d", i), fmt.Sprintf("hh%d", i), exp, fmt.Sprintf("inv%d@example.org", i), e.clock.UnixMilli())
	}
	_ = e.pass()
	e.later(11 * time.Minute)
	// Four invites expire an hour apart: none of that is held.
	for i := 0; i < 4; i++ {
		e.later(time.Hour)
		_ = e.pass()
	}
	for i := 0; i < 4; i++ {
		if has(e.fake.Emails(), fmt.Sprintf("inv%d@example.org", i)) || len(e.heldGuards()) != 0 {
			t.Fatalf("expired invite %d still in the group, or held: %v %v", i, e.fake.Emails(), e.heldGuards())
		}
	}
	// Two officers turned off within the day: the second waits for an owner...
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	_ = e.pass()
	e.later(time.Hour)
	e.exec(`UPDATE users SET active=0 WHERE id='user-ava'`)
	exp := e.clock.Add(time.Hour).UnixMilli()
	e.exec(`INSERT INTO invites(id,name,discord_id,subteam_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 SELECT 'late','Late',?,id,'user-director','link','hl',?,'late@example.org',? FROM subteams LIMIT 1`, "100000000000000999", exp, e.clock.UnixMilli())
	_ = e.pass()
	if !has(e.fake.Emails(), "ava@example.org") || !has(e.heldGuards(), "G3") {
		t.Fatalf("the second account removal within 24 hours wasn't held: %v %v", e.fake.Emails(), e.heldGuards())
	}
	// ...while a new officer comes in and an invite leaves.
	e.setEmail("user-marcus", "marcus@example.org")
	e.later(2 * time.Hour) // the late invite expires
	_ = e.pass()
	if !has(e.fake.Emails(), "marcus@example.org") {
		t.Fatalf("a new officer was kept out during the hold: %v", e.fake.Emails())
	}
	if has(e.fake.Emails(), "late@example.org") {
		t.Fatalf("an expired invite stayed in the group during the hold: %v", e.fake.Emails())
	}
	if !has(e.fake.Emails(), "ava@example.org") {
		t.Fatal("the held removal went through on its own")
	}
}

// N-2: when the group keeps changing between the read and the write, it counts as a failure:
// the alert fires and the chips stop saying "Adding…".
func TestAGroupThatKeepsChangingCountsAsAFailure(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	var mu sync.Mutex
	n := 0
	e.fake.AfterGet = func(f *accessfake.Fake, _ int) {
		mu.Lock()
		n++
		k := n
		mu.Unlock()
		if k%2 == 1 { // after every planning read, someone else edits the group
			f.HandAdd(fmt.Sprintf(`{"ip":{"ip":"10.9.%d.1/32"}}`, k%250))
		}
	}
	e.setEmail("user-marcus", "marcus@example.org")
	_ = e.pass()
	st := e.state()
	if st.Failures == 0 || !e.alerts.has("access-sync-group-changing") {
		t.Fatalf("failures %d alerts %v", st.Failures, e.alerts.keys())
	}
	for _, c := range e.fake.Calls() {
		if c.Method == "PUT" {
			t.Fatal("wrote while the group kept changing")
		}
	}
	email := "marcus@example.org"
	x, _ := Index(context.Background(), e.db.Read(), e.svc, e.clock)
	if s := x.For(&email, true); s.State != PersonWaiting {
		t.Fatalf("chip %+v, want waiting", s)
	}
}

// N-3: concurrent edits that remove as well as add, under -race: one pass at a time, and the
// group ends up matching the database. An email change removes the old address, which the
// dashboard added for an account, so it counts toward G3 like turning someone off (R-4). Each
// round therefore makes one such removal alongside concurrent additions, and the clock moves
// past the 24-hour window between rounds.
func TestConcurrentEditsWithRemovals(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.Delay = 2 * time.Millisecond
	ctx := context.Background()
	exp := func() int64 { return e.clock.Add(7 * 24 * time.Hour).UnixMilli() }
	for round := 0; round < 3; round++ {
		var wg sync.WaitGroup
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				switch {
				case i == 0 && round < 2: // the round's one account removal: an email change
					e.exec(`UPDATE users SET access_email=? WHERE id='user-ava'`, fmt.Sprintf("ava.r%d@example.org", round))
				case i == 0:
					e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
				default: // additions alongside it
					e.exec(`INSERT INTO invites(id,name,discord_id,subteam_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 SELECT ?,'Invitee',?,id,'user-director','link',?,?,?,? FROM subteams LIMIT 1`, fmt.Sprintf("inv-%d-%d", round, i), fmt.Sprintf("1000000000000008%d%d", round, i), fmt.Sprintf("h%d%d", round, i), exp(), fmt.Sprintf("new%d.%d@example.org", round, i), e.clock.UnixMilli())
				}
				e.svc.Kick()
				_ = e.svc.RunPass(ctx)
			}(i)
		}
		wg.Wait()
		if err := e.svc.RunPass(ctx); err != nil {
			t.Fatal(err)
		}
		if len(e.heldGuards()) != 0 {
			t.Fatalf("round %d held %v", round, e.heldGuards())
		}
		e.later(25 * time.Hour) // past the 24-hour window, but within the invites' week
	}
	if n := e.fake.MaxInFlight(); n != 1 {
		t.Fatalf("%d Cloudflare calls ran at once; passes overlapped", n)
	}
	want := []string{"owner@example.org", "director@example.org", "riley@example.org", "ava.r1@example.org"}
	for round := 0; round < 3; round++ {
		for i := 1; i < 6; i++ {
			want = append(want, fmt.Sprintf("new%d.%d@example.org", round, i))
		}
	}
	if got := e.fake.Emails(); !sameSet(got, want...) {
		t.Fatalf("group %v, database wants %v", got, want)
	}
	if !has(e.fake.Revoked(), "ava@example.org") || !has(e.fake.Revoked(), "ava.r0@example.org") || !has(e.fake.Revoked(), "priya@example.org") {
		t.Fatalf("revoked %v", e.fake.Revoked())
	}
}

// R-2: with a plan from an earlier read but the latest reads failing, someone no longer wanted
// reads "Waiting for Cloudflare", not "No access": nothing vouches for them being out.
func TestNoAccessIsNotClaimedWhileReadsFail(t *testing.T) {
	x := &StateIndex{configured: true, started: true, planned: true, failing: true, lastError: "Cloudflare Access group read: HTTP 503"}
	email := "gone@example.org"
	if st := x.For(&email, false); st.State != PersonWaiting || st.Detail == "" {
		t.Fatalf("reads failing: %+v", st)
	}
	x.failing = false
	if st := x.For(&email, false); st.State != PersonNone {
		t.Fatalf("a successful read vouches for it: %+v", st)
	}
}
