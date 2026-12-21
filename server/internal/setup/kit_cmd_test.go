package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"

	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/kit"
	"officerdashboard/internal/setup/kit/kittest"
)

// kitDir is a deploy directory as `setup host --yes` and `setup apply` leave it, without a
// recipient: the templates, backup.env, and the kit's secret files holding values made now.
func kitDir(t *testing.T) (string, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	tmpl, err := os.ReadFile(filepath.Join("..", "..", "deploy", "backup.env.example"))
	if err != nil {
		t.Fatal(err)
	}
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("backup.env.example", string(tmpl))
	write("backup.env", strings.Replace(string(tmpl), "https://backups.example.org", "https://backups.club.example", 1))
	values := map[string]string{}
	for _, rel := range []string{"secrets/backup/bearer", "secrets/backup/access-client-id", "secrets/backup/access-client-secret",
		"secrets/admin/services-access-client-id", "secrets/admin/services-access-client-secret"} {
		k, _ := kit.NewKey()
		v := "kitcmd-" + filepath.Base(rel) + "-" + k.Recipient()[12:32]
		write(rel, v)
		values[rel] = v
	}
	return dir, values
}

// enterPrompt ends the "Press Enter once it is saved" question.
const enterPrompt = "Setup then clears the screen and asks you to paste the key back from that file."

// flushMark is what the fake FlushInput writes into stdout, so a test sees where each
// flush happened among the prompts.
const flushMark = "<FLUSH>"

// kitOpts is the terminal a run sees.
type kitOpts struct {
	inTerm, outTerm bool
	stdin           io.Reader                        // what is typed, line by line
	password        func(k *kit.Key) ([]byte, error) // what is typed hidden (the key, pasted back)
	flushErr        error
	prove           func(string, age.Identity) error
	harden          func() error
	stdout          *bytes.Buffer          // nil: a new one
	exited          chan struct{}          // closed when the interrupt guard exits
	enter           func() ([]byte, error) // what is typed, hidden, at "Press Enter once it is saved" (nil: Enter)
}

type kitResult struct {
	code           int
	stdout, stderr string
	keys           []*kit.Key // every key the run made
	exits          []int
	events         []string // "harden" and "key", in order
	enterReads     int      // hidden reads of the "Press Enter once it is saved" answer
	pastes         int      // hidden reads of the key pasted back
}

// runKitTest runs `dashboard setup kit` with the seams replaced: the keys it makes are
// recorded, stdout counts as a terminal as asked, and signals come from sig.
func runKitTest(t *testing.T, dir string, opts kitOpts, sig chan os.Signal, args ...string) *kitResult {
	t.Helper()
	return runKitTestWith(t, dir, opts, sig, &memOwner{}, args...)
}

// runKitTestOwned is runKitTest with the given owner (the real one, for the root test).
func runKitTestOwned(t *testing.T, dir string, opts kitOpts, owner hostfiles.Owner, args ...string) *kitResult {
	t.Helper()
	return runKitTestWith(t, dir, opts, nil, owner, args...)
}

func runKitTestWith(t *testing.T, dir string, opts kitOpts, sig chan os.Signal, owner hostfiles.Owner, args ...string) *kitResult {
	t.Helper()
	res := &kitResult{}
	var mu sync.Mutex
	savedNewKey, savedTerm, savedNotify, savedExit, savedProve, savedHarden := kitNewKey, kitStdoutTerminal, kitNotify, kitExit, kitProve, kitHardenFn
	savedHideInput := kitHideInput
	t.Cleanup(func() {
		kitNewKey, kitStdoutTerminal, kitNotify, kitExit, kitProve, kitHardenFn = savedNewKey, savedTerm, savedNotify, savedExit, savedProve, savedHarden
		kitHideInput = savedHideInput
	})
	kitHideInput = func(int) (func(), error) { return func() {}, nil }
	kitNewKey = func() (*kit.Key, error) {
		k, err := kit.NewKey()
		mu.Lock()
		res.keys = append(res.keys, k)
		res.events = append(res.events, "key")
		mu.Unlock()
		return k, err
	}
	kitHardenFn = func() error {
		mu.Lock()
		res.events = append(res.events, "harden")
		mu.Unlock()
		if opts.harden != nil {
			return opts.harden()
		}
		return nil
	}
	kitStdoutTerminal = func(io.Writer) bool { return opts.outTerm }
	kitNotify = func(c chan<- os.Signal) func() {
		if sig == nil {
			return func() {}
		}
		done := make(chan struct{})
		go func() {
			select {
			case s := <-sig:
				c <- s
			case <-done:
			}
		}()
		return func() { close(done) }
	}
	kitExit = func(code int) {
		mu.Lock()
		res.exits = append(res.exits, code)
		mu.Unlock()
		if opts.exited != nil {
			close(opts.exited)
		}
	}
	if opts.prove != nil {
		kitProve = opts.prove
	}
	var errOut bytes.Buffer
	out := opts.stdout
	if out == nil {
		out = &bytes.Buffer{}
	}
	lastKey := func() *kit.Key {
		mu.Lock()
		defer mu.Unlock()
		if len(res.keys) == 0 {
			return nil
		}
		return res.keys[len(res.keys)-1]
	}
	stdin := opts.stdin
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	deps := Deps{
		Getenv:     func(string) string { return "" },
		Stdout:     out,
		Stderr:     &errOut,
		StdinFD:    3,
		IsTerminal: func(int) bool { return opts.inTerm },
		ReadPassword: func(int) ([]byte, error) {
			// The "Press Enter once it is saved" read is hidden too (review N2-6 of #133).
			if strings.HasSuffix(out.String(), enterPrompt) {
				mu.Lock()
				res.enterReads++
				mu.Unlock()
				if opts.enter != nil {
					return opts.enter()
				}
				return nil, nil
			}
			mu.Lock()
			res.pastes++
			mu.Unlock()
			if opts.password == nil {
				return nil, io.EOF
			}
			return opts.password(lastKey())
		},
		Stdin: stdin,
		Owner: owner,
		FlushInput: func(int) error {
			out.WriteString(flushMark)
			return opts.flushErr
		},
	}
	res.code = Run(context.Background(), append([]string{"kit", "--deploy-dir", dir}, args...), deps)
	res.stdout, res.stderr = out.String(), errOut.String()
	return res
}

// pasteBack types the whole key back, as pasted from a well saved file.
func pasteBack(k *kit.Key) ([]byte, error) { return []byte(k.Private()), nil }

// snapshot is every file under dir, by path.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			files[p] = string(raw)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func equalFiles(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// keyForms are the spellings of a private key's secret part a leak could take.
func keyForms(k *kit.Key) []string {
	p := k.Private()
	data := p[len("AGE-SECRET-KEY-1") : len(p)-6] // without the prefix and the checksum
	return []string{p, strings.ToLower(p), data, strings.ToLower(data)}
}

// assertKeyNowhere checks that no byte under any of dirs, no captured stream (except the
// one place the key is meant to be shown) and no environment variable holds the key.
func assertKeyNowhere(t *testing.T, dirs []string, k *kit.Key, streams ...string) {
	t.Helper()
	for _, dir := range dirs {
		for path, body := range snapshot(t, dir) {
			for _, f := range keyForms(k) {
				if strings.Contains(body, f) {
					t.Errorf("%s holds the private key", path)
				}
			}
		}
	}
	for i, s := range streams {
		for _, f := range keyForms(k) {
			if strings.Contains(s, f) {
				t.Errorf("stream %d holds the private key", i)
			}
		}
	}
	for _, e := range os.Environ() {
		for _, f := range keyForms(k) {
			if strings.Contains(e, f) {
				t.Errorf("the environment holds the private key")
			}
		}
	}
}

// privateDirs points TMPDIR and HOME at new directories for the test, so a key written
// anywhere a program would put a temporary or home file is found (review F-7/M11 of #133).
func privateDirs(t *testing.T, dir string) []string {
	t.Helper()
	tmp, home := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("HOME", home)
	return []string{dir, tmp, home, os.TempDir()}
}

// systemTempDirs are the temporary directories a program may use whatever TMPDIR says
// (review N2-5 of #133). They are shared with the rest of the machine, so only files changed
// since the test began are read, and what cannot be read is skipped.
var systemTempDirs = []string{"/tmp", "/var/tmp"}

// assertKeyNotInSystemTemp checks the files under systemTempDirs changed since since.
func assertKeyNotInSystemTemp(t *testing.T, since time.Time, k *kit.Key) {
	t.Helper()
	for _, root := range systemTempDirs {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if err != nil || info.ModTime().Before(since) || info.Size() > 1<<20 {
				return nil
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				return nil
			}
			for _, f := range keyForms(k) {
				if strings.Contains(string(raw), f) {
					t.Errorf("%s holds the private key", p)
				}
			}
			return nil
		})
	}
}

func recipientIn(t *testing.T, dir string) string {
	t.Helper()
	v, err := kit.ReadRecipient(dir)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The default path, as the admin goes through it: private screen, the key shown once on
// its own line, saved, pasted back whole, then the recipient written and the kit shown.
func TestKitDefaultShowsTheKeyOnceAndWritesItsRecipientAfterAWorkingCopy(t *testing.T) {
	dir, values := kitDir(t)
	since := time.Now().Add(-2 * time.Second)
	dirs := privateDirs(t, dir)
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack}, nil)
	if res.code != 0 || len(res.keys) != 1 {
		t.Fatalf("exit %d, %d keys\n%s\n%s", res.code, len(res.keys), res.stdout, res.stderr)
	}
	k := res.keys[0]
	if n := strings.Count(res.stdout+res.stderr, k.Private()); n != 1 {
		t.Fatalf("the private key is shown %d times", n)
	}
	// Flush left, on a line of its own (review F-1).
	if !strings.Contains(res.stdout, "\n\n"+k.Private()+"\n\n") {
		t.Errorf("the key is not alone on its line")
	}
	shown := strings.Index(res.stdout, k.Private())
	clear := strings.Index(res.stdout, clearScreen)
	asked := strings.Index(res.stdout, "Paste the private key back from the file you saved, not from this screen")
	if !(shown < clear && clear < asked) {
		t.Errorf("the screen is not cleared between showing the key and asking for it back")
	}
	if got := recipientIn(t, dir); got != k.Recipient() {
		t.Fatalf("BACKUP_AGE_RECIPIENT = %q, want the key's recipient", got)
	}
	for _, want := range []string{"up -d --force-recreate backup", "Setup restarted nothing", "any `docker compose … up -d`"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("lacks %q", want)
		}
	}
	for rel, v := range values {
		if !strings.Contains(res.stdout, "value: "+v) {
			t.Errorf("the kit does not show %s", rel)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(strings.SplitN(res.stdout, clearScreen, 3)[2]), "without values.") {
		t.Errorf("the screen is not cleared after the kit")
	}
	// Only the shown copy, on stdout: no file here or in TMPDIR or HOME, no other stream,
	// no environment variable.
	assertKeyNowhere(t, dirs, k, strings.Replace(res.stdout, k.Private(), "", 1), res.stderr)
	assertKeyNotInSystemTemp(t, since, k)
}

// Review F-1 of #133: a copy age cannot use is refused, with what is wrong, and nothing
// is written. The shapes are the reviewer's.
func TestKitDefaultWritesNothingForACopyAgeCannotUse(t *testing.T) {
	probe, _ := kit.NewKey()
	for i, sh := range kittest.SavedShapes(probe.Private()) {
		if sh.AgeOK {
			continue
		}
		i := i
		t.Run(sh.Name, func(t *testing.T) {
			dir, _ := kitDir(t)
			before := snapshot(t, dir)
			res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"),
				password: func(k *kit.Key) ([]byte, error) {
					return []byte(kittest.FirstLine(kittest.SavedShapes(k.Private())[i].File)), nil
				}}, nil)
			if res.code != 1 || !strings.Contains(res.stderr, sh.Why) || !strings.Contains(res.stderr, "Destroy the copy you saved: it opens nothing") {
				t.Fatalf("exit %d\n%s", res.code, res.stderr)
			}
			if !equalFiles(before, snapshot(t, dir)) {
				t.Fatal("a file changed")
			}
			kittest.AssertNoKeyPart(t, res.stderr, res.keys[0].Private())
		})
	}
	for name, pw := range map[string]func(*kit.Key) ([]byte, error){
		"another key":   func(*kit.Key) ([]byte, error) { o, _ := kit.NewKey(); return []byte(o.Private()), nil },
		"empty":         func(*kit.Key) ([]byte, error) { return nil, nil },
		"no answer":     func(*kit.Key) ([]byte, error) { return nil, io.EOF },
		"only the tail": func(k *kit.Key) ([]byte, error) { p := k.Private(); return []byte(p[len(p)-8:]), nil },
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := kitDir(t)
			before := snapshot(t, dir)
			res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pw}, nil)
			if res.code != 1 || !strings.Contains(res.stderr, "Destroy the copy you saved") || !equalFiles(before, snapshot(t, dir)) {
				t.Fatalf("exit %d\n%s", res.code, res.stderr)
			}
		})
	}
}

func TestKitDefaultMakesNoKeyWithoutATerminalOrAPrivateScreen(t *testing.T) {
	for name, o := range map[string]kitOpts{
		"no terminal":            {stdin: strings.NewReader("yes\n\n\n"), password: pasteBack},
		"output to a pipe":       {inTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack},
		"input from a pipe":      {outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack},
		"screen not private":     {inTerm: true, outTerm: true, stdin: strings.NewReader("no\n\n\n"), password: pasteBack},
		"no answer":              {inTerm: true, outTerm: true, password: pasteBack},
		"terminal not flushable": {inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack, flushErr: errors.New("not a tty")},
		"core dumps stay on":     {inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack, harden: func() error { return errors.New("prctl refused") }},
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := kitDir(t)
			before := snapshot(t, dir)
			res := runKitTest(t, dir, o, nil)
			if res.code != 1 || len(res.keys) != 0 {
				t.Fatalf("exit %d, %d keys made\n%s\n%s", res.code, len(res.keys), res.stdout, res.stderr)
			}
			if !equalFiles(before, snapshot(t, dir)) {
				t.Fatal("a file changed")
			}
			if anyPrivateKey.MatchString(res.stdout + res.stderr) {
				t.Fatal("something like a private key was printed")
			}
		})
	}
}

// Review F-7/M10 of #133: core dumps are turned off before the key exists.
func TestKitHardensBeforeTheKeyIsMade(t *testing.T) {
	dir, _ := kitDir(t)
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack}, nil)
	if res.code != 0 || strings.Join(res.events, ",") != "harden,key" {
		t.Fatalf("exit %d, events %v\n%s", res.code, res.events, res.stderr)
	}
}

// Review F-4 of #133: what is waiting on the terminal is discarded before every read, so
// nothing typed or pasted ahead answers a question. Each prompt is followed by a flush
// before the next prompt appears.
func TestKitFlushesBeforeEveryRead(t *testing.T) {
	assertFlushes := func(t *testing.T, out string, prompts []string) {
		t.Helper()
		at := 0
		for _, p := range prompts {
			i := strings.Index(out[at:], flushMark+p)
			if i < 0 {
				t.Fatalf("no flush immediately before prompt %q (after offset %d)", p, at)
			}
			at += i + len(flushMark) + len(p)
		}
	}
	t.Run("default", func(t *testing.T) {
		dir, _ := kitDir(t)
		res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack}, nil)
		if res.code != 0 {
			t.Fatalf("exit %d\n%s", res.code, res.stderr)
		}
		assertFlushes(t, res.stdout, []string{privateQuestion, "Press Enter once it is saved",
			"Paste the private key back", "\nPress Enter to clear the screen."})
	})
	t.Run("recipient", func(t *testing.T) {
		dir, _ := kitDir(t)
		ws := recipientOf(t)
		var out bytes.Buffer
		typer := &codeTyper{key: ws, rest: "yes\n\n", read: out.String}
		res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: typer, stdout: &out}, nil, "--age-recipient", ws.Recipient())
		if res.code != 0 {
			t.Fatalf("exit %d\n%s", res.code, res.stderr)
		}
		assertFlushes(t, res.stdout, []string{"Type the code here: ", "\n" + privateQuestion, "\nPress Enter to clear the screen."})
	})
}

// Review F-3 of #133: before the private-screen question, the screen says where a copy
// may stay, and inside tmux or screen it says so.
func TestKitWarnsAboutCopiesBeforeThePrivateScreenQuestion(t *testing.T) {
	for _, mux := range []bool{false, true} {
		dir, _ := kitDir(t)
		args := []string{}
		if mux {
			args = append(args, "--in-multiplexer")
		}
		res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("no\n")}, nil, args...)
		question := strings.Index(res.stdout, "Is this screen private")
		warn := strings.Index(res.stdout, "tmux or screen history, an SSH client's session log, or a session recorder")
		if warn < 0 || question < 0 || warn > question || !strings.Contains(res.stdout[:question], "--age-recipient") {
			t.Fatalf("mux=%v: no warning before the question:\n%s", mux, res.stdout)
		}
		inside := strings.Contains(res.stdout[:question], "This terminal is inside tmux or screen")
		if inside != mux {
			t.Errorf("mux=%v: the tmux line shown=%v", mux, inside)
		}
	}
}

// Review F-5 of #133: a write the planner refuses is found before any key exists. The
// quoted placeholder with a blank reads as unset, but the writer will not replace it.
func TestKitRefusesBeforeTheKeyWhenTheWriteWouldFail(t *testing.T) {
	dir, _ := kitDir(t)
	p := filepath.Join(dir, "backup.env")
	raw, _ := os.ReadFile(p)
	if err := os.WriteFile(p, []byte(strings.Replace(string(raw), "BACKUP_AGE_RECIPIENT=age1...", `BACKUP_AGE_RECIPIENT="age1... "`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack}, nil)
	if res.code != 1 || len(res.keys) != 0 || !strings.Contains(res.stderr, "will not replace") || !strings.Contains(res.stderr, kitNoKey) {
		t.Fatalf("exit %d, %d keys\n%s", res.code, len(res.keys), res.stderr)
	}
	if !equalFiles(before, snapshot(t, dir)) {
		t.Fatal("a file changed")
	}
}

// Plan item 7: the key read back must open what is encrypted to the recipient that is
// written. A deliberately wrong pairing (another key's recipient) writes nothing.
func TestKitDefaultWritesNothingWhenTheKeyDoesNotOpenTheRecipient(t *testing.T) {
	dir, _ := kitDir(t)
	before := snapshot(t, dir)
	other, _ := kit.NewKey()
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack,
		prove: func(_ string, id age.Identity) error { return kit.Prove(other.Recipient(), id) }}, nil)
	if res.code != 1 || !strings.Contains(res.stderr, "checking the key failed") || !strings.Contains(res.stderr, "Destroy the copy") || !equalFiles(before, snapshot(t, dir)) {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
}

// An interrupt while the admin pastes the key back: the guard reports it, says to destroy
// the saved copy, and exits 130; nothing is written even if the read then returns.
func TestKitInterruptWritesNothing(t *testing.T) {
	dir, _ := kitDir(t)
	before := snapshot(t, dir)
	sig := make(chan os.Signal, 1)
	exited := make(chan struct{})
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), exited: exited,
		password: func(k *kit.Key) ([]byte, error) {
			sig <- os.Interrupt
			// The real exit ends the process here. The fake returns, so the read answers
			// rightly after the guard ran: the run must still write nothing.
			<-exited
			return []byte(k.Private()), nil
		}}, sig)
	if len(res.exits) != 1 || res.exits[0] != 130 {
		t.Fatalf("exits %v\n%s", res.exits, res.stderr)
	}
	if res.code != 1 || !strings.Contains(res.stderr, "interrupted. "+kitDiscarded) || !equalFiles(before, snapshot(t, dir)) {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	assertKeyNowhere(t, []string{dir}, res.keys[0], res.stderr)
}

func recipientOf(t *testing.T) *kit.Key {
	t.Helper()
	k, err := kit.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// anyPrivateKey matches a whole age private key, whichever key it is.
var anyPrivateKey = regexp.MustCompile(`(?i)AGE-SECRET-KEY-1[qpzry9x8gf2tvdw0s3jn54khce6mua7l]{58}`)

var armoredBlock = regexp.MustCompile(`(?s)-----BEGIN AGE ENCRYPTED FILE-----\n.*?\n-----END AGE ENCRYPTED FILE-----`)

// codeTyper answers the --age-recipient check as the admin does: it decrypts the block
// setup printed with the workstation's key, then types the code, and the lines after it.
type codeTyper struct {
	read  func() string // the output so far
	key   *kit.Key
	wrong bool
	rest  string
	buf   *strings.Reader
}

func (c *codeTyper) Read(p []byte) (int, error) {
	if c.buf == nil {
		block := armoredBlock.FindString(c.read())
		if block == "" {
			return 0, io.EOF
		}
		id, _ := age.ParseX25519Identity(c.key.Private())
		r, err := age.Decrypt(armor.NewReader(strings.NewReader(block+"\n")), id)
		code := "WRONGCODE0"
		if err == nil && !c.wrong {
			b, _ := io.ReadAll(r)
			code = string(b)
		}
		c.buf = strings.NewReader(code + "\n" + c.rest)
	}
	return c.buf.Read(p)
}

func TestKitRecipientIsWrittenOnlyAfterTheWorkstationCheck(t *testing.T) {
	for _, wrong := range []bool{false, true} {
		dir, values := kitDir(t)
		since := time.Now().Add(-2 * time.Second)
		dirs := privateDirs(t, dir)
		before := snapshot(t, dir)
		ws := recipientOf(t) // the workstation's key: the host never sees its private part
		var out bytes.Buffer
		typer := &codeTyper{key: ws, wrong: wrong, rest: "yes\n\n", read: out.String}
		res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: typer, stdout: &out}, nil, "--age-recipient", ws.Recipient())
		if len(res.keys) != 0 {
			t.Fatal("the recipient path made a key")
		}
		if !strings.Contains(res.stdout, "  age -d -i <your key file>\n") || !strings.Contains(res.stdout, "Ctrl-Z, then Enter, on Windows") {
			t.Errorf("the check is not the portable one:\n%s", res.stdout)
		}
		if wrong {
			if res.code != 1 || !strings.Contains(res.stderr, "that is not the code") || !strings.Contains(res.stderr, "without --age-recipient instead") ||
				!equalFiles(before, snapshot(t, dir)) {
				t.Fatalf("wrong code: exit %d\n%s", res.code, res.stderr)
			}
			continue
		}
		if res.code != 0 || recipientIn(t, dir) != ws.Recipient() {
			t.Fatalf("exit %d, recipient %q\n%s\n%s", res.code, recipientIn(t, dir), res.stdout, res.stderr)
		}
		if !strings.Contains(res.stdout, "value: "+values["secrets/backup/bearer"]) {
			t.Errorf("the rest of the kit is not shown after the private-screen answer")
		}
		assertKeyNowhere(t, dirs, ws, res.stdout, res.stderr)
		assertKeyNotInSystemTemp(t, since, ws)
		// Run again: the recipient is now set, so it is adopted, and written once only.
		again := runKitTest(t, dir, kitOpts{}, nil, "--age-recipient", ws.Recipient())
		if again.code != 0 || !strings.Contains(again.stdout, "already set") || recipientIn(t, dir) != ws.Recipient() {
			t.Fatalf("second run: exit %d\n%s\n%s", again.code, again.stdout, again.stderr)
		}
	}
}

// The --age-recipient check is typed by the admin; piped input is not an answer.
func TestKitRecipientPathNeedsATerminal(t *testing.T) {
	dir, _ := kitDir(t)
	before := snapshot(t, dir)
	ws := recipientOf(t)
	var out bytes.Buffer
	typer := &codeTyper{key: ws, rest: "yes\n\n", read: out.String}
	res := runKitTest(t, dir, kitOpts{outTerm: true, stdin: typer, stdout: &out}, nil, "--age-recipient", ws.Recipient())
	if res.code != 1 || !strings.Contains(res.stderr, "needs a terminal") || !equalFiles(before, snapshot(t, dir)) {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
}

// Review N-9 of #133: no argument is repeated, whatever it is.
func TestKitRefusesBadArgumentsWithoutQuotingThem(t *testing.T) {
	k := recipientOf(t)
	r := k.Recipient()
	const secret = "Zq9-not-a-key-but-secret-XYZ"
	for name, args := range map[string][]string{
		"bad checksum":             {"--age-recipient", r[:len(r)-1] + map[bool]string{true: "q", false: "p"}[r[len(r)-1] != 'q']},
		"not a recipient":          {"--age-recipient", "age1abc" + secret},
		"private key as recipient": {"--age-recipient", k.Private()},
		"private key as argument":  {k.Private()},
		"private key after =":      {"--age-recipient=" + k.Private()},
		"only-list with recipient": {"--only-list", "--age-recipient", r},
		"positional":               {secret},
		"unknown flag":             {"--" + secret},
		"unknown flag with value":  {"--token=" + secret},
		"bad boolean":              {"--only-list=" + secret},
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := kitDir(t)
			before := snapshot(t, dir)
			res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack}, nil, args...)
			if res.code != 2 || len(res.keys) != 0 || !equalFiles(before, snapshot(t, dir)) {
				t.Fatalf("exit %d, keys %d\n%s", res.code, len(res.keys), res.stderr)
			}
			assertKeyNowhere(t, []string{dir}, k, res.stdout, res.stderr)
			if strings.Contains(res.stdout+res.stderr, secret) {
				t.Fatalf("an argument was repeated:\n%s", res.stderr)
			}
		})
	}
	// A private key passed by mistake is called exposed, with where it now is.
	dir, _ := kitDir(t)
	res := runKitTest(t, dir, kitOpts{}, nil, k.Private())
	if !strings.Contains(res.stderr, "shell history") || !strings.Contains(res.stderr, "sudo log") {
		t.Errorf("the exposure is not explained:\n%s", res.stderr)
	}
}

// placeholderLine is backup.env.example's recipient line, in a checkout with either line ending.
var placeholderLine = regexp.MustCompile(`(?m)^BACKUP_AGE_RECIPIENT=age1\.\.\.\r?\n`)

// writeSpelling puts one of the reviewer's spellings in place of backup.env's recipient line.
func writeSpelling(t *testing.T, dir, real string, c kittest.RecipientSpelling) {
	t.Helper()
	p := filepath.Join(dir, "backup.env")
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	env := placeholderLine.ReplaceAllString(string(raw), "")
	if strings.HasPrefix(c.Env, "\uFEFF") {
		env = c.Env + env
	} else {
		env = env + c.Env
	}
	if err := os.WriteFile(p, []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	if c.ExampleToo {
		ex := filepath.Join(dir, "backup.env.example")
		tmpl, _ := os.ReadFile(ex)
		if err := os.WriteFile(ex, []byte(strings.Replace(string(tmpl), "BACKUP_AGE_RECIPIENT=age1...", "BACKUP_AGE_RECIPIENT="+real, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// The adopt rule, absolute (review F-2 of #133): with a recipient in backup.env in any
// spelling, no flag combination and no answer changes it or makes a key. A spelling setup
// cannot read safely is refused with its line, before anything happens.
func TestKitNeverChangesAnExistingRecipient(t *testing.T) {
	real, other := recipientOf(t).Recipient(), recipientOf(t).Recipient()
	for _, c := range kittest.RecipientSpellings(real) {
		if c.Unset() {
			continue
		}
		for name, args := range map[string][]string{
			"no flags":        nil,
			"same recipient":  {"--age-recipient", real},
			"other recipient": {"--age-recipient", other},
			"only list":       {"--only-list"},
		} {
			for _, term := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/%s/term=%v", c.Name, name, term), func(t *testing.T) {
					dir, _ := kitDir(t)
					writeSpelling(t, dir, real, c)
					before := snapshot(t, dir)
					res := runKitTest(t, dir, kitOpts{inTerm: term, outTerm: term, stdin: strings.NewReader("yes\nyes\n\n\n"), password: pasteBack}, nil, args...)
					if len(res.keys) != 0 {
						t.Fatal("a key was made on an install that has a recipient")
					}
					if !equalFiles(before, snapshot(t, dir)) {
						t.Fatal("a file changed on an install that has a recipient")
					}
					if anyPrivateKey.MatchString(res.stdout + res.stderr) {
						t.Fatal("a private key was printed")
					}
					wantCode := 0
					switch {
					case name == "only list":
					case c.Lines != nil:
						wantCode = 1
						// The exact numbers are TestReadRecipientSpellings'; here the spelling
						// follows the template's lines.
						if !regexp.MustCompile(`backup\.env lines? [0-9]+`).MatchString(res.stderr) || !strings.Contains(res.stderr, "fix it by hand") {
							t.Errorf("the line is not named:\n%s", res.stderr)
						}
					case name == "other recipient":
						wantCode = 1
					}
					if res.code != wantCode {
						t.Fatalf("exit %d, want %d\n%s\n%s", res.code, wantCode, res.stdout, res.stderr)
					}
				})
			}
		}
	}
}

// The spellings of "unset" are written, and only the recipient line changes.
func TestKitWritesOverEveryUnsetSpelling(t *testing.T) {
	real := recipientOf(t).Recipient()
	for _, c := range kittest.RecipientSpellings(real) {
		if !c.Unset() {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			dir, _ := kitDir(t)
			writeSpelling(t, dir, real, c)
			res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack}, nil)
			if res.code != 0 || len(res.keys) != 1 || recipientIn(t, dir) != res.keys[0].Recipient() {
				t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
			}
		})
	}
}

func TestKitOnlyListShowsEveryItemAndNoValue(t *testing.T) {
	dir, values := kitDir(t)
	if err := os.Remove(filepath.Join(dir, "secrets/admin/services-access-client-secret")); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\nyes\n\n\n"), password: pasteBack}, nil, "--only-list")
	if res.code != 0 || len(res.keys) != 0 || !equalFiles(before, snapshot(t, dir)) {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	for _, title := range []string{"Age private key", "Age public recipient", "Backup sink URL", "Backup bearer", "Backup Access client ID",
		"Backup Access client secret", "Services token client ID", "Services token client secret", "When the service tokens expire",
		"Restore on a new machine", "scripts/setup export"} {
		if !strings.Contains(res.stdout, title) {
			t.Errorf("--only-list lacks %q", title)
		}
	}
	if !strings.Contains(res.stdout, "MISSING: missing: run `scripts/setup apply`") || !strings.Contains(res.stdout, "secrets/admin/services-access-client-secret") {
		t.Errorf("the missing file is not marked:\n%s", res.stdout)
	}
	for rel, v := range values {
		if strings.Contains(res.stdout+res.stderr, v) {
			t.Errorf("--only-list shows the value of %s", rel)
		}
	}
	if strings.Contains(res.stdout, "backups.club.example") || strings.Contains(res.stdout, "value:") {
		t.Errorf("--only-list shows a value:\n%s", res.stdout)
	}
}

func TestKitShowsNoValueWhenStdoutIsNotATerminal(t *testing.T) {
	dir, values := kitDir(t)
	writeSpelling(t, dir, "", kittest.RecipientSpelling{Env: "BACKUP_AGE_RECIPIENT=" + recipientOf(t).Recipient() + "\n"})
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: false, stdin: strings.NewReader("yes\nyes\n\n\n")}, nil)
	if res.code != 0 {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	for rel, v := range values {
		if strings.Contains(res.stdout+res.stderr, v) {
			t.Errorf("the value of %s went to a stream that is not a terminal", rel)
		}
	}
	if !strings.Contains(res.stdout, "values are shown only when setup runs in a terminal") {
		t.Errorf("no reason given:\n%s", res.stdout)
	}
}

func TestKitWithoutBackupEnvSaysToRunHostFirst(t *testing.T) {
	dir := t.TempDir()
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pasteBack}, nil)
	if res.code != 1 || len(res.keys) != 0 || !strings.Contains(res.stderr, "scripts/setup host --yes") {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	if files := snapshot(t, dir); len(files) != 0 {
		t.Fatalf("wrote %v", files)
	}
}

// Review N2-2 of #133: a paste that fails the check can be tried again against the same
// key, up to three times; each try is read after a flush and checked in full, and the key
// is discarded only after the third.
func TestKitDefaultAllowsThreePastesAgainstTheSameKey(t *testing.T) {
	wrong := func(k *kit.Key) []byte { return []byte(strings.ToLower(k.Private())) }
	for good := 1; good <= 4; good++ {
		t.Run(fmt.Sprintf("working copy on paste %d", good), func(t *testing.T) {
			dir, _ := kitDir(t)
			before := snapshot(t, dir)
			n := 0
			res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n"),
				password: func(k *kit.Key) ([]byte, error) {
					n++
					if n == good {
						return []byte(k.Private()), nil
					}
					return wrong(k), nil
				}}, nil)
			if len(res.keys) != 1 {
				t.Fatalf("%d keys made, want 1: a retry must use the same key", len(res.keys))
			}
			if good <= kitAttempts {
				if res.code != 0 || res.pastes != good || recipientIn(t, dir) != res.keys[0].Recipient() {
					t.Fatalf("exit %d after %d pastes\n%s\n%s", res.code, res.pastes, res.stdout, res.stderr)
				}
				if got := strings.Count(res.stdout, "The key is kept for now"); got != good-1 {
					t.Errorf("%d retry notes, want %d", got, good-1)
				}
				return
			}
			if res.code != 1 || res.pastes != kitAttempts || !equalFiles(before, snapshot(t, dir)) {
				t.Fatalf("exit %d after %d pastes, or a file changed\n%s", res.code, res.pastes, res.stderr)
			}
			if !strings.Contains(res.stderr, "That was the last of 3 attempts") || !strings.Contains(res.stderr, "Destroy the copy you saved") {
				t.Errorf("the last refusal does not say the key is discarded:\n%s", res.stderr)
			}
			kittest.AssertNoKeyPart(t, res.stdout[strings.Index(res.stdout, clearScreen):]+res.stderr, res.keys[0].Private())
		})
	}
	t.Run("each paste is read after a flush", func(t *testing.T) {
		dir, _ := kitDir(t)
		res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n"),
			password: func(k *kit.Key) ([]byte, error) { return wrong(k), nil }}, nil)
		if got := strings.Count(res.stdout, flushMark+"Paste the "); got != kitAttempts {
			t.Errorf("flushes before paste prompts = %d, want %d", got, kitAttempts)
		}
	})
	t.Run("no answer ends the run at once", func(t *testing.T) {
		dir, _ := kitDir(t)
		res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n"),
			password: func(*kit.Key) ([]byte, error) { return nil, io.EOF }}, nil)
		if res.code != 1 || res.pastes != 1 || !strings.Contains(res.stderr, "Destroy the copy you saved") {
			t.Fatalf("exit %d after %d reads\n%s", res.code, res.pastes, res.stderr)
		}
	})
}

// Review N2-6 of #133: "Press Enter once it is saved" is read with echo off, and what is
// typed there is not taken as the paste.
func TestKitReadsTheSavedAnswerWithoutEcho(t *testing.T) {
	dir, _ := kitDir(t)
	var typedAtEnter *kit.Key
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n"), password: pasteBack,
		enter: func() ([]byte, error) {
			typedAtEnter, _ = kit.NewKey()
			return []byte(typedAtEnter.Private()), nil
		}}, nil)
	if res.code != 0 || res.enterReads != 1 || res.pastes != 1 {
		t.Fatalf("exit %d, %d hidden Enter reads, %d pastes\n%s", res.code, res.enterReads, res.pastes, res.stderr)
	}
	if strings.Contains(res.stdout+res.stderr, typedAtEnter.Private()) {
		t.Error("what was typed at the Enter question was shown")
	}
	t.Run("no answer", func(t *testing.T) {
		dir, _ := kitDir(t)
		before := snapshot(t, dir)
		res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n"), password: pasteBack,
			enter: func() ([]byte, error) { return nil, io.EOF }}, nil)
		if res.code != 1 || res.pastes != 0 || !strings.Contains(res.stderr, "no answer") || !equalFiles(before, snapshot(t, dir)) {
			t.Fatalf("exit %d, %d pastes\n%s", res.code, res.pastes, res.stderr)
		}
	})
}

// Review N2-3 of #133: when backup.env does not read back the recipient just written, the
// message says it was written and that the saved key must be kept.
func TestKitSaysTheRecipientWasWrittenWhenItDoesNotReadBack(t *testing.T) {
	dir, _ := kitDir(t)
	// A second BACKUP_AGE_RECIPIENT line appears between the write and the read-back.
	saved := kitAfterWrite
	t.Cleanup(func() { kitAfterWrite = saved })
	kitAfterWrite = func() {
		f, _ := os.OpenFile(filepath.Join(dir, "backup.env"), os.O_APPEND|os.O_WRONLY, 0)
		_, _ = f.WriteString("BACKUP_AGE_RECIPIENT=age1...\n")
		_ = f.Close()
	}
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n"), password: pasteBack}, nil)
	if res.code != 1 {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	for _, want := range []string{"was written to backup.env", "Keep the key you saved", "leave exactly one line BACKUP_AGE_RECIPIENT=" + res.keys[0].Recipient()} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("lacks %q:\n%s", want, res.stderr)
		}
	}
	if strings.Contains(res.stderr, "Destroy the copy") {
		t.Error("tells the admin to destroy a key that is now in use")
	}
}

// When only flushing backup.env's directory failed, the recipient is in the file, so the
// admin is never told to destroy the key.
func TestKitKeepsTheKeyWhenOnlyTheFlushFailed(t *testing.T) {
	if os.Geteuid() <= 0 {
		t.Skip("needs a directory this user cannot read: not root, not Windows")
	}
	dir, _ := kitDir(t)
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n"), password: pasteBack}, nil)
	if res.code != 0 || len(res.keys) != 1 || recipientIn(t, dir) != res.keys[0].Recipient() {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	if !strings.Contains(res.stdout, "Warning: ") || !strings.Contains(res.stdout, "flushing its directory failed") {
		t.Errorf("no warning:\n%s", res.stdout)
	}
	if strings.Contains(res.stdout+res.stderr, kitDiscarded) {
		t.Error("tells the admin to destroy a key that is now in use")
	}
}

// Review F-1 of #234: a post-quantum recipient (age-keygen's default on age 1.4 and later)
// is refused by `setup kit` and `setup host`, naming the cause and `age-keygen -pq=false`.
func TestPostQuantumRecipientIsRefusedWithTheFix(t *testing.T) {
	pq, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	rcpt := pq.Recipient().String()
	check := func(t *testing.T, code int, stderr string) {
		t.Helper()
		if code != 2 {
			t.Fatalf("exit %d\n%s", code, stderr)
		}
		for _, want := range []string{"post-quantum", "age-keygen -pq=false", "age 1.3 or older"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("%q does not say %q", stderr, want)
			}
		}
	}
	t.Run("kit", func(t *testing.T) {
		dir, _ := kitDir(t)
		res := runKitTest(t, dir, kitOpts{}, nil, "--age-recipient", rcpt)
		check(t, res.code, res.stderr)
		if res.events != nil || len(res.keys) != 0 {
			t.Errorf("the run went on: events %v, %d keys", res.events, len(res.keys))
		}
	})
	t.Run("host", func(t *testing.T) {
		r := hostCmd(t, &memOwner{}, "", "--deploy-dir", deployDir(t), "--age-recipient", rcpt)
		check(t, r.code, r.stderr)
	})
}
