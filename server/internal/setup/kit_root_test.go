//go:build unix

package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"officerdashboard/internal/setup/hostfiles"
)

// TestKitWritesTheRecipientWithRealOwnershipAsRoot writes BACKUP_AGE_RECIPIENT through the
// --age-recipient path with the real chown and stat, and checks backup.env keeps its owner
// and mode. It needs root, so the ordinary CI job skips it; the Docker job in
// .github/workflows/security.yml runs it.
func TestKitWritesTheRecipientWithRealOwnershipAsRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		if os.Getenv("HOSTFILES_REQUIRE_ROOT") != "" {
			t.Fatal("HOSTFILES_REQUIRE_ROOT is set but the test is not running as root")
		}
		t.Skip("needs root (real chown); run as root, as the security workflow's Docker job does")
	}
	dir, _ := kitDir(t)
	env := filepath.Join(dir, "backup.env")
	if err := os.Chown(env, 1234, 2345); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(env, 0o640); err != nil {
		t.Fatal(err)
	}
	ws := recipientOf(t)
	var out bytes.Buffer
	typer := &codeTyper{key: ws, rest: "no\n", read: out.String}
	res := runKitTestOwned(t, dir, kitOpts{inTerm: true, outTerm: true, stdin: typer, stdout: &out}, hostfiles.SystemOwner(), "--age-recipient", ws.Recipient())
	if res.code != 0 || recipientIn(t, dir) != ws.Recipient() {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	info, err := os.Lstat(env)
	if err != nil {
		t.Fatal(err)
	}
	st := info.Sys().(*syscall.Stat_t)
	if info.Mode().Perm() != 0o640 || st.Uid != 1234 || st.Gid != 2345 {
		t.Errorf("backup.env is %04o %d:%d, want 0640 1234:2345", info.Mode().Perm(), st.Uid, st.Gid)
	}
}
