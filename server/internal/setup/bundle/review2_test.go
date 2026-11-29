package bundle

// Second review of PR #131 (C-1 to C-10): each test reproduces one finding.

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"

	"officerdashboard/internal/setup/hostfiles"
)

func collectWith(t *testing.T, files map[string]fakeFile, opt func(dir string) Options) (*Bundle, string, error) {
	t.Helper()
	dir, o := checkout(t), &memOwner{}
	populate(t, dir, o, files)
	b, err := Collect(dir, o, opt(dir))
	return b, dir, err
}

func paths(b *Bundle) map[string]bool {
	out := map[string]bool{}
	for _, e := range b.Manifest.Entries {
		out[e.Path] = true
	}
	return out
}

// C-1: an absolute CLOUDFLARE_SETUP_TOKEN_FILE inside the deploy directory, with any
// name, is left out; an outside path that merely ends like a bundled file is not
// mistaken for it.
func TestTheSetupTokenIsLeftOutWhereverItIsInTheDeployDirectory(t *testing.T) {
	files := installFiles()
	files["secrets/admin/cf-provision"] = fakeFile{secretValue("cf-provision"), 0o400, root}
	b, dir, err := collectWith(t, files, func(dir string) Options {
		env := files[".env"].data + "CLOUDFLARE_SETUP_TOKEN_FILE=" + filepath.ToSlash(dir) + "/secrets/admin/cf-provision\n"
		os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600)
		return Options{HostDirs: []string{filepath.ToSlash(dir)}}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	if paths(b)["secrets/admin/cf-provision"] {
		t.Fatal("an absolute in-tree Cloudflare setup token was bundled")
	}
	left := false
	for _, x := range b.Manifest.Excluded {
		left = left || x.Path == "secrets/admin/cf-provision"
	}
	if !left {
		t.Fatalf("it is not listed as left out: %+v (dir %s)", b.Manifest.Excluded, dir)
	}

	// The launcher resolves symlinked spellings and passes the result as Exclude.
	files2 := installFiles()
	files2["secrets/admin/other-name"] = fakeFile{secretValue("cf-2"), 0o400, root}
	b2, _, err := collectWith(t, files2, func(string) Options { return Options{Exclude: []string{"secrets/admin/other-name"}} })
	if err != nil {
		t.Fatal(err)
	}
	defer b2.Wipe()
	if paths(b2)["secrets/admin/other-name"] {
		t.Fatal("an Exclude path was bundled")
	}

	// An outside path that ends like a bundled file does not exclude that file.
	files3 := installFiles()
	b3, _, err := collectWith(t, files3, func(dir string) Options {
		env := files3[".env"].data + "CLOUDFLARE_SETUP_TOKEN_FILE=/root/secrets/app/discord-client-secret\n"
		os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600)
		return Options{HostDirs: []string{filepath.ToSlash(dir)}}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b3.Wipe()
	if !paths(b3)["secrets/app/discord-client-secret"] {
		t.Fatal("a secret was left out because an outside setup-token path shares its suffix")
	}
}

// C-9: an outside absolute TUNNEL_TOKEN_FILE that ends like a bundled file is outside;
// one under the recorded host deploy directory is the bundled file.
func TestAbsoluteTunnelTokenPathsMatchOnlyTheHostDeployDirectory(t *testing.T) {
	files := installFiles()
	files[".env"] = fakeFile{"APP_URL=https://dash.club.example\nTUNNEL_TOKEN_FILE=/elsewhere/secrets/tunnel-token\n", 0o600, root}
	b, _, err := collectWith(t, files, func(dir string) Options { return Options{HostDirs: []string{"/opt/club/server/deploy"}} })
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(b.Warnings, "\n")
	if !strings.Contains(all, "outside secrets/") {
		t.Fatalf("an outside path was matched by its suffix:\n%s", all)
	}
	b.Wipe()

	files[".env"] = fakeFile{"APP_URL=https://dash.club.example\nTUNNEL_TOKEN_FILE=/opt/club/server/deploy/secrets/tunnel-token\n", 0o600, root}
	b, _, err = collectWith(t, files, func(dir string) Options { return Options{HostDirs: []string{"/opt/club/server/deploy"}} })
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	if b.TunnelTokenPath() != "secrets/tunnel-token" || strings.Contains(strings.Join(b.Warnings, "\n"), "outside secrets/") {
		t.Fatalf("TunnelTokenPath %q, warnings %v", b.TunnelTokenPath(), b.Warnings)
	}
}

// C-2: export refuses a bundle that import would refuse: the whole archive with its
// headers over MaxArchive, more entries than maxEntries, or a manifest over MaxFileSize.
func TestExportEnforcesTheReadersLimits(t *testing.T) {
	big := func(n int) string { return strings.Repeat("x", n) }
	for name, add := range map[string]func(files map[string]fakeFile){
		// The contents come to one byte under MaxArchive, which export's own sum allows;
		// the tar headers, padding and manifest push the archive over.
		"archive size": func(files map[string]fakeFile) {
			used := 0
			for _, f := range files {
				used += len(f.data)
			}
			for i := 0; i < 15; i++ {
				files[fmt.Sprintf("secrets/app/blob-%02d", i)] = fakeFile{big(MaxFileSize), 0o400, app}
			}
			files["secrets/app/blob-15"] = fakeFile{big(MaxArchive - 15*MaxFileSize - used - 1), 0o400, app}
		},
		"entry count": func(files map[string]fakeFile) {
			for i := 0; i < maxEntries; i++ {
				files[fmt.Sprintf("secrets/app/f%05d", i)] = fakeFile{"x", 0o400, app}
			}
		},
		"manifest size": func(files map[string]fakeFile) {
			long := big(200)
			for i := 0; i < 3500; i++ {
				files[fmt.Sprintf("secrets/app/%s-%05d", long, i)] = fakeFile{"x", 0o400, app}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			files := installFiles()
			add(files)
			dir, o := checkout(t), &memOwner{}
			fastPopulate(t, dir, o, files)
			_, err := Collect(dir, o, Options{})
			if err == nil || !strings.Contains(err.Error(), "import accepts") {
				t.Fatalf("got %v", err)
			}
		})
	}
}

// fastPopulate is populate without per-file owners (they default to root), for tests
// with thousands of files.
func fastPopulate(t *testing.T, dir string, o *memOwner, files map[string]fakeFile) {
	t.Helper()
	for rel := range installDirs {
		os.MkdirAll(filepath.Join(dir, rel), 0o755)
	}
	for rel, f := range files {
		path := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(f.data), 0o600); err != nil {
			t.Fatal(err)
		}
		os.Chmod(path, f.mode)
	}
	for rel, d := range installDirs {
		os.Chmod(filepath.Join(dir, rel), d.mode)
	}
	t.Cleanup(func() { chmodTree(dir) })
}

// C-4: a leftover's name is quoted, and no command built from it is printed.
func TestLeftoverNamesAreQuotedAndNeverACommand(t *testing.T) {
	b, err := open(exported(t))
	if err != nil {
		t.Fatal(err)
	}
	dst := checkout(t)
	os.MkdirAll(filepath.Join(dst, "secrets", "app"), 0o700)
	odd := ".x $(touch pwned) y.tmp-42"
	os.WriteFile(filepath.Join(dst, "secrets", "app", odd), []byte("half"), 0o400)
	p, err := PlanImport(dst, b, &memOwner{})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	p.WriteText(&text)
	out := text.String()
	if strings.Contains(out, "rm ") {
		t.Fatalf("a delete command is printed:\n%s", out)
	}
	if !strings.Contains(out, fmt.Sprintf("%q", "secrets/app/"+odd)) {
		t.Fatalf("the leftover is not quoted:\n%s", out)
	}
	if p.Count(Leftover) != 1 {
		t.Fatalf("leftovers: %d", p.Count(Leftover))
	}
}

// C-4: names export prints as left out are quoted too.
func TestLeftOutNamesAreQuoted(t *testing.T) {
	files := installFiles()
	files["secrets/app/.a b.tmp-7"] = fakeFile{"half", 0o400, app}
	b, _, err := collectWith(t, files, func(string) Options { return Options{} })
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	var text strings.Builder
	b.WriteText(&text)
	if !strings.Contains(text.String(), `"secrets/app/.a b.tmp-7"`) {
		t.Fatalf("not quoted:\n%s", text.String())
	}
}

// C-5: a parent directory swapped between the plan and the write stops the import
// before anything goes through it.
func TestApplyStopsWhenAParentChangesAfterPlanning(t *testing.T) {
	b, err := open(exported(t))
	if err != nil {
		t.Fatal(err)
	}
	dst := checkout(t)
	for _, d := range []string{"secrets", "secrets/app"} {
		os.Mkdir(filepath.Join(dst, d), 0o755)
	}
	o := &memOwner{}
	o.Chown(filepath.Join(dst, "secrets"), hostfiles.Root)
	o.Chown(filepath.Join(dst, "secrets/app"), app)
	p, err := PlanImport(dst, b, o)
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Rename(filepath.Join(dst, "secrets", "app"), filepath.Join(dst, "secrets", "app.old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dst, "secrets", "app")); err != nil {
		t.Fatal(err)
	}
	err = p.Apply()
	if err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("Apply after a parent changed: %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatal("import wrote through the swapped parent")
	}

	// A real directory put in its place is a change too.
	os.Remove(filepath.Join(dst, "secrets", "app"))
	os.Mkdir(filepath.Join(dst, "secrets", "app"), 0o700)
	p2, err := PlanImport(dst, b, o)
	if err != nil {
		t.Fatal(err)
	}
	os.Rename(filepath.Join(dst, "secrets", "app"), filepath.Join(dst, "secrets", "app.2"))
	os.Mkdir(filepath.Join(dst, "secrets", "app"), 0o700)
	if err := p2.Apply(); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("Apply after a parent was replaced: %v", err)
	}

	// The same directory with another owner is a change too.
	os.Remove(filepath.Join(dst, "secrets", "app"))
	os.Mkdir(filepath.Join(dst, "secrets", "app"), 0o700)
	o.Chown(filepath.Join(dst, "secrets/app"), app)
	p3, err := PlanImport(dst, b, o)
	if err != nil {
		t.Fatal(err)
	}
	o.Chown(filepath.Join(dst, "secrets/app"), hostfiles.IDs{UID: 999, GID: 999})
	if err := p3.Apply(); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("Apply after a parent's owner changed: %v", err)
	}
}

// C-6: the archive's order does not matter: directories are created by depth, before
// any file.
func TestImportDoesNotDependOnManifestOrder(t *testing.T) {
	ct := reseal(t, exported(t), func(m *Manifest, _ *[]rawEntry) {
		for i, j := 0, len(m.Entries)-1; i < j; i, j = i+1, j-1 {
			m.Entries[i], m.Entries[j] = m.Entries[j], m.Entries[i]
		}
	})
	b, err := open(ct)
	if err != nil {
		t.Fatal(err)
	}
	p, err := PlanImport(checkout(t), b, &memOwner{})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(); err != nil {
		t.Fatalf("a reversed manifest fails part way: %v", err)
	}
}

// C-7: env settings that decode alike but are written differently (quoting changes how
// Compose expands a value) are a conflict, not the same settings.
func TestEnvSettingsWrittenDifferentlyConflict(t *testing.T) {
	files := installFiles()
	files["dashboard.env"] = fakeFile{"APP_URL=https://dash.club.example\nGREETING=$HOME\n", 0o600, root}
	src, so := checkout(t), &memOwner{}
	populate(t, src, so, files)
	b, err := open(sealed(t, src, so))
	if err != nil {
		t.Fatal(err)
	}
	dst := checkout(t)
	os.WriteFile(filepath.Join(dst, "dashboard.env"), []byte("APP_URL=https://dash.club.example\nGREETING='$HOME'\n"), 0o600)
	p, err := PlanImport(dst, b, &memOwner{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range p.Actions {
		if a.Path == "dashboard.env" {
			if a.Kind != hostfiles.Conflict || !strings.Contains(a.Detail, "GREETING") {
				t.Fatalf("dashboard.env: %+v", a)
			}
			return
		}
	}
	t.Fatal("no action for dashboard.env")
}

// C-9: content detection needs every field a real tunnel token has.
func TestTunnelIDNeedsTheFieldsOfARealToken(t *testing.T) {
	enc := func(s string) []byte { return []byte(base64.StdEncoding.EncodeToString([]byte(s))) }
	id := "12345678-90ab-cdef-1234-567890abcdef"
	secret := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	if _, ok := TunnelID(enc(`{"a":"0123456789abcdef0123456789abcdef","t":"` + id + `","s":"` + secret + `"}`)); !ok {
		t.Fatal("a real token shape is not recognised")
	}
	for name, s := range map[string]string{
		"no account":    `{"t":"` + id + `","s":"` + secret + `"}`,
		"no secret":     `{"a":"0123456789abcdef0123456789abcdef","t":"` + id + `"}`,
		"settings blob": `{"t":"` + id + `","name":"club settings"}`,
	} {
		if _, ok := TunnelID(enc(s)); ok {
			t.Errorf("%s is taken for a tunnel token", name)
		}
	}
}

// C-9 / F-10: rotation advice names only the token the install uses (.env's), with its
// recorded owner and mode, never an archived copy that happens to be new.
func TestTheActiveTunnelTokenIsSeparateFromArchivedCopies(t *testing.T) {
	files := installFiles()
	files["secrets/tunnel-token"] = fakeFile{decodableTunnelToken(), 0o440, hostfiles.IDs{UID: 4321, GID: 4322}}
	files["secrets/admin/tunnel-token.20261127T120000.000000000Z"] = fakeFile{decodableTunnelToken(), 0o400, root}
	src, so := checkout(t), &memOwner{}
	populate(t, src, so, files)
	b, err := open(sealed(t, src, so))
	if err != nil {
		t.Fatal(err)
	}
	// Here the active token already exists, identical; only the set-aside copy is new.
	dst, do := checkout(t), &memOwner{}
	os.MkdirAll(filepath.Join(dst, "secrets"), 0o711)
	os.WriteFile(filepath.Join(dst, "secrets", "tunnel-token"), []byte(decodableTunnelToken()), 0o440)
	do.Chown(filepath.Join(dst, "secrets", "tunnel-token"), hostfiles.IDs{UID: 4321, GID: 4322})
	p, err := PlanImport(dst, b, do)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.TunnelTokens) != 1 || p.TunnelTokens[0].Path == "secrets/tunnel-token" {
		t.Fatalf("guarded: %+v", p.TunnelTokens)
	}
	if p.ActiveTunnel == nil || p.ActiveTunnel.Path != "secrets/tunnel-token" || p.ActiveTunnel.UID != 4321 || p.ActiveTunnel.Mode != "0440" {
		t.Fatalf("active: %+v", p.ActiveTunnel)
	}
}

// C-10: planning never blocks on a FIFO and never reads a huge file at a destination.
func TestPlanningReadsOnlyBoundedRegularFiles(t *testing.T) {
	b, err := open(exported(t))
	if err != nil {
		t.Fatal(err)
	}
	dst := checkout(t)
	huge := filepath.Join(dst, "dashboard.env")
	f, err := os.Create(huge)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(4 << 30); err != nil { // sparse: no disk used
		t.Fatal(err)
	}
	f.Close()
	if err := makeFIFO(filepath.Join(dst, ".env")); err != nil {
		t.Skip("no FIFOs here:", err)
	}
	done := make(chan error, 1)
	var p *ImportPlan
	go func() {
		var err error
		p, err = PlanImport(dst, b, &memOwner{})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-timeout(5):
		t.Fatal("planning hung on a FIFO")
	}
	kinds := map[string]hostfiles.Kind{}
	for _, a := range p.Actions {
		kinds[a.Path] = a.Kind
	}
	if kinds[".env"] != hostfiles.Conflict || kinds["dashboard.env"] != hostfiles.Conflict {
		t.Fatalf("kinds: %v", kinds)
	}
}

// F-8: the production cap is one step above the work factor export actually writes.
func TestTheProductionWorkFactorCap(t *testing.T) {
	r, err := PassphraseRecipient(testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w, err := age.Encrypt(&out, r) // age's default, as export uses it
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	header, _, _ := strings.Cut(out.String(), "\n---")
	var salt string
	var written int
	if _, err := fmt.Sscanf(header[strings.Index(header, "-> scrypt "):], "-> scrypt %s %d", &salt, &written); err != nil {
		t.Fatal(err)
	}
	if maxWorkFactor != written+1 {
		t.Fatalf("export writes work factor %d; import accepts up to %d, want %d", written, maxWorkFactor, written+1)
	}
}

var _ = errors.New
