package setup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// brokenAt is an output that fails from the first write holding text on.
type brokenAt struct {
	bytes.Buffer
	text   string
	broken bool
}

func (w *brokenAt) Write(p []byte) (int, error) {
	if w.broken = w.broken || bytes.Contains(p, []byte(w.text)); w.broken {
		return 0, errors.New("broken output")
	}
	return w.Buffer.Write(p)
}

// runWith runs a bundle command as bundleRun does, on the given outputs.
func runWith(stdout, stderr io.Writer, owner *memOwner, password string, args ...string) int {
	return Run(context.Background(), args, Deps{
		Getenv:       func(string) string { return "" },
		Stdout:       stdout,
		Stderr:       stderr,
		ReadFile:     os.ReadFile,
		IsTerminal:   func(int) bool { return true },
		ReadPassword: func(int) ([]byte, error) { return []byte(password), nil },
		Stdin:        strings.NewReader("stopped dash.club.example\n"),
		Owner:        owner,
		Random:       bytes.NewReader(make([]byte, 4096)),
	})
}

// Export fails when it could not show what the bundle holds, and when the passphrase,
// which is nowhere else, was never shown.
func TestExportFailsWhenItsOutputIsBroken(t *testing.T) {
	for name, c := range map[string]struct {
		text    string
		written bool
	}{
		"the inventory":       {"secrets/tunnel-token", false},
		"the inventory's end": {" directories", false},
		"the passphrase":      {"Its passphrase", true},
	} {
		t.Run(name, func(t *testing.T) {
			so := &memOwner{}
			src := installedDeployDir(t, so)
			out := filepath.Join(t.TempDir(), "club.bundle")
			code := runWith(io.Discard, &brokenAt{text: c.text}, so, "", "export", "--deploy-dir", src, "--out", out, "--launcher-checked-stderr-tty")
			if code != 1 {
				t.Errorf("exit %d", code)
			}
			if _, err := os.Lstat(out); (err == nil) != c.written {
				t.Errorf("bundle file: %v", err)
			}
		})
	}
}

// What reached standard output before a failure is not export's to remove, so it says so.
func TestExportSaysStandardOutputIsNotAUsableBundle(t *testing.T) {
	so := &memOwner{}
	var stderr bytes.Buffer
	code := runWith(&brokenAt{text: "age-encryption.org"}, &stderr, so, "", "export", "--deploy-dir", installedDeployDir(t, so), "--out", "-", "--launcher-checked-stderr-tty")
	if code != 1 || !strings.Contains(stderr.String(), "What reached standard output is not a usable bundle") {
		t.Fatalf("exit %d\n%s", code, stderr.String())
	}
}

// Import writes nothing when it could not show its plan.
func TestImportStopsWhenItCannotShowThePlan(t *testing.T) {
	so := &memOwner{}
	file, pass, _ := export(t, installedDeployDir(t, so), so)
	dst := freshCheckout(t)
	var stderr bytes.Buffer
	code := runWith(&brokenAt{text: "secrets/tunnel-token"}, &stderr, &memOwner{}, pass, "import", "--deploy-dir", dst, file)
	if code != 1 || !strings.Contains(stderr.String(), "cannot show the plan") {
		t.Errorf("exit %d\n%s", code, stderr.String())
	}
	requireUntouched(t, dst)
}
