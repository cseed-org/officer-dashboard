package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/calendar"
	"officerdashboard/internal/drivebackup"
	"officerdashboard/internal/files"
	"officerdashboard/internal/store"
)

// driveBackupCmd restores or lists the encrypted database snapshots the uploader keeps in
// Google Drive, e.g.:
//
//	docker compose run --rm dashboard drive-backup list
//	docker compose run --rm dashboard drive-backup restore --latest --output /data/restore.db.gz.age
//
// It writes ciphertext only; decryption happens offline (backup.py restore --input).
func driveBackupCmd(args []string, getenv func(string) string, stdout io.Writer) error {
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
		return fmt.Errorf("%s is missing: without the dashboard database there is no stored Drive sign-in to use. Download the snapshot from the Drive web UI (Backups) and restore it offline with: backup.py restore --input <file> --identity <age identity> --output <new db>", s.DBPath)
	} else if err != nil {
		return err
	}
	db, err := openDB(s.DBPath)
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
	drive, err := connectDrive(ctx, s, db, nil)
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

// connectDrive builds the Drive the dashboard currently stores files in, the same choice
// api.storeSwitch makes: the member account an owner connected in Settings while the OAuth
// client is configured, else the service-account fallback, else ErrNotConnected (never
// connected) or ErrReconnect (Google refused the grant; an owner must reconnect). client is
// nil in production (default HTTP).
func connectDrive(ctx context.Context, s settings, db *store.DB, client files.Doer) (*files.Drive, error) {
	a, err := db.Read().DriveGoogleAccount(ctx)
	if errors.Is(err, store.ErrNotFound) {
		a, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	fallback := func() (*files.Drive, error) {
		if s.ServiceAccountJSON == "" || s.DriveRoot == "" {
			return nil, nil
		}
		return files.NewDrive(s.ServiceAccountJSON, s.DriveRoot, client)
	}
	if a != nil && a.Connected() && s.GoogleClientID != "" && s.GoogleSecret != "" {
		root := s.DriveRoot // the environment wins when set, as in the app
		if root == "" {
			root = a.RootFolderID
		}
		if root == "" {
			if fb, ferr := fallback(); fb != nil || ferr != nil {
				return fb, ferr
			}
			return nil, errors.New("choose the Google Drive folder for dashboard files in Settings (or set DRIVE_ROOT_FOLDER_ID)")
		}
		// The same check serve makes (api.Server.StartGoogle): a refresh would seal the new
		// token with this key, so a key the database's tokens are not sealed with, or a
		// check that cannot complete, stops the command before any token is read or written.
		if len(s.SealingKey) > 0 {
			match, err := db.CheckSealingKey(ctx, calendar.SealingKeyFingerprint(s.SealingKey), time.Now().UnixMilli())
			if err != nil {
				return nil, fmt.Errorf("the token sealing key could not be checked against the database: %w", err)
			}
			if !match {
				return nil, errors.New("the token sealing key on this host does not match the one the stored Google tokens were sealed with; " +
					"nothing was written. Put the original secrets/app/token-sealing-key back, or see docs/configuration.md, Token sealing key")
			}
		}
		tokenClient := client
		if tokenClient == nil {
			tokenClient = &http.Client{Timeout: 60 * time.Second}
		}
		src := &cliDriveTokens{db: db, client: tokenClient, id: s.GoogleClientID, secret: s.GoogleSecret, key: s.SealingKey, subject: a.Subject, connectedAt: a.ConnectedAt}
		return files.NewDriveWithTokens(src, root, client), nil
	}
	if fb, ferr := fallback(); fb != nil || ferr != nil {
		return fb, ferr
	}
	if a != nil && a.RevokedAt != nil {
		return nil, files.ErrReconnect
	}
	return nil, files.ErrNotConnected
}

// cliDriveTokens mirrors api's driveTokens for this offline command: the sealed access
// token while it is fresh, else a refresh-token grant whose result is sealed back into the
// account row, so later runs (and the dashboard) reuse it.
type cliDriveTokens struct {
	db          *store.DB
	client      files.Doer
	id, secret  string
	key         []byte // the token sealing key, nil without one
	subject     string
	connectedAt int64
}

func (t *cliDriveTokens) Token(ctx context.Context) (string, time.Time, error) {
	sealer := calendar.NewSealer(t.secret)
	if len(t.key) > 0 {
		sealer = calendar.NewKeyedSealer(t.key, t.secret)
	}
	a, err := t.db.Read().DriveGoogleAccount(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return "", time.Time{}, files.ErrNotConnected
	}
	if err != nil {
		return "", time.Time{}, err
	}
	if a.Subject != t.subject || a.ConnectedAt != t.connectedAt {
		return "", time.Time{}, files.ErrNotConnected // disconnected or replaced since this Drive was built
	}
	if a.RevokedAt != nil {
		return "", time.Time{}, files.ErrReconnect
	}
	if !a.Connected() {
		return "", time.Time{}, files.ErrNotConnected
	}
	if a.ClientID != nil && *a.ClientID != t.id {
		return "", time.Time{}, files.ErrReconnect // issued by another OAuth client
	}
	if a.ExpiresAt > time.Now().UnixMilli()+60_000 {
		if access, err := sealer.Open(a.SealedAccess); err == nil && access != "" {
			return access, time.UnixMilli(a.ExpiresAt), nil
		}
	}
	if t.id == "" || t.secret == "" {
		return "", time.Time{}, files.ErrNotConnected
	}
	src := &files.OAuthRefreshSource{
		ClientID: t.id, ClientSecret: t.secret,
		RefreshToken: func(context.Context) (string, error) { return sealer.Open(a.SealedRefresh) },
		Saved: func(ctx context.Context, tok files.OAuthToken) error {
			refresh := ""
			if tok.Refresh != "" {
				refresh = sealer.Seal(tok.Refresh)
			}
			return t.db.Write(ctx, func(q *store.Queries) error {
				_, err := q.SaveDriveAccess(ctx, t.subject, t.connectedAt, sealer.Seal(tok.Access), tok.Expiry.UnixMilli(), refresh)
				return err
			})
		},
		Revoked: func(ctx context.Context) {
			_ = t.db.Write(context.WithoutCancel(ctx), func(q *store.Queries) error {
				_, err := q.MarkDriveGoogleRevoked(ctx, t.subject, t.connectedAt, time.Now().UnixMilli())
				return err
			})
		},
		HTTP: t.client,
	}
	return src.Token(ctx)
}
