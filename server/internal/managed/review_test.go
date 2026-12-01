package managed

import (
	"os"
	"path/filepath"
	"strings"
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
	if _, err := d.Snapshot(DiscordBotToken); err == nil {
		t.Fatal("Snapshot accepted a FIFO")
	}
}

func TestChangeJournal(t *testing.T) {
	d := Dir{Path: t.TempDir()}
	if c, err := d.PendingChange(); c != nil || err != nil {
		t.Fatalf("no journal: %v %v", c, err)
	}
	old, next := "old-secret", "new-secret"
	c := Change{ID: "a1", Connection: "google-oauth", Before: Files{GoogleClientSecret: &old}, After: Files{GoogleClientSecret: &next, GoogleClientID: nil}}
	if err := d.BeginChange(c); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(filepath.Join(d.Path, changeName)); err != nil || info.Mode().Perm() != 0o400 {
		t.Fatalf("journal: %v %v", info, err)
	}
	if err := d.BeginChange(c); err == nil || !strings.Contains(err.Error(), "not finished") {
		t.Fatalf("a second change began while one was pending: %v", err)
	}
	got, err := d.PendingChange()
	if err != nil || got.ID != "a1" || *got.Before[GoogleClientSecret] != old || *got.After[GoogleClientSecret] != next || got.After[GoogleClientID] != nil {
		t.Fatalf("journal read back: %+v %v", got, err)
	}
	if err := d.Apply(got.After); err != nil {
		t.Fatal(err)
	}
	if v, _, ok, _ := d.Read(GoogleClientSecret); !ok || v != next {
		t.Fatalf("Apply: %q %v", v, ok)
	}
	if err := d.Apply(Files{GoogleClientSecret: nil}); err != nil || d.Saved(GoogleClientSecret) {
		t.Fatalf("Apply(nil) left the file: %v", err)
	}
	if err := d.EndChange(); err != nil {
		t.Fatal(err)
	}
	if c, err := d.PendingChange(); c != nil || err != nil {
		t.Fatalf("journal still there: %v %v", c, err)
	}
	if left := list(t, d.Path); len(left) != 0 {
		t.Fatalf("files left: %v", left)
	}
}
