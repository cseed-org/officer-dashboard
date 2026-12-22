package api

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/store"
)

// saveOrgAccount stores a connected organization calendar account sealed under secret,
// with an access token that has expired, so the next orgAccess refreshes it.
func saveOrgAccount(t *testing.T, ce *connEnv, secret string) {
	t.Helper()
	ctx := context.Background()
	sl := calendar.NewSealer(secret)
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		return q.SaveOrgGoogleAccount(ctx, store.OrgGoogleAccount{Subject: "org", Email: "org@example.org", SealedRefresh: sl.Seal("org-refresh"), SealedAccess: sl.Seal("org-access"), ExpiresAt: 1})
	}); err != nil {
		t.Fatal(err)
	}
}

// Review finding 5: a refresh of the organization calendar's token that is waiting for
// Google while the client secret is replaced must not write the old sealed refresh token
// back over the stored one. A server started afterwards knows only the new secret.
func TestOrgRefreshDuringRotationKeepsTheResealedRefreshToken(t *testing.T) {
	ce := newConnEnv(t, nil)
	ctx := context.Background()
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connOldSecret}))
	saveOrgAccount(t, ce, connOldSecret)

	rotated := false
	ce.fake.mu.Lock()
	ce.fake.onToken = func() {
		// Google is answering the refresh; meanwhile an owner replaces the secret.
		r := ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret})
		rotated = r.Status == http.StatusOK
	}
	ce.fake.mu.Unlock()
	if _, err := ce.srv.orgAccess(ctx); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if !rotated {
		t.Fatal("the rotation during the refresh did not succeed")
	}
	a, err := ce.db.Read().OrgGoogleAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	restarted := calendar.NewKeyedSealer(connKey, connSecret)
	if plain, err := restarted.Open(a.SealedRefresh); err != nil || plain != "org-refresh" {
		t.Fatalf("after the refresh the stored refresh token no longer opens under the new secret: %v", err)
	}
	if plain, err := restarted.Open(a.SealedAccess); err != nil || plain != "sa-access" {
		t.Fatalf("the refreshed access token is not sealed under the new secret: %v", err)
	}
}

// Review finding 5, second case: a token refresh that read its row under the old secret
// and writes after the change. Tokens are sealed with the sealing key, which the change
// does not touch, so the row is readable by a server that knows only the new secret.
func TestOfficerRefreshDuringRotationIsSealedUnderTheNewSecret(t *testing.T) {
	ce := newConnEnv(t, nil)
	ctx := context.Background()
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connOldSecret}))
	old := calendar.NewSealer(connOldSecret)
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		return saveGoogleToken(ctx, q, store.GoogleToken{UserID: "user-priya", SealedRefresh: old.Seal("user-refresh"), ConnectedAt: 1})
	}); err != nil {
		t.Fatal(err)
	}
	ce.fake.mu.Lock()
	ce.fake.onToken = func() {
		ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}))
	}
	ce.fake.mu.Unlock()
	if _, err := ce.srv.googleAccess(ctx, "user-priya"); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	u, err := ce.db.Read().GoogleTokenFor(ctx, "user-priya")
	if err != nil {
		t.Fatal(err)
	}
	restarted := calendar.NewKeyedSealer(connKey, connSecret)
	if plain, err := restarted.Open(*u.SealedAccess); err != nil || plain != "sa-access" {
		t.Fatalf("the access token written after the change is not sealed under the new secret: %v", err)
	}
	if plain, err := restarted.Open(u.SealedRefresh); err != nil || plain != "user-refresh" {
		t.Fatalf("refresh token: %v", err)
	}
}

// Review finding 4: removing the OAuth client while background refreshes run must never
// crash the server. The workers read the client once per operation.
func TestClearingTheGoogleClientDuringRefreshesDoesNotPanic(t *testing.T) {
	ce := newConnEnv(t, nil)
	ctx := context.Background()
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connOldSecret}))
	saveOrgAccount(t, ce, connOldSecret)
	old := calendar.NewSealer(connOldSecret)
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		return saveGoogleToken(ctx, q, store.GoogleToken{UserID: "user-priya", SealedRefresh: old.Seal("user-refresh"), ConnectedAt: 1})
	}); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	panics := make(chan any, 4)
	worker := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if p := recover(); p != nil {
					panics <- p
				}
			}()
			for {
				select {
				case <-stop:
					return
				default:
				}
				fn()
			}
		}()
	}
	worker(func() {
		_, _ = ce.srv.orgAccess(ctx)
		// Expire the access token again so every call refreshes.
		_ = ce.db.Write(ctx, func(q *store.Queries) error { return q.Exec(ctx, `UPDATE org_google_account SET expires_at=1`) })
	})
	worker(func() {
		_, _ = ce.srv.googleAccess(ctx, "user-priya")
		_ = ce.db.Write(ctx, func(q *store.Queries) error {
			return q.Exec(ctx, `UPDATE google_calendar_tokens SET access_expires_at=1`)
		})
	})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(panics) == 0 {
		ce.do("DELETE", "/api/settings/connections/google-oauth?reconnect=true", nil, ce.owner)
		ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connOldSecret}, "reconnect", true)
	}
	close(stop)
	wg.Wait()
	select {
	case p := <-panics:
		t.Fatalf("a refresh panicked when the client was removed: %v", p)
	default:
	}
}
