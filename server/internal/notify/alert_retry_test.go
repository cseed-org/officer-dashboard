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
