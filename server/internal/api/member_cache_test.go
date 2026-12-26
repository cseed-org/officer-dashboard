package api

import (
	"context"
	"database/sql"
	"errors"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestMemberEmailCacheTracksCorrectionsReplacementsAndRollback(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	c := &Ctx{S: e.srv}
	email := "PRiYA@uw.example"
	p := cloudflare.Person{ID: "cache-test", FirstName: "Priya", UWEmail: &email, JoinDate: "2026-01-01"}
	save := func() {
		t.Helper()
		if err := e.db.Write(ctx, func(q *store.Queries) error { return q.SaveMember(ctx, p) }); err != nil {
			t.Fatal(err)
		}
	}
	save()
	first, err := c.cachedMemberEmails(ctx, e.db.Read())
	if err != nil || first["priya@uw.example"] != p.ID {
		t.Fatal(first, err)
	}
	counted := &countQueries{Q: e.db.R}
	if _, err := c.cachedMemberEmails(ctx, store.On(counted)); err != nil || counted.calls != 1 {
		t.Fatalf("cache miss: calls=%d %v", counted.calls, err)
	}
	email = "new@uw.example"
	save()
	second, err := c.cachedMemberEmails(ctx, e.db.Read())
	if err != nil || second[email] != p.ID || second["priya@uw.example"] != "" {
		t.Fatal(second, err)
	}
	if _, err := e.db.W.Exec(`DELETE FROM members_mirror`); err != nil {
		t.Fatal(err)
	}
	third, err := c.cachedMemberEmails(ctx, e.db.Read())
	if err != nil || len(third) != 0 {
		t.Fatal(third, err)
	}
	// A rolled-back import must not invalidate a committed snapshot permanently.
	tx, err := e.db.W.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.On(tx).SaveMember(ctx, p); err != nil {
		t.Fatal(err)
	}
	inside, err := c.cachedMemberEmails(ctx, store.On(tx))
	if err != nil || inside[email] != p.ID {
		t.Fatal(inside, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	outside, err := c.cachedMemberEmails(ctx, e.db.Read())
	if err != nil || len(outside) != 0 {
		t.Fatal(outside, err)
	}
}

// A write that is rolled back must not leave its list behind: the next write gets the same generation.
func TestMemberEmailCacheKeepsNothingOfARolledBackWrite(t *testing.T) {
	t.Parallel()
	e, ctx := newEnv(t), context.Background()
	save := func(w *store.Queries, email string) error {
		return w.SaveMember(ctx, cloudflare.Person{ID: "cache-test", FirstName: "Priya", UWEmail: &email, JoinDate: "2026-01-01"})
	}
	undo := errors.New("undo")
	if err := e.db.Write(ctx, func(w *store.Queries) error {
		if err := save(w, "undone@uw.example"); err != nil {
			return err
		}
		if inside, err := e.srv.cachedMemberEmails(ctx, w); err != nil || inside["undone@uw.example"] != "cache-test" {
			t.Errorf("inside the write: %v, %v", inside, err)
		}
		return undo
	}); !errors.Is(err, undo) {
		t.Fatal(err)
	}
	if err := e.db.Write(ctx, func(w *store.Queries) error { return save(w, "kept@uw.example") }); err != nil {
		t.Fatal(err)
	}
	after, err := e.srv.cachedMemberEmails(ctx, e.db.Read())
	if err != nil || after["kept@uw.example"] != "cache-test" || after["undone@uw.example"] != "" {
		t.Errorf("after the next write: %v, %v", after, err)
	}
}

// fillMembers makes reading the addresses take long enough for others to come in meanwhile.
func fillMembers(t *testing.T, e *testEnv, n int) {
	t.Helper()
	if err := e.db.Write(context.Background(), func(w *store.Queries) error {
		return w.Exec(context.Background(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
			INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json)
			SELECT 'fill-'||i, 'A', 'B', 'fill-'||i||'@uw.example', '2025-01-01', 0, '{}' FROM n`, n)
	}); err != nil {
		t.Fatal(err)
	}
}

func touchMember(t *testing.T, e *testEnv) {
	t.Helper()
	if err := e.db.Write(context.Background(), func(w *store.Queries) error {
		return w.Exec(context.Background(), `UPDATE members_mirror SET major = 'Changed' WHERE person_id = 'fill-1'`)
	}); err != nil {
		t.Fatal(err)
	}
}

// askTogether has n requests ask for the map at once, every other one in a transaction of its own.
// Each reading makes a map of its own, so the maps say how often it was read.
func askTogether(ctx context.Context, e *testEnv, n int) (reads int, err error) {
	maps, errs, start := make([]map[string]string, n), make([]error, n), make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			if i%2 == 0 {
				maps[i], errs[i] = e.srv.cachedMemberEmails(ctx, e.db.Read())
				return
			}
			errs[i] = e.db.ReadTx(ctx, func(q *store.Queries) (err error) {
				maps[i], err = e.srv.cachedMemberEmails(ctx, q)
				return err
			})
		})
	}
	close(start)
	wg.Wait()
	seen := map[uintptr]bool{}
	for _, m := range maps {
		seen[reflect.ValueOf(m).Pointer()] = true
	}
	return len(seen), errors.Join(errs...)
}

// However many ask at once after a member changed, one of them reads the addresses. With fewer
// connections than requests nobody may wait for somebody who waits for them.
func TestMemberEmailCacheReadsOnceForACrowd(t *testing.T) {
	t.Parallel()
	for _, connections := range []int{1, 2, 4, 32} {
		e := newEnv(t)
		fillMembers(t, e, 2000)
		e.db.R.SetMaxOpenConns(connections)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		for range 10 {
			touchMember(t, e)
			if reads, err := askTogether(ctx, e, 24); err != nil || reads != 1 {
				t.Fatalf("%d connections: read %d times, %v", connections, reads, err)
			}
		}
	}
}

// Members change while pages ask, with and without a transaction, over few connections.
func TestMemberEmailCacheNeverHoldsUpTheReaders(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fillMembers(t, e, 500)
	e.db.R.SetMaxOpenConns(3)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		var all error
		for range 20 {
			_, err := askTogether(ctx, e, 16)
			all = errors.Join(all, err)
		}
		done <- all
	}()
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
			touchMember(t, e)
		}
	}
}

// waitForRead makes everybody wait for a reading that the test ends.
func waitForRead(t *testing.T, e *testEnv) (end func()) {
	t.Helper()
	generation, err := e.db.Read().MemberGeneration(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	read := &memberRead{done: make(chan struct{})}
	e.srv.memberMu.Lock()
	defer e.srv.memberMu.Unlock()
	e.srv.memberReads = map[int64]*memberRead{generation: read}
	return func() {
		e.srv.memberMu.Lock()
		defer e.srv.memberMu.Unlock()
		delete(e.srv.memberReads, generation)
		close(read.done)
	}
}

// When the reading fails, one of those who waited reads, once for all. Somebody who gives up doesn't
// wait for it, and a write never does.
func TestMemberEmailCacheOutlivesAFailedRead(t *testing.T) {
	t.Parallel()
	e, ctx := newEnv(t), context.Background()
	fillMembers(t, e, 2000)
	touchMember(t, e)
	end := waitForRead(t, e)
	gone, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := e.srv.cachedMemberEmails(gone, e.db.Read()); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("given up: %v", err)
	}
	if err := e.db.Write(ctx, func(w *store.Queries) error {
		_, err := e.srv.cachedMemberEmails(ctx, w)
		return err
	}); err != nil {
		t.Errorf("a write: %v", err)
	}
	time.AfterFunc(100*time.Millisecond, end)
	if reads, err := askTogether(ctx, e, 24); err != nil || reads != 1 {
		t.Errorf("read %d times, %v", reads, err)
	}
}

// The request that reads the addresses is cancelled, at any moment: the others still get them.
func TestMemberEmailCacheOutlivesACancelledRequest(t *testing.T) {
	t.Parallel()
	e, ctx := newEnv(t), context.Background()
	fillMembers(t, e, 2000)
	e.db.R.SetMaxOpenConns(3)
	cancelled := 0
	for i := range 40 {
		touchMember(t, e)
		first, cancel := context.WithCancel(ctx)
		over := make(chan error, 1)
		go func() {
			_, err := e.srv.cachedMemberEmails(first, e.db.Read())
			over <- err
		}()
		time.AfterFunc(time.Duration(i)*100*time.Microsecond, cancel)
		if _, err := askTogether(ctx, e, 8); err != nil {
			t.Fatal(err)
		}
		if <-over != nil {
			cancelled++
		}
		cancel()
	}
	if cancelled == 0 {
		t.Error("no request was cancelled in time")
	}
}

// changeAfter calls then after the first query, as when a member changes between two reads.
type changeAfter struct {
	store.Q
	then func()
}

func (q *changeAfter) QueryRowContext(ctx context.Context, s string, args ...any) *sql.Row {
	row := q.Q.QueryRowContext(ctx, s, args...)
	if then := q.then; then != nil {
		q.then = nil
		then()
	}
	return row
}

// A page without a transaction reads the generation, and a member changes before it reads the map. A
// transaction from before the change must still get what its own snapshot says.
func TestMemberEmailCacheKeepsTheMapOfItsSnapshot(t *testing.T) {
	t.Parallel()
	e, ctx := newEnv(t), context.Background()
	save := func(id, email string) {
		t.Helper()
		if err := e.db.Write(ctx, func(w *store.Queries) error {
			return w.SaveMember(ctx, cloudflare.Person{ID: id, FirstName: "Priya", UWEmail: &email, JoinDate: "2026-01-01"})
		}); err != nil {
			t.Fatal(err)
		}
	}
	save("one", "one@uw.example")
	if err := e.db.ReadTx(ctx, func(before *store.Queries) error {
		if _, err := before.MemberGeneration(ctx); err != nil {
			return err
		}
		page := store.On(&changeAfter{e.db.R, func() { save("two", "two@uw.example") }})
		if _, err := e.srv.cachedMemberEmails(ctx, page); err != nil {
			return err
		}
		got, err := e.srv.cachedMemberEmails(ctx, before)
		if got["one@uw.example"] != "one" || got["two@uw.example"] != "" {
			t.Errorf("the transaction from before the change gets %v", got)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The older map, read last, must not have replaced the newer one.
	if now, err := e.srv.cachedMemberEmails(ctx, e.db.Read()); err != nil || now["two@uw.example"] != "two" {
		t.Errorf("after the change: %v, %v", now, err)
	}
	if e.srv.memberEmails["two@uw.example"] != "two" {
		t.Error("the older map was kept")
	}
}
