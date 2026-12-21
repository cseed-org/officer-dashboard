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
