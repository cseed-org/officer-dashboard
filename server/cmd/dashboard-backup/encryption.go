//go:build linux

package main

import (
	"compress/gzip"
	"io"
	"os"

	"filippo.io/age"

	"officerdashboard/internal/setup/kit"
)

type cancelReader struct{ io.Reader }

func (r cancelReader) Read(p []byte) (int, error) {
	if err := operationContext.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// recipientSet reports whether BACKUP_AGE_RECIPIENT holds a recipient age accepts: the
// template placeholder (age1...) and an empty value do not (review F-6 of #134).
func recipientSet() bool {
	_, err := age.ParseX25519Recipient(setting("BACKUP_AGE_RECIPIENT")) //nolint:staticcheck // backups refuse post-quantum recipients
	return err == nil
}

func encrypt(source, target string) error {
	recipient, err := age.ParseX25519Recipient(setting("BACKUP_AGE_RECIPIENT")) //nolint:staticcheck // backups refuse post-quantum recipients
	if err != nil && kit.IsPostQuantumRecipient(setting("BACKUP_AGE_RECIPIENT")) {
		return diagnostic("BACKUP_AGE_RECIPIENT is a post-quantum age1pq1… recipient, which backups do not use (age 1.4 and later make these by default): " +
			kit.KeygenFix + " on the recovery workstation, then put its age1… recipient in backup.env")
	}
	if err != nil {
		return diagnostic("invalid public age recipient")
	}
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	sealed, err := age.Encrypt(out, recipient)
	if err != nil {
		return err
	}
	zipped := gzip.NewWriter(sealed)
	if _, err = io.Copy(zipped, cancelReader{src}); err != nil {
		return err
	}
	if err = zipped.Close(); err != nil {
		return err
	}
	if err = sealed.Close(); err != nil {
		return err
	}
	return out.Sync()
}
