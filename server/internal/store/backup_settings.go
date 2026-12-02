package store

import (
	"context"
	"database/sql"
	"errors"

	"officerdashboard/internal/backupcadence"
)

func readBackupSettings(ctx context.Context, q Q) (backupcadence.Settings, error) {
	var s backupcadence.Settings
	err := q.QueryRowContext(ctx, `SELECT d1_schedule, d1_utc_hour, drive_schedule FROM backup_settings WHERE id = 1`).
		Scan(&s.D1Schedule, &s.D1UTCHour, &s.DriveSchedule)
	return s, err
}

func (q *Queries) BackupSettings(ctx context.Context) (backupcadence.Settings, error) {
	s, err := readBackupSettings(ctx, q.q)
	if errors.Is(err, sql.ErrNoRows) {
		return backupcadence.DefaultSettings(), nil
	}
	return s, err
}

func (q *Queries) SaveBackupSettings(ctx context.Context, s backupcadence.Settings) error {
	return q.Exec(ctx, `INSERT INTO backup_settings(id, d1_schedule, d1_utc_hour, drive_schedule) VALUES(1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET d1_schedule = excluded.d1_schedule,
		d1_utc_hour = excluded.d1_utc_hour, drive_schedule = excluded.drive_schedule`,
		s.D1Schedule, s.D1UTCHour, s.DriveSchedule)
}

// ReadBackupSettings reads without migrating or changing the database. The table can
// be absent in a pre-update snapshot or while the dashboard runs its migrations.
func ReadBackupSettings(ctx context.Context, db *sql.DB) (s backupcadence.Settings, installed, initialized bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name = 'backup_settings' AND type = 'table')`).Scan(&installed)
	if err != nil || !installed {
		return
	}
	s, err = readBackupSettings(ctx, db)
	if errors.Is(err, sql.ErrNoRows) {
		return s, true, false, nil
	}
	return s, true, err == nil, err
}

// InitializeBackupSettings seeds the migrated table once, preserving any concurrent Settings save.
func InitializeBackupSettings(ctx context.Context, db *sql.DB, s backupcadence.Settings) (backupcadence.Settings, error) {
	_, err := db.ExecContext(ctx, `INSERT INTO backup_settings(id, d1_schedule, d1_utc_hour, drive_schedule)
		VALUES(1, ?, ?, ?) ON CONFLICT(id) DO NOTHING`, s.D1Schedule, s.D1UTCHour, s.DriveSchedule)
	if err != nil {
		return backupcadence.Settings{}, err
	}
	return readBackupSettings(ctx, db)
}
