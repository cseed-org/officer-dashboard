//go:build linux

package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/backupstatus"
	"officerdashboard/internal/drivebackup"
)

// The marker survives the uploader deleting the files for a completed period.
func driveOutboxMarker(schedule backupcadence.Drive) string {
	period := "month"
	if schedule == backupcadence.DriveWeekly {
		period = "week"
	}
	return filepath.Join(filepath.Dir(dbPath()), ".drive-outbox-"+period)
}

func driveOutboxPeriod(schedule backupcadence.Drive) string {
	body, err := os.ReadFile(driveOutboxMarker(schedule))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(body))
}

const driveOutboxReplaced = " replaced"

func driveOutboxPublisher(schedule backupcadence.Drive, now time.Time) func(string) error {
	period := schedule.Period(now)
	if period == "" {
		return nil
	}
	marker := period
	switch driveOutboxPeriod(schedule) {
	case period + driveOutboxReplaced:
		return nil
	case period:
		// Replace a pair that the uploader set aside as damaged, but only once: a cause that
		// repeats must not publish at every backup.
		pair := filepath.Join(drivebackup.OutboxDir(dbPath()), "dashboard-"+period)
		_, rejected := os.Stat(pair + ".db.gz.age.rejected")
		_, waiting := os.Stat(pair + ".json")
		if rejected != nil || waiting == nil {
			return nil
		}
		marker += driveOutboxReplaced
	}
	return func(encrypted string) error {
		if err := publishDriveOutbox(encrypted, period, now, schedule); err != nil {
			return err
		}
		return backupstatus.Publish([]byte(marker+"\n"), driveOutboxMarker(schedule), 0600)
	}
}

// publishDriveOutbox hands a snapshot and its manifest to the Drive uploader.
func publishDriveOutbox(encrypted, period string, now time.Time, schedule backupcadence.Drive) error {
	dir := drivebackup.OutboxDir(dbPath())
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	sha, size, err := drivebackup.Digest(encrypted)
	if err != nil {
		return err
	}
	name := "dashboard-" + period + ".db.gz.age"
	sidecar := filepath.Join(dir, "dashboard-"+period+".json")
	if _, err := os.Stat(sidecar); err == nil {
		return nil // A previous publish can succeed before writing the marker.
	} else if !os.IsNotExist(err) {
		return err
	}
	if err = publishFile(encrypted, filepath.Join(dir, name)); err != nil {
		return err
	}
	manifest, err := json.Marshal(drivebackup.Manifest{SHA256: sha, Size: size, Created: now.UTC().Format(time.RFC3339), Kind: string(schedule)})
	if err != nil {
		return err
	}
	if err = backupstatus.Publish(manifest, sidecar, 0640); err != nil {
		return err
	}
	return capDriveOutbox(dir, len(period), 3)
}

// publishFile places source at target atomically (same-directory temp, then rename) with
// mode 0640: a hard link when the outbox shares the filesystem, a streamed copy otherwise.
func publishFile(source, target string) error {
	temp, err := os.CreateTemp(filepath.Dir(target), ".publish-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	temp.Close()
	if err = os.Remove(name); err != nil {
		return err
	}
	defer os.Remove(name)
	if err = os.Link(source, name); err != nil {
		in, err := os.Open(source)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, cancelReader{in})
		syncErr := out.Sync()
		closeErr := out.Close()
		switch {
		case copyErr != nil:
			return copyErr
		case syncErr != nil:
			return syncErr
		case closeErr != nil:
			return closeErr
		}
	}
	if err := os.Chmod(name, 0640); err != nil {
		return err
	}
	return os.Rename(name, target)
}

// capDriveOutbox keeps at most keep ciphertext files, deleting the oldest (their names
// sort chronologically) together with their manifests. A file evicted while it still
// waits for the Drive upload is called out: Drive backups are silently falling behind.
func capDriveOutbox(dir string, periodLength, keep int) error {
	matches, err := filepath.Glob(filepath.Join(dir, "dashboard-"+strings.Repeat("?", periodLength)+".db.gz.age"))
	if err != nil {
		return err
	}
	sort.Strings(matches)
	for len(matches) > keep {
		victim := matches[0]
		matches = matches[1:]
		if err := os.Remove(victim); err != nil {
			return err
		}
		manifest := strings.TrimSuffix(victim, ".db.gz.age") + ".json"
		if err := os.Remove(manifest); err != nil && !os.IsNotExist(err) {
			return err
		}
		notifyFor("host.backup.outbox-dropped", "Drive outbox dropped un-uploaded snapshot "+filepath.Base(victim)+": the dashboard has not uploaded queued Drive backups")
	}
	return nil
}

// Called under the backup lock so no other sidecar can publish while obsolete
// pairs are being removed. Clearing an evicted period's marker allows a later
// switch back to publish again within that period.
func evictInactiveDriveOutbox(active backupcadence.Drive) error {
	dir := drivebackup.OutboxDir(dbPath())
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, schedule := range []backupcadence.Drive{backupcadence.DriveWeekly, backupcadence.DriveMonthly} {
		if schedule == active {
			continue
		}
		marker := strings.TrimSuffix(driveOutboxPeriod(schedule), driveOutboxReplaced)
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasSuffix(name, ".json") {
				name = strings.TrimSuffix(name, ".json") + ".db.gz.age"
			}
			if !entry.Type().IsRegular() || !drivebackup.IsQueuedSnapshot(name, schedule) {
				continue
			}
			base := strings.TrimSuffix(name, ".db.gz.age")
			if base == "dashboard-"+marker {
				if err := os.Remove(driveOutboxMarker(schedule)); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}
