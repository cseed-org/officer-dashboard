package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/setup/hostfiles"
)

// The directory the dashboard saves pasted keys in (Settings > Connections) is made by
// `host` on a new install, with the dashboard's owner and mode.
func TestHostCreatesTheManagedSecretsDirectory(t *testing.T) {
	dir, o := fullInstall(t)
	path := filepath.Join(dir, "secrets", "app-managed")
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		t.Fatalf("secrets/app-managed was not created: %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("mode %04o, want 0700", info.Mode().Perm())
	}
	if ids, _ := o.Owner(path); ids != hostfiles.AppIDs {
		t.Errorf("owner %+v, want the dashboard's %+v", ids, hostfiles.AppIDs)
	}
	if entries, _ := os.ReadDir(path); len(entries) != 0 {
		t.Errorf("setup put files in the managed directory: %v", entries)
	}
}

// An install made before the directory existed: a re-run creates it and nothing else. No
// other file's bytes, mode, owner or mtime changes, and no value has to be given again.
func TestHostAddsTheManagedDirectoryToAnExistingInstall(t *testing.T) {
	dir, o := fullInstall(t)
	path := filepath.Join(dir, "secrets", "app-managed")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// Removing an entry touches the parent; settle its mtime before the snapshot.
	before := tree(t, dir, o)
	time.Sleep(20 * time.Millisecond)

	dry := hostCmd(t, o, "", "--dry-run", "--deploy-dir", dir)
	if dry.code != 0 || !strings.Contains(dry.stdout, "secrets/app-managed") || !strings.Contains(dry.stdout, "mode 0700, owner 10001:10001") {
		t.Fatalf("dry run did not plan the directory: exit %d\n%s\n%s", dry.code, dry.stdout, dry.stderr)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("a dry run created the directory")
	}

	r := hostCmd(t, o, "", "--yes", "--deploy-dir", dir)
	if r.code != 0 || strings.Contains(r.stdout, "conflict") {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("secrets/app-managed: %v %v", info, err)
	}
	if ids, _ := o.Owner(path); ids != hostfiles.AppIDs {
		t.Errorf("owner %+v, want %+v", ids, hostfiles.AppIDs)
	}
	after := tree(t, dir, o)
	secrets := filepath.Join(dir, "secrets")
	for p, b := range before {
		a := after[p]
		if p == secrets {
			// Its listing gained one entry, so its mtime moves; nothing else about it may.
			a.mtime, b.mtime = time.Time{}, time.Time{}
		}
		if a != b {
			t.Errorf("%s changed: %+v -> %+v", p, b, a)
		}
	}
	if len(after) != len(before)+1 {
		t.Errorf("%d entries appeared, want only secrets/app-managed", len(after)-len(before))
	}

	// Run again: now there is nothing to do.
	if again := hostCmd(t, o, "", "--yes", "--deploy-dir", dir); again.code != 0 || !strings.Contains(again.stdout, "nothing to do") {
		t.Fatalf("second run: exit %d\n%s", again.code, again.stdout)
	}
}

// A directory Docker or a person made with another owner is reported, never changed.
func TestHostReportsAMisownedManagedDirectory(t *testing.T) {
	dir, o := fullInstall(t)
	path := filepath.Join(dir, "secrets", "app-managed")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil { // root's, as o reports anything it did not chown
		t.Fatal(err)
	}
	r := hostCmd(t, o, "", "--yes", "--deploy-dir", dir)
	if r.code != 0 || !strings.Contains(r.stdout, "conflict") || !strings.Contains(r.stdout, "secrets/app-managed") {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if info, _ := os.Lstat(path); info.Mode().Perm() != 0o755 {
		t.Errorf("setup changed the directory's mode to %04o", info.Mode().Perm())
	}
}
