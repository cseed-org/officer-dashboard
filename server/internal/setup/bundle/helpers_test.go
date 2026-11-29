package bundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"officerdashboard/internal/setup/hostfiles"
)

// memOwner records ownership by file identity, so tests run without root.
type memOwner struct {
	owned []struct {
		info os.FileInfo
		ids  hostfiles.IDs
	}
}

func (o *memOwner) Chown(path string, ids hostfiles.IDs) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	o.owned = append(o.owned, struct {
		info os.FileInfo
		ids  hostfiles.IDs
	}{info, ids})
	return nil
}

func (o *memOwner) Owner(path string) (hostfiles.IDs, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return hostfiles.IDs{}, err
	}
	for i := len(o.owned) - 1; i >= 0; i-- {
		if os.SameFile(o.owned[i].info, info) {
			return o.owned[i].ids, nil
		}
	}
	return hostfiles.Root, nil
}

// secretValue builds a secret-looking test value at run time, so gitleaks never sees a
// literal in the repository. Every one contains "SENTINEL", which no output may contain.
func secretValue(name string) string {
	sum := sha256.Sum256([]byte(name))
	return "SENTINEL-" + name + "-" + hex.EncodeToString(sum[:12])
}

// checkout is a deploy directory as git leaves it: the templates and the Compose file.
func checkout(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "deploy dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".env.example", "dashboard.env.example", "backup.env.example", "compose.cloudflare.yml"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type fakeFile struct {
	data string
	mode os.FileMode
	ids  hostfiles.IDs
}

var (
	app    = hostfiles.AppIDs
	tunnel = hostfiles.TunnelIDs
	root   = hostfiles.Root
)

// installFiles is a complete install as `setup host`, `apply` and `discord` leave it,
// plus the optional Google client secret, a set-aside copy with its note, and a file no
// part of setup knows.
func installFiles() map[string]fakeFile {
	return map[string]fakeFile{
		".env": {"APP_URL=https://dash.club.example\nTUNNEL_TOKEN_FILE=./secrets/tunnel-token\n", 0o600, root},
		"dashboard.env": {"APP_URL=https://dash.club.example\nDISCORD_CLIENT_ID=123456789012345678\n" +
			"DISCORD_CLIENT_SECRET_FILE=/run/secrets/app/discord-client-secret\n" +
			"GOOGLE_OAUTH_CLIENT_ID=club.apps.example\nGOOGLE_OAUTH_CLIENT_SECRET_FILE=/run/secrets/app/google-oauth-client-secret\n", 0o640, root},
		"backup.env": {"BACKUP_SINK_URL=https://backups.club.example\nBACKUP_BEARER_SECRET_FILE=/run/secrets/backup/bearer\n" +
			"BACKUP_ACCESS_CLIENT_ID_FILE=/run/secrets/backup/access-client-id\n" +
			"BACKUP_ACCESS_CLIENT_SECRET_FILE=/run/secrets/backup/access-client-secret\n", 0o600, root},
		"prod-image.env":                              {"DASHBOARD_IMAGE=registry.example.org/club/dashboard@sha256:" + strings.Repeat("a", 64) + "\n", 0o600, root},
		"secrets/tunnel-token":                        {secretValue("tunnel-token"), 0o400, tunnel},
		"secrets/app/discord-client-secret":           {secretValue("discord-client-secret"), 0o400, app},
		"secrets/app/google-oauth-client-secret":      {secretValue("google"), 0o400, app},
		"secrets/app/mystery":                         {secretValue("mystery"), 0o400, app},
		"secrets/backup/bearer":                       {secretValue("bearer"), 0o400, app},
		"secrets/backup/access-client-id":             {secretValue("access-id"), 0o400, app},
		"secrets/backup/access-client-secret":         {secretValue("access-secret"), 0o400, app},
		"secrets/admin/services-access-client-secret": {secretValue("services"), 0o400, root},
		"secrets/admin/services-access-client-secret.20261127T120000.000000000Z":       {secretValue("services-new"), 0o400, root},
		"secrets/admin/services-access-client-secret.20261127T120000.000000000Z.about": {"service token st-5 (officer-dashboard services)", 0o400, root},
	}
}

var installDirs = map[string]fakeFile{
	"secrets":        {"", 0o711, root},
	"secrets/app":    {"", 0o700, app},
	"secrets/backup": {"", 0o700, app},
	"secrets/admin":  {"", 0o700, root},
}

// populate writes files (and the secret directories) into dir with their modes, and
// records their owners in o.
func populate(t *testing.T, dir string, o *memOwner, files map[string]fakeFile) {
	t.Helper()
	for rel := range installDirs {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for rel, f := range files {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(f.data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, f.mode); err != nil {
			t.Fatal(err)
		}
		if err := o.Chown(path, f.ids); err != nil {
			t.Fatal(err)
		}
	}
	for rel, d := range installDirs {
		path := filepath.Join(dir, rel)
		if err := os.Chmod(path, d.mode); err != nil {
			t.Fatal(err)
		}
		if err := o.Chown(path, d.ids); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		// Let t.TempDir remove what a 0400 file or a 0700 directory would keep.
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				os.Chmod(path, 0o755)
			}
			return nil
		})
	})
}

type state struct {
	data  string
	mode  os.FileMode
	ids   hostfiles.IDs
	mtime time.Time
	dir   bool
}

// tree is everything under dir apart from the checkout's own files: content, mode,
// owner and modification time.
func tree(t *testing.T, dir string, o hostfiles.Owner) map[string]state {
	t.Helper()
	out := map[string]state{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		rel = filepath.ToSlash(rel)
		if rel == "." || strings.HasSuffix(rel, ".example") || rel == "compose.cloudflare.yml" {
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		ids, err := o.Owner(path)
		if err != nil {
			return err
		}
		s := state{mode: info.Mode().Perm(), ids: ids, mtime: info.ModTime(), dir: info.IsDir()}
		if info.Mode().IsRegular() {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			s.data = string(raw)
		}
		out[rel] = s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const testPassphrase = "TEST-PASS-PHRA-SE12-3456-789A-BCDE"

// sealed exports dir into an encrypted bundle with a fast scrypt work factor.
func sealed(t *testing.T, dir string, o hostfiles.Owner) []byte {
	t.Helper()
	b, err := Collect(dir, o, Options{Version: "test-1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	r, err := PassphraseRecipient(testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	r.SetWorkFactor(10)
	var out bytes.Buffer
	if err := b.Seal(&out, r); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func passphraseIdentity(t *testing.T, passphrase string) age.Identity {
	t.Helper()
	id, err := PassphraseIdentity(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func noSentinel(t *testing.T, what, text string) {
	t.Helper()
	if strings.Contains(text, "SENTINEL") {
		t.Fatalf("%s holds a secret value:\n%s", what, text)
	}
}

func timeout(seconds int) <-chan time.Time { return time.After(time.Duration(seconds) * time.Second) }

// chmodTree lets t.TempDir remove what a 0400 file or a 0700 directory would keep.
func chmodTree(dir string) {
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(path, 0o755)
		}
		return nil
	})
}
