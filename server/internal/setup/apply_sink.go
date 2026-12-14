package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"officerdashboard/internal/setup/cfprovision"
	"officerdashboard/internal/setup/hostfiles"
)

// hostSecretFile is one host file an engine secret is kept in.
type hostSecretFile struct {
	name  string // the hostfiles name, which decides the file (hostfiles.SecretPath)
	label string // what the report calls it
	value func(cfprovision.Secret) string
}

// engineSecretFiles maps each secret the apply engine hands out to its host files, in the
// order they are written. The tunnel token goes to secrets/tunnel-token, owned by UID
// 65532, which cloudflared reads (fresh-install.md step 5). The services token is for the
// bots and agents, not for a container, so its client ID and secret go to secrets/admin/
// (root only) for the admin to hand on. The backup token goes where compose.cloudflare.yml
// mounts it for the backup sidecar, secrets/backup/, owned by UID 10001 (backup.env's
// BACKUP_ACCESS_CLIENT_*_FILE). The client secret is written first: Cloudflare shows it
// only once, while the client ID stays on the token's dashboard page. The backup bearer
// is `setup host`'s; the engine only reads it (Load), so it is never stored here.
var engineSecretFiles = map[cfprovision.SecretName][]hostSecretFile{
	cfprovision.SecretTunnelToken: {
		{"tunnel-token", "tunnel token", func(s cfprovision.Secret) string { return s.Value }},
	},
	cfprovision.SecretServicesToken: {
		{"services-access-client-secret", "services token client secret", func(s cfprovision.Secret) string { return s.Value }},
		{"services-access-client-id", "services token client ID", func(s cfprovision.Secret) string { return s.ClientID }},
	},
	cfprovision.SecretBackupsToken: {
		{"backup-access-client-secret", "backup token client secret", func(s cfprovision.Secret) string { return s.Value }},
		{"backup-access-client-id", "backup token client ID", func(s cfprovision.Secret) string { return s.ClientID }},
	},
	cfprovision.SecretBackupBearer: {
		{"backup-bearer", "backup bearer", nil},
	},
	cfprovision.SecretBackupWebhook: {
		{"backup-discord-webhook-url", "backup Discord webhook", nil},
	},
}

// tokenLabels name each service token as the missing-file lines say it.
var tokenLabels = map[cfprovision.SecretName]string{cfprovision.SecretServicesToken: "services token", cfprovision.SecretBackupsToken: "backup token"}

// hostSecretSink is the engine's SecretSink (Store, Has) on top of hostfiles.HostSink
// (StoreSecret), so the engine and the host files each keep their own interface:
//
//   - Store writes each file through HostSink.StoreSecret, which returns only after
//     reading the file back, never replaces an existing file (Rotate is never set here),
//     and names no value in its errors.
//   - A *hostfiles.StoredAsideError (a file was there, so the new value went to
//     secrets/admin/<name>.<time>) becomes a *cfprovision.NotInPlaceError: the value is
//     safe, but the install still reads the old file, so the engine stops the run. The
//     new value is the one Cloudflare now holds for the resource this run created or
//     fetched, so the existing file is the older one; a note beside the set-aside file
//     records that resource for later runs.
//   - A client ID that cannot be written while its client secret was kept becomes a
//     *cfprovision.IncompleteSecretError: the secret is not lost, and the ID is still in
//     the dashboard.
//   - A file that was written, and only what follows the write failed (hostfiles.ErrWritten),
//     does not stop the next one. The run stops once every file is done: the secret is whole,
//     so stored holds the error to show in place of the engine's "only in part".
//   - Has reports whether the secret's main file exists, so a re-run fetches a tunnel
//     token Cloudflare still has. It refuses while a set-aside copy of any of the
//     secret's files is there, and records any other file of the secret that is missing
//     (the client ID): the command reports it and exits 1 until it is there.
type hostSecretSink struct {
	host *hostfiles.HostSink
	// tokenNames are the service tokens' names in Cloudflare, for the copy steps.
	tokenNames map[cfprovision.SecretName]string
	// kept are the report lines: where each secret is, paths only.
	kept []string
	// missing are files a kept secret still lacks, each with the step that adds it.
	missing []string
	// holds is set for a secret whose main file exists (found by Has, or stored in place).
	holds map[cfprovision.SecretName]bool
	// stored is the error for a secret that is whole on the host, though a write reported a
	// problem after it (see above).
	stored error
}

func newHostSecretSink(root string, owner hostfiles.Owner, tokenNames map[cfprovision.SecretName]string) *hostSecretSink {
	return &hostSecretSink{host: &hostfiles.HostSink{Root: root, Owner: owner}, tokenNames: tokenNames}
}

// resource names what a secret belongs to, as the notes and messages say it.
func (s *hostSecretSink) resource(sec cfprovision.Secret) string {
	if sec.Name == cfprovision.SecretTunnelToken {
		return "tunnel " + sec.ResourceID
	}
	return fmt.Sprintf("service token %s (%s)", sec.ResourceID, s.tokenNames[sec.Name])
}

// noteShape is the only note text a later run prints: what resource() writes. A note is a
// root-only file, but it is printed into a message beside a command to run, so anything
// else (a second line, control characters) reads as not recorded.
var noteShape = regexp.MustCompile(`^(tunnel [A-Za-z0-9-]+|service token [A-Za-z0-9-]+ \([^\x00-\x1f\x7f()]*\))$`)

func recordedNote(note string) string {
	if !noteShape.MatchString(note) {
		return ""
	}
	return note
}

// putInPlace is the command, run in the deploy directory, that moves a set-aside file
// over the main one with the main file's owner, and removes its note.
func putInPlace(aside, main string) string {
	_, owner := hostSecretOwner(main)
	cmd := "mv " + aside + " " + main
	if owner != hostfiles.Root {
		cmd += fmt.Sprintf(" && chown %d:%d %s", owner.UID, owner.GID, main)
	}
	return cmd + " && rm -f " + aside + ".about"
}

func hostSecretOwner(main string) (string, hostfiles.IDs) {
	for _, files := range engineSecretFiles {
		for _, f := range files {
			if rel, owner := hostfiles.SecretPath(f.name); rel == main {
				return f.name, owner
			}
		}
	}
	return "", hostfiles.Root
}

// asideGuidance explains a set-aside file: whose value it holds, that the existing file
// is older, and how to put the new one in place.
func asideGuidance(label, resource, aside, main string) string {
	if resource == "" {
		resource = "the resource setup created or fetched when it saved it (not recorded)"
	}
	return fmt.Sprintf("%s holds the %s Cloudflare now holds for %s; setup saved it there because %s already existed, so %s is older. "+
		"Put the new one in place, from the deploy directory: %s", aside, label, resource, main, main, putInPlace(aside, main))
}

func (s *hostSecretSink) copyIDStep(name cfprovision.SecretName, rel string) string {
	_, owner := hostSecretOwner(rel)
	if owner == hostfiles.Root {
		return fmt.Sprintf("copy the Client ID from Zero Trust → Access controls → Service credentials → Service Tokens → %s into %s in the deploy directory, "+
			"mode 0400, owner root: (umask 377; cat > %s), paste it, then press Ctrl-D", s.tokenNames[name], rel, rel)
	}
	return fmt.Sprintf("copy the Client ID from Zero Trust → Access controls → Service credentials → Service Tokens → %s into %s in the deploy directory, "+
		"mode 0400, owner %d:%d: (umask 377; cat > %s), paste it, press Ctrl-D, then chown %d:%d %s",
		s.tokenNames[name], rel, owner.UID, owner.GID, rel, owner.UID, owner.GID, rel)
}

func (s *hostSecretSink) Store(_ context.Context, sec cfprovision.Secret) error {
	files, ok := engineSecretFiles[sec.Name]
	if !ok || files[0].value == nil {
		return fmt.Errorf("setup has no host file for the %s", sec.Name)
	}
	var aside, unflushed []string
	for i, f := range files {
		rel, owner := hostfiles.SecretPath(f.name)
		err := s.host.StoreSecret(f.name, f.value(sec))
		var sa *hostfiles.StoredAsideError
		switch {
		case errors.As(err, &sa):
			got := s.rel(sa.Path)
			_ = s.host.NoteAside(sa.Path, s.resource(sec)) // informational: the value itself is kept
			aside = append(aside, asideGuidance(f.label, s.resource(sec), got, rel))
			if sa.Err != nil {
				unflushed = append(unflushed, sa.Err.Error())
			}
			// The file Has found is not "left as it was" any more: it is the older one.
			s.unnote(fmt.Sprintf("%s: %s (already on the host, left as it was)", f.label, rel))
			s.note(fmt.Sprintf("%s: %s (set aside: %s is older and still the one in use)", f.label, got, rel))
		case err == nil || errors.Is(err, hostfiles.ErrWritten):
			if err != nil {
				unflushed = append(unflushed, err.Error())
			}
			s.unmiss(rel) // Has may have found it missing before this run wrote it
			s.note(fmt.Sprintf("%s: %s (owner %d:%d, mode 0400)", f.label, rel, owner.UID, owner.GID))
		case i == 0:
			return err // nothing kept: the engine reports the secret as lost
		default:
			// The client secret is kept; only the client ID, which the dashboard still
			// shows, is missing. The secret is not lost, so this is not a sink failure.
			s.miss(sec.Name, rel)
			// HostSink's wrapper says "keep the value and retry", which the admin cannot do
			// here; its cause (path and reason, never the value) is what helps.
			cause := err
			if inner := errors.Unwrap(err); inner != nil {
				cause = inner
			}
			detail := fmt.Sprintf("the %s could not be written (%v). The %s is in %s; %s",
				f.label, cause, files[0].label, mustRel(files[0].name), s.copyIDStep(sec.Name, rel))
			all := strings.Join(append(append(aside, unflushed...), detail), ". ")
			if len(aside) > 0 {
				return &cfprovision.NotInPlaceError{Detail: all}
			}
			return &cfprovision.IncompleteSecretError{Detail: all}
		}
	}
	if len(aside) > 0 {
		return &cfprovision.NotInPlaceError{Detail: strings.Join(append(aside, unflushed...), ". ")}
	}
	s.hold(sec.Name)
	if len(unflushed) > 0 {
		detail := strings.Join(unflushed, ". ")
		s.stored = fmt.Errorf("the %s for %s is on the host, but a write reported a problem: %s. Setup stopped here, so nothing that depends on it was changed", sec.Name, sec.ResourceID, detail)
		return &cfprovision.IncompleteSecretError{Detail: detail}
	}
	return nil
}

func (s *hostSecretSink) Has(_ context.Context, name cfprovision.SecretName) (bool, error) {
	files, ok := engineSecretFiles[name]
	if !ok {
		return false, fmt.Errorf("setup has no host file for the %s", name)
	}
	for _, f := range files {
		found, err := hostfiles.AsideFiles(s.host.Root, f.name)
		if err != nil {
			return false, err
		}
		if len(found) > 0 {
			rel, _ := hostfiles.SecretPath(f.name)
			var why []string
			for _, a := range found {
				why = append(why, asideGuidance(f.label, recordedNote(hostfiles.AsideNote(s.host.Root, a)), a, rel))
			}
			return false, errors.New(strings.Join(why, ". "))
		}
	}
	main := mustRel(files[0].name)
	switch found, err := s.regular(main); {
	case err != nil:
		return false, err
	case !found:
		return false, nil
	}
	for _, f := range files[1:] {
		rel := mustRel(f.name)
		found, err := s.regular(rel)
		if err != nil {
			return false, err
		}
		if !found {
			s.miss(name, rel)
		}
	}
	s.note(fmt.Sprintf("%s: %s (already on the host, left as it was)", files[0].label, main))
	s.hold(name)
	return true, nil
}

// Load returns a host-provided Worker secret, trimmed as dashboard-backup reads it.
func (s *hostSecretSink) Load(_ context.Context, name cfprovision.SecretName) (string, error) {
	if name != cfprovision.SecretBackupBearer && name != cfprovision.SecretBackupWebhook {
		return "", fmt.Errorf("setup never reads the %s back from the host", name)
	}
	file := engineSecretFiles[name][0]
	rel := mustRel(file.name)
	switch found, err := s.regular(rel); {
	case err != nil:
		return "", err
	case !found:
		return "", cfprovision.ErrNotKept
	}
	raw, err := os.ReadFile(filepath.Join(s.host.Root, rel))
	if err != nil {
		return "", fmt.Errorf("%s: %w", rel, unwrapPath(err))
	}
	v := strings.TrimSpace(string(raw))
	if v == "" {
		if name == cfprovision.SecretBackupWebhook {
			return "", cfprovision.ErrNotKept
		}
		return "", fmt.Errorf("%s is empty; run `scripts/setup host --yes --rotate backup-bearer`", rel)
	}
	if name == cfprovision.SecretBackupBearer {
		s.note(fmt.Sprintf("backup bearer: %s (written by setup host; setup only reads it)", rel))
	} else {
		s.note(fmt.Sprintf("%s: %s (setup only reads it)", file.label, rel))
	}
	return v, nil
}

// regular reports whether rel exists as a regular file; anything else in its place is
// an error, since setup neither replaces it nor reads through it.
func (s *hostSecretSink) regular(rel string) (bool, error) {
	info, err := os.Lstat(filepath.Join(s.host.Root, rel))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("%s: %w", rel, unwrapPath(err))
	case !info.Mode().IsRegular():
		return false, fmt.Errorf("%s exists and is not a regular file; setup leaves it alone, and will not continue until it is a file or gone", rel)
	}
	return true, nil
}

// miss records a file a kept secret lacks, with the step that adds it. Only a token's
// client ID can be missing this way.
func (s *hostSecretSink) miss(name cfprovision.SecretName, rel string) {
	line := fmt.Sprintf("%s. The %s's client secret is kept, but its client ID is not: %s. Setup exits 1 until the file is there", rel, tokenLabels[name], s.copyIDStep(name, rel))
	for _, l := range s.missing {
		if l == line {
			return
		}
	}
	s.missing = append(s.missing, line)
}

// unmiss drops the missing line for rel, once Store has written that file.
func (s *hostSecretSink) unmiss(rel string) {
	s.missing = slices.DeleteFunc(s.missing, func(l string) bool { return strings.HasPrefix(l, rel+". ") })
}

func (s *hostSecretSink) unnote(line string) {
	s.kept = slices.DeleteFunc(s.kept, func(l string) bool { return l == line })
}

func (s *hostSecretSink) note(line string) {
	for _, l := range s.kept {
		if l == line {
			return
		}
	}
	s.kept = append(s.kept, line)
}

func (s *hostSecretSink) hold(name cfprovision.SecretName) {
	if s.holds == nil {
		s.holds = map[cfprovision.SecretName]bool{}
	}
	s.holds[name] = true
}

func (s *hostSecretSink) rel(path string) string {
	if r, err := filepath.Rel(s.host.Root, path); err == nil {
		return filepath.ToSlash(r)
	}
	return path
}

func mustRel(name string) string {
	rel, _ := hostfiles.SecretPath(name)
	return rel
}
