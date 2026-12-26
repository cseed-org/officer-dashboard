//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/drivebackup"
)

// transferSink records every request on the wire in front of a fakeSink.
func transferSink(t *testing.T, before func(w http.ResponseWriter, r *http.Request) bool) (*sink, *fakeSink, *[]string) {
	t.Helper()
	t.Setenv("BACKUP_BEARER_SECRET", "synthetic-test-bearer")
	t.Setenv("BACKUP_ACCESS_CLIENT_ID", "client")
	t.Setenv("BACKUP_ACCESS_CLIENT_SECRET", "client-secret")
	fake, log := newFakeSink(), []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if parts := strings.Split(path, "/"); len(parts) > 2 {
			parts[2] = "ID"
			path = strings.Join(parts, "/")
		}
		log = append(log, fmt.Sprintf("%s %s length=%d encoding=%v type=%s auth=%s access=%s/%s", r.Method, path, r.ContentLength, r.TransferEncoding,
			r.Header.Get("Content-Type"), r.Header.Get("Authorization"), r.Header.Get("CF-Access-Client-Id"), r.Header.Get("CF-Access-Client-Secret")))
		if before != nil && before(w, r) {
			return
		}
		fake.handler().ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return &sink{server.URL, server.Client()}, fake, &log
}

func ciphertextFile(t *testing.T, size int) (string, []byte) {
	t.Helper()
	data := make([]byte, size)
	rand.New(rand.NewSource(1)).Read(data) //nolint:staticcheck // the same bytes on every run
	path := filepath.Join(t.TempDir(), "snapshot.age")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path, data
}

// The Worker sees the same requests whatever the size: chunks of chunkSize with their length
// declared, then the verification download.
func TestUploadSendsTheSameRequestsAndBytes(t *testing.T) {
	const headers = " type=application/json auth=Bearer synthetic-test-bearer access=client/client-secret"
	for size, lengths := range map[int][]int{1: {1}, chunkSize: {chunkSize}, chunkSize + 1: {chunkSize, 1}, 2*chunkSize + 700000: {chunkSize, chunkSize, 700000}} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s, fake, log := transferSink(t, nil)
			path, data := ciphertextFile(t, size)
			m, err := s.upload(path, "hourly", backupcadence.DefaultSettings().D1())
			if err != nil {
				t.Fatal(err)
			}
			hash := sha256.Sum256(data)
			if m.Size != int64(size) || m.Chunks != len(lengths) || m.SHA256 != hex.EncodeToString(hash[:]) || !bytes.Equal(fake.ciphertext(t, m.ID), data) {
				t.Fatalf("stored something else: %+v", m)
			}
			var want []string
			for n, length := range lengths {
				want = append(want, fmt.Sprintf("PUT /snapshots/ID/chunks/%d length=%d encoding=[]", n, length)+headers)
			}
			want = append(want, "POST /snapshots/ID/commit length=0 encoding=[]"+headers)
			for n := range lengths {
				want = append(want, fmt.Sprintf("GET /snapshots/ID/chunks/%d length=0 encoding=[]", n)+headers)
			}
			if got := (*log)[slices.Index(*log, want[0]):]; !slices.Equal(got, want) {
				t.Errorf("requests:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*")); len(left) != 1 {
				t.Errorf("files left: %v", left)
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*")); len(left) != 0 {
				t.Errorf("files left: %v", left)
			}
		})
	}
}

// A kept connection that the other side closed is tried again, so the body can be read twice.
func TestUploadedChunkCanBeSentAgain(t *testing.T) {
	s, _, _ := transferSink(t, nil)
	path, data := ciphertextFile(t, chunkSize+5)
	base, chunk := http.DefaultTransport, 0
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPut {
			want := data[chunk*chunkSize : min(len(data), (chunk+1)*chunkSize)]
			chunk++
			for range 2 {
				body, err := r.GetBody()
				if err != nil {
					t.Fatal(err)
				}
				if got, err := io.ReadAll(body); err != nil || !bytes.Equal(got, want) || r.ContentLength != int64(len(want)) {
					t.Errorf("chunk %d again: %d bytes, declared %d (%v)", chunk-1, len(got), r.ContentLength, err)
				}
			}
		}
		return base.RoundTrip(r)
	})}
	if _, err := s.upload(path, "hourly", backupcadence.DefaultSettings().D1()); err != nil {
		t.Fatal(err)
	}
	if chunk != 2 {
		t.Fatalf("%d chunks sent", chunk)
	}
}

func TestRefusedChunkStopsTheUpload(t *testing.T) {
	s, _, log := transferSink(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusInsufficientStorage) // without reading the body
		}
		return r.Method == http.MethodPut
	})
	path, _ := ciphertextFile(t, 3*chunkSize)
	_, err := s.upload(path, "hourly", backupcadence.DefaultSettings().D1())
	if got := sanitize(err, io.Discard); got != "backup sink returned status 507" {
		t.Errorf("error = %q", got)
	}
	if last := (*log)[len(*log)-1]; !strings.HasPrefix(last, "PUT /snapshots/ID/chunks/0 ") {
		t.Errorf("went on after a refused chunk: %s", last)
	}
}

func TestDownloadRefusesABadChunkAndLeavesNothing(t *testing.T) {
	full := make([]byte, chunkSize+1)
	for name, tc := range map[string]struct {
		answer func(w http.ResponseWriter)
		chunks int
		size   int64
		want   string
	}{
		"whole chunk": {func(w http.ResponseWriter) { _, _ = w.Write(full[:chunkSize]) }, 1, chunkSize, ""},
		"oversize":    {func(w http.ResponseWriter) { _, _ = w.Write(full) }, 1, chunkSize + 1, "oversize downloaded chunk"},
		"short":       {func(w http.ResponseWriter) { _, _ = w.Write(full[:5]) }, 1, 6, "ciphertext checksum mismatch"},
		"long":        {func(w http.ResponseWriter) { _, _ = w.Write(full[:5]) }, 2, 5, "ciphertext checksum mismatch"},
		"cut off": {func(w http.ResponseWriter) {
			w.Header().Set("Content-Length", "10")
			_, _ = w.Write(full[:5])
		}, 1, 10, "incomplete data"},
		"status": {func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }, 1, 1, "backup sink returned status 404"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := transferSink(t, func(w http.ResponseWriter, _ *http.Request) bool { tc.answer(w); return true })
			target := filepath.Join(t.TempDir(), "output.age")
			hash := sha256.Sum256(full[:tc.size])
			err := s.download(snapshot{ID: "test", Chunks: tc.chunks, Size: tc.size, SHA256: hex.EncodeToString(hash[:])}, target)
			left, _ := os.ReadDir(filepath.Dir(target))
			if tc.want == "" {
				if err != nil || len(left) != 1 {
					t.Fatalf("%v, files %v", err, left)
				}
				if sha, size, err := drivebackup.Digest(target); err != nil || size != tc.size || sha != hex.EncodeToString(hash[:]) {
					t.Fatalf("published %d bytes (%v)", size, err)
				}
				return
			}
			if err == nil || sanitize(err, io.Discard) != tc.want {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
			if len(left) != 0 {
				t.Errorf("files left: %v", left)
			}
		})
	}
}

// Both copies that checkpoint makes hold everything the stopped database held, the recorded
// checksum is the checkpoint's, and the live files are as they were.
func TestCheckpointCopiesAreCompleteAndLeaveTheLiveFilesAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard.db")
	t.Setenv("DB_PATH", path)
	live := createLive(t, path, 3000)
	if err := run([]string{"checkpoint", "--transaction", thisUpdate}); err != nil {
		t.Fatal(err)
	}
	for suffix, want := range live {
		if got, err := os.ReadFile(path + suffix); err != nil || !bytes.Equal(got, want) {
			t.Errorf("checkpoint changed dashboard.db%s (%v)", suffix, err)
		}
	}
	for _, name := range []string{".update-before.db", ".migration-check.db"} {
		file := filepath.Join(filepath.Dir(path), name)
		wantRecord(t, file, "live")
		db, err := openDB(file, "ro")
		if err != nil {
			t.Fatal(err)
		}
		var rows, bytes int
		if err := db.QueryRow("SELECT count(*), sum(length(value)) FROM filler").Scan(&rows, &bytes); err != nil || rows != 3000 || bytes != 12000000 {
			t.Errorf("%s: %d rows, %d bytes (%v)", name, rows, bytes, err)
		}
		db.Close()
	}
	record, err := readCheckpointRecord()
	if err != nil {
		t.Fatal(err)
	}
	if sha, _, err := drivebackup.Digest(checkpointPath()); err != nil || record.SHA256 != sha || record.Transaction != thisUpdate || record.Restored {
		t.Errorf("record %+v (%v)", record, err)
	}
}

// stopsAfter is cancelled once it has been asked a number of times.
type stopsAfter struct {
	context.Context
	left atomic.Int64
}

func (c *stopsAfter) Err() error {
	if c.left.Add(-1) < 0 {
		return context.Canceled
	}
	return nil
}

func TestStoppingHalfWayThroughTheCopyLeavesNoCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard.db")
	t.Setenv("DB_PATH", path)
	createDashboard(t, path, "live", 5000)
	previous, stopping := operationContext, &stopsAfter{Context: context.Background()}
	stopping.left.Store(12)
	operationContext = stopping
	defer func() { operationContext = previous }()
	if err := run([]string{"checkpoint"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped checkpoint: %v", err)
	}
	wantNoFiles(t, filepath.Join(filepath.Dir(path), ".update-before*"))
	wantRecord(t, path, "live")
}

// The file is a private temporary one, so only a failing disk or a mistake changes it. The sink then
// gets what is there and refuses the commit.
func TestFileThatChangesDuringTheUploadIsRefusedByTheSink(t *testing.T) {
	for name, tc := range map[string]struct {
		size    int64
		lengths []int
	}{
		"shrinks": {chunkSize + 5, []int{chunkSize, 5, 0}},
		"grows":   {4 * chunkSize, []int{chunkSize, chunkSize, chunkSize}},
	} {
		t.Run(name, func(t *testing.T) {
			path, _ := ciphertextFile(t, 2*chunkSize+700000)
			s, _, log := transferSink(t, func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method == http.MethodPost && r.URL.Path == "/snapshots" {
					if err := os.Truncate(path, tc.size); err != nil {
						t.Error(err)
					}
				}
				if strings.HasSuffix(r.URL.Path, "/commit") {
					w.WriteHeader(http.StatusConflict)
					return true
				}
				return false
			})
			_, err := s.upload(path, "hourly", backupcadence.DefaultSettings().D1())
			if got := sanitize(err, io.Discard); got != "backup sink returned status 409" {
				t.Errorf("error = %q", got)
			}
			var want, got []string
			for n, length := range tc.lengths {
				want = append(want, fmt.Sprintf("PUT /snapshots/ID/chunks/%d length=%d encoding=[]", n, length))
			}
			for _, line := range *log {
				if strings.HasPrefix(line, "PUT ") {
					got = append(got, line[:strings.Index(line, " type=")])
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("chunks %v, want %v", got, want)
			}
		})
	}
}

// A local read error is shown as what it is, not as trouble with the network. Reading a directory
// is one that needs no broken disk.
func TestReadErrorDuringTheUploadIsNotANetworkError(t *testing.T) {
	path, _ := ciphertextFile(t, 10)
	var committed atomic.Bool
	s, _, _ := transferSink(t, func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/commit") {
			committed.Store(true)
		}
		if r.Method == http.MethodPost && r.URL.Path == "/snapshots" {
			if err := errors.Join(os.Remove(path), os.Mkdir(path, 0700), os.WriteFile(filepath.Join(path, "entry"), nil, 0600)); err != nil {
				t.Error(err)
			}
		}
		return false
	})
	_, err := s.upload(path, "hourly", backupcadence.DefaultSettings().D1())
	if got := sanitize(err, io.Discard); got != "is a directory" {
		t.Errorf("error = %q", got)
	}
	if committed.Load() {
		t.Error("committed a snapshot that could not be read")
	}
}

type failingFile struct{ err error }

func (f failingFile) ReadAt([]byte, int64) (int, error) { return 0, f.err }
func (f failingFile) Write([]byte) (int, error)         { return 0, f.err }

func TestChunkErrorsNameTheDisk(t *testing.T) {
	answer := make([]byte, chunkSize+1)
	size := chunkSize
	s, _, _ := transferSink(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet {
			_, _ = w.Write(answer[:size])
		}
		return true
	})
	for err, want := range map[error]string{syscall.EIO: "input/output error", io.EOF: "incomplete data"} {
		if got := sanitize(s.request("/chunk", "PUT", &filePart{file: failingFile{err}, size: 10}, nil), io.Discard); got != want {
			t.Errorf("reading: %q, want %q", got, want)
		}
	}
	// A full disk is reported, but a chunk that is too large comes first, as it always did.
	full := failingFile{syscall.ENOSPC}
	if got := sanitize(s.request("/chunk", "GET", nil, full), io.Discard); got != "no space left on device" {
		t.Errorf("writing: %q", got)
	}
	size++
	if got := sanitize(s.request("/chunk", "GET", nil, full), io.Discard); got != "oversize downloaded chunk" {
		t.Errorf("writing an oversize chunk: %q", got)
	}
}

// countRests replaces rest and calls each, if set, with the number of rests so far.
func countRests(t *testing.T, each func(int)) *int {
	t.Helper()
	count, previous := new(int), rest
	rest = func(d time.Duration) {
		if d != copyPause {
			t.Errorf("rested %v", d)
		}
		*count++
		if each != nil {
			each(*count)
		}
	}
	t.Cleanup(func() { rest = previous })
	return count
}

// The backup of a running dashboard rests after every step but the last.
func TestScheduledBackupRestsBetweenSteps(t *testing.T) {
	backupRig(t)
	execute(t, dbPath(), "INSERT INTO proof VALUES(zeroblob(5000000))")
	db, err := openDB(dbPath(), "ro")
	if err != nil {
		t.Fatal(err)
	}
	var pages int
	if err := errors.Join(db.QueryRow("PRAGMA page_count").Scan(&pages), db.Close()); err != nil {
		t.Fatal(err)
	}
	rests := countRests(t, nil)
	if err := scheduled(backupcadence.DefaultSettings().D1(), backupcadence.DriveMonthly, time.Now()); err != nil {
		t.Fatal(err)
	}
	if want := (pages+255)/256 - 1; want < 4 || *rests != want {
		t.Errorf("%d rests for %d pages, want %d", *rests, pages, want)
	}
}

// onceAsked calls act when it is asked for the nth time whether to stop: between two steps of a copy.
type onceAsked struct {
	context.Context
	left atomic.Int64
	act  func()
}

func (c *onceAsked) Err() error {
	if c.left.Add(-1) == 0 {
		c.act()
	}
	return nil
}

// A checkpoint takes no rest, except while another program holds a lock: then it must not spin.
func TestCheckpointRestsOnlyWhileALockIsHeld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard.db")
	t.Setenv("DB_PATH", path)
	createDashboard(t, path, "live", 5000)
	execute(t, path, "PRAGMA journal_mode=DELETE") // in WAL mode a writer does not stop a copy
	free := countRests(t, nil)
	if err := run([]string{"checkpoint"}); err != nil || *free != 0 {
		t.Fatalf("%d rests with nothing in the way (%v)", *free, err)
	}
	if err := run([]string{"cleanup"}); err != nil {
		t.Fatal(err)
	}

	other, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.SetMaxOpenConns(1)
	locked := false
	previous, asked := operationContext, &onceAsked{Context: context.Background(), act: func() {
		_, err := other.Exec("BEGIN EXCLUSIVE")
		locked = err == nil
	}}
	asked.left.Store(12)
	operationContext = asked
	defer func() { operationContext = previous }()
	rests := countRests(t, func(n int) {
		if n == 3 {
			if _, err := other.Exec("ROLLBACK"); err != nil {
				t.Error(err)
			}
		}
	})
	if err := run([]string{"checkpoint"}); err != nil {
		t.Fatal(err)
	}
	if !locked || *rests != 3 {
		t.Errorf("locked %t, %d rests, want one for each of the 3 steps that the lock stopped", locked, *rests)
	}
	wantRecord(t, checkpointPath(), "live")
}
