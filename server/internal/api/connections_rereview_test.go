package api

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/store"
)

// restart builds a new server on the same database, managed directory and host values,
// as a container restart does (main builds the clients from the files and host values),
// then runs the start-up step serve runs before serving.
func (ce *connEnv) restart(t *testing.T, mutate ...func(*Config)) error {
	t.Helper()
	cfg := ce.cfg
	for _, m := range mutate {
		m(&cfg)
	}
	srv := New(cfg)
	values, _ := srv.connValues()
	srv.applyConnection(connGoogleOAuth, values)
	ce.srv, ce.cfg = srv, cfg
	ce.h = AccessLog(srv.Handler(), cfg.Log)
	return srv.StartGoogle(context.Background())
}

func withSealingKey(key []byte) func(*Config) { return func(c *Config) { c.SealingKey = key } }

func withHostSecret(secret string) func(*Config) {
	return func(c *Config) {
		host := map[string]string{}
		for k, v := range c.Connections.Host {
			host[k] = v
		}
		host[managed.GoogleClientSecret] = secret
		cn := *c.Connections
		cn.Host = host
		c.Connections = &cn
	}
}

// Re-review finding 1 (the reviewer's reproduction): rows still sealed under the client
// secret that nobody read are moved to the sealing key at start, so replacing the client
// secret on the host afterwards strands nothing.
func TestAHostSecretChangeAfterStartStrandsNoUnreadLegacyRow(t *testing.T) {
	t.Parallel()
	ce := newConnEnv(t, map[string]string{managed.GoogleClientID: connClientID, managed.GoogleClientSecret: connOldSecret})
	ctx := context.Background()
	sealTokens(t, ce, calendar.NewSealer(connOldSecret), nil)
	// A row that opens under neither key is left as it is.
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		return saveGoogleToken(ctx, q, store.GoogleToken{UserID: "user-marcus", SealedRefresh: calendar.NewSealer("some other secret").Seal("lost"), ConnectedAt: 1})
	}); err != nil {
		t.Fatal(err)
	}
	unreadable, _ := ce.db.Read().GoogleTokenFor(ctx, "user-marcus")

	if err := ce.restart(t); err != nil {
		t.Fatalf("start: %v", err)
	}
	// Only the org access token is read, as in the reproduction.
	if _, err := ce.srv.orgAccess(ctx); err != nil {
		t.Fatal(err)
	}
	// The host's secret is replaced and the container recreated.
	if err := ce.restart(t, withHostSecret(connSecret)); err != nil {
		t.Fatalf("second start: %v", err)
	}
	if a, err := ce.srv.googleAccess(ctx, "user-priya"); err != nil || a != "user-access" {
		t.Fatalf("an officer whose row was never read lost the grant: %q %v", a, err)
	}
	if !tokensOpen(t, ce, keyOnly()) {
		t.Fatal("a stored token is not sealed under the sealing key after start")
	}
	if still, _ := ce.db.Read().GoogleTokenFor(ctx, "user-marcus"); still.SealedRefresh != unreadable.SealedRefresh {
		t.Fatal("a row that opens under neither key was rewritten")
	}
	if logs := ce.logs.String(); !strings.Contains(logs, "accounts=1") || strings.Contains(logs, unreadable.SealedRefresh) {
		t.Fatalf("the unreadable row is not counted in the log, or the log holds sealed material:\n%s", logs)
	}
}

// Re-review finding 2: the database remembers a fingerprint of the key its tokens are
// sealed with. Another key is reported, nothing is rewritten, and the Google client
// cannot be changed until the right key is back.
func TestAnotherSealingKeyIsDetectedAndNothingIsRewritten(t *testing.T) {
	t.Parallel()
	ce := newConnEnv(t, map[string]string{managed.GoogleClientID: connClientID, managed.GoogleClientSecret: connOldSecret})
	ctx := context.Background()
	if err := ce.restart(t); err != nil {
		t.Fatal(err)
	}
	sealTokens(t, ce, ce.srv.sealer(), strp(connClientID))
	// A row written after the first start under the legacy key (as by an older image).
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		return saveGoogleToken(ctx, q, store.GoogleToken{UserID: "user-marcus", SealedRefresh: calendar.NewSealer(connOldSecret).Seal("legacy"), ConnectedAt: 1, ClientID: strp(connClientID)})
	}); err != nil {
		t.Fatal(err)
	}
	// The next start with tokens stored records the key they are sealed with. It also
	// moves the legacy row, so write one again afterwards (as an older image would).
	if err := ce.restart(t); err != nil {
		t.Fatal(err)
	}
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		return saveGoogleToken(ctx, q, store.GoogleToken{UserID: "user-marcus", SealedRefresh: calendar.NewSealer(connOldSecret).Seal("legacy"), ConnectedAt: 1, ClientID: strp(connClientID)})
	}); err != nil {
		t.Fatal(err)
	}
	before := readTokens(t, ce)
	legacy, _ := ce.db.Read().GoogleTokenFor(ctx, "user-marcus")

	other := []byte("another key, 32 bytes long......")
	err := ce.restart(t, withSealingKey(other))
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("start with another key: %v", err)
	}
	// Reads do not move anything to the wrong key; writes of sealed tokens are refused.
	_, _ = ce.srv.googleAccess(ctx, "user-marcus")
	_, _ = ce.srv.googleAccess(ctx, "user-priya")
	if readTokens(t, ce) != before {
		t.Fatal("a token was rewritten under a key that does not match")
	}
	if now, _ := ce.db.Read().GoogleTokenFor(ctx, "user-marcus"); now.SealedRefresh != legacy.SealedRefresh {
		t.Fatal("a legacy row was moved to a key that does not match")
	}
	if err := ce.srv.sealedWrite(ctx, func(*calendar.Sealer, *store.Queries) error { return nil }); !errors.Is(err, errSealingKeyMismatch) {
		t.Fatalf("sealedWrite with a mismatched key: %v", err)
	}
	r := ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret})
	expectStatus(t, "change with a mismatched key", r, 409)
	if r.str("error", "details", "reason") != "sealing_key_mismatch" || !strings.Contains(r.str("error", "message"), "token-sealing-key") {
		t.Fatalf("refusal: %s", r.Raw)
	}
	status := ce.mustOK(ce.get("/api/setup/status", ce.owner))
	found := false
	for _, it := range status.list("integrations") {
		if m := it.(map[string]any); m["key"] == "sealing-key" {
			found = m["state"] == "error" && strings.Contains(m["detail"].(string), "does not match")
		}
	}
	if !found {
		t.Fatalf("the setup status does not show the mismatch: %s", status.Raw)
	}

	// The right key back: everything works and nothing was lost.
	if err := ce.restart(t, withSealingKey(connKey)); err != nil {
		t.Fatalf("start with the right key: %v", err)
	}
	if !tokensOpen(t, ce, keyOnly()) {
		t.Fatal("tokens were lost")
	}
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}))
}

// Re-review finding 3: the client in effect changes inside the change's transaction, so a
// callback that began under the old client and commits right after is refused, not
// stored and missed by the count.
func TestALateCallbackAtTheChangeCommitIsRefused(t *testing.T) {
	ce := newConnEnv(t, nil)
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}))
	ce.fake.mu.Lock()
	ce.fake.codeGrant = true
	ce.fake.mu.Unlock()
	officer := ce.owner
	r := ce.get("/api/settings/org-google/connect", officer)
	who, state := officer, ""
	for _, c := range (&http.Response{Header: r.Header}).Cookies() {
		who.cookies = append(who.cookies, c)
		if strings.HasSuffix(c.Name, "org_google_state") {
			state = c.Value
		}
	}
	var landed string
	afterChangeCommit = func() {
		afterChangeCommit = nil
		landed = ce.get("/auth/org-google/callback?state="+url.QueryEscape(state)+"&code=the-code", who).Header.Get("Location")
	}
	t.Cleanup(func() { afterChangeCommit = nil })
	saved := ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connOtherClientID, "clientSecret": connSecret}))
	if !strings.Contains(landed, "orgGoogle=failed") {
		t.Fatalf("the late callback landed on %q", landed)
	}
	if _, err := ce.db.Read().OrgGoogleAccount(context.Background()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a grant of the old client was stored after the count (%v): %s", err, saved.Raw)
	}
}

// Re-review finding 4: grants stored with no recorded client while no client was in
// effect are not silently given to the next client: the change needs confirmation, and
// they then report that they need reconnecting.
func TestGrantsWithNoRecordedClientAreNotAdoptedByANewClient(t *testing.T) {
	t.Parallel()
	ce := newConnEnv(t, nil)
	ctx := context.Background()
	sealTokens(t, ce, keyOnly(), nil) // stored before the client ID was recorded
	if err := ce.srv.AdoptGoogleGrants(ctx); err != nil {
		t.Fatal(err) // no client in effect: nothing to adopt them to
	}
	r := ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret})
	expectStatus(t, "a client for grants of unknown origin", r, 409)
	if r.str("error", "details", "reason") != "reconnect_required" || r.at("error", "details", "accounts") != float64(2) {
		t.Fatalf("refusal: %s", r.Raw)
	}
	saved := ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}, "reconnect", true))
	if saved.at("reconnectRequired") != float64(2) {
		t.Fatalf("confirmed: %s", saved.Raw)
	}
	if r := ce.mustOK(ce.get("/api/settings/org-google/status", ce.owner)); r.at("needsReconnect") != true {
		t.Fatalf("the org calendar is not told to reconnect: %s", r.Raw)
	}
	// A grant connected afterwards through this client needs nothing.
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		return saveGoogleToken(ctx, q, store.GoogleToken{UserID: "user-marcus", SealedRefresh: ce.srv.sealer().Seal("r"), ConnectedAt: 2, ClientID: strp(connClientID)})
	}); err != nil {
		t.Fatal(err)
	}
	if again := ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connOldSecret})); again.at("reconnectRequired") != float64(0) {
		t.Fatalf("a secret change after the confirmation: %s", again.Raw)
	}
}

// idToken is an unsigned ID token with the claims the callback reads.
func idToken(sub, email string) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"` + sub + `","email":"` + email + `"}`))
	return "eyJhbGciOiJub25lIn0." + payload + ".sig"
}
