package setup

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"filippo.io/age"

	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/kit"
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

// kitOpts is the terminal a run sees.
type kitOpts struct {
	inTerm, outTerm bool
	stdin           io.Reader                        // what is typed, line by line
	password        func(k *kit.Key) ([]byte, error) // what is typed hidden (the tail)
	flushErr        error
	prove           func(string, *kit.Key) error
	stdout          *bytes.Buffer // nil: a new one
	exited          chan struct{} // closed when the interrupt guard exits
}

type kitResult struct {
	code           int
	stdout, stderr string
	keys           []*kit.Key // every key the run made
	exits          []int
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
	saved := []any{kitNewKey, kitStdoutTerminal, kitNotify, kitExit, kitProve}
	t.Cleanup(func() {
		kitNewKey = saved[0].(func() (*kit.Key, error))
		kitStdoutTerminal = saved[1].(func(io.Writer) bool)
		kitNotify = saved[2].(func(chan<- os.Signal) func())
		kitExit = saved[3].(func(int))
		kitProve = saved[4].(func(string, *kit.Key) error)
	})
	kitNewKey = func() (*kit.Key, error) {
		k, err := kit.NewKey()
		mu.Lock()
		res.keys = append(res.keys, k)
		mu.Unlock()
		return k, err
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
			if opts.password == nil {
				return nil, io.EOF
			}
			return opts.password(lastKey())
		},
		Stdin:      stdin,
		Owner:      owner,
		FlushInput: func(int) error { return opts.flushErr },
	}
	res.code = Run(context.Background(), append([]string{"kit", "--deploy-dir", dir}, args...), deps)
	res.stdout, res.stderr = out.String(), errOut.String()
	return res
}

func tailOf(k *kit.Key) []byte {
	p := k.Private()
	return []byte(p[len(p)-kit.TailLength:])
}

func rightTail(k *kit.Key) ([]byte, error) { return tailOf(k), nil }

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

// keyForms are the spellings of a private key's secret part a leak could take.
func keyForms(k *kit.Key) []string {
	p := k.Private()
	data := p[len("AGE-SECRET-KEY-1") : len(p)-6] // without the prefix and the checksum
	return []string{p, strings.ToLower(p), data, strings.ToLower(data)}
}

// assertKeyNowhere checks that no byte written under dir, no captured stream (except the
// one place the key is meant to be shown) and no environment variable holds the key.
func assertKeyNowhere(t *testing.T, dir string, k *kit.Key, streams ...string) {
	t.Helper()
	for path, body := range snapshot(t, dir) {
		for _, f := range keyForms(k) {
			if strings.Contains(body, f) {
				t.Errorf("%s holds the private key", path)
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

func recipientIn(t *testing.T, dir string) string {
	t.Helper()
	return kit.EnvValue(dir, "backup.env", kit.RecipientKey)
}

// The default path, as the admin goes through it: private screen, the key shown once,
// saved, the tail typed back, then the recipient written and the rest of the kit shown.
func TestKitDefaultShowsTheKeyOnceAndWritesItsRecipientAfterTheTail(t *testing.T) {
	dir, values := kitDir(t)
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: rightTail}, nil)
	if res.code != 0 || len(res.keys) != 1 {
		t.Fatalf("exit %d, %d keys\n%s\n%s", res.code, len(res.keys), res.stdout, res.stderr)
	}
	k := res.keys[0]
	if n := strings.Count(res.stdout+res.stderr, k.Private()); n != 1 {
		t.Fatalf("the private key is shown %d times", n)
	}
	shown := strings.Index(res.stdout, k.Private())
	asked := strings.Index(res.stdout, "Type the last 8 characters")
	clear := strings.Index(res.stdout, clearScreen)
	if !(shown < clear && clear < asked) {
		t.Errorf("the screen is not cleared between showing the key and asking for its tail")
	}
	if got := recipientIn(t, dir); got != k.Recipient() {
		t.Fatalf("BACKUP_AGE_RECIPIENT = %q, want the key's recipient", got)
	}
	if !strings.Contains(res.stdout, "up -d --force-recreate backup") || !strings.Contains(res.stdout, "Setup restarted nothing") {
		t.Errorf("no restart instruction:\n%s", res.stdout)
	}
	for rel, v := range values {
		if !strings.Contains(res.stdout, "value: "+v) {
			t.Errorf("the kit does not show %s", rel)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(strings.SplitN(res.stdout, clearScreen, 3)[2]), "without values.") {
		t.Errorf("the screen is not cleared after the kit")
	}
	// Only the shown copy, on stdout: no file, no other stream, no environment variable.
	assertKeyNowhere(t, dir, k, strings.Replace(res.stdout, k.Private(), "", 1), res.stderr)
}

func TestKitDefaultWritesNothingWithoutTheRightTail(t *testing.T) {
	for name, pw := range map[string]func(*kit.Key) ([]byte, error){
		"wrong tail":     func(k *kit.Key) ([]byte, error) { b := tailOf(k); b[0] ^= 1; return b, nil },
		"seven of eight": func(k *kit.Key) ([]byte, error) { return tailOf(k)[1:], nil },
		"empty":          func(*kit.Key) ([]byte, error) { return nil, nil },
		"no answer":      func(*kit.Key) ([]byte, error) { return nil, io.EOF },
		"the start":      func(k *kit.Key) ([]byte, error) { return []byte(k.Private()[:8]), nil },
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := kitDir(t)
			before := snapshot(t, dir)
			res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: pw}, nil)
			if res.code != 1 || !strings.Contains(res.stderr, "Nothing was written, and the key is discarded") {
				t.Fatalf("exit %d\n%s", res.code, res.stderr)
			}
			if after := snapshot(t, dir); !equalFiles(before, after) {
				t.Fatal("a file changed")
			}
			assertKeyNowhere(t, dir, res.keys[0], res.stderr)
		})
	}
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

func TestKitDefaultMakesNoKeyWithoutATerminalOrAPrivateScreen(t *testing.T) {
	for name, o := range map[string]kitOpts{
		"no terminal":            {stdin: strings.NewReader("yes\n\n\n"), password: rightTail},
		"output to a pipe":       {inTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: rightTail},
		"input from a pipe":      {outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: rightTail},
		"screen not private":     {inTerm: true, outTerm: true, stdin: strings.NewReader("no\n\n\n"), password: rightTail},
		"no answer":              {inTerm: true, outTerm: true, password: rightTail},
		"terminal not flushable": {inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: rightTail, flushErr: errors.New("not a tty")},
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

// Plan item 7: the key must open what is encrypted to the recipient that is written. A
// deliberately wrong pairing (another key's recipient) writes nothing.
func TestKitDefaultWritesNothingWhenTheKeyDoesNotOpenTheRecipient(t *testing.T) {
	dir, _ := kitDir(t)
	before := snapshot(t, dir)
	other, _ := kit.NewKey()
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: rightTail,
		prove: func(_ string, k *kit.Key) error { return kit.Prove(other.Recipient(), k) }}, nil)
	if res.code != 1 || !strings.Contains(res.stderr, "checking the key failed") || !equalFiles(before, snapshot(t, dir)) {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
}

// An interrupt while the admin types the tail: the guard reports it and exits 130, and
// nothing is written even if the read then returns.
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
			return tailOf(k), nil
		}}, sig)
	if len(res.exits) != 1 || res.exits[0] != 130 {
		t.Fatalf("exits %v\n%s", res.exits, res.stderr)
	}
	if res.code != 1 || !strings.Contains(res.stderr, "interrupted. Nothing was written") || !equalFiles(before, snapshot(t, dir)) {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	assertKeyNowhere(t, dir, res.keys[0], res.stderr)
}

func recipientOf(t *testing.T) *kit.Key {
	t.Helper()
	k, err := kit.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// codeTyper answers the --age-recipient check as the admin does: it decrypts the line
// setup printed with the workstation's key, then types the code, and the lines after it.
type codeTyper struct {
	read  func() string // the output so far
	key   *kit.Key
	wrong bool
	rest  string
	buf   *strings.Reader
}

// anyPrivateKey matches a whole age private key, whichever key it is.
var anyPrivateKey = regexp.MustCompile(`(?i)AGE-SECRET-KEY-1[qpzry9x8gf2tvdw0s3jn54khce6mua7l]{58}`)

var checkLine = regexp.MustCompile(`echo ([A-Za-z0-9+/=]+) \| base64 -d \| age -d -i`)

func (c *codeTyper) Read(p []byte) (int, error) {
	if c.buf == nil {
		m := checkLine.FindStringSubmatch(c.read())
		if m == nil {
			return 0, io.EOF
		}
		sealed, _ := base64.StdEncoding.DecodeString(m[1])
		id, _ := age.ParseX25519Identity(c.key.Private())
		r, err := age.Decrypt(bytes.NewReader(sealed), id)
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
		before := snapshot(t, dir)
		ws := recipientOf(t) // the workstation's key: the host never sees its private part
		var out bytes.Buffer
		typer := &codeTyper{key: ws, wrong: wrong, rest: "yes\n\n", read: out.String}
		res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: typer, stdout: &out}, nil, "--age-recipient", ws.Recipient())
		if len(res.keys) != 0 {
			t.Fatal("the recipient path made a key")
		}
		if wrong {
			if res.code != 1 || !strings.Contains(res.stderr, "that is not the code") || !equalFiles(before, snapshot(t, dir)) {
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
		assertKeyNowhere(t, dir, ws, res.stdout, res.stderr)
		// Run again: the recipient is now set, so it is adopted, and written once only.
		again := runKitTest(t, dir, kitOpts{}, nil, "--age-recipient", ws.Recipient())
		if again.code != 0 || !strings.Contains(again.stdout, "already set") || recipientIn(t, dir) != ws.Recipient() {
			t.Fatalf("second run: exit %d\n%s\n%s", again.code, again.stdout, again.stderr)
		}
	}
}

func TestKitRefusesABadRecipientOrAPrivateKeyWithoutQuotingIt(t *testing.T) {
	k := recipientOf(t)
	r := k.Recipient()
	for name, args := range map[string][]string{
		"bad checksum":             {"--age-recipient", r[:len(r)-1] + map[bool]string{true: "q", false: "p"}[r[len(r)-1] != 'q']},
		"not a recipient":          {"--age-recipient", "age1abc"},
		"private key as recipient": {"--age-recipient", k.Private()},
		"private key as argument":  {k.Private()},
		"private key after =":      {"--age-recipient=" + k.Private()},
		"only-list with recipient": {"--only-list", "--age-recipient", r},
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := kitDir(t)
			before := snapshot(t, dir)
			res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: rightTail}, nil, args...)
			if res.code != 2 || len(res.keys) != 0 || !equalFiles(before, snapshot(t, dir)) {
				t.Fatalf("exit %d, keys %d\n%s", res.code, len(res.keys), res.stderr)
			}
			assertKeyNowhere(t, dir, k, res.stdout, res.stderr)
		})
	}
}

// The adopt rule, absolute: with BACKUP_AGE_RECIPIENT set, no flag combination and no
// answer changes it or makes a key.
func TestKitNeverChangesAnExistingRecipient(t *testing.T) {
	existing, other := recipientOf(t).Recipient(), recipientOf(t).Recipient()
	for _, value := range []string{existing, "age1notvalid"} {
		for name, args := range map[string][]string{
			"no flags":        nil,
			"same recipient":  {"--age-recipient", existing},
			"other recipient": {"--age-recipient", other},
			"only list":       {"--only-list"},
		} {
			for _, term := range []bool{true, false} {
				t.Run(value[:8]+"/"+name, func(t *testing.T) {
					dir, _ := kitDir(t)
					p := filepath.Join(dir, "backup.env")
					raw, _ := os.ReadFile(p)
					env := strings.Replace(string(raw), "BACKUP_AGE_RECIPIENT=age1...", "BACKUP_AGE_RECIPIENT="+value, 1)
					if err := os.WriteFile(p, []byte(env), 0o600); err != nil {
						t.Fatal(err)
					}
					before := snapshot(t, dir)
					res := runKitTest(t, dir, kitOpts{inTerm: term, outTerm: term, stdin: strings.NewReader("yes\nyes\n\n\n"), password: rightTail}, nil, args...)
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
					if len(args) == 2 && args[1] != value {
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

func TestKitOnlyListShowsEveryItemAndNoValue(t *testing.T) {
	dir, values := kitDir(t)
	if err := os.Remove(filepath.Join(dir, "secrets/admin/services-access-client-secret")); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\nyes\n\n\n"), password: rightTail}, nil, "--only-list")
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
	p := filepath.Join(dir, "backup.env")
	raw, _ := os.ReadFile(p)
	r := recipientOf(t).Recipient()
	_ = os.WriteFile(p, []byte(strings.Replace(string(raw), "BACKUP_AGE_RECIPIENT=age1...", "BACKUP_AGE_RECIPIENT="+r, 1)), 0o600)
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
	res := runKitTest(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: strings.NewReader("yes\n\n\n"), password: rightTail}, nil)
	if res.code != 1 || len(res.keys) != 0 || !strings.Contains(res.stderr, "scripts/setup host --yes") {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	if files := snapshot(t, dir); len(files) != 0 {
		t.Fatalf("wrote %v", files)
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
