//go:build linux

package setup

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// kitHarden marks the process not dumpable and sets its core limit to zero before a key
// is made.
func TestKitHardenTurnsOffCoreDumps(t *testing.T) {
	if err := kitHarden(); err != nil {
		t.Fatal(err)
	}
	dumpable, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0)
	if err != nil || dumpable != 0 {
		t.Fatalf("dumpable = %d (%v)", dumpable, err)
	}
	var lim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_CORE, &lim); err != nil || lim.Cur != 0 {
		t.Fatalf("core limit = %d (%v)", lim.Cur, err)
	}
}

// Ctrl-C on a real terminal while the private key is on screen: the process exits 130,
// says nothing was written, and backup.env is unchanged. The test binary runs itself
// under script(1) for a pty, as TestOwnerQuestionIgnoresAPastedYesOnARealTerminal does.
func TestKitCtrlCOnARealTerminalWritesNothing(t *testing.T) {
	if os.Getenv("SETUP_KIT_PTY_HELPER") != "" {
		kitPtyHelper(os.Getenv("SETUP_KIT_PTY_HELPER"))
		return
	}
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("needs script(1) (util-linux) for a pseudo-terminal")
	}
	dir, _ := kitDir(t)
	before, err := os.ReadFile(filepath.Join(dir, "backup.env"))
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inner := "'" + strings.ReplaceAll(exe, "'", `'\''`) + "' -test.run='^TestKitCtrlCOnARealTerminalWritesNothing$'"
	cmd := exec.CommandContext(ctx, script, "-qec", inner, "/dev/null")
	cmd.Env = append(os.Environ(), "SETUP_KIT_PTY_HELPER="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	r := bufio.NewReader(stdout)
	waitFor := func(marker string) bool {
		for !strings.Contains(seen.String(), marker) {
			b, err := r.ReadByte()
			if err != nil {
				return false
			}
			seen.WriteByte(b)
		}
		return true
	}
	if !waitFor("Type yes: ") {
		t.Fatalf("no private-screen question:\n%s", seen.String())
	}
	if _, err := io.WriteString(stdin, "yes\n"); err != nil {
		t.Fatal(err)
	}
	if !waitFor("Press Enter once it is saved") {
		t.Fatalf("the key was not shown:\n%s", seen.String())
	}
	if _, err := io.WriteString(stdin, "\x03"); err != nil { // Ctrl-C: SIGINT from the terminal
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(r)
	seen.Write(rest)
	err = cmd.Wait()
	out := seen.String()
	if !strings.Contains(out, "interrupted. Nothing was written, and the key is discarded") {
		t.Errorf("no interrupt message:\n%s", out)
	}
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 130 {
		t.Errorf("exit = %v, want 130", err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "backup.env"))
	if string(after) != string(before) {
		t.Error("backup.env changed after Ctrl-C")
	}
	if strings.Contains(out, "Wrote BACKUP_AGE_RECIPIENT") {
		t.Errorf("the recipient was written:\n%s", out)
	}
}

func kitPtyHelper(dir string) {
	fd := int(os.Stdin.Fd())
	deps := Deps{Getenv: os.Getenv, Stdout: os.Stdout, Stderr: os.Stdout, StdinFD: fd, IsTerminal: term.IsTerminal,
		ReadPassword: term.ReadPassword, Stdin: os.Stdin, Owner: &memOwner{}}
	os.Exit(Run(context.Background(), []string{"kit", "--deploy-dir", dir}, deps))
}
