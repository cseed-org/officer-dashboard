// Package managed reads and writes the keys an owner pastes into the dashboard
// (Settings, Connections). Each key is one file in a single writable directory, mounted
// beside the read-only host secrets. The file names are a fixed list: no name or path ever
// comes from a request.
package managed

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
	// probePrefix starts the name of the file Writable creates to try the directory. Each
	// call makes its own (os.CreateTemp), so concurrent checks never remove each other's.
	probePrefix = tempPrefix + "writable-"
	// changeName is the journal of a change in progress (BeginChange).
	changeName = ".pending-change"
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
	f, err := os.CreateTemp(d.Path, probePrefix+"*")
	if err != nil {
		return errors.New("the managed secrets directory is not writable by the dashboard")
	}
	f.Close()
	_ = os.Remove(f.Name())
	return nil
}

// openRegular opens p for reading without following a symlink and without blocking on a
// FIFO, then checks the file it opened (not the name, which can be replaced in between) is
// a regular file. A missing file is fs.ErrNotExist.
func openRegular(p string) (*os.File, os.FileInfo, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fs.ErrNotExist
	}
	if err != nil {
		return nil, nil, errNotRegular
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, errNotRegular
	}
	return f, info, nil
}

var errNotRegular = errors.New("not a regular file")

// readRegular reads a regular file of at most MaxSize bytes through openRegular.
func readRegular(p string) ([]byte, os.FileInfo, error) {
	f, info, err := openRegular(p)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, MaxSize+1))
	if err != nil {
		return nil, nil, err
	}
	if len(body) > MaxSize {
		return nil, nil, errors.New("too large")
	}
	return body, info, nil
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
	// The file is opened first (never following a symlink) and the opened file is checked,
	// so what is read is the file that was checked.
	f, info, err := openRegular(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("managed file %s is not a regular file", name)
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
		switch body, _, err := readRegular(final); {
		case err == nil:
			p.body, p.exist = body, true
		case errors.Is(err, fs.ErrNotExist):
		case errors.Is(err, errNotRegular):
			cleanup()
			return nil, fmt.Errorf("managed file %s is not a regular file", filepath.Base(final))
		default:
			cleanup()
			return nil, fmt.Errorf("managed file %s cannot be read", filepath.Base(final))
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
		pr := prior{path: p, exist: true}
		body, _, err := readRegular(p)
		switch {
		case err == nil:
			pr.body = body
		case errors.Is(err, fs.ErrNotExist):
			if _, lerr := os.Lstat(p); errors.Is(lerr, fs.ErrNotExist) {
				continue
			}
			pr.exist = false // a dangling symlink is removed, never restored
		case errors.Is(err, errNotRegular):
			pr.exist = false // a stray symlink or directory is removed, never restored
		default:
			return nil, fmt.Errorf("managed file %s cannot be read", filepath.Base(p))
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

// Files is the state of some managed files: each key's saved value, or nil for no file.
type Files map[string]*string

// Snapshot reads the saved value of each key, nil where none is saved. A file that cannot
// be read is an error, so a change is never planned around a file it cannot put back.
func (d Dir) Snapshot(keys ...string) (Files, error) {
	out := Files{}
	for _, key := range keys {
		p, err := d.path(key)
		if err != nil {
			return nil, err
		}
		body, _, err := readRegular(p)
		switch {
		case err == nil:
			v := strings.TrimSpace(string(body))
			out[key] = &v
		case errors.Is(err, fs.ErrNotExist):
			out[key] = nil
		default:
			return nil, fmt.Errorf("managed file %s cannot be read", filepath.Base(p))
		}
	}
	return out, nil
}

// Apply makes the files of the keys in f what f says: written where a value is given,
// removed where it is nil.
func (d Dir) Apply(f Files) error {
	set, unset := map[string]string{}, []string{}
	for _, key := range Keys() {
		v, ok := f[key]
		switch {
		case !ok:
		case v == nil || strings.TrimSpace(*v) == "":
			unset = append(unset, key)
		default:
			set[key] = *v
		}
	}
	if len(set) > 0 {
		if _, err := d.Write(set); err != nil {
			return err
		}
	}
	if len(unset) > 0 {
		if _, err := d.Remove(unset...); err != nil {
			return err
		}
	}
	return nil
}

// Change is the journal of one change of saved keys, written before any file is touched
// and removed once the change is settled (committed or undone). If the process stops in
// between, the journal says what the files were and what they were to become, so the next
// start can finish or undo the change (and re-seal stored tokens with both keys known).
type Change struct {
	// ID is the audit row the change commits with: when that row exists, it committed.
	ID         string `json:"id"`
	Connection string `json:"connection"`
	Before     Files  `json:"before"`
	After      Files  `json:"after"`
}

// BeginChange writes the journal, flushed to disk. Only one change can be pending.
func (d Dir) BeginChange(c Change) error {
	if err := d.Writable(); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(d.Path, changeName)); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("an earlier change of saved keys was not finished; restart the dashboard to finish it")
	}
	body, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp, err := stage(d.Path, body)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(d.Path, changeName)); err != nil {
		_ = os.Remove(tmp)
		return errors.New("the change journal could not be written")
	}
	if err := syncDir(d.Path); err != nil {
		return errors.New("the managed secrets directory could not be flushed")
	}
	return nil
}

// PendingChange returns the journal of a change that was not settled, or nil.
func (d Dir) PendingChange() (*Change, error) {
	if !d.Configured() {
		return nil, nil
	}
	body, _, err := readRegular(filepath.Join(d.Path, changeName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("the change journal cannot be read")
	}
	var c Change
	if err := json.Unmarshal(body, &c); err != nil || c.ID == "" {
		return nil, errors.New("the change journal cannot be read")
	}
	return &c, nil
}

// EndChange removes the journal once the change is settled.
func (d Dir) EndChange() error {
	if !d.Configured() {
		return nil
	}
	if err := os.Remove(filepath.Join(d.Path, changeName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.New("the change journal could not be removed")
	}
	return syncDir(d.Path)
}
