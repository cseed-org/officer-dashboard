package plus

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Luma signs each webhook delivery (https://help.luma.com/p/webhooks): the
// Webhook-Signature header is "t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<body>">",
// keyed with the webhook's whsec_ secret.

// SignatureHeader is the header that carries the signature.
const SignatureHeader = "Webhook-Signature"

// MaxSkew is how far a signed timestamp may be from now; older deliveries are replays.
const MaxSkew = 5 * time.Minute

// ErrSignature is any signature that does not verify.
var ErrSignature = errors.New("the webhook signature does not verify")

// Verify checks a delivery's signature and timestamp and returns the signed time.
func Verify(secret, header string, body []byte, now time.Time) (time.Time, error) {
	if secret == "" {
		return time.Time{}, ErrSignature
	}
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(sigs) == 0 {
		return time.Time{}, ErrSignature
	}
	at := time.Unix(sec, 0)
	if d := now.Sub(at); d > MaxSkew || d < -MaxSkew {
		return time.Time{}, ErrSignature
	}
	want := []byte(sign(secret, ts, body))
	for _, s := range sigs {
		if hmac.Equal([]byte(s), want) {
			return at, nil
		}
	}
	return time.Time{}, ErrSignature
}

// Sign makes the header value Luma would send (for tests and the mock server).
func Sign(secret string, at time.Time, body []byte) string {
	ts := strconv.FormatInt(at.Unix(), 10)
	return "t=" + ts + ",v1=" + sign(secret, ts, body)
}

func sign(secret, ts string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "."))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}
