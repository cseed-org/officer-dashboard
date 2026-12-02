//go:build linux

package main

import (
	"context"
	"path/filepath"
	"testing"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/store"
)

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
