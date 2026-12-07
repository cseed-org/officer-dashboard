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
	"officerdashboard/internal/store"
	"strings"
	"testing"
)

func TestTrafficSecurityOptional(t *testing.T) {
	for _, tc := range []struct {
		name, dataset, failure string
		unavailable, wantError bool
	}{
		{name: "disabled", unavailable: true},
		{name: "settings authz", failure: "settings-authz", unavailable: true},
		{name: "authz", dataset: "firewallEventsAdaptiveGroups", failure: "authz", unavailable: true},
		{name: "enabled", dataset: "firewallEventsAdaptiveGroups"},
		{name: "by-time fallback", dataset: "firewallEventsAdaptiveByTimeGroups"},
		{name: "request failure", failure: "request", wantError: true},
		{name: "security real failure", dataset: "firewallEventsAdaptiveGroups", failure: "internal", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db, err := store.Open(t.TempDir() + "/traffic.db")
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
					if tc.failure == "settings-authz" {
						fmt.Fprint(w, `{"errors":[{"message":"settings denied","path":["viewer","zones",0,"settings"],"extensions":{"code":"authz"}}]}`)
						return
					}
					fmt.Fprintf(w, `{"data":{"viewer":{"zones":[{"settings":[{"firewallEventsAdaptiveGroups":{"enabled":%t},"firewallEventsAdaptiveByTimeGroups":{"enabled":%t}}]}]}}}`, tc.dataset == "firewallEventsAdaptiveGroups", tc.dataset == "firewallEventsAdaptiveByTimeGroups")
				case strings.Contains(query, "firewallEvents"):
					securityCalls++
					if tc.dataset == "" || !strings.Contains(query, tc.dataset+"(") {
						t.Error("queried a disabled security dataset")
					}
					if tc.failure != "" {
						fmt.Fprintf(w, `{"errors":[{"message":"security dataset denied","path":["viewer","zones",0,"firewallEventsAdaptiveGroups"],"extensions":{"code":%q}}]}`, tc.failure)
					} else {
						fmt.Fprintf(w, `{"data":{"viewer":{"zones":[{"%s":[{"count":7}]}]}}}`, tc.dataset)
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
			if (snapshot.SecurityEvents == "unavailable") != tc.unavailable {
				t.Fatalf("snapshot = %s", raw)
			}
			zone := snapshot.Viewer.Zones[0]
			if !strings.Contains(string(zone["httpRequestsAdaptiveGroups"]), `"count":100`) || !strings.Contains(string(zone["cached"]), `"count":75`) {
				t.Fatalf("missing traffic: %s", raw)
			}
			if !tc.unavailable && !strings.Contains(string(zone["firewallEventsAdaptiveGroups"]), `"count":7`) {
				t.Fatalf("missing security: %s", raw)
			}
			if tc.dataset == "" && securityCalls != 0 {
				t.Fatal("disabled dataset was queried")
			}
			if strings.Contains(logs.String(), "secret") {
				t.Fatal("credential logged")
			}
		})
	}
}
