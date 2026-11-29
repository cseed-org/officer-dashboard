//go:build unix

package setup

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// C-10: `import --dry-run` over a FIFO and a huge file at destination paths reports both as
// conflicts, without hanging or reading the huge file.
func TestImportDryRunOverAFIFOAndAHugeFile(t *testing.T) {
	so := &memOwner{}
	file, pass, _ := export(t, installedDeployDir(t, so), so)
	dst := freshCheckout(t)
	if err := syscall.Mkfifo(filepath.Join(dst, ".env"), 0o600); err != nil {
		t.Skip(err)
	}
	f, err := os.Create(filepath.Join(dst, "dashboard.env"))
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(4 << 30) // sparse
	f.Close()
	done := make(chan *bundleRun, 1)
	go func() {
		done <- (&bundleRun{terminal: true, password: pass}).run(t, "import", "--dry-run", "--deploy-dir", dst, file)
	}()
	select {
	case r := <-done:
		if r.code != 1 || !strings.Contains(r.out, "special file") || !strings.Contains(r.out, "larger than any file a bundle carries") {
			t.Fatalf("exit %d\n%s\n%s", r.code, r.out, r.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("import --dry-run hung")
	}
}
