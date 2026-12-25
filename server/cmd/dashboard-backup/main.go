//go:build linux

// dashboard-backup is the static container backup and stopped-volume maintenance tool.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"time"

	sqlite "github.com/mattn/go-sqlite3"

	"officerdashboard/internal/drivebackup"
	discord "officerdashboard/internal/notify"
)

var operationContext = context.Background()

// diagnostic is reserved for fixed, application-authored reasons.
type diagnostic string

func (e diagnostic) Error() string { return string(e) }

// sanitize only renders known error types. For other errors, the host journal
// gets the type because the message may contain sensitive data.
func sanitize(err error, journal io.Writer) string {
	var detail diagnostic
	var status statusError
	var errno syscall.Errno
	var dbErr sqlite.Error
	var syntax *json.SyntaxError
	var field *json.UnmarshalTypeError
	switch {
	case errors.As(err, &detail):
		return detail.Error()
	case errors.As(err, &status):
		return status.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "request timed out"
	case errors.As(err, &dbErr):
		return "SQLite: " + dbErr.Code.Error()
	case errors.As(err, &errno):
		return errno.Error()
	case errors.As(err, &syntax), errors.As(err, &field):
		return "invalid JSON in backup sink response"
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "incomplete data"
	default:
		for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(err) {
			err = cause
		}
		fmt.Fprintf(journal, "backup error type: %s\n", reflect.TypeOf(err))
		return "unexpected error; check the backup configuration and local storage"
	}
}

func notifyFor(id, message string) {
	fmt.Fprintln(os.Stderr, message)
	if !discordEnabled(id) {
		return
	}
	if endpoint := setting("DISCORD_WEBHOOK_URL"); endpoint != "" {
		if err := discord.PostContent(context.Background(), nil, endpoint, message); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
}

// lockTaken reports whether another command holds the backup lock right now.
func lockTaken() bool {
	f, err := os.OpenFile(filepath.Join(filepath.Dir(dbPath()), ".backup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return false // locked reports it
	}
	defer f.Close()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == syscall.EWOULDBLOCK
}

func locked(fn func() error) error {
	f, err := os.OpenFile(filepath.Join(filepath.Dir(dbPath()), ".backup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if err != syscall.EWOULDBLOCK {
			return err
		}
		if err = pause(100 * time.Millisecond); err != nil {
			return err
		}
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if err = reclaimWork(); err != nil {
		return err
	}
	return fn()
}

func run(args []string) error {
	if len(args) == 0 {
		return diagnostic("usage: dashboard-backup backup|loop|download|checkpoint|rollback|cleanup|membership|schedule|sink-check")
	}
	if args[0] == "checkpoint-version" {
		fmt.Println(checkpointVersion)
		return nil
	}
	if args[0] == "update-tool-version" {
		fmt.Println(updateToolVersion)
		return nil
	}
	if args[0] == "discord-setting" && len(args) == 2 {
		return printDiscordSetting(args[1])
	}
	if args[0] == "schedule" {
		s, _, err := currentBackupSettings(false)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(s)
	}
	if err := loadSecretFiles(); err != nil {
		return err
	}
	switch args[0] {
	case "verify-discord":
		var err error
		if discordEnabled("host.test.backup") {
			err = discord.PostContent(operationContext, nil, setting("DISCORD_WEBHOOK_URL"), "TEST: Backup service alert delivery test.")
		}
		s, workerErr := newSink()
		if workerErr == nil {
			var receipt struct{ OK bool }
			workerErr = s.request("/verify-discord", "POST", nil, &receipt)
			if workerErr == nil && !receipt.OK {
				workerErr = diagnostic("Worker did not confirm delivery")
			}
		}
		if workerErr != nil {
			fmt.Fprintln(os.Stderr, "Worker delivery test:", sanitize(workerErr, os.Stderr))
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "Backup service delivery test:", err)
		}
		if err != nil || workerErr != nil {
			return diagnostic("Discord delivery check failed")
		}
		return nil
	case "loop":
		return loop()
	case "sink-check":
		return checkSink()
	case "backup":
		return locked(func() error {
			s, _, err := currentBackupSettings(false)
			if err != nil {
				return err
			}
			// The updater always takes a fresh snapshot outside the scheduled cadence.
			m, err := backupWithPublish(s.D1(), "hourly", nil)
			if err == nil {
				fmt.Println(m.ID)
			}
			return err
		})
	case "membership":
		return locked(func() error {
			s, _, err := currentBackupSettings(false)
			if err != nil {
				return err
			}
			return membership(s.D1())
		})
	case "download":
		flags := flag.NewFlagSet("download", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		output := flags.String("output", "", "new ciphertext destination")
		if err := flags.Parse(args[1:]); err != nil {
			return diagnostic("invalid download options; use --output with a new ciphertext destination")
		}
		if *output == "" {
			return diagnostic("output required")
		}
		return locked(func() error {
			s, err := newSink()
			if err != nil {
				return err
			}
			all, err := s.list()
			if err != nil {
				return err
			}
			for _, m := range all {
				if m.Kind != "d1-weekly" {
					return s.download(m, *output)
				}
			}
			return diagnostic("no committed SQLite snapshot")
		})
	case "checkpoint":
		transaction, err := transactionOption(args[1:])
		if err != nil {
			return err
		}
		return locked(func() error {
			if err := publishCheckpoint(transaction); err != nil {
				return err
			}
			return copyDatabase(dbPath(), filepath.Join(filepath.Dir(dbPath()), ".migration-check.db"))
		})
	case "rollback":
		transaction, err := transactionOption(args[1:])
		if err != nil {
			return err
		}
		return locked(func() error { return restoreCheckpoint(transaction) })
	case "cleanup":
		return cleanupCheckpoint(args[1:])
	}
	return diagnostic("unknown backup command")
}

func pause(duration time.Duration) error {
	select {
	case <-operationContext.Done():
		return operationContext.Err()
	case <-time.After(duration):
		return nil
	}
}

// Called only while holding the backup lock. MkdirTemp and CreateTemp use numeric suffixes;
// never follow symlinks or remove unrelated directories in the application volume.
func reclaimWork() error {
	_ = reclaimIn(drivebackup.OutboxDir(dbPath()), `^\.publish-[0-9]+$`) // trouble in the outbox never stops a backup
	return reclaimIn(filepath.Dir(dbPath()), `^(backup-|membership-|\.dashboard-download-|\.publish-|\.backup-status-)[0-9]+$`)
}

func reclaimIn(dir, names string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	owned := regexp.MustCompile(names)
	for _, entry := range entries {
		if !owned.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Getuid()) || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if strings.HasPrefix(entry.Name(), ".publish-") || strings.HasPrefix(entry.Name(), ".backup-status-") {
			if info.Mode().IsRegular() {
				_ = os.Remove(path) // a leftover file never stops a backup
			}
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	syscall.Umask(0077)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	operationContext = ctx
	if err := run(os.Args[1:]); err != nil {
		if len(os.Args) > 1 && os.Args[1] == "verify-discord" {
			fmt.Fprintln(os.Stderr, sanitize(err, os.Stderr))
			os.Exit(1)
		}
		command := "command"
		if len(os.Args) > 1 {
			switch os.Args[1] {
			case "backup", "loop", "download", "checkpoint", "rollback", "cleanup", "membership", "sink-check":
				command = os.Args[1]
			}
		}
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			if command == "loop" {
				notifyFor("host.backup.paused", "Backups paused: the backup service is stopping (host restart, update or manual stop). They resume when it starts again.")
				return
			}
			notifyFor("host.backup.stopped", "Backup "+command+" stopped by shutdown.")
		} else {
			notifyFor(failureMessage(command, err))
		}
		os.Exit(1)
	}
}
