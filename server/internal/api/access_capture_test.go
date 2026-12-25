package api

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// testRSAKeys are two keys, made once for all the tests.
var testRSAKeys = sync.OnceValue(func() (keys [2]*rsa.PrivateKey) {
	for i := range keys {
		var err error
		if keys[i], err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	}
	return keys
})

// signAssertion signs a token with key by RS256, whatever its header says.
func signAssertion(t *testing.T, key *rsa.PrivateKey, header, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string { raw, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(raw) }
	message := enc(header) + "." + enc(claims)
	digest := sha256.Sum256([]byte(message))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return message + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// accessSigner is a Cloudflare Access team for tests: a verifier that trusts its key, and
// assertions signed with it.
type accessSigner struct {
	t        *testing.T
	key      *rsa.PrivateKey
	verifier *AccessVerifier
}

const (
	captureIssuer = "https://test-team.cloudflareaccess.com"
	captureAud    = "site-aud"
	captureSvcAud = "service-aud"
)

func newAccessSigner(t *testing.T) *accessSigner {
	t.Helper()
	key := testRSAKeys()[0]
	v, err := NewAccessVerifier("test-team.cloudflareaccess.com", captureAud, captureSvcAud)
	if err != nil {
		t.Fatal(err)
	}
	v.client.Transport = accessTransport(func(r *http.Request) (*http.Response, error) {
		doc := `{"keys":[{"kty":"RSA","kid":"key","alg":"RS256","n":"` + base64.RawURLEncoding.EncodeToString(key.N.Bytes()) + `","e":"AQAB"}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(doc))}, nil
	})
	return &accessSigner{t: t, key: key, verifier: v}
}

// sign returns an assertion for the site application carrying extra claims.
func (a *accessSigner) sign(aud string, extra map[string]any) string {
	a.t.Helper()
	claims := map[string]any{"iss": captureIssuer, "aud": []string{aud}, "exp": testNow.Unix() + 3600, "iat": testNow.Unix() - 10, "nbf": testNow.Unix() - 10, "type": "app"}
	return signAssertion(a.t, a.key, map[string]any{"alg": "RS256", "kid": "key"}, merge(claims, extra))
}

// person is the assertion Cloudflare issues after a one-time code sign-in as email.
func (a *accessSigner) person(email string) string {
	return a.sign(captureAud, map[string]any{"email": email, "sub": "0d7a5d6e-6a0c-4f0e-9d0a-000000000001", "country": "US"})
}

func through(who actor, assertion string) actor {
	who.headers = map[string]string{"Cf-Access-Jwt-Assertion": assertion}
	return who
}

func accessEmailOf(e *testEnv, userID string) any {
	return e.scalar(`SELECT access_email FROM users WHERE id=?`, userID)
}

func auditActions(e *testEnv, action, userID string) int64 {
	return e.scalar(`SELECT count(*) FROM audit_log WHERE action=? AND entity_type='user' AND entity_id=?`, action, userID).(int64)
}

// The bootstrap owner is created with no invite and no sign-in email. Their first signed-in
// request through Cloudflare Access gives them the address they signed in with, once.
func TestBootstrapOwnerGetsTheirSignInEmailAtFirstSignIn(t *testing.T) {
	t.Parallel()
	a := newAccessSigner(t)
	e, ownerID := newBareEnv(t, func(c *Config) { c.Access = a.verifier })
	if got := accessEmailOf(e, ownerID); got != nil {
		t.Fatalf("a bootstrap owner starts with access email %v", got)
	}
	gen := e.scalar(`SELECT generation FROM access_sync_state WHERE id=1`).(int64)
	owner := e.as(ownerID)
	e.mustOK(e.get("/api/me", through(owner, a.person("  First.Owner@Example.ORG "))))
	if got := accessEmailOf(e, ownerID); got != "first.owner@example.org" {
		t.Fatalf("captured access email = %v, want it trimmed and lower-cased", got)
	}
	if n := auditActions(e, "access_email.captured", ownerID); n != 1 {
		t.Fatalf("%d access_email.captured audit rows, want 1", n)
	}
	audit := e.scalar(`SELECT coalesce(actor_user_id,'') || '|' || after_json FROM audit_log WHERE action='access_email.captured'`).(string)
	if !strings.HasPrefix(audit, ownerID+"|") || !strings.Contains(audit, `"accessEmail":"first.owner@example.org"`) || !strings.Contains(audit, `"source":"cloudflare_access"`) {
		t.Fatalf("capture audit = %s", audit)
	}
	if after := e.scalar(`SELECT generation FROM access_sync_state WHERE id=1`).(int64); after <= gen {
		t.Fatalf("roster generation stayed at %d after a capture", after)
	}
	// It fills an empty field once and never overwrites: a later sign-in with another
	// address changes nothing, in this process or after a restart.
	for range 2 {
		e.mustOK(e.get("/api/me", through(owner, a.person("someone.else@example.org"))))
		e.srv.captureSeen.Clear()
	}
	if got := accessEmailOf(e, ownerID); got != "first.owner@example.org" {
		t.Fatalf("a later sign-in overwrote the access email with %v", got)
	}
	// The other address is neither their school nor their personal email: one conflict entry,
	// however often they sign in with it.
	if c, n := auditActions(e, "access_email.captured", ownerID), auditActions(e, "access_email.conflict", ownerID); c != 1 || n != 1 {
		t.Fatalf("%d capture and %d conflict audit rows after later sign-ins, want 1 and 1", c, n)
	}
	// Organization setup shows it read-only: it is the address they signed in with.
	got := e.mustOK(e.get("/api/org-setup/sign-in-email", through(owner, a.person("first.owner@example.org"))))
	if got.str("email") != "first.owner@example.org" || got.at("verified") != true {
		t.Fatalf("org setup sign-in email = %s", got.Raw)
	}
	expectStatus(t, "typing over a verified sign-in email", e.do("PUT", "/api/org-setup/sign-in-email", map[string]any{"schoolEmail": "typed@example.org"}, through(owner, a.person("first.owner@example.org"))), 409)
	e.mustOK(e.do("PUT", "/api/org-setup/sign-in-email", map[string]any{"schoolEmail": "first.owner@example.org"}, through(owner, a.person("first.owner@example.org"))))
}

// An account made before the email was required is filled the same way, whatever its role.
func TestCaptureFillsAnExistingAccountOnce(t *testing.T) {
	t.Parallel()
	a := newAccessSigner(t)
	e := newEnv(t, func(c *Config) { c.Access = a.verifier })
	e.mustOK(e.get("/api/officers", through(e.officer(), a.person("priya.signin@example.org"))))
	if got := accessEmailOf(e, "user-priya"); got != "priya.signin@example.org" {
		t.Fatalf("captured = %v", got)
	}
	// Once someone has an email, nothing from Cloudflare replaces it.
	e.mustOK(e.get("/api/officers", through(e.officer(), a.person("other@example.org"))))
	if got := accessEmailOf(e, "user-priya"); got != "priya.signin@example.org" {
		t.Fatalf("overwritten with %v", got)
	}
}

// Nothing but a verified assertion for the site application, naming a person, is believed.
func TestCaptureIgnoresUnverifiedServiceAndAgentIdentities(t *testing.T) {
	t.Parallel()
	a := newAccessSigner(t)
	stranger := newAccessSigner(t)
	stranger.key = testRSAKeys()[1] // another team's key: its assertions do not verify here

	t.Run("verification off: a header is never trusted", func(t *testing.T) {
		e := newEnv(t)
		who := e.officer()
		who.headers = map[string]string{"Cf-Access-Jwt-Assertion": a.person("forged@example.org"), "Cf-Access-Authenticated-User-Email": "forged@example.org"}
		e.mustOK(e.get("/api/me", who))
		if got := accessEmailOf(e, "user-priya"); got != nil {
			t.Fatalf("a server that verifies nothing stored %v", got)
		}
	})

	e := newEnv(t, func(c *Config) { c.Access = a.verifier })
	none := func(t *testing.T) {
		t.Helper()
		if got := accessEmailOf(e, "user-priya"); got != nil {
			t.Fatalf("stored %v", got)
		}
		if n := auditActions(e, "access_email.captured", "user-priya") + auditActions(e, "access_email.conflict", "user-priya"); n != 0 {
			t.Fatalf("%d capture audit rows", n)
		}
	}
	t.Run("an assertion that does not verify", func(t *testing.T) {
		valid := a.person("priya.signin@example.org")
		for name, assertion := range map[string]string{
			"signed by another team": stranger.person("priya.signin@example.org"),
			"tampered":               valid[:len(valid)-4] + "AAAA",
			"unsigned":               strings.Join(strings.Split(valid, ".")[:2], ".") + ".",
			"for another audience":   a.sign("other-aud", map[string]any{"email": "priya.signin@example.org", "sub": "s"}),
			"expired":                a.sign(captureAud, map[string]any{"email": "priya.signin@example.org", "sub": "s", "exp": testNow.Unix() - 61}),
		} {
			expectStatus(t, name, e.get("/api/me", through(e.officer(), assertion)), 401)
			none(t)
		}
		// The plain header Cloudflare also sends is never read.
		who := through(e.officer(), a.sign(captureAud, map[string]any{"sub": "s"}))
		who.headers["Cf-Access-Authenticated-User-Email"] = "header@example.org"
		e.mustOK(e.get("/api/me", who))
		none(t)
	})
	t.Run("a service token", func(t *testing.T) {
		// A service token's assertion: common_name, an empty sub, and here even an email claim.
		for name, claims := range map[string]map[string]any{
			"as issued":             {"common_name": "abc.access", "sub": ""},
			"with an email claim":   {"common_name": "abc.access", "sub": "", "email": "svc@example.org"},
			"email but no subject":  {"email": "svc@example.org"},
			"email that is not one": {"email": "not-an-email", "sub": "s"},
		} {
			e.mustOK(e.get("/api/me", through(e.officer(), a.sign(captureAud, claims))))
			if got := accessEmailOf(e, "user-priya"); got != nil {
				t.Fatalf("%s: stored %v", name, got)
			}
		}
		// The service application's assertion never carries a person, whatever it claims.
		gated := e.srv.withAccess(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if v := r.Context().Value(accessEmailKey{}); v != nil {
				t.Errorf("%s carried the email %v", r.URL.Path, v)
			}
			w.WriteHeader(204)
		}))
		for _, path := range []string{"/api/agent/jobs", "/api/ingest/buildspace/checkins"} {
			r := httptest.NewRequest("GET", path, nil)
			r.Header.Set("Cf-Access-Jwt-Assertion", a.sign(captureSvcAud, map[string]any{"email": "svc@example.org", "sub": "s"}))
			w := httptest.NewRecorder()
			gated.ServeHTTP(w, r)
			if w.Code != 204 {
				t.Fatalf("%s → %d", path, w.Code)
			}
		}
		// Paths that bypass Access carry none either, even with a valid assertion attached.
		r := httptest.NewRequest("POST", "/mcp", nil)
		r.Header.Set("Cf-Access-Jwt-Assertion", a.person("priya.signin@example.org"))
		gated.ServeHTTP(httptest.NewRecorder(), r)
		none(t)
	})
	t.Run("an agent acting for the person", func(t *testing.T) {
		u, err := e.db.Read().UserByID(context.Background(), "user-priya")
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.WithValue(context.Background(), agentPrincipalKey{}, principal{user: u, agentID: "grant-1"})
		ctx = context.WithValue(ctx, accessEmailKey{}, "agent@example.org")
		w := httptest.NewRecorder()
		e.srv.withAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })).ServeHTTP(w, httptest.NewRequest("GET", "/api/me", nil).WithContext(ctx))
		if w.Code != 204 {
			t.Fatalf("agent request → %d", w.Code)
		}
		none(t)
	})
}

// An address that already belongs to someone else, or to an open invite, is never taken:
// nothing is stored, the audit log says so once, and people with Approve sign-in changes see it on the Officers page.
func TestCaptureConflictIsReportedToLeadershipNotOverwritten(t *testing.T) {
	t.Parallel()
	a := newAccessSigner(t)
	e := newEnv(t, func(c *Config) { c.Access = a.verifier })
	lead := through(e.as("user-leadership"), a.sign(captureAud, map[string]any{"sub": "s"}))
	director := through(e.director(), a.sign(captureAud, map[string]any{"sub": "s"}))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-marcus", map[string]any{"schoolEmail": "shared@example.org"}, director))

	for range 3 {
		e.mustOK(e.get("/api/me", through(e.officer(), a.person("Shared@example.org"))))
		e.srv.captureSeen.Clear() // as after a restart: the audit log still has it
	}
	if got := accessEmailOf(e, "user-priya"); got != nil {
		t.Fatalf("a conflicting address was stored: %v", got)
	}
	if got := accessEmailOf(e, "user-marcus"); got != "shared@example.org" {
		t.Fatalf("the holder's address changed to %v", got)
	}
	if n := auditActions(e, "access_email.conflict", "user-priya"); n != 1 {
		t.Fatalf("%d access_email.conflict audit rows, want 1", n)
	}
	if audit := e.scalar(`SELECT after_json FROM audit_log WHERE action='access_email.conflict'`).(string); !strings.Contains(audit, `"accessEmail":"shared@example.org"`) || !strings.Contains(audit, `"heldByName":"Marcus Chen"`) {
		t.Fatalf("conflict audit = %s", audit)
	}

	find := func(r reply, userID string) map[string]any {
		t.Helper()
		list, ok := r.at("signInAttention").([]any)
		if !ok {
			t.Fatalf("no signInAttention list: %s", r.Raw)
		}
		for _, v := range list {
			if m := v.(map[string]any); m["userId"] == userID {
				return m
			}
		}
		return nil
	}
	listed := e.mustOK(e.get("/api/officers", lead))
	if got := find(listed, "user-priya"); got == nil || got["kind"] != "conflict" || got["email"] != "shared@example.org" || got["heldBy"] != "user" || got["heldByName"] != "Marcus Chen" || got["name"] != "Priya Shah" {
		t.Fatalf("Priya's entry = %v in %s", got, listed.Raw)
	}
	// Everyone else active with no email is listed as missing; Marcus has one and is not.
	if got := find(listed, "user-ava"); got == nil || got["kind"] != "missing" || got["email"] != nil {
		t.Fatalf("Ava's entry = %v", got)
	}
	if got := find(listed, "user-marcus"); got != nil {
		t.Fatalf("someone with an email is listed: %v", got)
	}
	// Only officers with Approve sign-in changes get the list, and never an agent.
	// (Marcus's school email is shared@example.org and is his sign-in email: officers see
	// school emails in the directory, as they always have. The list itself stays hidden.)
	officer := through(e.as("user-ava"), a.sign(captureAud, map[string]any{"sub": "s"}))
	if raw := string(e.mustOK(e.get("/api/officers", officer)).Raw); strings.Contains(raw, "signInAttention") {
		t.Fatalf("an officer sees the sign-in attention list: %s", raw)
	}
	// An open invite's address conflicts the same way, and names the invite.
	e.mustOK(e.post("/api/invites", map[string]any{"name": "Kai Ito", "discordId": "100000000000000779", "subteamIds": []string{"team-events"}, "schoolEmail": "kai@example.org"}, director))
	e.mustOK(e.get("/api/me", through(e.as("user-ava"), a.person("kai@example.org"))))
	if got := find(e.mustOK(e.get("/api/officers", lead)), "user-ava"); got == nil || got["kind"] != "conflict" || got["heldBy"] != "invite" || got["heldByName"] != "Kai Ito" {
		t.Fatalf("Ava's entry after signing in with an invite's address = %v", got)
	}
	// Someone with Edit officers settles it by hand, and the entry goes away.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya.own@example.org"}, director))
	if got := find(e.mustOK(e.get("/api/officers", lead)), "user-priya"); got != nil {
		t.Fatalf("still listed after the email was set by hand: %v", got)
	}
	// A deactivated person is never listed: they are not expected to sign in.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"active": false}, director))
	if got := find(e.mustOK(e.get("/api/officers", lead)), "user-ava"); got != nil {
		t.Fatalf("a deactivated person is listed: %v", got)
	}
}

// Without Access verification nothing can be captured, so a missing email is set by hand.
func TestLeadershipSetsAMissingSignInEmailByHand(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	lead := e.as("user-leadership")
	before := e.mustOK(e.get("/api/officers", lead))
	if n := len(before.at("signInAttention").([]any)); n != len(e.mustOK(e.get("/api/officers", lead)).at("officers").([]any)) || n == 0 {
		t.Fatalf("%d people need a sign-in email, want every seeded account: %s", n, before.Raw)
	}
	// Edit officers sets other people's; only the owner sets the owner's.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya@example.org"}, e.director()))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-director", map[string]any{"schoolEmail": "jordan@example.org"}, lead))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "sam@example.org"}, lead))
	after := e.mustOK(e.get("/api/officers", lead))
	if raw := string(after.Raw); len(after.at("signInAttention").([]any)) != len(before.at("signInAttention").([]any))-3 {
		t.Fatalf("attention list after setting three by hand: %s", raw)
	}
}

// An address someone else held is used at the next sign-in once it is free, with no restart.
// Until the roster changes, further requests don't try again.
func TestCaptureUsesAnAddressOnceItIsFree(t *testing.T) {
	t.Parallel()
	a := newAccessSigner(t)
	e := newEnv(t, func(c *Config) { c.Access = a.verifier })
	director := through(e.director(), a.sign(captureAud, map[string]any{"sub": "s"}))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-marcus", map[string]any{"schoolEmail": "shared@example.org"}, director))
	signIn := func() { e.mustOK(e.get("/api/me", through(e.officer(), a.person("shared@example.org")))) }
	signIn()
	if n := auditActions(e, "access_email.conflict", "user-priya"); n != 1 {
		t.Fatalf("setup: %d conflicts", n)
	}
	gen := e.scalar(`SELECT generation FROM access_sync_state`)
	e.mustOK(e.do("PATCH", "/api/admin/users/user-marcus", map[string]any{"schoolEmail": "marcus@example.org"}, director))
	e.exec(`UPDATE access_sync_state SET generation=?`, gen) // as if nothing had changed
	signIn()
	if got := accessEmailOf(e, "user-priya"); got != nil {
		t.Fatalf("tried again with an unchanged roster: %v", got)
	}
	e.exec(`UPDATE access_sync_state SET generation=generation+1`)
	signIn()
	if got := accessEmailOf(e, "user-priya"); got != "shared@example.org" {
		t.Fatalf("sign-in email = %v", got)
	}
}
