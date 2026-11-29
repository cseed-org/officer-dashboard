// Package kit is the recovery kit `dashboard setup kit` shows the admin: the backup age
// key, and everything else a restore on a new machine needs, with where each item lives.
//
// The private key is the one thing setup can never show again. This package makes it in
// memory only (NewKey), proves it opens what is encrypted to its recipient (Prove), and
// checks the admin's typed answer (ConfirmsTail). For a recipient made elsewhere it builds
// a check the admin runs on the workstation that holds the key (NewChallenge). Nothing
// here writes a file, reads the environment or logs.
package kit

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"filippo.io/age"
)

// TailLength is how many closing characters of the private key the admin types back.
const TailLength = 8

// SecretKeyPrefix starts every age X25519 private key ("AGE-SECRET-KEY-1…").
const SecretKeyPrefix = "AGE-SECRET-KEY-"

var recipientShape = regexp.MustCompile(`^age1[qpzry9x8gf2tvdw0s3jn54khce6mua7l]{58}$`)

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

// ConfirmsTail reports whether typed is the last TailLength characters of the private
// key. Bech32 is case-insensitive, so case is ignored; surrounding blanks are dropped.
func ConfirmsTail(k *Key, typed string) bool {
	p := k.Private()
	want := strings.ToUpper(p[len(p)-TailLength:])
	got := strings.ToUpper(strings.TrimSpace(typed))
	return len(got) == TailLength && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// LooksPrivate reports whether s holds an age private key, so callers can refuse it
// without repeating it.
func LooksPrivate(s string) bool {
	return strings.Contains(strings.ToUpper(s), SecretKeyPrefix)
}

// CheckRecipient checks that s is an age X25519 recipient that age itself accepts.
// Its errors never quote s.
func CheckRecipient(s string) error {
	if LooksPrivate(s) {
		return errors.New("that is an age private key, not a recipient: never pass a private key to setup")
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
// written, and decrypts it with k. Only a recipient that k opens passes.
func Prove(recipient string, k *Key) error {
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
	if err != nil {
		return errors.New("encrypting the test value failed")
	}
	if _, err := w.Write(want); err != nil {
		return errors.New("encrypting the test value failed")
	}
	if err := w.Close(); err != nil {
		return errors.New("encrypting the test value failed")
	}
	out, err := age.Decrypt(&sealed, k.id)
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
	code       string
	Ciphertext string // the age file, base64 on one line
}

const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no 0/O, 1/I

// NewChallenge encrypts a new 10-character code to recipient.
func NewChallenge(recipient string, random io.Reader) (*Challenge, error) {
	r, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return nil, errors.New("the recipient does not parse")
	}
	if random == nil {
		random = rand.Reader
	}
	raw := make([]byte, 10)
	if _, err := io.ReadFull(random, raw); err != nil {
		return nil, errors.New("making the check code failed")
	}
	code := make([]byte, len(raw))
	for i, b := range raw {
		code[i] = codeAlphabet[int(b)%len(codeAlphabet)]
	}
	var sealed bytes.Buffer
	w, err := age.Encrypt(&sealed, r)
	if err == nil {
		_, err = w.Write(code)
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		return nil, errors.New("encrypting the check code failed")
	}
	return &Challenge{code: string(code), Ciphertext: base64.StdEncoding.EncodeToString(sealed.Bytes())}, nil
}

// Command is the one line the admin runs where the private key is, with keyFile standing
// for the path of their age identity file. It prints the code.
func (c *Challenge) Command(keyFile string) string {
	return fmt.Sprintf("echo %s | base64 -d | age -d -i %s; echo", c.Ciphertext, keyFile)
}

// Matches reports whether typed is the code (case and surrounding blanks ignored).
func (c *Challenge) Matches(typed string) bool {
	got := strings.ToUpper(strings.TrimSpace(typed))
	return subtle.ConstantTimeCompare([]byte(got), []byte(c.code)) == 1
}
