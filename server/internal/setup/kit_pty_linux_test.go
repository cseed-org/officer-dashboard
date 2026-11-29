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
	"sync"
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

// syncBuffer collects a pty's output while the test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// Review F-4 of #133, on a real terminal: "yes" typed with an extra Enter must not answer
// "Press Enter once it is saved". The key stays on screen until a new Enter is typed.
func TestKitTypedAheadEnterDoesNotSkipTheKeyOnARealTerminal(t *testing.T) {
	if os.Getenv("SETUP_KIT_PTY_HELPER2") != "" {
		kitPtyHelper(os.Getenv("SETUP_KIT_PTY_HELPER2"))
		return
	}
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("needs script(1) (util-linux) for a pseudo-terminal")
	}
	dir, _ := kitDir(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inner := "'" + strings.ReplaceAll(exe, "'", `'\''`) + "' -test.run='^TestKitTypedAheadEnterDoesNotSkipTheKeyOnARealTerminal$'"
	cmd := exec.CommandContext(ctx, script, "-qec", inner, "/dev/null")
	cmd.Env = append(os.Environ(), "SETUP_KIT_PTY_HELPER2="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor := func(marker string) bool {
		for i := 0; i < 1500; i++ {
			if strings.Contains(out.String(), marker) {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}
	if !waitFor("Type yes: ") {
		t.Fatalf("no private-screen question:\n%s", out.String())
	}
	if _, err := io.WriteString(stdin, "yes\n\n"); err != nil { // an extra Enter, typed ahead
		t.Fatal(err)
	}
	if !waitFor("Press Enter once it is saved") {
		t.Fatalf("the key was not shown:\n%s", out.String())
	}
	time.Sleep(700 * time.Millisecond)
	if s := out.String(); strings.Contains(s, clearScreen) || strings.Contains(s, "Paste the private key back") {
		t.Fatalf("the typed-ahead Enter skipped past the key:\n%q", s)
	}
	_, _ = io.WriteString(stdin, "\x03")
	_ = cmd.Wait()
	if !strings.Contains(out.String(), "Destroy the copy you saved") {
		t.Errorf("no interrupt message after the key was shown:\n%s", out.String())
	}
}

// Reviews N2-1, N2-2 and N2-6 of #133, on a real terminal: what is typed at "Press Enter
// once it is saved" is not echoed; a wrong paste leaves the key in place for another try;
// and a paste wrapped in bracketed-paste markers is the key.
func TestKitRetriesABadPasteAndReadsABracketedPasteOnARealTerminal(t *testing.T) {
	if os.Getenv("SETUP_KIT_PTY_HELPER3") != "" {
		kitPtyHelper(os.Getenv("SETUP_KIT_PTY_HELPER3"))
		return
	}
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("needs script(1) (util-linux) for a pseudo-terminal")
	}
	dir, _ := kitDir(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	inner := "'" + strings.ReplaceAll(exe, "'", `'\''`) + "' -test.run='^TestKitRetriesABadPasteAndReadsABracketedPasteOnARealTerminal$'"
	cmd := exec.CommandContext(ctx, script, "-qec", inner, "/dev/null")
	cmd.Env = append(os.Environ(), "SETUP_KIT_PTY_HELPER3="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor := func(marker string) bool {
		for i := 0; i < 3000; i++ {
			if strings.Contains(out.String(), marker) {
				time.Sleep(300 * time.Millisecond) // past the flush that follows the prompt
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}
	send := func(s string) {
		if _, err := io.WriteString(stdin, s); err != nil {
			t.Fatal(err)
		}
	}
	if !waitFor("Type yes: ") {
		t.Fatalf("no private-screen question:\n%s", out.String())
	}
	send("yes\n")
	if !waitFor("Press Enter once it is saved") {
		t.Fatalf("the key was not shown:\n%s", out.String())
	}
	key := anyPrivateKey.FindString(out.String())
	if key == "" {
		t.Fatalf("no key on screen:\n%s", out.String())
	}
	send("ECHOPROBE-at-enter\n")
	if !waitFor("paste it here (input hidden): ") {
		t.Fatalf("no paste question:\n%s", out.String())
	}
	send(strings.ToLower(key) + "\n")
	if !waitFor("(attempt 2 of 3, input hidden): ") {
		t.Fatalf("no second attempt after a wrong paste:\n%s", out.String())
	}
	send("\x1b[200~" + key + "\x1b[201~\n")
	if !waitFor("Press Enter to clear the screen.") {
		t.Fatalf("the bracketed paste was not read as the key:\n%s", out.String())
	}
	send("\n")
	_ = cmd.Wait()
	s := out.String()
	if strings.Contains(s, "ECHOPROBE") {
		t.Errorf("what was typed at the Enter question was echoed")
	}
	if !strings.Contains(s, "not all in capital letters") || !strings.Contains(s, "The key is kept for now") {
		t.Errorf("the wrong paste is not explained:\n%s", s)
	}
	if strings.Count(s, key) != 1 {
		t.Errorf("the key appears %d times on screen, want once", strings.Count(s, key))
	}
	if got := recipientIn(t, dir); got == "" {
		t.Fatalf("no recipient written:\n%s", s)
	}
}
