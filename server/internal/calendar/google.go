package calendar

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrGoogleRevoked means the refresh token no longer works; the officer must reconnect.
var ErrGoogleRevoked = errors.New("google calendar access was revoked; reconnect it in Settings")

// Google is the OAuth 2.0 web-server flow the Drive and org calendar connections share.
type Google struct {
	ClientID, ClientSecret, RedirectURL   string
	AuthURL, TokenURL, APIBase, RevokeURL string // overridable in tests
	HTTP                                  *http.Client
}

// NewGoogle configures the Google OAuth client (GOOGLE_OAUTH_CLIENT_ID / _SECRET). A consent
// sets its own RedirectURL.
func NewGoogle(clientID, secret string) *Google {
	return &Google{
		ClientID: clientID, ClientSecret: secret,
		AuthURL:   "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:  "https://oauth2.googleapis.com/token",
		APIBase:   "https://www.googleapis.com/calendar/v3",
		RevokeURL: "https://oauth2.googleapis.com/revoke",
		HTTP:      &http.Client{Timeout: 10 * time.Second},
	}
}

// Scope asks only to manage events, plus the account email for display.
const Scope = "openid email https://www.googleapis.com/auth/calendar.events"

// ConsentURL starts the flow. access_type=offline and prompt=consent make Google return
// a refresh token every time, so reconnecting always works.
func (g *Google) ConsentURL(state, challenge string) string {
	v := url.Values{
		"client_id": {g.ClientID}, "redirect_uri": {g.RedirectURL}, "response_type": {"code"},
		"scope": {Scope}, "state": {state}, "access_type": {"offline"}, "prompt": {"consent"},
		"include_granted_scopes": {"true"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
	return g.AuthURL + "?" + v.Encode()
}

// Token is a token endpoint answer.
type Token struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	IDToken      string `json:"id_token"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
}

func (g *Google) client() *http.Client {
	if g.HTTP != nil {
		return g.HTTP
	}
	return http.DefaultClient
}

func (g *Google) token(ctx context.Context, form url.Values) (*Token, error) {
	form.Set("client_id", g.ClientID)
	form.Set("client_secret", g.ClientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := g.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("google token: %w", err)
	}
	defer res.Body.Close()
	var t Token
	_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&t)
	if t.Error == "invalid_grant" {
		return nil, ErrGoogleRevoked
	}
	if res.StatusCode/100 != 2 || t.AccessToken == "" {
		return nil, fmt.Errorf("google token: HTTP %d %s", res.StatusCode, t.Error)
	}
	return &t, nil
}

// Exchange trades the callback code for tokens.
func (g *Google) Exchange(ctx context.Context, code, verifier string) (*Token, error) {
	return g.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {g.RedirectURL}, "code_verifier": {verifier}})
}

// Refresh gets a new access token.
func (g *Google) Refresh(ctx context.Context, refreshToken string) (*Token, error) {
	return g.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
}

// Revoke withdraws a grant. Disconnecting or replacing an account calls it best effort, once; the
// personal-sync retire job retries until it succeeds. A token Google no longer knows
// (400 invalid_token) is already revoked, so it counts as success.
func (g *Google) Revoke(ctx context.Context, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.RevokeURL, strings.NewReader(url.Values{"token": {token}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := g.client().Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode/100 == 2 || res.StatusCode == http.StatusBadRequest {
		return nil
	}
	return fmt.Errorf("google revoke: HTTP %d", res.StatusCode)
}

// Account is who a grant belongs to, read from the ID token: Sub is Google's stable,
// never reassigned account id (always present when the openid scope is granted); Email is
// for display and may be missing. The ID token came straight from Google's token endpoint
// over TLS, so the signature check adds nothing here.
type Account struct {
	Sub, Email string
}

// AccountFromIDToken reads the sub and email claims; both are empty when the token is
// absent or malformed.
func AccountFromIDToken(idToken string) Account {
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return Account{}
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Account{}
	}
	var claims struct {
		Sub   string `json:"sub"`
		Email string `json:"email"`
	}
	_ = json.Unmarshal(raw, &claims)
	return Account{Sub: claims.Sub, Email: claims.Email}
}

// EventID is the Google event id the dashboard gives an invite on one calendar: a hex
// digest of the invite UID and the destination, so it is stable across retries and
// restarts. Hex digits are valid base32hex, which events.insert accepts as a client id.
func EventID(uid, destination string) string {
	sum := sha256.Sum256([]byte(uid + "\x00" + destination))
	return hex.EncodeToString(sum[:])
}

// Sealer encrypts OAuth tokens at rest with AES-256-GCM.
//
// An install with a token sealing key (TOKEN_SEALING_KEY_FILE, a host secret that setup
// generates once and never rotates) seals with a key derived from it, so the Google OAuth
// client secret can be replaced or removed without touching stored tokens. Rows sealed
// before that key existed used a key derived from the client secret; a keyed sealer still
// opens those (legacy) and reports the value re-sealed under the sealing key, which the
// caller writes back: rows move over as they are read.
//
// An install without the sealing key seals with the client-secret key, as before.
type Sealer struct {
	aead   cipher.AEAD
	legacy cipher.AEAD // the client-secret key, opened after aead; nil when there is none
	keyed  bool
}

func newAEAD(key [32]byte) cipher.AEAD {
	block, _ := aes.NewCipher(key[:])
	aead, _ := cipher.NewGCM(block)
	return aead
}

func secretAEAD(secret string) cipher.AEAD {
	return newAEAD(sha256.Sum256([]byte("cseed-dashboard google-calendar tokens v1\x00" + secret)))
}

// NewSealer seals with the key derived from the OAuth client secret (no sealing key).
func NewSealer(secret string) *Sealer {
	return &Sealer{aead: secretAEAD(secret)}
}

// SealingKeySize is the length of the token sealing key, in bytes.
const SealingKeySize = 32

// ParseSealingKey reads the token sealing key file's content: 64 hexadecimal digits.
func ParseSealingKey(text string) ([]byte, error) {
	key, err := hex.DecodeString(strings.TrimSpace(text))
	if err != nil || len(key) != SealingKeySize {
		return nil, errors.New("the token sealing key must be 64 hexadecimal digits (32 random bytes)")
	}
	return key, nil
}

// NewKeyedSealer seals with key and also opens values sealed under the key derived from
// clientSecret ("" for none), which Open reports as legacy.
func NewKeyedSealer(key []byte, clientSecret string) *Sealer {
	s := &Sealer{aead: newAEAD(sha256.Sum256(append([]byte("cseed-dashboard google tokens v2\x00"), key...))), keyed: true}
	if clientSecret != "" {
		s.legacy = secretAEAD(clientSecret)
	}
	return s
}

// SealingKeyFingerprint is a check value of a token sealing key: an HMAC of a fixed text
// under the key. It identifies the key without revealing it, so the database can record
// which key its tokens are sealed with.
func SealingKeyFingerprint(key []byte) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("cseed-dashboard token sealing key check v1"))
	return hex.EncodeToString(m.Sum(nil))
}

// Keyed reports whether s seals with a token sealing key (false for nil).
func (s *Sealer) Keyed() bool { return s != nil && s.keyed }

// Seal encrypts plain. A nil sealer (the OAuth client was removed while a request ran)
// returns "", which every reader treats as no token.
func (s *Sealer) Seal(plain string) string {
	if s == nil {
		return ""
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	return base64.RawStdEncoding.EncodeToString(s.aead.Seal(nonce, nonce, []byte(plain), nil))
}

func (s *Sealer) Open(sealed string) (string, error) {
	plain, _, err := s.OpenMigrating(sealed)
	return plain, err
}

// OpenMigrating opens sealed. When a keyed sealer opens it with the legacy client-secret
// key, resealed is the same value sealed under the sealing key, for the caller to store
// in its place; otherwise resealed is "".
func (s *Sealer) OpenMigrating(sealed string) (plain, resealed string, err error) {
	if s == nil {
		return "", "", errors.New("the Google OAuth client is not configured")
	}
	raw, err := base64.RawStdEncoding.DecodeString(sealed)
	if err != nil || len(raw) < s.aead.NonceSize() {
		return "", "", errors.New("sealed token is malformed")
	}
	n := s.aead.NonceSize()
	if out, err := s.aead.Open(nil, raw[:n], raw[n:], nil); err == nil {
		return string(out), "", nil
	}
	if s.legacy != nil {
		if out, err := s.legacy.Open(nil, raw[:n], raw[n:], nil); err == nil {
			return string(out), s.Seal(string(out)), nil
		}
	}
	return "", "", ErrGoogleRevoked
}

// Reseal returns sealed under the sealing key. changed is true when it was sealed under
// the legacy key; ok is false when no key this sealer knows opens it. An empty value is
// ok and unchanged.
func (s *Sealer) Reseal(sealed string) (out string, changed, ok bool) {
	if sealed == "" {
		return sealed, false, true
	}
	_, resealed, err := s.OpenMigrating(sealed)
	switch {
	case err != nil:
		return sealed, false, false
	case resealed != "":
		return resealed, true, true
	}
	return sealed, false, true
}
