package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/files"
	"officerdashboard/internal/files/drivefake"
)

func TestConnectDriveIgnoresTheStoredAccountWithoutAnOAuthClient(t *testing.T) {
	db := testDB(t)
	insertDriveAccount(t, db)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	account, _ := json.Marshal(map[string]string{
		"client_email": "synthetic@example.invalid",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	})
	fake := drivefake.New()
	for _, s := range []settings{{}, {GoogleClientID: "synthetic-client-id"}, {GoogleSecret: testClientSecret}} {
		s.DriveRoot = fake.RootID
		if _, err := connectDrive(context.Background(), s, db, fake); !errors.Is(err, files.ErrNotConnected) {
			t.Fatalf("without a service account: %v, want ErrNotConnected", err)
		}
		s.ServiceAccountJSON = string(account)
		drive, err := connectDrive(context.Background(), s, db, fake)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := drive.EnsureFolder(context.Background(), []string{"Backups"}); err != nil {
			t.Fatalf("the service account the uploader uses was not chosen: %v", err)
		}
	}
}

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
