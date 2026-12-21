//go:build unix

package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/setup/cffake"
	"officerdashboard/internal/setup/cfprovision"
	"officerdashboard/internal/setup/hostfiles"
)

// unflushable makes rel under dir take new files that cannot be flushed: a directory that
// cannot be opened for reading.
func unflushable(t *testing.T, dir, rel string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads any directory")
	}
	for _, d := range append([]hostfiles.DirSpec{hostfiles.AdminDir}, hostfiles.Dirs...) {
		if err := os.MkdirAll(filepath.Join(dir, d.Path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, rel)
	if err := os.Chmod(path, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

// A secret that is in its file but could not be flushed to disk is not reported as lost,
// which would tell the admin to rotate a valid token, nor as kept only in part.
func TestAnUnflushedSecretIsNotReportedLost(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	unflushable(t, r.dir, "secrets")
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 1 || !strings.Contains(res.stderr, "is on the host") || !strings.Contains(res.stderr, "tunnel-token: written, but flushing its directory failed") {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	for _, bad := range []string{"now lost", "only in part", "NOT stored"} {
		if strings.Contains(res.stderr, bad) {
			t.Errorf("stderr says %q:\n%s", bad, res.stderr)
		}
	}
	if err := os.Chmod(filepath.Join(r.dir, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if again := r.run(append([]string{"--yes"}, groupArgs...)...); again.code != 0 || r.creates("/cfd_tunnel") != 1 {
		t.Fatalf("re-run: exit %d, %d tunnels\n%s", again.code, r.creates("/cfd_tunnel"), again.stderr)
	}
}

// A client secret that could not be flushed does not keep its client ID off the host.
func TestAnUnflushedClientSecretStillGetsItsClientID(t *testing.T) {
	dir := t.TempDir()
	unflushable(t, dir, "secrets/admin")
	sec := cfprovision.Secret{Name: cfprovision.SecretServicesToken, ResourceID: "st-1", ClientID: sentinel("id"), Value: sentinel("services")}
	err := newHostSecretSink(dir, &memOwner{}, nil).Store(context.Background(), sec)
	var kept *cfprovision.IncompleteSecretError
	if !errors.As(err, &kept) {
		t.Errorf("got %v", err)
	}
	for rel, want := range map[string]string{"services-access-client-secret": sec.Value, "services-access-client-id": sec.ClientID} {
		if got, err := os.ReadFile(filepath.Join(dir, "secrets/admin", rel)); err != nil || string(got) != want {
			t.Errorf("%s: %v, or not the value", rel, err)
		}
	}
}

// A value set aside beside an existing file is still "not in place" when only its flush failed.
func TestAnUnflushedSetAsideSecretIsStillNotInPlace(t *testing.T) {
	dir := t.TempDir()
	unflushable(t, dir, "secrets/admin")
	if err := os.WriteFile(filepath.Join(dir, "secrets/tunnel-token"), []byte("old"), 0o400); err != nil {
		t.Fatal(err)
	}
	err := newHostSecretSink(dir, &memOwner{}, nil).Store(context.Background(), cfprovision.Secret{Name: cfprovision.SecretTunnelToken, ResourceID: "t-1", Value: sentinel("tunnel")})
	var nip *cfprovision.NotInPlaceError
	if !errors.As(err, &nip) || !strings.Contains(nip.Detail, "mv secrets/admin/tunnel-token.") || !strings.Contains(nip.Detail, "flushing its directory failed") {
		t.Fatalf("got %v", err)
	}
}
