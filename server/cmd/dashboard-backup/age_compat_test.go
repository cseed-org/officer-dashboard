//go:build linux

package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

// testdata/age-v1.3.2 holds a backup sealed the way encrypt does, with filippo.io/age
// v1.3.2 (the version before the 1.4.0 bump), and the throwaway test key that opens it.
const age132Plaintext = "officer-dashboard backup written with filippo.io/age v1.3.2\n"

// ageCLI is $AGE_CLI (CI installs the age command at the version in go.mod), else `age`
// on PATH, else "" (only the library checks run).
func ageCLI(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("AGE_CLI"); p != "" {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("AGE_CLI is %s, which does not exist", p)
		}
		return p
	}
	p, _ := exec.LookPath("age")
	return p
}

// cliRestore runs `age -d -i identity file | gzip -d`, as the restore docs do. Only stdout
// is the backup: age 1.4.0 and later also warn on stderr that X25519 is not post-quantum.
func cliRestore(t *testing.T, cli, identity, file string) string {
	t.Helper()
	cmd := exec.Command(cli, "-d", "-i", identity, file)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("age -d: %v: %s", err, stderr.String())
	}
	return gunzip(t, bytes.NewReader(out))
}

func gunzip(t *testing.T, r io.Reader) string {
	t.Helper()
	z, err := gzip.NewReader(r)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return string(plain)
}

// age132Identity writes the fixture key to a clean LF file (a Windows checkout may add CR).
func age132Identity(t *testing.T) (*age.X25519Identity, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "age-v1.3.2", "identity.txt"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := age.ParseX25519Identity(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "identity.txt")
	if err := os.WriteFile(path, []byte(id.String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return id, path
}

// Backups already written by production (age v1.3.2) must still restore after the bump.
func TestBackupFromAge132StillDecrypts(t *testing.T) {
	id, idPath := age132Identity(t)
	backup := filepath.Join("testdata", "age-v1.3.2", "backup.db.gz.age")
	sealed, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := age.Decrypt(bytes.NewReader(sealed), id)
	if err != nil {
		t.Fatalf("the age library no longer opens a v1.3.2 backup: %v", err)
	}
	if got := gunzip(t, plain); got != age132Plaintext {
		t.Fatalf("library restore = %q", got)
	}
	cli := ageCLI(t)
	if cli == "" {
		t.Skip("the age CLI half needs AGE_CLI or age on PATH")
	}
	if got := cliRestore(t, cli, idPath, backup); got != age132Plaintext {
		t.Fatalf("age -d restore = %q", got)
	}
}

// A backup encrypt writes now must restore with the age command the restore docs use.
func TestNewBackupDecryptsWithTheAgeCLI(t *testing.T) {
	cli := ageCLI(t)
	if cli == "" {
		t.Skip("needs the age CLI (set AGE_CLI, as CI does, or put age on PATH)")
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BACKUP_AGE_RECIPIENT", id.Recipient().String())
	dir := t.TempDir()
	source, target, idPath := filepath.Join(dir, "db"), filepath.Join(dir, "db.gz.age"), filepath.Join(dir, "key")
	const want = "a new backup"
	if err := os.WriteFile(source, []byte(want), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(idPath, []byte(id.String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := encrypt(source, target); err != nil {
		t.Fatal(err)
	}
	if got := cliRestore(t, cli, idPath, target); got != want {
		t.Fatalf("age -d restore = %q", got)
	}
}

// Review F-1 of #234: age-keygen on age 1.4 and later makes a post-quantum key by default.
// A backup refuses its age1pq1… recipient with the cause and the fix, and writes nothing.
func TestPostQuantumRecipientIsRefusedWithTheFix(t *testing.T) {
	pq, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BACKUP_AGE_RECIPIENT", pq.Recipient().String())
	dir := t.TempDir()
	source, target := filepath.Join(dir, "db"), filepath.Join(dir, "db.gz.age")
	if err := os.WriteFile(source, []byte("a backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = encrypt(source, target)
	if err == nil {
		t.Fatal("encrypted to a post-quantum recipient")
	}
	shown := sanitize(err, io.Discard)
	for _, want := range []string{"post-quantum", "age-keygen -pq=false", "age 1.3 or older"} {
		if !strings.Contains(shown, want) {
			t.Errorf("%q does not say %q", shown, want)
		}
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("a file was written: %v", err)
	}
	if recipientSet() {
		t.Error("a post-quantum recipient counts as set")
	}
}
