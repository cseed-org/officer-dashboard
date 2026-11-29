package bundle

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"officerdashboard/internal/setup/hostfiles"
)

func exported(t *testing.T) []byte {
	t.Helper()
	src, so := checkout(t), &memOwner{}
	populate(t, src, so, installFiles())
	return sealed(t, src, so)
}

func open(ct []byte) (*Bundle, error) {
	id, err := PassphraseIdentity(testPassphrase)
	if err != nil {
		return nil, err
	}
	return Open(bytes.NewReader(ct), id)
}

func requireDamaged(t *testing.T, err error, fragment string) {
	t.Helper()
	var d *DamagedError
	if !errors.As(err, &d) {
		t.Fatalf("want a damaged-bundle error, got %v", err)
	}
	if !strings.Contains(err.Error(), fragment) {
		t.Fatalf("error does not say %q: %v", fragment, err)
	}
	noSentinel(t, "the error", err.Error())
}

func TestWrongPassphraseOpensNothing(t *testing.T) {
	ct := exported(t)
	other, err := NewPassphrase(bytes.NewReader(bytes.Repeat([]byte{7}, 64)))
	if err != nil {
		t.Fatal(err)
	}
	id, err := PassphraseIdentity(other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(bytes.NewReader(ct), id); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("got %v, want ErrWrongKey", err)
	}
}

func TestTamperedCiphertextIsRefused(t *testing.T) {
	ct := exported(t)
	// Flip one byte in the encrypted payload, past the header.
	ct[len(ct)-40] ^= 0x01
	_, err := open(ct)
	requireDamaged(t, err, "encrypted content")
}

// reseal decrypts a real bundle, lets edit change the archive's manifest and files, and
// encrypts the result again with the same passphrase: a bundle whose encryption is valid.
type rawEntry struct {
	hdr  tar.Header
	data []byte
}

func reseal(t *testing.T, ct []byte, edit func(m *Manifest, entries *[]rawEntry)) []byte {
	t.Helper()
	id, _ := PassphraseIdentity(testPassphrase)
	dec, err := age.Decrypt(bytes.NewReader(ct), id)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(dec)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(plain))
	var m Manifest
	var entries []rawEntry
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		if hdr.Name == manifestName {
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			continue
		}
		entries = append(entries, rawEntry{*hdr, data})
	}
	edit(&m, &entries)
	return craft(t, m, entries)
}

func craft(t *testing.T, m Manifest, entries []rawEntry) []byte {
	t.Helper()
	return encrypt(t, archiveOf(t, m, entries))
}

// manifestTail is appended to the manifest's JSON by archiveOf (for trailing-byte tests).
var manifestTail []byte

func archiveOf(t *testing.T, m Manifest, entries []rawEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	raw, _ := json.Marshal(m)
	raw = append(raw, manifestTail...)
	tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: manifestName, Mode: 0o600, Size: int64(len(raw))})
	tw.Write(raw)
	for _, e := range entries {
		h := e.hdr
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(e.data))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		tw.Write(e.data)
	}
	tw.Close()
	return buf.Bytes()
}

func encrypt(t *testing.T, plain []byte) []byte {
	t.Helper()
	r, _ := PassphraseRecipient(testPassphrase)
	r.SetWorkFactor(10)
	var out bytes.Buffer
	w, err := age.Encrypt(&out, r)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(plain)
	w.Close()
	return out.Bytes()
}

func sum(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

func TestTamperedFileInAValidBundleIsRefused(t *testing.T) {
	ct := reseal(t, exported(t), func(m *Manifest, entries *[]rawEntry) {
		for i := range *entries {
			if (*entries)[i].hdr.Name == "files/secrets/tunnel-token" {
				(*entries)[i].data = []byte(secretValue("someone-elses-tunnel"))
			}
		}
	})
	_, err := open(ct)
	requireDamaged(t, err, "secrets/tunnel-token does not match")
}

func TestTamperedManifestInAValidBundleIsRefused(t *testing.T) {
	for name, edit := range map[string]func(m *Manifest, entries *[]rawEntry){
		"a checksum changed": func(m *Manifest, _ *[]rawEntry) {
			for i := range m.Entries {
				if m.Entries[i].Path == "secrets/backup/bearer" {
					m.Entries[i].SHA256 = sum([]byte("another"))
				}
			}
		},
		"a file dropped from the manifest": func(m *Manifest, _ *[]rawEntry) {
			var kept []Entry
			for _, e := range m.Entries {
				if e.Path != "secrets/app/discord-client-secret" {
					kept = append(kept, e)
				}
			}
			m.Entries = kept
		},
		"a file listed twice": func(m *Manifest, _ *[]rawEntry) {
			for _, e := range m.Entries {
				if e.Path == "secrets/backup/bearer" {
					m.Entries = append(m.Entries, e)
					break
				}
			}
		},
		"a file whose directory is not listed": func(m *Manifest, _ *[]rawEntry) {
			var kept []Entry
			for _, e := range m.Entries {
				if e.Path != "secrets/app" {
					kept = append(kept, e)
				}
			}
			m.Entries = kept
		},
		"a listed file missing from the archive": func(_ *Manifest, entries *[]rawEntry) {
			*entries = (*entries)[1:]
		},
		"a set-ID mode": func(m *Manifest, _ *[]rawEntry) { m.Entries[len(m.Entries)-1].Mode = "4755" },
		"a world-writable mode": func(m *Manifest, _ *[]rawEntry) {
			m.Entries[len(m.Entries)-1].Mode = "0666"
		},
		"a host name that is not APP_URL's": func(m *Manifest, _ *[]rawEntry) { m.Hostname = "evil.example" },
		"a newer format":                    func(m *Manifest, _ *[]rawEntry) { m.Format = 2 },
		"a directory outside secrets/": func(m *Manifest, _ *[]rawEntry) {
			m.Entries = append(m.Entries, Entry{Path: ".env", Type: "dir", Mode: "0700"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := open(reseal(t, exported(t), edit))
			requireDamaged(t, err, "")
		})
	}
}

// hostile adds one extra archive entry (and a matching manifest line when listed) to an
// otherwise valid bundle.
func hostile(t *testing.T, hdr tar.Header, data []byte, listed bool) []byte {
	t.Helper()
	return reseal(t, exported(t), func(m *Manifest, entries *[]rawEntry) {
		if listed {
			rel := strings.TrimPrefix(hdr.Name, filesPrefix)
			m.Entries = append(m.Entries, Entry{Path: rel, Type: "file", Mode: "0400", Size: int64(len(data)), SHA256: sum(data), Role: "x"})
		}
		*entries = append(*entries, rawEntry{hdr, data})
	})
}

func TestHostileEntriesAreRefused(t *testing.T) {
	data := []byte("x")
	reg := func(name string) tar.Header { return tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o600} }
	for name, c := range map[string]struct {
		hdr    tar.Header
		data   []byte
		listed bool
		says   string
	}{
		"path traversal":         {reg("files/secrets/../../../etc/cron.d/x"), data, true, "leaves its directory"},
		"traversal in the name":  {reg("../files/secrets/x"), data, false, "not under files/"},
		"absolute path":          {reg("files//etc/passwd"), data, true, "absolute"},
		"outside the layout":     {reg("files/compose.cloudflare.yml"), data, true, "outside the deploy directory's host files"},
		"the database":           {reg("files/data/dashboard.db"), data, true, "outside the deploy directory's host files"},
		"a symlink":              {tar.Header{Typeflag: tar.TypeSymlink, Name: "files/secrets/app/link", Linkname: "/etc/shadow"}, nil, false, "symlink"},
		"a hard link":            {tar.Header{Typeflag: tar.TypeLink, Name: "files/secrets/app/link", Linkname: "files/secrets/tunnel-token"}, nil, false, "hard link"},
		"a directory entry":      {tar.Header{Typeflag: tar.TypeDir, Name: "files/secrets/app/sub/"}, nil, false, "directory"},
		"an unlisted file":       {reg("files/secrets/app/extra"), data, false, "not in the manifest"},
		"an oversized entry":     {reg("files/secrets/app/big"), bytes.Repeat([]byte("a"), MaxFileSize+1), false, "more than"},
		"a duplicate entry":      {reg("files/secrets/tunnel-token"), []byte(secretValue("tunnel-token")), false, "twice"},
		"an age identity inside": {reg("files/secrets/app/key"), []byte("AGE-SECRET-KEY-1" + strings.Repeat("Q", 58)), true, "age identity"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := open(hostile(t, c.hdr, c.data, c.listed))
			requireDamaged(t, err, c.says)
		})
	}
}

// Importing into an install that already holds exactly the bundle changes nothing: no
// byte, mode, owner or modification time.
func TestImportOverAnIdenticalInstallIsANoOp(t *testing.T) {
	dir, o := checkout(t), &memOwner{}
	populate(t, dir, o, installFiles())
	ct := sealed(t, dir, o)
	before := tree(t, dir, o)
	time.Sleep(20 * time.Millisecond)
	b, err := open(ct)
	if err != nil {
		t.Fatal(err)
	}
	p, err := PlanImport(dir, b, o)
	if err != nil {
		t.Fatal(err)
	}
	if p.Changes() != 0 || p.Conflicts() != 0 || len(p.TunnelTokens) != 0 {
		t.Fatalf("plan over an identical install: %+v", p.Actions)
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	after := tree(t, dir, o)
	if len(after) != len(before) {
		t.Fatalf("%d paths before, %d after", len(before), len(after))
	}
	for rel, s := range before {
		if after[rel] != s {
			t.Errorf("%s changed: %+v -> %+v", rel, s, after[rel])
		}
	}
}

// Importing into another install reports every difference and replaces nothing, and
// writes none of the files that are missing there either.
func TestImportOverADifferentInstallWritesNothing(t *testing.T) {
	src, so := checkout(t), &memOwner{}
	populate(t, src, so, installFiles())
	b, err := open(sealed(t, src, so))
	if err != nil {
		t.Fatal(err)
	}
	dst, do := checkout(t), &memOwner{}
	other := installFiles()
	other[".env"] = fakeFile{"APP_URL=https://other.club.example\nTUNNEL_TOKEN_FILE=./secrets/tunnel-token\n", 0o600, root}
	other["secrets/tunnel-token"] = fakeFile{secretValue("other-tunnel"), 0o400, tunnel}
	delete(other, "secrets/backup/bearer")
	populate(t, dst, do, other)
	before := tree(t, dst, do)
	p, err := PlanImport(dst, b, do)
	if err != nil {
		t.Fatal(err)
	}
	if p.OtherInstall != "other.club.example" {
		t.Fatalf("OtherInstall = %q", p.OtherInstall)
	}
	conflicts := map[string]string{}
	for _, a := range p.Actions {
		if a.Kind == hostfiles.Conflict {
			conflicts[a.Path] = a.Detail
		}
	}
	if !strings.Contains(conflicts[".env"], "APP_URL") || conflicts["secrets/tunnel-token"] == "" {
		t.Fatalf("conflicts: %v", conflicts)
	}
	if err := p.Apply(); !errors.Is(err, ErrConflicts) {
		t.Fatalf("Apply with conflicts: %v", err)
	}
	after := tree(t, dst, do)
	if len(after) != len(before) {
		t.Fatal("import wrote a file into another install")
	}
	for rel, s := range before {
		if after[rel] != s {
			t.Errorf("%s changed", rel)
		}
	}
	var text strings.Builder
	p.WriteText(&text)
	noSentinel(t, "the plan", text.String())
	if strings.Contains(text.String(), "other.club.example") {
		t.Fatalf("the plan shows an env value:\n%s", text.String())
	}
}

func TestImportNeverWritesThroughASymlink(t *testing.T) {
	src, so := checkout(t), &memOwner{}
	populate(t, src, so, installFiles())
	b, err := open(sealed(t, src, so))
	if err != nil {
		t.Fatal(err)
	}
	dst, outside := checkout(t), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dst, "secrets")); err != nil {
		t.Fatal(err)
	}
	p, err := PlanImport(dst, b, &memOwner{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Conflicts() == 0 {
		t.Fatalf("a symlinked secrets/ is not a conflict: %+v", p.Actions)
	}
	if err := p.Apply(); !errors.Is(err, ErrConflicts) {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatal("import wrote through the symlink")
	}
}

func TestExportStopsOnAnAgeIdentity(t *testing.T) {
	for name, place := range map[string]func(dir string) error{
		"under secrets/": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "secrets/admin/backup-key"), []byte("# created: 2026-11-28\nAGE-SECRET-KEY-1"+strings.Repeat("Q", 58)+"\n"), 0o400)
		},
		"beside the compose file": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "recovery.txt"), []byte("AGE-SECRET-KEY-1"+strings.Repeat("P", 58)), 0o600)
		},
		"by the .agekey name": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "dashboard.agekey"), []byte("encrypted"), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, o := checkout(t), &memOwner{}
			populate(t, dir, o, installFiles())
			if err := place(dir); err != nil {
				t.Fatal(err)
			}
			_, err := Collect(dir, o, Options{})
			var idErr *IdentityError
			if !errors.As(err, &idErr) || !strings.Contains(err.Error(), "offline") {
				t.Fatalf("got %v", err)
			}
			noSentinel(t, "the error", err.Error())
		})
	}
}

func TestExportFlagsUnknownFilesAndLeavesOutTheSetupToken(t *testing.T) {
	dir, o := checkout(t), &memOwner{}
	files := installFiles()
	files[".env"] = fakeFile{files[".env"].data + "CLOUDFLARE_SETUP_TOKEN_FILE=./secrets/admin/cf-setup\n", 0o600, root}
	files["secrets/admin/cf-setup"] = fakeFile{secretValue("cf-setup"), 0o400, root}
	files["secrets/cloudflare-setup-token"] = fakeFile{secretValue("cf-setup-2"), 0o400, root}
	populate(t, dir, o, files)
	b, err := Collect(dir, o, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	roles := map[string]Entry{}
	for _, e := range b.Manifest.Entries {
		roles[e.Path] = e
	}
	if e := roles["secrets/app/mystery"]; !e.Unknown {
		t.Errorf("an unknown file is not flagged: %+v", e)
	}
	for rel, want := range map[string]string{
		"secrets/app/google-oauth-client-secret":                                       "Google client secret",
		"secrets/tunnel-token":                                                         "tunnel-token",
		"secrets/admin/services-access-client-secret":                                  "admin secret",
		"secrets/admin/services-access-client-secret.20261127T120000.000000000Z":       "set-aside value",
		"secrets/admin/services-access-client-secret.20261127T120000.000000000Z.about": "note on a set-aside value",
		"secrets/app": "secret directory",
	} {
		if e := roles[rel]; e.Role != want || e.Unknown {
			t.Errorf("%s: role %q unknown %v, want %q", rel, e.Role, e.Unknown, want)
		}
	}
	for _, rel := range []string{"secrets/admin/cf-setup", "secrets/cloudflare-setup-token"} {
		if _, in := roles[rel]; in {
			t.Errorf("%s (a Cloudflare setup token) is in the bundle", rel)
		}
	}
	if len(b.Manifest.Excluded) != 2 {
		t.Errorf("excluded: %+v", b.Manifest.Excluded)
	}
	var text strings.Builder
	b.WriteText(&text)
	noSentinel(t, "the listing", text.String())
	if !strings.Contains(text.String(), "NOT IN SETUP'S LAYOUT") {
		t.Fatalf("the listing does not flag the unknown file:\n%s", text.String())
	}
}

func TestExportStopsWhenItCannotCarryTheGoogleSecret(t *testing.T) {
	dir, o := checkout(t), &memOwner{}
	files := installFiles()
	delete(files, "secrets/app/google-oauth-client-secret")
	populate(t, dir, o, files)
	_, err := Collect(dir, o, Options{})
	if err == nil || !strings.Contains(err.Error(), "seals the stored Google tokens") {
		t.Fatalf("got %v", err)
	}
	files["dashboard.env"] = fakeFile{strings.ReplaceAll(files["dashboard.env"].data, "/run/secrets/app/google-oauth-client-secret", "/etc/google-secret"), 0o600, root}
	dir = checkout(t)
	populate(t, dir, o, files)
	if _, err := Collect(dir, o, Options{}); err == nil {
		t.Fatal("a Google secret outside secrets/ was not refused")
	}
}

func TestExportRefusesSymlinksInTheLayout(t *testing.T) {
	dir, o := checkout(t), &memOwner{}
	populate(t, dir, o, installFiles())
	if err := os.Symlink("/etc/hostname", filepath.Join(dir, "secrets/app/link")); err != nil {
		t.Fatal(err)
	}
	if _, err := Collect(dir, o, Options{}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("got %v", err)
	}
}

func TestExportRefusesAnOversizedFile(t *testing.T) {
	dir, o := checkout(t), &memOwner{}
	files := installFiles()
	files["secrets/app/huge"] = fakeFile{strings.Repeat("a", MaxFileSize+1), 0o400, app}
	populate(t, dir, o, files)
	if _, err := Collect(dir, o, Options{}); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("got %v", err)
	}
}

func TestPassphraseIsGeneratedWithEnoughEntropy(t *testing.T) {
	p, err := NewPassphrase(strings.NewReader(strings.Repeat("\x00\x01\x02\x1f", 8)))
	if err != nil {
		t.Fatal(err)
	}
	if len(strings.ReplaceAll(p, "-", ""))*5 < 128 {
		t.Fatalf("%q carries fewer than 128 bits", p)
	}
	// Case, spaces and look-alike letters do not matter when typing it back.
	typed := strings.ToLower(strings.ReplaceAll(p, "-", " "))
	if got, err := NormalizePassphrase(typed); err != nil || got != p {
		t.Fatalf("%q read as %q, %v", typed, got, err)
	}
	if _, err := NormalizePassphrase("correct horse battery staple"); err == nil {
		t.Fatal("a chosen passphrase was accepted")
	}
}
