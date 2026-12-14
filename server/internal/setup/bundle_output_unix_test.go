//go:build unix

package setup

import (
	"bytes"
	"crypto/rand"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// onRead runs once, at the first read of r.
type onRead struct {
	r    io.Reader
	once *sync.Once
	do   func()
}

func (o onRead) Read(p []byte) (int, error) {
	o.once.Do(o.do)
	return o.r.Read(p)
}

// A bundle that could not be written and could not be removed is named: export must not
// promise that none was kept. The hook runs as sealing starts, after the file is created:
// it makes every file write fail and puts a directory that cannot be removed at the path.
func TestExportNamesAPartialBundleItCouldNotRemove(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	out := filepath.Join(t.TempDir(), "club.bundle")
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	defer signal.Reset(syscall.SIGXFSZ)
	reader := rand.Reader
	rand.Reader = onRead{reader, &sync.Once{}, func() {
		if err := os.Rename(out, out+".partial"); err != nil {
			t.Error(err)
		}
		if err := os.MkdirAll(filepath.Join(out, "kept"), 0o700); err != nil {
			t.Error(err)
		}
		none := limit
		none.Cur = 0
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &none); err != nil {
			t.Error(err)
		}
	}}
	var stderr bytes.Buffer
	code := runWith(io.Discard, &stderr, so, "", "export", "--deploy-dir", src, "--out", out, "--launcher-checked-stderr-tty")
	rand.Reader = reader
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	if code != 1 || strings.Contains(stderr.String(), "No bundle was kept") || !strings.Contains(stderr.String(), "The partial bundle "+out+" could not be removed") {
		t.Fatalf("exit %d\n%s", code, stderr.String())
	}
}
