package setup

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"filippo.io/age"
	"golang.org/x/term"

	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/kit"
)

const kitUsage = `usage: dashboard setup kit [--age-recipient age1…] [--only-list] [--deploy-dir DIR]

The recovery kit: everything a restore on a new machine needs, with where each item
lives. Run it at the end of setup, in a terminal on the host.

  --age-recipient age1…  (recommended) you made the age key on the recovery workstation
                         with age-keygen -pq=false (plain age-keygen on age 1.3 or older:
                         backups take only a classic age1… key), so this host never sees
                         the private key. Setup prints a short encrypted block to paste
                         into ` + "`age -d -i <key file>`" + `
                         there, and writes the recipient to backup.env only after you
                         type back the code it prints.
  (default)              setup makes the age key in memory and shows the private key once,
                         on this terminal. It is written nowhere: no file, log or variable.
                         You save it, then paste the whole key back from the file you
                         saved; setup checks that copy with age's own parser and that it
                         opens what is encrypted to the recipient. Only then is
                         BACKUP_AGE_RECIPIENT written. A paste that fails the check can
                         be tried again, three tries in all; after the third, nothing is
                         written and the key is discarded.
  --only-list            prints what the kit holds and where each item lives, without any
                         value. Writes nothing and makes no key.

When BACKUP_AGE_RECIPIENT is already set, in any spelling, setup never changes it and
never makes a key; a line it cannot read safely is named, for you to fix by hand. No
option replaces a recipient.

Secret values are printed only to a terminal, and only after you confirm that no one
else can see the screen. A private key is never accepted as an argument. Setup writes
only BACKUP_AGE_RECIPIENT, and restarts nothing.

Flags:
`

// Seams for tests: the real ones are used in production.
var (
	kitNewKey         = kit.NewKey
	kitProve          = func(recipient string, id age.Identity) error { return kit.Prove(recipient, id) }
	kitHardenFn       = kitHarden
	kitHideInput      = hideInput
	kitStdoutTerminal = func(w io.Writer) bool {
		f, ok := w.(*os.File)
		return ok && term.IsTerminal(int(f.Fd()))
	}
	kitNotify = func(c chan<- os.Signal) func() {
		signal.Notify(c, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		return func() { signal.Stop(c) }
	}
	kitExit = os.Exit
	// kitAfterWrite runs between writing backup.env and reading it back (a test seam).
	kitAfterWrite = func() {}
)

// clearScreen moves home, clears the screen and asks the terminal to drop its scrollback
// (ESC[3J, honoured by xterm-compatible terminals; a multiplexer or a session recorder may
// keep its own copy).
const clearScreen = "\x1b[H\x1b[2J\x1b[3J"

// kitNoKey ends a refusal before any key exists; kitDiscarded one after the key was shown
// (review F-5 of #133: the admin may hold a saved copy that will never open anything).
const (
	kitNoKey     = "Nothing was written and no key was made."
	kitDiscarded = "Nothing was written, and the key is discarded. Destroy the copy you saved: it opens nothing. Run `scripts/setup kit` again for a new key."
)

// kitAttempts is how many times the admin may paste the saved key back before it is
// discarded (review N2-2 of #133).
const kitAttempts = 3

// kitPlaceholderRecipient stands for the recipient in the dry run of the write that happens
// before any key exists. It is never written.
const kitPlaceholderRecipient = "age1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq"

// kitFirstBackup says when backups start once the recipient is written.
const kitFirstBackup = `Setup restarted nothing. The backup service reads backup.env only when its container is
created. Once the recipient is set, it catches up when a backup is due and then follows
the configured schedule. The first scheduled backup encrypted to
this recipient can happen after any of these:
  - any ` + "`docker compose … up -d`" + ` in the deploy directory (server/deploy), which recreates a service
    whose env file changed, for example:
      docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate backup
  - the stack starts for the first time (docs/deploy/fresh-install.md step 6);
  - the updater, if you turned it on, installs a new image (it takes a backup first).
A backup container that is already running keeps its old settings until it is recreated.`

const kitPrivateKeyArg = "setup kit: an argument holds an age private key. Setup never takes one. It is now in your shell history and, " +
	"when run with sudo, in the sudo log (the journal or /var/log/auth.log), so treat that key as exposed and make a new one. Nothing was written."

// runKit is `dashboard setup kit`. Exit codes: 0 done, 1 refused or failed (nothing
// written), 2 usage. No argument is ever repeated in a message (review N-9 of #133).
func runKit(_ context.Context, args []string, deps Deps) int {
	fs := flag.NewFlagSet("setup kit", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // the flag package quotes what it cannot parse
	fs.Usage = func() {
		fmt.Fprint(deps.Stderr, kitUsage)
		fs.SetOutput(deps.Stderr)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
	}
	for _, a := range args {
		if kit.LooksPrivate(a) {
			fmt.Fprintln(deps.Stderr, kitPrivateKeyArg)
			return 2
		}
	}
	var dir, recipient string
	var onlyList, inMux bool
	fs.StringVar(&dir, "deploy-dir", ".", "the deployment directory (server/deploy)")
	fs.StringVar(&recipient, "age-recipient", "", "the public recipient of an age key you made on the recovery workstation (recommended)")
	fs.BoolVar(&onlyList, "only-list", false, "print what the kit holds and where, without any value; write nothing")
	fs.BoolVar(&inMux, "in-multiplexer", false, "set by scripts/setup when it runs inside tmux or screen, whose history keeps what is shown")
	usageErr := func(msg string) int {
		fmt.Fprintln(deps.Stderr, "setup kit: "+msg)
		return 2
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return usageErr("the arguments could not be read (they are not repeated here). See `dashboard setup kit -h`.")
	}
	if fs.NArg() > 0 {
		return usageErr("it takes no other arguments (not repeated here). See `dashboard setup kit -h`.")
	}
	if onlyList && recipient != "" {
		return usageErr("--only-list writes nothing, so it takes no --age-recipient")
	}
	if recipient != "" {
		if err := kit.CheckRecipient(recipient); err != nil {
			return usageErr("--age-recipient: " + err.Error())
		}
	}
	k := &kitRun{deps: deps, dir: dir, inMux: inMux}
	if info, err := os.Lstat(filepath.Join(dir, "backup.env")); err != nil || !info.Mode().IsRegular() {
		return k.fail("%s has no backup.env (as a regular file): run `scripts/setup host --yes` first (docs/deploy/fresh-install.md step 5). %s", dir, kitNoKey)
	}
	k.inTerm = deps.IsTerminal != nil && deps.IsTerminal(deps.StdinFD) && deps.Stdin != nil
	k.outTerm = kitStdoutTerminal(deps.Stdout)
	if onlyList {
		fmt.Fprintln(deps.Stdout, "The recovery kit holds these items (no values are shown):")
		_ = kit.WriteList(deps.Stdout, kit.Read(dir, false), false)
		return 0
	}
	// The adopt rule, absolute: an existing recipient is never changed and no key is ever
	// made. A line that cannot be read safely stops the run before anything happens.
	current, err := kit.ReadRecipient(dir)
	if err != nil {
		return k.fail("%v. %s", err, kitNoKey)
	}
	if current != "" {
		return k.adopt(current, recipient)
	}
	// Everything that can refuse the write is checked before a key exists (review F-5).
	if _, err := k.planWrite(kitPlaceholderRecipient); err != nil {
		return k.fail("%v. %s", err, kitNoKey)
	}
	if recipient != "" {
		return k.withRecipient(recipient)
	}
	return k.generate()
}

type kitRun struct {
	deps            Deps
	dir             string
	inTerm, outTerm bool
	inMux           bool

	mu       sync.Mutex
	stopped  bool // an interrupt arrived: nothing more is written
	shown    bool // the private key has been on the screen
	written  bool
	termSave *term.State
}

// guard catches an interrupt, a hang-up or a kill request for the rest of the run: it
// restores the terminal (echo may be off mid-question), says what was written, and exits.
// An interrupt never lands inside the write: write holds the same lock.
func (k *kitRun) guard() func() {
	if k.inTerm {
		if st, err := term.GetState(k.deps.StdinFD); err == nil {
			k.termSave = st
		}
	}
	c := make(chan os.Signal, 1)
	stop := kitNotify(c)
	done := make(chan struct{})
	go func() {
		select {
		case <-c:
		case <-done:
			return
		}
		k.mu.Lock()
		defer k.mu.Unlock()
		k.stopped = true
		if k.termSave != nil {
			_ = term.Restore(k.deps.StdinFD, k.termSave)
		}
		switch {
		case k.written:
			fmt.Fprintln(k.deps.Stderr, "\nsetup kit: interrupted after BACKUP_AGE_RECIPIENT was written, with the key already confirmed.")
		case k.shown:
			fmt.Fprintln(k.deps.Stderr, "\nsetup kit: interrupted. "+kitDiscarded)
		default:
			fmt.Fprintln(k.deps.Stderr, "\nsetup kit: interrupted. "+kitNoKey)
		}
		kitExit(130)
	}()
	return func() { stop(); close(done) }
}

func (k *kitRun) out(format string, a ...any) { fmt.Fprintf(k.deps.Stdout, format, a...) }

func (k *kitRun) fail(format string, a ...any) int {
	fmt.Fprintf(k.deps.Stderr, "setup kit: "+format+"\n", a...)
	return 1
}

// flush discards what is waiting on the terminal, so nothing typed or pasted ahead can
// answer the next question (review F-4 of #133).
func (k *kitRun) flush() error {
	flush := k.deps.FlushInput
	if flush == nil {
		flush = flushInput
	}
	if err := flush(k.deps.StdinFD); err != nil {
		return fmt.Errorf("could not clear what is waiting on the terminal (%v)", err)
	}
	return nil
}

// line flushes before showing the prompt, then reads one line without consuming later input.
func (k *kitRun) line(prompt string) (string, error) {
	if err := k.flush(); err != nil {
		return "", err
	}
	k.out("%s", prompt)
	var b []byte
	one := make([]byte, 1)
	for len(b) < 4096 {
		n, err := k.deps.Stdin.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				return strings.TrimSpace(string(b)), nil
			}
			b = append(b, one[0])
			continue
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("line too long")
}

// hidden disables echo and flushes before showing the prompt. On Linux, a flush
// can discard a freshly typed Ctrl-C before the terminal turns it into SIGINT.
func (k *kitRun) hidden(prompt string) ([]byte, error) {
	restore, err := kitHideInput(k.deps.StdinFD)
	if err != nil {
		return nil, err
	}
	defer restore()
	if err := k.flush(); err != nil {
		return nil, err
	}
	k.out("%s", prompt)
	b, err := k.deps.ReadPassword(k.deps.StdinFD)
	k.out("\n")
	return b, err
}

// ask asks for a typed "yes", after flushing what is waiting.
func (k *kitRun) ask(question string) bool {
	answer, err := k.line(question + " Type yes: ")
	if err != nil {
		k.out("\n%v, so setup does not go on.\n", err)
		return false
	}
	return answer == "yes"
}

const privateQuestion = "The next screen holds secrets. Is this screen private: no one else watching, no screen sharing, no recording?"

// copiesWarning is said before the private-screen question, while the admin can still
// choose another way (review F-3 of #133).
func (k *kitRun) copiesWarning() {
	k.out("Setup clears the screen after you save the key, but a copy may stay where setup cannot reach it: your terminal's\n" +
		"scrollback (if it ignores the clear), tmux or screen history, an SSH client's session log, or a session recorder.\n" +
		"If any of these applies, answer no, and use `scripts/setup kit --age-recipient age1…` with a key made on the\n" +
		"recovery workstation instead.\n")
	if k.inMux {
		k.out("This terminal is inside tmux or screen (scripts/setup saw it): their history keeps what is shown on screen.\n" +
			"Answer no, and run setup outside tmux or screen, or use --age-recipient.\n")
	}
}

// generate is the default path: a key made in memory, shown once, read back whole from the
// admin's saved copy and checked with age, proved, and only then its recipient written.
func (k *kitRun) generate() int {
	if !k.inTerm || !k.outTerm {
		return k.fail("making the backup key needs a terminal for both input and output: setup shows the private key once, on the screen, " +
			"and never into a file, a pipe or a log. Nothing was written and no key was made. Run `scripts/setup kit` in a terminal, " +
			"or make the key on the recovery workstation (age-keygen -pq=false -o dashboard.agekey; plain age-keygen on age 1.3 or older) " +
			"and run `scripts/setup kit --age-recipient age1…`")
	}
	stop := k.guard()
	defer stop()
	if err := kitHardenFn(); err != nil {
		return k.fail("%v. %s", err, kitNoKey)
	}
	k.out("Setup will make the backup age key now. Backups are encrypted to its public recipient; only its private key opens them.\n" +
		"The private key is shown once, here, and written nowhere. Have offline storage ready (two copies).\n" +
		"The recommended way keeps the key off this host altogether: make it on the recovery workstation and run\n" +
		"`scripts/setup kit --age-recipient age1…`.\n")
	if kitSwapOn() {
		k.out("Note: this host has swap turned on. The kernel may write this process's memory, the key included, to swap,\n" +
			"and setup cannot prevent that. Prefer --age-recipient, or a host with encrypted swap or none.\n")
	}
	k.copiesWarning()
	if !k.ask(privateQuestion) {
		return k.fail("not confirmed. %s", kitNoKey)
	}
	key, err := kitNewKey()
	if err != nil {
		return k.fail("%v. %s", err, kitNoKey)
	}
	k.mu.Lock()
	k.shown = true
	k.mu.Unlock()
	// The key alone on its line, flush left: that line is exactly what an age identity file
	// holds (review F-1 of #133).
	k.out("\nThe backup private key, shown once. It is the next line, by itself:\n\n%s\n\n", key.Private())
	k.out("Its public recipient: %s\n\n", key.Recipient())
	k.out("Save that line exactly as it is, as the only line of a file (for example dashboard.agekey) in offline recovery\n" +
		"storage, with a second offline copy: from AGE-SECRET-KEY-1 to its last character, nothing before or after it.\n" +
		"Whoever holds it can read every backup. If it is lost, every backup is lost.\n")
	// Read with echo off, so a key pasted here to test the paste is not shown a second time
	// (review N2-6 of #133). What was typed is discarded.
	enter, err := k.hidden("Press Enter once it is saved. Setup then clears the screen and asks you to paste the key back from that file.")
	for i := range enter {
		enter[i] = 0
	}
	if err != nil {
		k.out(clearScreen)
		return k.fail("no answer (%v). %s", err, kitDiscarded)
	}
	k.out(clearScreen)
	recipient := key.Recipient()
	var id *age.X25519Identity
	// Up to kitAttempts pastes against the same key, each checked in full after what was
	// waiting is discarded; the key is discarded only after the last (review N2-2 of #133).
	for attempt := 1; ; attempt++ {
		prompt := "Paste the private key back from the file you saved, not from this screen: open the file, copy its one line,\n" +
			"and paste it here (input hidden): "
		if attempt > 1 {
			prompt = fmt.Sprintf("Paste the line from your saved file again, after fixing the file if it needs it (attempt %d of %d, input hidden): ", attempt, kitAttempts)
		}
		typed, err := k.hidden(prompt)
		if err != nil {
			return k.fail("no key was read back (%v). %s", err, kitDiscarded)
		}
		got, err := kit.CheckTyped(typed, recipient)
		for i := range typed {
			typed[i] = 0
		}
		what := "that is not a working copy of the key"
		if err == nil {
			if err = kitProve(recipient, got); err != nil {
				what = "checking the key failed"
			}
		}
		if err == nil {
			id = got
			break
		}
		if attempt == kitAttempts {
			return k.fail("%s: %v. That was the last of %d attempts. %s", what, err, kitAttempts, kitDiscarded)
		}
		k.out("%s: %v.\nThe key is kept for now: nothing was written.\n", what, err)
	}
	k.out("Your saved copy is a working key: it opens what is encrypted to its recipient.\n")
	code := k.write(recipient)
	// Nothing refers to the key after the write (review N-11 of #133); the process ends
	// once the rest of the kit is shown.
	key, id = nil, nil
	_, _ = key, id
	if code != 0 {
		return code
	}
	return k.showRest(true)
}

// withRecipient is the --age-recipient path: the host never sees the private key, so the
// admin proves the recipient is theirs by decrypting a code on the workstation.
func (k *kitRun) withRecipient(recipient string) int {
	if !k.inTerm {
		return k.fail("the check needs a terminal to type its answer in. Nothing was written")
	}
	stop := k.guard()
	defer stop()
	ch, err := kit.NewChallenge(recipient, k.deps.Random)
	if err != nil {
		return k.fail("%v. Nothing was written", err)
	}
	k.out("Before backups are encrypted to %s, check that it is the recipient of your key.\n"+
		"On the workstation that holds the private key, run:\n\n  age -d -i <your key file>\n\n"+
		"and paste this whole block into it, from the BEGIN line to the END line. Then end the input: Ctrl-D on Linux\n"+
		"and macOS; Ctrl-Z, then Enter, on Windows. age prints a 10-character code.\n\n%s\n\n", recipient, ch.Armored)
	typed, err := k.line("Type the code here: ")
	if err != nil || !ch.Matches(typed) {
		return k.fail("that is not the code, so this recipient may not match your key. Nothing was written. " +
			"Check that you copied the age1… line for that key file (age-keygen -y <your key file> prints it again), then run again. " +
			"If you cannot run age there, run `scripts/setup kit` without --age-recipient instead: it makes the key on this host and shows it once")
	}
	k.out("The code matches: your key opens what is encrypted to this recipient.\n")
	if code := k.write(recipient); code != 0 {
		return code
	}
	return k.showRest(false)
}

// planWrite plans setting BACKUP_AGE_RECIPIENT to value, from no template: only the
// shipped placeholder and an empty value count as unset. It refuses anything but a plain
// update of that one key.
func (k *kitRun) planWrite(value string) (*hostfiles.Plan, error) {
	owner := k.deps.Owner
	if owner == nil {
		owner = hostfiles.SystemOwner()
	}
	pl := hostfiles.NewPlanner(k.dir, owner)
	pl.Placeholder(kit.RecipientKey, kit.Placeholder)
	pl.Env("backup.env", "", []hostfiles.KV{{Key: kit.RecipientKey, Value: value}})
	p, err := pl.Plan()
	if err != nil {
		return nil, err
	}
	ok := false
	for _, a := range p.Actions {
		switch {
		case a.Kind == hostfiles.Conflict && a.Key == kit.RecipientKey:
			return nil, errors.New("backup.env holds a BACKUP_AGE_RECIPIENT setup will not replace")
		case a.Kind == hostfiles.Conflict:
			return nil, fmt.Errorf("backup.env: %s", a.Detail)
		case a.Key == kit.RecipientKey && a.Kind == hostfiles.Update:
			ok = true
		}
	}
	if !ok {
		return nil, errors.New("backup.env cannot take BACKUP_AGE_RECIPIENT")
	}
	return p, nil
}

// write sets BACKUP_AGE_RECIPIENT in backup.env, only when it is still unset, under the
// interrupt lock and a file lock on backup.env (review N-2 of #133), and reads it back.
func (k *kitRun) write(recipient string) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	nothing := kitNoKey
	if k.shown {
		nothing = kitDiscarded
	}
	if k.stopped {
		return k.fail("interrupted. %s", nothing)
	}
	unlock, err := kitLockFile(filepath.Join(k.dir, "backup.env"))
	if err != nil {
		return k.fail("cannot lock backup.env (%v). %s", err, nothing)
	}
	defer unlock()
	if current, err := kit.ReadRecipient(k.dir); err != nil || current != "" {
		if err == nil {
			err = errors.New("BACKUP_AGE_RECIPIENT appeared in backup.env while setup ran; it is kept as it is")
		}
		return k.fail("%v. %s", err, nothing)
	}
	p, err := k.planWrite(recipient)
	if err != nil {
		return k.fail("%v. %s", err, nothing)
	}
	if err := p.Apply(); errors.Is(err, hostfiles.ErrWritten) {
		// The recipient is in backup.env: the read-back below decides, and the key is kept.
		k.out("\nWarning: %v.\n", err)
	} else if err != nil {
		return k.fail("writing backup.env failed: %v. %s", err, nothing)
	}
	k.written = true
	kitAfterWrite()
	if got, err := kit.ReadRecipient(k.dir); err != nil || got != recipient {
		// The write happened: the recipient is in backup.env, and the backup service may
		// use it from its next start, so the key must be kept (review N2-3 of #133).
		keep := "Keep the key you saved"
		if !k.shown {
			keep = "Keep the key on your workstation"
		}
		return k.fail("BACKUP_AGE_RECIPIENT=%s was written to backup.env, but reading the file back does not find it as the one setting. "+
			"%s: it opens what is encrypted to that recipient. Open backup.env and leave exactly one line BACKUP_AGE_RECIPIENT=%s", recipient, keep, recipient)
	}
	k.out("\nWrote BACKUP_AGE_RECIPIENT=%s to backup.env.\n%s\n", recipient, kitFirstBackup)
	return 0
}

// adopt is an install whose recipient is set: it is shown, never changed, and no key is
// made, whatever flags were given.
func (k *kitRun) adopt(current, given string) int {
	k.out("BACKUP_AGE_RECIPIENT is already set in backup.env:\n  %s\n"+
		"Setup never changes it and never makes a new key: every backup is encrypted to it, so it opens only with its\n"+
		"private key, which is wherever it was saved when the key was made. Setup does not have it. Replacing the key\n"+
		"is not part of setup.\n", current)
	if err := kit.CheckRecipient(current); err != nil {
		k.out("Warning: it is not a valid age recipient (%v), so the backup service cannot encrypt to it. Fix it by hand in backup.env.\n", err)
	}
	if given != "" && given != current {
		return k.fail("--age-recipient differs from the recipient in backup.env, which is kept as it is. Nothing was written")
	}
	return k.showRest(false)
}

// showRest prints the rest of the kit: with values only on a terminal, both ways, and
// once the screen is confirmed private (confirmed: asked already in this run).
func (k *kitRun) showRest(confirmed bool) int {
	items := kit.Read(k.dir, false)
	if !k.inTerm || !k.outTerm {
		k.out("\nThe rest of the recovery kit (values are shown only when setup runs in a terminal):\n")
		_ = kit.WriteList(k.deps.Stdout, items, false)
		return 0
	}
	if !confirmed && !k.ask("\n"+privateQuestion) {
		k.out("\nThe rest of the recovery kit, without values:\n")
		_ = kit.WriteList(k.deps.Stdout, items, false)
		return 0
	}
	k.out("\nThe rest of the recovery kit. Copy the values to your offline recovery storage, beside the private key:\n")
	_ = kit.WriteList(k.deps.Stdout, kit.Read(k.dir, true), true)
	_, _ = k.line("\nPress Enter to clear the screen.")
	k.out(clearScreen)
	k.out("Screen cleared. `scripts/setup kit --only-list` shows where each item lives, without values.\n")
	return 0
}
