// Package kit is the recovery kit `dashboard setup kit` shows the admin: the backup age
// key, and everything else a restore on a new machine needs, with where each item lives.
//
// The private key is the one thing setup can never show again. This package makes it in
// memory only (NewKey), reads back the copy the admin saved with age's own parser
// (CheckTyped), and proves that copy opens what is encrypted to the recipient about to be
// written (Prove). For a recipient made elsewhere it builds a check the admin runs on the
// workstation that holds the key (NewChallenge). Nothing here writes a file, reads the
// environment or logs.
package kit

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
)

// SecretKeyPrefix starts every age X25519 private key ("AGE-SECRET-KEY-1…"). With the 58
// bech32 characters after it, a key is KeyLength characters on one line.
const (
	SecretKeyPrefix = "AGE-SECRET-KEY-"
	KeyLength       = len("AGE-SECRET-KEY-1") + 58
)

// The bracketed-paste markers a terminal sends around a paste (xterm's mode 2004).
const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

var recipientShape = regexp.MustCompile(`^age1[qpzry9x8gf2tvdw0s3jn54khce6mua7l]{58}$`)

// Backups use classic X25519 keys only. age-keygen gained -pq in age 1.3 (off by default)
// and turned it on by default in age 1.4, so a key made with plain age-keygen on 1.4 or
// later is post-quantum (age1pq1…, AGE-SECRET-KEY-PQ-1…) and does not work here.
const (
	// KeygenFix says how to make a key backups can use, on any age version.
	KeygenFix = "make the key with `age-keygen -pq=false -o dashboard.agekey` (on age 1.3 or older, plain `age-keygen -o dashboard.agekey` makes the same kind)"

	postQuantumRecipientPrefix = "age1pq1"
	postQuantumSecretPrefix    = "AGE-SECRET-KEY-PQ-1"
)

// ErrPostQuantumRecipient refuses an age1pq1… recipient and names the fix.
var ErrPostQuantumRecipient = errors.New("that is a post-quantum age recipient (age1pq1…), which dashboard backups do not use: they take only a classic age1… recipient. age 1.4 and later make post-quantum keys unless told not to: " + KeygenFix + ", then pass the age1… recipient it prints")

// IsPostQuantumRecipient reports whether s is shaped like an age post-quantum recipient.
func IsPostQuantumRecipient(s string) bool {
	return strings.HasPrefix(strings.ToLower(s), postQuantumRecipientPrefix)
}

// Key is an age X25519 identity made in this process. It is never written anywhere by
// this package; the caller shows Private() once and then lets the Key go.
type Key struct {
	id *age.X25519Identity
}

// NewKey makes a new identity from crypto/rand.
func NewKey() (*Key, error) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, errors.New("making the age key failed")
	}
	return &Key{id: id}, nil
}

// Private is the private key, AGE-SECRET-KEY-1…: what an age identity file holds.
func (k *Key) Private() string { return k.id.String() }

// Recipient is the public recipient, age1…, which BACKUP_AGE_RECIPIENT holds.
func (k *Key) Recipient() string { return k.id.Recipient().String() }

// LooksPrivate reports whether s holds an age private key, so callers can refuse it
// without repeating it.
func LooksPrivate(s string) bool {
	return strings.Contains(strings.ToUpper(s), SecretKeyPrefix)
}

// CheckTyped reads back the line the admin pasted or typed from the file they saved, and
// returns the identity it holds when, and only when, age itself would read that line as
// a key file and the key opens recipient (review F-1 of #133). Only a trailing newline is
// removed: no trimming and no case folding, because a saved copy with a leading space or
// in lower case is exactly what `age -d -i` refuses on restore day.
//
// Its errors say what is wrong with the copy in words the admin can act on, and never
// quote any part of what was typed.
func CheckTyped(typed []byte, recipient string) (*age.X25519Identity, error) {
	s := string(typed)
	s = strings.TrimSuffix(s, "\n")
	s = strings.TrimSuffix(s, "\r")
	// A terminal in bracketed-paste mode wraps a paste in ESC[200~ … ESC[201~. Exactly those
	// two markers are dropped, the end one only after the start one; when the saved file's
	// newline was pasted too, the read stops before the end marker (review N2-1 of #133).
	if rest, ok := strings.CutPrefix(s, pasteStart); ok {
		s = strings.TrimSuffix(strings.TrimSuffix(rest, pasteEnd), "\r")
	}
	upper := strings.ToUpper(s)
	switch {
	case s == "":
		return nil, errors.New("nothing was entered")
	case strings.TrimLeft(s, " \t") != s:
		return nil, errors.New("the line starts with spaces or tabs. age reads a key only at the very start of a line: remove them from your saved file, then save it again")
	case strings.TrimRight(s, " \t") != s:
		return nil, errors.New("the line ends with spaces or tabs. age refuses a key with anything after it: remove them from your saved file, then save it again")
	case strings.ContainsAny(s, " \t\r\n"):
		return nil, errors.New("the key has a space or a line break inside it. It must be one unbroken line")
	case strings.HasPrefix(upper, postQuantumSecretPrefix):
		return nil, errors.New("that is a post-quantum age key (AGE-SECRET-KEY-PQ-1…), not the one shown, and dashboard backups use only classic keys. Paste the key shown above. For a key made on another computer, " + KeygenFix)
	case s != upper && strings.HasPrefix(upper, "AGE-SECRET-KEY-1"):
		return nil, errors.New("the key is not all in capital letters. age reads only the capital-letter form: save it exactly as it was shown")
	case !strings.HasPrefix(s, "AGE-SECRET-KEY-1") && len(s) == KeyLength-len(SecretKeyPrefix):
		return nil, errors.New("only part of the key was saved: it must start with AGE-SECRET-KEY-1. A double-click may select only the part after the last dash; select the whole line")
	case !strings.HasPrefix(s, "AGE-SECRET-KEY-1"):
		return nil, errors.New("that is not an age private key: it must start with AGE-SECRET-KEY-1")
	case len(s) < KeyLength:
		return nil, fmt.Errorf("the key is cut short (%d of %d characters). The line may have wrapped or been cut when it was copied: it must be one line", len(s), KeyLength)
	case len(s) > KeyLength:
		return nil, fmt.Errorf("the line is longer than a key (%d characters, a key has %d): it must hold the key and nothing else", len(s), KeyLength)
	}
	id, err := age.ParseX25519Identity(s)
	if err != nil {
		return nil, errors.New("age cannot read the key: a character is wrong (its checksum does not match). Copy it again, by selecting the whole line")
	}
	if id.Recipient().String() != recipient {
		return nil, errors.New("that is a valid age key, but not the one shown: it does not open these backups")
	}
	return id, nil
}

// CheckRecipient checks that s is an age X25519 recipient that age itself accepts.
// Its errors never quote s.
func CheckRecipient(s string) error {
	if LooksPrivate(s) {
		return errors.New("that is an age private key, not a recipient: never pass a private key to setup")
	}
	if IsPostQuantumRecipient(s) {
		return ErrPostQuantumRecipient
	}
	if !recipientShape.MatchString(s) {
		return errors.New("an age recipient is age1 followed by 58 lower-case characters (the public key age-keygen prints)")
	}
	if _, err := age.ParseX25519Recipient(s); err != nil {
		return errors.New("age does not accept that recipient (its checksum is wrong): copy it again")
	}
	return nil
}

// Prove encrypts a random value to recipient, parsed from its text exactly as it will be
// written, and decrypts it with id (the identity read back from what the admin saved).
// Only a recipient that id opens passes.
func Prove(recipient string, id age.Identity) error {
	r, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return errors.New("the recipient does not parse")
	}
	want := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, want); err != nil {
		return errors.New("making the test value failed")
	}
	var sealed bytes.Buffer
	w, err := age.Encrypt(&sealed, r)
	if err == nil {
		_, err = w.Write(want)
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		return errors.New("encrypting the test value failed")
	}
	out, err := age.Decrypt(&sealed, id)
	if err != nil {
		return errors.New("the key does not open what is encrypted to the recipient")
	}
	got, err := io.ReadAll(out)
	if err != nil || !bytes.Equal(got, want) {
		return errors.New("the key does not open what is encrypted to the recipient")
	}
	return nil
}

// Challenge is a check for a recipient made elsewhere: a random code encrypted to it. Only
// the matching private key decrypts the code, so the admin typing it back proves the
// recipient is theirs.
type Challenge struct {
	code string
	// Armored is the age file, ASCII-armored ("-----BEGIN AGE ENCRYPTED FILE-----"), which
	// `age -d -i <key file>` reads pasted on standard input on Linux, macOS and Windows
	// alike (review F-6 of #133).
	Armored string
}

// CodeAlphabet is what a check code is made of: 32 symbols, so a random byte maps to one
// uniformly; no 0/O or 1/I.
const CodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// CodeLength is the length of a check code (50 bits).
const CodeLength = 10

// NewChallenge encrypts a new random code to recipient. random is crypto/rand when nil.
func NewChallenge(recipient string, random io.Reader) (*Challenge, error) {
	r, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return nil, errors.New("the recipient does not parse")
	}
	if random == nil {
		random = rand.Reader
	}
	raw := make([]byte, CodeLength)
	if _, err := io.ReadFull(random, raw); err != nil {
		return nil, errors.New("making the check code failed")
	}
	code := make([]byte, len(raw))
	for i, b := range raw {
		code[i] = CodeAlphabet[int(b)%len(CodeAlphabet)]
	}
	var sealed bytes.Buffer
	a := armor.NewWriter(&sealed)
	w, err := age.Encrypt(a, r)
	if err == nil {
		_, err = w.Write(code)
	}
	if err == nil {
		err = w.Close()
	}
	if err == nil {
		err = a.Close()
	}
	if err != nil {
		return nil, errors.New("encrypting the check code failed")
	}
	return &Challenge{code: string(code), Armored: strings.TrimRight(sealed.String(), "\n")}, nil
}

// Matches reports whether typed is the code (case and surrounding blanks ignored: the code
// is not a secret, only proof).
func (c *Challenge) Matches(typed string) bool {
	got := strings.ToUpper(strings.TrimSpace(typed))
	return subtle.ConstantTimeCompare([]byte(got), []byte(c.code)) == 1
}
