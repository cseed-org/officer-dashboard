package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/setup/kit"
	"officerdashboard/internal/setup/kit/kittest"
)

// Review F-2 of #133: `setup host --age-recipient` reads BACKUP_AGE_RECIPIENT the strict
// way the kit does, so it never replaces a recipient in any spelling, and writes over only
// the empty value and the shipped placeholder.
func TestHostNeverReplacesARecipientInAnySpelling(t *testing.T) {
	real, given := recipientOf(t).Recipient(), recipientOf(t).Recipient()
	for _, c := range kittest.RecipientSpellings(real) {
		t.Run(c.Name, func(t *testing.T) {
			dir := deployDir(t)
			o := &memOwner{}
			if r := hostCmd(t, o, freshSecrets, append([]string{"--yes", "--deploy-dir", dir, "--secrets-stdin"}, freshArgs...)...); r.code != 0 {
				t.Fatalf("first run: %d %s", r.code, r.stderr)
			}
			writeSpelling(t, dir, real, c)
			before, err := os.ReadFile(filepath.Join(dir, "backup.env"))
			if err != nil {
				t.Fatal(err)
			}
			r := hostCmd(t, o, "", "--yes", "--deploy-dir", dir, "--age-recipient", given)
			if r.code != 0 {
				t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
			}
			after, _ := os.ReadFile(filepath.Join(dir, "backup.env"))
			if c.Unset() {
				if got, err := kit.ReadRecipient(dir); err != nil || got != given {
					t.Fatalf("an unset recipient was not written: %q %v\n%s", got, err, r.stdout)
				}
				return
			}
			if string(after) != string(before) {
				t.Fatalf("backup.env changed:\n%s", r.stdout)
			}
			if !strings.Contains(r.stdout, "conflict") || !strings.Contains(r.stdout, kit.RecipientKey) {
				t.Errorf("the kept recipient is not reported as a conflict:\n%s", r.stdout)
			}
		})
	}
}
