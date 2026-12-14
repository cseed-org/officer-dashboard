// Package storetest opens ready databases for tests. Only tests import it.
package storetest

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"officerdashboard/internal/store"
)

// template is the bytes of one database with every migration applied and no data, made once
// per test binary. It is closed before it is read: that folds the WAL into the file, and
// without it the bytes would lack the newest pages.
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
	if _, err := os.Stat(path + "-wal"); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("the template database still has a WAL file")
	}
	return os.ReadFile(path)
})

// Open is store.Open on a new, migrated and empty database at path, which must not exist
// yet. Tests of the migrations, of an upgrade or of the first start call store.Open instead.
func Open(path string) (*store.DB, error) {
	if err := writeCopy(path); err != nil {
		return nil, err
	}
	return store.Open(path)
}

func writeCopy(path string) error {
	raw, err := template()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	return errors.Join(err, f.Close())
}
