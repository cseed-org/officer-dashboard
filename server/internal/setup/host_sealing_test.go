package setup

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/setup/hostfiles"
)

func readSealingKey(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "secrets", "app", "token-sealing-key"))
	if err != nil {
		t.Fatalf("no token sealing key: %v", err)
	}
	key := strings.TrimSpace(string(raw))
	if b, err := hex.DecodeString(key); err != nil || len(b) != 32 {
		t.Fatalf("the token sealing key is not 32 random bytes in hex: %d chars", len(key))
	}
	return key
}

// `host` makes the token sealing key on a new install: in the read-only secrets/app (never
// in the directory the dashboard writes), owner 10001, mode 0400, named in dashboard.env.
// A re-run keeps it byte for byte.
func TestHostCreatesTheTokenSealingKeyOnce(t *testing.T) {
	dir, o := fullInstall(t)
	path := filepath.Join(dir, "secrets", "app", "token-sealing-key")
	key := readSealingKey(t, dir)
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0o400 {
		t.Fatalf("mode: %v %v", info, err)
	}
	if ids, _ := o.Owner(path); ids != hostfiles.AppIDs {
		t.Errorf("owner %+v, want %+v", ids, hostfiles.AppIDs)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "secrets", "app-managed")); len(entries) != 0 {
		t.Errorf("setup put files in the writable directory: %v", entries)
	}
	env, _ := os.ReadFile(filepath.Join(dir, "dashboard.env"))
	if !strings.Contains(string(env), "\nTOKEN_SEALING_KEY_FILE=/run/secrets/app/token-sealing-key\n") {
		t.Fatalf("dashboard.env does not name the key:\n%s", env)
	}
	if again := hostCmd(t, o, "", "--yes", "--deploy-dir", dir); again.code != 0 || !strings.Contains(again.stdout, "nothing to do") {
		t.Fatalf("second run: exit %d\n%s", again.code, again.stdout)
	}
	if readSealingKey(t, dir) != key {
		t.Fatal("a re-run replaced the key")
	}
}

// An install from before the key existed: a re-run adds the key file and its env line,
// and changes no other secret.
func TestHostAddsTheTokenSealingKeyToAnExistingInstall(t *testing.T) {
	dir, o := fullInstall(t)
	path := filepath.Join(dir, "secrets", "app", "token-sealing-key")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(dir, "dashboard.env")
	env, _ := os.ReadFile(envPath)
	without := strings.Replace(string(env), "TOKEN_SEALING_KEY_FILE=/run/secrets/app/token-sealing-key\n", "", 1)
	if without == string(env) {
		t.Fatal("the env line was not there to remove")
	}
	if err := os.WriteFile(envPath, []byte(without), 0o600); err != nil {
		t.Fatal(err)
	}
	before := tree(t, filepath.Join(dir, "secrets"), o)

	dry := hostCmd(t, o, "", "--dry-run", "--deploy-dir", dir)
	if dry.code != 0 || !strings.Contains(dry.stdout, "secrets/app/token-sealing-key") {
		t.Fatalf("dry run did not plan the key: exit %d\n%s\n%s", dry.code, dry.stdout, dry.stderr)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("a dry run created the key")
	}
	if r := hostCmd(t, o, "", "--yes", "--deploy-dir", dir); r.code != 0 || strings.Contains(r.stdout, "conflict") {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	readSealingKey(t, dir)
	if ids, _ := o.Owner(path); ids != hostfiles.AppIDs {
		t.Errorf("owner %+v, want %+v", ids, hostfiles.AppIDs)
	}
	env, _ = os.ReadFile(envPath)
	if !strings.Contains(string(env), "TOKEN_SEALING_KEY_FILE=/run/secrets/app/token-sealing-key") {
		t.Fatal("the env line was not added")
	}
	after := tree(t, filepath.Join(dir, "secrets"), o)
	for p, b := range before {
		if filepath.Base(p) == "app" {
			continue // its listing gained the key
		}
		if after[p] != b {
			t.Errorf("%s changed", p)
		}
	}
	if len(after) != len(before)+1 {
		t.Errorf("%d entries appeared, want only the key", len(after)-len(before))
	}
}

// The key is never rotated or replaced: every stored Google grant is sealed with it.
func TestHostNeverReplacesTheTokenSealingKey(t *testing.T) {
	dir, o := fullInstall(t)
	key := readSealingKey(t, dir)
	if r := hostCmd(t, o, `{"token-sealing-key":"`+strings.Repeat("ab", 32)+`"}`, "--yes", "--deploy-dir", dir, "--rotate", "token-sealing-key", "--secrets-stdin"); r.code == 0 || !strings.Contains(r.stderr, "never rotated") {
		t.Fatalf("--rotate: exit %d\n%s", r.code, r.stderr)
	}
	if r := hostCmd(t, o, `{"token-sealing-key":"`+strings.Repeat("ab", 32)+`"}`, "--yes", "--deploy-dir", dir, "--secrets-stdin"); r.code == 0 || !strings.Contains(r.stderr, "never replaced") ||
		!strings.Contains(r.stderr, "mv secrets/app/token-sealing-key secrets/app/token-sealing-key.replaced") {
		t.Fatalf("given over an existing key: exit %d\n%s", r.code, r.stderr)
	}
	// The same value again (a restore that brings the key it already has) is a no-op.
	if r := hostCmd(t, o, `{"token-sealing-key":"`+key+`"}`, "--yes", "--deploy-dir", dir, "--secrets-stdin"); r.code != 0 || !strings.Contains(r.stdout, "nothing to do") {
		t.Fatalf("the same key again: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if readSealingKey(t, dir) != key {
		t.Fatal("the key changed")
	}
	// A key brought from the old machine (after a restore) is accepted when none exists;
	// a malformed one is refused.
	if err := os.Remove(filepath.Join(dir, "secrets", "app", "token-sealing-key")); err != nil {
		t.Fatal(err)
	}
	if r := hostCmd(t, o, `{"token-sealing-key":"not-hex"}`, "--yes", "--deploy-dir", dir, "--secrets-stdin"); r.code == 0 || !strings.Contains(r.stderr, "64 hexadecimal digits") {
		t.Fatalf("malformed key: exit %d\n%s", r.code, r.stderr)
	}
	if r := hostCmd(t, o, `{"token-sealing-key":"`+key+`"}`, "--yes", "--deploy-dir", dir, "--secrets-stdin"); r.code != 0 {
		t.Fatalf("restored key: exit %d\n%s", r.code, r.stderr)
	}
	if readSealingKey(t, dir) != key {
		t.Fatal("the restored key was not written as given")
	}
}
