//go:build unix

package bundle

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"officerdashboard/internal/setup/hostfiles"
)

// TestBundleRealOwnershipAsRoot moves an install with real lchown and stat: export a
// populated install, import it into a fresh checkout, and find the same bytes, modes and
// owners (UIDs 0, 10001 and 65532); then import again and find nothing changed, mtimes
// included. It needs root, so the ordinary CI job skips it; the Docker job in
// .github/workflows/security.yml runs it as root.
func TestBundleRealOwnershipAsRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		if os.Getenv("HOSTFILES_REQUIRE_ROOT") != "" {
			t.Fatal("HOSTFILES_REQUIRE_ROOT is set but the test is not running as root")
		}
		t.Skip("needs root (real chown); run as root, as the security workflow's Docker job does")
	}
	o := hostfiles.SystemOwner()
	src := checkout(t)
	realPopulate(t, src, o)
	ct := sealed(t, src, o)

	dst := checkout(t)
	importInto := func() *ImportPlan {
		b, err := open(ct)
		if err != nil {
			t.Fatal(err)
		}
		defer b.Wipe()
		p, err := PlanImport(dst, b, o)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Apply(); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := importInto(); p.Changes() == 0 {
		t.Fatal("nothing imported")
	}
	want, got := tree(t, src, o), tree(t, dst, o)
	if len(got) != len(want) {
		t.Fatalf("%d paths imported, want %d", len(got), len(want))
	}
	for rel, w := range want {
		g := got[rel]
		if g.data != w.data || g.mode != w.mode || g.ids != w.ids || g.dir != w.dir {
			t.Errorf("%s: mode %04o owner %v, want %04o %v (or content differs)", rel, g.mode, g.ids, w.mode, w.ids)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if p := importInto(); p.Changes() != 0 {
		t.Fatalf("second import planned changes: %+v", p.Actions)
	}
	for rel, s := range tree(t, dst, o) {
		if got[rel] != s {
			t.Errorf("%s changed on the second import", rel)
		}
	}
}

func realPopulate(t *testing.T, dir string, o hostfiles.Owner) {
	t.Helper()
	for rel := range installDirs {
		if err := os.MkdirAll(filepath.Join(dir, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for rel, f := range installFiles() {
		path := filepath.Join(dir, rel)
		if err := os.WriteFile(path, bytes.Clone([]byte(f.data)), 0o600); err != nil {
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
}
