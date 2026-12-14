package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// WriteDurable commits with synchronous=FULL and leaves the writer as it was.
func TestWriteDurableCommitsAndRestoresTheWriter(t *testing.T) {
	t.Parallel()
	d, err := OpenReady(filepath.Join(t.TempDir(), "durable.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	mode := func() int {
		var m int
		if err := d.W.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if mode() != 1 {
		t.Fatalf("the writer starts at synchronous=%d, want NORMAL (1)", mode())
	}
	var inside int
	if err := d.WriteDurable(ctx, func(q *Queries) error {
		if err := q.q.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&inside); err != nil {
			return err
		}
		return q.Exec(ctx, `CREATE TABLE durable_probe(v)`)
	}); err != nil {
		t.Fatal(err)
	}
	if inside != 2 {
		t.Fatalf("inside the transaction synchronous=%d, want FULL (2)", inside)
	}
	if mode() != 1 {
		t.Fatalf("the writer was left at synchronous=%d", mode())
	}
	if err := d.WriteDurable(ctx, func(q *Queries) error {
		if err := q.Exec(ctx, `INSERT INTO durable_probe VALUES(1)`); err != nil {
			return err
		}
		return errors.New("roll back")
	}); err == nil {
		t.Fatal("the error was not returned")
	}
	var n int
	if err := d.R.QueryRowContext(ctx, `SELECT count(*) FROM durable_probe`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a failed transaction kept %d rows: %v", n, err)
	}
}
