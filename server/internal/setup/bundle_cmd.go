package setup

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"filippo.io/age"

	"officerdashboard/internal/setup/bundle"
	"officerdashboard/internal/setup/hostfiles"
)

// Version is the dashboard version recorded in an export's manifest (cmd/dashboard sets
// it from its build stamp).
var Version = "dev"

// scryptWorkFactor is age's scrypt cost for a passphrase bundle; 0 keeps age's default
// (2^18, about a second and 256 MiB). Tests lower it.
var scryptWorkFactor = 0

const composeCmd = "docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml"

const exportUsage = `usage: dashboard setup export --out FILE|- [--to-recipient age1…] [--deploy-dir DIR]

Writes one encrypted file holding this install's host files, to move it to another
machine: .env, dashboard.env, backup.env, prod-image.env, setup-state.json and every
file and directory under secrets/, with a manifest of each file's path, size, SHA-256,
mode and owner. A file setup's layout does not know is carried and flagged.

Never in it: the backup age private key (export stops if one is under the deploy
directory), the database (move it by backup and restore), registry credentials, the
Cloudflare setup token, and the updater's lock and state files.

The bundle is encrypted with age to a passphrase that export generates (140 bits) and
shows once, on the terminal; it is never saved, and you cannot choose it. With
--to-recipient it is encrypted to that age public key instead (such as the club's
offline backup key) and no passphrase is shown. FILE is created new with mode 0600; an
existing file is never replaced. With --out - the bundle goes to standard output.

Flags:
`

const importUsage = `usage: dashboard setup import [--dry-run] [--deploy-dir DIR] [--identity FILE] [--old-host-stopped HOSTNAME] BUNDLE

Checks the bundle completely (it must decrypt, and every file must match its manifest
entry) before writing anything, then writes its files into the deploy directory with
the recorded modes and owners. It only fills what is missing: a file that is already
here and identical is left as it is, and if anything here differs from the bundle it
lists the differences and writes nothing at all.

It asks for the bundle's passphrase on the terminal (or reads the age key of a
--to-recipient bundle from --identity, which must not be in the deploy directory).
Before it writes the tunnel token it needs your word that the old host is stopped:
typed at the terminal, or --old-host-stopped with the bundle's host name. It never runs
migrate, never starts a service, and never talks to Cloudflare or Discord.

Flags:
`

// launcherCheckedFlag tells export that scripts/setup checked its own standard error is
// a terminal (the container's is not). It is not listed in -h: an admin running export
// directly is checked here instead.
const launcherCheckedFlag = "launcher-checked-stderr-tty"

// printFlags is fs.PrintDefaults without the hidden flags.
func printFlags(fs *flag.FlagSet, w io.Writer, hidden ...string) {
	shown := flag.NewFlagSet(fs.Name(), flag.ContinueOnError)
	fs.VisitAll(func(f *flag.Flag) {
		for _, h := range hidden {
			if f.Name == h {
				return
			}
		}
		shown.Var(f.Value, f.Name, f.Usage)
	})
	shown.SetOutput(w)
	shown.PrintDefaults()
}

// oldHostUpdater keeps the old host's updater from restarting the stack: scripts/update
// would start the old dashboard and backup service on a newly approved image, and the
// old backups would upload stale snapshots beside the new host's.
const oldHostUpdater = "systemctl disable --now officer-dashboard-update.timer"

func runBundle(_ context.Context, args []string, deps Deps) int {
	if args[0] == "export" {
		return runExport(args[1:], deps)
	}
	return runImport(args[1:], deps)
}

// passphraseOnTerminal reports whether w is a terminal, where the passphrase may be shown.
func passphraseOnTerminal(deps Deps, w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && deps.IsTerminal != nil && deps.IsTerminal(int(f.Fd()))
}

// inside reports whether path is dir or below it.
func inside(path, dir string) bool {
	p, err1 := filepath.Abs(path)
	d, err2 := filepath.Abs(dir)
	if err1 != nil || err2 != nil {
		return true
	}
	rel, err := filepath.Rel(d, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// counter hashes and counts what passes through it.
type counter struct {
	w io.Writer
	h hash.Hash
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.h.Write(p[:n])
	c.n += int64(n)
	return n, err
}

func runExport(args []string, deps Deps) int {
	fs := flag.NewFlagSet("setup export", flag.ContinueOnError)
	fs.SetOutput(deps.Stderr)
	fs.Usage = func() {
		fmt.Fprint(deps.Stderr, exportUsage)
		printFlags(fs, deps.Stderr, launcherCheckedFlag)
	}
	var dir, out, to string
	var terminalChecked bool
	fs.StringVar(&dir, "deploy-dir", ".", "the deployment directory (server/deploy) to export")
	fs.StringVar(&out, "out", "", "the bundle file to create (never replaced), or - for standard output")
	fs.StringVar(&to, "to-recipient", "", "encrypt to this age public key (age1…) instead of a generated passphrase")
	var hostDirs, exclude []string
	fs.Func("host-deploy-dir", "the deploy directory's absolute path on the host, as .env's absolute paths name it (repeatable; default: --deploy-dir's absolute path)", func(v string) error {
		hostDirs = append(hostDirs, v)
		return nil
	})
	fs.Func("exclude", "a file never to bundle, relative to the deploy directory (repeatable; scripts/setup passes the resolved CLOUDFLARE_SETUP_TOKEN_FILE)", func(v string) error {
		exclude = append(exclude, v)
		return nil
	})
	fs.BoolVar(&terminalChecked, launcherCheckedFlag, false, "set only by scripts/setup: it checked that its own standard error, where the passphrase goes, is a terminal")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	usageErr := func(format string, a ...any) int {
		fmt.Fprintf(deps.Stderr, "setup export: "+format+"\n", a...)
		return 2
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(deps.Stderr, "setup export: "+format+"\n", a...)
		return 1
	}
	if fs.NArg() > 0 {
		return usageErr("unexpected argument %q", fs.Arg(0))
	}
	if out == "" {
		return usageErr("give --out FILE (a new file) or --out - (standard output)")
	}
	var recipient age.Recipient
	if to != "" {
		rs, err := age.ParseRecipients(strings.NewReader(to))
		if err != nil || len(rs) != 1 {
			return usageErr("--to-recipient must be one age public key (age1…)")
		}
		recipient = rs[0]
	} else if !terminalChecked && !passphraseOnTerminal(deps, deps.Stderr) {
		return fail("the passphrase is shown once, on the terminal, and never saved; standard error is not a terminal. " +
			"Run export in a terminal, or encrypt to a key with --to-recipient age1…. Nothing was written.")
	}
	if out == "-" {
		if passphraseOnTerminal(deps, deps.Stdout) {
			return usageErr("standard output is a terminal; redirect it to a file, or use --out FILE")
		}
	} else if inside(out, dir) {
		return usageErr("the bundle must not be written into the deploy directory (it would sit beside the secrets it holds, and in the checkout): choose a path outside %s", dir)
	}

	owner := deps.Owner
	if owner == nil {
		owner = hostfiles.SystemOwner()
	}
	b, err := bundle.Collect(dir, owner, bundle.Options{Version: Version, HostDirs: hostDirs, Exclude: exclude})
	if err != nil {
		return fail("%v. Nothing was written.", err)
	}
	defer b.Wipe()
	m := b.Manifest
	fmt.Fprintf(deps.Stderr, "Bundle of the install for %s (%s):\n", m.Hostname, dir)
	if err := b.WriteText(deps.Stderr); err != nil {
		return fail("cannot show what the bundle holds: %v. Nothing was written.", unwrapPath(err))
	}
	for _, w := range b.Warnings {
		fmt.Fprintln(deps.Stderr, "  warning:", w)
	}

	var passphrase string
	if recipient == nil {
		random := deps.Random
		if random == nil {
			random = rand.Reader
		}
		if passphrase, err = bundle.NewPassphrase(random); err != nil {
			return fail("%v. Nothing was written.", err)
		}
		r, err := bundle.PassphraseRecipient(passphrase)
		if err != nil {
			return fail("%v. Nothing was written.", err)
		}
		if scryptWorkFactor > 0 {
			r.SetWorkFactor(scryptWorkFactor)
		}
		recipient = r
	}

	var w io.Writer = deps.Stdout
	var file *os.File
	if out != "-" {
		// Created new, mode 0600 from the first byte; an existing path (even a dangling
		// symlink) is never opened.
		file, err = os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fail("cannot create %s: %v. It is never replaced; choose a new name. Nothing was written.", out, unwrapPath(err))
		}
		w = file
	}
	c := &counter{w: w, h: sha256.New()}
	err = b.Seal(c, recipient)
	if file != nil {
		if err == nil {
			err = file.Sync()
		}
		if cerr := file.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		if file == nil {
			return fail("%v. Standard output may hold part of a bundle: delete it.", err)
		}
		if rerr := os.Remove(out); rerr != nil {
			return fail("%v. The partial bundle %s could not be removed (%v): delete it.", err, out, unwrapPath(rerr))
		}
		return fail("%v. No bundle was kept.", err)
	}
	where := out
	if out == "-" {
		where = "standard output"
	}
	fmt.Fprintf(deps.Stderr, "\nWrote the bundle to %s: %d bytes, SHA-256 %s.\n", where, c.n, hex.EncodeToString(c.h.Sum(nil)))
	if passphrase != "" {
		if _, err := fmt.Fprintf(deps.Stderr, "\nIts passphrase, shown only this once and saved nowhere. Write it down now; without it the bundle cannot be opened:\n\n    %s\n\n"+
			"Anyone with the bundle and this passphrase has every secret of this install. Carry them separately.\n", passphrase); err != nil {
			return fail("the passphrase could not be shown: %v. Nothing can open the bundle written to %s: delete it and export again.", unwrapPath(err), where)
		}
	} else {
		fmt.Fprintln(deps.Stderr, "It is encrypted to the age key you gave; import needs that key's identity (--identity FILE, or typed at the terminal).")
	}
	if what, file := tokenSeal(b); file != "" {
		fmt.Fprintf(deps.Stderr, "\nThe bundle carries the %s (%s). It seals the Google tokens the dashboard stores:\n"+
			"keep it as it is on the new host. Changing it breaks every Google connection.\n", what, file)
	}
	fmt.Fprintf(deps.Stderr, "\nNot in the bundle: the database, which moves by backup and restore (docs/deploy/upgrade-existing.md, \"Move to another machine\");\n"+
		"registry credentials (docker login on the new host); the backup age private key, which stays offline;\n"+
		"and the updater's lock and state files. %s\n"+
		"On the old host, keep the updater off until the move is done: %s (and dashboard-backup.timer\n"+
		"if this host also runs it). Otherwise a newly approved image restarts the old dashboard and backup service,\n"+
		"which upload stale snapshots beside the new host's.\n"+
		"On the new host, from a fresh checkout's server/deploy, before scripts/setup host: ../../scripts/setup import BUNDLE%s\n",
		setupTokenNote(b), oldHostUpdater, imageFlag(b))
	return 0
}

// tokenSeal is the file that seals the stored Google tokens: the token sealing key, or the
// Google client secret on an install without one.
func tokenSeal(b *bundle.Bundle) (what, file string) {
	for _, e := range b.Files() {
		if e.Role == "token sealing key" || e.Role == "Google client secret" && file == "" {
			what, file = e.Role, e.Path
		}
	}
	return what, file
}

// imageFlag is the --image the new host's launcher needs before prod-image.env exists:
// the pin from the bundle (not secret).
func imageFlag(b *bundle.Bundle) string {
	pin := hostfiles.ParseEnv(b.Content(hostfiles.ImagePin))
	if v, ok := pin.Get("DASHBOARD_IMAGE"); ok && v != "" {
		return " --image " + v
	}
	return ""
}

func runImport(args []string, deps Deps) int {
	fs := flag.NewFlagSet("setup import", flag.ContinueOnError)
	fs.SetOutput(deps.Stderr)
	fs.Usage = func() {
		fmt.Fprint(deps.Stderr, importUsage)
		fs.PrintDefaults()
	}
	var dir, identityFile, stopped string
	var dryRun bool
	fs.StringVar(&dir, "deploy-dir", ".", "the deployment directory (server/deploy) of a fresh checkout")
	fs.BoolVar(&dryRun, "dry-run", false, "check the bundle and print what import would write; write nothing")
	fs.StringVar(&identityFile, "identity", "", "a file holding the age identity for a --to-recipient bundle (default: typed at the terminal)")
	fs.StringVar(&stopped, "old-host-stopped", "", "confirm, without a terminal, that the old host serving this HOSTNAME is stopped")
	// The bundle may come before or after the flags.
	var file string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		if file != "" {
			fmt.Fprintf(deps.Stderr, "setup import: one bundle only (unexpected %q)\n", fs.Arg(0))
			return 2
		}
		file, args = fs.Arg(0), fs.Args()[1:]
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(deps.Stderr, "setup import: "+format+"\n", a...)
		return 1
	}
	if file == "" {
		fmt.Fprintln(deps.Stderr, "setup import: name the bundle file")
		return 2
	}
	raw, err := readLimited(file, 2*bundle.MaxArchive)
	if err != nil {
		return fail("%v. Nothing was written.", err)
	}
	ids, err := importIdentity(deps, raw, identityFile, dir)
	if err != nil {
		return fail("%v. Nothing was written.", err)
	}
	b, err := bundle.Open(strings.NewReader(string(raw)), ids...)
	if err != nil {
		return fail("%v. Nothing was written.", err)
	}
	defer b.Wipe()
	m := b.Manifest
	files := b.Files()
	fmt.Fprintf(deps.Stderr, "The bundle checks out: the install for %s, exported %s by dashboard %s; %d files, %d directories.\n",
		m.Hostname, m.Created, m.Version, len(files), len(m.Entries)-len(files))
	sum := sha256.Sum256(raw)
	fmt.Fprintf(deps.Stderr, "  bundle file: SHA-256 %s (%d bytes). Compare it with the SHA-256 export printed on the old host:\n"+
		"  the encryption proves the bundle was not changed after it was made, not who made it.\n", hex.EncodeToString(sum[:]), len(raw))
	fmt.Fprintf(deps.Stderr, "  image it pins (prod-image.env): %s\n", shownImage(b))
	for _, e := range files {
		if e.Unknown {
			fmt.Fprintf(deps.Stderr, "  flagged: %s is not in setup's layout; it is carried as it was on the old host. Check it belongs here.\n", bundle.Shown(e.Path))
		}
	}

	owner := deps.Owner
	if owner == nil {
		owner = hostfiles.SystemOwner()
	}
	p, err := bundle.PlanImport(dir, b, owner)
	if err != nil {
		return fail("%v. Nothing was written.", err)
	}
	fmt.Fprintf(deps.Stdout, "Import into %s:\n", dir)
	if err := p.WriteText(deps.Stdout); err != nil {
		return fail("cannot show the plan: %v. Nothing was written.", unwrapPath(err))
	}
	if p.Conflicts() > 0 {
		if p.OtherInstall != "" {
			fmt.Fprintf(deps.Stderr, "setup import: this deploy directory belongs to another dashboard (%s), not %s.\n", p.OtherInstall, m.Hostname)
		}
		return fail("%d conflicts: files here differ from the bundle (listed above), so nothing was written, not even the missing ones.\n"+
			"Import into a fresh checkout, before `scripts/setup host`; or, if a conflicting file here is not in use, move it away and import again.", p.Conflicts())
	}
	if p.Changes() == 0 {
		fmt.Fprintln(deps.Stdout, "This install already holds everything in the bundle; nothing was written.")
		return 0
	}
	if dryRun {
		fmt.Fprintln(deps.Stdout, "Dry run: nothing was written.")
		if len(p.TunnelTokens) > 0 {
			fmt.Fprintln(deps.Stderr, "Without --dry-run, import first asks you to confirm that the old host is stopped (it writes the tunnel token).")
			tunnelGuidance(deps, b, p)
		}
		return 0
	}
	if len(p.TunnelTokens) > 0 {
		tunnelGuidance(deps, b, p)
		if code := confirmOldHostStopped(deps, m.Hostname, stopped); code != 0 {
			return code
		}
	}
	if err := p.Apply(); err != nil {
		return fail("%v", err)
	}
	fmt.Fprintf(deps.Stdout, "Wrote %d files and directories.\n", p.Changes())
	if what, file := tokenSeal(b); file != "" {
		fmt.Fprintf(deps.Stdout, "The %s (%s) came across unchanged. It seals the stored Google tokens:\n"+
			"keep it as it is. Changing it breaks every Google connection.\n", what, file)
	}
	nextSteps(deps.Stdout, b, p)
	return 0
}

// readLimited reads a bundle file of at most limit bytes.
func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read the bundle %s: %v", path, unwrapPath(err))
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read the bundle %s: %v", path, unwrapPath(err))
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%s is larger than any bundle (%d bytes)", path, limit)
	}
	return raw, nil
}

// importIdentity is how the bundle is opened: its passphrase typed at the terminal, or,
// for a bundle encrypted to a key, that key's identity from --identity or typed.
func importIdentity(deps Deps, raw []byte, identityFile, dir string) ([]age.Identity, error) {
	header, err := age.ExtractHeader(strings.NewReader(string(raw)))
	if err != nil {
		return nil, errors.New("that file is not an age-encrypted bundle")
	}
	terminal := deps.IsTerminal(deps.StdinFD)
	if strings.Contains(string(header), "\n-> scrypt ") {
		if identityFile != "" {
			return nil, errors.New("this bundle is encrypted to a passphrase, not to a key: leave out --identity")
		}
		if !terminal {
			return nil, errors.New("this bundle is encrypted to a passphrase, which is typed at a terminal; run import in one")
		}
		fmt.Fprint(deps.Stderr, "Bundle passphrase (shown by export; input hidden): ")
		typed, err := deps.ReadPassword(deps.StdinFD)
		fmt.Fprintln(deps.Stderr)
		if err != nil {
			return nil, errors.New("reading the passphrase failed")
		}
		id, err := bundle.PassphraseIdentity(string(typed))
		clear(typed)
		if err != nil {
			return nil, err
		}
		return []age.Identity{id}, nil
	}
	var text []byte
	switch {
	case identityFile != "":
		if inside(identityFile, dir) {
			return nil, errors.New("--identity is inside the deploy directory; the age private key must not be kept in the install. Keep it on the offline media and give that path")
		}
		if text, err = readLimited(identityFile, 64<<10); err != nil {
			return nil, errors.New("cannot read --identity")
		}
	case terminal:
		fmt.Fprint(deps.Stderr, "This bundle is encrypted to an age key. Its identity (AGE-SECRET-KEY-1…, input hidden): ")
		text, err = deps.ReadPassword(deps.StdinFD)
		fmt.Fprintln(deps.Stderr)
		if err != nil {
			return nil, errors.New("reading the identity failed")
		}
	default:
		return nil, errors.New("this bundle is encrypted to an age key: give its identity with --identity FILE, or run import in a terminal to type it")
	}
	ids, err := age.ParseIdentities(strings.NewReader(string(text)))
	clear(text)
	if err != nil {
		return nil, errors.New("that is not an age identity (a file of AGE-SECRET-KEY-1… lines)")
	}
	return ids, nil
}

// tunnelGuidance prints how to check that the old host no longer runs the tunnel.
func tunnelGuidance(deps Deps, b *bundle.Bundle, p *bundle.ImportPlan) {
	var paths, tunnels []string
	for _, t := range p.TunnelTokens {
		paths = append(paths, t.Path)
		if t.ID != "" && !slices.Contains(tunnels, "tunnel "+t.ID) {
			tunnels = append(tunnels, "tunnel "+t.ID)
		}
	}
	if len(tunnels) == 0 {
		tunnels = []string{"your tunnel"}
	}
	fmt.Fprintf(deps.Stderr, "\nThe bundle holds the tunnel token (%s). If the old host and this one both run it,\n"+
		"Cloudflare splits the traffic between them and writes land in two databases.\n"+
		"Stop the old host first, then check both:\n"+
		"  1. Cloudflare dashboard → Zero Trust → Networking → Tunnels → %s (%s):\n"+
		"     it is not Healthy, and it lists no connectors.\n"+
		"  2. On the old host, in its server/deploy directory, this lists no running container:\n"+
		"       %s ps\n"+
		"     If it lists any, stop them there: %s stop\n",
		strings.Join(paths, ", "), strings.Join(tunnels, ", "), b.Manifest.Hostname, composeCmd, composeCmd)
}

// confirmOldHostStopped needs the admin's word that the old host is stopped: typed at the
// terminal as "stopped <hostname>", or --old-host-stopped <hostname> without one.
func confirmOldHostStopped(deps Deps, host, flagValue string) int {
	fail := func(msg string) int {
		fmt.Fprintln(deps.Stderr, "setup import: "+msg+" Nothing was written.")
		return 1
	}
	if flagValue != "" {
		if !strings.EqualFold(strings.TrimSpace(flagValue), host) {
			return fail(fmt.Sprintf("--old-host-stopped names %q, but this bundle is for %s.", flagValue, host))
		}
		return 0
	}
	if !deps.IsTerminal(deps.StdinFD) {
		return fail("no terminal to confirm on. Check the two points above, then run again with --old-host-stopped " + host + ".")
	}
	want := "stopped " + host
	fmt.Fprintf(deps.Stderr, "\nOnce both show the old host is stopped, type %q to write the files, or anything else to stop: ", want)
	var line string
	if deps.Stdin != nil {
		line, _ = bufio.NewReader(deps.Stdin).ReadString('\n')
	}
	if !strings.EqualFold(strings.Join(strings.Fields(line), " "), want) {
		return fail("not confirmed.")
	}
	return 0
}

// setupTokenNote says what export did with a Cloudflare setup token, and only that.
func setupTokenNote(b *bundle.Bundle) string {
	var left []string
	for _, x := range b.Manifest.Excluded {
		if strings.Contains(x.Reason, "Cloudflare setup token") {
			left = append(left, strconv.Quote(x.Path))
		}
	}
	if len(left) > 0 {
		return "The Cloudflare setup token was left out (" + strings.Join(left, ", ") + ")."
	}
	return "No Cloudflare setup token was found in the deploy directory (CLOUDFLARE_SETUP_TOKEN_FILE, or a cloudflare-setup-token… name)."
}

// nextSteps prints what is left after an import, in order. Rotation names the token the
// install uses (.env's TUNNEL_TOKEN_FILE), with the owner and mode the bundle recorded when
// it carries that file.
func nextSteps(w io.Writer, b *bundle.Bundle, p *bundle.ImportPlan) {
	fmt.Fprintf(w, "\nImport never runs migrate and starts nothing. Next, in this order\n"+
		"(docs/deploy/upgrade-existing.md, \"Move to another machine\"):\n"+
		"  1. On the old host, keep the updater off: %s\n"+
		"     (and dashboard-backup.timer if it runs there), so it cannot restart the old stack.\n"+
		"  2. Restore the database; it is not in the bundle. Restore the final snapshot the old host took (its ID,\n"+
		"     not latest) into this host's data volume before anything starts. Do not run migrate: that starts an empty database.\n"+
		"  3. Log in to the image registry (docker login; its credentials are not in the bundle), then start:\n"+
		"       %s up -d\n"+
		"  4. Check it: sign in at https://%s, open Settings > Google accounts as the owner, and check the connections.\n", oldHostUpdater, composeCmd, b.Manifest.Hostname)
	n := 5
	tokenFile, _ := hostfiles.ParseEnv(b.Content(".env")).Get("TUNNEL_TOKEN_FILE")
	if t := p.ActiveTunnel; t != nil {
		tokenFile = fmt.Sprintf("%s (owner %d:%d, mode %s)", t.Path, t.UID, t.GID, t.Mode)
	}
	if len(p.TunnelTokens) > 0 && tokenFile != "" {
		fmt.Fprintf(w, "  %d. Rotate the tunnel token now that only this host runs it; setup does not rotate it.\n"+
			"     Cloudflare dashboard → Zero Trust → Networking → Tunnels → your tunnel → Overview → Refresh token.\n"+
			"     Put the new token in %s, then:\n"+
			"       %s up -d --force-recreate cloudflared\n", n, tokenFile, composeCmd)
		n++
	}
	fmt.Fprintf(w, "  %d. Delete the bundle file from every machine you copied it to, and keep the passphrase nowhere.\n", n)
}

// shownImage is the bundle's image pin, as text that is safe to print.
func shownImage(b *bundle.Bundle) string {
	v, _ := hostfiles.ParseEnv(b.Content(hostfiles.ImagePin)).Get("DASHBOARD_IMAGE")
	switch {
	case v == "":
		return "(none: the bundle has no prod-image.env)"
	case imageRE.MatchString(v):
		return v
	}
	return fmt.Sprintf("%q (not a plain image reference: check it)", v)
}

var imageRE = regexp.MustCompile(`^[a-z0-9][a-z0-9./:_-]*(@sha256:[0-9a-f]{64})?$`)
