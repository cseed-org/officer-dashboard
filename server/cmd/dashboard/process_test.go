package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"officerdashboard/internal/store"
)

var errListener = errors.New("the listener broke")

// fakeProcess records what stop does, in order. Its listener is in memory and its background
// work a WaitGroup, so synctest controls the clock and knows when everything is waiting.
type fakeProcess struct {
	*process
	conns  chan net.Conn
	broken chan struct{} // closed: Accept fails
	closed chan struct{}
	once   sync.Once
	bg     sync.WaitGroup
	logs   bytes.Buffer
	mu     sync.Mutex
	steps  []string
}

func newFakeProcess(handler http.HandlerFunc) *fakeProcess {
	f := &fakeProcess{conns: make(chan net.Conn), broken: make(chan struct{}), closed: make(chan struct{})}
	f.process = &process{
		http: &http.Server{Handler: handler},
		deliveries: func(d time.Duration) bool {
			done := make(chan struct{})
			go func() { f.bg.Wait(); close(done) }()
			select {
			case <-done:
				return true
			case <-time.After(d):
				return false
			}
		},
		alerts:  func(time.Duration) bool { return true },
		closeDB: func() { f.step("database closed") },
		log:     slog.New(slog.NewTextHandler(&f.logs, nil)),
	}
	return f
}

func (f *fakeProcess) step(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps = append(f.steps, s)
}

func (f *fakeProcess) want(t *testing.T, when string, steps ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.steps, steps) {
		t.Fatalf("%s: %q, want %q", when, f.steps, steps)
	}
}

func (f *fakeProcess) Accept() (net.Conn, error) {
	select {
	case c := <-f.conns:
		return c, nil
	case <-f.broken:
		return nil, errListener
	case <-f.closed:
		return nil, net.ErrClosed
	}
}

func (f *fakeProcess) Close() error {
	f.once.Do(func() { close(f.closed) })
	return nil
}

func (f *fakeProcess) Addr() net.Addr { return &net.TCPAddr{} }

// Every way to stop waits for the same things in the same order: the request, the job, the
// delivery that the request queued meanwhile, then the database.
func TestEveryStopFinishesTheWorkThenClosesTheDatabase(t *testing.T) {
	for name, tc := range map[string]struct {
		stop    func(f *fakeProcess, signal context.CancelFunc)
		want    error
		request bool
	}{
		"signal":         {func(_ *fakeProcess, signal context.CancelFunc) { signal() }, nil, true},
		"listener error": {func(f *fakeProcess, _ context.CancelFunc) { close(f.broken) }, errListener, true},
		"failed start":   {nil, errListener, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				request, job, delivery := make(chan struct{}), make(chan struct{}), make(chan struct{})
				var f *fakeProcess
				deliver := func() {
					f.bg.Go(func() {
						<-delivery
						f.step("delivery")
					})
				}
				f = newFakeProcess(func(http.ResponseWriter, *http.Request) {
					<-request
					deliver()
					f.step("request")
				})
				ctx, signal := context.WithCancel(t.Context())
				defer signal()
				listen := func() error { return f.http.Serve(f) }
				if !tc.request {
					listen = func() error { return errListener }
				}
				result := make(chan error, 1)
				go func() {
					result <- f.run(ctx, func(ctx context.Context) {
						f.start("job", func() {
							<-ctx.Done()
							f.step("job told to stop")
							<-job
							f.step("job")
						})
					}, listen)
				}()
				if tc.request {
					client, server := net.Pipe()
					defer client.Close()
					f.conns <- server
					go func() {
						_, _ = io.WriteString(client, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
						_, _ = io.Copy(io.Discard, client)
					}()
					synctest.Wait()
					f.want(t, "while serving")
					tc.stop(f, signal)
				} else {
					deliver()
				}

				synctest.Wait()
				steps := []string{"job told to stop"}
				f.want(t, "after the stop", steps...)
				if tc.request {
					close(request)
					time.Sleep(time.Second) // Shutdown polls for idle connections
					synctest.Wait()
					steps = append(steps, "request")
					f.want(t, "after the request", steps...)
				}
				close(job)
				synctest.Wait()
				steps = append(steps, "job")
				f.want(t, "after the job", steps...)
				close(delivery)
				synctest.Wait()
				f.want(t, "at the end", append(steps, "delivery", "database closed")...)
				if err := <-result; !errors.Is(err, tc.want) {
					t.Fatalf("run returned %v, want %v", err, tc.want)
				}
				if strings.Contains(f.logs.String(), "still running") {
					t.Fatalf("everything finished, but the log says otherwise:\n%s", f.logs.String())
				}
			})
		})
	}
}

type stuckCase struct {
	request, job, delivery, alert bool
	logs                          []string
}

// Whatever never ends, stopping takes the budget and no longer, and the log names what was left. The
// stuck jobs hold the writer and every reader of a real database, where closing it would never return.
func TestStopGivesUpAtTheDeadline(t *testing.T) {
	for name, tc := range map[string]stuckCase{
		"request":  {request: true, delivery: true, logs: []string{"requests still running", "not waiting for background work", "database left open"}},
		"job":      {job: true, delivery: true, logs: []string{"job=stuck", "not waiting for background work", "database left open"}},
		"delivery": {delivery: true, logs: []string{"deliveries still running", "database left open"}},
		"alert":    {alert: true, logs: []string{"database left open"}},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "app.db")
			synctest.Test(t, func(t *testing.T) { stopWithStuckWork(t, path, tc) })
		})
	}
}

func stopWithStuckWork(t *testing.T, path string, tc stuckCase) {
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	never := make(chan struct{})
	f := newFakeProcess(func(http.ResponseWriter, *http.Request) { <-never })
	f.closeDB = func() { f.step("database closed"); db.Close() }
	waited := false
	wait := f.deliveries
	f.deliveries = func(d time.Duration) bool { waited = true; return wait(d) }
	if tc.alert {
		f.alerts = func(d time.Duration) bool { time.Sleep(d); return false }
	}
	if tc.delivery {
		f.bg.Go(func() { <-never })
	}
	result := make(chan error, 1)
	go func() {
		result <- f.run(t.Context(), func(ctx context.Context) {
			if tc.job {
				holdDatabase(f, db, never)
			}
			f.start("quick", func() { <-ctx.Done() })
		}, func() error { return f.http.Serve(f) })
	}()
	if tc.request {
		client, server := net.Pipe()
		defer client.Close()
		f.conns <- server
		_, _ = io.WriteString(client, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	}
	synctest.Wait()
	began := time.Now()
	close(f.broken)
	if err := <-result; !errors.Is(err, errListener) {
		t.Errorf("run returned %v", err)
	}
	if took := time.Since(began); took != ShutdownBudget {
		t.Errorf("stopping took %s, want the budget of %s", took, ShutdownBudget)
	}
	if stuck := tc.request || tc.job; waited == stuck {
		t.Errorf("waited for deliveries: %v, with a request or job still running: %v", waited, stuck)
	}
	f.want(t, "with work still running") // the database was not closed
	logs := f.logs.String()
	for _, want := range tc.logs {
		if !strings.Contains(logs, want) {
			t.Errorf("the log lacks %q:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, "job=quick") {
		t.Errorf("a job that ended is reported as running:\n%s", logs)
	}
	close(never)
	for _, j := range f.jobs {
		<-j.done
	}
	db.Close()
}

// holdDatabase starts jobs that keep the writer and every reader until release, and one whose
// prepared query waits for a free reader.
func holdDatabase(f *fakeProcess, db *store.DB, release chan struct{}) {
	var held sync.WaitGroup
	hold := func(*store.Queries) error { held.Done(); <-release; return nil }
	query := func() { _, _ = db.Read().MemberIDsByUWEmail(context.Background(), "ada@example.org") }
	query() // prepares it
	held.Add(1 + db.R.Stats().MaxOpenConnections)
	f.start("stuck", func() { _ = db.Write(context.Background(), hold) })
	for range db.R.Stats().MaxOpenConnections {
		f.start("stuck reader", func() { _ = db.ReadTx(context.Background(), hold) })
	}
	held.Wait()
	f.start("waiting reader", query)
}

// holdLog holds whoever logs message until release is closed.
type holdLog struct {
	slog.Handler
	message          string
	reached, release chan struct{}
}

func (h holdLog) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == h.message {
		close(h.reached)
		<-h.release
	}
	return h.Handler.Handle(ctx, r)
}

// A start that fails at the listener returns only once the jobs it started have ended. The Cloudflare
// sync isn't configured here, so its first run always logs that it skips the members: the test holds it there.
func TestFailedStartWaitsForItsJobs(t *testing.T) {
	// The first use starts a goroutine that never ends, which synctest would wait for.
	_, stop := signal.NotifyContext(t.Context(), syscall.SIGTERM)
	stop()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		h := holdLog{slog.NewTextHandler(io.Discard, nil), "Cloudflare members sync skipped: Not connected", make(chan struct{}), make(chan struct{})}
		result := make(chan error, 1)
		go func() {
			result <- serve(nil, env(map[string]string{
				"DB_PATH": filepath.Join(dir, "app.db"), "APP_URL": "https://example.test", "ADDR": "invalid-listen-address",
			}), slog.New(h))
		}()
		<-h.reached
		synctest.Wait()
		select {
		case err := <-result:
			t.Errorf("serve returned while its Cloudflare job ran: %v", err)
			close(h.release)
			return
		default:
		}
		close(h.release)
		if err := <-result; err == nil {
			t.Error("a start without a listener succeeded")
		}
	})
	// SQLite removes its -wal and -shm files when the last connection closes.
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name() != "app.db" {
		t.Fatalf("left in the folder: %v", files)
	}
}
