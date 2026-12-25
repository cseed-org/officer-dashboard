package notify

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAlertsDiscordDidNotTakeAreSentOnceItDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		status, body, posts := 500, "", 0
		var got []string
		a := NewAlerter("https://discord.test/hook", nil)
		a.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
			posts++
			raw, _ := io.ReadAll(r.Body)
			if status == 200 {
				got = append(got, string(raw))
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
		})
		ctx := context.Background()
		pass := func(d time.Duration) {
			time.Sleep(d)
			synctest.Wait()
		}
		a.Alert(ctx, "drive-revoked", "first")
		a.Alert(ctx, "drive-quota", "second")
		pass(3*time.Minute + time.Second)
		if posts > 4 {
			t.Errorf("a broken webhook was tried %d times in three minutes", posts)
		}
		status, body = 200, `{"id":"1"}`
		pass(time.Minute)
		if len(got) != 2 || !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "first") }) || !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "second") }) {
			t.Fatalf("sent %v", got)
		}
		pass(5 * time.Minute)
		if len(got) != 2 {
			t.Errorf("sent again: %v", got)
		}

		// Discord took this one without saying so: sending it again would repeat it.
		body = ""
		a.Alert(ctx, "drive-rate-limited", "third")
		pass(5 * time.Minute)
		if len(got) != 3 {
			t.Errorf("an accepted alert was repeated: %v", got)
		}
	})
}

func TestAnAlertIsGivenUpAfterAFewTries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		posts := 0
		a := NewAlerter("https://discord.test/hook", slog.New(slog.NewTextHandler(&logs, nil)))
		// Discord takes the post, and the answer is lost.
		a.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
			posts++
			return nil, errors.New("timeout")
		})
		a.Alert(context.Background(), "drive-revoked", "revoked")
		time.Sleep(time.Hour)
		synctest.Wait()
		if posts != 6 {
			t.Errorf("posted %d times", posts)
		}
		if strings.Count(logs.String(), "waiting for another try") != 1 || strings.Count(logs.String(), "given up") != 1 {
			t.Errorf("log: %s", logs.String())
		}
		a.SetURL("https://discord.test/new")
		time.Sleep(time.Hour)
		synctest.Wait()
		if posts != 6 {
			t.Error("a new webhook got an old alert")
		}
	})
}

type stopCase struct {
	during  bool // stop while a retry is being sent
	answers bool // and Discord answers within the time given
	status  int
	want    []string
}

// Stopping cancels the next try, waits for one that runs, and logs every alert it drops.
func TestStopEndsTheRetries(t *testing.T) {
	for name, tc := range map[string]stopCase{
		"between tries":         {want: []string{"given up: the server is stopping\" key=one", "given up: the server is stopping\" key=two"}},
		"during one, sent":      {during: true, answers: true, status: 200, want: []string{"given up: the server is stopping\" key=two"}},
		"during one, refused":   {during: true, answers: true, status: 500, want: []string{"\"ops alert given up\" key=one", "\"ops alert given up\" key=two"}},
		"during one, no answer": {during: true, status: 500, want: []string{"not confirmed before the server stopped\" key=one", "not confirmed before the server stopped\" key=two"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { stopDuringRetries(t, tc) })
		})
	}
}

func stopDuringRetries(t *testing.T, tc stopCase) {
	var logs bytes.Buffer
	var mu sync.Mutex
	posts, status := 0, 500
	var answer chan struct{} // nil: Discord answers at once
	set := func(s int, a chan struct{}) {
		mu.Lock()
		defer mu.Unlock()
		status, answer = s, a
	}
	sent := func() int {
		mu.Lock()
		defer mu.Unlock()
		return posts
	}
	a := NewAlerter("https://discord.test/hook", slog.New(slog.NewTextHandler(&logs, nil)))
	a.HTTP = &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		mu.Lock()
		posts++
		code, wait := status, answer
		mu.Unlock()
		if wait != nil {
			<-wait
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(`{"id":"1"}`)), Header: http.Header{}}, nil
	})}
	a.Alert(context.Background(), "one", "first")
	a.Alert(context.Background(), "two", "second")
	held := make(chan struct{})
	if tc.during {
		set(tc.status, held)
		time.Sleep(retryEvery)
		synctest.Wait()
	}
	ended := make(chan bool, 1)
	go func() { ended <- a.Stop(10 * time.Second) }()
	synctest.Wait()
	if tc.during {
		if len(ended) != 0 {
			t.Fatal("Stop did not wait for the retry")
		}
		if tc.answers {
			close(held)
		}
	}
	if got := <-ended; got != (!tc.during || tc.answers) {
		t.Errorf("Stop reported %v", got)
	}
	for _, want := range tc.want {
		if strings.Count(logs.String(), want) != 1 {
			t.Errorf("the log lacks %s:\n%s", want, logs.String())
		}
	}
	if tc.during && !tc.answers {
		close(held)
	}
	synctest.Wait()
	before := sent()
	time.Sleep(time.Hour)
	synctest.Wait()
	if n := sent() - before; n != 0 {
		t.Errorf("sent %d more after the stop", n)
	}
	// One raised later is tried once, and logged when Discord refuses it.
	set(500, nil)
	a.Alert(context.Background(), "three", "third")
	time.Sleep(time.Hour)
	if n := sent() - before; n != 1 || !strings.Contains(logs.String(), "given up: the server is stopping\" key=three") {
		t.Errorf("an alert after the stop: %d posts\n%s", n, logs.String())
	}
}

// A retry that failed has planned the next try, but hasn't ended yet when Stop comes. The test sets
// up that moment itself, since it lasts only from one lock to the next.
func TestStopLogsWhatAnEndingRetryLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		a := NewAlerter("https://discord.test/hook", slog.New(slog.NewTextHandler(&logs, nil)))
		ending := make(chan struct{})
		a.waiting = []waitingAlert{{id: "one", key: "one", msg: "first", since: time.Now()}}
		a.timer = time.AfterFunc(retryEvery, func() { t.Error("another try after the stop") })
		a.retried = ending
		ended := make(chan bool, 1)
		go func() { ended <- a.Stop(10 * time.Second) }()
		synctest.Wait()
		close(ending)
		if !<-ended {
			t.Error("Stop reported that the retry still ran")
		}
		if strings.Count(logs.String(), "given up: the server is stopping\" key=one") != 1 || len(a.waiting) != 0 {
			t.Errorf("%d alerts left, log:\n%s", len(a.waiting), logs.String())
		}
		time.Sleep(time.Hour)
	})
}
