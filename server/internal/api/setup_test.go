package api

import (
	"context"
	"encoding/json"
	"errors"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/backupstatus"
	"officerdashboard/internal/calendar"
	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/drivebackup"
	"officerdashboard/internal/files"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSetupStatusOwnerOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	expectStatus(t, "officer", e.get("/api/setup/status", e.officer()), 403)
	expectStatus(t, "director", e.get("/api/setup/status", e.director()), 403)
	expectStatus(t, "owner", e.get("/api/setup/status", e.as("user-leadership")), 200)
}

func TestSetupStatusSafeConfiguredAndConnectedMetadata(t *testing.T) {
	t.Parallel()
	e, _, _ := driveEnv(t)
	owner := connectDrive(t, e)
	r := e.get("/api/setup/status", owner)
	expectStatus(t, "connected owner", r, 200)
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("setup metadata must not be cached")
	}
	var body struct {
		Integrations []struct{ Key, State, Detail, Action, Docs string }
	}
	if err := json.Unmarshal([]byte(r.Raw), &body); err != nil {
		t.Fatal(err)
	}
	byKey := map[string]string{}
	for _, i := range body.Integrations {
		byKey[i.Key] = i.State
		if i.Docs != "https://github.com/cseed-org/officer-dashboard/blob/main/docs/configuration.md" || i.Detail == "" {
			t.Fatalf("incomplete entry: %s", i.Key)
		}
	}
	if len(byKey) != 10 || byKey["drive"] != "connected" || byKey["org-calendar"] != "missing" || byKey["sealing-key"] != "missing" { // this server has no token sealing key
		t.Fatalf("unexpected states: %v", byKey)
	}
	if !strings.Contains(string(r.Raw), "scripts/setup host --yes") {
		t.Fatal("the missing token sealing key does not name the command that adds it")
	}
	for _, forbidden := range []string{"synthetic-client-secret", "sealed_refresh", "sealed_access", "access_token", "refresh_token", "discord.com/api/webhooks/", "synthetic-refresh", "synthetic-access", "fake-access-token", "fake-refresh-token"} {
		if strings.Contains(string(r.Raw), forbidden) {
			t.Fatalf("setup response leaked %s", forbidden)
		}
	}
	if !strings.Contains(string(r.Raw), "Last export: no export yet") {
		t.Fatal("empty export history must be explicit")
	}
}

func TestSetupStatusConfigurationAndExportHistory(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config) {
		c.Setup = SetupConfig{BootstrapOwner: true, DiscordWebhook: true}
		c.Notifier = notify.NewDiscord("https://example.invalid/synthetic-webhook")
		c.Discord = auth.NewDiscord("synthetic-client", "synthetic-discord-value", "http://localhost/callback")
		c.DM = notify.NewDiscordBot("synthetic-bot-value")
		c.Mailer = &calendar.SMTP{Host: "smtp.invalid", Sender: "test@example.invalid", Password: "synthetic-smtp-value"}
		c.Cloudflare = &cfsync.Service{Client: cloudflare.New(cloudflare.Config{Token: "synthetic-cloudflare-value"})}
	})
	if err := backupstatus.Record(filepath.Dir(e.db.Path), testNow, true, true); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		return q.Exec(context.Background(), `INSERT INTO drive_export_state(path,sha256,exported_at) VALUES('event.json','synthetic-sha',1795550400000),('older.json','synthetic-sha',1795464000000);
   INSERT INTO cloudflare_sync_state(kind,last_success) VALUES('members',1795550400000);`)
	}); err != nil {
		t.Fatal(err)
	}
	r := e.get("/api/setup/status", e.as("user-leadership"))
	expectStatus(t, "configuration", r, 200)
	var body struct {
		Integrations []struct{ Key, State, Detail string }
	}
	if err := json.Unmarshal([]byte(r.Raw), &body); err != nil {
		t.Fatal(err)
	}
	for _, i := range body.Integrations {
		if i.Key != "drive" && i.Key != "org-calendar" && i.Key != "sealing-key" && i.State != "configured" {
			t.Fatalf("%s: %s", i.Key, i.State)
		}
		if i.Key == "drive" && !strings.Contains(i.Detail, "Last export: 2026-11-24T20:00:00Z") {
			t.Fatal("export timestamp not read")
		}
		if i.Key == "cloudflare" && strings.Contains(i.Detail, "Last sync: never") {
			t.Fatal("sync timestamp not read")
		}
	}
	for _, v := range []string{"synthetic-discord-value", "synthetic-bot-value", "synthetic-smtp-value", "synthetic-cloudflare-value", "https://example.invalid/synthetic-webhook"} {
		if strings.Contains(string(r.Raw), v) {
			t.Fatal("credential in response")
		}
	}
}

func TestSetupStatusBackupOutbox(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"absent", "empty", "pending", "unreadable"} {
		t.Run(state, func(t *testing.T) {
			e := newEnv(t)
			outbox := drivebackup.OutboxDir(e.db.Path)
			want := ""
			if state == "unreadable" {
				if err := os.WriteFile(outbox, []byte("synthetic obstruction"), 0600); err != nil {
					t.Fatal(err)
				}
				want = "Backups waiting to upload can't be read"
			} else if state != "absent" {
				if err := os.Mkdir(outbox, 0700); err != nil {
					t.Fatal(err)
				}
				want = ""
				// Temporary, rejected and unrelated files must not count as pending.
				for _, name := range []string{"dashboard-2026-11-22.db.gz.age.tmp", "dashboard-2026-11-22.db.gz.age.rejected", "dashboard-2026-11-22.db.gz.age", "synthetic-private-file"} {
					if err := os.WriteFile(filepath.Join(outbox, name), nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
				if state == "pending" {
					for i, name := range []string{"dashboard-2026-11.db.gz.age", "dashboard-2026-10.db.gz.age"} {
						path := filepath.Join(outbox, name)
						if err := os.WriteFile(path, []byte("synthetic ciphertext"), 0600); err != nil {
							t.Fatal(err)
						}
						stamp := time.Date(2026, 11, 24-i, 20, 0, 0, 0, time.UTC)
						if err := os.Chtimes(path, stamp, stamp); err != nil {
							t.Fatal(err)
						}
					}
					want = "A backup has been waiting to upload since 2026-11-23T20:00:00Z"
				}
			}
			r := e.mustOK(e.get("/api/setup/status", e.as("user-leadership")))
			for _, v := range r.list("integrations") {
				i := v.(map[string]any)
				if i["key"] == "drive" {
					detail := i["detail"].(string)
					if !strings.Contains(detail, want) || strings.Contains(detail, "Last verified backup upload") {
						t.Fatalf("backup status: %s", detail)
					}
					// Nothing waiting is nothing to say.
					if want == "" && (strings.Contains(detail, "utbox") || strings.Contains(detail, "waiting to upload")) {
						t.Fatalf("backup status mentions an empty outbox: %s", detail)
					}
					if strings.Contains(detail, filepath.Dir(e.db.Path)) || strings.Contains(detail, "synthetic-private-file") || strings.Contains(detail, "dashboard-2026") {
						t.Fatalf("backup status disclosed a path or filename: %s", detail)
					}
					return
				}
			}
			t.Fatal("Drive card missing")
		})
	}
}

func TestSetupIsAnAllowedLoginDestination(t *testing.T) {
	t.Parallel()
	if got := auth.SafeNext("/setup"); got != "/setup" {
		t.Fatalf("setup login destination: %s", got)
	}
}

func TestSetupOrgCalendarStatePrecedence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                             string
		connected, configured, syncError bool
		state, detail                    string
	}{
		{"missing configuration", false, false, false, "missing", "Add the Google OAuth client in Settings > Connections"},
		{"connected without configuration", true, false, false, "error", "Add it in Settings > Connections"},
		{"sync error without configuration", true, false, true, "error", "Add it in Settings > Connections"},
		{"connected and configured", true, true, false, "connected", "org@example.invalid"},
		{"sync error", true, true, true, "error", "Calendar sync needs attention"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, func(c *Config) {
				if tc.configured {
					c.Google = calendar.NewGoogle("synthetic-client", "synthetic-google-secret")
				}
			})
			if tc.connected {
				if err := e.db.Write(context.Background(), func(q *store.Queries) error {
					return q.SaveOrgGoogleAccount(context.Background(), store.OrgGoogleAccount{Subject: "synthetic-sub", Email: "org@example.invalid", SealedRefresh: "synthetic-sealed"})
				}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.syncError {
				e.srv.recordOrgSync(errors.New("synthetic sync failure"))
			}
			r := e.mustOK(e.get("/api/setup/status", e.as("user-leadership")))
			for _, v := range r.list("integrations") {
				item := v.(map[string]any)
				if item["key"] == "org-calendar" {
					if item["state"] != tc.state || !strings.Contains(item["detail"].(string), tc.detail) {
						t.Fatalf("unexpected org calendar state: %v", item)
					}
					return
				}
			}
			t.Fatal("org calendar card missing")
		})
	}
}

func TestSetupConnectedAccountsWithoutEmailHaveReadableLabels(t *testing.T) {
	t.Parallel()
	e, _, _ := driveEnv(t)
	owner := connectDrive(t, e)
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		if err := q.Exec(context.Background(), `UPDATE drive_google_account SET email=''`); err != nil {
			return err
		}
		return q.SaveOrgGoogleAccount(context.Background(), store.OrgGoogleAccount{Subject: "synthetic-org", SealedRefresh: "synthetic-sealed"})
	}); err != nil {
		t.Fatal(err)
	}
	r := e.mustOK(e.get("/api/setup/status", owner))
	for _, v := range r.list("integrations") {
		item := v.(map[string]any)
		if item["key"] == "drive" || item["key"] == "org-calendar" {
			if !strings.Contains(item["detail"].(string), "the connected Google account") || strings.Contains(item["detail"].(string), "<nil>") {
				t.Fatalf("unreadable account: %v", item)
			}
		}
	}
}

func TestSetupDriveCardReportsServiceAccountStorage(t *testing.T) {
	t.Parallel()
	e, fake, _ := driveEnv(t)
	_, acct := newServiceAccount(t)
	sa, err := files.NewDrive(acct, driveRootID, fake)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.cfg.Files.(*storeSwitch).fallback = sa
	r := e.get("/api/setup/status", e.as("user-leadership"))
	expectStatus(t, "owner", r, 200)
	var body struct {
		Integrations []struct{ Key, State, Detail string }
	}
	if err := json.Unmarshal([]byte(r.Raw), &body); err != nil {
		t.Fatal(err)
	}
	for _, i := range body.Integrations {
		if i.Key == "drive" {
			if i.State != "configured" || !strings.Contains(i.Detail, "service account") {
				t.Fatalf("service-account Drive card: %s %q", i.State, i.Detail)
			}
			if strings.Contains(string(r.Raw), "PRIVATE KEY") || strings.Contains(string(r.Raw), "gserviceaccount.com") {
				t.Fatal("setup response leaked service-account key material")
			}
			return
		}
	}
	t.Fatal("no drive entry")
}

func TestSetupDocsURLCanBeConfigured(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config) { c.Setup.DocsURL = "https://club.example.org/docs/configuration" })
	r := e.mustOK(e.get("/api/setup/status", e.as("user-leadership")))
	var body struct{ Integrations []struct{ Docs string } }
	if err := json.Unmarshal([]byte(r.Raw), &body); err != nil {
		t.Fatal(err)
	}
	for _, entry := range body.Integrations {
		if entry.Docs != "https://club.example.org/docs/configuration" {
			t.Fatalf("unexpected docs URL: %s", entry.Docs)
		}
	}
}

// The setup page's install steps come from what the dashboard knows by itself: its
// settings, its owners and the backup service's note in the data volume (PR 9).
func TestSetupStatusStepsFromWhatTheServerKnows(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	dir := filepath.Dir(e.db.Path)
	e.exec(`INSERT INTO backup_settings VALUES (1, 'hourly', 3, 'monthly')`)
	steps := func() map[string]map[string]any {
		t.Helper()
		r := e.mustOK(e.get("/api/setup/status", e.as("user-leadership")))
		out := map[string]map[string]any{}
		var order []string
		for _, v := range r.list("steps") {
			s := v.(map[string]any)
			out[s["key"].(string)] = s
			order = append(order, s["key"].(string))
			if s["command"] == "" || s["detail"] == "" || s["label"] == "" {
				t.Fatalf("incomplete step %v", s)
			}
			if strings.Contains(s["detail"].(string), dir) {
				t.Fatalf("step %s names a path", s["key"])
			}
		}
		if strings.Join(order, ",") != "settings,owner,notifications,backups,tokens,access-sync" {
			t.Fatalf("steps %v", order)
		}
		found := false
		for _, v := range r.list("integrations") {
			entry := v.(map[string]any)
			if entry["key"] == "d1-backups" {
				found = true
				// No status note yet (unknown) is not an alarm.
				want := map[string]string{"done": "configured", "todo": "error"}[out["backups"]["state"].(string)]
				if want == "" {
					want = "missing"
				}
				if entry["detail"] != out["backups"]["detail"] || entry["state"] != want {
					t.Fatal(entry)
				}
			}
		}
		if !found {
			t.Fatal("missing D1 backups")
		}
		return out
	}
	st := steps()
	if st["owner"]["state"] != "done" || st["backups"]["state"] != "unknown" || st["tokens"]["state"] != "unknown" {
		t.Fatalf("fresh: %v", st)
	}
	// The access sync is optional and not configured here: off, with where to read about it.
	if st["access-sync"]["state"] != "off" || !strings.Contains(st["access-sync"]["command"].(string), "scripts/setup apply") || !strings.Contains(st["access-sync"]["command"].(string), "--access-sync-token-file") {
		t.Fatalf("access sync: %v", st["access-sync"])
	}
	if st["tokens"]["command"] != "scripts/setup verify" {
		t.Fatalf("tokens: %v", st["tokens"])
	}
	for _, c := range []struct {
		name               string
		success            time.Time
		recipient          bool
		state, detail, cmd string
	}{
		{"no recipient", time.Time{}, false, "todo", "BACKUP_AGE_RECIPIENT is not set", "scripts/setup kit --age-recipient age1…"},
		{"never succeeded", time.Time{}, true, "todo", "No backup has succeeded yet", "scripts/setup verify"},
		{"too old", testNow.Add(-5 * time.Hour), true, "todo", "more than 3 hours ago", "scripts/setup verify"},
		{"recent", testNow.Add(-40 * time.Minute), true, "done", "The last backup succeeded 2026-10-31 17:20 UTC.", "scripts/setup verify"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_ = os.Remove(filepath.Join(dir, backupstatus.File))
			if !c.success.IsZero() {
				if err := backupstatus.Record(dir, c.success, true, true); err != nil {
					t.Fatal(err)
				}
			}
			if err := backupstatus.Record(dir, testNow.Add(-10*time.Minute), !c.success.IsZero() && c.success.After(testNow.Add(-10*time.Minute)), c.recipient); err != nil {
				t.Fatal(err)
			}
			b := steps()["backups"]
			if b["state"] != c.state || !strings.Contains(b["detail"].(string), c.detail) || b["command"] != c.cmd {
				t.Fatalf("%v", b)
			}
		})
	}
}
