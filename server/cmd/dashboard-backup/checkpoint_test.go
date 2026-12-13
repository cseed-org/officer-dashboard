//go:build linux

package main

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// createDashboard creates a closed database that holds one migration, value and
// enough filler pages that copying it takes several backup steps.
func createDashboard(t *testing.T, path, value string, fillerRows int) {
	t.Helper()
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA journal_mode=WAL;
		CREATE TABLE schema_migrations(name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL);
		INSERT INTO schema_migrations VALUES('0001_test.sql', 1);
		CREATE TABLE filler(value BLOB);
		CREATE TABLE records(value TEXT);`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
		INSERT INTO filler SELECT zeroblob(4000) FROM n`, fillerRows); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO records VALUES(?)", value); err != nil {
		t.Fatal(err)
	}
}

func setRecord(t *testing.T, path, value string) {
	t.Helper()
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE records SET value=?", value); err != nil {
		t.Fatal(err)
	}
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

func wantNoFiles(t *testing.T, pattern string) {
	t.Helper()
	if files, err := filepath.Glob(pattern); err != nil || len(files) != 0 {
		t.Errorf("unexpected files %v (%v)", files, err)
	}
}

func TestCheckpointProcessHelper(t *testing.T) {
	if os.Getenv("CHECKPOINT_PROCESS_HELPER") != "1" {
		return
	}
	os.Args = []string{"dashboard-backup", "checkpoint"}
	main()
}

// A host crash or kill in the middle of the copy must not leave anything that rollback
// accepts, and must not stop the next checkpoint.
func TestKilledCheckpointIsNotARollbackSource(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.db")
	checkpoint := filepath.Join(dir, ".update-before.db")
	t.Setenv("DB_PATH", path)
	createDashboard(t, path, "live", 10000)

	process := exec.Command(os.Args[0], "-test.run=^TestCheckpointProcessHelper$")
	process.Env = append(os.Environ(), "CHECKPOINT_PROCESS_HELPER=1")
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if files, _ := filepath.Glob(checkpoint + "*"); len(files) != 0 {
			break
		}
		if time.Now().After(deadline) {
			process.Process.Kill()
			process.Wait()
			t.Fatal("checkpoint did not start copying")
		}
	}
	process.Process.Kill()
	if err := process.Wait(); err == nil {
		t.Fatal("checkpoint finished before it was killed")
	}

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
	wantNoFiles(t, checkpoint+"*")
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
	execute := func(statement string) func(*testing.T, string) {
		return func(t *testing.T, checkpoint string) {
			createDashboard(t, checkpoint, "before", 10)
			db, err := sql.Open("sqlite3", checkpoint)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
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
			if err := os.Truncate(checkpoint, 50*4096); err != nil {
				t.Fatal(err)
			}
		},
		"other schema":  execute("DROP TABLE schema_migrations"),
		"no migrations": execute("DELETE FROM schema_migrations"),
	} {
		t.Run(name, func(t *testing.T) {
			// Copy the files while a connection is open, so the last change is only in the WAL.
			origin := filepath.Join(t.TempDir(), "dashboard.db")
			createDashboard(t, origin, "old", 10)
			db, err := sql.Open("sqlite3", origin)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec("UPDATE records SET value='live'"); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "dashboard.db")
			t.Setenv("DB_PATH", path)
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
			prepare(t, filepath.Join(dir, ".update-before.db"))

			if err := run([]string{"rollback"}); err == nil {
				t.Error("rollback accepted the checkpoint")
			}
			for suffix, want := range live {
				if got, err := os.ReadFile(path + suffix); err != nil || !bytes.Equal(got, want) {
					t.Errorf("rollback changed dashboard.db%s before refusing (%v)", suffix, err)
				}
			}
			wantRecord(t, path, "live")
		})
	}
}
