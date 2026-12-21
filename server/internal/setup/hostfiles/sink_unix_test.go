//go:build unix

package hostfiles

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A directory that cannot be opened for reading accepts a new file but cannot be flushed:
// the value is in its file, and StoreSecret must not call it lost.
func TestSinkSaysAnUnflushedSecretWasStored(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any directory")
	}
	dir := t.TempDir()
	secrets := filepath.Join(dir, "secrets")
	for _, d := range Dirs {
		if err := os.MkdirAll(filepath.Join(dir, d.Path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(secrets, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(secrets, 0o700) })
	err := (&HostSink{Root: dir, Owner: newFakeOwner()}).StoreSecret("tunnel-token", sentinel)
	if !errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "NOT stored") || !strings.Contains(err.Error(), "was stored") {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), sentinel) {
		t.Fatal("error shows the value")
	}
	if got := read(t, filepath.Join(secrets, "tunnel-token")); string(got) != sentinel {
		t.Fatalf("the file holds %q", got)
	}
}
