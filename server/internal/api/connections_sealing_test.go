package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/store"
)

// A second client ID, from another Google Cloud project.
const connOtherClientID = "210987654321-" + "zyxwvutsrqponmlkjihgfedc" + ".apps.google" + "usercontent.com"

// sealTokens stores an officer's and the organization's grant sealed under sl, issued by
// clientID (nil: stored before the issuing client was recorded).
func sealTokens(t *testing.T, ce *connEnv, sl *calendar.Sealer, clientID *string) {
	t.Helper()
	ctx := context.Background()
	access := sl.Seal("user-access")
	expires := ce.clock.UnixMilli() + 3_600_000
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		if err := q.SaveGoogleToken(ctx, store.GoogleToken{UserID: "user-priya", SealedRefresh: sl.Seal("user-refresh"), SealedAccess: &access, AccessExpires: &expires, ConnectedAt: 1, ClientID: clientID}); err != nil {
			return err
		}
		return q.SaveOrgGoogleAccount(ctx, store.OrgGoogleAccount{Subject: "org", Email: "org@example.org", SealedRefresh: sl.Seal("org-refresh"), SealedAccess: sl.Seal("org-access"), ExpiresAt: expires, ClientID: clientID})
	}); err != nil {
		t.Fatal(err)
	}
}

type storedTokens struct{ userRefresh, userAccess, orgRefresh, orgAccess string }

func readTokens(t *testing.T, ce *connEnv) storedTokens {
	t.Helper()
	ctx := context.Background()
	u, err := ce.db.Read().GoogleTokenFor(ctx, "user-priya")
	if err != nil {
		t.Fatal(err)
	}
	org, err := ce.db.Read().OrgGoogleAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return storedTokens{u.SealedRefresh, *u.SealedAccess, org.SealedRefresh, org.SealedAccess}
}

// tokensOpen reports whether every stored token opens under sl.
func tokensOpen(t *testing.T, ce *connEnv, sl *calendar.Sealer) bool {
	t.Helper()
	st := readTokens(t, ce)
	for sealed, want := range map[string]string{st.userRefresh: "user-refresh", st.userAccess: "user-access", st.orgRefresh: "org-refresh", st.orgAccess: "org-access"} {
		if got, err := sl.Open(sealed); err != nil || got != want {
			return false
		}
	}
	return true
}

// keyOnly opens only what is sealed under the token sealing key: a server that knows no
// client secret at all.
func keyOnly() *calendar.Sealer { return calendar.NewKeyedSealer(connKey, "") }

// With the token sealing key, replacing or removing the client secret is a file change
// that leaves every grant usable: no stored token depends on the secret any more.
func TestRotatingTheClientSecretKeepsEveryGrant(t *testing.T) {
	ce := newConnEnv(t, map[string]string{managed.GoogleClientID: connClientID, managed.GoogleClientSecret: connOldSecret})
	// Grants stored before the sealing key existed: sealed under the old client secret.
	sealTokens(t, ce, calendar.NewSealer(connOldSecret), strp(connClientID))

	// A save that fails changes no file and no client. Rows it moved to the sealing key
	// first stay moved: that step is right whatever happens to the files.
	if _, err := ce.db.W.Exec(`CREATE TRIGGER fail_conn_audit BEFORE INSERT ON audit_log WHEN NEW.action='connection.updated' BEGIN SELECT RAISE(ABORT,'constraint: test audit failure'); END;`); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, "failed audit", ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}), 409)
	if _, err := ce.db.W.Exec(`DROP TRIGGER fail_conn_audit`); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(ce.dir); len(entries) != 0 {
		t.Fatalf("a failed save left files: %v", entries)
	}
	if ce.srv.google().ClientSecret != connOldSecret || !tokensOpen(t, ce, ce.srv.sealer()) {
		t.Fatal("a failed save changed the client or lost a token")
	}
	if !tokensOpen(t, ce, keyOnly()) {
		t.Fatal("the rows were not moved to the sealing key before the secret change")
	}

	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}))
	if ce.srv.google().ClientSecret != connSecret {
		t.Fatal("the new secret is not in use")
	}
	for label, sl := range map[string]*calendar.Sealer{"running server": ce.srv.sealer(), "server started later": calendar.NewKeyedSealer(connKey, connSecret), "key alone": keyOnly()} {
		if !tokensOpen(t, ce, sl) {
			t.Errorf("%s cannot open the stored tokens", label)
		}
	}
	if r := ce.mustOK(ce.get("/api/me/calendar", ce.officer())); r.at("google", "configured") != true || r.at("google", "needsReconnect") != false {
		t.Fatalf("calendar status: %s", r.Raw)
	}
	// Back to the host's secret, and then no client at all: still nothing to re-seal.
	ce.mustOK(ce.do("DELETE", "/api/settings/connections/google-oauth", nil, ce.owner))
	if ce.srv.google().ClientSecret != connOldSecret || !tokensOpen(t, ce, ce.srv.sealer()) {
		t.Fatal("after falling back to the host secret the tokens do not open")
	}
}

func TestRemovingTheOnlyClientKeepsGrantsForItsReturn(t *testing.T) {
	ce := newConnEnv(t, nil)
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connOldSecret}))
	sealTokens(t, ce, ce.srv.sealer(), strp(connClientID))
	cleared := ce.mustOK(ce.do("DELETE", "/api/settings/connections/google-oauth", nil, ce.owner))
	if cleared.at("reconnectRequired") != float64(0) || ce.srv.google() != nil {
		t.Fatalf("removing the only client: %s", cleared.Raw)
	}
	// The same client, with a new secret, comes back: everyone is still connected.
	saved := ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}))
	if saved.at("reconnectRequired") != float64(0) || !tokensOpen(t, ce, ce.srv.sealer()) {
		t.Fatalf("the client's return: %s", saved.Raw)
	}
}

// Rows sealed under the client secret move to the sealing key the first time they are
// read, each in place, and reading them again changes nothing.
func TestLegacyRowsMoveToTheSealingKeyAsTheyAreRead(t *testing.T) {
	ce := newConnEnv(t, nil)
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connOldSecret}))
	sealTokens(t, ce, calendar.NewSealer(connOldSecret), nil)
	ctx := context.Background()
	if tokensOpen(t, ce, keyOnly()) {
		t.Fatal("the legacy rows already open under the sealing key; the test proves nothing")
	}
	before := readTokens(t, ce)

	// The officer's access token is fresh: reading it moves only that value.
	if a, err := ce.srv.googleAccess(ctx, "user-priya"); err != nil || a != "user-access" {
		t.Fatalf("googleAccess: %q %v", a, err)
	}
	after := readTokens(t, ce)
	if after.userAccess == before.userAccess || after.userRefresh != before.userRefresh || after.orgAccess != before.orgAccess {
		t.Fatalf("only the value read should have moved: %+v", after)
	}
	if got, err := keyOnly().Open(after.userAccess); err != nil || got != "user-access" {
		t.Fatalf("the moved value does not open under the sealing key: %v", err)
	}
	// Idempotent: reading again leaves the row as it is.
	if _, err := ce.srv.googleAccess(ctx, "user-priya"); err != nil {
		t.Fatal(err)
	}
	if again := readTokens(t, ce); again != after {
		t.Fatal("a second read changed the row again")
	}
	// The organization's tokens move when the sync reads them.
	if a, err := ce.srv.orgAccess(ctx); err != nil || a != "org-access" {
		t.Fatalf("orgAccess: %q %v", a, err)
	}
	if got, err := keyOnly().Open(readTokens(t, ce).orgAccess); err != nil || got != "org-access" {
		t.Fatalf("the org access token was not moved: %v", err)
	}
	// A concurrent write that already replaced the value wins: the stale move is a no-op.
	n := 0
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		var err error
		n, err = q.ReplaceSealedToken(ctx, before.userAccess, "something-else")
		return err
	}); err != nil || n != 0 {
		t.Fatalf("a stale move replaced %d values: %v", n, err)
	}
}

// Without the sealing key, stored tokens depend on the client secret: the dashboard
// refuses to change or remove the client and names the commands that add the key.
func TestWithoutTheSealingKeyTheGoogleClientCannotChange(t *testing.T) {
	ce := newConnEnv(t, map[string]string{managed.GoogleClientID: connClientID, managed.GoogleClientSecret: connOldSecret}, withoutSealingKey)
	sealTokens(t, ce, calendar.NewSealer(connOldSecret), nil)
	before := readTokens(t, ce)
	for _, r := range []reply{
		ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}),
		ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}, "reconnect", true, "force", true),
		ce.do("DELETE", "/api/settings/connections/google-oauth?reconnect=true", nil, ce.owner),
	} {
		expectStatus(t, "change without the sealing key", r, 409)
		if r.str("error", "details", "reason") != "sealing_key_missing" || !strings.Contains(r.str("error", "message"), "scripts/setup host --yes") || len(r.list("error", "details", "enableCommands")) != 3 {
			t.Fatalf("refusal: %s", r.Raw)
		}
	}
	if entries, _ := os.ReadDir(ce.dir); len(entries) != 0 {
		t.Fatalf("a refused change wrote files: %v", entries)
	}
	if ce.srv.google().ClientSecret != connOldSecret || readTokens(t, ce) != before || !tokensOpen(t, ce, calendar.NewSealer(connOldSecret)) {
		t.Fatal("a refused change touched the client or the tokens")
	}
	if c := ce.conn("google-oauth"); !strings.Contains(c["note"].(string), "token sealing key") {
		t.Fatalf("the page does not say why: %v", c["note"])
	}
	// Reading works as before the key existed, and other connections still save.
	if a, err := ce.srv.googleAccess(context.Background(), "user-priya"); err != nil || a != "user-access" {
		t.Fatalf("googleAccess: %q %v", a, err)
	}
	ce.mustOK(ce.put("discord-bot", map[string]any{"token": connBot}))
}

// Google accepts a grant only from the client that issued it. A different client ID, by
// a save or by a removal that falls back to the host's client, needs the owner's
// confirmation, reports who must reconnect, and those grants then say so.
func TestAnotherClientIDNeedsConfirmationAndMarksGrants(t *testing.T) {
	ce := newConnEnv(t, map[string]string{managed.GoogleClientID: connOtherClientID, managed.GoogleClientSecret: connOldSecret})
	ctx := context.Background()
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}, "reconnect", true))
	// Grants issued by the dashboard's client; one from before the client was recorded.
	sealTokens(t, ce, ce.srv.sealer(), nil)
	if err := ce.srv.AdoptGoogleGrants(ctx); err != nil {
		t.Fatal(err)
	}

	// Removing the saved client falls back to the host's, another client ID.
	r := ce.do("DELETE", "/api/settings/connections/google-oauth", nil, ce.owner)
	expectStatus(t, "fallback to another client", r, 409)
	if r.str("error", "details", "reason") != "reconnect_required" || r.at("error", "details", "accounts") != float64(2) {
		t.Fatalf("refusal: %s", r.Raw)
	}
	// So does saving another client ID.
	r = ce.put("google-oauth", map[string]any{"clientId": connOtherClientID, "clientSecret": connSecret})
	expectStatus(t, "another client ID", r, 409)
	if ce.srv.google().ClientID != connClientID {
		t.Fatal("a refused change put another client in use")
	}
	if _, err := ce.srv.googleAccess(ctx, "user-priya"); err != nil {
		t.Fatalf("the grant stopped working after a refused change: %v", err)
	}
	// A secret change of the same client needs no confirmation.
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connOldSecret}))

	saved := ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connOtherClientID, "clientSecret": connSecret}, "reconnect", true))
	if saved.at("reconnectRequired") != float64(2) {
		t.Fatalf("confirmed change: %s", saved.Raw)
	}
	if _, err := ce.srv.googleAccess(ctx, "user-priya"); !errors.Is(err, calendar.ErrGoogleRevoked) {
		t.Fatalf("a grant of the old client is used with the new one: %v", err)
	}
	if _, err := ce.srv.orgAccess(ctx); !errors.Is(err, calendar.ErrGoogleRevoked) {
		t.Fatalf("org grant of the old client: %v", err)
	}
	if r := ce.mustOK(ce.get("/api/me/calendar", ce.officer())); r.at("google", "connected") != true || r.at("google", "needsReconnect") != true {
		t.Fatalf("the officer is not told to reconnect: %s", r.Raw)
	}
	if r := ce.mustOK(ce.get("/api/settings/org-google/status", ce.owner)); r.at("needsReconnect") != true {
		t.Fatalf("the org calendar is not marked: %s", r.Raw)
	}
	// The test clock is fixed, so rows tie on time: look for the confirmed change among them.
	rows, err := ce.db.Read().Audit(ctx, store.AuditFilter{EntityType: "connection", EntityID: connGoogleOAuth, Limit: 50})
	recorded := false
	for _, row := range rows {
		recorded = recorded || (row.AfterJSON != nil && strings.Contains(*row.AfterJSON, `"googleAccountsToReconnect":2`))
	}
	if err != nil || !recorded {
		t.Fatalf("the audit log does not record who must reconnect: %v", err)
	}
	// The tokens themselves are intact: switching back to the old client needs no reconnect.
	back := ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}))
	if back.at("reconnectRequired") != float64(0) {
		t.Fatalf("back to the issuing client: %s", back.Raw)
	}
	if _, err := ce.srv.googleAccess(ctx, "user-priya"); err != nil {
		t.Fatalf("the grant does not work with its own client again: %v", err)
	}
}

// A consent that began under the old client and comes back after the client changed is
// refused before the code is exchanged, and nothing is stored.
func TestALateCallbackFromTheOldClientIsRefused(t *testing.T) {
	ce := newConnEnv(t, nil)
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}))
	officer := ce.officer()
	start := func() (actor, string) {
		t.Helper()
		r := ce.get("/api/me/calendar/google/connect", officer)
		if r.Status != http.StatusFound {
			t.Fatalf("connect: %d %s", r.Status, r.Raw)
		}
		who := officer
		state := ""
		for _, c := range (&http.Response{Header: r.Header}).Cookies() {
			who.cookies = append(who.cookies, c)
			if strings.HasSuffix(c.Name, googleStateName) {
				state = c.Value
			}
		}
		if state == "" {
			t.Fatal("no state cookie")
		}
		return who, state
	}
	callback := func(who actor, state string) string {
		t.Helper()
		r := ce.get("/auth/google/callback?state="+url.QueryEscape(state)+"&code=the-code", who)
		if r.Status != http.StatusFound {
			t.Fatalf("callback: %d %s", r.Status, r.Raw)
		}
		return r.Header.Get("Location")
	}
	exchanges := func() int { return ce.fake.count("POST oauth2.googleapis.com/token") }

	// Control: under the same client the callback goes on to exchange the code.
	who, state := start()
	n := exchanges()
	callback(who, state)
	if exchanges() != n+1 {
		t.Fatal("the control callback did not exchange the code")
	}

	who, state = start()
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connOtherClientID, "clientSecret": connSecret}))
	n = exchanges()
	if loc := callback(who, state); !strings.Contains(loc, "google=failed") {
		t.Fatalf("late callback landed on %q", loc)
	}
	if exchanges() != n {
		t.Fatal("the late callback exchanged its code with the new client")
	}
	if _, err := ce.db.Read().GoogleTokenFor(context.Background(), "user-priya"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a grant was stored: %v", err)
	}
	// The check inside the storing transaction catches a change after the exchange too.
	g := *ce.srv.google()
	g.ClientID = connClientID
	if err := ce.srv.bindsClient(connClientID, &g); !errors.Is(err, errClientChanged) {
		t.Fatalf("bindsClient after a change: %v", err)
	}
}
