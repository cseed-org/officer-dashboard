package main

import (
	"bytes"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/managed"
)

// fileSettings is resolveSettings without the warnings.
func fileSettings(getenv func(string) string) (func(string) string, error) {
	resolved, _, err := resolveSettings(getenv)
	return resolved, err
}

func TestSystemdServeResolvesFileSecrets(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "oauth-secret")
	if err := os.WriteFile(secret, []byte("synthetic-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"DISCORD_CLIENT_ID": "test-client", "DISCORD_CLIENT_SECRET_FILE": secret, "DB_PATH": filepath.Join(dir, "app.db"), "APP_URL": "https://example.test", "ADDR": "invalid-listen-address"}
	var out, logs bytes.Buffer
	// The real systemd entry point builds OAuth configuration and then fails at listen.
	if code := run([]string{"serve"}, env(values), &out, &logs); code != 1 {
		t.Fatalf("unexpected exit %d", code)
	}
	if strings.Contains(logs.String(), "Discord sign-in is not configured") || !strings.Contains(logs.String(), "missing port") {
		t.Fatalf("serve did not wire file OAuth: %s", logs.String())
	}
	if os.Getenv("DISCORD_CLIENT_SECRET") == "synthetic-secret" {
		t.Fatal("secret exported")
	}
	for _, value := range []string{"", "direct-conflict"} {
		values["DISCORD_CLIENT_SECRET"] = value
		values["DISCORD_CLIENT_SECRET_FILE"] = filepath.Join(dir, "missing")
		logs.Reset()
		if code := run([]string{"serve"}, env(values), &out, &logs); code != 1 || !strings.Contains(logs.String(), "secret file configuration") {
			t.Fatalf("invalid file sources accepted: %s", logs.String())
		}
	}
}

func TestAllApplicationFileCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(path, []byte("test-value\n"), 0600)
	for _, key := range []string{"DISCORD_CLIENT_SECRET", "DISCORD_WEBHOOK_URL", "DISCORD_BOT_TOKEN", "SMTP_USERNAME", "SMTP_PASSWORD", "GOOGLE_OAUTH_CLIENT_SECRET", "CLOUDFLARE_API_TOKEN", "GOOGLE_SERVICE_ACCOUNT_JSON", "DEV_AUTH_KEY"} {
		get, err := fileSettings(env(map[string]string{key + "_FILE": path}))
		if err != nil || get(key) != "test-value" {
			t.Fatalf("%s: %v", key, err)
		}
	}
}

func TestServiceAccountKeyIsAcceptedOnlyAsAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sa.json")
	os.WriteFile(path, []byte(`{"client_email":"synthetic@example.iam.gserviceaccount.com"}`), 0600)
	if get, err := fileSettings(env(map[string]string{"GOOGLE_SERVICE_ACCOUNT_JSON_FILE": path})); err != nil || !strings.Contains(get("GOOGLE_SERVICE_ACCOUNT_JSON"), "synthetic@") {
		t.Fatalf("file form refused: %v", err)
	}
	_, err := fileSettings(env(map[string]string{"GOOGLE_SERVICE_ACCOUNT_JSON": `{"private_key":"synthetic"}`}))
	if err == nil || !strings.Contains(err.Error(), "GOOGLE_SERVICE_ACCOUNT_JSON_FILE") || strings.Contains(err.Error(), "synthetic") {
		t.Fatalf("direct value: %v", err)
	}
	var out, logs bytes.Buffer
	if code := run([]string{"serve"}, env(map[string]string{"GOOGLE_SERVICE_ACCOUNT_JSON": `{"private_key":"synthetic"}`}), &out, &logs); code != 1 ||
		!strings.Contains(logs.String(), "GOOGLE_SERVICE_ACCOUNT_JSON_FILE") || strings.Contains(logs.String(), "private_key") {
		t.Fatalf("serve with a direct key: exit %d, %s", code, logs.String())
	}
}

// A setting still given only under its old name stops every command that reads the settings,
// before the database is opened: `migrate` too, which an update runs on a copy before it
// switches versions. A folder saved in Settings does not hide it, since the host's own value
// is what a removed one falls back to.
func TestRenamedSettingsStopTheStart(t *testing.T) {
	const (
		oldOwner, newOwner = "BOOTSTRAP_DIRECTOR_DISCORD_ID", "BOOTSTRAP_OWNER_DISCORD_ID"
		oldRoot, newRoot   = "GOOGLE_DRIVE_FOLDER_ID", "DRIVE_ROOT_FOLDER_ID"
		id                 = "123456789012345679"
		ownerMsg           = oldOwner + " is now named " + newOwner + "."
		rootMsg            = oldRoot + " is now named " + newRoot + "."
		fix                = " Rename it in the settings file (dashboard.env, or /etc/officer-dashboard/env under systemd) and keep the value.\n"
	)
	managedDir := t.TempDir()
	if _, err := (managed.Dir{Path: managedDir}).Write(map[string]string{managed.DriveRootFolderID: "saved-root"}); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		values map[string]string
		want   string // "" starts
	}{
		"old owner":                      {map[string]string{oldOwner: id}, ownerMsg + fix},
		"old folder":                     {map[string]string{oldRoot: "root"}, rootMsg + fix},
		"both old names":                 {map[string]string{oldOwner: id, oldRoot: "root"}, ownerMsg + " " + rootMsg + fix},
		"old folder, new one empty":      {map[string]string{oldRoot: "root", newRoot: " "}, rootMsg + fix},
		"old folder, one saved":          {map[string]string{oldRoot: "root", managed.EnvDir: managedDir}, rootMsg + fix},
		"new names":                      {map[string]string{newOwner: id, newRoot: "root"}, ""},
		"both spellings: the new counts": {map[string]string{newOwner: id, oldOwner: "1", newRoot: "root", oldRoot: "other"}, ""},
		"old names set but empty":        {map[string]string{oldOwner: "", oldRoot: " "}, ""},
	} {
		for _, cmd := range []string{"serve", "migrate"} {
			t.Run(name+"/"+cmd, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "app.db")
				values := maps.Clone(tc.values)
				values["DB_PATH"], values["APP_URL"], values["ADDR"] = path, "https://example.test", "invalid-listen-address" // serve ends there
				var out, logs bytes.Buffer
				code := run([]string{cmd}, env(values), &out, &logs)
				_, err := os.Stat(path)
				if tc.want == "" {
					if err != nil || strings.Contains(logs.String(), "is now named") || (code == 0) != (cmd == "migrate") {
						t.Fatalf("exit %d, database %v:\n%s", code, err, logs.String())
					}
				} else if code != 1 || logs.String() != tc.want || !os.IsNotExist(err) {
					t.Fatalf("exit %d, database %v:\n%s", code, err, logs.String())
				}
			})
		}
	}
	s, err := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, env(map[string]string{newOwner: id, oldOwner: "1", newRoot: "root", oldRoot: "other"}))
	if err != nil || s.BootstrapDirector != id || s.DriveRoot != "root" {
		t.Fatalf("owner %q, folder %q, %v", s.BootstrapDirector, s.DriveRoot, err)
	}
}
