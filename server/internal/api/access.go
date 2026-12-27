package api

// Optional defense in depth behind Cloudflare Access. Application sessions and
// bearer authorization remain mandatory; an Access identity never becomes a user. The one
// thing taken from a verified assertion is the email the person signed in with, which
// fills an account's empty sign-in email (access_capture.go); it never signs anyone in.
//
// CLOUDFLARE_ACCESS_MODE chooses what a refusal does: enforce (the default) answers 401,
// report logs it exactly as enforce would and lets the request through, so verification can
// be turned on without risking an outage, and off builds no verifier at all.
import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/lumasync"
	"officerdashboard/internal/validate"
)

// AccessVerifier verifies only RS256 JWTs issued by the configured Access team.
// Signing keys come from a fixed HTTPS endpoint, never from a token's jku/x5u.
type AccessVerifier struct {
	domain, issuer, audience, serviceAudience string
	// client only carries the Transport (tests swap it). The fetch policy (5 s timeout,
	// no redirects) lives in cloudflare.FetchAccessSigningKeys; setting Timeout or
	// CheckRedirect here has no effect.
	client *http.Client
	// refreshing is held while the keys are read, so one request reads them at a time; mu only
	// guards the fields below.
	refreshing sync.Mutex
	mu         sync.Mutex
	keys       map[string]*rsa.PublicKey
	fetched    time.Time
	nextFetch  time.Time
	refusals   refusalLog
	// mode is enforce or report (CLOUDFLARE_ACCESS_MODE); off never makes a verifier.
	mode cloudflare.AccessMode
}

// accessClockLeeway is how far the host clock may differ from Cloudflare's before a token
// counts as expired or not yet valid. Cloudflare stamps iat and nbf with its own clock, in
// whole seconds; with no leeway a host a fraction of a second behind refuses fresh tokens.
const accessClockLeeway = time.Minute

// accessKeyStaleLimit is how long keys read earlier keep verifying while the key endpoint
// cannot be read. Cloudflare keeps a rotated-out key valid for 7 days, so a recent copy of
// the set is still the team's; a key endpoint that is briefly unreachable must not turn
// into refusing everyone.
const accessKeyStaleLimit = 24 * time.Hour

// Why an assertion was refused. Exactly one is logged per refusal (rate-limited, see
// refusalLog). The token, its signature and its claims other than iss and aud never are.
const (
	refusedMissing     = "missing_assertion"
	refusedKeys        = "keys_unavailable"
	refusedSignature   = "bad_signature"
	refusedAudience    = "wrong_audience"
	refusedIssuer      = "wrong_issuer"
	refusedExpired     = "expired"
	refusedNotYetValid = "not_yet_valid"
	refusedMalformed   = "malformed"
)

// accessRefusal is verify's error: the reason, and the token's iss and aud values when it
// could be decoded. Those two are public identifiers (the team URL and application tags),
// kept so the log can say which application the token was for.
type accessRefusal struct {
	reason string
	iss    string
	aud    []string
}

func (r *accessRefusal) Error() string { return "invalid Access assertion: " + r.reason }

func NewAccessVerifier(domain, audience, serviceAudience string) (*AccessVerifier, error) {
	if domain == "" && audience == "" && serviceAudience == "" {
		return nil, nil
	}
	audience, serviceAudience = normalAudience(audience), normalAudience(serviceAudience)
	if !cloudflare.ValidAccessTeamDomain(domain) || audience == "" || serviceAudience == "" || audience == serviceAudience {
		return nil, errors.New("CLOUDFLARE_ACCESS_TEAM_DOMAIN must be a team.cloudflareaccess.com hostname and CLOUDFLARE_ACCESS_AUD and CLOUDFLARE_ACCESS_SERVICE_AUD must be different application audiences")
	}
	return &AccessVerifier{domain: domain, issuer: "https://" + domain, audience: audience, serviceAudience: serviceAudience,
		client: &http.Client{}, mode: cloudflare.AccessEnforce}, nil
}

// NewAccessVerifierMode is NewAccessVerifier under CLOUDFLARE_ACCESS_MODE. Off gives no
// verifier whatever the three settings say, and checks none of them, so settings written
// back by `scripts/setup apply` cannot turn verification on. Report gives a verifier that
// logs refusals but never refuses (withAccess). Enforce, or an empty mode, is
// NewAccessVerifier.
func NewAccessVerifierMode(mode cloudflare.AccessMode, domain, audience, serviceAudience string) (*AccessVerifier, error) {
	if mode == "" {
		mode = cloudflare.AccessEnforce // unset means enforce, as in cloudflare.ParseAccessMode
	}
	switch mode {
	case cloudflare.AccessOff:
		return nil, nil
	case cloudflare.AccessEnforce, cloudflare.AccessReport:
	default:
		return nil, errors.New("unknown Cloudflare Access mode " + string(mode))
	}
	v, err := NewAccessVerifier(domain, audience, serviceAudience)
	if v != nil {
		v.mode = mode
	}
	return v, err
}

// Mode is what the verifier does with a refused assertion: enforce (401) or report (log
// and let through). A nil verifier is off.
func (v *AccessVerifier) Mode() cloudflare.AccessMode {
	if v == nil {
		return cloudflare.AccessOff
	}
	return v.mode
}

// Enforcing reports whether a request without a valid assertion is refused. Only then can
// the rest of the server rely on every browser request carrying a verified email; in report
// mode a request may arrive with none, so it is treated as if verification were off.
func (v *AccessVerifier) Enforcing() bool { return v != nil && v.mode != cloudflare.AccessReport }

func (v *AccessVerifier) key(ctx context.Context, kid string, now time.Time, log *slog.Logger) *rsa.PublicKey {
	// cached is what an earlier read says, while it is recent enough to trust, and whether that
	// is the answer without a new read.
	cached := func() (key *rsa.PublicKey, final bool) {
		v.mu.Lock()
		defer v.mu.Unlock()
		age := now.Sub(v.fetched)
		if age < accessKeyStaleLimit {
			key = v.keys[kid]
		}
		// Unknown key IDs cannot turn requests into an unbounded JWKS fetch flood.
		return key, key != nil && age < time.Hour || now.Before(v.nextFetch)
	}
	key, final := cached()
	if final {
		return key
	}
	// With an earlier key, go on with it while another request reads the keys; without one, wait.
	if key == nil {
		v.refreshing.Lock()
	} else if !v.refreshing.TryLock() {
		return key
	}
	defer v.refreshing.Unlock()
	if key, final = cached(); final {
		return key
	}
	keys, err := cloudflare.FetchAccessSigningKeys(ctx, v.domain, v.client)
	v.mu.Lock()
	defer v.mu.Unlock()
	if err != nil {
		// A disconnected caller must not put the verifier in cooldown.
		if ctx.Err() == nil {
			v.nextFetch = now.Add(5 * time.Second)
			log.Warn("Cloudflare Access signing key refresh failed", "reason", err.Error())
		}
		return key
	}
	v.nextFetch = now.Add(time.Minute)
	v.keys, v.fetched = keys, now
	return keys[kid]
}

// keysLoaded reports whether a key set has ever been read, for the refusal log.
func (v *AccessVerifier) keysLoaded() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.keys) > 0
}

// accessIdentity is what a verified Access assertion says about who signed in. Email is the
// address Cloudflare sent the one-time code to; it is empty for a service token, whose
// assertion carries a common_name and an empty sub instead of a person.
type accessIdentity struct {
	Email string
	// ASCII: the email was ASCII as it came. Lowering turns a few other letters into ASCII ones.
	ASCII bool
	// Tolerated names each check this token passed only by a tolerance 0.18.0 did not
	// have (clock_skew, issuer_spelling, audience_case), for the log: on re-enabling,
	// it says which of them production needed.
	Tolerated []string
}

// verify checks token against audience. A refusal is an *accessRefusal naming the reason.
// The cheap checks (shape, issuer, audience, times) come before the key lookup, so a token
// for another team or application never causes a key fetch.
func (v *AccessVerifier) verify(ctx context.Context, token, audience string, now time.Time, log *slog.Logger) (identity accessIdentity, _ error) {
	refuse := func(reason string) (accessIdentity, error) { return identity, &accessRefusal{reason: reason} }
	if token == "" {
		return refuse(refusedMissing)
	}
	if len(token) > 16<<10 {
		return refuse(refusedMalformed)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return refuse(refusedMalformed)
	}
	decode := func(s string, out any) error {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, out)
	}
	var header struct {
		Alg, Kid string
		Crit     []string
	}
	if decode(parts[0], &header) != nil || header.Alg != "RS256" || header.Kid == "" || len(header.Crit) > 0 {
		return refuse(refusedMalformed)
	}
	var claims struct {
		Iss string
		Aud json.RawMessage
		Exp int64
		Nbf int64
		Iat int64
		// Email and Sub name the person on an identity sign-in; a service token has neither.
		Email      string
		Sub        string
		CommonName string `json:"common_name"`
	}
	if decode(parts[1], &claims) != nil {
		return refuse(refusedMalformed)
	}
	// Cloudflare sends aud as an array of application tags; a single string is read too.
	var audiences []string
	if json.Unmarshal(claims.Aud, &audiences) != nil {
		var aud string
		if json.Unmarshal(claims.Aud, &aud) != nil {
			return refuse(refusedMalformed)
		}
		audiences = []string{aud}
	}
	refused := func(reason string) (accessIdentity, error) {
		return identity, &accessRefusal{reason: reason, iss: claims.Iss, aud: audiences}
	}
	if normalIssuer(claims.Iss) != v.issuer {
		return refused(refusedIssuer)
	}
	match, exact := false, false
	for _, aud := range audiences {
		if normalAudience(aud) == audience {
			match, exact = true, exact || aud == audience
		}
	}
	if !match {
		return refused(refusedAudience)
	}
	leeway := int64(accessClockLeeway / time.Second)
	if claims.Exp == 0 || claims.Exp+leeway <= now.Unix() {
		return refused(refusedExpired)
	}
	if claims.Nbf > now.Unix()+leeway || claims.Iat > now.Unix()+leeway {
		return refused(refusedNotYetValid)
	}
	key := v.key(ctx, header.Kid, now, log)
	if key == nil {
		return refused(refusedKeys)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return refused(refusedMalformed)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) != nil {
		return refused(refusedSignature)
	}
	// Only now, with the signature checked, is any claim believed. A service token's
	// assertion (common_name set, sub empty) never yields a person's email.
	if claims.Sub != "" && claims.CommonName == "" {
		if email := strings.ToLower(strings.TrimSpace(claims.Email)); len(email) <= 254 && validate.IsEmail(email) {
			identity.Email = email
			identity.ASCII = !strings.ContainsFunc(claims.Email, func(r rune) bool { return r > unicode.MaxASCII })
		}
	}
	if claims.Exp <= now.Unix() || claims.Nbf > now.Unix() || claims.Iat > now.Unix() {
		identity.Tolerated = append(identity.Tolerated, "clock_skew")
	}
	if claims.Iss != v.issuer {
		identity.Tolerated = append(identity.Tolerated, "issuer_spelling")
	}
	if !exact {
		identity.Tolerated = append(identity.Tolerated, "audience_case")
	}
	return identity, nil
}

// normalIssuer reads the token's iss as Cloudflare may spell it: any case, with or
// without a trailing slash. The scheme must still be https.
func normalIssuer(iss string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(iss)), "/")
}

// normalAudience compares application tags (hex) in any case and without stray spaces.
func normalAudience(aud string) string { return strings.ToLower(strings.TrimSpace(aud)) }

// Access bypasses match the agent paths in docs/deploy/cloudflare.md. Health is
// also exempt for the local container probe. Prefix lookalikes are never exempt.
func accessBypass(path string) bool {
	p := strings.TrimSuffix(path, "/")
	switch p {
	case "/api/health", orgHookPath, lumasync.HookPath, "/robots.txt", "/mcp", "/oauth/register", "/oauth/token", "/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp":
		return true
	}
	return false
}

// serviceRoot is the service application path root that path is or is below, not a lookalike's; "" for others.
func serviceRoot(path string) string {
	for _, root := range []string{"/api/ingest", "/api/bot", "/api/agent"} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return root
		}
	}
	return ""
}

func (v *AccessVerifier) audienceForPath(path string) string {
	if serviceRoot(path) != "" {
		return v.serviceAudience
	}
	return v.audience
}

// accessAssertion is the token Cloudflare Access put on the request: the
// Cf-Access-Jwt-Assertion header, which Cloudflare adds to every request it lets through,
// else the CF_Authorization cookie, which carries the same token on browser requests. Both
// go through the same signature, issuer, audience and time checks.
func accessAssertion(r *http.Request) (token, source string) {
	if t := strings.TrimSpace(r.Header.Get("Cf-Access-Jwt-Assertion")); t != "" {
		return t, "header"
	}
	if ck, err := r.Cookie("CF_Authorization"); err == nil && ck.Value != "" {
		return ck.Value, "cookie"
	}
	return "", "none"
}

func (s *Server) withAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if v := s.cfg.Access; v != nil && !accessBypass(r.URL.Path) {
			audience := v.audienceForPath(r.URL.Path)
			token, source := accessAssertion(r)
			who, err := v.verify(r.Context(), token, audience, s.now(), s.log)
			if err != nil {
				v.logRefusal(s.log, s.now(), r.URL.Path, source, audience, err)
				if v.mode == cloudflare.AccessReport {
					// Report mode: the refusal is logged and the request goes on as if
					// verification were off. No email is taken from a refused assertion.
					next.ServeHTTP(w, r)
					return
				}
				w.Header().Set("Cache-Control", "no-store")
				writeError(w, fail(401, "unauthenticated", "Cloudflare Access authentication required"))
				return
			}
			if source == "cookie" {
				who.Tolerated = append(who.Tolerated, "cookie_only")
			}
			if len(who.Tolerated) > 0 {
				v.logTolerated(s.log, s.now(), r.URL.Path, audience, who.Tolerated)
			}
			// The email a person signed in to Cloudflare with, for capture (access_capture.go).
			// Only the site application's assertions carry one: the service paths never do.
			// In report mode too: the assertion was verified, so its email is as good.
			if audience == v.audience && who.Email != "" {
				r = r.WithContext(context.WithValue(r.Context(), accessEmailKey{}, who.Email))
				if who.ASCII {
					r = r.WithContext(context.WithValue(r.Context(), accessASCIIEmailKey{}, who.Email))
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// refusalLogEvery is the most often one line is written for the same reason and
// application; refusals in between are counted into the next line's "suppressed".
const refusalLogEvery = 10 * time.Second

// refusalLog rate-limits the refusal log line per (reason, application).
type refusalLog struct {
	mu   sync.Mutex
	last map[string]time.Time
	held map[string]int
}

// allow reports whether a line for key may be written now, and how many were held back
// since the last one.
func (l *refusalLog) allow(key string, now time.Time) (suppressed int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		l.last, l.held = map[string]time.Time{}, map[string]int{}
	}
	if last, seen := l.last[key]; seen && now.Sub(last) >= 0 && now.Sub(last) < refusalLogEvery {
		l.held[key]++
		return 0, false
	}
	suppressed = l.held[key]
	l.last[key], l.held[key] = now, 0
	return suppressed, true
}

// logTolerated writes one rate-limited line when an assertion passed only by a tolerance
// 0.18.0 lacked (it refused such a token): which tolerances, for which application and
// path. It carries no claim values at all.
func (v *AccessVerifier) logTolerated(log *slog.Logger, now time.Time, path, audience string, tolerated []string) {
	app := "site"
	if audience == v.serviceAudience {
		app = "services"
	}
	kinds := strings.Join(tolerated, ",")
	suppressed, ok := v.refusals.allow("tolerated/"+kinds+"/"+app, now)
	if !ok {
		return
	}
	log.Warn("Cloudflare Access assertion accepted only by a tolerance 0.18.0 lacked", "tolerated", kinds, "app", app,
		"path", logSafe(path, 120), "suppressed", suppressed, "mode", string(v.Mode()))
}

// logRefusal writes one sanitized line saying why an assertion was refused: the reason
// code, which application's audience was required (site or services, and its tag), where
// the token came from (header, cookie or none), whether signing keys have been read, and
// the token's own iss and aud values when it had any, and the mode (in report mode the
// request was let through regardless). Never the token or other claims.
func (v *AccessVerifier) logRefusal(log *slog.Logger, now time.Time, path, source, audience string, err error) {
	var r *accessRefusal
	if !errors.As(err, &r) {
		r = &accessRefusal{reason: refusedMalformed}
	}
	app := "site"
	if audience == v.serviceAudience {
		app = "services"
	}
	suppressed, ok := v.refusals.allow(r.reason+"/"+app, now)
	if !ok {
		return
	}

	attrs := []any{"reason", r.reason, "app", app, "expected_aud", audience, "expected_iss", v.issuer,
		"path", logSafe(path, 120), "source", source, "keys_loaded", v.keysLoaded(), "suppressed", suppressed, "mode", string(v.Mode())}
	if r.iss != "" || len(r.aud) > 0 {
		auds := make([]string, 0, 4)
		for i, a := range r.aud {
			if i == 4 {
				auds = append(auds, "...")
				break
			}
			auds = append(auds, logSafe(a, 80))
		}
		attrs = append(attrs, "token_iss", logSafe(r.iss, 120), "token_aud", strings.Join(auds, ","))
	}
	log.Warn("Cloudflare Access assertion refused", attrs...)
}

// logSafe keeps only characters an application tag, team URL or path is made of, and caps
// the length: a refused token's iss and aud are unverified and chosen by whoever sent it.
func logSafe(s string, max int) string {
	var b strings.Builder
	for _, c := range s {
		if b.Len() >= max {
			b.WriteString("...")
			break
		}
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.ContainsRune(":/._-", c):
			b.WriteRune(c)
		default:
			b.WriteRune('?')
		}
	}
	return b.String()
}
