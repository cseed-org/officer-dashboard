package hostfiles

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The secret directory mounts in the layout are the ones compose.cloudflare.yml makes.
func TestMountsMatchTheComposeFile(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "compose.cloudflare.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose := string(raw)
	for _, m := range append(slices.Clone(Mounts), Mount{EnvFile: "dashboard.env", Host: ManagedDir.Path, Container: ManagedMount}) {
		mount := "source: ./" + m.Host + "\n        target: " + m.Container + "\n"
		if !strings.Contains(strings.ReplaceAll(compose, "\r\n", "\n"), mount) {
			t.Errorf("compose.cloudflare.yml does not mount ./%s at %s", m.Host, m.Container)
		}
		if !strings.Contains(compose, "env_file: "+m.EnvFile) {
			t.Errorf("compose.cloudflare.yml has no service reading %s", m.EnvFile)
		}
	}
}

func TestHostPath(t *testing.T) {
	for _, c := range []struct {
		file, value, want string
		ok                bool
	}{
		{".env", "./secrets/tunnel-token", "secrets/tunnel-token", true},
		{".env", "secrets/other", "secrets/other", true},
		{".env", "./secrets/../prod-image.env", "", false},
		{".env", "/etc/tunnel-token", "", false},
		{"dashboard.env", "/run/secrets/app/google-oauth-client-secret", "secrets/app/google-oauth-client-secret", true},
		{"dashboard.env", "/run/secrets/app/../../../etc/passwd", "", false},
		{"dashboard.env", "/run/secrets/backup/bearer", "", false}, // the dashboard does not mount secrets/backup
		{"backup.env", "/run/secrets/backup/bearer", "secrets/backup/bearer", true},
		{"backup.env", "/home/admin/key", "", false},
		{"dashboard.env", "", "", false},
	} {
		got, ok := HostPath(c.file, c.value)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("HostPath(%s, %q) = %q, %v; want %q, %v", c.file, c.value, got, ok, c.want, c.ok)
		}
	}
}

func TestAdminFileKind(t *testing.T) {
	for base, want := range map[string]string{
		"services-access-client-secret":                                  "secret",
		"services-access-client-secret.20261127T120000.000000000Z":       "set-aside",
		"services-access-client-secret.20261127T120000.000000000Z-2":     "set-aside",
		"services-access-client-secret.20261127T120000.000000000Z.about": "note",
		".services.tmp-123":  "",
		"Notes.txt":          "",
		"x.20261127T120000Z": "",
	} {
		if got := AdminFileKind(base); got != want {
			t.Errorf("AdminFileKind(%q) = %q, want %q", base, got, want)
		}
	}
}
