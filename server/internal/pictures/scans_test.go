package pictures

import (
	"bytes"
	"errors"
	"testing"
)

func TestAJPGWithTooManyScansIsRefused(t *testing.T) {
	one := progressive(8)
	at := bytes.Index(one, []byte{0xff, 0xda})
	scans := func(n int) []byte {
		b := append(bytes.Clone(one[:at]), bytes.Repeat(one[at:len(one)-2], n)...)
		return append(b, 0xff, 0xd9)
	}
	if _, err := Photo("image/jpeg", scans(100), 1920); err != nil {
		t.Errorf("100 scans: %v", err)
	}
	if _, err := Photo("image/jpeg", scans(101), 1920); !errors.Is(err, errUnread) {
		t.Errorf("101 scans: %v", err)
	}
}
