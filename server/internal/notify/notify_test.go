package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiscordEmbedForAHeldSettlement(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		w.WriteHeader(204)
	}))
	defer srv.Close()
	NewDiscord(srv.URL).Notify(context.Background(), Event{
		Type: "request.held", RequestID: "r1", Number: "2027-0007", Title: "Arduino kits",
		AttemptedCents: Cents(12501), ApprovedCents: Cents(10000), Reason: "held for review by someone who can approve purchases",
	}, "https://app.example/requests/r1")
	if got["allowed_mentions"].(map[string]any)["parse"] == nil {
		t.Error("mentions must be disabled with an empty parse list")
	}
	embed := got["embeds"].([]any)[0].(map[string]any)
	if embed["description"] != "request.held" || !strings.HasPrefix(embed["title"].(string), "2027-0007") || embed["url"] != "https://app.example/requests/r1" {
		t.Errorf("embed %v", embed)
	}
	fields := map[string]string{}
	for _, f := range embed["fields"].([]any) {
		m := f.(map[string]any)
		fields[m["name"].(string)] = m["value"].(string)
	}
	if fields["Agent reported"] != "$125.01" || fields["Approved"] != "$100.00" || fields["reason"] != "held for review by someone who can approve purchases" {
		t.Errorf("fields %v", fields)
	}
	if _, ok := fields["Amount"]; ok {
		t.Error("absent amounts are skipped")
	}
}

func TestDeliveryFailuresNeverPanicOrPropagate(t *testing.T) {
	NewDiscord("http://127.0.0.1:1/unreachable").Notify(context.Background(), Event{Type: "request.status", Number: "n", Title: "t"}, "l")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	NewDiscord(srv.URL).Notify(context.Background(), Event{Type: "request.status", Number: "n", Title: "t"}, "l")
	Console{}.Notify(context.Background(), Event{Type: "request.submitted", Number: "n", Title: "t"}, "l")
}

func TestFieldsSkipBlankAndTruncate(t *testing.T) {
	f := Fields(Event{Requester: "  ", Comment: strings.Repeat("x", 2000), TotalCents: Cents(4050)})
	if len(f) != 2 || f[0].Name != "Amount" || f[0].Value != "$40.50" || len(f[1].Value) != 1024 {
		t.Errorf("fields %+v", f)
	}
}

func TestInviteDMRefusalExplainsServerMembership(t *testing.T) {
	for _, body := range []string{`{"code":50007,"message":"private"}`, `{"code":50278,"message":"private"}`, "private"} {
		hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, body)
		}))
		bot := NewDiscordBot("synthetic-private-token")
		bot.BaseURL = hook.URL
		err := bot.SendDM(context.Background(), "123", "private invite")
		hook.Close()
		if err == nil {
			t.Fatal("refused DM reported success")
		}
		if strings.Contains(body, "50278") {
			const want = "They're in the server but don't accept DMs from its members. Ask them to allow DMs from server members."
			if err.Error() != want {
				t.Errorf("50278: got %q, want %q", err, want)
			}
		}
		// What to do instead (copy the link) is the dashboard's to add, once (D-29).
		if strings.Contains(strings.ToLower(err.Error()), "copy the link") {
			t.Errorf("refusal repeats the dashboard's copy-the-link advice: %q", err)
		}
		for _, part := range []string{"server", "members"} {
			if !strings.Contains(strings.ToLower(err.Error()), part) {
				t.Errorf("missing advice %q", part)
			}
		}
		if strings.Contains(err.Error(), "private") {
			t.Fatal("exposed private data")
		}
	}
}

func TestWebhookConfirmationAndRedaction(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		ok     bool
	}{
		{200, `{"id":"123"}`, true}, {200, `{"token":"sentinel"}`, false}, {204, "", false}, {429, "sentinel", false}, {302, "sentinel", false},
	} {
		hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("wait") != "true" || r.URL.Query().Get("thread_id") != "123" {
				t.Error("lost webhook query settings")
			}
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		}))
		err := PostContent(context.Background(), hook.Client(), hook.URL+"/sentinel?thread_id=123", "test")
		hook.Close()
		if (err == nil) != tc.ok {
			t.Fatalf("HTTP %d: unexpected confirmation result", tc.status)
		}
		if err != nil && strings.Contains(err.Error(), "sentinel") {
			t.Fatal("webhook secret in error")
		}
	}
}
