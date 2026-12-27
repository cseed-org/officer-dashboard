package setup

import (
	"strings"
	"testing"

	"officerdashboard/internal/setup/cffake"
)

// The Discord role bot's path and token don't hold the stack or the Access settings.
func TestApplyAcceptsTheRoleBot(t *testing.T) {
	r := newApplyRig(t, cffake.WithRoleBot())
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 0 || strings.Contains(res.stdout, "Do not start the stack") {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	for _, key := range verifyKeys {
		if !strings.Contains(r.file("dashboard.env"), "\n"+key+"=") {
			t.Errorf("%s not written", key)
		}
	}
}
