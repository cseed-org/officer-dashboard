package api

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

// What `scripts/setup apply` writes into dashboard.env: the team domain without a scheme,
// and the two applications' audience tags (64 hex characters, as the Cloudflare API returns
// them). The tags here are made up in the same shape.
const (
	cfTeamDomain   = "cseed.cloudflareaccess.com"
	cfSiteAUD      = "6f0c2b1e9a7d4c3b8e5f1a2d3c4b5a69788796a5b4c3d2e1f0a1b2c3d4e5f607"
	cfServicesAUD  = "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f809"
	cfIssuer       = "https://cseed.cloudflareaccess.com"
	cfCurrentKID   = "9338abe1bd1a6a23b6e7a5b0f8a3c0d7c0e2a5b4d9f1e8c7b6a5d4c3b2a1069b8"
	cfPreviousKID  = "1c3b2a1069b89338abe1bd1a6a23b6e7a5b0f8a3c0d7c0e2a5b4d9f1e8c7b6a5"
	cfPersonEmail  = "owner.signin@example.org"
	cfPersonSub    = "7335d417-61da-459d-899c-0a01c76a2f94"
	cfServiceToken = "e367826f93b8d71185e03fe518aff3b4.access"
)

// cloudflareAccess is a fake Cloudflare Access team: its certs endpoint in the shape
// Cloudflare serves (keys plus public_cert and public_certs), and tokens shaped like the
// ones Cloudflare sends to the origin.
type cloudflareAccess struct {
	t               *testing.T
	current, former *rsa.PrivateKey
	verifier        *AccessVerifier
	fetches         int
}

func newCloudflareAccess(t *testing.T) *cloudflareAccess {
	t.Helper()
	c := &cloudflareAccess{t: t}
	for _, k := range []**rsa.PrivateKey{&c.current, &c.former} {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		*k = key
	}
	v, err := NewAccessVerifier(cfTeamDomain, cfSiteAUD, cfServicesAUD)
	if err != nil {
		t.Fatal(err)
	}
	jwk := func(kid string, k *rsa.PrivateKey) map[string]any {
		return map[string]any{"kid": kid, "kty": "RSA", "alg": "RS256", "use": "sig", "e": "AQAB",
			"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes())}
	}
	doc, _ := json.Marshal(map[string]any{
		"keys":         []any{jwk(cfPreviousKID, c.former), jwk(cfCurrentKID, c.current)},
		"public_cert":  map[string]any{"kid": cfCurrentKID, "cert": "-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----\n"},
		"public_certs": []any{map[string]any{"kid": cfPreviousKID, "cert": "..."}, map[string]any{"kid": cfCurrentKID, "cert": "..."}},
	})
	v.client.Transport = accessTransport(func(r *http.Request) (*http.Response, error) {
		c.fetches++
		if r.URL.String() != "https://"+cfTeamDomain+"/cdn-cgi/access/certs" {
			t.Errorf("key endpoint %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(doc))}, nil
	})
	c.verifier = v
	return c
}

// sign makes a token with Cloudflare's header ({"alg","kid","typ"}) and claims.
func (c *cloudflareAccess) sign(key *rsa.PrivateKey, kid string, claims map[string]any) string {
	c.t.Helper()
	enc := func(v any) string { raw, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(raw) }
	message := enc(map[string]any{"alg": "RS256", "kid": kid, "typ": "JWT"}) + "." + enc(claims)
	digest := sha256.Sum256([]byte(message))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		c.t.Fatal(err)
	}
	return message + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// person is an identity (one-time PIN) sign-in's application token, issued an hour ago.
func (c *cloudflareAccess) person(now time.Time, change map[string]any) string {
	claims := map[string]any{"aud": []string{cfSiteAUD}, "email": cfPersonEmail, "exp": now.Unix() + 23*3600,
		"iat": now.Unix() - 3600, "nbf": now.Unix() - 3600, "iss": cfIssuer, "type": "app",
		"identity_nonce": "6ei69kawdKzMIAPF", "sub": cfPersonSub, "country": "US"}
	return c.sign(c.current, cfCurrentKID, merge(claims, change))
}

// service is a service-token request's application token: no nbf, no email, an empty sub.
func (c *cloudflareAccess) service(now time.Time, change map[string]any) string {
	claims := map[string]any{"type": "app", "aud": []string{cfServicesAUD}, "exp": now.Unix() + 24*3600,
		"iss": cfIssuer, "common_name": cfServiceToken, "iat": now.Unix(), "sub": ""}
	return c.sign(c.current, cfCurrentKID, merge(claims, change))
}

func merge(claims, change map[string]any) map[string]any {
	for k, v := range change {
		if v == nil {
			delete(claims, k)
			continue
		}
		claims[k] = v
	}
	return claims
}

func withHeaders(who actor, h map[string]string) actor {
	who.headers = h
	return who
}

// The production failure's three kinds of caller, with the verifier configured exactly as
// setup writes it: a browser signed in through the site application, a service token
// through the services application, and an agent through the bypass application (no
// assertion at all). Each must work, and each refusal must log one sanitized reason.
func TestCloudflareShapedAssertionsFromTheThreeApplications(t *testing.T) {
	cf := newCloudflareAccess(t)
	var logs bytes.Buffer
	e := newEnv(t, func(c *Config) {
		c.Static = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
		c.Log = slog.New(slog.NewTextHandler(&logs, nil))
	})
	_, agent := connectAgent(t, e, "user-priya", "Access bypass test")
	admin := e.director()
	ingest := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "access-ingest", "scopes": []string{"ingest:luma"}}, admin)).str("plaintext")
	e.srv.cfg.Access = cf.verifier
	now := e.clock
	header := func(tok string) map[string]string { return map[string]string{"Cf-Access-Jwt-Assertion": tok} }
	person := func(change map[string]any) string { return cf.person(now, change) }
	service := func(change map[string]any) string { return cf.service(now, change) }

	// Admitted. A 400 on ingest means both layers let it through (the body is incomplete).
	expectStatus(t, "browser, header", e.get("/", withHeaders(anon, header(person(nil)))), 200)
	expectStatus(t, "browser, CF_Authorization cookie only", e.get("/", withHeaders(anon, map[string]string{"Cookie": "CF_Authorization=" + person(nil)})), 200)
	expectStatus(t, "browser, issuer with a trailing slash", e.get("/", withHeaders(anon, header(person(map[string]any{"iss": cfIssuer + "/"})))), 200)
	expectStatus(t, "browser, aud as a string", e.get("/", withHeaders(anon, header(person(map[string]any{"aud": cfSiteAUD})))), 200)
	expectStatus(t, "browser, aud upper case among others", e.get("/", withHeaders(anon, header(person(map[string]any{"aud": []string{cfServicesAUD, strings.ToUpper(cfSiteAUD)}})))), 200)
	expectStatus(t, "browser, signed in seconds ago", e.get("/", withHeaders(anon, header(person(map[string]any{"iat": now.Unix(), "nbf": now.Unix()})))), 200)
	// What differs between a browser token and a service token, each of which 0.18.0 could
	// refuse before signature work: nbf (only identity tokens carry it) a second ahead of the
	// host clock, the cookie as the only copy, several application tags, and a service
	// token's client id riding along (the application is chosen by path, never by header).
	expectStatus(t, "browser, nbf and iat a second ahead of the host", e.get("/", withHeaders(anon, header(person(map[string]any{"iat": now.Unix() + 1, "nbf": now.Unix() + 1})))), 200)
	expectStatus(t, "browser, three application tags", e.get("/", withHeaders(anon, header(person(map[string]any{"aud": []string{cfServicesAUD, cfSiteAUD, "0000"}})))), 200)
	expectStatus(t, "browser, with a service token client id header", e.get("/", withHeaders(anon, map[string]string{"Cf-Access-Jwt-Assertion": person(nil), "Cf-Access-Client-Id": cfServiceToken})), 200)
	expectStatus(t, "browser, header beside a stale cookie", e.get("/", withHeaders(anon, map[string]string{"Cf-Access-Jwt-Assertion": person(nil), "Cookie": "CF_Authorization=" + service(nil)})), 200)
	expectStatus(t, "browser, signed with the previous key", e.get("/", withHeaders(anon, header(cf.sign(cf.former, cfPreviousKID, map[string]any{
		"aud": []string{cfSiteAUD}, "iss": cfIssuer, "exp": now.Unix() + 60, "iat": now.Unix(), "nbf": now.Unix(), "sub": cfPersonSub})))), 200)
	expectStatus(t, "service token", e.post("/api/ingest/luma", map[string]any{}, withHeaders(bearer(ingest), header(service(nil)))), 400)
	expectStatus(t, "service token, host clock 5 s behind Cloudflare", e.post("/api/ingest/luma", map[string]any{}, withHeaders(bearer(ingest), header(service(map[string]any{"iat": now.Unix() + 5})))), 400)
	if r := mcpRPC(e, agent.str("access_token"), "initialize", nil); r.Status != 200 || r.Result == nil {
		t.Fatalf("MCP through the bypass application (no assertion) did not initialize: %d", r.Status)
	}
	for _, path := range []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource/mcp", "/api/health"} {
		if r := e.get(path, anon); r.Status != 200 {
			t.Errorf("%s without an assertion: %d", path, r.Status)
		}
	}
	if cf.fetches != 1 {
		t.Errorf("certs fetched %d times, want 1", cf.fetches)
	}
	if strings.Contains(logs.String(), "assertion refused") {
		t.Fatalf("admitted requests logged a refusal:\n%s", logs.String())
	}
	// Each tolerance 0.18.0 lacked is named once when it lets a request through, so
	// re-enabling says which one production needed, even when nothing is refused.
	for _, want := range []string{"tolerated=cookie_only app=site", "tolerated=issuer_spelling app=site", "tolerated=audience_case app=site",
		"tolerated=clock_skew app=site", "tolerated=clock_skew app=services"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("no %q line:\n%s", want, logs.String())
		}
	}
	if n := strings.Count(logs.String(), "accepted only by a tolerance"); n != 5 {
		t.Errorf("%d tolerance lines, want 5 (a plain header token logs nothing):\n%s", n, logs.String())
	}
	if strings.Contains(logs.String(), cfPersonEmail) || strings.Contains(logs.String(), cfServiceToken) {
		t.Fatalf("a tolerance line carries a claim:\n%s", logs.String())
	}

	// Refused, each with its reason.
	forged := cf.sign(cf.former, cfCurrentKID, map[string]any{"aud": []string{cfSiteAUD}, "iss": cfIssuer, "exp": now.Unix() + 3600, "sub": cfPersonSub, "email": cfPersonEmail})
	for _, c := range []struct {
		name, reason, app string
		do                func() reply
	}{
		{"no assertion", refusedMissing, "site", func() reply { return e.get("/", anon) }},
		{"not a JWT", refusedMalformed, "site", func() reply { return e.get("/", withHeaders(anon, header("not-a-jwt"))) }},
		{"service token on the site", refusedAudience, "site", func() reply { return e.get("/", withHeaders(anon, header(service(nil)))) }},
		{"browser token on ingest", refusedAudience, "services", func() reply {
			return e.post("/api/ingest/luma", map[string]any{}, withHeaders(bearer(ingest), header(person(nil))))
		}},
		{"another team", refusedIssuer, "site", func() reply {
			return e.get("/", withHeaders(anon, header(person(map[string]any{"iss": "https://other.cloudflareaccess.com"}))))
		}},
		{"issuer without https", refusedIssuer, "site", func() reply {
			return e.get("/", withHeaders(anon, header(person(map[string]any{"iss": cfTeamDomain}))))
		}},
		{"expired", refusedExpired, "site", func() reply {
			return e.get("/", withHeaders(anon, header(person(map[string]any{"exp": now.Unix() - 120}))))
		}},
		{"issued in the future", refusedNotYetValid, "services", func() reply {
			return e.post("/api/ingest/luma", map[string]any{}, withHeaders(bearer(ingest), header(service(map[string]any{"iat": now.Unix() + 300}))))
		}},
		{"unknown key", refusedKeys, "site", func() reply {
			tok := cf.sign(cf.current, "unknown-kid", map[string]any{"aud": []string{cfSiteAUD}, "iss": cfIssuer, "exp": now.Unix() + 3600})
			return e.get("/", withHeaders(anon, header(tok)))
		}},
		{"forged signature", refusedSignature, "site", func() reply { return e.get("/", withHeaders(anon, header(forged))) }},
	} {
		e.clock = e.clock.Add(11 * time.Second) // past the rate limit of the case before
		logs.Reset()
		expectStatus(t, c.name, c.do(), 401)
		line := logs.String()
		if !strings.Contains(line, "Cloudflare Access assertion refused") || !strings.Contains(line, "reason="+c.reason+" ") || !strings.Contains(line, "app="+c.app+" ") {
			t.Errorf("%s: log line\n%s\nwant reason=%s app=%s", c.name, line, c.reason, c.app)
		}
		want := cfSiteAUD
		if c.app == "services" {
			want = cfServicesAUD
		}
		if !strings.Contains(line, "expected_aud="+want) {
			t.Errorf("%s: log does not name the audience tried:\n%s", c.name, line)
		}
		if c.reason == refusedAudience && !strings.Contains(line, "token_aud=") {
			t.Errorf("%s: log does not show the token's aud:\n%s", c.name, line)
		}
	}

	// Rate limit: a second refusal for the same reason and application within 10 s is
	// counted, not written; the next line says how many were held back.
	e.clock = e.clock.Add(11 * time.Second)
	e.get("/", anon)
	logs.Reset()
	for range 3 {
		e.get("/", anon)
	}
	if n := strings.Count(logs.String(), "assertion refused"); n != 0 {
		t.Fatalf("repeated refusals within 10 s wrote %d lines", n)
	}
	e.clock = e.clock.Add(11 * time.Second)
	e.get("/", anon)
	if out := logs.String(); strings.Count(out, "assertion refused") != 1 || !strings.Contains(out, "suppressed=3") {
		t.Fatalf("after the window: %s", out)
	}
}

// The refusal log never carries the token, its signature, or a claim other than iss and aud.
func TestAccessRefusalLogCarriesNoTokenOrPersonalClaims(t *testing.T) {
	cf := newCloudflareAccess(t)
	var logs bytes.Buffer
	e := newEnv(t, func(c *Config) {
		c.Access = cf.verifier
		c.Log = slog.New(slog.NewTextHandler(&logs, nil))
	})
	now := e.clock
	tokens := []string{
		cf.person(now, map[string]any{"aud": []string{"0000"}}),
		cf.person(now, map[string]any{"exp": now.Unix() - 3600}),
		cf.person(now, map[string]any{"iss": "https://evil.example/\n\x1b[31mINJECT level=ERROR"}),
		cf.sign(cf.former, cfCurrentKID, map[string]any{"aud": []string{cfSiteAUD}, "iss": cfIssuer, "exp": now.Unix() + 60, "sub": cfPersonSub, "email": cfPersonEmail}),
		cf.service(now, map[string]any{"aud": []string{cfSiteAUD}, "exp": now.Unix() - 3600}),
	}
	for i, tok := range tokens {
		e.clock = e.clock.Add(time.Minute) // past the rate limit, so every refusal writes
		if i%2 == 0 {
			expectStatus(t, "refused", e.get("/", withHeaders(anon, map[string]string{"Cf-Access-Jwt-Assertion": tok})), 401)
		} else {
			expectStatus(t, "refused", e.get("/", withHeaders(anon, map[string]string{"Cookie": "CF_Authorization=" + tok})), 401)
		}
	}
	out := logs.String()
	if n := strings.Count(out, "assertion refused"); n != len(tokens) {
		t.Fatalf("%d refusal lines, want %d:\n%s", n, len(tokens), out)
	}
	for _, tok := range tokens {
		for _, part := range strings.Split(tok, ".") {
			if len(part) > 8 && strings.Contains(out, part) {
				t.Fatalf("log carries part of a token:\n%s", out)
			}
		}
	}
	for _, claim := range []string{cfPersonEmail, cfPersonSub, cfServiceToken, "6ei69kawdKzMIAPF", "INJECT level=ERROR", "\x1b"} {
		if strings.Contains(out, claim) {
			t.Fatalf("log carries %q:\n%s", claim, out)
		}
	}
	if strings.Count(out, "\n") != len(tokens) {
		t.Fatalf("a claim broke the log onto more lines:\n%s", out)
	}
}
