package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
