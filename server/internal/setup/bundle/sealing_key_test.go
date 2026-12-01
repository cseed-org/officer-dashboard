package bundle

import (
	"strings"
	"testing"
)

// The token sealing key seals the stored Google tokens: an export carries it with its
// role, and stops when dashboard.env names it somewhere the bundle cannot reach.
func TestExportCarriesTheTokenSealingKey(t *testing.T) {
	dir, o := checkout(t), &memOwner{}
	files := installFiles()
	files["dashboard.env"] = fakeFile{files["dashboard.env"].data + "TOKEN_SEALING_KEY_FILE=/run/secrets/app/token-sealing-key\n", 0o640, root}
	files["secrets/app/token-sealing-key"] = fakeFile{strings.Repeat("ab", 32) + "\n", 0o400, app}
	populate(t, dir, o, files)
	b, err := Collect(dir, o, Options{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range b.Manifest.Entries {
		if e.Path == "secrets/app/token-sealing-key" {
			found = e.Role == "token-sealing-key" || e.Role == "token sealing key"
		}
	}
	if !found {
		t.Fatalf("the key is not in the bundle with its role: %+v", b.Manifest.Entries)
	}

	files["dashboard.env"] = fakeFile{strings.ReplaceAll(files["dashboard.env"].data, "/run/secrets/app/token-sealing-key", "/etc/sealing-key"), 0o640, root}
	dir = checkout(t)
	populate(t, dir, o, files)
	if _, err := Collect(dir, o, Options{}); err == nil || !strings.Contains(err.Error(), "token sealing key seals the stored Google tokens") {
		t.Fatalf("a key outside the bundle: %v", err)
	}
}
