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

	"golang.org/x/term"

	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/kit"
)

const kitUsage = `usage: dashboard setup kit [--age-recipient age1…] [--only-list] [--deploy-dir DIR]

The recovery kit: everything a restore on a new machine needs, with where each item
lives. Run it at the end of setup, in a terminal on the host.

  --age-recipient age1…  (recommended) you made the age key on the recovery workstation
                         with age-keygen, so this host never sees the private key. Setup
                         prints a one-line check to run there, and writes the recipient to
                         backup.env only after you type back the code it prints.
  (default)              setup makes the age key in memory and shows the private key once,
                         on this terminal. It is written nowhere: no file, log or variable.
                         You save it, then type back its last 8 characters; only then is
                         BACKUP_AGE_RECIPIENT written. Anything else writes nothing and
                         discards the key.
  --only-list            prints what the kit holds and where each item lives, without any
                         value. Writes nothing and makes no key.

When BACKUP_AGE_RECIPIENT is already set, setup never changes it and never makes a key;
it shows the recipient and the rest of the kit. No option replaces it.

Secret values are printed only to a terminal, and only after you confirm that no one
else can see the screen. A private key is never accepted as an argument. Setup writes
only BACKUP_AGE_RECIPIENT, and restarts nothing.

Flags:
`

// Seams for tests: the real ones are used in production.
var (
	kitNewKey         = kit.NewKey
	kitProve          = kit.Prove
	kitStdoutTerminal = func(w io.Writer) bool {
		f, ok := w.(*os.File)
		return ok && term.IsTerminal(int(f.Fd()))
	}
	kitNotify = func(c chan<- os.Signal) func() {
		signal.Notify(c, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		return func() { signal.Stop(c) }
	}
	kitExit = os.Exit
)

// clearScreen moves home, clears the screen and asks the terminal to drop its scrollback
// (ESC[3J, honoured by xterm-compatible terminals; a multiplexer or a session recorder may
// keep its own copy).
const clearScreen = "\x1b[H\x1b[2J\x1b[3J"

const kitNothing = "Nothing was written, and the key is discarded: run `scripts/setup kit` again for a new key."

// kitFirstBackup says when backups start once the recipient is written.
const kitFirstBackup = `Setup restarted nothing. The backup service reads backup.env only when its container is
created, and then backs up at once and every hour after. So the first backup encrypted to
this recipient happens at the first of these:
  - you recreate the backup service, in the deploy directory (server/deploy):
      docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate backup
  - the stack starts for the first time (docs/deploy/fresh-install.md step 6);
  - the updater, if you turned it on, installs a new image (it takes a backup first).
A backup container that is already running keeps its old settings until it is recreated.`

// runKit is `dashboard setup kit`. Exit codes: 0 done, 1 refused or failed (nothing
// written), 2 usage.
func runKit(_ context.Context, args []string, deps Deps) int {
	fs := flag.NewFlagSet("setup kit", flag.ContinueOnError)
	fs.SetOutput(deps.Stderr)
	fs.Usage = func() {
		fmt.Fprint(deps.Stderr, kitUsage)
		fs.PrintDefaults()
	}
	for _, a := range args {
		if kit.LooksPrivate(a) {
			fmt.Fprintln(deps.Stderr, "setup kit: an argument holds an age private key. Setup never takes one; it is now in your shell history, "+
				"so treat that key as exposed and make a new one. Nothing was written.")
			return 2
		}
	}
	var dir, recipient string
	var onlyList bool
	fs.StringVar(&dir, "deploy-dir", ".", "the deployment directory (server/deploy)")
	fs.StringVar(&recipient, "age-recipient", "", "the public recipient of an age key you made on the recovery workstation (recommended)")
	fs.BoolVar(&onlyList, "only-list", false, "print what the kit holds and where, without any value; write nothing")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	usageErr := func(format string, a ...any) int {
		fmt.Fprintf(deps.Stderr, "setup kit: "+format+"\n", a...)
		return 2
	}
	if fs.NArg() > 0 {
		return usageErr("unexpected argument %q", fs.Arg(0))
	}
	if onlyList && recipient != "" {
		return usageErr("--only-list writes nothing, so it takes no --age-recipient")
	}
	if recipient != "" {
		if err := kit.CheckRecipient(recipient); err != nil {
			return usageErr("--age-recipient: %v", err)
		}
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(deps.Stderr, "setup kit: "+format+"\n", a...)
		return 1
	}
	if info, err := os.Lstat(filepath.Join(dir, "backup.env")); err != nil || !info.Mode().IsRegular() {
		return fail("%s has no backup.env: run `scripts/setup host --yes` first (docs/deploy/fresh-install.md step 5). Nothing was written", dir)
	}
	k := &kitRun{deps: deps, dir: dir}
	k.inTerm = deps.IsTerminal != nil && deps.IsTerminal(deps.StdinFD) && deps.Stdin != nil
	k.outTerm = kitStdoutTerminal(deps.Stdout)
	if onlyList {
		fmt.Fprintln(deps.Stdout, "The recovery kit holds these items (no values are shown):")
		_ = kit.WriteList(deps.Stdout, kit.Read(dir, false), false)
		return 0
	}
	// The adopt rule: an existing recipient is never changed and no key is ever made.
	if current := kit.EnvValue(dir, "backup.env", kit.RecipientKey); current != "" {
		return k.adopt(current, recipient)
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

	mu       sync.Mutex
	stopped  bool // an interrupt arrived: nothing more is written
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
		if k.written {
			fmt.Fprintln(k.deps.Stderr, "\nsetup kit: interrupted after BACKUP_AGE_RECIPIENT was written, with the key already confirmed.")
		} else {
			fmt.Fprintln(k.deps.Stderr, "\nsetup kit: interrupted. "+kitNothing)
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

// line reads one typed line, a byte at a time so nothing after it is consumed.
func (k *kitRun) line() (string, error) {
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

// ask flushes what is waiting on the terminal, so text pasted earlier cannot answer, then
// asks for a typed "yes".
func (k *kitRun) ask(question string) bool {
	flush := k.deps.FlushInput
	if flush == nil {
		flush = flushInput
	}
	if err := flush(k.deps.StdinFD); err != nil {
		k.out("Could not clear what is waiting on the terminal (%v), so setup does not ask.\n", err)
		return false
	}
	k.out("%s Type yes: ", question)
	answer, err := k.line()
	return err == nil && answer == "yes"
}

const privateQuestion = "The next screen holds secrets. Is this screen private: no one else watching, no screen sharing, no recording?"

// generate is the default path: a key made in memory, shown once, confirmed, proved, and
// only then its recipient written.
func (k *kitRun) generate() int {
	if !k.inTerm || !k.outTerm {
		return k.fail("making the backup key needs a terminal for both input and output: setup shows the private key once, on the screen, " +
			"and never into a file, a pipe or a log. Nothing was written and no key was made. Run `scripts/setup kit` in a terminal, " +
			"or make the key on the recovery workstation (age-keygen -o dashboard.agekey) and run `scripts/setup kit --age-recipient age1…`")
	}
	stop := k.guard()
	defer stop()
	if err := kitHarden(); err != nil {
		return k.fail("%v. Nothing was written and no key was made", err)
	}
	k.out("Setup will make the backup age key now. Backups are encrypted to its public recipient; only its private key opens them.\n" +
		"The private key is shown once, here, and written nowhere. Have offline storage ready (two copies).\n" +
		"The recommended way keeps the key off this host altogether: make it on the recovery workstation and run\n" +
		"`scripts/setup kit --age-recipient age1…`.\n")
	if kitSwapOn() {
		k.out("Note: this host has swap turned on. The kernel may write this process's memory, the key included, to swap,\n" +
			"and setup cannot prevent that. Prefer --age-recipient, or a host with encrypted swap or none.\n")
	}
	if !k.ask(privateQuestion) {
		return k.fail("not confirmed. Nothing was written and no key was made")
	}
	key, err := kitNewKey()
	if err != nil {
		return k.fail("%v. Nothing was written", err)
	}
	k.out("\nThe backup private key, shown once:\n\n  %s\n\nIts public recipient: %s\n\n", key.Private(), key.Recipient())
	k.out("Save the private key now: as an age identity file (one line, for example dashboard.agekey) in offline recovery\n" +
		"storage, with a second offline copy. Whoever holds it can read every backup. If it is lost, every backup is lost.\n" +
		"Press Enter once it is saved. Setup then clears the screen and asks for its last 8 characters, from your saved copy.")
	if _, err := k.line(); err != nil {
		k.out(clearScreen)
		return k.fail("no answer. %s", kitNothing)
	}
	k.out(clearScreen)
	flush := k.deps.FlushInput
	if flush == nil {
		flush = flushInput
	}
	if err := flush(k.deps.StdinFD); err != nil {
		return k.fail("could not clear what is waiting on the terminal (%v). %s", err, kitNothing)
	}
	k.out("Type the last %d characters of the private key, from your saved copy (input hidden): ", kit.TailLength)
	typed, err := k.deps.ReadPassword(k.deps.StdinFD)
	k.out("\n")
	if err != nil || !kit.ConfirmsTail(key, string(typed)) {
		return k.fail("that is not how the key ends, so it may not be saved. %s", kitNothing)
	}
	recipient := key.Recipient()
	if err := kitProve(recipient, key); err != nil {
		return k.fail("checking the key failed: %v. %s", err, kitNothing)
	}
	k.out("The key opens what is encrypted to its recipient.\n")
	if code := k.write(recipient); code != 0 {
		return code
	}
	// The identity is not referenced after this; the process ends when the kit is shown.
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
		"On the workstation that holds the private key, run this one line (with the path of your key file):\n\n  %s\n\n"+
		"It prints a 10-character code. Type the code here: ", recipient, ch.Command("<your key file>"))
	typed, err := k.line()
	if err != nil || !ch.Matches(typed) {
		return k.fail("that is not the code, so this recipient may not match your key. Nothing was written. " +
			"Check that you copied the age1… line age-keygen printed for that key file, then run again")
	}
	k.out("The code matches: your key opens what is encrypted to this recipient.\n")
	if code := k.write(recipient); code != 0 {
		return code
	}
	return k.showRest(false)
}

// write sets BACKUP_AGE_RECIPIENT in backup.env, only when it is still unset, under the
// interrupt lock, and reads it back.
func (k *kitRun) write(recipient string) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.stopped {
		return k.fail("interrupted. %s", kitNothing)
	}
	if kit.EnvValue(k.dir, "backup.env", kit.RecipientKey) != "" {
		return k.fail("BACKUP_AGE_RECIPIENT appeared in backup.env while setup ran; it is kept as it is. %s", kitNothing)
	}
	owner := k.deps.Owner
	if owner == nil {
		owner = hostfiles.SystemOwner()
	}
	pl := hostfiles.NewPlanner(k.dir, owner)
	pl.Env("backup.env", "backup.env.example", []hostfiles.KV{{Key: kit.RecipientKey, Value: recipient}})
	p, err := pl.Plan()
	if err != nil {
		return k.fail("%v. %s", err, kitNothing)
	}
	ok := false
	for _, a := range p.Actions {
		switch {
		case a.Key == kit.RecipientKey && a.Kind == hostfiles.Update:
			ok = true
		case a.Kind == hostfiles.Conflict:
			return k.fail("backup.env: %s. %s", a.Detail, kitNothing)
		}
	}
	if !ok {
		return k.fail("backup.env cannot take BACKUP_AGE_RECIPIENT. %s", kitNothing)
	}
	if err := p.Apply(); err != nil {
		return k.fail("writing backup.env failed: %v. %s", err, kitNothing)
	}
	k.written = true
	if kit.EnvValue(k.dir, "backup.env", kit.RecipientKey) != recipient {
		return k.fail("backup.env does not read back the recipient just written; check it by hand")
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
	k.out("\nPress Enter to clear the screen.")
	_, _ = k.line()
	k.out(clearScreen)
	k.out("Screen cleared. `scripts/setup kit --only-list` shows where each item lives, without values.\n")
	return 0
}
