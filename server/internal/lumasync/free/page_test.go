package free

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The fixtures are real public lu.ma pages, trimmed to their server-rendered data and with
// people's details removed.
func TestParseRealPages(t *testing.T) {
	open, err := Parse(fixture(t, "open.html"))
	if err != nil {
		t.Fatal(err)
	}
	if open.EventID != "evt-ys4jOrhHZ61KCEU" || *open.Registered != 211 || *open.Capacity != 250 || open.Registration != "open" || *open.ApprovalRequired {
		t.Fatalf("open %+v", open)
	}
	if !open.StartsAt.Equal(time.Date(2026, 12, 8, 2, 0, 0, 0, time.UTC)) || !open.EndsAt.Equal(time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC)) {
		t.Fatalf("times %v %v", open.StartsAt, open.EndsAt)
	}
	wait, err := Parse(fixture(t, "waitlist.html"))
	if err != nil {
		t.Fatal(err)
	}
	if *wait.Registered != 258 || *wait.Capacity != 258 || wait.Registration != "waitlist" || !*wait.ApprovalRequired {
		t.Fatalf("waitlist %+v", wait)
	}
}

// A page whose data moved or was cut off is an error, never a wrong number or a panic.
func TestParseBrokenPages(t *testing.T) {
	for _, name := range []string{"moved.html", "broken.html"} {
		if p, err := Parse(fixture(t, name)); !errors.Is(err, ErrNoData) {
			t.Errorf("%s: %+v %v", name, p, err)
		}
	}
	for _, html := range []string{"", "<html></html>", `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"initialData":{"kind":"calendar","data":{}}}}}</script>`} {
		if _, err := Parse([]byte(html)); !errors.Is(err, ErrNoData) {
			t.Errorf("%q: %v", html, err)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// On synctest's fake clock the gap is exact: a real one also measures how late each fetch started.
func TestReaderSendsAPlainUserAgentAndSpacesFetches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := fixture(t, "open.html")
		var agents []string
		var times []time.Time
		r := &Reader{MinGap: 50 * time.Millisecond, HTTP: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			agents = append(agents, req.Header.Get("User-Agent"))
			times = append(times, time.Now())
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(page))), Header: http.Header{}}, nil
		})}}
		for range 2 {
			if _, err := r.Read(t.Context(), "https://lu.ma/sample"); err != nil {
				t.Fatal(err)
			}
		}
		if gap := times[1].Sub(times[0]); agents[0] != UserAgent || gap != r.MinGap {
			t.Fatalf("agents %v gap %v", agents, gap)
		}
		for _, bad := range []string{"http://lu.ma/x", "https://example.com/x", "https://lu.ma:8443/x"} {
			if _, err := r.Read(t.Context(), bad); err == nil {
				t.Errorf("fetched %s", bad)
			}
		}
	})
}

func TestReaderWaitsForBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		body, writer := io.Pipe()
		page := string(fixture(t, "open.html"))
		r := &Reader{MinGap: time.Second, HTTP: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/third" {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(page))}, nil
			}
			if req.URL.Path != "/first" {
				t.Error("second fetch started while first body was open")
				return nil, errors.New("overlap")
			}
			return &http.Response{StatusCode: 200, Body: body}, nil
		})}}
		go func() { _, _ = r.Read(t.Context(), "https://lu.ma/first") }()
		synctest.Wait()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		if _, err := r.Read(ctx, "https://lu.ma/second"); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("waiting for first fetch: %v", err)
		}
		writer.Close()
		next, stop := context.WithTimeout(t.Context(), 2*time.Second)
		defer stop()
		if _, err := r.Read(next, "https://lu.ma/third"); err != nil {
			t.Errorf("fetch after cancellation and body close: %v", err)
		}
	})
}
