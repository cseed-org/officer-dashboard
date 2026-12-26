//go:build linux

package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"

	sqlite "github.com/mattn/go-sqlite3"

	"officerdashboard/internal/drivebackup"
)

func dbPath() string {
	if p := setting("DB_PATH"); p != "" {
		return p
	}
	return "/data/dashboard.db"
}

// openDB opens a database as a SQLite URI with mode ro, rw or rwc, or as immutable: read
// only the file itself, never a WAL or journal beside it, and create nothing.
func openDB(path, mode string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: absolute}
	q := url.Values{"_busy_timeout": {"5000"}, "mode": {mode}}
	if mode == "immutable" {
		q.Set("mode", "ro")
		q.Set("immutable", "1")
	}
	u.RawQuery = q.Encode()
	return sql.Open("sqlite3", u.String())
}

func integrity(path string) error {
	db, err := openDB(path, "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	return checkIntegrity(db)
}

func checkIntegrity(db *sql.DB) error {
	var result string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return diagnostic("SQLite integrity check failed")
	}
	return nil
}

// copyPause is the rest after each 1 MB of a copy, so that a backup taken while the dashboard runs
// leaves it the disk and the processor.
const copyPause = 10 * time.Millisecond

// rest is replaced in tests, to see when a copy rests.
var rest = time.Sleep

func copyDatabase(source, target string) error {
	return copyDatabaseFrom(source, "ro", target, copyPause)
}

// copyStopped is copyDatabase for a checkpoint, which an update takes while the dashboard is
// stopped: a pause would only make that time longer. It still rests while something holds a lock.
func copyStopped(source, target string) error { return copyDatabaseFrom(source, "ro", target, 0) }

func copyDatabaseFrom(source, mode, target string, pause time.Duration) error {
	src, err := openDB(source, mode)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := openDB(target, "rwc")
	if err != nil {
		return err
	}
	defer dst.Close()
	ctx := operationContext
	sc, err := src.Conn(ctx)
	if err != nil {
		return err
	}
	defer sc.Close()
	dc, err := dst.Conn(ctx)
	if err != nil {
		return err
	}
	defer dc.Close()
	err = dc.Raw(func(d any) error {
		return sc.Raw(func(s any) error {
			backup, err := d.(*sqlite.SQLiteConn).Backup("main", s.(*sqlite.SQLiteConn), "main")
			if err != nil {
				return err
			}
			remaining := 0 // what SQLite answers before the first step that copies something
			for {
				if err := ctx.Err(); err != nil {
					backup.Finish() //nolint:errcheck // moved as it was from main.go
					return err
				}
				done, stepErr := backup.Step(256)
				if stepErr != nil {
					backup.Finish() //nolint:errcheck // moved as it was from main.go
					return stepErr
				}
				if done {
					break
				}
				// Step hides a held lock and returns at once, so without a rest this would spin.
				last := remaining
				if remaining = backup.Remaining(); remaining == last {
					rest(copyPause)
				} else if pause > 0 {
					rest(pause)
				}
			}
			return backup.Finish()
		})
	})
	// Release the borrowed connection before querying through the pool.
	dc.Close()
	sc.Close()
	if err != nil {
		return err
	}
	return integrity(target)
}

// checkpointVersion is what scripts/update requires of cleanup, checkpoint and rollback, and the
// value of the officerdashboard.checkpoint label in server/Dockerfile.
const checkpointVersion = "1"

// updateToolVersion is what scripts/update also requires before it starts a new update: cleanup
// that keeps a checkpoint the update did not save, and sink-check. It is the value of the
// officerdashboard.update-tool label. checkpointVersion stays as it is, because the updater of
// an older checkout takes any other value for an unsafe tool.
const updateToolVersion = "1"

// partialSuffix marks a checkpoint that is still being written. Rollback never reads it, and
// the next checkpoint or cleanup removes one that a crash left behind.
const partialSuffix = ".partial"

func checkpointPath() string { return filepath.Join(filepath.Dir(dbPath()), ".update-before.db") }

// checkpointRecord says which update .update-before.db belongs to and what its bytes are, so
// the file of an earlier update is never taken for this one's. Restored is set once the live
// database is that checkpoint again: the previous app may have written to it since, so it must
// not be restored a second time.
type checkpointRecord struct {
	Transaction string `json:"transaction"`
	SHA256      string `json:"sha256"`
	Restored    bool   `json:"restored"`
}

func checkpointRecordPath() string {
	return filepath.Join(filepath.Dir(dbPath()), ".update-before.json")
}

func writeCheckpointRecord(record checkpointRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	next := checkpointRecordPath() + ".next"
	if err = os.WriteFile(next, data, 0600); err != nil {
		return err
	}
	if err = syncPath(next); err != nil {
		return err
	}
	if err = os.Rename(next, checkpointRecordPath()); err != nil {
		return err
	}
	return syncPath(filepath.Dir(checkpointRecordPath()))
}

// readCheckpointRecord returns nil when there is no record: dashboard 1.0.0 and older did
// not write one.
func readCheckpointRecord() (*checkpointRecord, error) {
	data, err := os.ReadFile(checkpointRecordPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	record := new(checkpointRecord)
	if err = json.Unmarshal(data, record); err != nil {
		return nil, diagnostic(".update-before.json is not readable; the live database was not touched")
	}
	return record, nil
}

// unownedCheckpoint is also what scripts/update looks for to name the copy in its alert.
const unownedCheckpoint = diagnostic("an earlier copy of the database, .update-before.db, could not be matched to the update that saved it; it was kept")

// cleanupCheckpoint removes the checkpoint of the named update, or with leftover that of any
// earlier one; scripts/update uses leftover only while no update is open. Both keep a file that
// no update is known to have saved: it may be the only copy of its kind. Without either it
// removes a checkpoint saved by hand and leaves a recorded update's alone. It removes only what
// was there when it was started: a checkpoint published while it waited for the lock belongs to
// a newer command. And a leftover is not in use, so leftover keeps a recorded checkpoint if the
// lock was taken.
func cleanupCheckpoint(args []string) error {
	leftover := len(args) == 1 && args[0] == "--leftover"
	transaction := ""
	if !leftover {
		var err error
		if transaction, err = transactionOption(args); err != nil {
			return err
		}
	}
	current := func() checkpointRecord {
		record, err := readCheckpointRecord()
		if err != nil {
			return checkpointRecord{Transaction: "unreadable"} // never equals an ID: so the checkpoint is kept
		}
		if record == nil {
			return checkpointRecord{}
		}
		return *record
	}
	before := current()
	waited := lockTaken()
	return locked(func() error {
		record := current()
		if leftover && waited && record != (checkpointRecord{}) {
			return diagnostic("another backup command was running, so the checkpoint may be in use; nothing was removed")
		}
		if record.Transaction != before.Transaction || record.SHA256 != before.SHA256 {
			return diagnostic("a newer checkpoint was saved while cleanup waited; nothing was removed")
		}
		if !leftover && record.Transaction != transaction && transactionID.MatchString(record.Transaction) {
			return diagnostic("the checkpoint belongs to an update; pass --transaction with the ID in update-recovery-required.json; nothing was removed")
		}
		byHand := !leftover && transaction == "" && record.Transaction == ""
		if !byHand && !savedByUpdate(record) {
			return unownedCheckpoint
		}
		if err := removeDatabase(filepath.Join(filepath.Dir(dbPath()), ".migration-check.db")); err != nil {
			return err
		}
		return removeCheckpoint()
	})
}

// savedByUpdate reports whether the checkpoint is the file that an update recorded. The ID alone
// does not show that: the record is written before the checkpoint gets its name, and stays when
// another file takes its place. Without a checkpoint there is nothing to mistake.
func savedByUpdate(record checkpointRecord) bool {
	info, err := os.Lstat(checkpointPath())
	if os.IsNotExist(err) {
		return true
	}
	if err != nil || !info.Mode().IsRegular() || !transactionID.MatchString(record.Transaction) {
		return false
	}
	sha, _, err := drivebackup.Digest(checkpointPath())
	return err == nil && sha == record.SHA256
}

var transactionID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// transactionOption reads the optional --transaction ID that scripts/update keeps in its
// recovery marker.
func transactionOption(args []string) (string, error) {
	flags := flag.NewFlagSet("maintenance", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	transaction := flags.String("transaction", "", "update transaction from the recovery marker")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return "", diagnostic("invalid options; use --transaction with the ID in update-recovery-required.json")
	}
	if *transaction != "" && !transactionID.MatchString(*transaction) {
		return "", diagnostic("invalid transaction; use the ID in update-recovery-required.json")
	}
	return *transaction, nil
}

// removeCheckpoint removes every trace of a checkpoint and returns once that is on disk, so
// that power loss cannot bring an old checkpoint back beside a newer update's marker.
func removeCheckpoint() error {
	for _, path := range []string{checkpointPath(), checkpointPath() + partialSuffix, checkpointRecordPath(), checkpointRecordPath() + ".next"} {
		if err := removeDatabase(path); err != nil {
			return err
		}
	}
	return syncPath(filepath.Dir(checkpointPath()))
}

// removeDatabase removes a closed temporary database and the files SQLite keeps beside it. A
// journal or WAL left behind would be applied to the next database of the same name.
func removeDatabase(path string) error {
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// verifyCheckpoint accepts only a complete dashboard database. The integrity check alone is
// not enough: an empty file passes it, and so does any other program's database. Every
// dashboard version has the first migration and these tables. It reads only the bytes that the
// checksum covers.
func verifyCheckpoint(path string) error {
	db, err := openDB(path, "immutable")
	if err != nil {
		return err
	}
	defer db.Close()
	if err = checkIntegrity(db); err != nil {
		return err
	}
	var migrations, tables int
	if err = db.QueryRow(`SELECT (SELECT count(*) FROM schema_migrations WHERE name = '0000_init.sql'),
		(SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name IN
			('accounts', 'audit_log', 'journal_entries', 'purchase_requests', 'service_tokens', 'users'))`).Scan(&migrations, &tables); err != nil {
		return err
	}
	if migrations != 1 || tables != 6 {
		return diagnostic("not a dashboard database")
	}
	return nil
}

// linkCheckpoint is replaced in tests, to let another file take the name first.
var linkCheckpoint = os.Link

// publishCheckpoint copies the stopped database to .update-before.db. That name only ever
// holds a verified copy that is on disk, and an existing checkpoint is never replaced. Call
// it with the backup lock held: the temporary name is fixed.
func publishCheckpoint(transaction string) error {
	checkpoint, partial := checkpointPath(), checkpointPath()+partialSuffix
	if _, err := os.Lstat(checkpoint); err == nil {
		return diagnostic("a .update-before.db checkpoint already exists and was kept")
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := removeCheckpoint(); err != nil {
		return err
	}
	defer removeDatabase(partial) //nolint:errcheck // moved as it was from main.go
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	f.Close()
	if err = copyStopped(dbPath(), partial); err != nil {
		return err
	}
	if err = verifyCheckpoint(partial); err != nil {
		return diagnostic("the live database could not be copied as a complete dashboard database")
	}
	if err = syncPath(partial); err != nil {
		return err
	}
	sha, _, err := drivebackup.Digest(partial)
	if err != nil {
		return err
	}
	if err = writeCheckpointRecord(checkpointRecord{Transaction: transaction, SHA256: sha}); err != nil {
		return err
	}
	// A hard link publishes the verified inode atomically without replacing a destination.
	if err = linkCheckpoint(partial, checkpoint); err != nil {
		return err
	}
	return syncPath(filepath.Dir(checkpoint))
}

// restoreCheckpoint puts .update-before.db back as the live database. Nothing live changes
// until the checkpoint is known to be usable. SQLite then writes the copy as one transaction
// through the live WAL, so an interrupted restore leaves either the live database as it was or
// the complete copy, and can be repeated. Call it with the backup lock held.
func restoreCheckpoint(transaction string) error {
	if _, err := os.Stat(checkpointPath()); os.IsNotExist(err) {
		return diagnostic("there is no .update-before.db checkpoint; the live database was not touched")
	} else if err != nil {
		return err
	}
	// A checkpoint is one complete file. Anything beside it is from an unfinished copy or from
	// elsewhere, and SQLite would take it for part of the database.
	for _, suffix := range []string{"-journal", "-wal"} {
		if info, err := os.Stat(checkpointPath() + suffix); err == nil && info.Size() > 0 {
			return diagnostic("there is an unexpected .update-before.db" + suffix + " file beside the checkpoint; the live database was not touched")
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	record, err := readCheckpointRecord()
	if err != nil {
		return err
	}
	if record == nil && transaction != "" {
		return diagnostic(".update-before.db has no record of this update; the live database was not touched")
	}
	if record != nil {
		if record.Transaction != transaction {
			return diagnostic(".update-before.db belongs to another update than --transaction names; the live database was not touched")
		}
		if record.Restored {
			fmt.Println("The original database was already restored; the live database was not touched.")
			return nil
		}
		sha, _, err := drivebackup.Digest(checkpointPath())
		if err != nil {
			return err
		}
		if sha != record.SHA256 {
			return diagnostic(".update-before.db is not the file this update saved; the live database was not touched")
		}
	}
	if err := verifyCheckpoint(checkpointPath()); err != nil {
		return diagnostic(".update-before.db could not be verified as a complete dashboard database; the live database was not touched")
	}
	if record == nil {
		sha, _, err := drivebackup.Digest(checkpointPath())
		if err != nil {
			return err
		}
		record = &checkpointRecord{SHA256: sha}
	}
	if err := copyDatabaseFrom(checkpointPath(), "immutable", dbPath(), copyPause); err != nil {
		return err
	}
	// The restored database must be on disk before the record says that it is.
	for _, path := range []string{dbPath(), dbPath() + "-wal", filepath.Dir(dbPath())} {
		if err := syncPath(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	record.Restored = true
	return writeCheckpointRecord(*record)
}

func syncPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
