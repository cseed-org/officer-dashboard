package managed

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Review finding 8: two status checks at once must never report a healthy directory as
// not writable (they used to share one probe name and remove each other's probe).
func TestConcurrentWritableChecksAgree(t *testing.T) {
	d := Dir{Path: t.TempDir()}
	var wg sync.WaitGroup
	var mu sync.Mutex
	failures := 0
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				if err := d.Writable(); err != nil {
					mu.Lock()
					failures++
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if failures > 0 {
		t.Fatalf("%d concurrent checks reported a writable directory as not writable", failures)
	}
	if left := list(t, d.Path); len(left) != 0 {
		t.Fatalf("probe files were left behind: %v", left)
	}
}

// Review finding 7: what Read returns must be the file it checked. A writer swapping the
// file for a symlink to something else must never make Read return the other file.
func TestReadNeverReturnsASwappedInFile(t *testing.T) {
	d := Dir{Path: t.TempDir()}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("OUTSIDE"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d.Path, "drive-root-folder-id")
	link := filepath.Join(d.Path, "link")
	regular := filepath.Join(d.Path, "regular")
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = os.WriteFile(regular, []byte("inside"), 0o600)
			_ = os.Rename(regular, p)
			_ = os.Symlink(outside, link)
			_ = os.Rename(link, p)
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if v, _, ok, _ := d.Read(DriveRootFolderID); ok && v == "OUTSIDE" {
			close(stop)
			wg.Wait()
			t.Fatal("Read returned the content of a file outside the managed directory")
		}
	}
	close(stop)
	wg.Wait()
}

// A FIFO in place of a managed file is refused without blocking the reader.
func TestReadRefusesAFIFOWithoutBlocking(t *testing.T) {
	d := Dir{Path: t.TempDir()}
	if err := syscall.Mkfifo(filepath.Join(d.Path, "discord-bot-token"), 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, ok, err := d.Read(DiscordBotToken)
		if ok {
			err = nil
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a FIFO was read as a saved key")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Read blocked on a FIFO")
	}
	if _, err := d.Write(map[string]string{DiscordBotToken: "x"}); err == nil {
		t.Fatal("Write replaced a FIFO it could not snapshot")
	}
}

// A failed change whose earlier files cannot be put back says so instead of reporting
// that nothing changed (review of #153, item 3).
func TestAFailedRestoreIsReported(t *testing.T) {
	d := Dir{Path: t.TempDir()}
	if _, err := d.Write(map[string]string{GoogleClientID: "old-id", GoogleClientSecret: "old-secret"}); err != nil {
		t.Fatal(err)
	}
	idRenames := 0
	renameFile = func(from, to string) error {
		switch filepath.Base(to) {
		case "google-oauth-client-secret":
			return errors.New("injected: rename failed")
		case "google-oauth-client-id":
			if idRenames++; idRenames > 1 { // the write succeeds, putting it back fails
				return errors.New("injected: restore failed")
			}
		}
		return os.Rename(from, to)
	}
	t.Cleanup(func() { renameFile = os.Rename })
	_, err := d.Write(map[string]string{GoogleClientID: "new-id", GoogleClientSecret: "new-secret"})
	if !errors.Is(err, errNotRestored) {
		t.Fatalf("got %v, want the restore failure reported", err)
	}
	// Without the restore failure, the same change reports a clean refusal and puts back.
	renameFile = func(from, to string) error {
		if filepath.Base(to) == "google-oauth-client-secret" {
			return errors.New("injected: rename failed")
		}
		return os.Rename(from, to)
	}
	if _, err := d.Write(map[string]string{GoogleClientID: "other-id", GoogleClientSecret: "other-secret"}); err == nil || errors.Is(err, errNotRestored) {
		t.Fatalf("got %v, want a plain refusal", err)
	}
	if v, _, _, _ := d.Read(GoogleClientID); v == "other-id" {
		t.Fatal("the ID was not put back")
	}
}
