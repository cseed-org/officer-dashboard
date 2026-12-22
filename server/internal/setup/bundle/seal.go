package bundle

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"filippo.io/age"

	"officerdashboard/internal/setup/hostfiles"
)

// The generated passphrase: 28 symbols of Crockford's base32 (no I, L, O or U), so 140
// bits from crypto/rand, written in seven groups of four.
const (
	passphraseAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	passphraseSymbols  = 28
	passphraseGroup    = 4
)

// NewPassphrase returns a new bundle passphrase from rand (crypto/rand in production).
// It is the only kind of passphrase a bundle is made with: one a person chose is never
// accepted.
func NewPassphrase(rand io.Reader) (string, error) {
	raw := make([]byte, passphraseSymbols)
	defer clear(raw)
	if _, err := io.ReadFull(rand, raw); err != nil {
		return "", errors.New("generating the passphrase failed")
	}
	symbols := make([]byte, passphraseSymbols)
	for i, b := range raw {
		symbols[i] = passphraseAlphabet[b&31] // 256 is a multiple of 32: uniform
	}
	return group(symbols), nil
}

func group(symbols []byte) string {
	var parts []string
	for i := 0; i < len(symbols); i += passphraseGroup {
		parts = append(parts, string(symbols[i:i+passphraseGroup]))
	}
	return strings.Join(parts, "-")
}

// ErrPassphraseShape is a typed passphrase that cannot be a bundle passphrase.
var ErrPassphraseShape = errors.New("that is not a bundle passphrase: it is 28 letters and digits in groups of four, as export showed it")

// NormalizePassphrase reads a typed passphrase the way export showed it: case, spaces and
// dashes do not matter, and O, I and L count as 0, 1 and 1.
func NormalizePassphrase(s string) (string, error) {
	var symbols []byte
	for _, r := range strings.ToUpper(s) {
		switch {
		case r == ' ' || r == '-' || r == '\t':
			continue
		case r == 'O':
			r = '0'
		case r == 'I' || r == 'L':
			r = '1'
		}
		if r > 127 || !strings.ContainsRune(passphraseAlphabet, r) {
			return "", ErrPassphraseShape
		}
		symbols = append(symbols, byte(r))
	}
	if len(symbols) != passphraseSymbols {
		return "", ErrPassphraseShape
	}
	return group(symbols), nil
}

// PassphraseRecipient encrypts a bundle to a passphrase made by NewPassphrase.
func PassphraseRecipient(passphrase string) (*age.ScryptRecipient, error) {
	p, err := NormalizePassphrase(passphrase)
	if err != nil {
		return nil, err
	}
	return age.NewScryptRecipient(p)
}

// maxWorkFactor is the highest scrypt work factor import accepts: one step above age's
// default of 18, which export writes. A higher one would need 1 GiB or more, which the
// import container does not have.
var maxWorkFactor = 19

// PassphraseIdentity opens a bundle made with PassphraseRecipient.
func PassphraseIdentity(passphrase string) (*age.ScryptIdentity, error) {
	p, err := NormalizePassphrase(passphrase)
	if err != nil {
		return nil, err
	}
	id, err := age.NewScryptIdentity(p)
	if err != nil {
		return nil, err
	}
	id.SetMaxWorkFactor(maxWorkFactor)
	return id, nil
}

// Seal writes the bundle to w, encrypted with age to recipients. The plaintext archive is
// built in memory and zeroed once encrypted (best effort: the runtime may keep copies);
// it never reaches w or any file unencrypted.
func (b *Bundle) Seal(w io.Writer, recipients ...age.Recipient) error {
	archive, err := b.archive()
	defer clear(archive)
	if err != nil {
		return err
	}
	enc, err := age.Encrypt(w, recipients...)
	if err != nil {
		return fmt.Errorf("encrypting the bundle failed: %w", err)
	}
	if _, err := enc.Write(archive); err != nil {
		return fmt.Errorf("writing the bundle failed: %w", hostfiles.Pathless(err))
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("writing the bundle failed: %w", hostfiles.Pathless(err))
	}
	return nil
}

// archive is the plaintext tar: manifest.json first, then files/<path> for each file
// entry, in manifest order, with fixed times so the same install gives the same archive.
func (b *Bundle) archive() ([]byte, error) {
	manifest, err := json.MarshalIndent(b.Manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	// Grown once, to at least the archive's size: an outgrown buffer would leave a plaintext
	// copy nothing clears. 2560 bytes cover a file's headers (a long path adds a second one)
	// and padding.
	size := len(manifest) + 4096
	for _, data := range b.files {
		size += len(data) + 2560
	}
	var buf bytes.Buffer
	buf.Grow(size)
	tw := tar.NewWriter(&buf)
	put := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o600, Size: int64(len(data)), Format: tar.FormatPAX}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := put(manifestName, manifest); err != nil {
		return buf.Bytes(), err
	}
	for _, e := range b.Files() {
		if err := put(filesPrefix+e.Path, b.files[e.Path]); err != nil {
			return buf.Bytes(), fmt.Errorf("%s: %w", e.Path, err)
		}
	}
	if err := tw.Close(); err != nil {
		return buf.Bytes(), err
	}
	return buf.Bytes(), nil
}

// ErrWrongKey means the passphrase (or key) given does not open the bundle.
var ErrWrongKey = errors.New("that passphrase (or key) does not open this bundle")

// DamagedError is a bundle that decrypts but is not what its manifest says, or that
// cannot be decrypted because it was changed.
type DamagedError struct{ Reason string }

func (e *DamagedError) Error() string {
	return "the bundle is damaged or was changed after export, so nothing was written: " + e.Reason
}

func damaged(format string, a ...any) error { return &DamagedError{Reason: fmt.Sprintf(format, a...)} }

// Open decrypts a bundle with identities and checks all of it before returning: the
// manifest, then every archive entry (a regular file under files/, with a clean relative
// path inside the layout, at most MaxFileSize, listed once in the manifest with its size
// and SHA-256), and that no listed file is missing. It writes nothing.
func Open(r io.Reader, identities ...age.Identity) (*Bundle, error) {
	dec, err := age.Decrypt(r, identities...)
	if err != nil {
		if strings.Contains(err.Error(), "work factor too large") {
			return nil, damaged("it asks for an scrypt work factor above %d, more than `setup export` ever writes, so it was not made by export", maxWorkFactor)
		}
		var none *age.NoIdentityMatchError
		if errors.As(err, &none) {
			return nil, ErrWrongKey
		}
		return nil, damaged("it is not an age file this setup can read (%v)", err)
	}
	var buf bytes.Buffer
	buf.Grow(MaxArchive + 1 + bytes.MinRead) // as in archive: no outgrown plaintext copy
	_, err = buf.ReadFrom(io.LimitReader(dec, MaxArchive+1))
	plain := buf.Bytes()
	defer clear(plain)
	if err != nil {
		return nil, damaged("its encrypted content does not check out (%v)", err)
	}
	if len(plain) > MaxArchive {
		return nil, damaged("it holds more than %d bytes", MaxArchive)
	}
	b := &Bundle{files: map[string][]byte{}}
	if err := b.readArchive(plain); err != nil {
		b.Wipe()
		return nil, err
	}
	return b, nil
}

func (b *Bundle) readArchive(plain []byte) error {
	src := bytes.NewReader(plain)
	tr := tar.NewReader(src)
	hdr, err := tr.Next()
	if err != nil || hdr.Name != manifestName || !regular(hdr) || hdr.Size > MaxFileSize {
		return damaged("its first entry is not the manifest")
	}
	raw, err := io.ReadAll(io.LimitReader(tr, MaxFileSize))
	if err != nil {
		return damaged("the manifest cannot be read")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b.Manifest); err != nil {
		return damaged("the manifest is not valid (%v)", err)
	}
	if len(bytes.TrimSpace(raw[dec.InputOffset():])) != 0 {
		return damaged("the manifest has bytes after its JSON object")
	}
	if err := checkManifest(&b.Manifest); err != nil {
		return damaged("%v", err)
	}
	want := map[string]Entry{}
	for _, e := range b.Files() {
		want[e.Path] = e
	}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if src.Len() != 0 {
				return damaged("it has %d bytes after the archive's end", src.Len())
			}
			break
		}
		if err != nil {
			return damaged("the archive cannot be read")
		}
		if !regular(hdr) {
			return damaged("entry %q is a %s; a bundle holds regular files only", hdr.Name, kindOf(hdr.Typeflag))
		}
		rel, ok := strings.CutPrefix(hdr.Name, filesPrefix)
		if !ok {
			return damaged("entry %q is not under %s", hdr.Name, filesPrefix)
		}
		if err := checkPath(rel); err != nil {
			return damaged("entry %v", err)
		}
		if hdr.Size < 0 || hdr.Size > MaxFileSize {
			return damaged("entry %s is %d bytes, more than %d", rel, hdr.Size, MaxFileSize)
		}
		e, listed := want[rel]
		if !listed {
			if _, again := b.files[rel]; again {
				return damaged("entry %s appears twice", rel)
			}
			return damaged("entry %s is not in the manifest", rel)
		}
		data := make([]byte, hdr.Size)
		if _, err := io.ReadFull(tr, data); err != nil {
			clear(data)
			return damaged("entry %s is cut short", rel)
		}
		sum := sha256.Sum256(data)
		if int64(len(data)) != e.Size || hex.EncodeToString(sum[:]) != e.SHA256 {
			clear(data)
			return damaged("%s does not match the size and SHA-256 its manifest records", rel)
		}
		b.files[rel] = data
		delete(want, rel)
	}
	for rel := range want {
		return damaged("%s is in the manifest but not in the archive", rel)
	}
	for rel, data := range b.files {
		if identityRE.Match(data) {
			return damaged("%s holds an age identity (a private key); setup never imports one", rel)
		}
	}
	refs, _ := references(envFiles(b.files), b.Manifest.DeployDirs)
	classify(b.Manifest.Entries, refs)
	return nil
}

func regular(h *tar.Header) bool {
	return h.Typeflag == tar.TypeReg || h.Typeflag == '\x00'
}

func kindOf(t byte) string {
	switch t {
	case tar.TypeSymlink:
		return "symlink"
	case tar.TypeLink:
		return "hard link"
	case tar.TypeDir:
		return "directory"
	case tar.TypeChar, tar.TypeBlock:
		return "device"
	case tar.TypeFifo:
		return "named pipe"
	}
	return fmt.Sprintf("entry of type %q", t)
}
