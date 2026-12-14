//go:build linux

package main

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"officerdashboard/internal/store"
)

const (
	thisUpdate  = "0123456789abcdef0123456789abcdef"
	otherUpdate = "fedcba9876543210fedcba9876543210"
)

// createDashboard creates a closed database with the dashboard's real schema, a records
// table that holds value, and enough filler pages that copying it takes several steps.
func createDashboard(t *testing.T, path, value string, fillerRows int) {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.W.Exec("CREATE TABLE filler(value BLOB); CREATE TABLE records(value TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.W.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
		INSERT INTO filler SELECT zeroblob(4000) FROM n`, fillerRows); err != nil {
		t.Fatal(err)
	}
	if _, err = db.W.Exec("INSERT INTO records VALUES(?)", value); err != nil {
		t.Fatal(err)
	}
}

// createLive puts a stopped database at path whose last committed change, "live", is only
// in its WAL, as after a crash. It returns the bytes of both files.
func createLive(t *testing.T, path string, fillerRows int) map[string][]byte {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "dashboard.db")
	createDashboard(t, origin, "old", fillerRows)
	db, err := sql.Open("sqlite3", origin)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE records SET value='live'"); err != nil {
		t.Fatal(err)
	}
	live := map[string][]byte{}
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(origin + suffix)
		if err != nil || len(data) == 0 {
			t.Fatalf("live database%s: %d bytes, %v", suffix, len(data), err)
		}
		if err = os.WriteFile(path+suffix, data, 0600); err != nil {
			t.Fatal(err)
		}
		live[suffix] = data
	}
	return live
}

// wantRefused runs a rollback that must fail and leave every byte of the live files alone.
func wantRefused(t *testing.T, path string, live map[string][]byte, args ...string) {
	t.Helper()
	if err := run(append([]string{"rollback"}, args...)); err == nil {
		t.Error("rollback accepted the checkpoint")
	}
	for suffix, want := range live {
		if got, err := os.ReadFile(path + suffix); err != nil || !bytes.Equal(got, want) {
			t.Errorf("rollback changed dashboard.db%s before refusing (%v)", suffix, err)
		}
	}
}

func setRecord(t *testing.T, path, value string) {
	t.Helper()
	execute(t, path, "UPDATE records SET value='"+value+"'")
}

func wantRecord(t *testing.T, path, want string) {
	t.Helper()
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var got string
	if err = db.QueryRow("SELECT value FROM records").Scan(&got); err != nil || got != want {
		t.Fatalf("live record = %q (%v), want %q", got, err, want)
	}
}

func execute(t *testing.T, path, statement string) {
	t.Helper()
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(statement); err != nil {
		t.Fatal(err)
	}
}

func wantNoFiles(t *testing.T, pattern string) {
	t.Helper()
	if files, err := filepath.Glob(pattern); err != nil || len(files) != 0 {
		t.Errorf("unexpected files %v (%v)", files, err)
	}
}

func TestCheckpointProcessHelper(t *testing.T) {
	command := os.Getenv("CHECKPOINT_PROCESS_HELPER")
	if command == "" {
		return
	}
	os.Args = append([]string{"dashboard-backup"}, strings.Fields(command)...)
	main()
}

// killDuring runs command in its own process and kills it once started reports true.
func killDuring(t *testing.T, command string, started func() bool) {
	t.Helper()
	process := exec.Command(os.Args[0], "-test.run=^TestCheckpointProcessHelper$")
	process.Env = append(os.Environ(), "CHECKPOINT_PROCESS_HELPER="+command)
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); !started(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			process.Process.Kill()
			process.Wait()
			t.Fatalf("%s did not start copying", command)
		}
	}
	process.Process.Kill()
	if err := process.Wait(); err == nil {
		t.Fatalf("%s finished before it was killed", command)
	}
}

// A host crash or kill in the middle of the copy must not leave anything that rollback
// accepts, and must not stop the next checkpoint.
func TestKilledCheckpointIsNotARollbackSource(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.db")
	checkpoint := filepath.Join(dir, ".update-before.db")
	t.Setenv("DB_PATH", path)
	createDashboard(t, path, "live", 10000)

	killDuring(t, "checkpoint", func() bool {
		files, _ := filepath.Glob(checkpoint + "*")
		return len(files) != 0
	})

	if _, err := os.Lstat(checkpoint); !os.IsNotExist(err) {
		t.Errorf("an unfinished checkpoint was published: %v", err)
	}
	if err := run([]string{"rollback"}); err == nil {
		t.Error("rollback accepted an unfinished checkpoint")
	}
	wantRecord(t, path, "live")

	if err := run([]string{"checkpoint"}); err != nil {
		t.Fatalf("leftovers of the killed run stopped the next checkpoint: %v", err)
	}
	wantNoFiles(t, checkpoint+"?*")
	setRecord(t, path, "migrated")
	if err := run([]string{"rollback"}); err != nil {
		t.Fatal(err)
	}
	wantRecord(t, path, "live")
	if err := run([]string{"cleanup"}); err != nil {
		t.Fatal(err)
	}
	wantNoFiles(t, filepath.Join(dir, ".update-before*"))
	wantNoFiles(t, filepath.Join(dir, ".migration-check.db*"))
}

func TestCancelledCheckpointLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.db")
	t.Setenv("DB_PATH", path)
	createDashboard(t, path, "live", 10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	previous := operationContext
	operationContext = ctx
	defer func() { operationContext = previous }()
	if err := run([]string{"checkpoint"}); err == nil {
		t.Fatal("cancelled checkpoint succeeded")
	}
	wantNoFiles(t, filepath.Join(dir, ".update-before.db*"))
}

func TestCheckpointRefusesADatabaseThatIsNotTheDashboard(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.db")
	t.Setenv("DB_PATH", path)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"checkpoint"}); err == nil {
		t.Error("an empty live database was accepted as a checkpoint")
	}
	wantNoFiles(t, filepath.Join(dir, ".update-before.db*"))
}

// Rollback must decide from the checkpoint alone, before it touches the live database or
// the committed changes that are still only in its WAL.
func TestRollbackRefusesUnusableCheckpointBeforeTouchingLiveData(t *testing.T) {
	dashboardThen := func(statement string) func(*testing.T, string) {
		return func(t *testing.T, checkpoint string) {
			createDashboard(t, checkpoint, "before", 10)
			execute(t, checkpoint, statement)
		}
	}
	otherDatabase := func(statement string) func(*testing.T, string) {
		return func(t *testing.T, checkpoint string) { execute(t, checkpoint, statement) }
	}
	for name, prepare := range map[string]func(*testing.T, string){
		"missing": func(*testing.T, string) {},
		"empty": func(t *testing.T, checkpoint string) {
			if err := os.WriteFile(checkpoint, nil, 0600); err != nil {
				t.Fatal(err)
			}
		},
		"truncated": func(t *testing.T, checkpoint string) {
			createDashboard(t, checkpoint, "before", 100)
			info, err := os.Stat(checkpoint)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.Truncate(checkpoint, info.Size()/8192*4096); err != nil {
				t.Fatal(err)
			}
		},
		"no migration table": dashboardThen("DROP TABLE schema_migrations"),
		"no migrations":      dashboardThen("DELETE FROM schema_migrations"),
		"another program's migration table": otherDatabase(
			"CREATE TABLE schema_migrations(version INTEGER); INSERT INTO schema_migrations VALUES(1)"),
		"another program's named migrations": otherDatabase(
			"CREATE TABLE schema_migrations(name TEXT); INSERT INTO schema_migrations VALUES('0001_create_posts.sql'); CREATE TABLE users(id)"),
		"migration recorded but tables missing": otherDatabase(
			"CREATE TABLE schema_migrations(name TEXT); INSERT INTO schema_migrations VALUES('0000_init.sql'); CREATE TABLE users(id)"),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "dashboard.db")
			t.Setenv("DB_PATH", path)
			live := createLive(t, path, 10)
			prepare(t, filepath.Join(dir, ".update-before.db"))
			wantRefused(t, path, live)
			wantRecord(t, path, "live")
		})
	}
}

// A checkpoint belongs to one update. Power loss can bring back the file of an earlier one.
func TestRollbackRefusesTheCheckpointOfAnotherUpdate(t *testing.T) {
	for name, test := range map[string]struct {
		prepare func(t *testing.T, checkpoint string)
		args    []string
	}{
		"other transaction": {args: []string{"--transaction=" + otherUpdate}},
		"no transaction":    {},
		"invalid options":   {args: []string{"--transaction"}},
		"replaced file": {args: []string{"--transaction=" + thisUpdate}, prepare: func(t *testing.T, checkpoint string) {
			if err := os.Remove(checkpoint); err != nil {
				t.Fatal(err)
			}
			createDashboard(t, checkpoint, "stale", 10)
		}},
		"no record": {args: []string{"--transaction=" + thisUpdate}, prepare: func(t *testing.T, checkpoint string) {
			if err := run([]string{"cleanup", "--transaction=" + thisUpdate}); err != nil {
				t.Fatal(err)
			}
			createDashboard(t, checkpoint, "stale", 10)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "dashboard.db")
			t.Setenv("DB_PATH", path)
			createDashboard(t, path, "before", 10)
			if err := run([]string{"checkpoint", "--transaction=" + thisUpdate}); err != nil {
				t.Fatal(err)
			}
			if test.prepare != nil {
				test.prepare(t, filepath.Join(dir, ".update-before.db"))
			}
			live := createLive(t, path, 10)
			wantRefused(t, path, live, test.args...)
			wantRecord(t, path, "live")
		})
	}
}

// Once the original database is back the previous app may run again, so restoring a second
// time would discard what it has written since.
func TestRepeatedRollbackKeepsWritesMadeSinceTheFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard.db")
	t.Setenv("DB_PATH", path)
	createDashboard(t, path, "before", 10)
	if err := run([]string{"checkpoint", "--transaction=" + thisUpdate}); err != nil {
		t.Fatal(err)
	}
	setRecord(t, path, "migrated")
	if err := run([]string{"rollback", "--transaction=" + thisUpdate}); err != nil {
		t.Fatal(err)
	}
	wantRecord(t, path, "before")
	setRecord(t, path, "written after the restore")
	if err := run([]string{"rollback", "--transaction=" + thisUpdate}); err != nil {
		t.Fatalf("a finished rollback must be safe to repeat: %v", err)
	}
	wantRecord(t, path, "written after the restore")
}

// A kill during the restore must leave the database as it was, including changes that are
// only in its WAL, and the restore must work when it is run again.
func TestKilledRollbackKeepsTheLiveDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard.db")
	t.Setenv("DB_PATH", path)
	createDashboard(t, path, "before", 10000)
	if err := run([]string{"checkpoint"}); err != nil {
		t.Fatal(err)
	}
	live := createLive(t, path, 10000)
	killDuring(t, "rollback", func() bool {
		info, err := os.Stat(path + "-wal")
		return err == nil && info.Size() > int64(len(live["-wal"]))
	})
	wantRecord(t, path, "live")
	if err := integrity(path); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"rollback"}); err != nil {
		t.Fatal(err)
	}
	wantRecord(t, path, "before")
}

func TestRollbackAndCleanupWaitForTheBackupLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.db")
	t.Setenv("DB_PATH", path)
	createDashboard(t, path, "before", 10)
	if err := run([]string{"checkpoint"}); err != nil {
		t.Fatal(err)
	}
	setRecord(t, path, "migrated")
	lock, err := os.OpenFile(filepath.Join(dir, ".backup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"rollback", "cleanup"} {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		previous := operationContext
		operationContext = ctx
		err := run([]string{command})
		operationContext = previous
		cancel()
		if err == nil {
			t.Errorf("%s ran while another command held the lock", command)
		}
	}
	wantRecord(t, path, "migrated")
	if _, err = os.Stat(filepath.Join(dir, ".update-before.db")); err != nil {
		t.Errorf("cleanup removed the checkpoint of a running command: %v", err)
	}
}

// The recorded checksum covers one file, but SQLite would also read a WAL or journal beside it.
func TestRollbackReadsNothingBesideTheRecordedCheckpoint(t *testing.T) {
	for _, suffix := range []string{"-wal", "-journal"} {
		t.Run(suffix, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "dashboard.db")
			checkpoint := filepath.Join(dir, ".update-before.db")
			t.Setenv("DB_PATH", path)
			createDashboard(t, path, "before", 10)
			if err := run([]string{"checkpoint", "--transaction=" + thisUpdate}); err != nil {
				t.Fatal(err)
			}
			stray := []byte("not empty")
			if suffix == "-wal" {
				// A WAL that fits: it was written for a copy of this very checkpoint.
				saved, err := os.ReadFile(checkpoint)
				if err != nil {
					t.Fatal(err)
				}
				twin := filepath.Join(t.TempDir(), "twin.db")
				if err = os.WriteFile(twin, saved, 0600); err != nil {
					t.Fatal(err)
				}
				db, err := sql.Open("sqlite3", twin)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err = db.Exec("UPDATE records SET value='foreign'"); err != nil {
					t.Fatal(err)
				}
				if stray, err = os.ReadFile(twin + suffix); err != nil || len(stray) == 0 {
					t.Fatalf("no WAL to place beside the checkpoint: %v", err)
				}
			}
			if err := os.WriteFile(checkpoint+suffix, stray, 0600); err != nil {
				t.Fatal(err)
			}
			live := createLive(t, path, 10)
			wantRefused(t, path, live, "--transaction="+thisUpdate)
			wantRecord(t, path, "live")

			if err := removeDatabase(checkpoint + suffix); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"rollback", "--transaction=" + thisUpdate}); err != nil {
				t.Fatalf("the checkpoint itself is still good: %v", err)
			}
			wantRecord(t, path, "before")
			wantNoFiles(t, checkpoint+"-*")
		})
	}
}

func TestCleanupKeepsTheCheckpointOfAnActiveUpdate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.db")
	t.Setenv("DB_PATH", path)
	createDashboard(t, path, "before", 10)
	for _, remove := range []string{"--transaction=" + thisUpdate, "--leftover"} {
		if err := run([]string{"checkpoint", "--transaction=" + thisUpdate}); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"cleanup"}, {"cleanup", "--transaction=" + otherUpdate}} {
			if err := run(args); err == nil {
				t.Errorf("%v removed the checkpoint of another update", args)
			}
		}
		for _, name := range []string{".update-before.db", ".update-before.json", ".migration-check.db"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := run([]string{"cleanup", remove}); err != nil {
			t.Fatal(err)
		}
		wantNoFiles(t, filepath.Join(dir, ".update-before*"))
	}
}

// An update whose checkpoint was refused because one saved by hand, or by 1.0.0 or older, was
// there cleans up after itself. It must not remove the copy that it was refused for.
func TestUpdateCleanupKeepsACheckpointItDidNotSave(t *testing.T) {
	for name, recorded := range map[string]bool{"by hand": true, "1.0.0 or older": false} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "dashboard.db")
			t.Setenv("DB_PATH", path)
			createDashboard(t, path, "before", 10)
			if err := run([]string{"checkpoint"}); err != nil {
				t.Fatal(err)
			}
			if !recorded {
				if err := os.Remove(checkpointRecordPath()); err != nil {
					t.Fatal(err)
				}
			}
			if err := run([]string{"checkpoint", "--transaction=" + thisUpdate}); err == nil {
				t.Fatal("the update replaced an existing checkpoint")
			}
			if err := run([]string{"cleanup", "--transaction=" + thisUpdate}); err == nil {
				t.Error("the update removed a checkpoint it did not save")
			}
			if _, err := os.Stat(checkpointPath()); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"cleanup"}); err != nil {
				t.Fatal(err)
			}
			wantNoFiles(t, filepath.Join(dir, ".update-before*"))
			if err := run([]string{"cleanup", "--transaction=" + thisUpdate}); err != nil {
				t.Errorf("cleanup with nothing to remove: %v", err)
			}
		})
	}
}

// The record is written before the checkpoint gets its name, and outlives it, so the ID in it
// alone does not say whose file is there. Neither cleanup that scripts/update runs may remove a
// file that the record does not describe.
func TestAutomaticCleanupKeepsAFileItsRecordDoesNotDescribe(t *testing.T) {
	foreign := []byte("somebody's only copy")
	publish := func(t *testing.T) {
		t.Helper()
		if err := run([]string{"checkpoint", "--transaction=" + thisUpdate}); err != nil {
			t.Fatal(err)
		}
	}
	replace := func(t *testing.T) {
		t.Helper()
		if err := os.Remove(checkpointPath()); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(checkpointPath(), foreign, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, prepare := range map[string]func(*testing.T){
		"stale record": func(t *testing.T) { publish(t); replace(t) },
		"no checksum": func(t *testing.T) {
			publish(t)
			replace(t)
			if err := writeCheckpointRecord(checkpointRecord{Transaction: thisUpdate}); err != nil {
				t.Fatal(err)
			}
		},
		"failed publication": func(t *testing.T) {
			link := linkCheckpoint
			defer func() { linkCheckpoint = link }()
			linkCheckpoint = func(source, target string) error {
				if err := os.WriteFile(target, foreign, 0600); err != nil {
					t.Fatal(err)
				}
				return link(source, target)
			}
			if err := run([]string{"checkpoint", "--transaction=" + thisUpdate}); err == nil {
				t.Fatal("the checkpoint replaced a file that took its name")
			}
		},
		"unreadable file": func(t *testing.T) {
			publish(t)
			if err := os.Remove(checkpointPath()); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(checkpointPath(), 0700); err != nil {
				t.Fatal(err)
			}
		},
	} {
		for _, mode := range []string{"--leftover", "--transaction=" + thisUpdate} {
			t.Run(name+"/"+strings.TrimPrefix(strings.SplitN(mode, "=", 2)[0], "--"), func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, "dashboard.db")
				t.Setenv("DB_PATH", path)
				createDashboard(t, path, "before", 10)
				prepare(t)
				if err := run([]string{"cleanup", mode}); err == nil || !strings.Contains(err.Error(), "it was kept") {
					t.Errorf("cleanup did not report the file it cannot attribute: %v", err)
				}
				info, err := os.Lstat(checkpointPath())
				if err != nil {
					t.Fatal(err)
				}
				if info.Mode().IsRegular() {
					if got, err := os.ReadFile(checkpointPath()); err != nil || !bytes.Equal(got, foreign) {
						t.Fatalf("the kept file changed (%v)", err)
					}
				}
				// With the file out of the way, what is left of the update can go.
				if err := os.Remove(checkpointPath()); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(checkpointPath()+partialSuffix, []byte("unfinished"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := run([]string{"cleanup", mode}); err != nil {
					t.Fatal(err)
				}
				wantNoFiles(t, filepath.Join(dir, ".update-before*"))
			})
		}
	}
}

// Before each update scripts/update removes what a closed one left behind. A copy that no
// update recorded may be the only one of its kind, so it is kept.
func TestLeftoverCleanupKeepsACopyOfUnknownOrigin(t *testing.T) {
	for name, prepare := range map[string]func() error{
		"by hand":           func() error { return nil },
		"no record":         func() error { return os.Remove(checkpointRecordPath()) },
		"unreadable record": func() error { return os.WriteFile(checkpointRecordPath(), []byte("{"), 0600) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "dashboard.db")
			t.Setenv("DB_PATH", path)
			createDashboard(t, path, "before", 10)
			if err := run([]string{"checkpoint"}); err != nil {
				t.Fatal(err)
			}
			if err := prepare(); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"cleanup", "--leftover"}); err == nil {
				t.Error("cleanup removed a checkpoint that no update recorded")
			}
			if _, err := os.Stat(checkpointPath()); err != nil {
				t.Fatal(err)
			}
			// Moved out of the way, it no longer stops the next update.
			if err := os.Rename(checkpointPath(), filepath.Join(t.TempDir(), "kept.db")); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"cleanup", "--leftover"}); err != nil {
				t.Fatal(err)
			}
			wantNoFiles(t, filepath.Join(dir, ".update-before*"))
		})
	}
}

// A cleanup can wait for the lock while checkpoint runs. What checkpoint publishes meanwhile
// is not what that cleanup was asked to remove.
func TestQueuedCleanupKeepsACheckpointPublishedWhileItWaited(t *testing.T) {
	published := t.TempDir()
	t.Setenv("DB_PATH", filepath.Join(published, "dashboard.db"))
	createDashboard(t, dbPath(), "before", 10)
	if err := run([]string{"checkpoint", "--transaction=" + thisUpdate}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("DB_PATH", filepath.Join(dir, "dashboard.db"))
	lock, err := os.OpenFile(filepath.Join(dir, ".backup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- run([]string{"cleanup", "--leftover"}) }()
	time.Sleep(time.Second)
	for _, name := range []string{".update-before.db", ".update-before.json"} {
		data, err := os.ReadFile(filepath.Join(published, name))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err == nil {
		t.Error("a queued cleanup removed a newer checkpoint")
	}
	for _, name := range []string{".update-before.db", ".update-before.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
}

// The checkpoint is published before the migration copy is made, under one lock. A cleanup that
// arrives in between already sees the new record, so having waited must be reason enough.
func TestLeftoverCleanupQueuedDuringTheMigrationCopyKeepsTheCheckpoint(t *testing.T) {
	for name, transaction := range map[string][]string{"update": {"--transaction=" + thisUpdate}, "by hand": nil} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "dashboard.db")
			t.Setenv("DB_PATH", path)
			createDashboard(t, path, "before", 10)
			if err := run(append([]string{"checkpoint"}, transaction...)); err != nil {
				t.Fatal(err)
			}
			lock, err := os.OpenFile(filepath.Join(dir, ".backup.lock"), os.O_CREATE|os.O_RDWR, 0600)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- run([]string{"cleanup", "--leftover"}) }()
			time.Sleep(time.Second)
			if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
				t.Fatal(err)
			}
			if err = <-done; err == nil {
				t.Error("a queued cleanup removed the checkpoint of a running command")
			}
			setRecord(t, path, "migrated")
			if err = run(append([]string{"rollback"}, transaction...)); err != nil {
				t.Fatal(err)
			}
			wantRecord(t, path, "before")
			// Once nothing else is running, the same cleanup removes the checkpoint of an update.
			// One saved by hand takes a cleanup by hand.
			remove := []string{"cleanup"}
			if transaction != nil {
				remove = append(remove, "--leftover")
			}
			if err = run(remove); err != nil {
				t.Fatal(err)
			}
			wantNoFiles(t, filepath.Join(dir, ".update-before*"))
		})
	}
}

// scripts/update asks these before it stops anything, so they must touch nothing.
func TestCheckpointVersionHasNoSideEffects(t *testing.T) {
	for _, question := range []string{"checkpoint-version", "update-tool-version"} {
		t.Run(question, func(t *testing.T) { wantAnswerWithoutSideEffects(t, question) })
	}
}

func wantAnswerWithoutSideEffects(t *testing.T, question string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DB_PATH", filepath.Join(dir, "dashboard.db"))
	t.Setenv("BACKUP_BEARER_SECRET", "direct-value")
	t.Setenv("BACKUP_BEARER_SECRET_FILE", filepath.Join(dir, "missing"))
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = write
	err = run([]string{question})
	os.Stdout = stdout
	write.Close()
	if err != nil {
		t.Fatal(err)
	}
	if output, err := io.ReadAll(read); err != nil || string(output) != "1\n" {
		t.Fatalf("%s printed %q (%v)", question, output, err)
	}
	wantNoFiles(t, filepath.Join(dir, "*"))
	wantNoFiles(t, filepath.Join(dir, ".*"))
}
