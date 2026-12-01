// Package managed reads and writes the keys an owner pastes into the dashboard
// (Settings, Connections). Each key is one file in a single writable directory, mounted
// beside the read-only host secrets. The file names are a fixed list: no name or path ever
// comes from a request.
package managed

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// EnvDir is the setting naming the writable directory (compose.cloudflare.yml sets it to
// ContainerDir). Unset means the dashboard cannot save keys.
const EnvDir = "MANAGED_SECRETS_DIR"

// ContainerDir is where compose.cloudflare.yml mounts the host's secrets/app-managed.
const ContainerDir = "/run/secrets/app-managed"

// MaxSize bounds one value, like the host secret files (cmd/dashboard/secret_files.go).
const MaxSize = 262144

// The keys the dashboard may save, by the name of the setting each replaces.
const (
	DiscordBotToken    = "DISCORD_BOT_TOKEN"
	DiscordWebhookURL  = "DISCORD_WEBHOOK_URL"
	GoogleClientID     = "GOOGLE_OAUTH_CLIENT_ID"
	GoogleClientSecret = "GOOGLE_OAUTH_CLIENT_SECRET"
	GoogleServiceAcct  = "GOOGLE_SERVICE_ACCOUNT_JSON"
	DriveRootFolderID  = "DRIVE_ROOT_FOLDER_ID"
)

const (
	tempPrefix = ".tmp-"
	fileMode   = 0o400
	probeName  = ".tmp-writable"
)

var names = []struct{ key, file string }{
	{DiscordBotToken, "discord-bot-token"},
	{DiscordWebhookURL, "discord-webhook-url"},
	{GoogleClientID, "google-oauth-client-id"},
	{GoogleClientSecret, "google-oauth-client-secret"},
	{GoogleServiceAcct, "google-service-account-json"},
	{DriveRootFolderID, "drive-root-folder-id"},
}

// Keys lists the keys the dashboard may save, in a fixed order.
func Keys() []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n.key
	}
	return out
}

// FileName is the file a key is saved in; ok is false for any other key.
func FileName(key string) (string, bool) {
	for _, n := range names {
		if n.key == key {
			return n.file, true
		}
	}
	return "", false
}

// FileNames lists every file the dashboard may write, in the order of Keys.
func FileNames() []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n.file
	}
	return out
}

// ErrNotConfigured means no directory is set, so nothing can be read or saved.
var ErrNotConfigured = errors.New("no managed secrets directory is configured")

// Dir is the managed directory. The zero value is "not configured".
type Dir struct{ Path string }

// Configured reports whether a directory is set at all.
func (d Dir) Configured() bool { return strings.TrimSpace(d.Path) != "" }

// Writable reports why keys cannot be saved, or nil when they can: the directory must
// exist, be a real directory and accept a new file from this process.
func (d Dir) Writable() error {
	if !d.Configured() {
		return ErrNotConfigured
	}
	info, err := os.Lstat(d.Path)
	if err != nil {
		return errors.New("the managed secrets directory does not exist")
	}
	if !info.IsDir() {
		return errors.New("the managed secrets path is not a directory")
	}
	probe := filepath.Join(d.Path, probeName)
	_ = os.Remove(probe)
	f, err := os.OpenFile(probe, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return errors.New("the managed secrets directory is not writable by the dashboard")
	}
	f.Close()
	_ = os.Remove(probe)
	return nil
}

func (d Dir) path(key string) (string, error) {
	name, ok := FileName(key)
	if !ok {
		return "", fmt.Errorf("%q is not a key the dashboard manages", key)
	}
	if !d.Configured() {
		return "", ErrNotConfigured
	}
	return filepath.Join(d.Path, name), nil
}

// Read returns a saved key and when its file last changed. ok is false when the key is
// not saved; err is set when a file is there but cannot be used (not a regular file,
// unreadable, empty or too large), and the caller then falls back to the host value.
func (d Dir) Read(key string) (value string, changed time.Time, ok bool, err error) {
	p, err := d.path(key)
	if errors.Is(err, ErrNotConfigured) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, err
	}
	name := filepath.Base(p)
	// Lstat, not Stat: a symlink here is never followed.
	info, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", time.Time{}, false, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return "", time.Time{}, false, fmt.Errorf("managed file %s is not a regular file", name)
	}
	f, err := os.Open(p)
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("managed file %s cannot be read", name)
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, MaxSize+1))
	value = strings.TrimSpace(string(body))
	if err != nil || len(body) > MaxSize || value == "" {
		return "", time.Time{}, false, fmt.Errorf("managed file %s is empty, too large or unreadable", name)
	}
	return value, info.ModTime(), true, nil
}

// Saved reports whether a usable file exists for key.
func (d Dir) Saved(key string) bool {
	_, _, ok, _ := d.Read(key)
	return ok
}

type prior struct {
	path  string
	body  []byte
	exist bool
}

// Write saves several keys together: every value is first written to a temporary file in
// the directory and flushed, then each is renamed into place, mode 0400. If a rename
// fails, the files already replaced are put back, so a failed call leaves the directory
// as it was. undo puts everything back the same way after a successful call (the caller
// uses it when a later step of the same change fails).
func (d Dir) Write(values map[string]string) (undo func() error, err error) {
	if err := d.Writable(); err != nil {
		return nil, err
	}
	type pending struct{ tmp, final string }
	var staged []pending
	var before []prior
	cleanup := func() {
		for _, s := range staged {
			_ = os.Remove(s.tmp)
		}
	}
	for _, key := range Keys() { // fixed order, whatever the map's
		value, set := values[key]
		if !set {
			continue
		}
		final, err := d.path(key)
		if err != nil {
			cleanup()
			return nil, err
		}
		value = strings.TrimSpace(value)
		if value == "" || len(value) > MaxSize {
			cleanup()
			return nil, fmt.Errorf("the value for %s is empty or too large", key)
		}
		p := prior{path: final}
		if info, err := os.Lstat(final); err == nil {
			if !info.Mode().IsRegular() {
				cleanup()
				return nil, fmt.Errorf("managed file %s is not a regular file", filepath.Base(final))
			}
			if p.body, err = os.ReadFile(final); err != nil {
				cleanup()
				return nil, fmt.Errorf("managed file %s cannot be read", filepath.Base(final))
			}
			p.exist = true
		}
		before = append(before, p)
		tmp, err := stage(d.Path, []byte(value+"\n"))
		if err != nil {
			cleanup()
			return nil, err
		}
		staged = append(staged, pending{tmp, final})
	}
	for k := range values {
		if _, ok := FileName(k); !ok {
			cleanup()
			return nil, fmt.Errorf("%q is not a key the dashboard manages", k)
		}
	}
	restore := func(n int) error {
		var first error
		for i := n - 1; i >= 0; i-- {
			if err := put(d.Path, before[i]); err != nil && first == nil {
				first = err
			}
		}
		if err := syncDir(d.Path); err != nil && first == nil {
			first = err
		}
		return first
	}
	for i, s := range staged {
		if err := os.Rename(s.tmp, s.final); err != nil {
			cleanup()
			_ = restore(i)
			return nil, errors.New("a managed file could not be replaced")
		}
	}
	if err := syncDir(d.Path); err != nil {
		_ = restore(len(staged))
		return nil, errors.New("the managed secrets directory could not be flushed")
	}
	return func() error { return restore(len(staged)) }, nil
}

// Remove deletes the saved files of the given keys; a key that is not saved is not an
// error. undo writes back what was removed.
func (d Dir) Remove(keys ...string) (undo func() error, err error) {
	if err := d.Writable(); err != nil {
		return nil, err
	}
	var before []prior
	for _, key := range keys {
		p, err := d.path(key)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("managed file %s cannot be read", filepath.Base(p))
		}
		pr := prior{path: p, exist: true}
		if info.Mode().IsRegular() {
			if pr.body, err = os.ReadFile(p); err != nil {
				return nil, fmt.Errorf("managed file %s cannot be read", filepath.Base(p))
			}
		} else {
			pr.exist = false // a stray symlink or directory is removed, never restored
		}
		before = append(before, pr)
	}
	restore := func() error {
		var first error
		for _, p := range before {
			if !p.exist {
				continue
			}
			if err := put(d.Path, p); err != nil && first == nil {
				first = err
			}
		}
		if err := syncDir(d.Path); err != nil && first == nil {
			first = err
		}
		return first
	}
	for _, p := range before {
		if err := os.Remove(p.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_ = restore()
			return nil, errors.New("a managed file could not be removed")
		}
	}
	if err := syncDir(d.Path); err != nil {
		_ = restore()
		return nil, errors.New("the managed secrets directory could not be flushed")
	}
	return restore, nil
}

// stage writes body to a new temporary file in dir, mode 0400, flushed to disk.
func stage(dir string, body []byte) (string, error) {
	f, err := os.CreateTemp(dir, tempPrefix+"*")
	if err != nil {
		return "", errors.New("a temporary file could not be created in the managed secrets directory")
	}
	tmp := f.Name()
	fail := func() (string, error) {
		f.Close()
		_ = os.Remove(tmp)
		return "", errors.New("a managed file could not be written")
	}
	if err := f.Chmod(fileMode); err != nil {
		return fail()
	}
	if _, err := f.Write(body); err != nil {
		return fail()
	}
	if err := f.Sync(); err != nil {
		return fail()
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", errors.New("a managed file could not be written")
	}
	return tmp, nil
}

// put restores one file to what it was: its earlier content, or absent.
func put(dir string, p prior) error {
	if !p.exist {
		if err := os.Remove(p.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return errors.New("a managed file could not be restored")
		}
		return nil
	}
	tmp, err := stage(dir, p.body)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, p.path); err != nil {
		_ = os.Remove(tmp)
		return errors.New("a managed file could not be restored")
	}
	return nil
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
