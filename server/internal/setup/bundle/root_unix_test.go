//go:build unix

package bundle

import (
	"os"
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
	populate(t, src, o, installFiles())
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
