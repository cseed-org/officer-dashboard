package main

import (
	"bytes"
	"flag"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/managed"
)

// A key saved from the dashboard (a file in MANAGED_SECRETS_DIR) wins over the host's
// <KEY>_FILE and environment values; without it the host value is used. The host value
// stays known, since a removed key falls back to it.
func TestManagedFilesWinOverHostValues(t *testing.T) {
	dir := t.TempDir()
	hostFile := filepath.Join(dir, "host-bot-token")
	if err := os.WriteFile(hostFile, []byte("host-bot\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	managedDir := filepath.Join(dir, "app-managed")
	if err := os.Mkdir(managedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	host := map[string]string{
		"DISCORD_BOT_TOKEN_FILE": hostFile, "GOOGLE_OAUTH_CLIENT_ID": "host-client", "GOOGLE_DRIVE_FOLDER_ID": "legacy-root",
		"DISCORD_CLIENT_SECRET": "sign-in-secret", managed.EnvDir: managedDir, "DB_PATH": filepath.Join(dir, "d.db"),
	}
	load := func() settings {
		t.Helper()
		get, warnings, err := resolveSettings(env(host))
		if err != nil || len(warnings) != 0 {
			t.Fatalf("resolveSettings: %v %v", warnings, err)
		}
		s, err := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, get)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := load()
	if s.DiscordBotToken != "host-bot" || s.GoogleClientID != "host-client" || s.DriveRoot != "legacy-root" || s.ManagedDir != managedDir {
		t.Fatalf("host values not used when nothing is saved: %+v", s)
	}

	d := managed.Dir{Path: managedDir}
	if _, err := d.Write(map[string]string{managed.DiscordBotToken: "saved-bot", managed.GoogleClientID: "saved-client", managed.DriveRootFolderID: "saved-root"}); err != nil {
		t.Fatal(err)
	}
	// A file with a name outside the allow-list is ignored, even for a real setting.
	if err := os.WriteFile(filepath.Join(managedDir, "discord-client-secret"), []byte("hijack"), 0o400); err != nil {
		t.Fatal(err)
	}
	s = load()
	if s.DiscordBotToken != "saved-bot" || s.GoogleClientID != "saved-client" || s.DriveRoot != "saved-root" {
		t.Fatalf("saved values do not win: bot %q client %q root %q", s.DiscordBotToken, s.GoogleClientID, s.DriveRoot)
	}
	if s.DiscordSecret != "sign-in-secret" {
		t.Fatalf("the Discord sign-in secret was taken from the managed directory: %q", s.DiscordSecret)
	}
	if s.Host[managed.DiscordBotToken] != "host-bot" || s.Host[managed.GoogleClientID] != "host-client" || s.Host[managed.DriveRootFolderID] != "legacy-root" || s.Host[managed.DiscordWebhookURL] != "" {
		t.Fatalf("host values lost: %v", s.Host)
	}

	if _, err := d.Remove(managed.DiscordBotToken); err != nil {
		t.Fatal(err)
	}
	if s = load(); s.DiscordBotToken != "host-bot" {
		t.Fatalf("after removing the saved key: %q", s.DiscordBotToken)
	}

	// A plain environment (tests, development without the directory) is its own host.
	plain, err := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, env(map[string]string{"DISCORD_BOT_TOKEN": "env-bot", "DRIVE_ROOT_FOLDER_ID": "env-root"}))
	if err != nil || plain.Host[managed.DiscordBotToken] != "env-bot" || plain.Host[managed.DriveRootFolderID] != "env-root" || plain.ManagedDir != "" {
		t.Fatalf("plain environment: %+v %v", plain.Host, err)
	}
}

// A damaged managed file never stops the server an owner would use to replace it: it is
// reported and the host value is used.
func TestDamagedManagedFilesDoNotStopTheServer(t *testing.T) {
	dir := t.TempDir()
	managedDir := filepath.Join(dir, "app-managed")
	if err := os.Mkdir(managedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(managedDir, "discord-bot-token"), nil, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(managedDir, "google-service-account-json"), []byte("{not a key"), 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(managedDir, "drive-root-folder-id"), []byte("root-folder-1234"), 0o400); err != nil {
		t.Fatal(err)
	}
	host := env(map[string]string{"DISCORD_BOT_TOKEN": "host-bot", managed.EnvDir: managedDir, "DB_PATH": filepath.Join(dir, "d.db")})
	get, warnings, err := resolveSettings(host)
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "discord-bot-token") || strings.Contains(warnings[0], managedDir) {
		t.Fatalf("warnings %v, err %v", warnings, err)
	}
	s, err := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, get)
	if err != nil || s.DiscordBotToken != "host-bot" {
		t.Fatalf("fallback: %q %v", s.DiscordBotToken, err)
	}
	db, err := openDB(s.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var logs bytes.Buffer
	// The unparsable service account key came from the dashboard: a warning, not a failed start.
	if _, err := buildServer(s, db, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("a damaged saved key stopped the server: %v", err)
	}
	if !strings.Contains(logs.String(), "cannot be parsed") || strings.Contains(logs.String(), "not a key") {
		t.Fatalf("log: %s", logs.String())
	}
	// The same broken key in a host file still stops the start, as before.
	hostKey := filepath.Join(dir, "host-key")
	if err := os.WriteFile(hostKey, []byte("{not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	get, _, err = resolveSettings(env(map[string]string{"GOOGLE_SERVICE_ACCOUNT_JSON_FILE": hostKey, "DRIVE_ROOT_FOLDER_ID": "root-folder-1234", "DB_PATH": filepath.Join(dir, "d2.db")}))
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, get)
	db2, err := openDB(s2.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	if _, err := buildServer(s2, db2, slog.New(slog.NewTextHandler(&logs, nil))); err == nil {
		t.Fatal("a broken host key no longer stops the start")
	}
}

// With no managed directory (an install made before it existed) the server starts and says
// nothing about it; with one it cannot write, it starts and warns.
func TestServerStartsWithoutAWritableManagedDirectory(t *testing.T) {
	dir := t.TempDir()
	for label, managedDir := range map[string]string{"unset": "", "missing": filepath.Join(dir, "not-mounted")} {
		values := map[string]string{"DB_PATH": filepath.Join(dir, label+".db")}
		if managedDir != "" {
			values[managed.EnvDir] = managedDir
		}
		get, warnings, err := resolveSettings(env(values))
		if err != nil || len(warnings) != 0 {
			t.Fatalf("%s: %v %v", label, warnings, err)
		}
		s, _ := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, get)
		db, err := openDB(s.DBPath)
		if err != nil {
			t.Fatal(err)
		}
		var logs bytes.Buffer
		_, err = buildServer(s, db, slog.New(slog.NewTextHandler(&logs, nil)))
		db.Close()
		if err != nil {
			t.Fatalf("%s: the server did not start: %v", label, err)
		}
		if warned := strings.Contains(logs.String(), "keys cannot be saved"); warned != (managedDir != "") {
			t.Errorf("%s: warned=%v\n%s", label, warned, logs.String())
		}
		if _, err := os.Stat(filepath.Join(dir, "not-mounted")); !os.IsNotExist(err) {
			t.Fatalf("%s: the server created the managed directory", label)
		}
	}
}
