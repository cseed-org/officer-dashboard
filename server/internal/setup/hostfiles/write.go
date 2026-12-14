package hostfiles

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrWritten is in an error returned after path already holds the new data: only what
// follows the write failed.
var ErrWritten = errors.New("written")

// removeFile is os.Remove; tests replace it to make a removal fail.
var removeFile = os.Remove

// WriteFileAtomic replaces path with data so that a reader sees the old file or the new
// one, never part of either: it writes a temporary file in the same directory, flushes
// it, sets its mode (and owner, when ids is not nil), renames it over path and flushes
// the directory. On any error but ErrWritten the temporary file is removed and path is
// unchanged.
func WriteFileAtomic(path string, data []byte, mode os.FileMode, ids *IDs, o Owner) error {
	return writeAtomic(path, data, mode, ids, o, true)
}

// createAtomic is WriteFileAtomic that never replaces: the finished temporary file is
// hard-linked to path, which fails if path appeared meanwhile, so a secret another
// process wrote first is kept.
func createAtomic(path string, data []byte, mode os.FileMode, ids *IDs, o Owner) error {
	return writeAtomic(path, data, mode, ids, o, false)
}

func writeAtomic(path string, data []byte, mode os.FileMode, ids *IDs, o Owner, replace bool) (err error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("%s: cannot create a temporary file: %w", path, pathless(err))
	}
	name := tmp.Name()
	done := false
	defer func() {
		if !done {
			tmp.Close()
			os.Remove(name)
		}
	}()
	// Set the final mode before writing, so the content is never readable more widely
	// than the finished file.
	if err := tmp.Chmod(mode); err != nil {
		return fmt.Errorf("%s: cannot set mode %04o: %w", path, mode, pathless(err))
	}
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("%s: write failed: %w", path, pathless(err))
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("%s: flush failed: %w", path, pathless(err))
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("%s: close failed: %w", path, pathless(err))
	}
	if ids != nil {
		if err := o.Chown(name, *ids); err != nil {
			return fmt.Errorf("%s: cannot set owner %d:%d: %w", path, ids.UID, ids.GID, pathless(err))
		}
	}
	var leftover error
	if replace {
		if err := os.Rename(name, path); err != nil {
			return fmt.Errorf("%s: rename failed: %w", path, pathless(err))
		}
	} else {
		if err := os.Link(name, path); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return fmt.Errorf("%s: %w", path, fs.ErrExist)
			}
			return fmt.Errorf("%s: cannot create: %w", path, pathless(err))
		}
		if err := removeFile(name); err != nil {
			leftover = fmt.Errorf("%s: %w, but its temporary name %s could not be removed; delete it, it is a second name for the same file: %w",
				path, ErrWritten, name, pathless(err))
		}
	}
	done = true
	if err := syncDir(dir); err != nil {
		return errors.Join(leftover, fmt.Errorf("%s: %w, but flushing its directory failed: %w", path, ErrWritten, pathless(err)))
	}
	return leftover
}

// pathless drops the path from an *fs.PathError or *os.LinkError, whose paths callers
// already name (and which would otherwise show temporary file names).
func pathless(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

// CreateFile creates path holding data, with mode and owner ids, and checks both with
// stat. It never replaces: an existing path (even one that appears meanwhile) fails with
// an error wrapping fs.ErrExist and is left as it is. The content is never readable more
// widely than mode while it is written. Errors name the path, never the content.
func CreateFile(path string, data []byte, mode os.FileMode, ids IDs, o Owner) error {
	p := &Plan{owner: o}
	return p.apply(step{kind: stepSecret, path: path, data: data, create: true, mode: mode, ids: ids})
}

// CreateDir creates the directory path with mode and owner ids: it is built under a
// temporary name and renamed into place, so a failure never leaves a directory with the
// wrong mode or owner. An existing path is an error and is left alone.
func CreateDir(path string, mode os.FileMode, ids IDs, o Owner) error {
	p := &Plan{owner: o}
	return p.apply(step{kind: stepDir, path: path, mode: mode, ids: ids})
}

// NoSymlinkAbove refuses rel (relative to root) when a directory between root and rel
// is a symlink or not a directory; a directory that does not exist yet is fine.
func NoSymlinkAbove(root, rel string) error { return noSymlinkAbove(root, rel) }
