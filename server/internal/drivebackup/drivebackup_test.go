package drivebackup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/files"
	"officerdashboard/internal/files/drivefake"
)

type staticTokens struct{}

func (staticTokens) Token(context.Context) (string, time.Time, error) {
	return "synthetic-test-token", time.Now().Add(time.Hour), nil
}

func noSleep(context.Context, time.Duration) error { return nil }

func testDrive(fake *drivefake.Fake) *files.Drive {
	return files.NewDriveWithTokens(staticTokens{}, fake.RootID, fake).WithClock(nil, noSleep)
}

// staticDrive resolves the same store on every pass, as (*api.Server).Drive does while the
// connection is unchanged.
func staticDrive(store Store) func(context.Context) (Store, error) {
	return func(context.Context) (Store, error) { return store, nil }
}

// writeOutbox publishes a fake sidecar pair (ciphertext + manifest) into dir.
func writeOutbox(t *testing.T, dir, name string, body []byte, created time.Time) {
	t.Helper()
	if err := os.MkdirAll(dir, 0750); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	sha := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(dir, name), body, 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, name), created, created); err != nil {
		t.Fatal(err)
	}
	kind := "daily"
	switch {
	case monthNameRE.MatchString(name):
		kind = "monthly"
	case weekNameRE.MatchString(name):
		kind = "weekly"
	}
	m := Manifest{SHA256: sha, Size: int64(len(body)), Created: created.UTC().Format(time.RFC3339), Kind: kind}
	raw, _ := json.Marshal(m)
	manifest := strings.TrimSuffix(name, ".db.gz.age") + ".json"
	if err := os.WriteFile(filepath.Join(dir, manifest), raw, 0640); err != nil {
		t.Fatal(err)
	}
}

func outboxFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestUploadPublishesOnlyWeeklyWhenSelected(t *testing.T) {
	outbox := t.TempDir()
	now := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	body := []byte("weekly ciphertext")
	name := "dashboard-2026-W47.db.gz.age"
	writeOutbox(t, outbox, name, body, now.Add(-24*time.Hour))
	writeOutbox(t, outbox, "dashboard-2026-11.db.gz.age", []byte("monthly ciphertext"), now.Add(-24*time.Hour))
	fake := drivefake.New()
	svc := &Service{Drive: staticDrive(testDrive(fake)), Outbox: outbox, Now: func() time.Time { return now },
		Schedule: func(context.Context) (backupcadence.Drive, error) { return backupcadence.DriveWeekly, nil }}
	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	weekly := fake.Path("Backups", "weekly", name)
	if weekly == nil || string(weekly.Body) != string(body) || weekly.AppProperties["kind"] != "weekly" ||
		weekly.AppProperties["sha256"] != hex.EncodeToString(sum[:]) {
		t.Fatal("weekly copy with its metadata is missing")
	}
	if fake.Path("Backups", "monthly") != nil {
		t.Fatal("weekly mode uploaded a monthly copy")
	}
	if left := outboxFiles(t, outbox); len(left) != 2 || left[0] != "dashboard-2026-11.db.gz.age" {
		t.Fatalf("the unused monthly pair should wait: %v", left)
	}
}

func TestExistingMonthlyCopyIsPreserved(t *testing.T) {
	outbox := t.TempDir()
	now := time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)
	fake := drivefake.New()
	svc := &Service{Drive: staticDrive(testDrive(fake)), Outbox: outbox, Now: func() time.Time { return now }}
	name := "dashboard-2026-11.db.gz.age"
	for _, body := range []string{"first ciphertext", "first ciphertext", "replacement attempt"} {
		writeOutbox(t, outbox, name, []byte(body), now.Add(-24*time.Hour))
		if err := svc.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	monthly := fake.Path("Backups", "monthly", name)
	if monthly == nil || string(monthly.Body) != "first ciphertext" {
		t.Fatal("the first monthly copy was lost")
	}
	if n := fake.Count(http.MethodPost, "/upload/"); n != 1 {
		t.Fatalf("expected one upload, got %d", n)
	}
	if left := outboxFiles(t, outbox); len(left) != 0 {
		t.Fatalf("outbox not cleaned after skip: %v", left)
	}
}

func TestDefaultUploadsOnlyDueMonthlyCopies(t *testing.T) {
	outbox := t.TempDir()
	now := time.Date(2026, 11, 2, 3, 0, 0, 0, time.UTC)
	selected := backupcadence.DriveMonthly
	// A daily file left by the previous release should neither upload nor alert.
	writeOutbox(t, outbox, "dashboard-2026-10-31.db.gz.age", []byte("legacy"), now.Add(-72*time.Hour))

	fake := drivefake.New()
	resolved := 0
	ctx := context.Background()
	svc := &Service{
		Drive: func(context.Context) (Store, error) {
			resolved++
			return testDrive(fake), nil
		},
		Outbox: outbox, Now: func() time.Time { return now },
		Schedule: func(context.Context) (backupcadence.Drive, error) { return selected, nil },
		Alert:    func(_ context.Context, key, message string) { t.Errorf("unexpected alert %s: %s", key, message) },
	}
	if err := svc.RunOnce(ctx); err != nil || resolved != 0 {
		t.Fatalf("default monthly pass with nothing due = %v, Drive resolved %d times", err, resolved)
	}
	writeOutbox(t, outbox, "dashboard-2026-11.db.gz.age", []byte("current month"), now.Add(-24*time.Hour))
	selected = backupcadence.DriveOff
	if err := svc.RunOnce(ctx); err != nil || resolved != 0 {
		t.Fatalf("disabled pass = %v, Drive resolved %d times", err, resolved)
	}
	selected = backupcadence.DriveMonthly
	if err := svc.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if fake.Path("Backups", "daily") != nil || fake.Path("Backups", "monthly", "dashboard-2026-11.db.gz.age") == nil {
		t.Fatal("default upload must create only the monthly copy")
	}
	if err := svc.RunOnce(ctx); err != nil || resolved != 1 {
		t.Fatalf("pass after monthly upload = %v, Drive resolved %d times", err, resolved)
	}
}

func TestRetentionKeepsNewest(t *testing.T) {
	for _, schedule := range []backupcadence.Drive{backupcadence.DriveMonthly, backupcadence.DriveWeekly} {
		t.Run(string(schedule), func(t *testing.T) {
			outbox := t.TempDir()
			now := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
			fake := drivefake.New()
			backups := fake.Add(drivefake.File{Name: "Backups", MimeType: drivefake.FolderMIME})
			folder := fake.Add(drivefake.File{Name: string(schedule), MimeType: drivefake.FolderMIME, Parent: backups})
			legacy := fake.Add(drivefake.File{Name: "daily", MimeType: drivefake.FolderMIME, Parent: backups})
			fake.Add(drivefake.File{Name: "dashboard-2025-01-01.db.gz.age", Parent: legacy, Body: []byte("legacy")})
			keep := MonthlyKeep
			previous := func(n int) time.Time { return now.AddDate(0, -n, 0) }
			if schedule == backupcadence.DriveWeekly {
				keep = WeeklyKeep
				previous = func(n int) time.Time { return now.AddDate(0, 0, -7*n) }
			}
			name := func(n int) string { return "dashboard-" + schedule.Period(previous(n)) + ".db.gz.age" }
			for n := 1; n <= keep; n++ {
				fake.Add(drivefake.File{Name: name(n), Parent: folder, Body: []byte("old")})
			}
			writeOutbox(t, outbox, name(0), []byte("new"), now)
			svc := &Service{Drive: staticDrive(testDrive(fake)), Outbox: outbox, Now: func() time.Time { return now },
				Schedule: func(context.Context) (backupcadence.Drive, error) { return schedule, nil }}
			if err := svc.RunOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			if n := len(fake.Children(folder)); n != keep {
				t.Fatalf("kept %d backups, want %d", n, keep)
			}
			if fake.Path("Backups", string(schedule), name(keep)) != nil || fake.Path("Backups", string(schedule), name(0)) == nil {
				t.Fatal("retention should remove the oldest backup and keep the newest")
			}
			if len(fake.Children(legacy)) != 1 {
				t.Fatal("retention modified legacy daily backups")
			}
		})
	}
}

func TestQuotaErrorKeepsOutboxAndAlerts(t *testing.T) {
	dir := t.TempDir()
	outbox := filepath.Join(dir, "drive-outbox")
	now := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	writeOutbox(t, outbox, "dashboard-2026-11.db.gz.age", []byte("ciphertext"), now.Add(-24*time.Hour))
	fake := drivefake.New()
	fake.Fail = func(req *http.Request) *http.Response {
		if req.Method == http.MethodPost && strings.HasPrefix(req.URL.Path, "/upload/") {
			return drivefake.Error(http.StatusForbidden, "storageQuotaExceeded")
		}
		return nil
	}
	var alerts []string
	svc := &Service{
		Drive: staticDrive(testDrive(fake)), Outbox: outbox, Now: func() time.Time { return now },
		Alert: func(_ context.Context, _, message string) { alerts = append(alerts, message) },
	}
	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatalf("a failing upload must not fail the pass: %v", err)
	}
	if left := outboxFiles(t, outbox); len(left) != 2 {
		t.Fatalf("outbox not kept for retry: %v", left)
	}
	if len(alerts) != 1 || !strings.Contains(alerts[0], "upload failed") {
		t.Fatalf("alerts: %v", alerts)
	}
	// The production alerter (notify.Alerter) rate-limits per key; the service itself alerts
	// on every failing pass.
	_ = svc.RunOnce(context.Background())
	if len(alerts) != 2 {
		t.Fatalf("second failing pass did not alert again: %v", alerts)
	}
}

// TestFailingFileDoesNotBlockNewer: a permanently failing file alerts and is set aside,
// while the newer snapshot behind it still uploads.
func TestFailingFileDoesNotBlockNewer(t *testing.T) {
	dir := t.TempDir()
	outbox := filepath.Join(dir, "drive-outbox")
	now := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	// The older pair's manifest lies about the sha: a permanent failure.
	writeOutbox(t, outbox, "dashboard-2026-10.db.gz.age", []byte("older ciphertext"), now.Add(-60*time.Hour))
	manifestPath := filepath.Join(outbox, "dashboard-2026-10.json")
	raw, _ := os.ReadFile(manifestPath)
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m.SHA256 = strings.Repeat("0", 64)
	bad, _ := json.Marshal(m)
	if err := os.WriteFile(manifestPath, bad, 0640); err != nil {
		t.Fatal(err)
	}
	// The newer pair is fine.
	writeOutbox(t, outbox, "dashboard-2026-11.db.gz.age", []byte("newer ciphertext"), now.Add(-24*time.Hour))
	fake := drivefake.New()
	var alerts []string
	svc := &Service{
		Drive: staticDrive(testDrive(fake)), Outbox: outbox, Now: func() time.Time { return now },
		Alert: func(_ context.Context, _, message string) { alerts = append(alerts, message) },
	}
	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatalf("one bad file failed the pass: %v", err)
	}
	if monthly := fake.Path("Backups", "monthly", "dashboard-2026-11.db.gz.age"); monthly == nil {
		t.Fatal("newer snapshot was blocked by the older failure")
	}
	if monthly := fake.Path("Backups", "monthly", "dashboard-2026-10.db.gz.age"); monthly != nil {
		t.Fatal("corrupt file was uploaded")
	}
	if len(alerts) != 1 || !strings.Contains(alerts[0], "dashboard-2026-10") {
		t.Fatalf("alerts: %v", alerts)
	}
	// The rejected pair is older than the uploaded one, so it goes with it.
	if left := outboxFiles(t, outbox); len(left) != 0 {
		t.Fatalf("left in the outbox: %v", left)
	}
	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 {
		t.Fatalf("rejected file alerted again: %v", alerts)
	}
}

func TestRunOnceStuckAlertsAfterUpload(t *testing.T) {
	for _, tc := range []struct {
		name      string
		age       time.Duration
		failure   string
		wantStuck int
		wantAlert string
		wantLeft  int
	}{
		{name: "old uploaded", age: 60 * time.Hour},
		{name: "old disconnected resolver", age: 60 * time.Hour, failure: "disconnected", wantStuck: 1, wantLeft: 2},
		{name: "old missing resolver", age: 60 * time.Hour, failure: "no resolver", wantStuck: 1, wantLeft: 2},
		{name: "old missing store", age: 60 * time.Hour, failure: "no store", wantStuck: 1, wantLeft: 2},
		{name: "old upload failed", age: 60 * time.Hour, failure: "upload", wantStuck: 1, wantAlert: "drive-backup-upload", wantLeft: 2},
		{name: "old retention failed", age: 60 * time.Hour, failure: "retention", wantAlert: "drive-backup-retention", wantLeft: 2},
		{name: "fresh upload failed", age: 24 * time.Hour, failure: "upload", wantAlert: "drive-backup-upload", wantLeft: 2},
		{name: "threshold upload failed", age: stuckAfter, failure: "upload", wantAlert: "drive-backup-upload", wantLeft: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outbox := t.TempDir()
			now := time.Date(2026, 12, 7, 3, 38, 0, 0, time.UTC)
			name := "dashboard-2026-12.db.gz.age"
			writeOutbox(t, outbox, name, []byte("ciphertext"), now.Add(-tc.age))
			fake := drivefake.New()
			if tc.failure == "retention" {
				backups := fake.Add(drivefake.File{Name: "Backups", MimeType: drivefake.FolderMIME})
				folder := fake.Add(drivefake.File{Name: "monthly", MimeType: drivefake.FolderMIME, Parent: backups})
				for n := 1; n <= MonthlyKeep; n++ {
					fake.Add(drivefake.File{Name: "dashboard-" + now.AddDate(0, -n, 0).Format("2006-01") + ".db.gz.age", Parent: folder, Body: []byte("old")})
				}
			}
			fake.Fail = func(req *http.Request) *http.Response {
				if tc.failure == "upload" && req.Method == http.MethodPost && strings.HasPrefix(req.URL.Path, "/upload/") ||
					tc.failure == "retention" && req.Method == http.MethodPatch {
					return drivefake.Error(http.StatusForbidden, "storageQuotaExceeded")
				}
				return nil
			}
			alerts := map[string]int{}
			svc := &Service{Drive: staticDrive(testDrive(fake)), Outbox: outbox, Now: func() time.Time { return now },
				Alert: func(_ context.Context, key, _ string) {
					if key == "drive-backup-stuck" && tc.failure == "upload" && fake.Count(http.MethodPost, "/upload/") == 0 {
						t.Error("stuck alert fired before the upload attempt")
					}
					alerts[key]++
				}}
			switch tc.failure {
			case "disconnected":
				svc.Drive = func(context.Context) (Store, error) { return nil, files.ErrNotConnected }
			case "no resolver":
				svc.Drive = nil
			case "no store":
				svc.Drive = staticDrive(nil)
			}
			err := svc.RunOnce(context.Background())
			if (err != nil) != (tc.failure == "retention") {
				t.Fatalf("RunOnce error = %v", err)
			}
			if alerts["drive-backup-stuck"] != tc.wantStuck {
				t.Errorf("stuck alerts = %d, want %d", alerts["drive-backup-stuck"], tc.wantStuck)
			}
			delete(alerts, "drive-backup-stuck")
			if tc.wantAlert != "" {
				if alerts[tc.wantAlert] != 1 {
					t.Errorf("%s alerts = %d, want 1", tc.wantAlert, alerts[tc.wantAlert])
				}
				delete(alerts, tc.wantAlert)
			}
			if len(alerts) != 0 {
				t.Errorf("unexpected alerts: %v", alerts)
			}
			if left := outboxFiles(t, outbox); len(left) != tc.wantLeft {
				t.Errorf("outbox files = %v, want %d files", left, tc.wantLeft)
			}
			if tc.failure == "" || tc.failure == "retention" {
				if fake.Path("Backups", "monthly", name) == nil {
					t.Fatal("snapshot did not reach Drive")
				}
			}
		})
	}
}

func TestStuckOutboxAlerts(t *testing.T) {
	dir := t.TempDir()
	outbox := filepath.Join(dir, "drive-outbox")
	now := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
	// An actual pending monthly snapshot older than the stuck threshold should alert.
	writeOutbox(t, outbox, "dashboard-2026-11.db.gz.age", []byte("ciphertext"), now.Add(-60*time.Hour))
	var alerts []string
	svc := &Service{
		Outbox: outbox, Now: func() time.Time { return now },
		Alert: func(_ context.Context, _, message string) { alerts = append(alerts, message) },
	}
	// The alert also fires when Drive is disconnected.
	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 || !strings.Contains(alerts[0], "stuck") {
		t.Fatalf("alerts: %v", alerts)
	}
}

func TestFreshOutboxDoesNotAlert(t *testing.T) {
	dir := t.TempDir()
	outbox := filepath.Join(dir, "drive-outbox")
	now := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	writeOutbox(t, outbox, "dashboard-2026-11.db.gz.age", []byte("ciphertext"), now.Add(-24*time.Hour))
	var alerts []string
	svc := &Service{
		Outbox: outbox, Now: func() time.Time { return now },
		Alert: func(_ context.Context, _, message string) { alerts = append(alerts, message) },
	}
	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 0 {
		t.Fatalf("fresh outbox alerted: %v", alerts)
	}
}

func TestMidPublishAndManifestMismatch(t *testing.T) {
	dir := t.TempDir()
	outbox := filepath.Join(dir, "drive-outbox")
	now := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	// A ciphertext without its manifest yet is mid-publish and must be left alone.
	writeOutbox(t, outbox, "dashboard-2026-10.db.gz.age", []byte("partial"), now.Add(-48*time.Hour))
	if err := os.Remove(filepath.Join(outbox, "dashboard-2026-10.json")); err != nil {
		t.Fatal(err)
	}
	// A manifest that does not match its file fails and keeps the pair for inspection.
	writeOutbox(t, outbox, "dashboard-2026-11.db.gz.age", []byte("real ciphertext"), now.Add(-24*time.Hour))
	manifestPath := filepath.Join(outbox, "dashboard-2026-11.json")
	raw, _ := os.ReadFile(manifestPath)
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m.SHA256 = strings.Repeat("0", 64)
	bad, _ := json.Marshal(m)
	if err := os.WriteFile(manifestPath, bad, 0640); err != nil {
		t.Fatal(err)
	}
	var alerts []string
	fake := drivefake.New()
	svc := &Service{
		Drive: staticDrive(testDrive(fake)), Outbox: outbox, Now: func() time.Time { return now },
		Alert: func(_ context.Context, _, message string) { alerts = append(alerts, message) },
	}
	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatalf("manifest mismatch failed the pass: %v", err)
	}
	if n := fake.Count(http.MethodPost, "/upload/"); n != 0 {
		t.Fatalf("corrupt file uploaded (%d uploads)", n)
	}
	// The mid-publish file waits; the mismatched pair is set aside as .rejected.
	if _, err := os.Stat(filepath.Join(outbox, "dashboard-2026-10.db.gz.age")); err != nil {
		t.Fatal("mid-publish file was touched")
	}
	for _, name := range []string{"dashboard-2026-11.db.gz.age.rejected", "dashboard-2026-11.json.rejected"} {
		if _, err := os.Stat(filepath.Join(outbox, name)); err != nil {
			t.Fatalf("mismatched pair not set aside: %v", err)
		}
	}
	if len(alerts) == 0 {
		t.Fatal("mismatch did not alert")
	}
}

// stubStore implements Store in memory for retention unit tests.
type stubStore struct {
	listErr error
	entries []files.Entry
	deleted []string
}

func (s *stubStore) EnsureFolder(context.Context, []string) (string, error) { return "folder", nil }
func (s *stubStore) FindFolder(context.Context, []string) (string, error)   { return "folder", nil }
func (s *stubStore) List(context.Context, string) ([]files.Entry, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.entries, nil
}
func (s *stubStore) UploadStream(context.Context, []string, string, string, io.Reader, int64, map[string]string) (files.Entry, error) {
	return files.Entry{}, errors.New("not implemented")
}
func (s *stubStore) Download(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("not implemented")
}
func (s *stubStore) DeleteByID(_ context.Context, id string) error {
	s.deleted = append(s.deleted, id)
	return nil
}

func TestRetentionListError(t *testing.T) {
	st := &stubStore{listErr: errors.New("drive unreachable")}
	svc := &Service{}
	if err := svc.retention(context.Background(), st, backupcadence.DriveWeekly); err == nil {
		t.Fatal("List error not surfaced")
	}
	if len(st.deleted) != 0 {
		t.Fatalf("retention deleted on a List error: %v", st.deleted)
	}
}

func TestRetentionIgnoresForeignFiles(t *testing.T) {
	// dashboard-notes.txt is not a backup copy: it must not count toward the cap, and a
	// real copy must not be trashed early because of it.
	entries := []files.Entry{{ID: "notes", Name: "dashboard-notes.txt"}}
	for day := 1; day <= WeeklyKeep+1; day++ {
		entries = append(entries, files.Entry{ID: fmt.Sprintf("f%02d", day), Name: fmt.Sprintf("dashboard-2026-W%02d.db.gz.age", day)})
	}
	st := &stubStore{entries: entries}
	svc := &Service{}
	if err := svc.retention(context.Background(), st, backupcadence.DriveWeekly); err != nil {
		t.Fatal(err)
	}
	if len(st.deleted) != 1 || st.deleted[0] != "f01" {
		t.Fatalf("retention deleted %v, want just the oldest copy f01", st.deleted)
	}
}

// listedSize lists every file with the same size, whatever Drive holds.
type listedSize struct {
	Store
	size int64
}

func (l listedSize) List(ctx context.Context, id string) ([]files.Entry, error) {
	entries, err := l.Store.List(ctx, id)
	for i := range entries {
		entries[i].Size = l.size
	}
	return entries, err
}

// The queued pair is dropped only when the copy Drive already holds for the period can be
// restored; a broken one is never touched and the pair waits until it is gone.
func TestQueuedPairIsKeptUnlessTheEarlierCopyIsWhole(t *testing.T) {
	const earlier, queued = "first ciphertext", "queued ciphertext, longer"
	sha := func(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }
	for _, tc := range []struct {
		name, body string
		props      map[string]string
		whole      bool
	}{
		{"whole", earlier, map[string]string{"sha256": sha(earlier), "size": "16"}, true},
		{"whole, no stored size", earlier, map[string]string{"sha256": sha(earlier)}, true},
		{"same size, other bytes", "FIRST ciphertext", map[string]string{"sha256": sha(earlier), "size": "16"}, false},
		{"truncated", earlier[:5], map[string]string{"sha256": sha(earlier), "size": "16"}, false},
		{"the queued snapshot", queued, map[string]string{"sha256": sha(queued), "size": "25"}, true},
		{"the queued snapshot's sha256 and size, other bytes", strings.ToUpper(queued), map[string]string{"sha256": sha(queued), "size": "25"}, false},
		{"truncated copy of the queued snapshot", queued[:5], map[string]string{"sha256": sha(queued), "size": "25"}, false},
		{"no sha256", earlier, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outbox := t.TempDir()
			now := time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)
			name := "dashboard-2026-11.db.gz.age"
			fake := drivefake.New()
			backups := fake.Add(drivefake.File{Name: "Backups", MimeType: drivefake.FolderMIME})
			folder := fake.Add(drivefake.File{Name: "monthly", MimeType: drivefake.FolderMIME, Parent: backups})
			id := fake.Add(drivefake.File{Name: name, Parent: folder, Body: []byte(tc.body), AppProperties: tc.props})
			writeOutbox(t, outbox, name, []byte(queued), now.Add(-time.Hour))
			var alerts []string
			svc := &Service{Drive: staticDrive(testDrive(fake)), Outbox: outbox, Now: func() time.Time { return now },
				Alert: func(_ context.Context, _, message string) { alerts = append(alerts, message) }}
			if err := svc.RunOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			if f := fake.Get(id); f.Trashed || string(f.Body) != tc.body || fake.Count(http.MethodPost, "/upload/") != 0 {
				t.Fatal("the copy in Drive was changed")
			}
			left := strings.Join(outboxFiles(t, outbox), " ")
			if tc.whole {
				if left != "" || len(alerts) != 0 {
					t.Fatalf("outbox %q, alerts %v", left, alerts)
				}
				return
			}
			if left != name+" dashboard-2026-11.json" || len(alerts) != 1 || !strings.Contains(alerts[0], name) {
				t.Fatalf("outbox %q, alerts %v", left, alerts)
			}
			// An officer deletes the broken copy: the next pass uploads the kept pair.
			if err := testDrive(fake).DeleteByID(context.Background(), id); err != nil {
				t.Fatal(err)
			}
			if err := svc.RunOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			if f := fake.Path("Backups", "monthly", name); f == nil || string(f.Body) != queued || len(outboxFiles(t, outbox)) != 0 {
				t.Fatal("the kept pair was not uploaded")
			}
		})
	}
}

func TestQueuedPairIsKeptWhenDriveListsAnotherSize(t *testing.T) {
	outbox := t.TempDir()
	now := time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)
	body := []byte("ciphertext")
	sum := sha256.Sum256(body)
	fake := drivefake.New()
	backups := fake.Add(drivefake.File{Name: "Backups", MimeType: drivefake.FolderMIME})
	folder := fake.Add(drivefake.File{Name: "monthly", MimeType: drivefake.FolderMIME, Parent: backups})
	fake.Add(drivefake.File{Name: "dashboard-2026-11.db.gz.age", Parent: folder, Body: body, AppProperties: map[string]string{"sha256": hex.EncodeToString(sum[:])}})
	writeOutbox(t, outbox, "dashboard-2026-11.db.gz.age", []byte("queued"), now)
	svc := &Service{Drive: staticDrive(listedSize{testDrive(fake), 99}), Outbox: outbox, Now: func() time.Time { return now }}
	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if left := strings.Join(outboxFiles(t, outbox), " "); left != "dashboard-2026-11.db.gz.age dashboard-2026-11.json" {
		t.Fatalf("outbox %q: restore refuses this copy, so the queued pair must stay", left)
	}
}

func TestUnreadableManifestDoesNotBlockOtherUploads(t *testing.T) {
	outbox := t.TempDir()
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	for _, month := range []string{"09", "10", "11"} {
		writeOutbox(t, outbox, "dashboard-2026-"+month+".db.gz.age", []byte("ciphertext "+month), now.Add(-time.Hour))
	}
	// October's manifest is not JSON. September's cannot be read for now (a directory stands in
	// for a failing read), which says nothing about the pair.
	if err := os.WriteFile(filepath.Join(outbox, "dashboard-2026-10.json"), []byte(`{"sha256":`), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(outbox, "dashboard-2026-09.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(outbox, "dashboard-2026-09.json"), 0750); err != nil {
		t.Fatal(err)
	}
	fake := drivefake.New()
	var alerts []string
	svc := &Service{Drive: staticDrive(testDrive(fake)), Outbox: outbox, Now: func() time.Time { return now },
		Alert: func(_ context.Context, _, message string) { alerts = append(alerts, message) }}
	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatalf("one unreadable manifest failed the pass: %v", err)
	}
	if fake.Path("Backups", "monthly", "dashboard-2026-11.db.gz.age") == nil {
		t.Fatal("the readable snapshot was not uploaded")
	}
	want := "dashboard-2026-09.db.gz.age dashboard-2026-09.json dashboard-2026-10.db.gz.age.rejected dashboard-2026-10.json.rejected"
	if left := strings.Join(outboxFiles(t, outbox), " "); left != want {
		t.Fatalf("outbox %s\nwant   %s", left, want)
	}
	if all := strings.Join(alerts, "\n"); len(alerts) != 2 || !strings.Contains(all, "2026-09") || !strings.Contains(all, "2026-10") {
		t.Fatalf("alerts: %v", alerts)
	}
}

func TestRejectedPairsStayUntilANewerUpload(t *testing.T) {
	outbox := t.TempDir()
	day := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	schedule := backupcadence.DriveMonthly
	svc := &Service{Drive: staticDrive(testDrive(drivefake.New())), Outbox: outbox, Now: func() time.Time { return day },
		Schedule: func(context.Context) (backupcadence.Drive, error) { return schedule, nil }}
	reject := func(period string, published time.Time) {
		writeOutbox(t, outbox, "dashboard-"+period+".db.gz.age", []byte("good bytes"), published)
		if err := os.WriteFile(filepath.Join(outbox, "dashboard-"+period+".json"), []byte("damaged"), 0640); err != nil {
			t.Fatal(err)
		}
	}
	pass := func(when string, kept ...string) {
		t.Helper()
		if err := svc.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, period := range kept {
			want = append(want, "dashboard-"+period+".db.gz.age.rejected", "dashboard-"+period+".json.rejected")
		}
		if left := outboxFiles(t, outbox); !slices.Equal(left, want) {
			t.Fatalf("%s: outbox %v, want %v", when, left, want)
		}
	}
	reject("2026-10", day.AddDate(0, -2, 0))
	reject("2026-12", day)
	pass("two rejected in one pass", "2026-10", "2026-12")
	schedule = backupcadence.DriveWeekly
	reject("2026-W48", day.AddDate(0, 0, -5))
	pass("nothing uploaded yet", "2026-10", "2026-12", "2026-W48")
	schedule = backupcadence.DriveMonthly
	writeOutbox(t, outbox, "dashboard-2026-11.db.gz.age", []byte("november"), day.AddDate(0, -1, 0))
	pass("an older waiting pair uploaded", "2026-12", "2026-W48")
	writeOutbox(t, outbox, "dashboard-2026-12.db.gz.age", []byte("replacement"), day.AddDate(0, 0, 1))
	pass("the replacement uploaded")
	schedule = backupcadence.DriveWeekly
	reject("2026-W50", day.AddDate(0, 0, 7))
	pass("a newer one rejected", "2026-W50")
	schedule = backupcadence.DriveMonthly
	writeOutbox(t, outbox, "dashboard-2026-12.db.gz.age", []byte("second in december"), day.AddDate(0, 0, 9))
	pass("Drive kept its older copy of the month", "2026-W50")
}

func TestFailedSetAsideChangesNothing(t *testing.T) {
	outbox := t.TempDir()
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	svc := &Service{Drive: staticDrive(testDrive(drivefake.New())), Outbox: outbox, Now: func() time.Time { return now }}
	pass := func(want string) {
		t.Helper()
		if err := svc.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		if left := strings.Join(outboxFiles(t, outbox), " "); left != want {
			t.Fatalf("outbox %s\nwant   %s", left, want)
		}
	}
	writeOutbox(t, outbox, "dashboard-2026-12.db.gz.age", []byte("ciphertext"), now)
	if err := os.WriteFile(filepath.Join(outbox, "dashboard-2026-12.db.gz.age"), []byte("damaged"), 0640); err != nil {
		t.Fatal(err)
	}
	inTheWay := filepath.Join(outbox, "dashboard-2026-12.db.gz.age.rejected")
	if err := os.Mkdir(inTheWay, 0750); err != nil {
		t.Fatal(err)
	}
	pass("dashboard-2026-12.db.gz.age dashboard-2026-12.db.gz.age.rejected dashboard-2026-12.json")
	if err := os.Remove(inTheWay); err != nil {
		t.Fatal(err)
	}
	pass("dashboard-2026-12.db.gz.age.rejected dashboard-2026-12.json.rejected")
}
