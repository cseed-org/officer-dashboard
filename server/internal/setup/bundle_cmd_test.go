package setup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"filippo.io/age"

	"officerdashboard/internal/setup/hostfiles"
)

func init() { scryptWorkFactor = 10 } // fast bundles in tests

// sentinel builds a secret-looking test value at run time (gitleaks scans tests).
func sentinel(name string) string {
	s := sha256.Sum256([]byte(name))
	return "SENTINEL-" + name + "-" + hex.EncodeToString(s[:10])
}

// tunnelTokenValue is a decodable tunnel token (base64 JSON {"a","t","s"}) whose secret
// part is a sentinel.
func tunnelTokenValue() string {
	return "eyJhIjoiYWNjb3VudCIsInQiOiIxMjM0NTY3OC05MGFiLWNkZWYtMTIzNC01Njc4OTBhYmNkZWYiLCJzIjoi" + sentinel("tunnel")
}

type exportFile struct {
	data string
	mode os.FileMode
	ids  hostfiles.IDs
}

// installedDeployDir is a deploy directory with a complete install in it, owners recorded
// in o.
func installedDeployDir(t *testing.T, o *memOwner) string {
	t.Helper()
	dir := deployDir(t)
	copyCompose(t, dir)
	for _, d := range append(hostfiles.Dirs, hostfiles.AdminDir) {
		if err := os.MkdirAll(filepath.Join(dir, d.Path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]exportFile{
		".env":                                        {"APP_URL=https://dash.club.example\nTUNNEL_TOKEN_FILE=./secrets/tunnel-token\n", 0o600, hostfiles.Root},
		"dashboard.env":                               {"APP_URL=https://dash.club.example\nDISCORD_CLIENT_SECRET_FILE=/run/secrets/app/discord-client-secret\nGOOGLE_OAUTH_CLIENT_SECRET_FILE=/run/secrets/app/google-oauth-client-secret\nTOKEN_SEALING_KEY_FILE=/run/secrets/app/token-sealing-key\n", 0o600, hostfiles.Root},
		"backup.env":                                  {"BACKUP_SINK_URL=https://backups.club.example\nBACKUP_BEARER_SECRET_FILE=/run/secrets/backup/bearer\n", 0o600, hostfiles.Root},
		"prod-image.env":                              {"DASHBOARD_IMAGE=registry.example.org/club/dashboard@sha256:" + strings.Repeat("c", 64) + "\n", 0o600, hostfiles.Root},
		"secrets/tunnel-token":                        {tunnelTokenValue(), 0o400, hostfiles.TunnelIDs},
		"secrets/app/discord-client-secret":           {sentinel("discord"), 0o400, hostfiles.AppIDs},
		"secrets/app/google-oauth-client-secret":      {sentinel("google"), 0o400, hostfiles.AppIDs},
		"secrets/app/token-sealing-key":               {sentinel("sealing-key"), 0o400, hostfiles.AppIDs},
		"secrets/backup/bearer":                       {sentinel("bearer"), 0o400, hostfiles.AppIDs},
		"secrets/admin/services-access-client-secret": {sentinel("services"), 0o400, hostfiles.Root},
	}
	for rel, f := range files {
		path := filepath.Join(dir, rel)
		if err := os.WriteFile(path, []byte(f.data), 0o600); err != nil {
			t.Fatal(err)
		}
		os.Chmod(path, f.mode)
		o.Chown(path, f.ids)
	}
	for _, d := range append(hostfiles.Dirs, hostfiles.AdminDir) {
		path := filepath.Join(dir, d.Path)
		os.Chmod(path, d.Mode)
		o.Chown(path, d.Owner)
	}
	t.Cleanup(func() { chmodTree(dir) })
	return dir
}

func copyCompose(t *testing.T, dir string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", "compose.cloudflare.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.cloudflare.yml"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func chmodTree(dir string) {
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(p, 0o755)
		}
		return nil
	})
}

// freshCheckout is a deploy directory as git leaves it.
func freshCheckout(t *testing.T) string {
	t.Helper()
	dir := deployDir(t)
	copyCompose(t, dir)
	t.Cleanup(func() { chmodTree(dir) })
	return dir
}

type bundleRun struct {
	stdin        string
	terminal     bool
	password     string
	randomByte   byte
	owner        *memOwner
	stdout       *bytes.Buffer // nil: a fresh buffer
	code         int
	out, err     string
	passwordAsks int
}

var passphraseShape = regexp.MustCompile(`[0-9A-Z]{4}(-[0-9A-Z]{4}){6}`)

func (r *bundleRun) run(t *testing.T, args ...string) *bundleRun {
	t.Helper()
	if r.stdout == nil {
		r.stdout = &bytes.Buffer{}
	}
	if r.owner == nil {
		r.owner = &memOwner{}
	}
	var errb bytes.Buffer
	random := bytes.NewReader(bytes.Repeat([]byte{r.randomByte}, 4096))
	r.code = Run(context.Background(), args, Deps{
		Getenv:     func(string) string { return "" },
		Stdout:     r.stdout,
		Stderr:     &errb,
		ReadFile:   os.ReadFile,
		IsTerminal: func(int) bool { return r.terminal },
		ReadPassword: func(int) ([]byte, error) {
			r.passwordAsks++
			if !r.terminal {
				return nil, errors.New("no terminal")
			}
			return []byte(r.password), nil
		},
		Stdin:  strings.NewReader(r.stdin),
		Owner:  r.owner,
		Random: random,
	})
	r.out, r.err = r.stdout.String(), errb.String()
	if strings.Contains(r.out+r.err, "SENTINEL") {
		t.Fatalf("a secret value was printed:\n%s\n%s", r.out, r.err)
	}
	return r
}

// export runs `setup export` on src into a new file and returns its path and the
// passphrase it showed.
func export(t *testing.T, src string, o *memOwner) (string, string, *bundleRun) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "club.bundle")
	r := (&bundleRun{owner: o}).run(t, "export", "--deploy-dir", src, "--out", out, "--launcher-checked-stderr-tty")
	if r.code != 0 {
		t.Fatalf("export: exit %d\n%s\n%s", r.code, r.out, r.err)
	}
	pass := passphraseShape.FindAllString(r.err, -1)
	if len(pass) != 1 {
		t.Fatalf("export showed %d passphrases:\n%s", len(pass), r.err)
	}
	return out, pass[0], r
}

func TestExportThenImportMovesTheInstall(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	file, pass, ex := export(t, src, so)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("bundle file mode %04o, want 0600", info.Mode().Perm())
	}
	raw, _ := os.ReadFile(file)
	if strings.Contains(string(raw), "SENTINEL") || bytes.Contains(raw, []byte("dash.club.example")) {
		t.Fatal("the bundle file holds plaintext")
	}
	for _, want := range []string{"secrets/tunnel-token", "the token sealing key (secrets/app/token-sealing-key). It seals", "breaks every Google connection", "database", "scripts/setup import"} {
		if !strings.Contains(ex.err, want) {
			t.Errorf("export output does not mention %q:\n%s", want, ex.err)
		}
	}

	dst := freshCheckout(t)
	im := (&bundleRun{terminal: true, password: strings.ToLower(pass), stdin: "stopped dash.club.example\n"}).
		run(t, "import", "--deploy-dir", dst, file)
	if im.code != 0 {
		t.Fatalf("import: exit %d\n%s\n%s", im.code, im.out, im.err)
	}
	if strings.Contains(im.out+im.err, pass) {
		t.Fatal("import printed the passphrase")
	}
	if !strings.Contains(im.out, "The token sealing key (secrets/app/token-sealing-key) came across unchanged") || !strings.Contains(im.out, "breaks every Google connection") {
		t.Errorf("import does not warn against changing the token sealing key:\n%s", im.out)
	}
	for rel := range map[string]bool{".env": true, "secrets/tunnel-token": true, "secrets/app/google-oauth-client-secret": true, "secrets/admin/services-access-client-secret": true} {
		a, _ := os.ReadFile(filepath.Join(src, rel))
		b, _ := os.ReadFile(filepath.Join(dst, rel))
		if !bytes.Equal(a, b) {
			t.Errorf("%s differs after import", rel)
		}
		ai, _ := so.Owner(filepath.Join(src, rel))
		bi, _ := im.owner.Owner(filepath.Join(dst, rel))
		if ai != bi {
			t.Errorf("%s owner %v, want %v", rel, bi, ai)
		}
	}
	// The steps after import, in order: database, start, rotate, delete the bundle.
	steps := []string{"Restore the database", "up -d", "Refresh token", "Delete the bundle"}
	last := -1
	for _, s := range steps {
		i := strings.Index(im.out+im.err, s)
		if i < 0 || i < last {
			t.Fatalf("the next steps are not in order (%q):\n%s%s", s, im.out, im.err)
		}
		last = i
	}
	for _, never := range []string{"migrate up", "Starting"} {
		if strings.Contains(im.out, never) {
			t.Errorf("import output suggests it ran %q", never)
		}
	}
}

// An install without a token sealing key still seals the stored tokens with the Google
// client secret, so that is the file to keep.
func TestWithoutASealingKeyTheClientSecretIsTheOneToKeep(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	env := "APP_URL=https://dash.club.example\nGOOGLE_OAUTH_CLIENT_SECRET_FILE=/run/secrets/app/google-oauth-client-secret\n"
	if err := os.WriteFile(filepath.Join(src, "dashboard.env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(src, "secrets/app/token-sealing-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(src, "secrets/app/token-sealing-key")); err != nil {
		t.Fatal(err)
	}
	file, pass, ex := export(t, src, so)
	im := (&bundleRun{terminal: true, password: pass, stdin: "stopped dash.club.example\n"}).run(t, "import", "--deploy-dir", freshCheckout(t), file)
	for _, out := range []string{ex.err, im.out} {
		if !strings.Contains(out, "Google client secret (secrets/app/google-oauth-client-secret)") || !strings.Contains(out, "breaks every Google connection") {
			t.Errorf("no warning against changing the Google client secret:\n%s", out)
		}
	}
}

func TestExportNeverOverwritesAFile(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	out := filepath.Join(t.TempDir(), "existing")
	os.WriteFile(out, []byte("keep me"), 0o644)
	r := (&bundleRun{owner: so}).run(t, "export", "--deploy-dir", src, "--out", out, "--launcher-checked-stderr-tty")
	if r.code != 1 {
		t.Fatalf("exit %d", r.code)
	}
	if raw, _ := os.ReadFile(out); string(raw) != "keep me" {
		t.Fatal("export replaced an existing file")
	}
	if passphraseShape.MatchString(r.err) {
		t.Fatal("a passphrase was shown for a bundle that was not written")
	}
}

func TestExportShowsThePassphraseOnlyOnATerminal(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	out := filepath.Join(t.TempDir(), "b")
	r := (&bundleRun{owner: so}).run(t, "export", "--deploy-dir", src, "--out", out)
	if r.code != 1 || !strings.Contains(r.err, "terminal") {
		t.Fatalf("exit %d\n%s", r.code, r.err)
	}
	if _, err := os.Lstat(out); err == nil {
		t.Fatal("a bundle was written without a terminal to show its passphrase on")
	}
}

func TestExportToStandardOutput(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	r := (&bundleRun{owner: so}).run(t, "export", "--deploy-dir", src, "--out", "-", "--launcher-checked-stderr-tty")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.err)
	}
	if !bytes.HasPrefix(r.stdout.Bytes(), []byte("age-encryption.org/v1\n")) {
		t.Fatal("standard output is not the encrypted bundle")
	}
	sum := sha256.Sum256(r.stdout.Bytes())
	if !strings.Contains(r.err, hex.EncodeToString(sum[:])) {
		t.Fatal("export does not report the bundle's SHA-256")
	}
}

func TestExportOutputInsideTheDeployDirectoryIsRefused(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	r := (&bundleRun{owner: so}).run(t, "export", "--deploy-dir", src, "--out", filepath.Join(src, "b.age"), "--launcher-checked-stderr-tty")
	if r.code == 0 {
		t.Fatal("a bundle was written into the deploy directory")
	}
}

func TestExportToARecipientShowsNoPassphrase(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "b")
	r := (&bundleRun{owner: so}).run(t, "export", "--deploy-dir", src, "--out", out, "--to-recipient", id.Recipient().String())
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.err)
	}
	if passphraseShape.MatchString(r.err) || strings.Contains(strings.ToLower(r.err), "passphrase:") {
		t.Fatalf("a passphrase was shown for a recipient bundle:\n%s", r.err)
	}
	keyFile := filepath.Join(t.TempDir(), "offline.key")
	os.WriteFile(keyFile, []byte(id.String()+"\n"), 0o600)
	dst := freshCheckout(t)
	im := (&bundleRun{}).run(t, "import", "--deploy-dir", dst, "--identity", keyFile, "--old-host-stopped", "dash.club.example", out)
	if im.code != 0 {
		t.Fatalf("import: exit %d\n%s\n%s", im.code, im.out, im.err)
	}
	if strings.Contains(im.out+im.err, "AGE-SECRET-KEY") {
		t.Fatal("import printed the identity")
	}
}

func TestImportRefusesAWrongPassphraseAndWritesNothing(t *testing.T) {
	so := &memOwner{}
	file, _, _ := export(t, installedDeployDir(t, so), so)
	dst := freshCheckout(t)
	wrong := "ZZZZ-ZZZZ-ZZZZ-ZZZZ-ZZZZ-ZZZZ-ZZZZ"
	im := (&bundleRun{terminal: true, password: wrong, stdin: "stopped dash.club.example\n"}).run(t, "import", "--deploy-dir", dst, file)
	if im.code != 1 || !strings.Contains(im.err, "does not open") {
		t.Fatalf("exit %d\n%s", im.code, im.err)
	}
	requireUntouched(t, dst)
}

func requireUntouched(t *testing.T, dir string) {
	t.Helper()
	for _, rel := range []string{".env", "secrets", "prod-image.env"} {
		if _, err := os.Lstat(filepath.Join(dir, rel)); err == nil {
			t.Fatalf("%s was written", rel)
		}
	}
}

func TestImportDryRunWritesNothing(t *testing.T) {
	so := &memOwner{}
	file, pass, _ := export(t, installedDeployDir(t, so), so)
	dst := freshCheckout(t)
	im := (&bundleRun{terminal: true, password: pass}).run(t, "import", "--dry-run", "--deploy-dir", dst, file)
	if im.code != 0 {
		t.Fatalf("exit %d\n%s", im.code, im.err)
	}
	requireUntouched(t, dst)
	for _, want := range []string{"create", "secrets/tunnel-token", "Dry run", "old host"} {
		if !strings.Contains(im.out+im.err, want) {
			t.Errorf("dry run does not say %q:\n%s%s", want, im.out, im.err)
		}
	}
}

func TestImportAsksThatTheOldHostIsStopped(t *testing.T) {
	so := &memOwner{}
	file, pass, _ := export(t, installedDeployDir(t, so), so)
	for name, c := range map[string]struct {
		run  bundleRun
		args []string
		code int
	}{
		"typed":                  {bundleRun{terminal: true, password: pass, stdin: "stopped dash.club.example\n"}, nil, 0},
		"wrong text":             {bundleRun{terminal: true, password: pass, stdin: "yes\n"}, nil, 1},
		"the host name alone":    {bundleRun{terminal: true, password: pass, stdin: "dash.club.example\n"}, nil, 1},
		"nothing typed":          {bundleRun{terminal: true, password: pass, stdin: ""}, nil, 1},
		"the flag":               {bundleRun{terminal: true, password: pass}, []string{"--old-host-stopped", "dash.club.example"}, 0},
		"the flag, another host": {bundleRun{terminal: true, password: pass}, []string{"--old-host-stopped", "other.example"}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			dst := freshCheckout(t)
			r := c.run
			args := append([]string{"import", "--deploy-dir", dst}, c.args...)
			res := r.run(t, append(args, file)...)
			if res.code != c.code {
				t.Fatalf("exit %d, want %d\n%s\n%s", res.code, c.code, res.out, res.err)
			}
			for _, want := range []string{"Tunnels", "docker compose", "ps"} {
				if !strings.Contains(res.err, want) {
					t.Errorf("the guard does not say how to check (%q):\n%s", want, res.err)
				}
			}
			if c.code != 0 {
				requireUntouched(t, dst)
			}
		})
	}
}

// Without a terminal, only --old-host-stopped naming the bundle's host confirms. The
// bundle is encrypted to a key given as a file, so the passphrase needs no terminal.
func TestImportWithoutATerminalNeedsTheFlag(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	id, _ := age.GenerateX25519Identity()
	file := filepath.Join(t.TempDir(), "b")
	if r := (&bundleRun{owner: so}).run(t, "export", "--deploy-dir", src, "--out", file, "--to-recipient", id.Recipient().String()); r.code != 0 {
		t.Fatal(r.err)
	}
	keyFile := filepath.Join(t.TempDir(), "offline.key")
	os.WriteFile(keyFile, []byte(id.String()+"\n"), 0o600)
	dst := freshCheckout(t)
	r := (&bundleRun{stdin: "stopped dash.club.example\n"}).run(t, "import", "--deploy-dir", dst, "--identity", keyFile, file)
	if r.code != 1 || !strings.Contains(r.err, "--old-host-stopped") {
		t.Fatalf("exit %d\n%s", r.code, r.err)
	}
	requireUntouched(t, dst)
	if r := (&bundleRun{}).run(t, "import", "--deploy-dir", dst, "--identity", keyFile, "--old-host-stopped", "DASH.club.example", file); r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.err)
	}
}

// The identity file must not be inside the deploy directory: the backup key never lives
// in the install.
func TestImportRefusesAnIdentityInsideTheDeployDirectory(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	id, _ := age.GenerateX25519Identity()
	file := filepath.Join(t.TempDir(), "b")
	(&bundleRun{owner: so}).run(t, "export", "--deploy-dir", src, "--out", file, "--to-recipient", id.Recipient().String())
	dst := freshCheckout(t)
	keyFile := filepath.Join(dst, "offline.key")
	os.WriteFile(keyFile, []byte(id.String()+"\n"), 0o600)
	r := (&bundleRun{}).run(t, "import", "--deploy-dir", dst, "--identity", keyFile, "--old-host-stopped", "dash.club.example", file)
	if r.code == 0 || !strings.Contains(r.err, "inside the deploy directory") {
		t.Fatalf("an identity inside the deploy directory was used: exit %d\n%s", r.code, r.err)
	}
	requireUntouched(t, dst)
}

// Import into a complete install that already holds the bundle changes nothing and asks
// nothing.
func TestImportOverTheSameInstallIsANoOp(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	file, pass, _ := export(t, src, so)
	r := (&bundleRun{terminal: true, password: pass, owner: so}).run(t, "import", "--deploy-dir", src, file)
	if r.code != 0 || !strings.Contains(r.out, "already holds everything") || strings.Contains(r.out, "Wrote") {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.out, r.err)
	}
	if strings.Contains(r.err, "stopped") {
		t.Fatal("a no-op import asked for the old host to be stopped")
	}
}

// Import into another install lists the conflicts and writes nothing.
func TestImportOverAnotherInstallWritesNothing(t *testing.T) {
	so := &memOwner{}
	file, pass, _ := export(t, installedDeployDir(t, so), so)
	dst := freshCheckout(t)
	os.WriteFile(filepath.Join(dst, ".env"), []byte("APP_URL=https://other.club.example\n"), 0o600)
	r := (&bundleRun{terminal: true, password: pass, stdin: "stopped dash.club.example\n"}).run(t, "import", "--deploy-dir", dst, file)
	if r.code != 1 || !strings.Contains(r.out, "conflict") || !strings.Contains(r.err, "other.club.example") {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.out, r.err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "secrets")); err == nil {
		t.Fatal("import wrote into another install")
	}
}
