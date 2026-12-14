package api

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type accessTransport func(*http.Request) (*http.Response, error)

func (f accessTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAccessRecoversFromInitialSigningKeyFetchFailure(t *testing.T) {
	signer := newAccessSigner(t)
	upstream := signer.verifier.client.Transport
	fetches := 0
	signer.verifier.client.Transport = accessTransport(func(r *http.Request) (*http.Response, error) {
		fetches++
		if fetches == 1 {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return upstream.RoundTrip(r)
	})
	e := newEnv(t, func(c *Config) {
		c.Static = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	})
	_, agent := connectAgent(t, e, "user-priya", "Access bypass test")
	admin := e.director()
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "access-ingest", "scopes": []string{"ingest:luma"}}, admin)).str("plaintext")
	e.srv.cfg.Access = signer.verifier
	browser := through(anon, signer.person("officer@example.org"))
	service := through(bearer(token), signer.sign(captureSvcAud, map[string]any{
		"common_name": "test-service.access", "sub": "", "nbf": nil,
	}))

	future := signer.sign(captureAud, map[string]any{"iat": e.clock.Unix() + 120})
	expectStatus(t, "host clock more than a minute behind token issue time", e.get("/", through(anon, future)), 401)
	if fetches != 0 {
		t.Fatalf("signing key fetches before checking issuer, audience and times: %d", fetches)
	}
	expectStatus(t, "first service request fails closed", e.post("/api/ingest/luma", map[string]any{}, service), 401)
	expectStatus(t, "browser fails closed during cooldown", e.get("/", browser), 401)
	if r := mcpRPC(e, agent.str("access_token"), "initialize", nil); r.Status != 200 || r.Result == nil {
		t.Fatalf("MCP behind Access bypass did not initialize (status %d)", r.Status)
	}
	expectStatus(t, "container health probe", e.get("/api/health", anon), 200)
	if fetches != 1 {
		t.Fatalf("signing key fetches during cooldown: %d", fetches)
	}

	e.clock = e.clock.Add(5 * time.Second)
	expectStatus(t, "browser after key endpoint recovers", e.get("/", browser), 200)
	// The request body is incomplete. A 400 proves both authentication layers admitted it.
	expectStatus(t, "ingest with both credentials", e.post("/api/ingest/luma", map[string]any{}, service), 400)
	expectStatus(t, "browser audience rejected by ingest", e.post("/api/ingest/luma", map[string]any{}, through(bearer(token), signer.person("officer@example.org"))), 401)
	if fetches != 2 {
		t.Fatalf("signing key fetches after recovery: %d", fetches)
	}
}

func TestCancelledRequestDoesNotDelaySigningKeyFetch(t *testing.T) {
	signer := newAccessSigner(t)
	upstream := signer.verifier.client.Transport
	signer.verifier.client.Transport = accessTransport(func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		return upstream.RoundTrip(r)
	})
	e := newEnv(t, func(c *Config) { c.Access = signer.verifier })
	assertion := signer.person("officer@example.org")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := signer.verifier.verify(ctx, assertion, captureAud, testNow, e.srv.log); err == nil {
		t.Fatal("cancelled key fetch succeeded")
	}
	expectStatus(t, "next request fetches keys", e.get("/api/me", through(e.officer(), assertion)), 200)
}

// One request reads the keys; the rest go on with the keys read earlier, and wait only without one.
func TestAccessKeyRefreshHoldsUpOnlyWhoNeedsIt(t *testing.T) {
	signer := newAccessSigner(t)
	v, upstream := signer.verifier, signer.verifier.client.Transport
	log := slog.New(slog.DiscardHandler)
	started, release := make(chan struct{}, 10), make(chan error)
	v.client.Transport = accessTransport(func(r *http.Request) (*http.Response, error) {
		started <- struct{}{}
		if err := <-release; err != nil {
			return nil, err
		}
		return upstream.RoundTrip(r)
	})
	ask := func(kid string, now time.Time) chan *rsa.PublicKey {
		got := make(chan *rsa.PublicKey, 1)
		go func() { got <- v.key(context.Background(), kid, now, log) }()
		return got
	}
	waits := func(name string, got chan *rsa.PublicKey) {
		t.Helper()
		select {
		case <-got:
			t.Errorf("%s was answered before the keys were read", name)
		case <-time.After(50 * time.Millisecond):
		}
	}

	first := ask("key", testNow)
	<-started
	second := ask("key", testNow)
	waits("a request before any key was read", second)
	release <- nil
	if <-first == nil || <-second == nil {
		t.Fatal("no key after the first read")
	}

	later := testNow.Add(2 * time.Hour)
	refresher := ask("key", later)
	<-started
	unknown := ask("new", later)
	waits("a request with a key not read yet", unknown)
	select {
	case key := <-ask("key", later):
		if key == nil {
			t.Error("the earlier key was refused during a refresh")
		}
	case <-time.After(2 * time.Second):
		t.Error("a request with an earlier key waited for the refresh")
	}
	release <- errors.New("offline")
	if <-refresher == nil {
		t.Error("the earlier key was refused after a failed refresh")
	}
	if <-unknown != nil {
		t.Error("a key that was never read was accepted")
	}
	// A failed refresh is not tried again at once while the earlier keys still verify.
	select {
	case key := <-ask("key", later.Add(30*time.Second)):
		if key == nil {
			t.Error("the earlier key was refused between refreshes")
		}
	case <-started:
		t.Error("the keys were read again 30 s after a failure")
		release <- nil
	}
}

func TestAccessAssertionGatesPrivateRoutesWithoutReplacingAppAuth(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := NewAccessVerifier("test-team.cloudflareaccess.com", "expected-aud", "service-aud")
	if err != nil {
		t.Fatal(err)
	}
	fetches := 0
	verifier.client.Transport = accessTransport(func(r *http.Request) (*http.Response, error) {
		fetches++
		if r.URL.String() != "https://test-team.cloudflareaccess.com/cdn-cgi/access/certs" {
			t.Errorf("unexpected key endpoint")
		}
		doc := `{"keys":[{"kty":"RSA","kid":"key","alg":"RS256","n":"` + base64.RawURLEncoding.EncodeToString(key.N.Bytes()) + `","e":"AQAB"}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(doc))}, nil
	})
	e := newEnv(t, func(c *Config) { c.Access = verifier })
	token := func(issuer string, aud any, exp, nbf int64, alg, kid string) string {
		enc := func(v any) string { raw, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(raw) }
		message := enc(map[string]any{"alg": alg, "kid": kid}) + "." + enc(map[string]any{"iss": issuer, "aud": aud, "exp": exp, "nbf": nbf})
		digest := sha256.Sum256([]byte(message))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return message + "." + base64.RawURLEncoding.EncodeToString(sig)
	}
	now := testNow.Unix()
	issuer := "https://test-team.cloudflareaccess.com"
	valid := token(issuer, []string{"expected-aud"}, now+3600, 0, "RS256", "key")
	for name, assertion := range map[string]string{
		"missing": "", "unsigned": "e30.e30.", "wrong issuer": token("https://evil.example", []string{"expected-aud"}, now+3600, 0, "RS256", "key"),
		"wrong aud": token(issuer, []string{"other"}, now+3600, 0, "RS256", "key"),
		"expired":   token(issuer, []string{"expected-aud"}, now-61, 0, "RS256", "key"),
		"future":    token(issuer, []string{"expected-aud"}, now+3600, now+120, "RS256", "key"),
		"wrong alg": token(issuer, []string{"expected-aud"}, now+3600, 0, "HS256", "key"),
		"wrong key": token(issuer, []string{"expected-aud"}, now+3600, 0, "RS256", "unknown"),
		"tampered":  valid[:len(valid)-4] + "AAAA",
	} {
		t.Run(name, func(t *testing.T) {
			who := e.officer()
			who.headers = map[string]string{"Cf-Access-Jwt-Assertion": assertion}
			expectStatus(t, name, e.get("/api/me", who), 401)
		})
	}
	who := e.officer()
	who.headers = map[string]string{"Cf-Access-Jwt-Assertion": valid}
	expectStatus(t, "valid edge and session", e.get("/api/me", who), 200)
	expectStatus(t, "edge is not a session", e.get("/api/me", actor{headers: who.headers}), 401)
	serviceAssertion := token(issuer, []string{"service-aud"}, now+3600, 0, "RS256", "key")
	// Exercise the real middleware separately from application routing: unknown
	// descendants and the application roots still require the correct Access app.
	gated := e.srv.withAccess(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, path := range []string{"/api/me", "/oauth/authorize", "/api/agentish/jobs", "/api/ingestion", "/api/agent", "/api/agent/jobs", "/api/ingest", "/api/ingest/buildspace/checkins"} {
		servicePath := path == "/api/agent" || strings.HasPrefix(path, "/api/agent/") || path == "/api/ingest" || strings.HasPrefix(path, "/api/ingest/")
		for name, assertion := range map[string]string{"browser": valid, "service": serviceAssertion, "missing": ""} {
			t.Run(path+"/"+name, func(t *testing.T) {
				r := httptest.NewRequest("GET", path, nil)
				r.Header.Set("Cf-Access-Jwt-Assertion", assertion)
				w := httptest.NewRecorder()
				gated.ServeHTTP(w, r)
				want := 401
				if (servicePath && name == "service") || (!servicePath && name == "browser") {
					want = 204
				}
				if w.Code != want {
					t.Fatalf("status = %d, want %d", w.Code, want)
				}
			})
		}
	}
	// A valid service assertion still needs the dashboard's own service token.
	expectStatus(t, "edge is not a service token", e.get("/api/agent/jobs", actor{headers: map[string]string{"Cf-Access-Jwt-Assertion": serviceAssertion}}), 401)
	admin := e.director()
	admin.headers = who.headers
	plaintext := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "access-test", "scopes": []string{"agent:jobs"}}, admin)).str("plaintext")
	service := bearer(plaintext)
	service.headers = map[string]string{"Cf-Access-Jwt-Assertion": serviceAssertion}
	expectStatus(t, "both service credentials", e.get("/api/agent/jobs", service), 200)
	service.headers["Cf-Access-Jwt-Assertion"] = valid
	expectStatus(t, "browser assertion cannot authorize service route", e.get("/api/agent/jobs", service), 401)
	for _, path := range []string{"/mcp", "/oauth/register", "/oauth/token", "/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource/mcp", "/api/health"} {
		r := e.get(path, anon)
		if strings.Contains(string(r.Raw), "Cloudflare Access authentication required") {
			t.Errorf("agent/probe path gated: %s", path)
		}
	}
	for _, path := range []string{"/oauth/authorize", "/api/portal/invite", "/oauth/register/extra", "/mcp/extra", "/.well-known/oauth-protected-resource/extra"} {
		expectStatus(t, "protected path", e.get(path, anon), 401)
	}
	if fetches != 1 {
		t.Errorf("JWKS cache/flood limit: %d fetches", fetches)
	}
	// The key endpoint goes down: keys read earlier keep verifying for a day, then fail closed.
	e.clock = e.clock.Add(2 * time.Hour)
	verifier.client.Transport = accessTransport(func(*http.Request) (*http.Response, error) {
		fetches++
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	who.headers["Cf-Access-Jwt-Assertion"] = token(issuer, "expected-aud", e.clock.Unix()+3600, 0, "RS256", "key")
	expectStatus(t, "keys read two hours ago still verify while the endpoint is down", e.get("/api/me", who), 200)
	e.clock = e.clock.Add(23 * time.Hour)
	who.headers["Cf-Access-Jwt-Assertion"] = token(issuer, "expected-aud", e.clock.Unix()+3600, 0, "RS256", "key")
	expectStatus(t, "keys older than a day fail closed", e.get("/api/me", who), 401)
}

func TestAccessConfigRejectsPartialAndUntrustedKeyOrigins(t *testing.T) {
	for _, config := range [][3]string{{"", "aud", "service"}, {"team.cloudflareaccess.com", "", "service"}, {"team.cloudflareaccess.com", "aud", ""}, {"", "", "service"}, {"https://team.cloudflareaccess.com", "aud", "service"}, {"evil.example", "aud", "service"}, {"team.cloudflareaccess.com.evil.example", "aud", "service"}} {
		if _, err := NewAccessVerifier(config[0], config[1], config[2]); err == nil {
			t.Fatal("invalid Access config accepted")
		}
	}
	if v, err := NewAccessVerifier("", "", ""); v != nil || err != nil {
		t.Fatal("opt out failed")
	}
}

func TestOrgCalendarIgnoresLegacySessionRole(t *testing.T) {
	e := newEnv(t)
	who := e.officer()
	e.exec(`PRAGMA ignore_check_constraints=ON`)
	e.exec(`UPDATE users SET role='observer' WHERE id='user-priya'`)
	expectStatus(t, "legacy role is inert", e.get("/api/orgcal/calendars", who), 200)
}
