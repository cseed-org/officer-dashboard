// Package storetest opens ready databases for tests. Only tests import it.
package storetest

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"officerdashboard/internal/store"
)

// template is the bytes of a database with every migration applied and no data, made once
// per test binary. It is closed before it is read, or the newest pages would still be in the WAL.
var template = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "storetest")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "template.db")
	db, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	// Not db.Close: its PRAGMA optimize adds planner statistics that a new install lacks.
	if err := errors.Join(db.R.Close(), db.W.Close()); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

// Open is store.Open on a new, migrated and empty database at path. Tests of the migrations,
// of an upgrade or of the first start call store.Open instead.
func Open(path string) (*store.DB, error) {
	raw, err := template()
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return nil, err
	}
	return store.Open(path)
}
