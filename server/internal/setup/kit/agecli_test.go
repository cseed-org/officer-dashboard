package kit

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"

	"officerdashboard/internal/setup/kit/kittest"
)

// ageCLI is the real age command: $AGE_CLI (the CI go job installs filippo.io/age/cmd/age
// at the version in go.mod and sets it), else `age` on PATH. With AGE_CLI set, a missing
// binary fails the test instead of skipping it.
func ageCLI(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("AGE_CLI"); p != "" {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("AGE_CLI is %s, which does not exist", p)
		}
		return p
	}
	p, err := exec.LookPath("age")
	if err != nil {
		t.Skip("needs the age CLI (set AGE_CLI, as CI does, or put age on PATH)")
	}
	return p
}

// Review F-1 of #133, against the real tool a restore uses: CheckTyped accepts a saved
// copy exactly when `age -d -i` decrypts a backup with it.
func TestCheckTypedAgreesWithTheAgeCLI(t *testing.T) {
	cli := ageCLI(t)
	k := newKey(t)
	dir := t.TempDir()
	r, err := age.ParseX25519Recipient(k.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	var sealed bytes.Buffer
	w, err := age.Encrypt(&sealed, r)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("a backup"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	msg := filepath.Join(dir, "backup.age")
	if err := os.WriteFile(msg, sealed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	for i, sh := range kittest.SavedShapes(k.Private()) {
		t.Run(sh.Name, func(t *testing.T) {
			id := filepath.Join(dir, "id"+string(rune('a'+i)))
			if err := os.WriteFile(id, []byte(sh.File), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(cli, "-d", "-i", id, msg).CombinedOutput()
			ageOK := err == nil && string(out) == "a backup"
			if ageOK != sh.AgeOK {
				t.Fatalf("age -d -i: ok=%v, the shape table says %v", ageOK, sh.AgeOK)
			}
			_, kerr := CheckTyped([]byte(kittest.FirstLine(sh.File)), k.Recipient())
			if (kerr == nil) != ageOK {
				t.Fatalf("CheckTyped accepts=%v but age reads it=%v (%v)", kerr == nil, ageOK, kerr)
			}
		})
	}
}

// Review F-6 of #133: the armored check, pasted into `age -d -i <key file>` on standard
// input, prints the code.
func TestChallengeDecryptsWithTheAgeCLI(t *testing.T) {
	cli := ageCLI(t)
	k := newKey(t)
	id := filepath.Join(t.TempDir(), "dashboard.agekey")
	if err := os.WriteFile(id, []byte(k.Private()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ch, err := NewChallenge(k.Recipient(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(cli, "-d", "-i", id)
	cmd.Stdin = strings.NewReader(ch.Armored + "\n")
	out, err := cmd.CombinedOutput()
	if err != nil || !ch.Matches(string(out)) {
		t.Fatalf("age -d: %v, output does not match the code", err)
	}
}
