package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/setup/cffake"
	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/kit"
)

// Review N-5 of #133: an apply that reads back ok records the service tokens' names and
// expiry dates, and the name prefix, in setup-state.json (no secret), mode 0600; the
// recovery kit then shows them. Keys it does not own are kept.
func TestApplyRecordsTheTokensInSetupState(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	path := filepath.Join(r.dir, hostfiles.StateFile)
	if err := os.WriteFile(path, []byte(`{"kept_key":"kept value"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := r.run(append([]string{"--yes"}, groupArgs...)...); res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %04o, want 0600", info.Mode().Perm())
	}
	raw, _ := os.ReadFile(path)
	var state map[string]any
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{
		"kept_key":              "kept value",
		kit.StateNamePrefix:     "",
		kit.StateServicesName:   "officer-dashboard services",
		kit.StateBackupsName:    "dashboard-backups-host",
		kit.StateServicesExpiry: "2126-11-27T00:00:00Z",
		kit.StateBackupsExpiry:  "2126-11-27T00:00:00Z",
	} {
		if state[k] != want {
			t.Errorf("%s = %v, want %q", k, state[k], want)
		}
	}
	if r.isSecretFromCloudflare(string(raw)) {
		t.Fatal("setup-state.json holds a secret")
	}
	var b strings.Builder
	_ = kit.WriteList(&b, kit.Read(r.dir, true), true)
	if !strings.Contains(b.String(), "dashboard-backups-host: 2126-11-27T00:00:00Z") {
		t.Errorf("the kit does not show the recorded expiry:\n%s", b.String())
	}
}

func TestApplyLeavesAStateFileItCannotReadAlone(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	path := filepath.Join(r.dir, hostfiles.StateFile)
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 0 || !strings.Contains(res.stderr, "is not a JSON object; left alone") {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "not json" {
		t.Fatal("the file was changed")
	}
}
