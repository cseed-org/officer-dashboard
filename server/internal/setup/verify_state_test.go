package setup

import (
	"os"
	"strings"
	"testing"

	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/verify"
)

type disappearingOwner struct{ memOwner }

func (*disappearingOwner) Owner(path string) (hostfiles.IDs, error) {
	if err := os.Remove(path); err != nil {
		return hostfiles.IDs{}, err
	}
	return hostfiles.IDs{}, os.ErrNotExist
}

func TestVerifyStateOwnerLookupFailure(t *testing.T) {
	v := newVerifyInstall(t)
	run := verifyRun{dir: v.dir, deps: Deps{Owner: &disappearingOwner{}}}
	run.stateFile()
	c := run.report.Checks[0]
	if c.Status != verify.Problem || !strings.Contains(c.Found, "owner lookup failed") {
		t.Fatalf("%+v", c)
	}
}
