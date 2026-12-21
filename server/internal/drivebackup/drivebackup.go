// Package drivebackup uploads the encrypted database snapshots the backup sidecar
// publishes in the data volume's drive-outbox to the shared Google Drive
// (Backups/weekly or Backups/monthly), verifies
// each upload against Drive's metadata, and prunes old copies. The sidecar encrypts; the
// dashboard holds the Drive sign-in, so the uploader is the only writer with Drive access.
package drivebackup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/files"
)

// Retention: how many copies stay in Drive after a verified upload.
const (
	WeeklyKeep  = 12
	MonthlyKeep = 12
)

// stuckAfter is how long a snapshot may wait in the outbox before uploads are considered
// stuck and an alert goes out. The alert applies only to snapshots queued for upload.
const stuckAfter = 36 * time.Hour

// Manifest is the sidecar's description of one published ciphertext (dashboard-<day>.json).
type Manifest struct {
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Created string `json:"created"`
	Kind    string `json:"kind"`
}

// Store is the part of *files.Drive the uploader and restore need.
type Store interface {
	EnsureFolder(ctx context.Context, path []string) (string, error)
	FindFolder(ctx context.Context, path []string) (string, error)
	List(ctx context.Context, folderID string) ([]files.Entry, error)
	UploadStream(ctx context.Context, folder []string, name, mimeType string, r io.Reader, size int64, appProps map[string]string) (files.Entry, error)
	Download(ctx context.Context, id string) (io.ReadCloser, error)
	DeleteByID(ctx context.Context, id string) error
}

// OutboxDir is the handoff directory below the database file, shared with the backup
// sidecar over the data volume.
func OutboxDir(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "drive-outbox")
}

// IsQueuedSnapshot reports whether the uploader handles a ciphertext under this policy.
func IsQueuedSnapshot(name string, schedule backupcadence.Drive) bool {
	switch schedule {
	case backupcadence.DriveWeekly:
		return weekNameRE.MatchString(name)
	case backupcadence.DriveMonthly:
		return monthNameRE.MatchString(name)
	default:
		return false
	}
}

// Service runs the hourly upload pass.
type Service struct {
	// Drive resolves the Drive store for one pass ((*api.Server).Drive in production); an
	// error (files.ErrNotConnected, files.ErrReconnect, or a 503) means Drive is not
	// connected and the pass only watches for stuck snapshots.
	Drive func(ctx context.Context) (Store, error)
	// Outbox is the directory the sidecar publishes to (OutboxDir).
	Outbox string
	// Schedule reads the current database setting. A nil resolver uses monthly.
	Schedule func(ctx context.Context) (backupcadence.Drive, error)
	// Alert delivers an operator alert ((*notify.Alerter).Alert in production, already
	// rate-limited per key); nil logs only.
	Alert func(ctx context.Context, key, message string)
	Log   *slog.Logger
	Now   func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// alert logs and forwards one alert; the production Alerter rate-limits per key.
func (s *Service) alert(ctx context.Context, key, message string) {
	s.log().Warn(message)
	if s.Alert != nil {
		s.Alert(ctx, key, message)
	}
}

var (
	dayNameRE  = regexp.MustCompile(`^dashboard-(\d{4}-\d{2}-\d{2})\.db\.gz\.age$`)
	manifestRE = regexp.MustCompile(`^dashboard-\d{4}-(?:W\d{2}|\d{2}(?:-\d{2})?)\.json$`)
	backupMIME = "application/octet-stream"
)

// pending is one outbox ciphertext with its manifest, waiting for upload.
type pending struct {
	name     string
	path     string
	manifest Manifest
	created  time.Time
}

func (p pending) manifestPath() string {
	return strings.TrimSuffix(p.path, ".db.gz.age") + ".json"
}

// scan lists the upload-ready outbox files (oldest first) and drops manifests whose
// ciphertext is gone, which a finished upload can leave behind. A manifest it cannot use
// alerts and never holds up the other files.
func (s *Service) scan(ctx context.Context, schedule backupcadence.Drive) ([]pending, error) {
	entries, err := os.ReadDir(s.Outbox)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []pending
	for _, e := range entries {
		name := e.Name()
		if manifestRE.MatchString(name) {
			base := strings.TrimSuffix(name, ".json")
			if _, err := os.Stat(filepath.Join(s.Outbox, base+".db.gz.age")); errors.Is(err, os.ErrNotExist) {
				_ = os.Remove(filepath.Join(s.Outbox, name))
			}
			continue
		}
		if !IsQueuedSnapshot(name, schedule) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.Outbox, strings.TrimSuffix(name, ".db.gz.age")+".json"))
		if errors.Is(err, os.ErrNotExist) {
			continue // mid-publish: the sidecar writes the manifest last
		}
		if err != nil {
			// The read may work next time, so this says nothing about the pair.
			s.alert(ctx, "drive-backup-scan", "Google Drive backups: cannot read the manifest of "+name+"; trying again at the next pass: "+err.Error())
			continue
		}
		p := pending{name: name, path: filepath.Join(s.Outbox, name)}
		if err := json.Unmarshal(raw, &p.manifest); err != nil {
			s.alert(ctx, "drive-backup-upload", "Google Drive backups: the manifest of "+name+" is damaged; the snapshot was set aside: "+err.Error())
			s.reject(p)
			continue
		}
		p.created, err = time.Parse(time.RFC3339, p.manifest.Created)
		if err != nil {
			p.created = time.Time{}
			if info, statErr := e.Info(); statErr == nil {
				p.created = info.ModTime()
			}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// RunOnce uploads every waiting snapshot, verifies it, then applies retention. A failure
// alerts (rate-limited) and keeps retryable outbox files for the next hourly pass.
// Snapshots older than stuckAfter alert as stuck only when Drive is disconnected or
// their upload fails and they remain queued; successful uploads awaiting retention do not.
func (s *Service) RunOnce(ctx context.Context) error {
	schedule := backupcadence.DriveMonthly
	if s.Schedule != nil {
		var err error
		schedule, err = s.Schedule(ctx)
		if err != nil {
			s.alert(ctx, "drive-backup-scan", "Google Drive backups: cannot read the saved schedule")
			return err
		}
	}
	if schedule == backupcadence.DriveOff {
		return nil
	}
	waiting, err := s.scan(ctx, schedule)
	if err != nil {
		s.alert(ctx, "drive-backup-scan", "Google Drive backups: cannot read the outbox: "+err.Error())
		return err
	}
	if len(waiting) == 0 {
		return nil
	}
	alertStuck := func(p pending) {
		if !p.created.IsZero() && s.now().Sub(p.created) > stuckAfter {
			s.alert(ctx, "drive-backup-stuck", "Google Drive backups are stuck: "+p.name+" has waited over 36 hours for upload")
		}
	}
	var store Store
	if s.Drive != nil {
		st, err := s.Drive(ctx)
		if err != nil {
			s.log().Info("Google Drive backups waiting, but Drive is not connected", "count", len(waiting), "error", err)
			for _, p := range waiting {
				alertStuck(p)
			}
			return nil
		}
		store = st
	}
	if store == nil {
		s.log().Info("Google Drive backups waiting, but Drive is not connected", "count", len(waiting))
		for _, p := range waiting {
			alertStuck(p)
		}
		return nil
	}
	var uploaded []pending
	for _, p := range waiting {
		if err := s.upload(ctx, store, p, schedule); err != nil {
			if ctx.Err() != nil {
				return ctx.Err() // shutting down mid-upload is not a failure
			}
			// One bad file must not block the newer snapshots behind it.
			s.alert(ctx, "drive-backup-upload", "Google Drive backup upload failed for "+p.name+"; continuing with newer snapshots: "+err.Error())
			if errors.Is(err, errPermanent) {
				s.reject(p)
			} else {
				alertStuck(p)
			}
			continue
		}
		uploaded = append(uploaded, p)
	}
	if len(uploaded) > 0 {
		// Keep the pairs until retention also succeeds so the next pass can retry.
		if err := s.retention(ctx, store, schedule); err != nil {
			s.alert(ctx, "drive-backup-retention", "Google Drive backup retention failed: "+err.Error())
			return err
		}
		for _, p := range uploaded {
			if err := s.removeUploaded(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// errPermanent marks upload failures that can never succeed on retry (a corrupt outbox pair).
var errPermanent = errors.New("will not succeed on retry")

// reject sets a permanently failed pair aside (<name>.rejected) so later passes and the
// operator no longer trip over it. The ciphertext goes last: the sidecar replaces the pair
// when it sees that file.
func (s *Service) reject(p pending) {
	if err := os.Rename(p.manifestPath(), p.manifestPath()+".rejected"); err != nil {
		s.log().Warn("could not set aside the rejected outbox file", "path", p.manifestPath(), "error", err)
		return
	}
	if err := os.Rename(p.path, p.path+".rejected"); err != nil {
		s.log().Warn("could not set aside the rejected outbox file", "path", p.path, "error", err)
		_ = os.Rename(p.manifestPath()+".rejected", p.manifestPath()) // the next pass tries again
	}
}

// Hourly runs a pass at startup and then every hour until ctx ends, in the pattern of
// cfsync.Service.Daily.
func (s *Service) Hourly(ctx context.Context) {
	for {
		if err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
			s.log().Warn("Google Drive backup pass failed; retrying in an hour", "error", err)
		}
		timer := time.NewTimer(time.Hour)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// Digest returns the ciphertext SHA-256 and size in bytes.
func Digest(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, f)
	return hex.EncodeToString(hash.Sum(nil)), size, err
}

func findByName(ctx context.Context, store Store, folderID, name string) (*files.Entry, error) {
	entries, err := store.List(ctx, folderID)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if entries[i].Name == name && !entries[i].IsFolder() {
			return &entries[i], nil
		}
	}
	return nil, nil
}

// upload sends the snapshot to its configured Drive destinations.
func (s *Service) upload(ctx context.Context, store Store, p pending, schedule backupcadence.Drive) error {
	sha, size, err := Digest(p.path)
	if err != nil {
		return err
	}
	if sha != p.manifest.SHA256 || size != p.manifest.Size {
		return fmt.Errorf("outbox file %s does not match its manifest: %w", p.name, errPermanent)
	}
	return s.uploadCopy(ctx, store, p, string(schedule))
}

func (s *Service) removeUploaded(p pending) error {
	// The sidecar's outbox cap may have evicted the pair while it uploaded; that is fine.
	if err := os.Remove(p.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(p.manifestPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.log().Warn("uploaded snapshot's manifest not removed", "path", p.manifestPath(), "error", err)
	}
	return nil
}

func (s *Service) uploadCopy(ctx context.Context, store Store, p pending, kind string) error {
	folder := []string{"Backups", kind}
	id, err := store.EnsureFolder(ctx, folder)
	if err != nil {
		return err
	}
	existing, err := findByName(ctx, store, id, p.name)
	if err != nil {
		return err
	}
	sha, size := p.manifest.SHA256, p.manifest.Size
	if existing != nil {
		// Preserve the first copy of this period, including older monthly backups.
		return checkExistingCopy(ctx, store, *existing)
	}
	props := map[string]string{"sha256": sha, "size": strconv.FormatInt(size, 10), "kind": kind}
	if err := s.uploadStream(ctx, store, folder, p, size, props); err != nil {
		return err
	}
	if err := verify(ctx, store, id, p.name, size, sha); err != nil {
		return err
	}
	// A rejected pair may still hold good bytes, so it stays until a newer snapshot is in Drive.
	if uploaded, err := os.Stat(p.path); err == nil {
		rejected, _ := filepath.Glob(filepath.Join(s.Outbox, "dashboard-*.db.gz.age.rejected"))
		for _, path := range rejected {
			if info, err := os.Stat(path); err == nil && info.ModTime().Before(uploaded.ModTime()) {
				_ = os.Remove(path)
				_ = os.Remove(strings.TrimSuffix(path, ".db.gz.age.rejected") + ".json.rejected")
			}
		}
	}
	return nil
}

// checkExistingCopy returns nil only for a copy that Restore would accept, because the queued
// pair is then deleted. With a broken one the pair stays queued until someone deletes that copy.
func checkExistingCopy(ctx context.Context, store Store, e files.Entry) error {
	rc, err := store.Download(ctx, e.ID)
	if err != nil {
		return err
	}
	defer rc.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, rc)
	if err != nil {
		return err
	}
	if n != e.Size || hex.EncodeToString(hash.Sum(nil)) != e.AppProperties["sha256"] {
		return fmt.Errorf("the %s already in Drive is damaged; delete it in Drive and the waiting snapshot replaces it", e.Name)
	}
	return nil
}

func (s *Service) uploadStream(ctx context.Context, store Store, folder []string, p pending, size int64, props map[string]string) error {
	f, err := os.Open(p.path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = store.UploadStream(ctx, folder, p.name, backupMIME, f, size, props)
	return err
}

// verify confirms Drive shows the uploaded name with the expected size and sha.
func verify(ctx context.Context, store Store, folderID, name string, size int64, sha string) error {
	e, err := findByName(ctx, store, folderID, name)
	if err != nil {
		return err
	}
	if e == nil {
		return fmt.Errorf("Drive upload of %s is not visible after upload", name)
	}
	if e.Size != size || e.AppProperties["sha256"] != sha {
		return fmt.Errorf("Drive upload of %s failed verification (size or sha mismatch)", name)
	}
	return nil
}

// retention keeps the newest copies in the selected folder.
func (s *Service) retention(ctx context.Context, store Store, schedule backupcadence.Drive) error {
	keep := MonthlyKeep
	if schedule == backupcadence.DriveWeekly {
		keep = WeeklyKeep
	}
	id, err := store.EnsureFolder(ctx, []string{"Backups", string(schedule)})
	if err != nil {
		return err
	}
	entries, err := store.List(ctx, id)
	if err != nil {
		return err
	}
	var copies []files.Entry
	for _, e := range entries {
		if !e.IsFolder() && IsQueuedSnapshot(e.Name, schedule) {
			copies = append(copies, e)
		}
	}
	sort.Slice(copies, func(i, j int) bool { return copies[i].Name < copies[j].Name })
	for len(copies) > keep {
		if err := store.DeleteByID(ctx, copies[0].ID); err != nil {
			return err
		}
		copies = copies[1:]
	}
	return nil
}
