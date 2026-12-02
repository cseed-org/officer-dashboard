// Package backupstatus is the note the backup service leaves in the data volume after
// each scheduled backup, so that the dashboard's setup page can say when backups last
// succeeded without seeing backup.env or the backup store. Both containers mount the same
// volume (compose.cloudflare.yml), as for the Drive outbox. The note holds times,
// the D1 schedule and whether a recipient is set.
package backupstatus

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"officerdashboard/internal/backupcadence"
)

// File is the note's name, beside the database.
const File = ".backup-status.json"

// maxNote is the largest note Read accepts.
const maxNote = 4096

// Status is what the backup service last reported.
type Status struct {
	LastAttempt  time.Time `json:"last_attempt"`
	LastSuccess  time.Time `json:"last_success,omitzero"`
	RecipientSet bool      `json:"recipient_set"`
	Schedule     string    `json:"schedule,omitempty"`
}

// MaxAge follows the recorded cadence. Notes from earlier releases came from an hourly loop.
func (s Status) MaxAge() time.Duration {
	return (backupcadence.D1{Hourly: s.Schedule != "daily"}).MaxAge()
}

// Read returns the note in dataDir, or nil when the backup service has not written one.
func Read(dataDir string) (*Status, error) {
	f, err := os.Open(filepath.Join(dataDir, File))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("the backup status note cannot be read")
	}
	defer f.Close()
	// The note is a few dozen bytes; anything larger is not one the service wrote (review
	// N-5 of #134).
	raw, err := io.ReadAll(io.LimitReader(f, maxNote+1))
	if err != nil || len(raw) > maxNote {
		return nil, errors.New("the backup status note cannot be read")
	}
	var s Status
	if err := json.Unmarshal(raw, &s); err != nil || s.LastAttempt.IsZero() {
		return nil, errors.New("the backup status note is not one the backup service wrote")
	}
	return &s, nil
}

// Record notes one scheduled attempt at now: it succeeded or not, and whether
// BACKUP_AGE_RECIPIENT is set. The last success of an earlier run is kept. The note is
// replaced atomically, so a reader never sees half of it.
func Record(dataDir string, now time.Time, succeeded, recipientSet bool, schedule backupcadence.D1) error {
	s := Status{}
	if old, err := Read(dataDir); err == nil && old != nil {
		s.LastSuccess = old.LastSuccess
	}
	s.LastAttempt, s.RecipientSet = now.UTC(), recipientSet
	s.Schedule = "daily"
	if schedule.Hourly {
		s.Schedule = "hourly"
	}
	if succeeded {
		s.LastSuccess = now.UTC()
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dataDir, ".backup-status-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dataDir, File))
}
