package accesssync

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/store"
	"officerdashboard/internal/store/storetest"
)

// Plan §7, worked through: a backup is restored under a live group. The restored database
// still lists priya (turned off since, and out of the group) and doesn't know marcus (added
// since). Nobody is re-granted and nobody is removed on the database's word alone.
func TestRestoredOlderDatabaseNeitherRemovesNorRegrants(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	backup := t.TempDir() + "/backup.db"
	if _, err := e.db.W.Exec(`VACUUM INTO '` + backup + `'`); err != nil {
		t.Fatal(err)
	}

	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	e.setEmail("user-marcus", "marcus@example.org")
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(e.fake.Emails(), ","), "marcus@example.org") || len(e.fake.Revoked()) != 1 {
		t.Fatalf("setup: %v %v", e.fake.Emails(), e.fake.Revoked())
	}

	// Restore: the old database file comes back under the same, running Cloudflare group.
	old, err := store.Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(old.Close)
	e.db = old
	e.svc = e.service()
	e.fake.Reset()
	before := strings.Join(e.fake.Emails(), ",")
	_ = e.pass()
	if got := methods(e.fake.Calls()); got != "GET" {
		t.Fatalf("the restored database wrote to Cloudflare: %q", got)
	}
	if after := strings.Join(e.fake.Emails(), ","); after != before {
		t.Fatalf("group changed: %s -> %s", before, after)
	}
	if e.members()["priya@example.org"] != StateMissing {
		t.Fatalf("priya should be flagged removed by hand, not re-added: %v", e.members())
	}
	if e.state().DriftAt == nil {
		t.Fatal("the restore wasn't noticed as drift")
	}
	// A removal planned now (riley turned off in the restored database) waits for an owner.
	e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
	_ = e.pass()
	if !strings.Contains(strings.Join(e.fake.Emails(), ","), "riley@example.org") || !has(e.heldGuards(), "G5") {
		t.Fatalf("a removal after the restore wasn't held: %v %v", e.fake.Emails(), e.heldGuards())
	}
	// marcus, unknown to the restored database, is listed and never touched.
	plan, _, err := e.svc.Preview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !has(plan.Unrecorded, "marcus@example.org") {
		t.Fatalf("unrecorded = %v", plan.Unrecorded)
	}
}

// A fresh, empty database pointed at a live group: a preview, and even an approved one
// removes nobody (nothing in the group is the empty database's).
func TestEmptyDatabaseAgainstALiveGroupRemovesNobody(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	fresh, err := storetest.Open(t.TempDir() + "/empty.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fresh.Close)
	e.db = fresh
	e.svc = e.service()
	_ = e.pass()
	if !has(e.heldGuards(), "G7") {
		t.Fatalf("held = %v", e.heldGuards())
	}
	e.approve()
	_ = e.pass()
	_ = e.pass()
	for _, c := range e.fake.Calls() {
		if c.Method != "GET" {
			t.Fatalf("an empty database wrote to the group: %s", c.Method)
		}
	}
	if len(e.fake.Emails()) != 5 || len(e.fake.Revoked()) != 0 {
		t.Fatalf("group %v revoked %v", e.fake.Emails(), e.fake.Revoked())
	}
}

// Many edits and nudges at once: one pass at a time, and the group ends up matching the database.
func TestConcurrentEditsRunOnePassAtATime(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.Delay = 3 * time.Millisecond
	e.svc.Now = time.Now // real time, so backoffs don't freeze the run
	e.svc.Log = slog.New(slog.NewTextHandler(e.logs, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.svc.Start(ctx)
	var wg sync.WaitGroup
	exp := time.Now().Add(7 * 24 * time.Hour).UnixMilli()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			e.exec(`UPDATE users SET title=? WHERE id='user-ava'`, fmt.Sprint(i))
			e.exec(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 SELECT ?,'Invitee',?,'user-director','link',?,?,?,?`, fmt.Sprintf("inv-%d", i), fmt.Sprintf("10000000000000080%d", i), fmt.Sprintf("h%d", i), exp, fmt.Sprintf("new%d@example.org", i), time.Now().UnixMilli())
			e.svc.Kick()
			_ = e.svc.RunPass(ctx)
		}(i)
	}
	wg.Wait()
	if err := e.svc.RunPass(ctx); err != nil {
		t.Fatal(err)
	}
	if n := e.fake.MaxInFlight(); n != 1 {
		t.Fatalf("%d Cloudflare calls ran at once; passes overlapped", n)
	}
	got := e.fake.Emails()
	if len(got) != 13 {
		t.Fatalf("group %v: want the five accounts and the eight invites", got)
	}
	for i := 0; i < 8; i++ {
		if !has(got, fmt.Sprintf("new%d@example.org", i)) {
			t.Fatalf("group %v lacks invite %d", got, i)
		}
	}
}
