package api

import (
	"context"
	"errors"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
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

// Pages that hold every read connection and one that waits for a connection must not wait for each
// other.
func TestMemberEmailCacheNeverHoldsUpTheReaders(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	held := make(chan error, 64)
	for range cap(held) {
		go func() {
			held <- e.db.ReadTx(ctx, func(q *store.Queries) error {
				_, err := e.srv.cachedMemberEmails(ctx, q)
				return err
			})
		}()
		go func() { _, _ = e.srv.cachedMemberEmails(ctx, e.db.Read()) }()
		if err := e.db.Write(ctx, func(w *store.Queries) error {
			return w.SaveMember(ctx, cloudflare.Person{ID: "cache-test", FirstName: "Priya", JoinDate: "2026-01-01"})
		}); err != nil {
			t.Fatal(err)
		}
	}
	for range cap(held) {
		if err := <-held; err != nil {
			t.Fatal(err)
		}
	}
}
