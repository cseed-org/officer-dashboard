package store

import (
	"context"
	"testing"
	"time"
)

// A panic inside a Write callback still reaches the caller, unchanged, and the single writer
// connection is given back: the next write runs (it used to block forever).
func TestWritePanicRollsBackAndFreesTheWriter(t *testing.T) {
	t.Parallel()
	db, err := OpenReady(t.TempDir() + "/panic.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var got any
	func() {
		defer func() { got = recover() }()
		_ = db.Write(ctx, func(w *Queries) error {
			if err := w.Exec(ctx, `INSERT INTO subteams(id,name) VALUES('team-panic','Panic')`); err != nil {
				t.Fatal(err)
			}
			panic("bug inside a write")
		})
	}()
	if got != "bug inside a write" {
		t.Fatalf("the panic reached the caller as %v", got)
	}
	done := make(chan error, 1)
	go func() {
		done <- db.Write(ctx, func(w *Queries) error {
			return w.Exec(ctx, `INSERT INTO subteams(id,name) VALUES('team-after','After')`)
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the next write is still blocked: the writer connection was never given back")
	}
	var n int
	if err := db.R.QueryRow(`SELECT count(*) FROM subteams WHERE id='team-panic'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the panicking write was not rolled back: %d %v", n, err)
	}
}
