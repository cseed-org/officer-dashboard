package api

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/validate"
)

// Dobby's page is a site of its own that the dashboard shows in a frame. It has no sign-in: it sends
// people to GET /api/dobby/sign-in, which sends them back with a short-lived code, signed here, that
// says who they are. The contract is in docs/integrations.md#dobbys-page and in Dobby's own
// docs/architecture.md. A code is a credential, so it never goes in a log or the audit log.

const (
	dobbySignInPath = "/api/dobby/sign-in"
	// dobbyCodePurpose is signed with the payload, so that no other signature passes for a code.
	dobbyCodePurpose = "dobby-sign-in-v1."
	dobbyCodeLife    = 60 * time.Second // the longest Dobby takes
	// dobbyKeyInfo separates this key from everything else made from the token sealing key.
	dobbyKeyInfo = "cseed-dashboard dobby sign-in key v1"
)

// DobbyPage is Dobby's site and the key that signs people in there.
type DobbyPage struct {
	Origin string // such as https://dobby.example.org
	key    ed25519.PrivateKey
}

// NewDobbyPage reads DOBBY_URL; without one it returns nil and there is no page. The key is derived
// from the token sealing key, which is already made once, backed up and restored with the database.
func NewDobbyPage(address, appURL string, sealingKey []byte) (*DobbyPage, error) {
	if address == "" {
		return nil, nil
	}
	origin, err := dobbyOrigin(address, appURL)
	if err != nil {
		return nil, fmt.Errorf("DOBBY_URL %w", err)
	}
	if len(sealingKey) == 0 {
		return nil, errors.New("DOBBY_URL needs the token sealing key: set TOKEN_SEALING_KEY_FILE (`scripts/setup host --yes` makes the key)")
	}
	seed, err := hkdf.Key(sha256.New, sealingKey, nil, dobbyKeyInfo, ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	return &DobbyPage{Origin: origin, key: ed25519.NewKeyFromSeed(seed)}, nil
}

// dobbyHostRE: the host goes into a Content-Security-Policy, so nothing with a meaning there passes.
var dobbyHostRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

// dobbyOrigin is address as a browser writes an origin, which is what Dobby compares a code's aud with.
func dobbyOrigin(address, appURL string) (string, error) {
	app, err := url.Parse(appURL)
	if err != nil {
		return "", errors.New("can't be checked against APP_URL, which is not a URL")
	}
	u, err := url.Parse(strings.TrimSuffix(address, "/"))
	if err != nil || u.User != nil || u.Path != "" || strings.ContainsAny(address, "?#") {
		return "", errors.New("must be only an address, such as https://dobby.example.org")
	}
	host := strings.ToLower(u.Hostname())
	if !dobbyHostRE.MatchString(host) {
		return "", errors.New("must have a plain host name, such as https://dobby.example.org")
	}
	switch local := func(host string) bool { return host == "localhost" || host == "127.0.0.1" }; {
	case u.Scheme == "https":
	case u.Scheme == "http" && local(host) && app.Scheme == "http" && local(app.Hostname()):
	default:
		return "", errors.New("must start with https:// (http:// only for localhost, while APP_URL is on localhost too)")
	}
	if port := u.Port(); port != "" && port != map[string]string{"https": "443", "http": "80"}[u.Scheme] {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", errors.New("has an invalid port")
		}
		host = net.JoinHostPort(host, port)
	}
	origin := u.Scheme + "://" + host
	if strings.EqualFold(origin, app.Scheme+"://"+app.Host) {
		return "", errors.New("must be Dobby's own address, not the dashboard's")
	}
	return origin, nil
}

// SameSite reports whether Dobby and the dashboard end in the same registrable domain, such as
// example.org. Otherwise the browser sends neither site's cookie from the frame, where people then look
// signed out.
func (d *DobbyPage) SameSite(appURL string) bool {
	page, pageErr := url.Parse(d.Origin)
	app, appErr := url.Parse(appURL)
	return pageErr == nil && appErr == nil && siteOf(page.Hostname()) == siteOf(app.Hostname())
}

// siteOf is host's registrable domain by the list that browsers use: under co.uk or github.io the last
// two labels are not enough. An IP address or a name without one, such as localhost, is a site itself.
func siteOf(host string) string {
	host = strings.ToLower(host)
	if net.ParseIP(host) != nil {
		return host
	}
	if site, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return site
	}
	return host
}

// PublicKey is what checks the codes: the 32 raw bytes in base64url.
func (d *DobbyPage) PublicKey() string {
	return base64.RawURLEncoding.EncodeToString(d.key.Public().(ed25519.PublicKey))
}

// dobbyCode is what a code says.
type dobbyCode struct {
	Aud       string `json:"aud"`
	Iat       int64  `json:"iat"`
	Exp       int64  `json:"exp"`
	Jti       string `json:"jti"`
	State     string `json:"state"`
	DiscordID string `json:"discordId"`
	Admin     bool   `json:"admin"`
}

// sign makes a code of the person's part of it.
func (d *DobbyPage) sign(code dobbyCode, now time.Time) (string, error) {
	code.Aud, code.Jti = d.Origin, auth.RandomToken(16)
	code.Iat = now.Unix()
	code.Exp = code.Iat + int64(dobbyCodeLife/time.Second)
	raw, err := json.Marshal(code)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	signature := ed25519.Sign(d.key, []byte(dobbyCodePurpose+payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// dobbyStateRE: a SHA-256 in base64url.
var dobbyStateRE = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// dobbySignIn vouches for the signed-in officer. Everyone goes back to Dobby, also with an error,
// because the answer opens in the frame, where browsers show nothing of the dashboard's API but a
// redirect. The few refusals that aren't one (a wrong state, an agent, too many requests, a fault)
// are JSON with the API's own headers, which can't be framed.
func (c *Ctx) dobbySignIn() error {
	if c.Agent != "" {
		return forbidden("Signing in to Dobby takes a browser session")
	}
	h := c.W.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	states := c.R.URL.Query()["state"]
	if len(states) != 1 || !dobbyStateRE.MatchString(states[0]) {
		return badRequest("Open Dobby from the dashboard's menu: this link has no valid state")
	}
	answer, err := c.dobbyVouch(states[0])
	if err != nil {
		return err
	}
	answer.Set("state", states[0])
	http.Redirect(c.W, c.R, c.S.cfg.Dobby.Origin+"/sign-in?"+answer.Encode(), http.StatusFound)
	return nil
}

// dobbyVouch is a code or an error for whoever is asking. withAuth read the officer from the
// database for this request, active accounts only, so no answer rests on what was true at sign-in.
func (c *Ctx) dobbyVouch(state string) (url.Values, error) {
	refused := func(reason string) (url.Values, error) { return url.Values{"error": {reason}}, nil }
	if c.User == nil {
		return refused("signed_out")
	}
	q := c.S.db.Read()
	pending, err := onboardingPendingIn(c.Context(), q, c.User.ID)
	if err != nil {
		return nil, err
	}
	if pending {
		return refused("not_officer")
	}
	if !validate.IsDiscordID(c.User.DiscordID) {
		return refused("no_discord")
	}
	permissions, err := q.UserPermissions(c.Context(), c.User)
	if err != nil {
		return nil, err
	}
	code, err := c.S.cfg.Dobby.sign(dobbyCode{State: state, DiscordID: c.User.DiscordID, Admin: slices.Contains(permissions, auth.Admin)}, c.S.now())
	if err != nil {
		return nil, err
	}
	return url.Values{"code": {code}}, nil
}

// dobbySignInKey gives Dobby's setup the public half of the key.
func (c *Ctx) dobbySignInKey() error {
	if err := c.dobbyRead("dobby:read", false); err != nil {
		return err
	}
	writeJSON(c.W, http.StatusOK, map[string]string{"publicKey": c.S.cfg.Dobby.PublicKey()})
	return nil
}
