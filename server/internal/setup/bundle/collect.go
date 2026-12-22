package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"officerdashboard/internal/managed"
	"officerdashboard/internal/setup/hostfiles"
)

// Options for Collect.
type Options struct {
	Version string           // the dashboard version, recorded in the manifest
	Now     func() time.Time // nil: time.Now
	// HostDirs are the deploy directory's absolute paths as the host's own settings name
	// it (the launcher's view, outside the container). An absolute *_FILE value under one
	// of them is a file in this deploy directory. Default: root's absolute path.
	HostDirs []string
	// Exclude are files (relative to root) never bundled: the launcher resolves
	// CLOUDFLARE_SETUP_TOKEN_FILE on the host, symlinks included, and passes it here.
	Exclude []string
}

// GoogleSecretKey is the dashboard.env key naming the Google OAuth client secret. That
// secret sealed the Google tokens stored before the token sealing key existed (and still
// does on an install without one), so a bundle must always carry it.
const GoogleSecretKey = "GOOGLE_OAUTH_CLIENT_SECRET_FILE"

// SealingKeyKey is the dashboard.env key naming the token sealing key, which seals the
// Google tokens the dashboard stores (calendar.NewKeyedSealer): a bundle must carry it.
const SealingKeyKey = "TOKEN_SEALING_KEY_FILE"

// mustCarry are the dashboard.env keys whose files a bundle cannot leave out, with the
// path inside secrets/app each belongs at.
var mustCarry = []struct{ key, file, what string }{
	{GoogleSecretKey, "google-oauth-client-secret", "Without a token sealing key, the Google client secret seals the stored Google tokens"},
	{SealingKeyKey, "token-sealing-key", "The token sealing key seals the stored Google tokens"},
}

// IdentityError stops an export: a file under the deploy directory looks like an age
// identity (a private key). A bundle never holds one, and the backup key belongs off the
// host.
type IdentityError struct{ Paths []string }

func (e *IdentityError) Error() string {
	return fmt.Sprintf("%s looks like an age identity (a private key, such as the backup key). A bundle never holds one, "+
		"and the backup private key belongs on the offline recovery media, not on this host. Move it off this host, "+
		"then export again", strings.Join(e.Paths, ", "))
}

// The age identity encodings: native and post-quantum hybrid keys, and plugin identities.
var identityRE = regexp.MustCompile(`AGE-SECRET-KEY-(PQ-)?1[QPZRY9X8GF2TVDW0S3JN54KHCE6MUA7L]{50,}|AGE-PLUGIN-[A-Z0-9]+-1[QPZRY9X8GF2TVDW0S3JN54KHCE6MUA7L]{10,}`)

// findIdentities looks at every regular file under root (not following symlinks, and
// skipping node_modules, which holds the backup Worker's build tools) for an age
// identity, by content or by the .agekey name the docs use.
func findIdentities(root string) error {
	var found []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".agekey") {
			found = append(found, rel)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("cannot read %s to check it is not an age identity: %w", rel, pathless(err))
		}
		f, err := openChecked(p, info)
		if err != nil {
			return fmt.Errorf("cannot read %s to check it is not an age identity: %w", rel, pathless(err))
		}
		head, err := io.ReadAll(io.LimitReader(f, MaxFileSize))
		f.Close()
		if err != nil {
			return fmt.Errorf("cannot read %s to check it is not an age identity: %w", rel, pathless(err))
		}
		if identityRE.Match(head) {
			found = append(found, rel)
		}
		clear(head)
		return nil
	})
	if err != nil {
		return err
	}
	if len(found) > 0 {
		return &IdentityError{Paths: found}
	}
	return nil
}

// Collect reads the install in the deploy directory root into a bundle: the env files,
// the image pin, setup's state file and every file and directory under secrets/, with
// their modes and owners (read through o). It stops, writing nothing, when it finds an
// age identity, a symlink or special file in the layout, a file larger than MaxFileSize,
// a configured Google client secret it cannot carry, or no APP_URL in .env.
func Collect(root string, o hostfiles.Owner, opt Options) (*Bundle, error) {
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	if err := findIdentities(root); err != nil {
		return nil, err
	}
	now := time.Now
	if opt.Now != nil {
		now = opt.Now
	}
	hostDirs, err := cleanHostDirs(root, opt.HostDirs)
	if err != nil {
		return nil, err
	}
	b := &Bundle{files: map[string][]byte{}}
	ok := false
	defer func() {
		if !ok {
			b.Wipe()
		}
	}()
	var total int64
	add := func(rel string, info fs.FileInfo) error {
		full := filepath.Join(root, filepath.FromSlash(rel))
		ids, err := o.Owner(full)
		if err != nil {
			return fmt.Errorf("%s: cannot read its owner: %w", rel, pathless(err))
		}
		e := Entry{Path: rel, Mode: formatMode(info.Mode()), UID: ids.UID, GID: ids.GID}
		if info.IsDir() {
			e.Type = "dir"
		} else {
			if info.Size() > MaxFileSize {
				return fmt.Errorf("%s is %d bytes, more than the %d a bundle carries for one file; move it out of %s/ or copy it by hand", rel, info.Size(), MaxFileSize, hostfiles.SecretsDir)
			}
			data, err := readChecked(full, info)
			if err != nil {
				return fmt.Errorf("%s: %w", rel, pathless(err))
			}
			if total += int64(len(data)); total > MaxArchive {
				clear(data)
				return fmt.Errorf("the files come to more than the %d bytes import accepts in a bundle", MaxArchive)
			}
			if identityRE.Match(data) {
				clear(data)
				return &IdentityError{Paths: []string{rel}}
			}
			sum := sha256.Sum256(data)
			e.Type, e.Size, e.SHA256 = "file", int64(len(data)), hex.EncodeToString(sum[:])
			b.files[rel] = data
		}
		if _, err := parseMode(e.Mode); err != nil {
			return fmt.Errorf("%s: %w; fix its mode, then export again", rel, err)
		}
		b.Manifest.Entries = append(b.Manifest.Entries, e)
		return nil
	}
	for _, rel := range topFiles() {
		info, err := os.Lstat(filepath.Join(root, rel))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rel, pathless(err))
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is a symlink or not a regular file; export copies regular files only. Put the file itself there, then export again", rel)
		}
		if err := add(rel, info); err != nil {
			return nil, err
		}
	}
	settings := envFiles(b.files)
	appURL, _ := settings[".env"].Get("APP_URL")
	host := hostname(appURL)
	if host == "" {
		return nil, errors.New(".env has no https APP_URL: this deploy directory holds no set-up install to export")
	}
	b.Manifest = Manifest{Format: FormatVersion, Version: plainVersion(opt.Version), Created: now().UTC().Format(time.RFC3339),
		AppURL: appURL, Hostname: host, DeployDirs: hostDirs, Entries: b.Manifest.Entries}

	// The Cloudflare setup token is a short-lived credential for setup only; it is left out
	// wherever it is.
	excluded := map[string]string{}
	if v, _ := settings[".env"].Get("CLOUDFLARE_SETUP_TOKEN_FILE"); strings.TrimSpace(v) != "" {
		if rel, inside := inDeployDir(v, hostDirs); inside {
			excluded[rel] = "the Cloudflare setup token (CLOUDFLARE_SETUP_TOKEN_FILE)"
		}
	}
	for _, x := range opt.Exclude {
		rel := path.Clean(filepath.ToSlash(x))
		if path.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, "../") {
			return nil, fmt.Errorf("--exclude %q is not a path inside the deploy directory", x)
		}
		excluded[rel] = "the Cloudflare setup token (CLOUDFLARE_SETUP_TOKEN_FILE, resolved on the host)"
	}
	// The excluded files themselves, so a hard link to one (another name for the same file)
	// is left out too.
	var excludedFiles []os.FileInfo
	for rel := range excluded {
		if info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel))); err == nil && info.Mode().IsRegular() {
			excludedFiles = append(excludedFiles, info)
		}
	}
	secrets := filepath.Join(root, hostfiles.SecretsDir)
	// Files left out by their cloudflare-setup-token… name join them first: the main walk
	// goes in lexical order, so a hard link to one can come before it (review H-1 of #131).
	if info, err := os.Lstat(secrets); err == nil && info.IsDir() {
		_ = filepath.WalkDir(secrets, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "cloudflare-setup-token") {
				return nil
			}
			if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() {
				excludedFiles = append(excludedFiles, info)
			}
			return nil
		})
	}
	if info, err := os.Lstat(secrets); err == nil && !info.IsDir() {
		return nil, fmt.Errorf("%s is a symlink or not a directory; export does not follow it", hostfiles.SecretsDir)
	} else if errors.Is(err, fs.ErrNotExist) {
		b.Warnings = append(b.Warnings, "there is no secrets/ directory: the bundle holds no secret files")
	} else if err != nil {
		return nil, fmt.Errorf("%s: %w", hostfiles.SecretsDir, pathless(err))
	} else {
		err := filepath.WalkDir(secrets, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			info, err := os.Lstat(p)
			if err != nil {
				return fmt.Errorf("%s: %w", rel, pathless(err))
			}
			if tempName.MatchString(d.Name()) && rel != hostfiles.SecretsDir {
				b.Manifest.Excluded = append(b.Manifest.Excluded, Excluded{rel, "a temporary file left by an interrupted write; it may hold a secret value: delete it"})
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if err := checkPath(rel); err != nil {
				return fmt.Errorf("cannot carry %w", err)
			}
			switch {
			case info.Mode()&fs.ModeSymlink != 0:
				return fmt.Errorf("%s is a symlink; export copies files only. Put the file itself there, or move it out of %s/", rel, hostfiles.SecretsDir)
			case info.IsDir():
				return add(rel, info)
			case !info.Mode().IsRegular():
				return fmt.Errorf("%s is not a regular file; move it out of %s/", rel, hostfiles.SecretsDir)
			}
			if reason, skip := excluded[rel]; skip {
				b.Manifest.Excluded = append(b.Manifest.Excluded, Excluded{rel, reason})
				return nil
			}
			if strings.HasPrefix(d.Name(), "cloudflare-setup-token") {
				b.Manifest.Excluded = append(b.Manifest.Excluded, Excluded{rel, "the Cloudflare setup token (by its name)"})
				return nil
			}
			for _, ex := range excludedFiles {
				if os.SameFile(info, ex) {
					b.Manifest.Excluded = append(b.Manifest.Excluded, Excluded{rel, "a hard link to the Cloudflare setup token"})
					return nil
				}
			}
			return add(rel, info)
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(b.Manifest.Entries, func(i, j int) bool { return b.Manifest.Entries[i].Path < b.Manifest.Entries[j].Path })

	refs, warnings := references(settings, hostDirs)
	b.Warnings = append(b.Warnings, warnings...)
	for rel, key := range refs {
		if _, have := b.files[rel]; !have {
			if _, left := excluded[rel]; !left {
				b.Warnings = append(b.Warnings, fmt.Sprintf("%s names %s, which does not exist; the new host will need it", key, rel))
			}
		}
	}
	for _, m := range mustCarry {
		v, set := settings["dashboard.env"].Get(m.key)
		if !set || strings.TrimSpace(v) == "" {
			continue
		}
		rel, inside := hostfiles.HostPath("dashboard.env", v)
		if _, have := b.files[rel]; !inside || !have {
			if m.key == SealingKeyKey && inside && v == "/run/secrets/app/token-sealing-key" {
				continue // named but not made yet: `setup host` makes it on the new machine
			}
			return nil, fmt.Errorf("dashboard.env sets %s, but the file it names is not under secrets/app on this host. "+
				"%s, so a bundle always carries it: put it at secrets/app/%s and point %s at /run/secrets/app/%s, then export again",
				m.key, m.what, m.file, m.key, m.file)
		}
	}
	classify(b.Manifest.Entries, refs)
	sort.Strings(b.Warnings)
	if err := b.importable(); err != nil {
		return nil, err
	}
	ok = true
	return b, nil
}

// importable checks the finished bundle against everything import enforces: the entry
// count, the manifest's size, the whole archive's size with its headers, and then the
// reader's own checks on the archive itself. Export never reports success for a bundle
// import would refuse.
func (b *Bundle) importable() error {
	if n := len(b.Manifest.Entries); n > maxEntries {
		return fmt.Errorf("the bundle would list %d files and directories; import accepts at most %d. Move what is not needed out of %s/", n, maxEntries, hostfiles.SecretsDir)
	}
	if manifest, err := json.MarshalIndent(b.Manifest, "", "  "); err != nil {
		return err
	} else if len(manifest) > MaxFileSize {
		return fmt.Errorf("the bundle's manifest would be %d bytes; import accepts at most %d. Move what is not needed out of %s/", len(manifest), MaxFileSize, hostfiles.SecretsDir)
	}
	archive, err := b.archive()
	defer clear(archive)
	if err != nil {
		return err
	}
	if len(archive) > MaxArchive {
		return fmt.Errorf("the bundle would be %d bytes with its headers; import accepts at most %d. Move what is not needed out of %s/", len(archive), MaxArchive, hostfiles.SecretsDir)
	}
	check := &Bundle{files: map[string][]byte{}}
	defer check.Wipe()
	if err := check.readArchive(archive); err != nil {
		return fmt.Errorf("export built a bundle that import would refuse, so it stops: %w", err)
	}
	return nil
}

// cleanHostDirs is the deploy directory's absolute host paths: the given ones, else
// root's own absolute path.
func cleanHostDirs(root string, given []string) ([]string, error) {
	if len(given) == 0 {
		abs, err := filepath.Abs(root)
		if err != nil {
			return nil, err
		}
		given = []string{abs}
	}
	var out []string
	for _, d := range given {
		c := path.Clean(filepath.ToSlash(d))
		if !path.IsAbs(c) || c == "/" {
			return nil, fmt.Errorf("the host deploy directory %q is not an absolute path", d)
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	if len(out) > 4 {
		return nil, errors.New("at most four host deploy directories")
	}
	return out, nil
}

// inDeployDir maps a host path from .env (relative to the deploy directory, or absolute)
// to a path relative to the deploy directory, when it lies inside it. An absolute path
// matches only by the deploy directory's own host paths, never by a shared suffix.
func inDeployDir(value string, hostDirs []string) (string, bool) {
	v := path.Clean(filepath.ToSlash(strings.TrimSpace(value)))
	if !path.IsAbs(v) {
		return v, v != ".." && !strings.HasPrefix(v, "../")
	}
	for _, d := range hostDirs {
		if rest, found := strings.CutPrefix(v, d+"/"); found {
			return rest, true
		}
	}
	return "", false
}

// envFiles parses the bundle's env files (an absent one is empty).
func envFiles(files map[string][]byte) map[string]*hostfiles.EnvFile {
	out := map[string]*hostfiles.EnvFile{}
	for _, name := range hostfiles.EnvFiles {
		out[name] = hostfiles.ParseEnv(files[name])
	}
	return out
}

// hostFile is the host file that a *_FILE value in envFile names, relative to the deploy
// directory: HostPath's mapping, or, for an absolute path in .env (Compose accepts one as a
// bind-mount source), the file under secrets/ that it names by the deploy directory's own
// host path (hostDirs). absolute reports the latter.
func hostFile(envFile, value string, hostDirs []string) (rel string, absolute, ok bool) {
	if rel, ok := hostfiles.HostPath(envFile, value); ok {
		return rel, false, true
	}
	if envFile != ".env" || !path.IsAbs(path.Clean(filepath.ToSlash(strings.TrimSpace(value)))) {
		return "", false, false
	}
	rel, inside := inDeployDir(value, hostDirs)
	return rel, true, inside && strings.HasPrefix(rel, hostfiles.SecretsDir+"/")
}

// handCopiedTunnel says what a tunnel token outside the bundle means for the two-hosts
// guard, with the two checks.
const handCopiedTunnel = "A tunnel token copied by hand bypasses import's check that the old host is stopped, so check it yourself " +
	"before the new host starts: Cloudflare dashboard → Zero Trust → Networking → Tunnels → your tunnel lists no connectors, " +
	"and `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps` on the old host lists no running container"

// references maps each host file a *_FILE setting names to that setting, and lists the
// settings whose file is outside the bundle or named in a way the new host may not match.
func references(settings map[string]*hostfiles.EnvFile, hostDirs []string) (map[string]string, []string) {
	refs := map[string]string{}
	var outside []string
	for _, name := range hostfiles.EnvFiles {
		f := settings[name]
		for _, key := range f.Keys() {
			if !strings.HasSuffix(key, "_FILE") || key == "CLOUDFLARE_SETUP_TOKEN_FILE" {
				continue
			}
			v, _ := f.Get(key)
			if strings.TrimSpace(v) == "" {
				continue
			}
			rel, absolute, ok := hostFile(name, v, hostDirs)
			switch {
			case ok && absolute:
				refs[rel] = key
				outside = append(outside, fmt.Sprintf("%s in %s names %s by its absolute path. It is carried as %s, but the new host's %s keeps that path: "+
					"if the new install's deploy directory is somewhere else, set %s=./%s there before starting", key, name, v, rel, name, key, rel))
			case ok:
				refs[rel] = key
			default:
				w := fmt.Sprintf("%s in %s names %s, outside secrets/: that file is not in the bundle; copy it to the new host by hand", key, name, v)
				if key == "TUNNEL_TOKEN_FILE" {
					w += ". " + handCopiedTunnel
				}
				outside = append(outside, w)
			}
		}
	}
	return refs, outside
}

// TunnelTokenPath is the host file the bundle's .env names as TUNNEL_TOKEN_FILE (the
// documented secrets/tunnel-token when it is not set), or "" when that is outside secrets/.
func (b *Bundle) TunnelTokenPath() string {
	v, _ := envFiles(b.files)[".env"].Get("TUNNEL_TOKEN_FILE")
	if strings.TrimSpace(v) == "" {
		spec, _ := hostfiles.LookupSecret("tunnel-token")
		return spec.Path
	}
	if rel, _, ok := hostFile(".env", v, b.Manifest.DeployDirs); ok {
		return rel
	}
	return ""
}

// classify sets each entry's role from the layout: an env file, the image pin, setup's
// state, a secret directory, a secret setup writes, a file a *_FILE setting names, or a
// file in secrets/admin. Anything else is carried and flagged Unknown.
func classify(entries []Entry, refs map[string]string) {
	known := map[string]string{hostfiles.ImagePin: "image pin", hostfiles.StateFile: "setup state"}
	for _, name := range hostfiles.EnvFiles {
		known[name] = "env file"
	}
	for _, d := range append(append([]hostfiles.DirSpec{}, hostfiles.Dirs...), hostfiles.AdminDir, hostfiles.ManagedDir) {
		known[d.Path] = "secret directory"
	}
	for _, name := range managed.FileNames() {
		known[path.Join(hostfiles.ManagedDir.Path, name)] = "key saved in the dashboard"
	}
	for _, s := range hostfiles.Secrets {
		known[s.Path] = s.Name
	}
	for i := range entries {
		e := &entries[i]
		e.Role, e.Unknown = known[e.Path], false
		if key, ok := refs[e.Path]; ok && e.Type == "file" {
			switch {
			case key == GoogleSecretKey:
				e.Role = "Google client secret"
			case key == SealingKeyKey:
				e.Role = "token sealing key"
			case e.Role == "":
				e.Role = key
			}
		}
		if e.Role == "" && e.Type == "file" && path.Dir(e.Path) == hostfiles.AdminDir.Path {
			switch hostfiles.AdminFileKind(path.Base(e.Path)) {
			case "secret":
				e.Role = "admin secret"
			case "set-aside":
				e.Role = "set-aside value"
			case "note":
				e.Role = "note on a set-aside value"
			}
		}
		if e.Role == "" {
			e.Role, e.Unknown = "not in setup's layout", true
		}
	}
}

// pathless drops the path from an *fs.PathError, whose path the caller already names.
func pathless(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
