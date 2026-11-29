package bundle

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"officerdashboard/internal/setup/hostfiles"
)

// Action is one line of an import plan. It never holds a secret value or file content.
type Action struct {
	Kind   hostfiles.Kind // Create, Exists or Conflict
	Path   string
	Detail string
}

// ImportPlan is what importing a bundle into a deploy directory does. Build it with
// PlanImport, show it with WriteText, then Apply it; a dry run stops after WriteText.
type ImportPlan struct {
	Root    string
	Actions []Action
	// TunnelTokens are the tunnel token files this plan creates: the layout's
	// secrets/tunnel-token, the file .env's TUNNEL_TOKEN_FILE names, and any file whose
	// content is a tunnel token. Writing one means this host can run the tunnel, so the
	// old host must be stopped first.
	TunnelTokens []TunnelToken
	// OtherInstall is the host name of a different dashboard whose .env is already in
	// Root, or "".
	OtherInstall string
	steps        []importStep
	owner        hostfiles.Owner
}

// TunnelToken is one tunnel token file a plan creates, with the owner and mode it gets
// and the tunnel ID in it ("" when the content does not decode).
type TunnelToken struct {
	Path, Mode string
	UID, GID   int
	ID         string
}

// Leftover marks a temporary file an interrupted write left in the deploy directory. It
// is reported, never written over, and does not stop the import.
const Leftover hostfiles.Kind = "leftover"

type importStep struct {
	rel  string
	dir  bool
	data []byte
	mode os.FileMode
	ids  hostfiles.IDs
}

// Count counts actions of one kind.
func (p *ImportPlan) Count(k hostfiles.Kind) int {
	n := 0
	for _, a := range p.Actions {
		if a.Kind == k {
			n++
		}
	}
	return n
}

// Conflicts counts what is already in the deploy directory and differs from the bundle.
func (p *ImportPlan) Conflicts() int { return p.Count(hostfiles.Conflict) }

// Changes counts the files and directories Apply would create.
func (p *ImportPlan) Changes() int { return len(p.steps) }

// PlanImport compares bundle b with the deploy directory root (a checkout: it must hold
// compose.cloudflare.yml) and plans the adopt rule: a missing file or directory is
// created with the bundle's mode and owner; an identical one is left as it is; anything
// that differs (content, env settings, type, a symlink in the way) is a conflict. Planning
// reads only, through o for owners.
func PlanImport(root string, b *Bundle, o hostfiles.Owner) (*ImportPlan, error) {
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	if _, err := os.Stat(filepath.Join(root, "compose.cloudflare.yml")); err != nil {
		return nil, fmt.Errorf("%s has no compose.cloudflare.yml: import into the server/deploy directory of a checkout of this repository", root)
	}
	p := &ImportPlan{Root: root, owner: o}
	add := func(kind hostfiles.Kind, rel, detail string) {
		p.Actions = append(p.Actions, Action{Kind: kind, Path: rel, Detail: detail})
	}
	tunnel := b.TunnelTokenPath()
	layoutTunnel, _ := hostfiles.LookupSecret("tunnel-token")
	for _, e := range b.Manifest.Entries {
		full := filepath.Join(root, filepath.FromSlash(e.Path))
		want := fmt.Sprintf("mode %s, owner %d:%d", e.Mode, e.UID, e.GID)
		if err := hostfiles.NoSymlinkAbove(root, e.Path); err != nil {
			add(hostfiles.Conflict, e.Path, "a directory above it is a symlink or not a directory; import never writes through it, left alone")
			continue
		}
		info, err := os.Lstat(full)
		if errors.Is(err, fs.ErrNotExist) {
			s := importStep{rel: e.Path, dir: e.Type == "dir", mode: e.mode(), ids: e.ids()}
			if e.Type == "dir" {
				add(hostfiles.Create, e.Path, "directory, "+want)
			} else {
				s.data = b.files[e.Path]
				add(hostfiles.Create, e.Path, fmt.Sprintf("%d bytes, %s (%s)", e.Size, want, e.Role))
				id, decodes := TunnelID(s.data)
				if e.Path == tunnel || e.Path == layoutTunnel.Path || decodes {
					t := TunnelToken{Path: e.Path, Mode: e.Mode, UID: e.UID, GID: e.GID, ID: id}
					if e.Path == tunnel { // the file cloudflared reads comes first
						p.TunnelTokens = append([]TunnelToken{t}, p.TunnelTokens...)
					} else {
						p.TunnelTokens = append(p.TunnelTokens, t)
					}
				}
			}
			p.steps = append(p.steps, s)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Path, pathless(err))
		}
		same := func(what string) string {
			got, err := o.Owner(full)
			if err != nil || info.Mode().Perm() != e.mode() || got != e.ids() {
				return fmt.Sprintf("%s; here it is mode %04o, owner %d:%d, the bundle has %s; left alone", what, info.Mode().Perm(), got.UID, got.GID, want)
			}
			return what
		}
		switch {
		case e.Type == "dir" && info.IsDir():
			add(hostfiles.Exists, e.Path, same("directory"))
		case e.Type == "dir":
			add(hostfiles.Conflict, e.Path, "is not a directory here; left alone")
		case !info.Mode().IsRegular():
			add(hostfiles.Conflict, e.Path, "is a symlink, a directory or a special file here; import never writes through it, left alone")
		default:
			here, err := os.ReadFile(full)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", e.Path, pathless(err))
			}
			kind, detail := compare(e, here, b.files[e.Path])
			clear(here)
			if kind == hostfiles.Exists {
				detail = same(detail)
			}
			add(kind, e.Path, detail)
		}
	}
	// Temporary files from an interrupted write, in the directories import writes into.
	dirs := []string{"."}
	for _, e := range b.Manifest.Entries {
		if e.Type == "dir" {
			dirs = append(dirs, e.Path)
		}
	}
	for _, rel := range dirs {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if info, err := os.Lstat(full); err != nil || !info.IsDir() || hostfiles.NoSymlinkAbove(root, rel) != nil {
			continue
		}
		entries, err := os.ReadDir(full)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rel, pathless(err))
		}
		for _, d := range entries {
			if tempName.MatchString(d.Name()) {
				left := path.Join(rel, d.Name())
				add(Leftover, left, "a temporary file left by an interrupted write; it may hold a secret value: delete it (rm -r "+left+")")
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(root, ".env")); err == nil {
		v, _ := hostfiles.ParseEnv(raw).Get("APP_URL")
		if h := hostname(v); h != "" && h != b.Manifest.Hostname {
			p.OtherInstall = h
		}
	}
	return p, nil
}

// compare an existing file with the bundle's copy of it. Env files are compared setting
// by setting, and only the names of the settings that differ are reported.
func compare(e Entry, here, bundled []byte) (hostfiles.Kind, string) {
	if bytes.Equal(here, bundled) {
		return hostfiles.Exists, "same content"
	}
	isEnv := false
	for _, name := range hostfiles.EnvFiles {
		isEnv = isEnv || name == e.Path
	}
	if !isEnv && e.Path != hostfiles.ImagePin {
		return hostfiles.Conflict, "holds a different value here; left alone"
	}
	a, c := hostfiles.ParseEnv(here), hostfiles.ParseEnv(bundled)
	var differ []string
	for _, key := range union(a.Keys(), c.Keys()) {
		x, okx := a.Get(key)
		y, oky := c.Get(key)
		if okx != oky || x != y {
			differ = append(differ, key)
		}
	}
	if len(differ) == 0 {
		return hostfiles.Exists, "same settings (comments or layout differ)"
	}
	return hostfiles.Conflict, "settings differ here: " + strings.Join(differ, ", ") + " (values not shown); left alone"
}

func union(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range append(append([]string(nil), a...), b...) {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// ErrConflicts refuses to apply a plan that has conflicts.
var ErrConflicts = errors.New("the deploy directory already holds files that differ from the bundle, so nothing was written")

// Apply creates the planned directories and files, in order, each with the bundle's mode
// and owner, through hostfiles: atomically, never replacing anything (a path that
// appeared since planning stops it), and checked with stat. A plan with any conflict
// writes nothing. On an error it stops; planning again plans only what is still missing.
func (p *ImportPlan) Apply() error {
	if p.Conflicts() > 0 {
		return ErrConflicts
	}
	for i, s := range p.steps {
		full := filepath.Join(p.Root, filepath.FromSlash(s.rel))
		var err error
		if s.dir {
			err = hostfiles.CreateDir(full, s.mode, s.ids, p.owner)
		} else {
			err = hostfiles.CreateFile(full, s.data, s.mode, s.ids, p.owner)
		}
		if err != nil {
			return fmt.Errorf("%w (%d of %d written; run import again to write the rest)", err, i, len(p.steps))
		}
	}
	return nil
}

// WriteText prints the plan, one line per file or directory, then a summary.
func (p *ImportPlan) WriteText(w io.Writer) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, a := range p.Actions {
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", a.Kind, a.Path, a.Detail)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	var parts []string
	for _, k := range []hostfiles.Kind{hostfiles.Create, hostfiles.Exists, hostfiles.Conflict, Leftover} {
		if n := p.Count(k); n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, k))
		}
	}
	if p.Changes() == 0 {
		parts = append([]string{"nothing to do"}, parts...)
	}
	_, err := fmt.Fprintf(w, "Import: %s.\n", strings.Join(parts, ", "))
	return err
}

// WriteText lists the bundle's files and directories: path, size, role, and a flag on
// what the layout does not know. It never shows content.
func (b *Bundle) WriteText(w io.Writer) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	var files, dirs, unknown int
	var total int64
	for _, e := range b.Manifest.Entries {
		size := "directory"
		if e.Type == "file" {
			files++
			total += e.Size
			size = fmt.Sprintf("%d bytes", e.Size)
		} else {
			dirs++
		}
		role := e.Role
		if e.Unknown {
			unknown++
			role = "NOT IN SETUP'S LAYOUT: carried as it is, check it belongs here"
		}
		fmt.Fprintf(tw, "  %s\t%s\tmode %s, owner %d:%d\t%s\n", e.Path, size, e.Mode, e.UID, e.GID, role)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(w, "%d files (%d bytes) and %d directories", files, total, dirs)
	if unknown > 0 {
		fmt.Fprintf(w, "; %d not in setup's layout (flagged above)", unknown)
	}
	fmt.Fprintln(w, ".")
	for _, x := range b.Manifest.Excluded {
		fmt.Fprintf(w, "  left out  %s: %s\n", x.Path, x.Reason)
	}
	return nil
}
