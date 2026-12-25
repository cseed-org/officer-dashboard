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
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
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

// A request, a job and a delivery that never end share one deadline. The job that did end is not blamed.
func TestStopGivesUpAtTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		never := make(chan struct{})
		f := newFakeProcess(func(http.ResponseWriter, *http.Request) { <-never })
		f.bg.Go(func() { <-never })
		result := make(chan error, 1)
		go func() {
			result <- f.run(t.Context(), func(ctx context.Context) {
				f.start("stuck", func() { <-never })
				f.start("quick", func() { <-ctx.Done() })
			}, func() error { return f.http.Serve(f) })
		}()
		client, server := net.Pipe()
		defer client.Close()
		f.conns <- server
		_, _ = io.WriteString(client, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
		synctest.Wait()
		began := time.Now()
		close(f.broken)
		if err := <-result; !errors.Is(err, errListener) {
			t.Fatalf("run returned %v", err)
		}
		if took := time.Since(began); took != ShutdownBudget {
			t.Errorf("stopping took %s, want the budget of %s", took, ShutdownBudget)
		}
		f.want(t, "at the deadline", "database closed")
		logs := f.logs.String()
		for _, want := range []string{"requests still running", "job=stuck", "deliveries still running"} {
			if !strings.Contains(logs, want) {
				t.Errorf("the log lacks %q:\n%s", want, logs)
			}
		}
		if strings.Contains(logs, "job=quick") {
			t.Errorf("a job that ended is reported as running:\n%s", logs)
		}
		close(never)
	})
}

// A start that fails at the listener returns with the database closed: SQLite then removes its
// -wal and -shm files, and nothing writes to the folder any more.
func TestFailedStartLeavesNothingWriting(t *testing.T) {
	dir := t.TempDir()
	var out, logs bytes.Buffer
	if code := run([]string{"serve"}, env(map[string]string{
		"DB_PATH": filepath.Join(dir, "app.db"), "APP_URL": "https://example.test", "ADDR": "invalid-listen-address",
	}), &out, &logs); code != 1 {
		t.Fatalf("exit %d:\n%s", code, logs.String())
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name() != "app.db" {
		t.Fatalf("left in the folder: %v\n%s", files, logs.String())
	}
}
