//go:build unix

package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"officerdashboard/internal/setup/cfprovision"
	"officerdashboard/internal/setup/hostfiles"
)

// A secret that is in its file but could not be flushed to disk is not reported to the
// engine as lost, which would tell the admin to rotate a valid token.
func TestAnUnflushedSecretIsNotReportedLost(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any directory")
	}
	dir := t.TempDir()
	secrets := filepath.Join(dir, "secrets")
	for _, d := range hostfiles.Dirs {
		if err := os.MkdirAll(filepath.Join(dir, d.Path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(secrets, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(secrets, 0o700) })
	sink := newHostSecretSink(dir, &memOwner{}, nil)
	err := sink.Store(context.Background(), cfprovision.Secret{Name: cfprovision.SecretTunnelToken, ResourceID: "t-1", Value: sentinel("tunnel")})
	var kept *cfprovision.IncompleteSecretError
	if !errors.As(err, &kept) {
		t.Fatalf("got %v", err)
	}
	if held, err := sink.Has(context.Background(), cfprovision.SecretTunnelToken); err != nil || !held {
		t.Fatalf("a re-run does not find it: %v %v", held, err)
	}
}
