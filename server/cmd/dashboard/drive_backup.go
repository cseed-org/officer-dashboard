package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"officerdashboard/internal/api"
	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/calendar"
	"officerdashboard/internal/drivebackup"
	"officerdashboard/internal/files"
	"officerdashboard/internal/store"
)

// driveBackupCmd restores or lists the encrypted database snapshots the uploader keeps in
// Google Drive, e.g.:
//
//	docker compose run --rm --no-deps --entrypoint /app/dashboard dashboard drive-backup list
//	docker compose run --rm --no-deps --entrypoint /app/dashboard dashboard drive-backup restore --latest --output /data/restore.db.gz.age
//
// It writes ciphertext only; decryption happens offline (backup.py restore --input). In the
// database it saves only the Drive sign-in, when that is refreshed, refused or sealed again
// under the token sealing key, and that key's check value.
func driveBackupCmd(args []string, getenv func(string) string, stdout io.Writer) error {
	return driveBackup(args, getenv, stdout, nil)
}

// driveBackup is driveBackupCmd; client is nil in production (default HTTP).
func driveBackup(args []string, getenv func(string) string, stdout io.Writer, client *http.Client) error {
	err := runDriveBackup(args, getenv, stdout, client)
	if store.IsDatabaseError(err) {
		return databaseUnusable(err)
	}
	for _, signIn := range []error{files.ErrReconnect, files.ErrNotConnected, calendar.ErrGoogleRevoked} {
		if errors.Is(err, signIn) {
			return fmt.Errorf("%w (if the dashboard is down, %s)", err, driveWebRestore)
		}
	}
	return err
}

func databaseUnusable(err error) error {
	return fmt.Errorf("the dashboard database could not be used, and was not migrated: %w. "+
		"If another version made it, run the command with the image the dashboard last ran. Or %s", err, driveWebRestore)
}

// driveWebRestore is the way to a copy in Drive without the dashboard's database.
const driveWebRestore = "download the snapshot from the Drive web UI (Backups) and restore it offline with: backup.py restore --input <file> --identity <age identity> --output <new db>"

func runDriveBackup(args []string, getenv func(string) string, stdout io.Writer, client *http.Client) error {
	cmd := "restore"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	if cmd != "list" && cmd != "restore" {
		return fmt.Errorf("unknown drive-backup command %q (list or restore)", cmd)
	}
	fs := flag.NewFlagSet("drive-backup", flag.ContinueOnError)
	kind := fs.String("kind", "", "which copies: daily, weekly or monthly (defaults to the saved schedule)")
	name := fs.String("name", "", "exact Drive file name to restore (default: the newest)")
	latest := fs.Bool("latest", false, "restore the newest copy")
	output := fs.String("output", "", "new file for the verified ciphertext; never overwritten")
	s, err := loadSettings(fs, args, getenv)
	if err != nil {
		return err
	}
	if cmd == "restore" {
		if *name == "" && !*latest {
			return errors.New("pass --latest or --name <file>; drive-backup list shows the names")
		}
		if *output == "" {
			return errors.New("restore needs --output")
		}
	}
	// Never create or migrate the database here: the disaster case is exactly when the DB
	// is missing, and creating an empty one would defeat the entrypoint's missing-DB boot
	// guard. The total-loss path is the Drive web UI plus backup.py restore --input.
	if _, err := os.Stat(s.DBPath); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s is missing: without the dashboard database there is no stored Drive sign-in to use. Instead, %s", s.DBPath, driveWebRestore)
	} else if err != nil {
		return databaseUnusable(err)
	}
	db, err := store.OpenUnmigrated(s.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if *kind == "" && *name == "" {
		saved, err := db.Read().BackupSettings(ctx)
		if err != nil {
			return err
		}
		*kind = string(saved.DriveSchedule)
		if saved.DriveSchedule == backupcadence.DriveOff {
			*kind = string(backupcadence.DriveMonthly)
		}
	}
	drive, err := connectDrive(ctx, s, db, client)
	if err != nil {
		return err
	}
	switch cmd {
	case "list":
		if *kind == "" {
			*kind = "monthly"
		}
		kinds := []string{*kind}
		if *kind == "all" {
			kinds = []string{"daily", "weekly", "monthly"}
		}
		for _, k := range kinds {
			copies, err := drivebackup.List(ctx, drive, k)
			if err != nil {
				return err
			}
			for _, c := range copies {
				fmt.Fprintf(stdout, "%s\t%s\t%d bytes\tsha256 %s\n", k, c.Entry.Name, c.Entry.Size, c.Entry.AppProperties["sha256"])
			}
		}
		return nil
	default:
		b, err := drivebackup.Restore(ctx, drive, drivebackup.RestoreOptions{
			Name: *name, Latest: *latest, Kind: *kind, Output: *output,
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "restored %s (%d bytes, sha256 verified) to %s\n", b.Entry.Name, b.Entry.Size, *output)
		fmt.Fprintln(stdout, "still ciphertext: decrypt offline, e.g. backup.py restore --input <file> --identity <age identity> --output <new db>")
		return nil
	}
}

// connectDrive returns the Drive the dashboard stores files in (api.Server.Drive). client is
// nil in production (default HTTP).
func connectDrive(ctx context.Context, s settings, db *store.DB, client *http.Client) (*files.Drive, error) {
	cfg := api.Config{DB: db, DriveRootEnv: s.DriveRoot, SealingKey: s.SealingKey, LiveTypingOff: true}
	_, cfg.Alerts = discordSenders(s, slog.Default())
	if s.GoogleClientID != "" && s.GoogleSecret != "" {
		cfg.Google = calendar.NewGoogle(s.GoogleClientID, s.GoogleSecret)
		cfg.Google.HTTP.Timeout = time.Minute
	}
	if client != nil {
		cfg.DriveHTTP = client
		if cfg.Google != nil {
			cfg.Google.HTTP = client
		}
	}
	var fallbackErr error
	if s.ServiceAccountJSON != "" && s.DriveRoot != "" {
		if d, err := files.NewDrive(s.ServiceAccountJSON, s.DriveRoot, cfg.DriveHTTP); err != nil {
			fallbackErr = err
		} else {
			cfg.Files = d
		}
	}
	drive, err := api.New(cfg).Drive(ctx)
	var noRoot *api.APIError
	switch {
	case err != nil && fallbackErr != nil:
		return nil, errors.Join(fallbackErr, err)
	case errors.As(err, &noRoot):
		return nil, fmt.Errorf("%s Or set DRIVE_ROOT_FOLDER_ID", noRoot.Message)
	case err != nil:
		return nil, err
	}
	// A connected account's refresh seals the new token with this key, so a key the database's
	// tokens are not sealed with, or a check that cannot complete, stops the command first.
	if len(s.SealingKey) > 0 && cfg.Files != files.Store(drive) {
		match, err := db.CheckSealingKey(ctx, calendar.SealingKeyFingerprint(s.SealingKey), time.Now().UnixMilli())
		if err != nil {
			return nil, fmt.Errorf("drive-backup stopped and wrote nothing: the token sealing key could not be checked against the database: %w", err)
		}
		if !match {
			return nil, errors.New("drive-backup stopped and wrote nothing: the token sealing key on this host does not match the one the stored Google tokens were sealed with. " +
				"Put the original secrets/app/token-sealing-key back, or see docs/configuration.md, Token sealing key. Without that key, " + driveWebRestore)
		}
	}
	return drive, nil
}
