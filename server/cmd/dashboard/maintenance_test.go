package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMaintenanceCommandsNeverCreateADatabase(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "token-sealing-key")
	if err := os.WriteFile(keyFile, []byte(strings.Repeat("cd", 32)+"\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"accept-sealing-key", "--yes"},
		{"provision-leadership", "--owner", "--discord-id", "123456789012345678"},
	} {
		dir := filepath.Join(t.TempDir(), "mistyped")
		path := filepath.Join(dir, "dashboard.db")
		var out, logs bytes.Buffer
		code := run(args, env(map[string]string{"DB_PATH": path, "TOKEN_SEALING_KEY_FILE": keyFile}), &out, &logs)
		if _, err := os.Stat(dir); code != 1 || !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: exit %d, created: %t", args[0], code, err == nil)
		}
		if !strings.Contains(logs.String(), "there is no database at "+path) {
			t.Errorf("%s: %s", args[0], logs.String())
		}
	}
}

func TestVerifyDiscordSaysWhenTheMessageSettingsCannotBeRead(t *testing.T) {
	sent := 0
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent++
		fmt.Fprint(w, `{"id":"receipt"}`)
	}))
	defer hook.Close()
	var out, logs bytes.Buffer
	config := env(map[string]string{"DB_PATH": filepath.Join(t.TempDir(), "missing.db"), "DISCORD_WEBHOOK_URL": hook.URL})
	if code := run([]string{"verify-discord"}, config, &out, &logs); code != 0 || sent != 2 {
		t.Fatalf("exit %d, %d tests sent: %s", code, sent, logs.String())
	}
	if logs.String() != "message settings could not be read; muted messages are tested too\n" {
		t.Fatalf("stderr %q", logs.String())
	}
}
