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
	"syscall"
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
	// ActiveTunnel is the token the install uses (the file .env's TUNNEL_TOKEN_FILE names),
	// as the bundle records it, or nil when the bundle has none: the one to rotate.
	ActiveTunnel *TunnelToken
	// OtherInstall is the host name of a different dashboard whose .env is already in
	// Root, or "".
	OtherInstall string
	steps        []importStep
	owner        hostfiles.Owner
	seen         map[string]seenDir // directories planning saw, by path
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
// that differs (content, env settings, type, a symlink in the way, a file too large to be
// one of the bundle's) is a conflict. Planning reads only regular files, through a
// non-blocking open checked against what Lstat saw, and at most MaxFileSize of each.
func PlanImport(root string, b *Bundle, o hostfiles.Owner) (*ImportPlan, error) {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved // a deploy directory reached through a symlink is planned as itself
	}
	rootInfo, err := os.Lstat(root)
	if err != nil || !rootInfo.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	if _, err := os.Stat(filepath.Join(root, "compose.cloudflare.yml")); err != nil {
		return nil, fmt.Errorf("%s has no compose.cloudflare.yml: import into the server/deploy directory of a checkout of this repository", root)
	}
	p := &ImportPlan{Root: root, owner: o, seen: map[string]seenDir{}}
	p.seen["."] = seenDir{info: rootInfo}
	add := func(kind hostfiles.Kind, rel, detail string) {
		p.Actions = append(p.Actions, Action{Kind: kind, Path: rel, Detail: detail})
	}
	active := b.TunnelTokenPath()
	layoutTunnel, _ := hostfiles.LookupSecret("tunnel-token")
	if e, ok := b.entry(active); ok && e.Type == "file" {
		id, _ := TunnelID(b.files[e.Path])
		p.ActiveTunnel = &TunnelToken{Path: e.Path, Mode: e.Mode, UID: e.UID, GID: e.GID, ID: id}
	}
	var envHere []byte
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
				if e.Path == active || e.Path == layoutTunnel.Path || decodes {
					p.TunnelTokens = append(p.TunnelTokens, TunnelToken{Path: e.Path, Mode: e.Mode, UID: e.UID, GID: e.GID, ID: id})
				}
			}
			p.steps = append(p.steps, s)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Path, hostfiles.Pathless(err))
		}
		got, ownerErr := o.Owner(full)
		same := func(what string) string {
			if ownerErr != nil || info.Mode().Perm() != e.mode() || got != e.ids() {
				return fmt.Sprintf("%s; here it is mode %04o, owner %d:%d, the bundle has %s; left alone", what, info.Mode().Perm(), got.UID, got.GID, want)
			}
			return what
		}
		switch {
		case e.Type == "dir" && info.IsDir():
			p.seen[e.Path] = seenDir{info: info, ids: got}
			add(hostfiles.Exists, e.Path, same("directory"))
		case e.Type == "dir":
			add(hostfiles.Conflict, e.Path, "is not a directory here; left alone")
		case !info.Mode().IsRegular():
			add(hostfiles.Conflict, e.Path, "is a symlink, a directory or a special file here; import never opens it, left alone")
		case info.Size() > MaxFileSize:
			add(hostfiles.Conflict, e.Path, fmt.Sprintf("is %d bytes here, larger than any file a bundle carries; left alone", info.Size()))
		default:
			here, err := readChecked(full, info)
			if errors.Is(err, errChanged) {
				add(hostfiles.Conflict, e.Path, "changed while import read it; left alone")
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", e.Path, hostfiles.Pathless(err))
			}
			kind, detail := compare(e, here, b.files[e.Path])
			if e.Path == ".env" {
				envHere = here
			} else {
				clear(here)
			}
			if kind == hostfiles.Exists {
				detail = same(detail)
			}
			add(kind, e.Path, detail)
		}
	}
	// Temporary files from an interrupted write, in the directories import writes into.
	// They are reported for the admin to look at, never removed or named in a command.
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
			return nil, fmt.Errorf("%s: %w", rel, hostfiles.Pathless(err))
		}
		for _, d := range entries {
			if tempName.MatchString(d.Name()) {
				add(Leftover, path.Join(rel, d.Name()), "looks like a temporary file an interrupted write left behind, and it may hold a secret value. "+
					"Look at it, and delete it once you are sure nothing uses it; import leaves it alone")
			}
		}
	}
	if envHere != nil {
		v, _ := hostfiles.ParseEnv(envHere).Get("APP_URL")
		if h := hostname(v); h != "" && h != b.Manifest.Hostname {
			p.OtherInstall = h
		}
		clear(envHere)
	}
	// Directories by depth, then files: Apply never depends on the manifest's order.
	sort.SliceStable(p.steps, func(i, j int) bool {
		a, c := p.steps[i], p.steps[j]
		if a.dir != c.dir {
			return a.dir
		}
		return a.dir && strings.Count(a.rel, "/") < strings.Count(c.rel, "/")
	})
	return p, nil
}

// errChanged is a file that is not what Lstat saw by the time it is opened.
var errChanged = errors.New("changed while it was read")

// openChecked opens the regular file Lstat described as info, without blocking (a FIFO
// swapped in cannot hang the read), and checks it is that same file.
func openChecked(full string, info os.FileInfo) (*os.File, error) {
	f, err := os.OpenFile(full, os.O_RDONLY|syscall.O_NONBLOCK|noFollow, 0)
	if err != nil {
		return nil, err
	}
	if now, err := f.Stat(); err != nil || !now.Mode().IsRegular() || !os.SameFile(info, now) {
		f.Close()
		return nil, errChanged
	}
	return f, nil
}

// readChecked reads a file through openChecked, to at most MaxFileSize bytes.
func readChecked(full string, info os.FileInfo) ([]byte, error) {
	f, err := openChecked(full, info)
	if err != nil {
		return nil, errChanged
	}
	defer f.Close()
	var buf bytes.Buffer
	buf.Grow(int(info.Size()) + bytes.MinRead) // no outgrown copy of a secret is left behind
	_, err = buf.ReadFrom(io.LimitReader(f, MaxFileSize+1))
	data := buf.Bytes()
	if err != nil {
		clear(data)
		return nil, err
	}
	if len(data) > MaxFileSize {
		clear(data)
		return nil, errChanged
	}
	return data, nil
}

// compare an existing file with the bundle's copy of it. Env files are compared setting
// by setting, and only the names of the settings that differ are reported. A setting is
// the same only when it is written the same way: quoting that Get reads alike can mean
// something else to Compose ($VAR expands unless single-quoted).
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
	var differ, written []string
	for _, key := range union(a.Keys(), c.Keys()) {
		x, okx := a.Raw(key)
		y, oky := c.Raw(key)
		gx, _ := a.Get(key)
		gy, _ := c.Get(key)
		switch {
		case okx != oky || gx != gy:
			differ = append(differ, key)
		case x != y:
			written = append(written, key) // same value as read, but quoted or commented differently
		}
	}
	if len(differ) == 0 && len(written) == 0 {
		return hostfiles.Exists, "same settings (comments or layout differ)"
	}
	var parts []string
	if len(differ) > 0 {
		parts = append(parts, "settings differ here: "+strings.Join(differ, ", "))
	}
	if len(written) > 0 {
		parts = append(parts, "settings are written differently here: "+strings.Join(written, ", ")+
			" (quotes or an inline comment; Compose may read them differently)")
	}
	return hostfiles.Conflict, strings.Join(parts, "; ") + " (values not shown); left alone"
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

// Apply creates the planned directories, by depth, then the files, each with the
// bundle's mode and owner, through hostfiles: atomically, never replacing anything (a path
// that appeared since planning stops it), and checked with stat. A plan with any conflict
// writes nothing. Before each write it checks again that every directory above the
// destination is the one planning saw (or this run created), with the same owner, and not
// a symlink; a change stops it. On an error it stops; planning again plans only what is
// still missing.
//
// What remains: the check and the write are separate path lookups, so a process that can
// write to these directories (root, or the dashboard's own user in secrets/app and
// secrets/backup) could still swap a parent in between. Closing that needs writes
// relative to directory handles, which hostfiles does not do.
func (p *ImportPlan) Apply() error {
	if p.Conflicts() > 0 {
		return ErrConflicts
	}
	for i, s := range p.steps {
		fail := func(err error) error {
			return fmt.Errorf("%w (%d of %d written; run import again to write the rest)", err, i, len(p.steps))
		}
		if err := p.parentsUnchanged(s.rel); err != nil {
			return fail(err)
		}
		full := filepath.Join(p.Root, filepath.FromSlash(s.rel))
		var err error
		if s.dir {
			err = hostfiles.CreateDir(full, s.mode, s.ids, p.owner)
		} else {
			err = hostfiles.CreateFile(full, s.data, s.mode, s.ids, p.owner)
		}
		if errors.Is(err, hostfiles.ErrWritten) {
			i++ // this one is there too
		}
		if err != nil {
			return fail(err)
		}
		if s.dir {
			info, err := os.Lstat(full)
			if err != nil {
				return fail(fmt.Errorf("%s: %w", s.rel, hostfiles.Pathless(err)))
			}
			p.seen[s.rel] = seenDir{info: info, ids: s.ids}
		}
	}
	return nil
}

// seenDir is a directory as planning saw it, or as Apply created it.
type seenDir struct {
	info os.FileInfo
	ids  hostfiles.IDs
}

// parentsUnchanged checks every directory from the deploy directory down to rel's parent.
func (p *ImportPlan) parentsUnchanged(rel string) error {
	var chain []string
	for dir := path.Dir(rel); ; dir = path.Dir(dir) {
		chain = append(chain, dir)
		if dir == "." {
			break
		}
	}
	for _, dir := range chain {
		was, ok := p.seen[dir]
		full := filepath.Join(p.Root, filepath.FromSlash(dir))
		now, err := os.Lstat(full)
		changed := !ok || err != nil || now.Mode()&fs.ModeSymlink != 0 || !now.IsDir() || !os.SameFile(was.info, now)
		if !changed && dir != "." {
			ids, err := p.owner.Owner(full)
			changed = err != nil || ids != was.ids
		}
		if changed {
			return fmt.Errorf("%s changed after import checked it (it was replaced, moved or turned into a symlink), so import stopped before writing %s", shown(dir), shown(rel))
		}
	}
	return nil
}

// WriteText prints the plan, one line per file or directory, then a summary.
func (p *ImportPlan) WriteText(w io.Writer) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, a := range p.Actions {
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", a.Kind, shown(a.Path), a.Detail)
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
		fmt.Fprintf(tw, "  %s\t%s\tmode %s, owner %d:%d\t%s\n", shown(e.Path), size, e.Mode, e.UID, e.GID, role)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	var end bytes.Buffer
	fmt.Fprintf(&end, "%d files (%d bytes) and %d directories", files, total, dirs)
	if unknown > 0 {
		fmt.Fprintf(&end, "; %d not in setup's layout (flagged above)", unknown)
	}
	fmt.Fprintln(&end, ".")
	for _, x := range b.Manifest.Excluded {
		fmt.Fprintf(&end, "  left out  %s: %s\n", shown(x.Path), x.Reason)
	}
	_, err := w.Write(end.Bytes())
	return err
}
