package cfsync

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
	"officerdashboard/internal/store/storetest"
	"strings"
	"testing"
)

func TestPullIdempotentAndFailureRetainsMirror(t *testing.T) {
	ctx := context.Background()
	db, err := storetest.Open(t.TempDir() + "/sync.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fail := false
	calls := 0
	count := 1001
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("unexpected request %s %s (auth %q)", r.Method, r.URL.Path, r.Header.Get("Authorization"))
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		calls++
		var body struct {
			SQL    string   `json:"sql"`
			Params []string `json:"params"`
			Query  string   `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if !strings.HasSuffix(r.URL.Path, "graphql") && len(body.Params) == 0 {
			t.Errorf("D1 query without params: %q", body.SQL)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if strings.HasSuffix(r.URL.Path, "graphql") {
			if strings.Contains(body.Query, "settings") {
				_, _ = w.Write([]byte(`{"data":{"viewer":{"zones":[{"settings":{"firewallEventsAdaptiveGroups":{"enabled":false}}}]}}}`))
				return
			}
			if strings.Contains(body.Query, "httpRequestsAdaptiveGroups") {
				_, _ = w.Write([]byte(`{"data":{"viewer":{"zones":[{"httpRequestsAdaptiveGroups":[{"count":25}]}]}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"viewer":{"accounts":[{"rumPageloadEventsAdaptiveGroups":[{"count":25,"sum":{"visits":12}}]}]}}}`))
			return
		}
		if fail && strings.Contains(body.SQL, "Membership_submissions") {
			http.Error(w, "no", 500)
			return
		}
		rows := []any{}
		if strings.Contains(body.SQL, "Member_discord") {
			if body.Params[0] == "" {
				rows = append(rows, cloudflare.DiscordAccount{ID: "100000000000000061", PersonID: "p0001", Username: "one"})
			}
		} else if strings.Contains(body.SQL, "People") {
			for i := 1; i <= count; i++ {
				id := fmt.Sprintf("p%04d", i)
				if id > body.Params[0] && len(rows) < 250 {
					rows = append(rows, cloudflare.Person{ID: id, FirstName: "Member", LastName: id, JoinDate: "2026-10-31"})
				}
			}
		} else {
			if body.Params[0] == "" {
				rows = append(rows, cloudflare.Submission{ID: "s1", PersonID: "p0001", Payload: `{"ok":true}`, ReceivedAt: "2026-10-31"})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []any{map[string]any{"success": true, "results": rows}}})
	})
	client := cloudflare.New(cloudflare.Config{Token: "secret", AccountID: "account", ZoneID: "zone", DatabaseID: "db"})
	// Serve the fake API in-process rather than on a loopback port: anything else on the
	// machine that connects to a listening port (health checks, port probes) would
	// otherwise reach the handler and break the exact request count below.
	client.BaseURL = "http://cloudflare.test"
	client.HTTP = &http.Client{Transport: handlerTransport{fake}}
	svc := &Service{Client: client, DB: db}
	for i := 0; i < 2; i++ {
		if err = svc.Run(ctx, nil); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 24 {
		t.Fatalf("expected 5 people pages + 1 submission page + 1 Discord page + 5 analytics/settings calls per run, got %d", calls)
	}
	items, total, err := db.Read().Members(ctx, store.MemberFilter{Limit: 50})
	if err != nil || total != 1001 || len(items) != 50 {
		t.Fatalf("page=%d total=%d err=%v", len(items), total, err)
	}
	for table, want := range map[string]int{"members_mirror": 1001, "members_submissions_mirror": 1, "member_discord": 1, "cloudflare_snapshots": 4} {
		var n int
		_ = db.R.QueryRow("SELECT count(*) FROM " + table).Scan(&n)
		if n != want {
			t.Errorf("%s=%d want %d", table, n, want)
		}
	}
	// A partial pull must not delete any of the previous mirror.
	fail = true
	count = 1
	if err = svc.Run(ctx, nil); err == nil {
		t.Fatal("expected upstream failure")
	}
	_, total, _ = db.Read().Members(ctx, store.MemberFilter{Limit: 1})
	if total != 1001 {
		t.Fatal("failed pull replaced mirror")
	}
	last, msg, err := db.Read().SyncStatus(ctx, "members")
	if err != nil || last == nil || msg == "" {
		t.Fatal("last success/error not retained")
	}
	fail = false
	if err = svc.Run(ctx, nil); err != nil {
		t.Fatal(err)
	}
	_, total, _ = db.Read().Members(ctx, store.MemberFilter{Limit: 1})
	if total != 1 {
		t.Fatal("source deletions not mirrored")
	}
}

// handlerTransport answers requests by calling the handler directly, with no listener.
type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, r)
	return rec.Result(), nil
}

func TestMissingConfigDoesNotCallHTTP(t *testing.T) {
	db, err := storetest.Open(t.TempDir() + "/skip.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client := cloudflare.New(cloudflare.Config{})
	client.BaseURL = "http://127.0.0.1:1"
	svc := &Service{Client: client, DB: db}
	if err = svc.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if !svc.Lock() {
		t.Fatal("lock not released")
	}
	if err = svc.Run(context.Background(), nil); err != ErrBusy {
		t.Fatalf("want busy got %v", err)
	}
	svc.Unlock()
}

// A guest who joins the club takes their event history with them at the next sync, in the
// same transaction as the new member list.
func TestSyncMovesAttendeeHistoryToNewMembers(t *testing.T) {
	ctx := context.Background()
	db, err := storetest.Open(t.TempDir() + "/join.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	people := []cloudflare.Person{}
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			SQL    string   `json:"sql"`
			Params []string `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		rows := []any{}
		if strings.Contains(body.SQL, "People") && body.Params[0] == "" {
			for _, p := range people {
				rows = append(rows, p)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []any{map[string]any{"success": true, "results": rows}}})
	})
	client := cloudflare.New(cloudflare.Config{Token: "secret", AccountID: "account", DatabaseID: "db"})
	client.BaseURL = "http://cloudflare.test"
	client.HTTP = &http.Client{Transport: handlerTransport{fake}}
	svc := &Service{Client: client, DB: db}
	if err := db.Write(ctx, func(q *store.Queries) error {
		if err := q.InsertEvent(ctx, store.Event{ID: "ev", Name: "Demo day", StartsAt: "2026-10-29T18:00:00-07:00", Status: "published"}); err != nil {
			return err
		}
		_, err := q.AttachGuests(ctx, "ev", []store.GuestIn{{Email: "lena@mail.example"}, {Email: "other@mail.example"}}, store.GuestSource{Kind: store.SourceCSV}, 1)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	owners := func() string {
		var s string
		if err := db.R.QueryRow(`SELECT (SELECT group_concat(coalesce(member_id, 'attendee'), ' ') FROM (SELECT member_id FROM event_guests ORDER BY email)) || ', ' || (SELECT count(*) FROM attendees)`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	_ = svc.Run(ctx, nil)
	if got := owners(); got != "attendee attendee, 2" {
		t.Fatalf("before joining: %s", got)
	}
	email := "Lena@Mail.example"
	people = append(people, cloudflare.Person{ID: "m-lena", FirstName: "Lena", LastName: "Torres", JoinDate: "2026-10-30", PersonalEmail: &email})
	for range 2 { // the refill of the mirror must not undo it
		_ = svc.Run(ctx, nil)
		if got := owners(); got != "m-lena attendee, 1" {
			t.Fatalf("after joining: %s", got)
		}
	}
}
