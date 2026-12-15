package cfsync

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store/storetest"
	"strings"
	"testing"
)

func TestTrafficSecurityOptional(t *testing.T) {
	for _, tc := range []struct {
		name, dataset, failure, status string
		settings                       string
		wantError                      bool
	}{
		{name: "disabled", status: "unavailable"},
		// The shape cseed.co returned in production on v0.22.0.
		{name: "production shape disabled", settings: `{"firewallEventsAdaptiveGroups":{"enabled":false}}`, status: "unavailable"},
		{name: "settings authz", failure: "settings-authz", status: "error"},
		{name: "settings server failure", failure: "settings-500", status: "error"},
		{name: "settings rate limit", failure: "settings-429", status: "error"},
		{name: "settings network failure", failure: "settings-network", status: "error"},
		{name: "authz", dataset: "firewallEventsAdaptiveGroups", failure: "authz", status: "error"},
		{name: "enabled", dataset: "firewallEventsAdaptiveGroups", status: "available"},
		{name: "by-time only with several groups", dataset: "firewallEventsAdaptiveByTimeGroups", status: "unavailable"},
		{name: "request failure", failure: "request", wantError: true},
		{name: "security real failure", dataset: "firewallEventsAdaptiveGroups", failure: "internal", status: "error"},
		{name: "security server failure", dataset: "firewallEventsAdaptiveGroups", failure: "security-500", status: "error"},
		{name: "security rate limit", dataset: "firewallEventsAdaptiveGroups", failure: "security-429", status: "error"},
		{name: "security network failure", dataset: "firewallEventsAdaptiveGroups", failure: "security-network", status: "error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db, err := storetest.Open(t.TempDir() + "/traffic.db")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			securityCalls := 0
			fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Query string `json:"query"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				query := body.Query
				switch {
				case strings.Contains(query, "httpRequestsAdaptiveGroups"):
					if strings.Contains(query, "firewallEvents") {
						t.Error("traffic query must not include security datasets")
					}
					if tc.failure == "request" {
						fmt.Fprint(w, `{"errors":[{"message":"traffic dataset denied","path":["viewer","zones",0,"httpRequestsAdaptiveGroups"],"extensions":{"code":"authz"}},{"message":"second detail","path":["viewer"],"extensions":{"code":"other"}}]}`)
					} else {
						fmt.Fprint(w, `{"data":{"viewer":{"zones":[{"httpRequestsAdaptiveGroups":[{"count":100,"sum":{"edgeResponseBytes":2048}}],"cached":[{"count":75}]}]}}}`)
					}
				case strings.Contains(query, "settings"):
					if optionalHTTPFailure(w, r, tc.failure, "settings") {
						return
					}
					if tc.failure == "settings-authz" {
						fmt.Fprint(w, `{"errors":[{"message":"settings denied","path":["viewer","zones",0,"settings"],"extensions":{"code":"authz"}}]}`)
						return
					}
					settings := tc.settings
					if settings == "" {
						settings = fmt.Sprintf(`{"firewallEventsAdaptiveGroups":{"enabled":%t},"firewallEventsAdaptiveByTimeGroups":{"enabled":%t}}`, tc.dataset == "firewallEventsAdaptiveGroups", tc.dataset == "firewallEventsAdaptiveByTimeGroups")
					}
					fmt.Fprintf(w, `{"data":{"viewer":{"zones":[{"settings":%s}]}}}`, settings)
				case strings.Contains(query, "firewallEvents"):
					securityCalls++
					if optionalHTTPFailure(w, r, tc.failure, "security") {
						return
					}
					if tc.dataset == "" || !strings.Contains(query, tc.dataset+"(") {
						t.Error("queried a disabled security dataset")
					}
					if tc.failure != "" {
						fmt.Fprintf(w, `{"errors":[{"message":"security dataset denied","path":["viewer","zones",0,"firewallEventsAdaptiveGroups"],"extensions":{"code":%q}}]}`, tc.failure)
					} else {
						// Multiple time slices must never be mistaken for a whole-period count.
						groups := `[{"count":7}]`
						if tc.dataset == "firewallEventsAdaptiveByTimeGroups" {
							groups = `[{"count":7},{"count":11},{"count":32}]`
						}
						fmt.Fprintf(w, `{"data":{"viewer":{"zones":[{"%s":%s}]}}}`, tc.dataset, groups)
					}
				default:
					fmt.Fprint(w, `{"data":{"viewer":{"accounts":[{}]}}}`)
				}
			}))
			defer fake.Close()
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			client := cloudflare.New(cloudflare.Config{Token: "secret", AccountID: "account", ZoneID: "zone"})
			client.BaseURL = fake.URL
			client.Log = logger
			svc := &Service{Client: client, DB: db, Log: logger}
			err = svc.Run(ctx, nil)
			if (err != nil) != tc.wantError {
				t.Fatalf("Run error = %v", err)
			}
			last, message, err := db.Read().SyncStatus(ctx, "traffic-security")
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantError {
				if last != nil || message == "" {
					t.Fatalf("failed sync status = %v, %q", last, message)
				}
				if tc.failure == "request" {
					for _, want := range []string{"traffic dataset denied", "second detail", "httpRequestsAdaptiveGroups", `"code":"authz"`, `"path":`} {
						if !strings.Contains(logs.String(), want) {
							t.Errorf("log missing %q: %s", want, logs.String())
						}
					}
					if strings.Contains(message, "traffic dataset denied") {
						t.Error("raw error exposed in sync status")
					}
				}
				return
			}
			if last == nil || message != "" {
				t.Fatalf("successful sync status = %v, %q", last, message)
			}
			raw, err := db.Read().Snapshot(ctx, "traffic-security")
			if err != nil {
				t.Fatal(err)
			}
			var snapshot struct {
				SecurityEvents string `json:"securityEvents"`
				Viewer         struct {
					Zones []map[string]json.RawMessage `json:"zones"`
				} `json:"viewer"`
			}
			if err = json.Unmarshal(raw, &snapshot); err != nil {
				t.Fatal(err)
			}
			if snapshot.SecurityEvents != tc.status {
				t.Fatalf("snapshot = %s", raw)
			}
			zone := snapshot.Viewer.Zones[0]
			if !strings.Contains(string(zone["httpRequestsAdaptiveGroups"]), `"count":100`) || !strings.Contains(string(zone["cached"]), `"count":75`) {
				t.Fatalf("missing traffic: %s", raw)
			}
			if tc.status == "available" && !strings.Contains(string(zone["firewallEventsAdaptiveGroups"]), `"count":7`) {
				t.Fatalf("missing security: %s", raw)
			}
			if (tc.dataset == "" || tc.dataset == "firewallEventsAdaptiveByTimeGroups") && securityCalls != 0 {
				t.Fatal("disabled dataset was queried")
			}
			if tc.status != "error" && strings.Contains(logs.String(), "Cloudflare security events unavailable") {
				t.Errorf("unexpected warning: %s", logs.String())
			}
			if tc.status == "error" {
				if !strings.Contains(logs.String(), "Cloudflare security events unavailable") {
					t.Error("optional failure not logged")
				}
				if _, ok := zone["firewallEventsAdaptiveGroups"]; ok {
					t.Error("failed security counts retained")
				}
			}
			if strings.Contains(logs.String(), "secret") {
				t.Fatal("credential logged")
			}
		})
	}
}

// Simulate transport and HTTP failures on either optional query, after traffic succeeds.
func optionalHTTPFailure(w http.ResponseWriter, r *http.Request, failure, stage string) bool {
	switch failure {
	case stage + "-500":
		http.Error(w, "upstream unavailable", 500)
	case stage + "-429":
		http.Error(w, "rate limited", 429)
	case stage + "-network":
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	default:
		return false
	}
	return true
}
