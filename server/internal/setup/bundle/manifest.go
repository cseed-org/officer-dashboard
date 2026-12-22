// Package bundle moves a dashboard install's host files to another machine: `dashboard
// setup export` collects the env files, the image pin and everything under secrets/
// into one age-encrypted file, and `dashboard setup import` checks that file completely
// and writes it into a fresh deploy directory with the recorded owners and modes.
//
// What a bundle never holds: the backup age private key (export stops if it finds one
// under the deploy directory), the SQLite database (it moves by backup and restore),
// registry credentials, the Cloudflare setup token, and the updater's lock and state
// files. The file set comes from hostfiles' layout, not from a list of its own.
//
// The plaintext archive exists only in this process's memory: it is built in a byte
// slice, encrypted from there, and zeroed afterwards. Nothing secret is written to a
// file, a temporary file or another process, and errors name paths, never contents.
package bundle

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"officerdashboard/internal/setup/hostfiles"
)

// Limits. A secret file is small; a larger one is not one setup knows how to carry.
const (
	FormatVersion = 1
	MaxFileSize   = 1 << 20  // one file in the bundle
	MaxArchive    = 16 << 20 // the whole plaintext archive
	maxEntries    = 4096
	manifestName  = "manifest.json"
	filesPrefix   = "files/"
)

// Entry is one file or directory in the bundle, as it was on the source host.
type Entry struct {
	Path    string `json:"path"` // relative to the deploy directory, with '/'
	Type    string `json:"type"` // "file" or "dir"
	Mode    string `json:"mode"` // permission bits in octal, such as "0400"
	UID     int    `json:"uid"`
	GID     int    `json:"gid"`
	Size    int64  `json:"size,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	Role    string `json:"role"`              // what the layout says it is
	Unknown bool   `json:"unknown,omitempty"` // the layout does not know it; carried anyway
}

// Excluded is a file the export saw and left out on purpose.
type Excluded struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Manifest describes a bundle. It holds no secret: paths, sizes, checksums, modes and
// owners only.
type Manifest struct {
	Format   int    `json:"format"`
	Version  string `json:"version"`  // the dashboard version that made it
	Created  string `json:"created"`  // RFC 3339, UTC
	AppURL   string `json:"app_url"`  // the source install's APP_URL
	Hostname string `json:"hostname"` // its host name
	// DeployDirs are the source deploy directory's absolute paths on its host, so an
	// absolute *_FILE value in .env can be matched to a carried file by prefix.
	DeployDirs []string   `json:"deploy_dirs,omitempty"`
	Entries    []Entry    `json:"entries"`
	Excluded   []Excluded `json:"excluded,omitempty"`
}

// Bundle is a manifest and the contents of its files, in memory only.
type Bundle struct {
	Manifest Manifest
	// Warnings are things the admin must do by hand (a *_FILE setting that points outside
	// secrets/, for example). They name settings and paths only.
	Warnings []string
	files    map[string][]byte
}

// Wipe overwrites every file content the bundle holds. Call it once the bundle is
// sealed or imported.
func (b *Bundle) Wipe() {
	for _, data := range b.files {
		clear(data)
	}
	b.files = nil
}

// Content is the content of the bundle's file rel (nil when it has none). It may be a
// secret: callers use it only to read a setting or a tunnel ID, and never print it.
func (b *Bundle) Content(rel string) []byte { return b.files[rel] }

// Files lists the bundle's file entries (not its directories), in path order.
func (b *Bundle) Files() []Entry {
	var out []Entry
	for _, e := range b.Manifest.Entries {
		if e.Type == "file" {
			out = append(out, e)
		}
	}
	return out
}

func (b *Bundle) entry(rel string) (Entry, bool) {
	for _, e := range b.Manifest.Entries {
		if e.Path == rel {
			return e, true
		}
	}
	return Entry{}, false
}

// hostname is the host of an APP_URL, or "" when it is not an https origin.
func hostname(appURL string) string {
	u, err := url.Parse(strings.TrimSpace(appURL))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// topFiles are the host files beside secrets/ that a bundle carries.
func topFiles() []string {
	return append(slices.Clone(hostfiles.EnvFiles), hostfiles.ImagePin, hostfiles.StateFile)
}

// checkPath refuses a path that is not a clean relative path inside the layout's roots:
// the top files, secrets/ and what is below it.
func checkPath(rel string) error {
	switch {
	case rel == "":
		return errors.New("an empty path")
	case len(rel) > 512:
		return fmt.Errorf("path %.40q… is too long", rel)
	case strings.ContainsFunc(rel, func(r rune) bool { return r == '\\' || !unicode.IsPrint(r) }):
		return fmt.Errorf("path %q has a backslash or a control character", rel)
	case path.IsAbs(rel):
		return fmt.Errorf("path %q is absolute", rel)
	case path.Clean(rel) != rel || slices.Contains(strings.Split(rel, "/"), ".."):
		return fmt.Errorf("path %q leaves its directory or is not clean", rel)
	case slices.Contains(topFiles(), rel), rel == hostfiles.SecretsDir, strings.HasPrefix(rel, hostfiles.SecretsDir+"/"):
		return nil
	}
	return fmt.Errorf("path %q is outside the deploy directory's host files (the env files, %s, %s and %s/)",
		rel, hostfiles.ImagePin, hostfiles.StateFile, hostfiles.SecretsDir)
}

var (
	modeRE    = regexp.MustCompile(`^0[0-7]{3}$`)
	sumRE     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	versionRE = regexp.MustCompile(`^[0-9A-Za-z.+_-]{1,64}$`)
	hostRE    = regexp.MustCompile(`^[a-z0-9.-]{1,253}$`)
	// tempName is a temporary file or directory hostfiles writes before it renames or
	// links it into place (os.CreateTemp and os.MkdirTemp with ".<name>.tmp-*"), or one the
	// dashboard writes in secrets/app-managed (".tmp-*" and ".tmp-writable-*"). One left
	// behind by an interrupted write may hold a secret.
	tempName = regexp.MustCompile(`^\.(.+\.tmp-|tmp-(writable-)?)[0-9]+$`)
)

// plainPath matches a path that prints as it is; anything else is shown quoted.
var plainPath = regexp.MustCompile(`^[A-Za-z0-9._/+@-]+$`)

// Shown is shown, for the command's own output.
func Shown(p string) string { return shown(p) }

// shown is a path found on disk or in a bundle, quoted (Go syntax) unless it is plain:
// spaces, quotes, shell metacharacters and control characters stay visible and inert.
func shown(p string) string {
	if plainPath.MatchString(p) {
		return p
	}
	return strconv.Quote(p)
}

// plainVersion is v when it is a plain version string, else "unknown".
func plainVersion(v string) string {
	if versionRE.MatchString(v) {
		return v
	}
	return "unknown"
}

func formatMode(m fs.FileMode) string { return fmt.Sprintf("%04o", m.Perm()) }

// parseMode reads an Entry's mode: permission bits only, never set-ID or sticky bits,
// and never writable by other users.
func parseMode(s string) (os.FileMode, error) {
	if !modeRE.MatchString(s) {
		return 0, fmt.Errorf("mode %q is not four octal digits of permission bits", s)
	}
	n, _ := strconv.ParseUint(s, 8, 32)
	m := os.FileMode(n)
	if m&0o002 != 0 {
		return 0, fmt.Errorf("mode %s lets every user write it", s)
	}
	return m, nil
}

func (e Entry) mode() os.FileMode {
	m, _ := parseMode(e.Mode)
	return m
}

func (e Entry) ids() hostfiles.IDs { return hostfiles.IDs{UID: e.UID, GID: e.GID} }

// checkManifest checks everything about a manifest that does not need the files:
// version, host name, and each entry's path, type, mode, owner, size and checksum
// fields, with every file's parent directories listed.
func checkManifest(m *Manifest) error {
	if m.Format != FormatVersion {
		return fmt.Errorf("it is bundle format %d; this setup reads format %d (import it with the dashboard version that made it, %q)", m.Format, FormatVersion, m.Version)
	}
	if m.Hostname == "" || hostname(m.AppURL) != m.Hostname || !hostRE.MatchString(m.Hostname) {
		return errors.New("its manifest has no source APP_URL and host name that agree")
	}
	// Text from the manifest reaches the terminal, so it must be plain.
	if !versionRE.MatchString(m.Version) {
		return errors.New("its manifest's dashboard version is not a plain version string")
	}
	if ts, err := time.Parse(time.RFC3339, m.Created); err != nil || ts.UTC().Format(time.RFC3339) != m.Created {
		return errors.New("its manifest's creation time is not an RFC 3339 UTC time")
	}
	if len(m.DeployDirs) > 4 {
		return errors.New("its manifest lists more than four deploy directories")
	}
	for _, d := range m.DeployDirs {
		if !path.IsAbs(d) || path.Clean(d) != d || d == "/" || len(d) > 512 || strings.ContainsFunc(d, func(r rune) bool { return !unicode.IsPrint(r) }) {
			return fmt.Errorf("its manifest's deploy directory %q is not a clean absolute path", d)
		}
	}
	if len(m.Entries) == 0 || len(m.Entries) > maxEntries {
		return fmt.Errorf("its manifest lists %d entries", len(m.Entries))
	}
	seen := map[string]string{}
	for _, e := range m.Entries {
		if err := checkPath(e.Path); err != nil {
			return err
		}
		if _, dup := seen[e.Path]; dup {
			return fmt.Errorf("%s is listed twice", e.Path)
		}
		seen[e.Path] = e.Type
		if _, err := parseMode(e.Mode); err != nil {
			return fmt.Errorf("%s: %w", e.Path, err)
		}
		if e.UID < 0 || e.GID < 0 || e.UID > 1<<31-2 || e.GID > 1<<31-2 {
			return fmt.Errorf("%s: owner %d:%d is not a user and group ID", e.Path, e.UID, e.GID)
		}
		switch e.Type {
		case "file":
			if e.Size < 0 || e.Size > MaxFileSize || !sumRE.MatchString(e.SHA256) {
				return fmt.Errorf("%s: size or checksum missing or out of range", e.Path)
			}
			if e.Path == hostfiles.SecretsDir {
				return fmt.Errorf("%s must be a directory", e.Path)
			}
		case "dir":
			if e.Path != hostfiles.SecretsDir && !strings.HasPrefix(e.Path, hostfiles.SecretsDir+"/") {
				return fmt.Errorf("%s: only %s/ and what is below it are directories", e.Path, hostfiles.SecretsDir)
			}
			if e.Size != 0 || e.SHA256 != "" {
				return fmt.Errorf("%s: a directory has no size or checksum", e.Path)
			}
		default:
			return fmt.Errorf("%s: type %q is neither file nor dir", e.Path, e.Type)
		}
	}
	for _, e := range m.Entries {
		for dir := path.Dir(e.Path); dir != "."; dir = path.Dir(dir) {
			if seen[dir] != "dir" {
				return fmt.Errorf("%s: its directory %s is not listed as a directory", e.Path, dir)
			}
		}
	}
	return nil
}
