//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"filippo.io/age"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/drivebackup"
	"officerdashboard/internal/store"
)

// benchSizes are the club's own estimate (2,000 to 10,000 members, hundreds of events), not a
// count of a real database. "growth" is ten times "low". The rest is assumed: 100 guests an
// event, 5 audit entries a member, and a 60 kB cover, which does not compress, on every tenth event.
var benchSizes = []struct {
	name            string
	members, events int
}{{"low", 2000, 200}, {"high", 10000, 500}, {"growth", 20000, 2000}}

const benchSeed = 20261226

var benchWords = strings.Fields(`design build startup founder music robotics campus friends learn product
	research climate health finance marketing engineering workshop coffee travel writing community pitch`)

// benchDB returns a stopped database of made-up people. BACKUP_BENCH_DIR keeps it for the next
// run, so that two versions of the program are measured on the same file.
func benchDB(b *testing.B, name string, members, events int) string {
	b.Helper()
	dir := os.Getenv("BACKUP_BENCH_DIR")
	if dir == "" {
		dir = b.TempDir()
	}
	path := filepath.Join(dir, name, "dashboard.db")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		b.Fatal(err)
	}
	next := path + ".next"
	if err := fillBenchDB(next, members, events); err != nil {
		b.Fatal(err)
	}
	if err := os.Rename(next, path); err != nil {
		b.Fatal(err)
	}
	return path
}

func fillBenchDB(path string, members, events int) error {
	db, err := store.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	rnd, ctx := rand.New(rand.NewSource(benchSeed)), context.Background()
	words := func(n int) string {
		out := make([]string, n)
		for i := range out {
			out[i] = benchWords[rnd.Intn(len(benchWords))]
		}
		return strings.Join(out, " ")
	}
	email := func(i int) string { return fmt.Sprintf("net%d@uw.example", i) }
	return db.Write(ctx, func(q *store.Queries) error {
		for i := range members {
			uw := email(i)
			about := fmt.Sprintf(`{"why":%q,"major":%q}`, words(30), words(2))
			if err := q.SaveMember(ctx, cloudflare.Person{ID: fmt.Sprintf("m-%08x-%05d", rnd.Uint32(), i), FirstName: words(1), LastName: fmt.Sprint(words(1), i),
				UWEmail: &uw, Demographics: &about, JoinDate: fmt.Sprintf("%d-%02d-%02d", 2020+rnd.Intn(7), 1+rnd.Intn(12), 1+rnd.Intn(28))}); err != nil {
				return err
			}
			for a := range 5 {
				id, before, after := fmt.Sprintf("m-%05d", i), fmt.Sprintf(`{"note":%q}`, words(8)), fmt.Sprintf(`{"note":%q}`, words(8))
				if err := q.InsertAudit(ctx, store.AuditEntry{ID: fmt.Sprintf("aud-%08x-%d-%d", rnd.Uint32(), i, a), Action: "member.updated", EntityType: "member", EntityID: &id,
					BeforeJSON: &before, AfterJSON: &after, CreatedAt: store.Ms(1760000000000 + int64(i*5+a)*1000)}); err != nil {
					return err
				}
			}
		}
		for e := range events {
			event := fmt.Sprintf("ev-%04d", e)
			if err := q.InsertEvent(ctx, store.Event{ID: event, Name: words(3), StartsAt: "2026-10-01T18:00:00-07:00", Status: "published"}); err != nil {
				return err
			}
			if e%10 == 0 {
				cover := make([]byte, 60000)
				rnd.Read(cover) //nolint:staticcheck // the same bytes on every run
				if err := q.Exec(ctx, `INSERT INTO event_covers(event_id,mime_type,bytes,filename,updated_at) VALUES(?,'image/jpeg',?,'cover.jpg',1)`, event, cover); err != nil {
					return err
				}
			}
			for g := range 100 {
				if err := q.Exec(ctx, `INSERT INTO event_guests(id,event_id,email,name,luma_guest_id,checked_in_at,match) VALUES(?1,?2,?3,?4,?1,1,'none')`,
					fmt.Sprintf("gst-%08x-%d-%d", rnd.Uint32(), e, g), event, email((e*7+g)%members), words(2)); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// benchSink answers like the backup Worker and keeps the chunks in files, so that the memory
// measured is the backup program's. Its buffers are used again for the same reason.
type benchSink struct {
	dir     string
	mu      sync.Mutex
	last    snapshot
	buffers sync.Pool
}

func newBenchSink(dir string) *benchSink {
	return &benchSink{dir: dir, buffers: sync.Pool{New: func() any { b := make([]byte, 64<<10); return &b }}}
}

func (f *benchSink) copy(w io.Writer, r io.Reader) error {
	buffer := f.buffers.Get().(*[]byte)
	defer f.buffers.Put(buffer)
	_, err := io.CopyBuffer(struct{ io.Writer }{w}, struct{ io.Reader }{r}, *buffer)
	return err
}

func (f *benchSink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	chunk := len(parts) == 4 && parts[2] == "chunks"
	var err error
	switch {
	case r.Method == http.MethodPut && chunk:
		var out *os.File
		if out, err = os.Create(filepath.Join(f.dir, "chunk-"+filepath.Base(parts[3]))); err == nil {
			err = errors.Join(f.copy(out, r.Body), out.Close())
		}
	case r.Method == http.MethodGet && chunk:
		var in *os.File
		if in, err = os.Open(filepath.Join(f.dir, "chunk-"+filepath.Base(parts[3]))); err == nil {
			err = errors.Join(f.copy(w, in), in.Close())
		}
	case r.Method == http.MethodGet && r.URL.Path == "/usage":
		fmt.Fprint(w, `{"byte_limit":350000000,"write_limit":40000}`)
	case r.Method == http.MethodPost && r.URL.Path == "/snapshots":
		f.mu.Lock()
		err = json.NewDecoder(r.Body).Decode(&f.last)
		f.mu.Unlock()
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/commit"):
		f.mu.Lock()
		err = json.NewEncoder(w).Encode(f.last)
		f.mu.Unlock()
	case r.Method == http.MethodPost && r.URL.Path == "/prune":
		fmt.Fprint(w, "{}")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
	}
}

// TestBenchSink serves benchSink at BACKUP_BENCH_SINK, for measuring the program itself in a
// container of its own.
func TestBenchSink(t *testing.T) {
	addr := os.Getenv("BACKUP_BENCH_SINK")
	if addr == "" {
		t.Skip("set BACKUP_BENCH_SINK to an address")
	}
	t.Fatal(http.ListenAndServe(addr, newBenchSink(t.TempDir()))) //nolint:gosec // a measuring helper
}

// BenchmarkBackup measures each stage of a backup and of an update's checkpoint, and both whole.
//
//	go test -run '^$' -bench Backup -benchtime 1x -count 10 ./cmd/dashboard-backup
func BenchmarkBackup(b *testing.B) {
	identity, err := age.GenerateX25519Identity() //nolint:staticcheck // backups refuse post-quantum recipients
	if err != nil {
		b.Fatal(err)
	}
	b.Setenv("BACKUP_AGE_RECIPIENT", identity.Recipient().String())
	b.Setenv("BACKUP_BEARER_SECRET", "synthetic-test-bearer")
	server := httptest.NewServer(newBenchSink(b.TempDir()))
	defer server.Close()
	b.Setenv("BACKUP_SINK_URL", server.URL)
	for _, size := range benchSizes {
		b.Run(size.name, func(b *testing.B) { benchClub(b, size.name, size.members, size.events) })
	}
}

// benchStage times fn alone; clean runs before each.
func benchStage(b *testing.B, clean, fn func() error) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		if err := clean(); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if err := fn(); err != nil {
			b.Fatal(err)
		}
	}
}

func benchClub(b *testing.B, name string, members, events int) {
	schedule := backupcadence.DefaultSettings().D1()
	source := benchDB(b, name, members, events)
	dir := b.TempDir()
	live := filepath.Join(dir, "dashboard.db")
	if err := copyDatabase(source, live); err != nil {
		b.Fatal(err)
	}
	b.Setenv("DB_PATH", live)
	sealed := filepath.Join(dir, "sealed.age")
	if err := encrypt(live, sealed); err != nil {
		b.Fatal(err)
	}
	s, err := newSink()
	if err != nil {
		b.Fatal(err)
	}
	_, sealedSize, err := drivebackup.Digest(sealed)
	if err != nil {
		b.Fatal(err)
	}
	// upload refuses a larger snapshot, so such a club has no upload to measure.
	fits := sealedSize <= 13*chunkSize
	var stored snapshot
	if fits {
		if stored, err = s.upload(sealed, "hourly", schedule); err != nil {
			b.Fatal(err)
		}
	}
	info, err := os.Stat(live)
	if err != nil {
		b.Fatal(err)
	}
	b.Logf("database %d bytes, ciphertext %d bytes in %d chunks, fits the sink: %t", info.Size(), sealedSize, stored.Chunks, fits)
	target := filepath.Join(dir, "target")
	stage := func(name string, clean, fn func() error) {
		b.Run(name, func(b *testing.B) { benchStage(b, clean, fn) })
	}
	clean := func() error { return removeDatabase(target) }
	none := func() error { return nil }
	stage("copy+integrity", clean, func() error { return copyDatabase(live, target) })
	stage("integrity", none, func() error { return integrity(live) })
	stage("gzip+age", clean, func() error { return encrypt(live, target) })
	stage("sha256", none, func() error { _, _, err := drivebackup.Digest(sealed); return err })
	if fits {
		stage("upload+verify", none, func() error { _, err := s.upload(sealed, "hourly", schedule); return err })
		stage("download", clean, func() error { return s.download(stored, target) })
		stage("backup", none, func() error { _, err := backupWithPublish(schedule, "hourly", nil); return err })
	}
	stage("checkpoint", func() error {
		return errors.Join(removeCheckpoint(), removeDatabase(filepath.Join(dir, ".migration-check.db")))
	}, func() error { return run([]string{"checkpoint"}) })
	stage("rollback", func() error {
		record, err := readCheckpointRecord()
		if err != nil || record == nil {
			return errors.Join(err, errors.New("no checkpoint"))
		}
		record.Restored = false
		return writeCheckpointRecord(*record)
	}, func() error { return run([]string{"rollback"}) })
}
