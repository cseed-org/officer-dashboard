package api

import (
	"net/http"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

func (c *Ctx) backupSettingsAccess(q *store.Queries) error {
	if c.Agent != "" {
		return forbidden("Backup settings require an owner session")
	}
	_, err := c.ownerIn(q)
	return err
}

func (c *Ctx) backupSettingsGet() error {
	q := c.S.db.Read()
	if err := c.backupSettingsAccess(q); err != nil {
		return err
	}
	s, err := q.BackupSettings(c.Context())
	if err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, http.StatusOK, s)
	return nil
}

func (c *Ctx) backupSettingsPut() error {
	if err := c.backupSettingsAccess(c.S.db.Read()); err != nil {
		return err
	}
	var s backupcadence.Settings
	var hour validate.Field[int64]
	if err := c.jsonBody(func(r *validate.Reader) {
		s.D1Schedule = backupcadence.D1Mode(r.Str("d1Schedule", validate.S{Req: true}).V)
		if !s.D1Schedule.Valid() {
			r.Issues.Add("d1Schedule", "Choose hourly, 6h or daily")
		}
		s.DriveSchedule = backupcadence.Drive(r.Str("driveSchedule", validate.S{Req: true}).V)
		if !s.DriveSchedule.Valid() {
			r.Issues.Add("driveSchedule", "Choose off, weekly or monthly")
		}
		hour = r.Int("d1UtcHour", validate.I{Min: validate.Lo(0), Max: validate.Lo(23)})
	}); err != nil {
		return err
	}
	ctx := c.Context()
	if err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if err := c.backupSettingsAccess(q); err != nil {
			return err
		}
		before, err := q.BackupSettings(ctx)
		if err != nil {
			return err
		}
		s.D1UTCHour = before.D1UTCHour
		if hour.Set {
			s.D1UTCHour = int(hour.V)
		}
		// Even a save equal to the defaults establishes the owner's selection before
		// an uninitialized sidecar has a chance to seed its environment defaults.
		if err := q.SaveBackupSettings(ctx, s); err != nil {
			return err
		}
		if s == before {
			return nil
		}
		return c.audit(ctx, q, "backup_settings.updated", "backup_settings", "1", before, s)
	}); err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, http.StatusOK, s)
	return nil
}
