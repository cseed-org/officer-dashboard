package api

import (
	"context"
	"os"
	"testing"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/store"
)

// restartLive makes the server's Google client what a new process would build: from the
// files and host values alone, knowing no earlier secret.
func restartLive(ce *connEnv) {
	values, _ := ce.srv.connValues()
	lc := *ce.srv.live.Load()
	lc.google, lc.sealer = nil, nil
	if id, secret := values[managed.GoogleClientID], values[managed.GoogleClientSecret]; id != "" && secret != "" {
		lc.google = calendar.NewGoogle(id, secret, "http://localhost:8090/auth/google/callback")
		lc.sealer = calendar.NewSealer(secret)
	}
	ce.srv.live.Store(&lc)
}

func sealTokens(t *testing.T, ce *connEnv, secret string) {
	t.Helper()
	ctx := context.Background()
	sl := calendar.NewSealer(secret)
	access := sl.Seal("user-access")
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		if err := q.SaveGoogleToken(ctx, store.GoogleToken{UserID: "user-priya", SealedRefresh: sl.Seal("user-refresh"), SealedAccess: &access, ConnectedAt: 1}); err != nil {
			return err
		}
		return q.SaveOrgGoogleAccount(ctx, store.OrgGoogleAccount{Subject: "org", Email: "org@example.org", SealedRefresh: sl.Seal("org-refresh"), SealedAccess: sl.Seal("org-access"), ExpiresAt: 1})
	}); err != nil {
		t.Fatal(err)
	}
}

// tokensOpen reports whether both stored refresh tokens open under sl.
func tokensOpen(t *testing.T, ce *connEnv, sl *calendar.Sealer) bool {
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
	a, err1 := sl.Open(u.SealedRefresh)
	b, err2 := sl.Open(org.SealedRefresh)
	return err1 == nil && err2 == nil && a == "user-refresh" && b == "org-refresh"
}

// Review finding 1: the process stops in the middle of replacing the client secret. Each
// case writes the state the files and database are in at that point, then starts again.
// The stored tokens must open under the secret in effect after the restart.
func TestAnInterruptedSecretChangeIsSettledAtStart(t *testing.T) {
	host := map[string]string{managed.GoogleClientID: connClientID, managed.GoogleClientSecret: connOldSecret}
	const changeID = "0f6c7d1e-4b8a-4e7a-9c1d-2b3a4c5d6e7f"
	before := managed.Files{managed.GoogleClientID: nil, managed.GoogleClientSecret: nil}
	after := managed.Files{managed.GoogleClientID: strp(connClientID), managed.GoogleClientSecret: strp(connSecret)}
	cases := []struct {
		name       string
		files      map[string]string // the managed files on disk when the process stopped
		committed  bool
		wantSecret string
	}{
		{"journal written, no file renamed", nil, false, connOldSecret},
		{"between the two renames", map[string]string{managed.GoogleClientID: connClientID}, false, connOldSecret},
		{"files renamed, transaction not committed", map[string]string{managed.GoogleClientID: connClientID, managed.GoogleClientSecret: connSecret}, false, connOldSecret},
		{"committed, journal not removed", map[string]string{managed.GoogleClientID: connClientID, managed.GoogleClientSecret: connSecret}, true, connSecret},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ce := newConnEnv(t, host)
			ctx := context.Background()
			sealTokens(t, ce, connOldSecret)
			dir := managed.Dir{Path: ce.dir}
			if err := dir.BeginChange(managed.Change{ID: changeID, Connection: connGoogleOAuth, Before: before, After: after}); err != nil {
				t.Fatal(err)
			}
			if len(tc.files) > 0 {
				if _, err := dir.Write(tc.files); err != nil {
					t.Fatal(err)
				}
			}
			if tc.committed {
				id := connGoogleOAuth
				next := calendar.NewSealer(connSecret).WithEarlier(calendar.NewSealer(connOldSecret))
				if err := ce.db.Write(ctx, func(q *store.Queries) error {
					if _, _, err := q.ResealGoogleTokens(ctx, next.Reseal); err != nil {
						return err
					}
					return q.InsertAudit(ctx, store.AuditEntry{ID: changeID, Action: "connection.updated", EntityType: "connection", EntityID: &id, CreatedAt: store.Ms(ce.clock.UnixMilli())})
				}); err != nil {
					t.Fatal(err)
				}
			}
			restartLive(ce)
			if _, renamed := tc.files[managed.GoogleClientSecret]; renamed && !tc.committed && tokensOpen(t, ce, ce.srv.sealer()) {
				// What the previous release did: start with the new secret and nothing else.
				t.Fatal("the simulated stop did not strand the tokens; the case proves nothing")
			}
			if err := ce.srv.RecoverConnections(ctx); err != nil {
				t.Fatalf("recover: %v", err)
			}
			if g := ce.srv.google(); g == nil || g.ClientSecret != tc.wantSecret || g.ClientID != connClientID {
				t.Fatalf("client after recovery: %+v", g)
			}
			if !tokensOpen(t, ce, ce.srv.sealer()) {
				t.Fatal("the running server cannot open the stored tokens")
			}
			// A later start knows only the secret in effect.
			if !tokensOpen(t, ce, calendar.NewSealer(tc.wantSecret)) {
				t.Fatal("the stored tokens are not sealed under the secret in effect")
			}
			if c, err := dir.PendingChange(); c != nil || err != nil {
				t.Fatalf("the journal is still there: %v", err)
			}
			if tc.committed != dir.Saved(managed.GoogleClientSecret) || tc.committed != dir.Saved(managed.GoogleClientID) {
				t.Fatalf("files after recovery: id %v secret %v", dir.Saved(managed.GoogleClientID), dir.Saved(managed.GoogleClientSecret))
			}
		})
	}
}

// A commit that fails after the files were written, and whose undo fails too, leaves the
// journal; the next change settles it first instead of building on mixed files.
func TestAJournalLeftBehindIsSettledByTheNextChange(t *testing.T) {
	ce := newConnEnv(t, map[string]string{managed.GoogleClientID: connClientID, managed.GoogleClientSecret: connOldSecret})
	sealTokens(t, ce, connOldSecret)
	dir := managed.Dir{Path: ce.dir}
	if err := dir.BeginChange(managed.Change{ID: "1b2c3d4e-0000-4000-8000-000000000000", Connection: connGoogleOAuth,
		Before: managed.Files{managed.GoogleClientID: nil, managed.GoogleClientSecret: nil},
		After:  managed.Files{managed.GoogleClientID: strp(connClientID), managed.GoogleClientSecret: strp(connSecret)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := dir.Write(map[string]string{managed.GoogleClientSecret: connSecret}); err != nil {
		t.Fatal(err)
	}
	// An unrelated change settles the Google one first, then goes ahead.
	ce.mustOK(ce.put("discord-bot", map[string]any{"token": connBot}))
	if dir.Saved(managed.GoogleClientSecret) {
		t.Fatal("the uncommitted secret file was kept")
	}
	if !tokensOpen(t, ce, calendar.NewSealer(connOldSecret)) || !tokensOpen(t, ce, ce.srv.sealer()) {
		t.Fatal("tokens do not open under the secret in effect")
	}
	if entries, _ := os.ReadDir(ce.dir); len(entries) != 1 {
		t.Fatalf("files left: %v", entries)
	}
}

// Review finding 2: removing the only OAuth client discards the key every stored Google
// token is sealed with. It is refused unless the owner confirms that everyone must
// reconnect, and a later client that cannot open the tokens is not reported as keeping them.
func TestClearingTheOnlyGoogleClientRequiresConfirmation(t *testing.T) {
	ce := newConnEnv(t, nil)
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connOldSecret}))
	sealTokens(t, ce, connOldSecret)

	r := ce.do("DELETE", "/api/settings/connections/google-oauth", nil, ce.owner)
	expectStatus(t, "clear with connected accounts", r, 409)
	if r.str("error", "details", "reason") != "reconnect_required" || r.at("error", "details", "accounts") != float64(2) {
		t.Fatalf("refusal: %s", r.Raw)
	}
	if !ce.srv.cfg.Connections.Dir.Saved(managed.GoogleClientSecret) || ce.srv.google() == nil {
		t.Fatal("the refused removal changed the files or the client")
	}
	if entries, _ := os.ReadDir(ce.dir); len(entries) != 2 {
		t.Fatalf("a refused change left files: %v", entries)
	}

	cleared := ce.mustOK(ce.do("DELETE", "/api/settings/connections/google-oauth?reconnect=true", nil, ce.owner))
	if cleared.at("reconnectRequired") != float64(2) || ce.srv.google() != nil {
		t.Fatalf("confirmed removal: %s", cleared.Raw)
	}

	// A different client cannot open the tokens: refused, then saved only when confirmed.
	r = ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret})
	expectStatus(t, "new client that cannot open the tokens", r, 409)
	if r.str("error", "details", "reason") != "reconnect_required" {
		t.Fatalf("refusal: %s", r.Raw)
	}
	if ce.srv.google() != nil {
		t.Fatal("the refused save put a client in use")
	}
	// The same client again opens them: nobody has to reconnect.
	saved := ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connOldSecret}))
	if saved.at("reconnectRequired") != float64(0) || !tokensOpen(t, ce, ce.srv.sealer()) {
		t.Fatalf("re-adding the same client: %s", saved.Raw)
	}
	// A confirmed save of a client that cannot open them reports who must reconnect.
	ce.mustOK(ce.do("DELETE", "/api/settings/connections/google-oauth?reconnect=true", nil, ce.owner))
	saved = ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}, "reconnect", true))
	if saved.at("reconnectRequired") != float64(2) || ce.srv.google() == nil {
		t.Fatalf("confirmed save: %s", saved.Raw)
	}
}
