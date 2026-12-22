package managed

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func list(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func TestWriteIsAtomicModeAndReadBack(t *testing.T) {
	d := Dir{Path: t.TempDir()}
	if err := d.Writable(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write(map[string]string{GoogleClientID: " id-1 \n", GoogleClientSecret: "secret-1"}); err != nil {
		t.Fatal(err)
	}
	// Only the two allow-listed names exist: no temporary or probe file is left behind.
	if got := list(t, d.Path); strings.Join(got, ",") != "google-oauth-client-id,google-oauth-client-secret" {
		t.Fatalf("directory holds %v", got)
	}
	for _, name := range list(t, d.Path) {
		info, err := os.Lstat(filepath.Join(d.Path, name))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o400 {
			t.Errorf("%s: mode %v, want a regular file of mode 0400", name, info.Mode())
		}
	}
	v, changed, ok, err := d.Read(GoogleClientID)
	if err != nil || !ok || v != "id-1" || changed.IsZero() {
		t.Fatalf("Read = %q %v %v %v", v, changed, ok, err)
	}
	// Replacing a 0400 file works (rename, not open for writing) and keeps the mode.
	if _, err := d.Write(map[string]string{GoogleClientSecret: "secret-2"}); err != nil {
		t.Fatal(err)
	}
	if v, _, _, _ := d.Read(GoogleClientSecret); v != "secret-2" {
		t.Fatalf("after replace: %q", v)
	}
	if info, _ := os.Lstat(filepath.Join(d.Path, "google-oauth-client-secret")); info.Mode().Perm() != 0o400 {
		t.Errorf("mode after replace %04o", info.Mode().Perm())
	}
}

func TestOnlyAllowListedNamesAndNothingOutsideTheDirectory(t *testing.T) {
	root := t.TempDir()
	d := Dir{Path: filepath.Join(root, "managed")}
	if err := os.Mkdir(d.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"DISCORD_CLIENT_SECRET", "CLOUDFLARE_API_TOKEN", "../evil", "/etc/passwd", "discord-bot-token", ""} {
		if _, err := d.Write(map[string]string{key: "x"}); err == nil {
			t.Errorf("Write accepted the key %q", key)
		}
		if _, err := d.Remove(key); err == nil {
			t.Errorf("Remove accepted the key %q", key)
		}
		if _, _, ok, err := d.Read(key); ok || err == nil {
			t.Errorf("Read accepted the key %q", key)
		}
	}
	// A refused key in a batch writes none of the batch.
	if _, err := d.Write(map[string]string{DiscordBotToken: "good", "../evil": "x"}); err == nil {
		t.Fatal("a batch with a bad key was written")
	}
	if got := list(t, d.Path); len(got) != 0 {
		t.Fatalf("managed directory holds %v after refused writes", got)
	}
	if got := list(t, root); len(got) != 1 {
		t.Fatalf("something was written outside the managed directory: %v", got)
	}
	if len(FileNames()) != len(Keys()) || len(Keys()) != 8 {
		t.Fatalf("the allow-list changed size: %v", FileNames())
	}
	for _, name := range FileNames() {
		if name != filepath.Base(name) || strings.HasPrefix(name, ".") {
			t.Errorf("file name %q is not a plain name", name)
		}
	}
}

func TestRemoveAndUndo(t *testing.T) {
	d := Dir{Path: t.TempDir()}
	undoWrite, err := d.Write(map[string]string{DiscordBotToken: "one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write(map[string]string{DiscordBotToken: "two"}); err != nil {
		t.Fatal(err)
	}
	undo, err := d.Remove(DiscordBotToken, DiscordWebhookURL) // the second was never saved
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := d.Read(DiscordBotToken); ok {
		t.Fatal("still saved after Remove")
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	if v, _, _, _ := d.Read(DiscordBotToken); v != "two" {
		t.Fatalf("undo of Remove gave %q", v)
	}
	// Undoing the first write (which created the file) removes it.
	if err := undoWrite(); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := d.Read(DiscordBotToken); ok {
		t.Fatal("undo of a creating Write left the file")
	}
	if got := list(t, d.Path); len(got) != 0 {
		t.Fatalf("left behind: %v", got)
	}
}

func TestAFailedBatchChangesNothing(t *testing.T) {
	d := Dir{Path: t.TempDir()}
	if _, err := d.Write(map[string]string{GoogleClientID: "old-id", GoogleClientSecret: "old-secret"}); err != nil {
		t.Fatal(err)
	}
	// The second file's place is taken by a directory, so its rename fails after the
	// first file was already replaced.
	secret := filepath.Join(d.Path, "google-oauth-client-secret")
	if err := os.Remove(secret); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(secret, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write(map[string]string{GoogleClientID: "new-id", GoogleClientSecret: "new-secret"}); err == nil {
		t.Fatal("the batch succeeded over a directory")
	}
	if v, _, _, _ := d.Read(GoogleClientID); v != "old-id" {
		t.Fatalf("the first file was left changed: %q", v)
	}
	if got := list(t, d.Path); len(got) != 2 {
		t.Fatalf("temporary files left behind: %v", got)
	}
}

func TestUnusableFilesAndDirectories(t *testing.T) {
	d := Dir{Path: t.TempDir()}
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(target, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(d.Path, "discord-bot-token")); err != nil {
		t.Fatal(err)
	}
	if v, _, ok, err := d.Read(DiscordBotToken); ok || err == nil || v != "" {
		t.Fatalf("a symlink was followed: %q %v %v", v, ok, err)
	}
	if _, err := d.Write(map[string]string{DiscordBotToken: "x"}); err == nil {
		t.Fatal("wrote through a symlink")
	}
	if raw, _ := os.ReadFile(target); string(raw) != "outside" {
		t.Fatal("the symlink's target was changed")
	}
	if err := os.WriteFile(filepath.Join(d.Path, "discord-webhook-url"), []byte("  \n"), 0o400); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, err := d.Read(DiscordWebhookURL); ok || err == nil {
		t.Fatal("an empty file counted as saved")
	}
	if _, err := d.Write(map[string]string{DiscordWebhookURL: strings.Repeat("a", MaxSize+1)}); err == nil {
		t.Fatal("an oversized value was written")
	}

	// Not configured, missing, and read-only directories refuse writes with a reason.
	for name, dir := range map[string]Dir{"unset": {}, "missing": {Path: filepath.Join(t.TempDir(), "nope")}} {
		if dir.Writable() == nil {
			t.Errorf("%s directory reported writable", name)
		}
		if _, err := dir.Write(map[string]string{DiscordBotToken: "x"}); err == nil {
			t.Errorf("%s directory accepted a write", name)
		}
		if _, _, ok, err := dir.Read(DiscordBotToken); ok || (name == "unset" && err != nil) {
			t.Errorf("%s directory: Read = %v %v", name, ok, err)
		}
	}
	if os.Getuid() != 0 {
		ro := Dir{Path: t.TempDir()}
		if err := os.Chmod(ro.Path, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(ro.Path, 0o700) })
		if ro.Writable() == nil {
			t.Error("a read-only directory reported writable")
		}
	}
}
