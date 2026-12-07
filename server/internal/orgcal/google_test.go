package orgcal

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"officerdashboard/internal/calendar"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, h http.HandlerFunc) Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	g := calendar.NewGoogle("client", "secret", "callback")
	g.APIBase = s.URL
	return Client{g}
}

func TestInsertAndPatchCarrySendUpdatesAndIfMatch(t *testing.T) {
	var seen []string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+r.Header.Get("If-Match"))
		if r.Method == "PATCH" && r.Header.Get("If-Match") == "stale" {
			w.WriteHeader(412)
			_, _ = w.Write([]byte(`{"error":{"code":412,"errors":[{"reason":"conditionNotMet"}]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"stable","etag":"v2"}`))
	})
	ctx := context.Background()
	if e, err := c.Insert(ctx, "access", "org", Event{ID: "stable", Summary: "Test"}, SendAll); err != nil || e.ETag != "v2" {
		t.Fatal(e, err)
	}
	if _, err := c.Patch(ctx, "access", "org", "stable", "stale", Event{Summary: "Test"}, SendNone); !IsStatus(err, 412) || !IsReason(err, "conditionNotMet") {
		t.Fatal("412 not surfaced:", err)
	}
	want := []string{"POST /calendars/org/events?sendUpdates=all ", "PATCH /calendars/org/events/stable?sendUpdates=none stale"}
	if len(seen) != 2 || seen[0] != want[0] || seen[1] != want[1] {
		t.Fatalf("%q", seen)
	}
}

func TestPush401IsNotARevokedGrant(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		if r.URL.Path == "/calendars/org/events/watch" {
			_, _ = w.Write([]byte(`{"error":{"code":401,"message":"Unauthorized WebHook callback channel: https://x","errors":[{"reason":"push.webhookUrlUnauthorized"}]}}`))
		}
	})
	_, err := c.Watch(context.Background(), "access", "org", "id", "https://x/hook", "tok", time.Hour)
	if !IsReason(err, "push.webhookUrlUnauthorized") {
		t.Fatal("watch:", err)
	}
	if _, err := c.Get(context.Background(), "access", "org", "e"); err != calendar.ErrGoogleRevoked {
		t.Fatal("a plain 401 is a revoked grant:", err)
	}
}

func TestWatchSendsTTLAndParsesExpiration(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b["type"] != "web_hook" || b["token"] != "tok" || b["params"].(map[string]any)["ttl"] != "604800" {
			t.Error(b)
		}
		_, _ = w.Write([]byte(`{"resourceId":"res","expiration":"1700000000000"}`))
	})
	ch, err := c.Watch(context.Background(), "access", "org", "id", "https://x/hook", "tok", 7*24*time.Hour)
	if err != nil || ch.ResourceID != "res" || ch.ExpiresAt != 1700000000000 {
		t.Fatal(ch, err)
	}
}

func TestImportErrorDetail(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"message":"Invalid event. Authorization: Bearer header-secret\nSee access_token=query-secret","errors":[{"reason":"invalid","location":"event.id"},{"reason":"badRequest","location":"used-token"}]}}`))
	})
	err := c.Request(t.Context(), "used-token", "POST", "/events/import", nil, nil)
	if !IsStatus(err, 400) || !IsReason(err, "badRequest") {
		t.Fatal(err)
	}
	for _, want := range []string{"Invalid event", "invalid", "event.id", "badRequest"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatal(err)
		}
	}
	for _, secret := range []string{"used-token", "header-secret", "query-secret", "Authorization:"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatal("credential in error")
		}
	}
}
