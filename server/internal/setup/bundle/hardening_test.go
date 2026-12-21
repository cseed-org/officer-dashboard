package bundle

import (
	"archive/tar"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"filippo.io/age"

	"officerdashboard/internal/setup/hostfiles"
)

// decodableTunnelToken is a tunnel token in the shape cloudflared reads (base64 JSON
// {"a","t","s"}), with a sentinel secret built at run time.
func decodableTunnelToken() string {
	secret := base64.StdEncoding.EncodeToString([]byte(secretValue("tunnel-secret")))
	return base64.StdEncoding.EncodeToString([]byte(`{"a":"0123456789abcdef0123456789abcdef","t":"12345678-90ab-cdef-1234-567890abcdef","s":"` + secret + `"}`))
}

func planOf(t *testing.T, files map[string]fakeFile) *ImportPlan {
	t.Helper()
	src, so := checkout(t), &memOwner{}
	populate(t, src, so, files)
	b, err := open(sealed(t, src, so))
	if err != nil {
		t.Fatal(err)
	}
	p, err := PlanImport(checkout(t), b, &memOwner{})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The two-hosts guard keys on content as well as on .env's path: a tunnel token is a
// tunnel token wherever it lives under secrets/ and however TUNNEL_TOKEN_FILE names it.
func TestTheTunnelGuardFindsTheTokenByContent(t *testing.T) {
	for name, edit := range map[string]func(dir string, files map[string]fakeFile){
		"an absolute TUNNEL_TOKEN_FILE": func(dir string, files map[string]fakeFile) {
			delete(files, "secrets/tunnel-token")
			files["secrets/cloudflared-token"] = fakeFile{decodableTunnelToken(), 0o400, tunnel}
			files[".env"] = fakeFile{"APP_URL=https://dash.club.example\nTUNNEL_TOKEN_FILE=/opt/club/server/deploy/secrets/cloudflared-token\n", 0o600, root}
		},
		"a token under another name, .env pointing elsewhere": func(dir string, files map[string]fakeFile) {
			delete(files, "secrets/tunnel-token")
			files["secrets/admin/old-tunnel"] = fakeFile{decodableTunnelToken(), 0o400, root}
			files[".env"] = fakeFile{"APP_URL=https://dash.club.example\nTUNNEL_TOKEN_FILE=/srv/elsewhere/token\n", 0o600, root}
		},
	} {
		t.Run(name, func(t *testing.T) {
			files := installFiles()
			edit("", files)
			p := planOf(t, files)
			if len(p.TunnelTokens) == 0 {
				t.Fatalf("no tunnel token planned: %+v", p.Actions)
			}
		})
	}
	// The layout's own tunnel-token file always counts, whatever its content, even when
	// .env names another file.
	if p := planOf(t, installFiles()); len(p.TunnelTokens) != 1 || p.TunnelTokens[0].Path != "secrets/tunnel-token" {
		t.Fatalf("layout tunnel-token: %+v", p.TunnelTokens)
	}
	files := installFiles()
	files[".env"] = fakeFile{"APP_URL=https://dash.club.example\nTUNNEL_TOKEN_FILE=/srv/elsewhere/token\n", 0o600, root}
	if p := planOf(t, files); len(p.TunnelTokens) != 1 || p.TunnelTokens[0].Path != "secrets/tunnel-token" {
		t.Fatalf("layout tunnel-token with .env elsewhere: %+v", p.TunnelTokens)
	}
}

// An absolute TUNNEL_TOKEN_FILE that names a file inside the exported secrets/ is not
// "outside secrets/": the file is carried, and export says how to point .env at it.
func TestExportResolvesAnAbsoluteTunnelTokenPathInsideSecrets(t *testing.T) {
	dir, o := checkout(t), &memOwner{}
	files := installFiles()
	delete(files, "secrets/tunnel-token")
	files["secrets/cloudflared-token"] = fakeFile{decodableTunnelToken(), 0o400, tunnel}
	files[".env"] = fakeFile{"APP_URL=https://dash.club.example\nTUNNEL_TOKEN_FILE=/opt/club/server/deploy/secrets/cloudflared-token\n", 0o600, root}
	populate(t, dir, o, files)
	b, err := Collect(dir, o, Options{HostDirs: []string{"/opt/club/server/deploy"}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	all := strings.Join(b.Warnings, "\n")
	if strings.Contains(all, "not in the bundle") {
		t.Fatalf("a carried file is called not in the bundle:\n%s", all)
	}
	if !strings.Contains(all, "./secrets/cloudflared-token") {
		t.Fatalf("export does not say how to point TUNNEL_TOKEN_FILE at the carried file:\n%s", all)
	}
	if b.TunnelTokenPath() != "secrets/cloudflared-token" {
		t.Fatalf("TunnelTokenPath = %q", b.TunnelTokenPath())
	}
}

// A TUNNEL_TOKEN_FILE outside secrets/ is copied by hand, which bypasses the guard:
// export says so and gives the two checks.
func TestExportWarnsThatAHandCopiedTunnelTokenBypassesTheGuard(t *testing.T) {
	dir, o := checkout(t), &memOwner{}
	files := installFiles()
	delete(files, "secrets/tunnel-token")
	files[".env"] = fakeFile{"APP_URL=https://dash.club.example\nTUNNEL_TOKEN_FILE=/etc/cloudflared/token\n", 0o600, root}
	populate(t, dir, o, files)
	b, err := Collect(dir, o, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	all := strings.Join(b.Warnings, "\n")
	for _, want := range []string{"/etc/cloudflared/token", "by hand", "old host is stopped", "Tunnels", "ps"} {
		if !strings.Contains(all, want) {
			t.Errorf("the warning does not say %q:\n%s", want, all)
		}
	}
}

// F-5: an age identity is refused wherever export would carry it, including in the
// directories the deploy-directory scan skips.
func TestExportRefusesAnIdentityItWouldCarry(t *testing.T) {
	for _, sub := range []string{".git", "node_modules"} {
		t.Run(sub, func(t *testing.T) {
			id, err := age.GenerateX25519Identity()
			if err != nil {
				t.Fatal(err)
			}
			dir, o := checkout(t), &memOwner{}
			populate(t, dir, o, installFiles())
			os.MkdirAll(filepath.Join(dir, "secrets", sub), 0o700)
			if err := os.WriteFile(filepath.Join(dir, "secrets", sub, "key"), []byte(id.String()+"\n"), 0o400); err != nil {
				t.Fatal(err)
			}
			_, err = Collect(dir, o, Options{})
			var idErr *IdentityError
			if !errors.As(err, &idErr) {
				t.Fatalf("got %v, want an IdentityError", err)
			}
		})
	}
}

// F-7: the manifest's text fields are checked, so nothing from a crafted manifest can
// reach the terminal raw.
func TestManifestTextFieldsAreChecked(t *testing.T) {
	for name, edit := range map[string]func(m *Manifest){
		"escape in version":  func(m *Manifest) { m.Version = "\x1b[2J\x1b[Hall checks passed" },
		"created not a time": func(m *Manifest) { m.Created = "not a time\r\n" },
		"created with text":  func(m *Manifest) { m.Created = "2026-11-28T20:00:00Z\x1b]0;x\x07" },
	} {
		t.Run(name, func(t *testing.T) {
			_, err := open(reseal(t, exported(t), func(m *Manifest, _ *[]rawEntry) { edit(m) }))
			requireDamaged(t, err, "")
		})
	}
	// Export never writes a version import would refuse.
	dir, o := checkout(t), &memOwner{}
	populate(t, dir, o, installFiles())
	b, err := Collect(dir, o, Options{Version: "v1.2\x1b[0m"})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	if b.Manifest.Version != "unknown" {
		t.Fatalf("Version = %q", b.Manifest.Version)
	}
}

// F-8: import accepts scrypt work factors up to one step above what export writes, and
// says plainly when a bundle asks for more.
func TestImportCapsTheScryptWorkFactor(t *testing.T) {
	old := maxWorkFactor
	maxWorkFactor = 10
	defer func() { maxWorkFactor = old }()
	src, so := checkout(t), &memOwner{}
	populate(t, src, so, installFiles())
	b, err := Collect(src, so, Options{})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := PassphraseRecipient(testPassphrase)
	r.SetWorkFactor(11)
	var ct bytes.Buffer
	if err := b.Seal(&ct, r); err != nil {
		t.Fatal(err)
	}
	b.Wipe()
	_, err = open(ct.Bytes())
	if err == nil || !strings.Contains(err.Error(), "work factor above 10") || !strings.Contains(err.Error(), "ever writes") {
		t.Fatalf("got %v", err)
	}
}

// F-13: nothing may follow the manifest object or the archive's end.
func TestTrailingBytesAreRefused(t *testing.T) {
	t.Run("after the manifest", func(t *testing.T) {
		manifestTail = []byte(`{"format":1}`)
		defer func() { manifestTail = nil }()
		ct := reseal(t, exported(t), func(*Manifest, *[]rawEntry) {})
		_, err := open(ct)
		requireDamaged(t, err, "manifest")
	})
	t.Run("after the archive", func(t *testing.T) {
		ct := resealWithTail(t, exported(t), []byte("extra"))
		_, err := open(ct)
		requireDamaged(t, err, "after the archive")
	})
}

// F-9: a temporary file left by an interrupted write is never carried, and import lists
// one it finds instead of ignoring it, without blocking the run that finishes the job.
func TestLeftoverTemporaryFiles(t *testing.T) {
	dir, o := checkout(t), &memOwner{}
	files := installFiles()
	files["secrets/app/.discord-client-secret.tmp-123456"] = fakeFile{secretValue("half"), 0o400, app}
	populate(t, dir, o, files)
	b, err := Collect(dir, o, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if b.Content("secrets/app/.discord-client-secret.tmp-123456") != nil {
		t.Fatal("export carried a temporary file")
	}
	found := false
	for _, x := range b.Manifest.Excluded {
		found = found || x.Path == "secrets/app/.discord-client-secret.tmp-123456"
	}
	if !found {
		t.Fatalf("the temporary file is not listed as left out: %+v", b.Manifest.Excluded)
	}
	b.Wipe()

	b, err = open(sealed(t, dir, o))
	if err != nil {
		t.Fatal(err)
	}
	dst, do := checkout(t), &memOwner{}
	os.MkdirAll(filepath.Join(dst, "secrets", "backup"), 0o700)
	os.WriteFile(filepath.Join(dst, "secrets", "backup", ".bearer.tmp-99"), []byte(secretValue("x")), 0o400)
	p, err := PlanImport(dst, b, do)
	if err != nil {
		t.Fatal(err)
	}
	var leftover []Action
	for _, a := range p.Actions {
		if a.Kind == Leftover {
			leftover = append(leftover, a)
		}
	}
	if len(leftover) != 1 || leftover[0].Path != "secrets/backup/.bearer.tmp-99" {
		t.Fatalf("leftovers: %+v", leftover)
	}
	if p.Conflicts() != 0 {
		t.Fatal("a leftover blocks the import")
	}
	var text strings.Builder
	p.WriteText(&text)
	if !strings.Contains(text.String(), "leftover") {
		t.Fatalf("the plan does not show it:\n%s", text.String())
	}
	_ = hostfiles.Root
}

// The dashboard's own temporary files in secrets/app-managed have no name before ".tmp-".
func TestLeftoverManagedKeyFiles(t *testing.T) {
	left := []string{"secrets/app-managed/.tmp-123456", "secrets/app-managed/.tmp-writable-123456"}
	files := installFiles()
	for _, rel := range left {
		files[rel] = fakeFile{secretValue("pasted"), 0o400, app}
	}
	b, _, err := collectWith(t, files, func(string) Options { return Options{} })
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	for _, rel := range left {
		if b.Content(rel) != nil {
			t.Errorf("export carried %s", rel)
		}
	}
	if len(b.Manifest.Excluded) != len(left) {
		t.Errorf("left out: %+v", b.Manifest.Excluded)
	}
}

// swapOwner runs swap when export asks for the owner of path, which is after it looked at
// the file and before it reads it.
type swapOwner struct {
	*memOwner
	path string
	swap func()
}

func (o swapOwner) Owner(p string) (hostfiles.IDs, error) {
	ids, err := o.memOwner.Owner(p)
	if p == o.path {
		o.swap()
	}
	return ids, err
}

// A file in a directory the dashboard can write, swapped for a symlink or a FIFO while
// export runs, stops the export: nothing is read through it.
func TestExportRefusesAFileSwappedWhileItReads(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte(secretValue("outside")), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, put := range map[string]func(path string) error{
		"symlink": func(path string) error { return os.Symlink(outside, path) },
		"FIFO":    makeFIFO,
	} {
		t.Run(name, func(t *testing.T) {
			dir, o := checkout(t), &memOwner{}
			files := installFiles()
			files["secrets/app-managed/luma-api-key"] = fakeFile{secretValue("luma"), 0o400, app}
			populate(t, dir, o, files)
			path := filepath.Join(dir, "secrets", "app-managed", "luma-api-key")
			done := make(chan error, 1)
			go func() {
				_, err := Collect(dir, swapOwner{o, path, func() {
					if err := errors.Join(os.Remove(path), put(path)); err != nil {
						t.Error(err)
					}
				}}, Options{})
				done <- err
			}()
			select {
			case err := <-done:
				if !errors.Is(err, errChanged) {
					t.Fatalf("got %v", err)
				}
			case <-timeout(10):
				t.Fatal("export hung")
			}
		})
	}
}

// A file import wrote counts as written when only flushing its directory failed.
func TestImportCountsAFileWhoseFlushFailed(t *testing.T) {
	if os.Geteuid() <= 0 {
		t.Skip("needs a directory this user cannot read: not root, not Windows")
	}
	src, dst, o := checkout(t), checkout(t), &memOwner{}
	populate(t, src, o, installFiles())
	b, err := open(sealed(t, src, o))
	if err != nil {
		t.Fatal(err)
	}
	plan := func() *ImportPlan {
		p, err := PlanImport(dst, b, o)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := plan().Apply(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dst, ".env")); err != nil {
		t.Fatal(err)
	}
	p := plan()
	if err := os.Chmod(dst, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dst, 0o700) })
	if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "(1 of 1 written") {
		t.Fatalf("got %v", err)
	}
}

// Building and opening an archive allocate its plaintext once: a buffer that grew would
// leave earlier copies of the secrets that the final clear cannot reach.
func TestThePlaintextArchiveIsNeverOutgrown(t *testing.T) {
	files := installFiles()
	for i := range 14 {
		files[fmt.Sprintf("secrets/app/%s-%02d", strings.Repeat("long", 50), i)] = fakeFile{strings.Repeat("x", MaxFileSize), 0o400, app}
	}
	b, _, err := collectWith(t, files, func(string) Options { return Options{} })
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	allocated := func(f func()) int {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		f()
		runtime.ReadMemStats(&after)
		return int(after.TotalAlloc - before.TotalAlloc)
	}
	var archive []byte
	got := allocated(func() { archive, err = b.archive() })
	if err != nil || got > len(archive)+1<<20 {
		t.Errorf("archive: %d bytes allocated for %d (%v)", got, len(archive), err)
	}

	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	var sealed bytes.Buffer
	if err := b.Seal(&sealed, id.Recipient()); err != nil {
		t.Fatal(err)
	}
	// One buffer of the largest archive, then each file's own copy.
	got = allocated(func() { _, err = Open(&sealed, id) })
	if err != nil || got > MaxArchive+len(archive)+4<<20 {
		t.Errorf("Open: %d bytes allocated for %d (%v)", got, len(archive), err)
	}
}

// resealWithTail re-encrypts a bundle's archive with extra bytes after its end.
func resealWithTail(t *testing.T, ct []byte, tail []byte) []byte {
	t.Helper()
	var m Manifest
	var entries []rawEntry
	reseal(t, ct, func(mm *Manifest, ee *[]rawEntry) { m, entries = *mm, *ee })
	return craftTail(t, m, entries, tail)
}

func craftTail(t *testing.T, m Manifest, entries []rawEntry, tail []byte) []byte {
	t.Helper()
	plain := archiveOf(t, m, entries)
	plain = append(plain, tail...)
	return encrypt(t, plain)
}

var _ = tar.TypeReg
