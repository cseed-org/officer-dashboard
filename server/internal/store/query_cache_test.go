package store

import (
	"context"
	"testing"
	"time"
)

// Preparing a statement waits for a free connection; other cached queries must not wait with it.
func TestPreparingDoesNotBlockTheQueryCache(t *testing.T) {
	db, err := Open(t.TempDir() + "/cache.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	db.R.SetMaxOpenConns(1)
	busy, err := db.R.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const query = `SELECT 1`
	done := make(chan error, 2)
	for range 2 {
		go func() {
			var n int
			done <- db.Read().queryRow(ctx, query).Scan(&n)
		}()
	}
	for end := time.Now().Add(5 * time.Second); db.R.Stats().WaitCount < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Error("the second query waits for the lock, not for a connection")
			break
		}
	}
	busy.Close()
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if n := len(db.cache.stmts); n != 1 {
		t.Errorf("%d cached statements", n)
	}
}
