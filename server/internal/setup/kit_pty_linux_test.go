//go:build linux

package setup

import (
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
	dir, _ := kitDir(t)
	before, err := os.ReadFile(filepath.Join(dir, "backup.env"))
	if err != nil {
		t.Fatal(err)
	}
	p := startInPty(t, "SETUP_KIT_PTY_HELPER", dir)
	if !p.waitFor("Type yes: ") {
		t.Fatal("no private-screen question")
	}
	p.send("yes\n")
	if !p.waitFor("Press Enter once it is saved") {
		t.Fatal("no prompt to save the key")
	}
	p.send("\x03") // Ctrl-C: SIGINT from the terminal
	err = p.cmd.Wait()
	out := p.out.String()
	if !strings.Contains(out, "interrupted. Nothing was written, and the key is discarded") {
		t.Error("no interrupt message")
	}
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 130 {
		t.Errorf("exit = %v, want 130", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, "backup.env"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Error("backup.env changed after Ctrl-C")
	}
	if strings.Contains(out, "Wrote BACKUP_AGE_RECIPIENT") {
		t.Error("the recipient was written")
	}
}

func kitPtyHelper(dir string) {
	fd := int(os.Stdin.Fd())
	deps := Deps{Getenv: os.Getenv, Stdout: os.Stdout, Stderr: os.Stdout, StdinFD: fd, IsTerminal: term.IsTerminal,
		ReadPassword: term.ReadPassword, Stdin: os.Stdin, Owner: &memOwner{}}
	os.Exit(Run(context.Background(), []string{"kit", "--deploy-dir", dir}, deps))
}

// ptyRun is this test running itself on a pseudo-terminal.
type ptyRun struct {
	t   *testing.T
	in  io.WriteCloser
	out syncBuffer
	cmd *exec.Cmd
}

// startInPty runs the calling test again under script(1), with helper=value in its
// environment to tell it to be the program on the terminal.
func startInPty(t *testing.T, helper, value string) *ptyRun {
	t.Helper()
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("needs script(1) (util-linux) for a pseudo-terminal")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	inner := "'" + strings.ReplaceAll(exe, "'", `'\''`) + "' -test.run='^" + t.Name() + "$'"
	p := &ptyRun{t: t, cmd: exec.CommandContext(ctx, script, "-qec", inner, "/dev/null")}
	p.cmd.Env = append(os.Environ(), helper+"="+value)
	p.cmd.Stdout = &p.out
	if p.in, err = p.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *ptyRun) send(s string) {
	p.t.Helper()
	if _, err := io.WriteString(p.in, s); err != nil {
		p.t.Fatal(err)
	}
}

// waitFor reports whether marker is on the screen within 30 seconds.
func (p *ptyRun) waitFor(marker string) bool {
	for range 3000 {
		if strings.Contains(p.out.String(), marker) {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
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
	if os.Getenv("SETUP_KIT_PTY_HELPER") != "" {
		kitPtyHelper(os.Getenv("SETUP_KIT_PTY_HELPER"))
		return
	}
	dir, _ := kitDir(t)
	p := startInPty(t, "SETUP_KIT_PTY_HELPER", dir)
	if !p.waitFor("Type yes: ") {
		t.Fatal("no private-screen question")
	}
	p.send("yes\n\n") // an extra Enter, typed ahead
	if !p.waitFor("Press Enter once it is saved") {
		t.Fatal("no prompt to save the key")
	}
	time.Sleep(700 * time.Millisecond)
	if s := p.out.String(); strings.Contains(s, clearScreen) || strings.Contains(s, "Paste the private key back") {
		t.Fatal("the typed-ahead Enter skipped past the key")
	}
	p.send("\x03")
	_ = p.cmd.Wait()
	if !strings.Contains(p.out.String(), "Destroy the copy you saved") {
		t.Error("no interrupt message after the key was shown")
	}
}

// Reviews N2-1, N2-2 and N2-6 of #133, on a real terminal: what is typed at "Press Enter
// once it is saved" is not echoed; a wrong paste leaves the key in place for another try;
// and a paste wrapped in bracketed-paste markers is the key.
func TestKitRetriesABadPasteAndReadsABracketedPasteOnARealTerminal(t *testing.T) {
	if os.Getenv("SETUP_KIT_PTY_HELPER") != "" {
		kitPtyHelper(os.Getenv("SETUP_KIT_PTY_HELPER"))
		return
	}
	dir, _ := kitDir(t)
	p := startInPty(t, "SETUP_KIT_PTY_HELPER", dir)
	if !p.waitFor("Type yes: ") {
		t.Fatal("no private-screen question")
	}
	p.send("yes\n")
	if !p.waitFor("Press Enter once it is saved") {
		t.Fatal("no prompt to save the key")
	}
	key := anyPrivateKey.FindString(p.out.String())
	if key == "" {
		t.Fatal("no key on screen")
	}
	p.send("ECHOPROBE-at-enter\n")
	if !p.waitFor("paste it here (input hidden): ") {
		t.Fatal("no paste question")
	}
	p.send(strings.ToLower(key) + "\n")
	if !p.waitFor("(attempt 2 of 3, input hidden): ") {
		t.Fatal("no second attempt after a wrong paste")
	}
	p.send("\x1b[200~" + key + "\x1b[201~\n")
	if !p.waitFor("Press Enter to clear the screen.") {
		t.Fatal("the bracketed paste was not read as the key")
	}
	p.send("\n")
	_ = p.cmd.Wait()
	s := p.out.String()
	if strings.Contains(s, "ECHOPROBE") {
		t.Errorf("what was typed at the Enter question was echoed")
	}
	if !strings.Contains(s, "not all in capital letters") || !strings.Contains(s, "The key is kept for now") {
		t.Error("the wrong paste is not explained")
	}
	if strings.Count(s, key) != 1 {
		t.Errorf("the key appears %d times on screen, want once", strings.Count(s, key))
	}
	if got := recipientIn(t, dir); got == "" {
		t.Fatal("no recipient written")
	}
}
