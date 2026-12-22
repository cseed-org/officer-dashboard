//go:build linux

package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"officerdashboard/internal/drivebackup"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/store"
)

func TestLoopContinuesBackupsWhenSettingsReadFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.db")
	t.Setenv("DB_PATH", path)
	t.Setenv("BACKUP_MEMBERSHIP_API_TOKEN", "")
	db, err := openDB(path, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE proof (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BACKUP_AGE_RECIPIENT", key.Recipient().String())
	t.Setenv("BACKUP_BEARER_SECRET", "settings-test")
	fake := newFakeSink()
	server := httptest.NewServer(fake.handler())
	defer server.Close()
	t.Setenv("BACKUP_SINK_URL", server.URL)

	start := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	times := []time.Time{start, start.Add(time.Minute), start.Add(time.Hour),
		start.Add(2 * time.Hour), start.Add(2*time.Hour + time.Minute)}
	temporary := errors.New("sensitive SQLite settings-read detail")
	stop := errors.New("test finished")
	hourly := backupcadence.Settings{D1Schedule: backupcadence.D1Hourly, D1UTCHour: 3, DriveSchedule: backupcadence.DriveOff}
	pass := 0
	monthPair := filepath.Join(drivebackup.OutboxDir(dbPath()), "dashboard-2026-12.db.gz.age")
	read := func() (backupcadence.Settings, bool, error) {
		if pass == 2 {
			return hourly, true, nil
		}
		return backupcadence.Settings{}, true, temporary
	}
	var alerts []string
	err = runBackupLoop(read, func() time.Time { return times[pass] }, func(delay time.Duration) error {
		if delay <= 0 || delay > time.Minute {
			t.Fatalf("settings must be retried on the next poll, got delay %v", delay)
		}
		if pass == 1 {
			if _, err := os.Stat(monthPair); err != nil {
				t.Fatalf("startup fallback did not use monthly Drive: %v", err)
			}
		}
		if pass == 2 {
			if _, err := os.Stat(monthPair); !os.IsNotExist(err) {
				t.Fatalf("switching Drive off did not evict the queued monthly copy: %v", err)
			}
		}
		pass++
		if pass == len(times) {
			return stop
		}
		return nil
	}, func(_, message string) { alerts = append(alerts, message) })
	if !errors.Is(err, stop) || pass != len(times) {
		t.Fatalf("loop stopped on pass %d: %v", pass, err)
	}
	if len(fake.snapshots) != 3 || fake.snapshots[0].Kind != "daily" ||
		fake.snapshots[1].Kind != "hourly" || fake.snapshots[2].Kind != "hourly" {
		t.Fatal("expected daily startup fallback and hourly backups after loading hourly settings")
	}
	if len(alerts) != 2 {
		t.Fatalf("expected one settings-read alert per affected slot, got %v", alerts)
	}
	for _, alert := range alerts {
		if !strings.Contains(alert, "Cannot read backup settings") || strings.Contains(alert, temporary.Error()) {
			t.Fatalf("unexpected settings alert: %s", alert)
		}
	}
}

// scripts/update waits for the line: a loop that ends on its settings must not print it.
func TestLoopSaysOnceThatItStarted(t *testing.T) {
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "dashboard.db"))
	stdout := os.Stdout
	defer func() { os.Stdout = stdout }()
	output, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	os.Stdout = output
	for _, test := range []struct {
		errs []error // of each read of the settings
		want string
	}{
		{[]error{diagnostic("invalid schedule")}, ""},
		{[]error{errors.New("busy")}, "Backup loop started.\n"},
		{[]error{nil, nil}, "Backup loop started.\n"},
	} {
		if err := output.Truncate(0); err != nil {
			t.Fatal(err)
		}
		if _, err := output.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		pass, stop := 0, errors.New("test finished")
		_ = runBackupLoop(func() (backupcadence.Settings, bool, error) {
			return backupcadence.DefaultSettings(), true, test.errs[pass]
		}, time.Now, func(time.Duration) error {
			if pass++; pass == len(test.errs) {
				return stop
			}
			return nil
		}, func(string, string) {})
		if got, err := os.ReadFile(output.Name()); err != nil || string(got) != test.want {
			t.Errorf("settings reads %v: printed %q, %v; want %q", test.errs, got, err, test.want)
		}
	}
}

func TestSettingsReloadAndSeedAcrossUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard.db")
	t.Setenv("DB_PATH", path)
	t.Setenv(backupcadence.D1ScheduleKey, "hourly")
	t.Setenv(backupcadence.D1HourKey, "9")
	t.Setenv(backupcadence.DriveKey, "weekly")
	legacy, err := openDB(path, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec("CREATE TABLE legacy_proof (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	legacy.Close()
	initial := backupcadence.Settings{D1Schedule: backupcadence.D1Hourly, D1UTCHour: 9, DriveSchedule: backupcadence.DriveWeekly}
	if got, exists, err := currentBackupSettings(true); err != nil || !exists || got != initial {
		t.Fatalf("pre-migration settings = %+v, database exists %v, error %v", got, exists, err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got, _, err := currentBackupSettings(true); err != nil || got != initial {
		t.Fatalf("initial settings = %+v, %v", got, err)
	}
	if got, err := db.Read().BackupSettings(context.Background()); err != nil || got != initial {
		t.Fatalf("dashboard settings = %+v, %v", got, err)
	}
	t.Setenv(backupcadence.D1ScheduleKey, "ignored-after-initialization")
	if got, _, err := currentBackupSettings(true); err != nil || got != initial {
		t.Fatalf("persisted settings = %+v, %v", got, err)
	}
	next := backupcadence.Settings{D1Schedule: backupcadence.D1SixHours, D1UTCHour: 9, DriveSchedule: backupcadence.DriveOff}
	if err := db.Write(context.Background(), func(q *store.Queries) error {
		return q.SaveBackupSettings(context.Background(), next)
	}); err != nil {
		t.Fatal(err)
	}
	if got, _, err := currentBackupSettings(true); err != nil || got != next {
		t.Fatalf("next loop pass settings = %+v, %v", got, err)
	}
}
