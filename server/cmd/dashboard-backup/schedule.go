//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/backupstatus"
	"officerdashboard/internal/drivebackup"
	"officerdashboard/internal/store"
)

// backupWithPublish takes an encrypted snapshot and uploads it to the D1 sink.
// publish, when set, also hands the same ciphertext to the dashboard's Drive uploader
// through the outbox; its failure only alerts and never stops the D1 copy.
func backupWithPublish(schedule backupcadence.D1, kind string, publish func(string) error) (snapshot, error) {
	work, err := os.MkdirTemp(filepath.Dir(dbPath()), "backup-")
	if err != nil {
		return snapshot{}, err
	}
	defer os.RemoveAll(work)
	if err = copyDatabase(dbPath(), filepath.Join(work, "snapshot.db")); err != nil {
		return snapshot{}, err
	}
	encrypted := filepath.Join(work, "snapshot.age")
	if err = encrypt(filepath.Join(work, "snapshot.db"), encrypted); err != nil {
		return snapshot{}, err
	}
	if publish != nil {
		if err := publish(encrypted); err != nil {
			if errors.Is(err, context.Canceled) {
				return snapshot{}, err
			}
			notifyFor("host.backup.outbox-failed", "Drive backup outbox publish failed ("+sanitize(err, os.Stderr)+"); the D1 snapshot continues")
		}
	}
	s, err := newSink()
	if err != nil {
		return snapshot{}, err
	}
	return s.upload(encrypted, kind, schedule)
}

func membership(schedule backupcadence.D1) error { //nolint:gocognit // moved as it was from main.go
	account, database := setting("BACKUP_MEMBERSHIP_ACCOUNT_ID"), setting("BACKUP_MEMBERSHIP_DATABASE_ID")
	endpoint := "https://api.cloudflare.com/client/v4/accounts/" + url.PathEscape(account) + "/d1/database/" + url.PathEscape(database) + "/export"
	client := &http.Client{Timeout: 120 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	bookmark := ""
	for attempt := 0; attempt < 60; attempt++ {
		payload := map[string]string{"output_format": "polling"}
		if bookmark != "" {
			payload["current_bookmark"] = bookmark
		}
		body, _ := json.Marshal(payload)
		req, _ := http.NewRequestWithContext(operationContext, "POST", endpoint, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+setting("BACKUP_MEMBERSHIP_API_TOKEN"))
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			return diagnostic("membership export request failed")
		}
		var r struct {
			Success bool `json:"success"`
			Result  struct {
				Status   string `json:"status"`
				Bookmark string `json:"at_bookmark"`
				Result   struct {
					URL string `json:"signed_url"`
				} `json:"result"`
			} `json:"result"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 100000)).Decode(&r)
		resp.Body.Close()
		if errors.Is(err, context.Canceled) {
			return err
		}
		if err != nil || !r.Success || r.Result.Status == "error" {
			return diagnostic("membership export rejected")
		}
		if r.Result.Status == "complete" {
			u, err := url.Parse(r.Result.Result.URL)
			if err != nil || u.Scheme != "https" {
				return diagnostic("invalid export URL")
			}
			work, err := os.MkdirTemp(filepath.Dir(dbPath()), "membership-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(work)
			downloadRequest, err := http.NewRequestWithContext(operationContext, "GET", u.String(), nil)
			if err != nil {
				return err
			}
			resp, err = client.Do(downloadRequest)
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return err
				}
				return diagnostic("membership download failed")
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				return diagnostic("membership download rejected")
			}
			path := filepath.Join(work, "membership.sql")
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			size, err := io.Copy(f, io.LimitReader(resp.Body, 500000001))
			f.Close()
			if err != nil {
				return err
			}
			if size > 500000000 {
				return diagnostic("membership export too large")
			}
			encrypted := filepath.Join(work, "membership.age")
			if err = encrypt(path, encrypted); err != nil {
				return err
			}
			s, err := newSink()
			if err != nil {
				return err
			}
			_, err = s.upload(encrypted, "d1-weekly", schedule)
			return err
		}
		bookmark = r.Result.Bookmark
		if err := pause(5 * time.Second); err != nil {
			return err
		}
	}
	return diagnostic("membership export timed out")
}

func scheduled(schedule backupcadence.D1, drive backupcadence.Drive, now time.Time) error {
	if _, err := os.Stat(dbPath()); os.IsNotExist(err) {
		output := dbPath() + ".recovery.age"
		s, err := newSink()
		if err != nil {
			return err
		}
		all, err := s.list()
		if err != nil {
			return err
		}
		// A staged file is trusted only if it still matches a committed manifest.
		if sha, size, err := drivebackup.Digest(output); err == nil {
			for _, m := range all {
				if m.Kind != "d1-weekly" && m.Size == size && m.SHA256 == sha {
					return nil
				}
			}
		}
		if err := os.Remove(output); err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, m := range all {
			if m.Kind != "d1-weekly" {
				return s.download(m, output)
			}
		}
		return diagnostic("no recovery snapshot available")
	}
	if s, err := newSink(); err == nil {
		checkSinkRevision(s) // alerts only; never stops the backup
	}
	kind := "daily"
	if schedule.Mode != backupcadence.D1Daily {
		kind = "hourly"
	}
	m, err := backupWithPublish(schedule, kind, driveOutboxPublisher(drive, now))
	// The note the setup page reads (internal/backupstatus): advisory, so a failure to
	// write it never fails the backup.
	_ = backupstatus.Record(filepath.Dir(dbPath()), now, err == nil, recipientSet())
	if err != nil {
		return err
	}
	if err = followUp(schedule, m.ID, now); err != nil {
		return followUpError{err, m.ID}
	}
	return nil
}

// followUpError says that the snapshot is stored but the work after it failed.
type followUpError struct {
	error
	snapshot string
}

func (e followUpError) Unwrap() error { return e.error }

// followUp promotes the snapshot when it is the first of its UTC day and takes the weekly
// membership export when it is due. It can be repeated: the sink says what is missing.
func followUp(schedule backupcadence.D1, snapshotID string, now time.Time) error {
	membershipConfigured := setting("BACKUP_MEMBERSHIP_API_TOKEN") != ""
	if schedule.Mode == backupcadence.D1Daily && !membershipConfigured {
		return nil
	}
	s, err := newSink()
	if err != nil {
		return err
	}
	all, err := s.list()
	if err != nil {
		return err
	}
	now = now.UTC()
	day := now.Format("2006-01-02")
	weekday := (int(now.Weekday()) + 6) % 7
	week := now.AddDate(0, 0, -weekday).Format("2006-01-02")
	daily, weekly := false, false
	for _, m := range all {
		if m.Kind == "daily" && strings.HasPrefix(m.CreatedAt, day) {
			daily = true
		}
		if m.Kind == "d1-weekly" && m.CreatedAt >= week {
			weekly = true
		}
	}
	if schedule.Mode != backupcadence.D1Daily && !daily {
		if err = s.request("/snapshots/"+snapshotID+"/promote", "POST", nil, nil); err != nil {
			return err
		}
	}
	if !weekly && membershipConfigured {
		return membership(schedule)
	}
	return nil
}

func currentBackupSettings(initialize bool) (backupcadence.Settings, bool, error) {
	path := dbPath()
	_, err := os.Stat(path)
	if os.IsNotExist(err) {
		s, err := initialBackupSettings()
		return s, false, err
	}
	if err != nil {
		return backupcadence.Settings{}, true, err
	}
	db, err := openDB(path, "ro")
	if err != nil {
		return backupcadence.Settings{}, true, err
	}
	s, installed, initialized, err := store.ReadBackupSettings(operationContext, db)
	db.Close()
	if err != nil || initialized {
		return s, true, err
	}
	s, err = initialBackupSettings()
	if err != nil || !installed || !initialize {
		return s, true, err
	}
	db, err = openDB(path, "rw")
	if err != nil {
		return s, true, err
	}
	defer db.Close()
	s, err = store.InitializeBackupSettings(operationContext, db, s)
	return s, true, err
}

func initialBackupSettings() (backupcadence.Settings, error) {
	s, err := backupcadence.FromEnv(setting)
	if err != nil {
		return s, diagnostic(err.Error())
	}
	return s, nil
}

func loop() error {
	ctx, cancel := context.WithCancel(operationContext)
	var relay sync.WaitGroup
	relay.Go(func() { relayDiscordSettings(ctx) })
	defer relay.Wait()
	defer cancel()
	return runBackupLoop(func() (backupcadence.Settings, bool, error) {
		return currentBackupSettings(true)
	}, time.Now, pause, notifyFor)
}

func runBackupLoop(readSettings func() (backupcadence.Settings, bool, error), clock func() time.Time, wait func(time.Duration) error, alert func(id, message string)) error { //nolint:gocognit // one loop: the schedule, retries and alerts share its state
	var lastAlert, retryAt, lastSnapshot, lastRecovery, lastSettingsAlert, lastOutboxAlert time.Time
	sayStarted := sync.OnceFunc(func() { fmt.Println(loopStarted) })
	var prunedFor backupcadence.Drive
	// unfinished is the stored snapshot whose follow-up work failed. Only that work is tried
	// again, every hour until the next backup is due.
	unfinished := ""
	current, loaded := backupcadence.DefaultSettings(), false
	for {
		settings, hasDB, err := readSettings()
		now := clock()
		if err != nil {
			var invalidDefault diagnostic
			if errors.Is(err, context.Canceled) || (!loaded && errors.As(err, &invalidDefault)) {
				return err
			}
			slot := current.D1().Slot(now)
			if !lastSettingsAlert.Equal(slot) {
				alert("host.backup.failed", "Cannot read backup settings ("+sanitize(err, os.Stderr)+"). Continuing with the last known or default schedule.")
				lastSettingsAlert = slot
			}
		} else {
			if settings.D1() != current.D1() {
				retryAt, lastAlert = time.Time{}, time.Time{}
			}
			current, loaded = settings, true
			if prunedFor != current.DriveSchedule {
				prunedFor = ""
				err := locked(func() error { return evictInactiveDriveOutbox(current.DriveSchedule) })
				if err == nil {
					prunedFor = current.DriveSchedule
				} else if errors.Is(err, context.Canceled) {
					return err
				} else if slot := current.D1().Slot(now); !lastOutboxAlert.Equal(slot) {
					alert("host.backup.failed", "Cannot evict Drive backups from a previous schedule: "+sanitize(err, os.Stderr))
					lastOutboxAlert = slot
				}
			}
		}
		sayStarted()
		schedule := current.D1()
		lastSuccess := lastRecovery
		if hasDB {
			lastSuccess = lastSnapshot
			if note, err := backupstatus.Read(filepath.Dir(dbPath())); err == nil && note != nil &&
				note.RecipientSet == recipientSet() && note.LastSuccess.After(lastSuccess) {
				lastSuccess = note.LastSuccess
			}
		}
		next := schedule.Next(now, lastSuccess)
		followUpOnly := unfinished != "" && next.After(now)
		if followUpOnly || retryAt.After(next) {
			next = retryAt
		}
		if !next.After(now) {
			err := locked(func() error {
				if followUpOnly {
					return followUp(schedule, unfinished, now)
				}
				return scheduled(schedule, current.DriveSchedule, now)
			})
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return err
				}
				var stored followUpError
				if errors.As(err, &stored) {
					unfinished, lastSnapshot = stored.snapshot, now
				}
				slot := schedule.Slot(now)
				if id, message := failureMessage("loop", err); id == "host.backup.blocked" {
					alert(id, message) // on every try, until storage or budget is free
				} else if !lastAlert.Equal(slot) {
					alert(id, message)
					lastAlert = slot
				}
				retryAt = clock().Truncate(time.Hour).Add(time.Hour)
				next = retryAt
			} else {
				switch {
				case followUpOnly: // the snapshot was stored earlier
				case hasDB:
					lastSnapshot = now
				default:
					lastRecovery = now
				}
				unfinished, retryAt = "", time.Time{}
				next = schedule.Slot(now).Add(schedule.Interval())
			}
		}
		// Poll the saved setting even when the next backup is hours away.
		if err := wait(min(time.Minute, next.Sub(clock()))); err != nil {
			return err
		}
	}
}
