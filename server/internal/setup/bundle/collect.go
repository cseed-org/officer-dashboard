package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"officerdashboard/internal/setup/hostfiles"
)

// Options for Collect.
type Options struct {
	Version string           // the dashboard version, recorded in the manifest
	Now     func() time.Time // nil: time.Now
}

// GoogleSecretKey is the dashboard.env key naming the Google OAuth client secret. That
// secret also seals the Google tokens the dashboard stores (internal/api/server.go:
// calendar.NewSealer(cfg.Google.ClientSecret)), so a bundle must always carry it.
const GoogleSecretKey = "GOOGLE_OAUTH_CLIENT_SECRET_FILE"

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
		f, err := os.Open(p)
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
			data, err := os.ReadFile(full)
			if err != nil {
				return fmt.Errorf("%s: %w", rel, pathless(err))
			}
			if len(data) > MaxFileSize {
				clear(data)
				return fmt.Errorf("%s grew past %d bytes while it was read", rel, MaxFileSize)
			}
			if total += int64(len(data)); total > MaxArchive {
				clear(data)
				return fmt.Errorf("the files come to more than the %d bytes a bundle carries", MaxArchive)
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
		AppURL: appURL, Hostname: host, Entries: b.Manifest.Entries}

	// The Cloudflare setup token is a short-lived credential for setup only; it is left out
	// wherever it is.
	excluded := map[string]string{}
	if v, _ := settings[".env"].Get("CLOUDFLARE_SETUP_TOKEN_FILE"); v != "" && !filepath.IsAbs(v) {
		excluded[path.Clean(filepath.ToSlash(v))] = "the Cloudflare setup token (CLOUDFLARE_SETUP_TOKEN_FILE)"
	}
	secrets := filepath.Join(root, hostfiles.SecretsDir)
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
			return add(rel, info)
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(b.Manifest.Entries, func(i, j int) bool { return b.Manifest.Entries[i].Path < b.Manifest.Entries[j].Path })

	refs, warnings := references(settings, b.files)
	b.Warnings = append(b.Warnings, warnings...)
	for rel, key := range refs {
		if _, have := b.files[rel]; !have {
			if _, left := excluded[rel]; !left {
				b.Warnings = append(b.Warnings, fmt.Sprintf("%s names %s, which does not exist; the new host will need it", key, rel))
			}
		}
	}
	if v, set := settings["dashboard.env"].Get(GoogleSecretKey); set && strings.TrimSpace(v) != "" {
		rel, inside := hostfiles.HostPath("dashboard.env", v)
		if _, have := b.files[rel]; !inside || !have {
			return nil, fmt.Errorf("dashboard.env sets %s, but the file it names is not under secrets/app on this host. "+
				"The Google client secret also seals the stored Google tokens, so a bundle always carries it: "+
				"put it at secrets/app/google-oauth-client-secret and point %s at /run/secrets/app/google-oauth-client-secret, then export again",
				GoogleSecretKey, GoogleSecretKey)
		}
	}
	classify(b.Manifest.Entries, refs)
	sort.Strings(b.Warnings)
	ok = true
	return b, nil
}

// envFiles parses the bundle's env files (an absent one is empty).
func envFiles(files map[string][]byte) map[string]*hostfiles.EnvFile {
	out := map[string]*hostfiles.EnvFile{}
	for _, name := range hostfiles.EnvFiles {
		out[name] = hostfiles.ParseEnv(files[name])
	}
	return out
}

// hostFile is the bundled host file that a *_FILE value in envFile names: HostPath's
// mapping, or, for an absolute path in .env (Compose accepts one as a bind-mount source),
// the bundled file under secrets/ that the path ends with. absolute reports the latter.
func hostFile(envFile, value string, files map[string][]byte) (rel string, absolute, ok bool) {
	if rel, ok := hostfiles.HostPath(envFile, value); ok {
		return rel, false, true
	}
	clean := path.Clean(filepath.ToSlash(strings.TrimSpace(value)))
	if envFile != ".env" || !path.IsAbs(clean) {
		return "", false, false
	}
	for i := strings.Index(clean, "/"+hostfiles.SecretsDir+"/"); i >= 0; {
		if cand := clean[i+1:]; files[cand] != nil {
			return cand, true, true
		}
		next := strings.Index(clean[i+1:], "/"+hostfiles.SecretsDir+"/")
		if next < 0 {
			break
		}
		i += 1 + next
	}
	return "", true, false
}

// handCopiedTunnel says what a tunnel token outside the bundle means for the two-hosts
// guard, with the two checks.
const handCopiedTunnel = "A tunnel token copied by hand bypasses import's check that the old host is stopped, so check it yourself " +
	"before the new host starts: Cloudflare dashboard → Zero Trust → Networking → Tunnels → your tunnel lists no connectors, " +
	"and `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps` on the old host lists no running container"

// references maps each host file a *_FILE setting names to that setting, and lists the
// settings whose file is outside the bundle or named in a way the new host may not match.
func references(settings map[string]*hostfiles.EnvFile, files map[string][]byte) (map[string]string, []string) {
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
			rel, absolute, ok := hostFile(name, v, files)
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
// documented secrets/tunnel-token when it names none inside secrets/).
func (b *Bundle) TunnelTokenPath() string {
	v, _ := envFiles(b.files)[".env"].Get("TUNNEL_TOKEN_FILE")
	if rel, _, ok := hostFile(".env", v, b.files); ok {
		return rel
	}
	spec, _ := hostfiles.LookupSecret("tunnel-token")
	return spec.Path
}

// classify sets each entry's role from the layout: an env file, the image pin, setup's
// state, a secret directory, a secret setup writes, a file a *_FILE setting names, or a
// file in secrets/admin. Anything else is carried and flagged Unknown.
func classify(entries []Entry, refs map[string]string) {
	known := map[string]string{hostfiles.ImagePin: "image pin", hostfiles.StateFile: "setup state"}
	for _, name := range hostfiles.EnvFiles {
		known[name] = "env file"
	}
	for _, d := range append(hostfiles.Dirs, hostfiles.AdminDir) {
		known[d.Path] = "secret directory"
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
