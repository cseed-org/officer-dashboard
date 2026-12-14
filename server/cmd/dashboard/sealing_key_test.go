package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/store"
	"officerdashboard/internal/store/storetest"
)

// The token sealing key opens every stored Google token: it is read from a file only.
func TestTokenSealingKeyIsAcceptedOnlyAsAFile(t *testing.T) {
	dir := t.TempDir()
	var out, logs bytes.Buffer
	values := map[string]string{"TOKEN_SEALING_KEY": strings.Repeat("ab", 32), "DB_PATH": filepath.Join(dir, "app.db")}
	if code := run([]string{"migrate"}, env(values), &out, &logs); code != 1 || !strings.Contains(logs.String(), "TOKEN_SEALING_KEY_FILE") || strings.Contains(logs.String(), values["TOKEN_SEALING_KEY"]) {
		t.Fatalf("a raw key was accepted (exit %d): %s", code, logs.String())
	}
	key := filepath.Join(dir, "token-sealing-key")
	if err := os.WriteFile(key, []byte("not hex\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	if code := run([]string{"migrate"}, env(map[string]string{"TOKEN_SEALING_KEY_FILE": key, "DB_PATH": filepath.Join(dir, "app.db")}), &out, &logs); code != 1 || !strings.Contains(logs.String(), "64 hexadecimal digits") {
		t.Fatalf("a malformed key file was accepted (exit %d): %s", code, logs.String())
	}
}

// accept-sealing-key records the key in TOKEN_SEALING_KEY_FILE as the database's.
func TestAcceptSealingKeyRecordsTheFingerprint(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.db")
	db, err := storetest.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := db.Write(ctx, func(q *store.Queries) error { return q.SetSealingKeyFingerprint(ctx, "an-older-key", 1) }); err != nil {
		t.Fatal(err)
	}
	db.Close()
	hexKey := strings.Repeat("cd", 32)
	keyFile := filepath.Join(dir, "token-sealing-key")
	if err := os.WriteFile(keyFile, []byte(hexKey+"\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	var out, logs bytes.Buffer
	if code := run([]string{"accept-sealing-key", "--yes"}, env(map[string]string{"TOKEN_SEALING_KEY_FILE": keyFile, "DB_PATH": dbPath}), &out, &logs); code != 0 {
		t.Fatalf("exit %d: %s", code, logs.String())
	}
	if strings.Contains(out.String()+logs.String(), hexKey) || !strings.Contains(out.String(), "Recreate the dashboard container") {
		t.Fatalf("output: %s %s", out.String(), logs.String())
	}
	db, err = store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key, _ := calendar.ParseSealingKey(hexKey)
	if fp, err := db.Read().SealingKeyFingerprint(ctx); err != nil || fp != calendar.SealingKeyFingerprint(key) {
		t.Fatalf("fingerprint %q %v", fp, err)
	}
	if code := run([]string{"accept-sealing-key"}, env(map[string]string{"DB_PATH": dbPath}), &out, &logs); code != 1 {
		t.Fatal("accepted without a key")
	}
}
