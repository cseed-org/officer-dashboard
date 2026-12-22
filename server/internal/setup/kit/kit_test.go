package kit

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"

	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/kit/kittest"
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
	if !strings.HasPrefix(k.Private(), "AGE-SECRET-KEY-1") || !strings.HasPrefix(k.Recipient(), "age1") || len(k.Private()) != KeyLength {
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
	if err := Prove(k.Recipient(), k.id); err != nil {
		t.Fatalf("the matching pair fails: %v", err)
	}
	// A deliberately wrong pairing: the recipient of one key, the identity of another.
	if err := Prove(other.Recipient(), k.id); err == nil {
		t.Fatal("a wrong pairing passes")
	}
	if err := Prove("age1notarecipient", k.id); err == nil {
		t.Fatal("an unparsable recipient passes")
	}
}

func TestCheckTypedAcceptsOnlyWhatAgeReads(t *testing.T) {
	k := newKey(t)
	for _, sh := range kittest.SavedShapes(k.Private()) {
		t.Run(sh.Name, func(t *testing.T) {
			id, err := CheckTyped([]byte(kittest.FirstLine(sh.File)), k.Recipient())
			if sh.AgeOK {
				if err != nil || id.Recipient().String() != k.Recipient() {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted a copy age refuses")
			}
			if !strings.Contains(err.Error(), sh.Why) {
				t.Errorf("the reason is %q, want it to say %q", err, sh.Why)
			}
			kittest.AssertNoKeyPart(t, err.Error(), k.Private())
		})
	}
	// Another key, valid and saved well, is not this key.
	other := newKey(t)
	if _, err := CheckTyped([]byte(other.Private()), k.Recipient()); err == nil || !strings.Contains(err.Error(), "not the one shown") {
		t.Errorf("another key: %v", err)
	}
	for _, bad := range []string{"", "\n", "hello", strings.Replace(k.Private(), "KEY-1", "KEY-1 ", 1), k.Private() + "X"} {
		if _, err := CheckTyped([]byte(bad), k.Recipient()); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	// Only the line ending is removed: "\n" or "\r\n".
	for _, end := range []string{"", "\n", "\r\n"} {
		if _, err := CheckTyped([]byte(k.Private()+end), k.Recipient()); err != nil {
			t.Errorf("ending %q: %v", end, err)
		}
	}
}

// Review N2-1 of #133: a terminal in bracketed-paste mode wraps the paste in ESC[200~ and
// ESC[201~. Exactly those markers are dropped; what they wrap is checked as before.
func TestCheckTypedDropsOnlyTheBracketedPasteMarkers(t *testing.T) {
	k := newKey(t)
	const start, end = "\x1b[200~", "\x1b[201~"
	for name, typed := range map[string]string{
		"wrapped":                    start + k.Private() + end,
		"wrapped, then Enter":        start + k.Private() + end + "\n",
		"the file's newline pasted":  start + k.Private(), // the read stops at the pasted newline
		"the file's CRLF pasted":     start + k.Private() + "\r",
		"wrapped with a CRLF ending": start + k.Private() + end + "\r\n",
	} {
		if _, err := CheckTyped([]byte(typed), k.Recipient()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, c := range map[string]struct{ typed, why string }{
		"an indented copy, wrapped":     {start + "  " + k.Private() + end, "starts with spaces"},
		"a lower-case copy, wrapped":    {start + strings.ToLower(k.Private()) + end, "capital letters"},
		"only the end marker":           {k.Private() + end, "longer than a key"},
		"a marker inside the key":       {k.Private()[:20] + start + k.Private()[20:], "longer than a key"},
		"another escape before the key": {"\x1b[2~" + k.Private(), "must start with AGE-SECRET-KEY-1"},
		"two start markers":             {start + start + k.Private() + end, "must start with AGE-SECRET-KEY-1"},
	} {
		_, err := CheckTyped([]byte(c.typed), k.Recipient())
		if err == nil || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: got %v, want it to say %q", name, err, c.why)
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

// Review F-1 of #234: age-keygen on age 1.4 and later makes a post-quantum key by default.
// Setup refuses it naming the cause and `age-keygen -pq=false`, not with the generic error.
func TestPostQuantumKeysAreRefusedWithTheFix(t *testing.T) {
	pq, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	k := newKey(t)
	rcpt, priv := pq.Recipient().String(), pq.String()
	if !strings.HasPrefix(rcpt, "age1pq1") || !strings.HasPrefix(priv, "AGE-SECRET-KEY-PQ-1") {
		t.Fatalf("not a post-quantum key pair: %.12s…", rcpt)
	}
	for name, err := range map[string]error{
		"recipient":            CheckRecipient(rcpt),
		"recipient, upper":     CheckRecipient(strings.ToUpper(rcpt)),
		"saved identity":       second(CheckTyped([]byte(priv+"\n"), k.Recipient())),
		"saved identity, CRLF": second(CheckTyped([]byte(priv+"\r\n"), k.Recipient())),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		for _, want := range []string{"post-quantum", "age-keygen -pq=false", "age 1.3 or older"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %q does not say %q", name, err, want)
			}
		}
		kittest.AssertNoKeyPart(t, err.Error(), strings.TrimPrefix(priv, "AGE-SECRET-KEY-PQ-1"))
		if strings.Contains(err.Error(), rcpt[7:20]) {
			t.Errorf("%s: the error quotes the recipient", name)
		}
	}
	// A post-quantum private key passed where a recipient belongs is still named as a private key.
	if err := CheckRecipient(priv); err == nil || !strings.Contains(err.Error(), "private key") {
		t.Errorf("a post-quantum private key is not named as one: %v", err)
	}
}

func second[T any](_ T, err error) error { return err }

// OpenChallenge decrypts a challenge's armored block with id, as `age -d` does.
func OpenChallenge(armored string, id age.Identity) (string, error) {
	r, err := age.Decrypt(armor.NewReader(strings.NewReader(armored+"\n")), id)
	if err != nil {
		return "", err
	}
	code, err := io.ReadAll(r)
	return string(code), err
}

func TestChallengeOpensOnlyWithTheMatchingKey(t *testing.T) {
	k, other := newKey(t), newKey(t)
	ch, err := NewChallenge(k.Recipient(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ch.Armored, "-----BEGIN AGE ENCRYPTED FILE-----\n") || !strings.HasSuffix(ch.Armored, "\n-----END AGE ENCRYPTED FILE-----") {
		t.Fatalf("not an armored age file:\n%s", ch.Armored)
	}
	code, err := OpenChallenge(ch.Armored, k.id)
	if err != nil {
		t.Fatal(err)
	}
	if !ch.Matches(code) || !ch.Matches(strings.ToLower(code)+"\n") || ch.Matches("") || ch.Matches(code[1:]) {
		t.Fatalf("Matches is wrong for code %q", code)
	}
	if _, err := OpenChallenge(ch.Armored, other.id); err == nil {
		t.Fatal("another key opens the check")
	}
	for _, line := range strings.Split(ch.Armored, "\n") {
		if len(line) > 64 {
			t.Fatalf("an armored line is wider than 64 columns: %d", len(line))
		}
	}
}

// Review F-7/M13 of #133: the code is new on every challenge and uses only the alphabet.
func TestChallengeCodesAreFreshAndFromTheAlphabet(t *testing.T) {
	k := newKey(t)
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		ch, err := NewChallenge(k.Recipient(), nil)
		if err != nil {
			t.Fatal(err)
		}
		code, err := OpenChallenge(ch.Armored, k.id)
		if err != nil {
			t.Fatal(err)
		}
		if len(code) != CodeLength || strings.Trim(code, CodeAlphabet) != "" {
			t.Fatalf("code %q is not %d characters of the alphabet", code, CodeLength)
		}
		if seen[code] {
			t.Fatalf("code %q came twice in 20 challenges", code)
		}
		seen[code] = true
	}
}

func TestReadRecipientSpellings(t *testing.T) {
	real := newKey(t).Recipient()
	for _, c := range kittest.RecipientSpellings(real) {
		t.Run(c.Name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "backup.env"), []byte(c.Env), 0o600); err != nil {
				t.Fatal(err)
			}
			// An edited template never counts: every case has the real value in it.
			if err := os.WriteFile(filepath.Join(dir, "backup.env.example"), []byte("BACKUP_AGE_RECIPIENT="+real+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := ReadRecipient(dir)
			if c.Lines != nil {
				var ue *UnclearError
				if !errors.As(err, &ue) || fmt.Sprint(ue.Lines) != fmt.Sprint(c.Lines) {
					t.Fatalf("got %q, %v; want refused on lines %v", got, err, c.Lines)
				}
				if strings.Contains(err.Error(), real) {
					t.Errorf("the refusal quotes the recipient")
				}
				return
			}
			want := ""
			if c.Set {
				want = real
			}
			if err != nil || got != want {
				t.Fatalf("got %q, %v; want %q", got, err, want)
			}
		})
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
	for _, rel := range []string{"secrets/app/token-sealing-key", "secrets/backup/bearer", "secrets/backup/access-client-id", "secrets/backup/access-client-secret",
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
		"Token sealing key", "secrets/app/token-sealing-key (owner 10001:10001, mode 0400), named by TOKEN_SEALING_KEY_FILE in dashboard.env",
		"Backup Access client ID (dashboard-backups-host)", "secrets/backup/access-client-id",
		"Backup Access client secret (dashboard-backups-host)", "secrets/backup/access-client-secret",
		"Services token client ID (officer-dashboard services)", "secrets/admin/services-access-client-id (owner 0:0, mode 0400)",
		"Services token client secret (officer-dashboard services)", "secrets/admin/services-access-client-secret",
		"When the service tokens expire", "Zero Trust → Access controls → Service credentials → Service Tokens",
		"scripts/restore-from-d1 --snapshot latest", "BACKUP_SINK_URL=https://backups.club.example",
		"--identity <your age key file> --output ./restored.db", "not who made it",
		"scripts/setup export",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the kit lacks %q:\n%s", want, text)
		}
	}
	// Review N-5 of #133: until a value is recorded, no file is named as its location.
	if strings.Contains(text, hostfiles.StateFile) {
		t.Errorf("the kit names %s although nothing is recorded:\n%s", hostfiles.StateFile, text)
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
	if err := os.WriteFile(filepath.Join(dir, hostfiles.StateFile), []byte(`{"backups_token_expires_at":"2127-11-28T00:00:00Z"}`), 0o600); err != nil {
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
			"Zero Trust → Access controls → Service credentials → Service Tokens → dashboard-backups-host → Rotate, then save the new secret to secrets/backup/access-client-secret",
		"copy its Client ID from Zero Trust → Access controls → Service credentials → Service Tokens → officer-dashboard services and save it to secrets/admin/services-access-client-id",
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

func TestAnUnclearRecipientIsNamedWithItsLine(t *testing.T) {
	dir, _ := deployDir(t)
	if err := os.WriteFile(filepath.Join(dir, "backup.env"), []byte("A=1\n#BACKUP_AGE_RECIPIENT="+newKey(t).Recipient()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := listText(t, Read(dir, false), false)
	if !strings.Contains(text, "MISSING: backup.env line 2: holds a commented-out recipient") || !strings.Contains(text, "fix it by hand") {
		t.Errorf("not named:\n%s", text)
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

func TestExpiryAndNamesComeFromTheStateFileWhenRecorded(t *testing.T) {
	dir, _ := deployDir(t)
	state := `{"name_prefix":"stg-","services_token_name":"stg-officer-dashboard services","backups_token_name":"stg-dashboard-backups-host",` +
		`"backups_token_expires_at":"2127-11-28T00:00:00Z","services_token_expires_at":"2127-11-29T00:00:00Z\u001b[2J"}`
	if err := os.WriteFile(filepath.Join(dir, hostfiles.StateFile), []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	text := listText(t, Read(dir, true), true)
	for _, want := range []string{
		"stg-dashboard-backups-host: 2127-11-28T00:00:00Z",
		"setup-state.json, recorded by `scripts/setup apply`",
		"Backup Access client ID (stg-dashboard-backups-host)",
		"Services token client secret (stg-officer-dashboard services)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\x1b") || strings.Contains(text, "2127-11-29") {
		t.Errorf("a control character, or the value that held one, is shown:\n%s", text)
	}
}
