package api

import (
	"context"
	"errors"
	"testing"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/store"
)

// Final review item 2: when the key check cannot complete, the run is treated as a
// mismatch: nothing sealed is written and the Google client cannot change.
func TestTheSealingKeyCheckFailsClosed(t *testing.T) {
	t.Parallel()
	ce := newConnEnv(t, map[string]string{managed.GoogleClientID: connClientID, managed.GoogleClientSecret: connOldSecret})
	sealTokens(t, ce, calendar.NewSealer(connOldSecret), nil)
	before := readTokens(t, ce)
	if _, err := ce.db.W.Exec(`DROP TABLE token_sealing_key_check`); err != nil {
		t.Fatal(err)
	}
	if err := ce.restart(t); err == nil {
		t.Fatal("a failed key check was not reported")
	}
	if err := ce.srv.sealedWrite(context.Background(), func(*calendar.Sealer, *store.Queries) error { return nil }); !errors.Is(err, errSealingKeyMismatch) {
		t.Fatalf("sealedWrite after a failed check: %v", err)
	}
	_, _ = ce.srv.googleAccess(context.Background(), "user-priya") // no lazy move either
	if readTokens(t, ce) != before {
		t.Fatal("tokens were rewritten after a failed key check")
	}
	expectStatus(t, "client change after a failed check", ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}), 409)
}

// Final review item 4: a database without Google tokens has nothing to protect: no
// fingerprint is recorded, and a recorded one for another key does not pause Google.
func TestNoGoogleTokensNoFingerprintNoPause(t *testing.T) {
	t.Parallel()
	ce := newConnEnv(t, map[string]string{managed.GoogleClientID: connClientID, managed.GoogleClientSecret: connOldSecret})
	ctx := context.Background()
	if err := ce.restart(t); err != nil {
		t.Fatal(err)
	}
	if _, err := ce.db.Read().SealingKeyFingerprint(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a fingerprint was recorded with no tokens: %v", err)
	}
	// A restored database (no tokens) that recorded another key.
	if err := ce.db.Write(ctx, func(q *store.Queries) error {
		return q.SetSealingKeyFingerprint(ctx, calendar.SealingKeyFingerprint([]byte("another key, 32 bytes long......")), 1)
	}); err != nil {
		t.Fatal(err)
	}
	if err := ce.restart(t); err != nil {
		t.Fatalf("Google was paused with no tokens: %v", err)
	}
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}))
	if _, err := ce.db.Read().SealingKeyFingerprint(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the stale fingerprint was kept: %v", err)
	}
	// Once tokens exist, the next start records the key in use.
	sealTokens(t, ce, ce.srv.sealer(), strp(connClientID))
	if err := ce.restart(t); err != nil {
		t.Fatal(err)
	}
	if fp, err := ce.db.Read().SealingKeyFingerprint(ctx); err != nil || fp != calendar.SealingKeyFingerprint(connKey) {
		t.Fatalf("fingerprint with tokens: %q %v", fp, err)
	}
}

// Final review nit: while a client change is under way (including undoing a failed one),
// a callback cannot bind a grant to either client.
func TestNoCallbackBindsDuringAClientChange(t *testing.T) {
	t.Parallel()
	ce := newConnEnv(t, nil)
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}))
	g := ce.srv.google()
	if err := ce.srv.bindsClient(connClientID, g); err != nil {
		t.Fatalf("control: %v", err)
	}
	ce.srv.clientChanging.Store(true)
	defer ce.srv.clientChanging.Store(false)
	if err := ce.srv.bindsClient(connClientID, g); !errors.Is(err, errClientChanged) {
		t.Fatalf("a callback bound during a change: %v", err)
	}
}
