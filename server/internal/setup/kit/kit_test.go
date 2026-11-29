package kit

import (
	"bytes"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

func newKey(t *testing.T) *Key {
	t.Helper()
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestNewKeyIsAnAgeIdentity(t *testing.T) {
	k := newKey(t)
	if !strings.HasPrefix(k.Private(), "AGE-SECRET-KEY-1") || !strings.HasPrefix(k.Recipient(), "age1") {
		t.Fatalf("not an age key pair: recipient %q", k.Recipient())
	}
	id, err := age.ParseX25519Identity(k.Private())
	if err != nil || id.Recipient().String() != k.Recipient() {
		t.Fatalf("age does not read the private key back as the same identity: %v", err)
	}
	if other := newKey(t); other.Private() == k.Private() {
		t.Fatal("two keys are the same")
	}
}

func TestProveWithTheMatchingKeyOnly(t *testing.T) {
	k, other := newKey(t), newKey(t)
	if err := Prove(k.Recipient(), k); err != nil {
		t.Fatalf("the matching pair fails: %v", err)
	}
	// A deliberately wrong pairing: the recipient of one key, the identity of another.
	if err := Prove(other.Recipient(), k); err == nil {
		t.Fatal("a wrong pairing passes")
	}
	if err := Prove("age1notarecipient", k); err == nil {
		t.Fatal("an unparsable recipient passes")
	}
}

func TestConfirmsTail(t *testing.T) {
	k := newKey(t)
	p := k.Private()
	tail := p[len(p)-TailLength:]
	for typed, want := range map[string]bool{
		tail:                              true,
		strings.ToLower(tail):             true,
		"  " + tail + "\n":                true,
		tail[1:]:                          false,
		p[len(p)-TailLength-1:]:           false,
		"":                                false,
		p[len(p)-TailLength-1 : len(p)-1]: false,
	} {
		if got := ConfirmsTail(k, typed); got != want {
			t.Errorf("ConfirmsTail(%q) = %v, want %v", typed, got, want)
		}
	}
}

func TestCheckRecipient(t *testing.T) {
	k := newKey(t)
	if err := CheckRecipient(k.Recipient()); err != nil {
		t.Fatalf("a real recipient is refused: %v", err)
	}
	r := k.Recipient()
	flipped := r[:len(r)-1] + map[bool]string{true: "q", false: "p"}[r[len(r)-1] != 'q']
	for _, bad := range []string{flipped, "age1qqq", strings.ToUpper(r), k.Private(), "x" + r} {
		err := CheckRecipient(bad)
		if err == nil {
			t.Errorf("%q is accepted", bad)
			continue
		}
		if strings.Contains(err.Error(), bad) || strings.Contains(err.Error(), k.Private()) {
			t.Errorf("the error quotes its input: %v", err)
		}
	}
	if err := CheckRecipient(k.Private()); err == nil || !strings.Contains(err.Error(), "private key") {
		t.Errorf("a private key is not named as one: %v", err)
	}
}

func TestChallengeOpensOnlyWithTheMatchingKey(t *testing.T) {
	k, other := newKey(t), newKey(t)
	ch, err := NewChallenge(k.Recipient(), nil)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := base64.StdEncoding.DecodeString(ch.Ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	r, err := age.Decrypt(bytes.NewReader(sealed), k.id)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := io.ReadAll(r)
	if !ch.Matches(string(code)) || !ch.Matches(strings.ToLower(string(code))+"\n") || ch.Matches("") || ch.Matches(string(code)[1:]) {
		t.Fatalf("Matches is wrong for code %q", code)
	}
	if _, err := age.Decrypt(bytes.NewReader(sealed), other.id); err == nil {
		t.Fatal("another key opens the check")
	}
	cmd := ch.Command("/offline/dashboard.agekey")
	if strings.Count(cmd, "\n") != 0 || !strings.Contains(cmd, "age -d -i /offline/dashboard.agekey") || !strings.Contains(cmd, ch.Ciphertext) {
		t.Fatalf("not one runnable line: %q", cmd)
	}
}

// deployDir is a deploy directory with the templates, the recipient and sink set, and
// every secret file of the kit holding a value made now.
func deployDir(t *testing.T) (string, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	tmpl, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "backup.env.example"))
	if err != nil {
		t.Fatal(err)
	}
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("backup.env.example", string(tmpl))
	k := newKey(t)
	env := strings.Replace(string(tmpl), "BACKUP_AGE_RECIPIENT=age1...", "BACKUP_AGE_RECIPIENT="+k.Recipient(), 1)
	env = strings.Replace(env, "https://backups.example.org", "https://backups.club.example", 1)
	write("backup.env", env)
	values := map[string]string{RecipientKey: k.Recipient(), "BACKUP_SINK_URL": "https://backups.club.example"}
	for _, rel := range []string{"secrets/backup/bearer", "secrets/backup/access-client-id", "secrets/backup/access-client-secret",
		"secrets/admin/services-access-client-id", "secrets/admin/services-access-client-secret"} {
		v := "kit-value-" + filepath.Base(rel) + "-" + newKey(t).Recipient()[10:30]
		write(rel, v+"\n")
		values[rel] = v
	}
	return dir, values
}

func listText(t *testing.T, items []Item, values bool) string {
	t.Helper()
	var b strings.Builder
	if err := WriteList(&b, items, values); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestReadListsEveryItemWithWhereItLives(t *testing.T) {
	dir, values := deployDir(t)
	items := Read(dir, true)
	text := listText(t, items, true)
	for _, want := range []string{
		"Age private key", "not on this host", "if it is lost, every backup is lost",
		"Age public recipient", "backup.env, BACKUP_AGE_RECIPIENT",
		"Backup sink URL", "backup.env, BACKUP_SINK_URL",
		"Backup bearer", "secrets/backup/bearer (owner 10001:10001, mode 0400)",
		"Backup Access client ID (dashboard-backups-host)", "secrets/backup/access-client-id",
		"Backup Access client secret (dashboard-backups-host)", "secrets/backup/access-client-secret",
		"Services token client ID (officer-dashboard services)", "secrets/admin/services-access-client-id (owner 0:0, mode 0400)",
		"Services token client secret (officer-dashboard services)", "secrets/admin/services-access-client-secret",
		"When the service tokens expire", "not recorded on this host",
		"scripts/restore-from-d1 --snapshot latest", "BACKUP_SINK_URL=https://backups.club.example",
		"--identity <your age key file> --output ./restored.db",
		"scripts/setup export",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the kit lacks %q:\n%s", want, text)
		}
	}
	for name, v := range values {
		if !strings.Contains(text, "value: "+v) {
			t.Errorf("the value of %s is not shown with values on", name)
		}
	}
	if strings.Contains(text, "MISSING") {
		t.Errorf("a present item is marked missing:\n%s", text)
	}
}

func TestReadWithoutValuesShowsNone(t *testing.T) {
	dir, values := deployDir(t)
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(`{"backups_token_expires_at":"2127-11-28T00:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	items := Read(dir, false)
	for _, it := range items {
		if it.Value != "" {
			t.Errorf("%s has a value read without values", it.Title)
		}
	}
	// Even printed with values on, a list read without them holds none.
	for _, text := range []string{listText(t, items, false), listText(t, items, true)} {
		for name, v := range values {
			if strings.Contains(text, v) {
				t.Errorf("the value of %s appears:\n%s", name, text)
			}
		}
		if strings.Contains(text, "2127-11-28") {
			t.Errorf("an expiry date appears without values")
		}
	}
}

func TestMissingItemsAreNamedWithTheFixNeverInvented(t *testing.T) {
	dir, values := deployDir(t)
	for _, rel := range []string{"secrets/backup/access-client-secret", "secrets/admin/services-access-client-id"} {
		if err := os.Remove(filepath.Join(dir, rel)); err != nil {
			t.Fatal(err)
		}
	}
	env := "BACKUP_AGE_RECIPIENT=age1...\nBACKUP_SINK_URL=\n"
	if err := os.WriteFile(filepath.Join(dir, "backup.env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	text := listText(t, Read(dir, true), true)
	for _, want := range []string{
		"MISSING: not set: run `scripts/setup kit`",
		"MISSING: not set: run `scripts/setup host --yes --app-url",
		"MISSING: missing: run `scripts/setup apply`, which creates the token and writes both files. If the token already exists, Cloudflare never shows its secret again: " +
			"Zero Trust → Access controls → Service credentials → Service Tokens → dashboard-backups-host → Refresh, then save the new secret to secrets/backup/access-client-secret",
		"officer-dashboard services → Refresh, then save the new secret to secrets/admin/services-access-client-id",
		"BACKUP_SINK_URL=<BACKUP_SINK_URL>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "MISSING") != 4 {
		t.Errorf("want 4 missing items:\n%s", text)
	}
	if strings.Contains(text, "age1...") {
		t.Errorf("the template's example is shown as a value:\n%s", text)
	}
	if !strings.Contains(text, "value: "+values["secrets/backup/bearer"]) {
		t.Errorf("a present file beside missing ones is not shown")
	}
}

func TestAFileTheAdminManagesIsNotRead(t *testing.T) {
	dir, values := deployDir(t)
	p := filepath.Join(dir, "backup.env")
	raw, _ := os.ReadFile(p)
	env := strings.Replace(string(raw), "BACKUP_BEARER_SECRET_FILE=/run/secrets/backup/bearer", "BACKUP_BEARER_SECRET_FILE=/run/vault/bearer", 1)
	if err := os.WriteFile(p, []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	text := listText(t, Read(dir, true), true)
	if !strings.Contains(text, "BACKUP_BEARER_SECRET_FILE=/run/vault/bearer in backup.env, a file you manage") || strings.Contains(text, values["secrets/backup/bearer"]) {
		t.Errorf("a managed file is read or not named:\n%s", text)
	}
}

func TestExpiryComesFromTheStateFileWhenRecorded(t *testing.T) {
	dir, _ := deployDir(t)
	state := `{"backups_token_expires_at":"2127-11-28T00:00:00Z","services_token_expires_at":"2127-11-29T00:00:00Z\u001b[2J"}`
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	text := listText(t, Read(dir, true), true)
	if !strings.Contains(text, "dashboard-backups-host: 2127-11-28T00:00:00Z") || strings.Contains(text, "\x1b") {
		t.Errorf("expiry wrong or a control character shown:\n%s", text)
	}
}
