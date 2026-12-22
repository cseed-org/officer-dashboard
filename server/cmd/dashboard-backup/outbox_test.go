//go:build linux

package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"officerdashboard/internal/drivebackup"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/backupstatus"
	"officerdashboard/internal/setup/sinkbundle"
)

func TestDriveOutboxPublishManifestAndCap(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DB_PATH", filepath.Join(dir, "dashboard.db"))
	source := filepath.Join(dir, "snapshot.age")
	if err := os.WriteFile(source, []byte("ciphertext-bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	var alertsMu sync.Mutex
	var alerts []string
	discord := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Content string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		alertsMu.Lock()
		alerts = append(alerts, body.Content)
		alertsMu.Unlock()
	}))
	defer discord.Close()
	t.Setenv("DISCORD_WEBHOOK_URL", discord.URL)

	days := []string{"2026-W47", "2026-W48", "2026-W49", "2026-W50"}
	for _, day := range days {
		now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
		if err := publishDriveOutbox(source, day, now, backupcadence.DriveWeekly); err != nil {
			t.Fatal(err)
		}
	}
	outbox := drivebackup.OutboxDir(dbPath())
	matches, err := filepath.Glob(filepath.Join(outbox, "dashboard-*.db.gz.age"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 3 {
		t.Fatalf("outbox cap kept %d files, want 3", len(matches))
	}
	if filepath.Base(matches[0]) != "dashboard-2026-W48.db.gz.age" {
		t.Fatalf("oldest file not evicted first: %s", filepath.Base(matches[0]))
	}
	if _, err := os.Stat(filepath.Join(outbox, "dashboard-2026-W47.json")); !os.IsNotExist(err) {
		t.Fatal("evicted file's manifest was kept")
	}
	raw, err := os.ReadFile(filepath.Join(outbox, "dashboard-2026-W50.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m drivebackup.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	sha, size, err := drivebackup.Digest(source)
	if err != nil {
		t.Fatal(err)
	}
	if m.SHA256 != sha || m.Size != size || m.Kind != "weekly" || m.Created == "" {
		t.Fatalf("manifest mismatch: %+v (want sha %s size %d)", m, sha, size)
	}
	info, err := os.Stat(filepath.Join(outbox, "dashboard-2026-W50.db.gz.age"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0640 {
		t.Fatalf("published mode %v, want 0640", info.Mode().Perm())
	}
	body, err := os.ReadFile(filepath.Join(outbox, "dashboard-2026-W50.db.gz.age"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "ciphertext-bytes" {
		t.Fatal("published content mismatch")
	}
	leftovers, err := filepath.Glob(filepath.Join(outbox, ".publish-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("publish left temp files: %v", leftovers)
	}
	alertsMu.Lock()
	defer alertsMu.Unlock()
	found := false
	for _, a := range alerts {
		if strings.Contains(a, "dropped un-uploaded snapshot dashboard-2026-W47.db.gz.age") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no eviction notice sent: %v", alerts)
	}
}

func TestDriveOutboxPublishesOnlyWhenDue(t *testing.T) {
	for _, schedule := range []backupcadence.Drive{backupcadence.DriveWeekly, backupcadence.DriveMonthly, backupcadence.DriveOff} {
		t.Run(string(schedule), func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("DB_PATH", filepath.Join(dir, "dashboard.db"))
			source := filepath.Join(dir, "snapshot.age")
			if err := os.WriteFile(source, []byte("ciphertext"), 0600); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
			publish := driveOutboxPublisher(schedule, now)
			if schedule == backupcadence.DriveOff {
				if publish != nil {
					t.Fatal("off must not publish")
				}
				return
			}
			if publish == nil {
				t.Fatal("first snapshot is due")
			}
			if err := publish(source); err != nil {
				t.Fatal(err)
			}
			if driveOutboxPublisher(schedule, now.Add(time.Hour)) != nil {
				t.Fatal("already published this period")
			}
			if driveOutboxPublisher(schedule, now.AddDate(0, 0, 1)) != nil {
				t.Fatal("the next day is in the same week and month")
			}
			if got := driveOutboxPublisher(schedule, now.AddDate(0, 0, 7)); (got != nil) != (schedule == backupcadence.DriveWeekly) {
				t.Fatal("unexpected publish decision for the next week")
			}
			if driveOutboxPublisher(schedule, now.AddDate(0, 1, 0)) == nil {
				t.Fatal("first snapshot of the next month is due")
			}
		})
	}
}

func TestEvictInactiveDriveOutboxAllowsPublishingAgain(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DB_PATH", filepath.Join(dir, "dashboard.db"))
	source := filepath.Join(dir, "ciphertext.age")
	if err := os.WriteFile(source, []byte("ciphertext"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	monthly, weekly := backupcadence.DriveMonthly, backupcadence.DriveWeekly
	for _, schedule := range []backupcadence.Drive{monthly, weekly} {
		if err := driveOutboxPublisher(schedule, now)(source); err != nil {
			t.Fatal(err)
		}
	}
	legacy := filepath.Join(drivebackup.OutboxDir(dbPath()), "dashboard-2026-12-01.db.gz.age")
	if err := os.WriteFile(legacy, []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := locked(func() error { return evictInactiveDriveOutbox(weekly) }); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{".db.gz.age", ".json"} {
		for _, schedule := range []backupcadence.Drive{monthly, weekly} {
			_, err := os.Stat(filepath.Join(drivebackup.OutboxDir(dbPath()), "dashboard-"+schedule.Period(now)+suffix))
			if (schedule == monthly && !os.IsNotExist(err)) || (schedule == weekly && err != nil) {
				t.Fatalf("%s pair after changing to weekly: %v", schedule, err)
			}
		}
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatal(err)
	}
	if driveOutboxPublisher(monthly, now) == nil || driveOutboxPublisher(weekly, now) != nil {
		t.Fatal("eviction must reset only the obsolete pair's period marker")
	}
}

// fakeSink is the D1 backup Worker's API, in memory: reservations, chunks, commit,
// verification download, list and daily promotion.
type fakeSink struct {
	mu        sync.Mutex
	snapshots []snapshot
	chunks    map[string][][]byte
	kinds     map[string]string
	promoted  []string
	now       func() time.Time
}

func newFakeSink() *fakeSink {
	return &fakeSink{chunks: map[string][][]byte{}, kinds: map[string]string{}, now: time.Now}
}

func (f *fakeSink) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/version":
			fmt.Fprintf(w, `{"revision":%d}`, sinkbundle.Revision)
		case r.Method == http.MethodPost && r.URL.Path == "/prune":
			fmt.Fprint(w, "{}")
		case r.Method == http.MethodGet && r.URL.Path == "/usage":
			fmt.Fprint(w, `{"bytes":0,"writes":0,"uploads":0,"byte_limit":350000000,"write_limit":40000}`)
		case r.Method == http.MethodGet && r.URL.Path == "/snapshots":
			out := make([]snapshot, len(f.snapshots))
			for i, m := range f.snapshots {
				m.Kind = f.kinds[m.ID]
				out[i] = m
			}
			json.NewEncoder(w).Encode(out)
		case r.Method == http.MethodPost && r.URL.Path == "/snapshots":
			var m snapshot
			json.NewDecoder(r.Body).Decode(&m)
			m.CreatedAt = f.now().UTC().Format(time.RFC3339)
			f.snapshots = append(f.snapshots, m)
			f.kinds[m.ID] = m.Kind
			fmt.Fprint(w, "{}")
		case r.Method == http.MethodPut && len(parts) == 4 && parts[0] == "snapshots" && parts[2] == "chunks":
			body, _ := io.ReadAll(r.Body)
			f.chunks[parts[1]] = append(f.chunks[parts[1]], body)
			fmt.Fprint(w, "{}")
		case r.Method == http.MethodGet && len(parts) == 4 && parts[0] == "snapshots" && parts[2] == "chunks":
			var n int
			fmt.Sscan(parts[3], &n)
			w.Write(f.chunks[parts[1]][n])
		case r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "snapshots" && parts[2] == "commit":
			var committed snapshot
			for _, m := range f.snapshots {
				if m.ID == parts[1] {
					committed = m
				}
			}
			json.NewEncoder(w).Encode(committed)
		case r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "snapshots" && parts[2] == "promote":
			f.promoted = append(f.promoted, parts[1])
			f.kinds[parts[1]] = "daily"
			fmt.Fprint(w, "{}")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func (f *fakeSink) ciphertext(t *testing.T, id string) []byte {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	var all []byte
	for _, c := range f.chunks[id] {
		all = append(all, c...)
	}
	if len(all) == 0 {
		t.Fatalf("snapshot %s has no chunks", id)
	}
	return all
}

func backupRig(t *testing.T) (*fakeSink, func() []string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DB_PATH", filepath.Join(dir, "dashboard.db"))
	db, err := sql.Open("sqlite3", dbPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE proof(value); INSERT INTO proof VALUES('present')"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BACKUP_AGE_RECIPIENT", identity.Recipient().String())
	t.Setenv("BACKUP_BEARER_SECRET", "synthetic-test-bearer")
	sink := newFakeSink()
	server := httptest.NewServer(sink.handler())
	t.Cleanup(server.Close)
	t.Setenv("BACKUP_SINK_URL", server.URL)

	var alertsMu sync.Mutex
	var alerts []string
	discord := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Content string `json:"content"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		alertsMu.Lock()
		alerts = append(alerts, body.Content)
		alertsMu.Unlock()
	}))
	t.Cleanup(discord.Close)
	t.Setenv("DISCORD_WEBHOOK_URL", discord.URL)

	return sink, func() []string {
		alertsMu.Lock()
		defer alertsMu.Unlock()
		return append([]string(nil), alerts...)
	}
}

// The first daily ciphertext of a month also lands in the Drive outbox.
func TestScheduledPublishesDriveOutbox(t *testing.T) {
	sink, _ := backupRig(t)
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	schedule := backupcadence.DefaultSettings().D1()
	if err := scheduled(schedule, backupcadence.DriveMonthly, now); err != nil {
		t.Fatal(err)
	}
	month := now.Format("2006-01")
	ciphertext := sink.ciphertext(t, sink.snapshots[0].ID)
	sha, size, err := drivebackup.Digest(filepath.Join(drivebackup.OutboxDir(dbPath()), "dashboard-"+month+".db.gz.age"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(drivebackup.OutboxDir(dbPath()), "dashboard-"+month+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var m drivebackup.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(ciphertext)
	remoteSHA := hex.EncodeToString(sum[:])
	if m.SHA256 != sha || m.SHA256 != remoteSHA || m.Size != size || size != int64(len(ciphertext)) {
		t.Fatalf("outbox and D1 ciphertext differ: manifest %+v, D1 sha %s", m, remoteSHA)
	}
	if got := driveOutboxPeriod(backupcadence.DriveMonthly); got != month {
		t.Fatalf("marker = %q, want %q", got, month)
	}
	if sink.snapshots[0].Kind != "daily" || len(sink.promoted) != 0 {
		t.Fatal("the daily backup should upload directly as daily")
	}

	if err := scheduled(schedule, backupcadence.DriveMonthly, now.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(drivebackup.OutboxDir(dbPath()), "dashboard-*.db.gz.age"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("same-month run republished: %v", matches)
	}
	if len(sink.snapshots) != 2 {
		t.Fatalf("daily D1 snapshots: %d", len(sink.snapshots))
	}
	if err := run([]string{"backup"}); err != nil {
		t.Fatal(err)
	}
	if len(sink.snapshots) != 3 || sink.snapshots[2].Kind != "hourly" {
		t.Fatal("the pre-update command must take a separate snapshot")
	}
}

// TestDriveOutboxFailureKeepsD1 proves a broken outbox only alerts: the D1 snapshot is
// still taken and uploaded.
func TestDriveOutboxFailureKeepsD1(t *testing.T) {
	sink, messages := backupRig(t)
	// A regular file where the outbox directory belongs makes every publish fail.
	if err := os.WriteFile(drivebackup.OutboxDir(dbPath()), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := scheduled(backupcadence.DefaultSettings().D1(), backupcadence.DriveMonthly, time.Now()); err != nil {
		t.Fatalf("outbox failure broke the D1 path: %v", err)
	}
	if len(sink.snapshots) != 1 {
		t.Fatalf("D1 upload did not happen: %d snapshots", len(sink.snapshots))
	}
	alerts := messages()
	found := false
	for _, a := range alerts {
		if strings.Contains(a, "outbox") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no outbox alert sent: %v", alerts)
	}
}

// The setup page reads when backups last succeeded from the note scheduled leaves beside
// the database (PR 9): a success records it; a failure keeps it and records the attempt.
func TestScheduledLeavesABackupStatusNote(t *testing.T) {
	backupRig(t)
	dir, recipient := filepath.Dir(dbPath()), os.Getenv("BACKUP_AGE_RECIPIENT")
	before := time.Now().Add(-time.Second)
	if err := scheduled(backupcadence.DefaultSettings().D1(), backupcadence.DriveMonthly, time.Now()); err != nil {
		t.Fatal(err)
	}
	s, err := backupstatus.Read(dir)
	if err != nil || s == nil || s.LastSuccess.Before(before) || !s.RecipientSet {
		t.Fatalf("after a success: %+v %v", s, err)
	}
	success := s.LastSuccess

	// backup.env.example holds the placeholder age1..., which is no recipient (review F-6 of #134).
	t.Setenv("BACKUP_AGE_RECIPIENT", "age1...")
	if err := scheduled(backupcadence.DefaultSettings().D1(), backupcadence.DriveMonthly, time.Now()); err == nil {
		t.Fatal("a backup without a recipient succeeded")
	}
	s, err = backupstatus.Read(dir)
	if err != nil || s == nil || !s.LastSuccess.Equal(success) || s.RecipientSet || s.LastAttempt.Before(success) {
		t.Fatalf("after a failure: %+v %v", s, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, backupstatus.File))
	if strings.Contains(string(raw), "synthetic-test-bearer") || strings.Contains(string(raw), recipient) || strings.Contains(string(raw), dir) {
		t.Fatalf("the note holds more than times: %s", raw)
	}
}

// rejectOutboxPair sets a published pair aside, as the dashboard's uploader does with a
// damaged one.
func rejectOutboxPair(t *testing.T, period string) {
	t.Helper()
	for _, suffix := range []string{".db.gz.age", ".json"} {
		path := filepath.Join(drivebackup.OutboxDir(dbPath()), "dashboard-"+period+suffix)
		if err := os.Rename(path, path+".rejected"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRejectedDriveSnapshotIsReplacedOncePerPeriod(t *testing.T) { //nolint:gocognit // one story per schedule, step by step
	for _, schedule := range []backupcadence.Drive{backupcadence.DriveWeekly, backupcadence.DriveMonthly} {
		t.Run(string(schedule), func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("DB_PATH", filepath.Join(dir, "dashboard.db"))
			source := filepath.Join(dir, "snapshot.age")
			if err := os.WriteFile(source, []byte("ciphertext"), 0600); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
			if err := driveOutboxPublisher(schedule, now)(source); err != nil {
				t.Fatal(err)
			}
			next := now.AddDate(0, 0, 1)
			pair := filepath.Join(drivebackup.OutboxDir(dbPath()), "dashboard-"+schedule.Period(now))
			for _, suffix := range []string{".db.gz.age", ".json"} {
				if err := os.Rename(pair+suffix, pair+suffix+".rejected"); err != nil {
					t.Fatal(err)
				}
				if driveOutboxPublisher(schedule, next) != nil {
					t.Fatalf("only the %s is set aside: nothing would be published, and the one replacement used up", suffix)
				}
				if err := os.Rename(pair+suffix+".rejected", pair+suffix); err != nil {
					t.Fatal(err)
				}
			}
			rejectOutboxPair(t, schedule.Period(now))
			replace := driveOutboxPublisher(schedule, next)
			if replace == nil {
				t.Fatal("the rejected snapshot is not replaced in this period")
			}
			if err := replace(source); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(drivebackup.OutboxDir(dbPath()), "dashboard-"+schedule.Period(now)+".json")); err != nil {
				t.Fatal(err)
			}
			if driveOutboxPublisher(schedule, next) != nil {
				t.Fatal("replaced again while the replacement waits")
			}
			rejectOutboxPair(t, schedule.Period(now))
			if driveOutboxPublisher(schedule, next) != nil {
				t.Fatal("a cause that repeats must not be published at every backup")
			}
			later := now.AddDate(0, 1, 0)
			if err := driveOutboxPublisher(schedule, later)(source); err != nil {
				t.Fatal(err)
			}
			rejectOutboxPair(t, schedule.Period(later))
			replace = driveOutboxPublisher(schedule, later)
			if replace == nil {
				t.Fatal("the next period has no replacement of its own")
			}
			if err := replace(source); err != nil {
				t.Fatal(err)
			}
			if err := evictInactiveDriveOutbox(backupcadence.DriveOff); err != nil {
				t.Fatal(err)
			}
			if driveOutboxPublisher(schedule, later) == nil {
				t.Fatal("evicting the waiting replacement must allow publishing again")
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A backup that reached D1 but whose promotion or membership export failed: only the failed
// work is tried again, at the next hour.
func TestFailedFollowUpIsRetriedHourlyWithoutAnotherSnapshot(t *testing.T) { //nolint:gocognit // the whole backup loop, faked end to end
	for _, tc := range []struct {
		mode  backupcadence.D1Mode
		fail  string // what fails the first two times
		moved bool   // after the recovery, the daily backup moves to a later hour of the same day
	}{
		{backupcadence.D1Daily, "export", false},
		{backupcadence.D1Daily, "export", true},
		{backupcadence.D1SixHours, "export", false},
		{backupcadence.D1SixHours, "promote", false},
	} {
		t.Run(fmt.Sprintf("%s %s moved=%v", tc.mode, tc.fail, tc.moved), func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("DB_PATH", filepath.Join(dir, "dashboard.db"))
			db, err := openDB(dbPath(), "rwc")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("CREATE TABLE proof(value)"); err != nil {
				t.Fatal(err)
			}
			db.Close()
			identity, err := age.GenerateX25519Identity() //nolint:staticcheck // backups refuse post-quantum recipients
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("BACKUP_AGE_RECIPIENT", identity.Recipient().String())
			t.Setenv("BACKUP_BEARER_SECRET", "synthetic-test-bearer")
			t.Setenv("BACKUP_MEMBERSHIP_API_TOKEN", "synthetic-membership-token")
			t.Setenv("BACKUP_MEMBERSHIP_ACCOUNT_ID", "account")
			t.Setenv("BACKUP_MEMBERSHIP_DATABASE_ID", "database")

			start := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
			now := start
			sink := newFakeSink()
			sink.now = func() time.Time { return now }
			var tries []time.Time
			failing := func() bool {
				tries = append(tries, now)
				return len(tries) <= 2
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.fail == "promote" && strings.HasSuffix(r.URL.Path, "/promote") && failing() {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				sink.handler().ServeHTTP(w, r)
			}))
			defer server.Close()
			t.Setenv("BACKUP_SINK_URL", server.URL)
			transport := http.DefaultTransport
			defer func() { http.DefaultTransport = transport }()
			http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				body := "CREATE TABLE members(id);"
				switch r.URL.Host {
				case "api.cloudflare.com":
					body = `{"success":true,"result":{"status":"complete","result":{"signed_url":"https://export.example.test/membership.sql"}}}`
					if tc.fail == "export" && failing() {
						body = `{"success":false}`
					}
				case "export.example.test":
				default:
					return transport.RoundTrip(r)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})

			settings := backupcadence.Settings{D1Schedule: tc.mode, D1UTCHour: 12, DriveSchedule: backupcadence.DriveOff}
			stop := errors.New("test finished")
			end := start.Add(settings.D1().Interval())
			last, daily := start, 1
			if tc.moved {
				last, daily = start.Add(3*time.Hour), 2
			}
			var alerts []string
			err = runBackupLoop(func() (backupcadence.Settings, bool, error) {
				if tc.moved && !now.Before(last) {
					settings.D1UTCHour = 13
				}
				return settings, true, nil
			},
				func() time.Time { return now },
				func(delay time.Duration) error {
					if now = now.Add(delay); !now.Before(end) {
						return stop
					}
					return nil
				}, func(_, message string) { alerts = append(alerts, message) })
			if !errors.Is(err, stop) {
				t.Fatal(err)
			}
			if got, want := fmt.Sprint(tries), fmt.Sprint([]time.Time{start, start.Add(time.Hour), start.Add(2 * time.Hour)}); got != want {
				t.Errorf("tries at %s, want %s", got, want)
			}
			kinds := map[string]int{}
			for _, kind := range sink.kinds {
				kinds[kind]++
			}
			if kinds["daily"] != daily || kinds["d1-weekly"] != 1 || len(sink.kinds) != daily+1 {
				t.Errorf("stored %v, want %d daily and one membership export", kinds, daily)
			}
			if note, err := backupstatus.Read(dir); err != nil || note == nil || !note.LastSuccess.Equal(last) || !note.LastAttempt.Equal(last) {
				t.Errorf("the status note is %+v, %v; want the backup at %v", note, err, last)
			}
			if len(alerts) != 1 {
				t.Errorf("alerts %v, want one for the slot", alerts)
			}
		})
	}
}

// usageSink answers GET /usage with what answer returns, and the rest as sink does.
func usageSink(t *testing.T, sink *fakeSink, answer func() (int, string)) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/usage" {
			status, body := answer()
			w.WriteHeader(status)
			fmt.Fprint(w, body)
			return
		}
		sink.handler().ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

const uploadsSpent = `{"bytes":0,"writes":0,"uploads":200,"byte_limit":450000000,"write_limit":40000}`

func TestFailedBackupSendsOneAlert(t *testing.T) {
	for _, tc := range []struct {
		name, body, reason string
		status             int
	}{
		{"blocked", uploadsSpent, "BACKUP BLOCKED", 200},
		{"refused", "", "status 403", 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sink, messages := backupRig(t)
			db, err := openDB(dbPath(), "rw")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			// The switches of the updater's own messages must not mute the tool's.
			if _, err = db.Exec(`CREATE TABLE discord_message_settings(message_id TEXT, enabled INTEGER);
				INSERT INTO discord_message_settings VALUES('host.update.failed', 0), ('host.update.reverted', 0)`); err != nil {
				t.Fatal(err)
			}
			url := usageSink(t, sink, func() (int, string) { return tc.status, tc.body })
			proc := exec.Command(os.Args[0], "-test.run=^TestBackupSignalHelper$")
			proc.Env = append(os.Environ(), "BACKUP_SIGNAL_HELPER=1", "BACKUP_SIGNAL_COMMAND=backup", "BACKUP_SINK_URL="+url)
			output, err := proc.CombinedOutput()
			if err == nil || !strings.Contains(string(output), "Backup backup failed: ") || !strings.Contains(string(output), tc.reason) {
				t.Fatalf("backup ended with %v: %s", err, output)
			}
			if got := messages(); len(got) != 1 || !strings.Contains(got[0], tc.reason) {
				t.Fatalf("alerts %q, want one with %q", got, tc.reason)
			}
		})
	}
}

func TestBlockedAlertIsSentOnEveryTry(t *testing.T) {
	sink, _ := backupRig(t)
	tries := 0
	t.Setenv("BACKUP_SINK_URL", usageSink(t, sink, func() (int, string) {
		if tries++; tries == 1 {
			return http.StatusServiceUnavailable, ""
		}
		return http.StatusOK, uploadsSpent
	}))
	now := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	end, stop := now.Add(150*time.Minute), errors.New("test finished")
	settings := backupcadence.DefaultSettings()
	settings.DriveSchedule = backupcadence.DriveOff
	var ids []string
	err := runBackupLoop(func() (backupcadence.Settings, bool, error) { return settings, true, nil },
		func() time.Time { return now },
		func(delay time.Duration) error {
			if now = now.Add(delay); !now.Before(end) {
				return stop
			}
			return nil
		}, func(id, _ string) { ids = append(ids, id) })
	if !errors.Is(err, stop) || tries != 3 {
		t.Fatalf("loop ended with %v after %d tries, want 3", err, tries)
	}
	if got := strings.Join(ids, " "); got != "host.backup.failed host.backup.blocked host.backup.blocked" {
		t.Fatalf("alerts %q, want the failure and every block", got)
	}
}
