package api

import (
	"strings"
	"testing"
)

func TestConsentFullDestination(t *testing.T) {
	e := newEnv(t)
	for _, uri := range []string{"https://example.com/callback?to=app", "cursor:callback"} {
		client := registerClient(t, e, "Agent", uri)
		_, challenge := pkcePair()
		q := authorizeForm(client, challenge, "allow")
		q.Set("redirect_uri", uri)
		r := e.get("/oauth/authorize?"+q.Encode(), e.officer())
		expectStatus(t, "consent", r, 200)
		if !strings.Contains(string(r.Raw), "<code>"+uri+"</code>") {
			t.Errorf("missing destination %s", uri)
		}
	}
}

func TestRegistrationRetryResponse(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.AuthRateLimit = 1 })
	a := actor{remote: "203.0.113.1:4000"}
	body := map[string]any{"redirect_uris": []string{testRedirect}}
	expectStatus(t, "register", e.post("/oauth/register", body, a), 201)
	r := e.post("/oauth/register", body, a)
	expectStatus(t, "limited", r, 429)
	if r.str("error") != "temporarily_unavailable" || r.Header.Get("Retry-After") == "" || !strings.Contains(r.Header.Get("Access-Control-Expose-Headers"), "Retry-After") {
		t.Fatalf("retry response: %s %s", r.Raw, r.Header.Get("Access-Control-Expose-Headers"))
	}
}

func TestIssuerMetadata(t *testing.T) {
	r := newEnv(t).get("/.well-known/oauth-authorization-server", anon)
	if r.at("authorization_response_iss_parameter_supported") != true {
		t.Fatal("issuer support missing")
	}
}
