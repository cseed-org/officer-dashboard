package kit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"officerdashboard/internal/managed"
	"officerdashboard/internal/setup/hostfiles"
)

// Item is one thing the recovery kit holds: what it is, where it lives, what it is for
// and, when it was read, its value. A missing item says how to fix it; nothing is ever
// made up in its place.
type Item struct {
	Title   string
	Where   string
	For     string
	Secret  bool
	Value   string // set only by Read with values, and only for an item found
	Missing string // why it is missing and the step that fixes it ("" when present)
	Note    string
}

// The names the services and backup tokens have in Cloudflare (plan.Desired; a staging
// install made with --name-prefix carries that prefix in front).
const (
	ServicesTokenName = "officer-dashboard services"
	BackupsTokenName  = "dashboard-backups-host"
)

// StateFile is the setup record of non-secret facts (git-ignored, mode 0600, owner root).
// `scripts/setup apply` records the service tokens' names and expiry dates in it, and the
// kit reads them from it when they are there.
const StateFile = "setup-state.json"

// The keys of StateFile the kit reads.
const (
	StateNamePrefix     = "name_prefix"
	StateServicesName   = "services_token_name"
	StateBackupsName    = "backups_token_name"
	StateServicesExpiry = "services_token_expires_at"
	StateBackupsExpiry  = "backups_token_expires_at"
)

// ReadState returns StateFile's string values that are printable, or none when it is
// missing, not a regular file or not a JSON object.
func ReadState(dir string) map[string]string {
	out := map[string]string{}
	path := filepath.Join(dir, StateFile)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return out
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var state map[string]any
	if json.Unmarshal(raw, &state) != nil {
		return out
	}
	for k, v := range state {
		if s, ok := v.(string); ok && (s == "" || printable(s)) {
			out[k] = s
		}
	}
	return out
}

// RecipientKey is the backup.env key holding the public recipient.
const RecipientKey = "BACKUP_AGE_RECIPIENT"

// EnvValue is key's value in the deploy directory's env file, or "" when the file or key
// is missing, empty or still the template's example. It is for settings other than the
// recipient, which only ReadRecipient reads.
func EnvValue(dir, file, key string) string {
	raw, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return ""
	}
	v, _ := hostfiles.ParseEnv(raw).Get(key)
	if tmpl, err := os.ReadFile(filepath.Join(dir, file+".example")); err == nil {
		if ex, ok := hostfiles.ParseEnv(tmpl).Get(key); ok && ex == v {
			return ""
		}
	}
	return strings.TrimSpace(v)
}

// Read lists the kit for the deploy directory dir. With values false it opens no file
// beyond the env files' keys and stats the secret files; with values true it also reads
// the secret files and fills Value. Errors name paths and reasons, never a value.
func Read(dir string, values bool) []Item {
	recipient, recErr := ReadRecipient(dir)
	sink := EnvValue(dir, "backup.env", "BACKUP_SINK_URL")
	state := ReadState(dir)
	backupsName, servicesName := BackupsTokenName, ServicesTokenName
	if v := state[StateBackupsName]; v != "" {
		backupsName = v
	}
	if v := state[StateServicesName]; v != "" {
		servicesName = v
	}
	var items []Item
	items = append(items, Item{
		Title:  "Age private key (AGE-SECRET-KEY-1…)",
		Where:  "not on this host: only where you saved it (offline, with a second offline copy)",
		For:    "decrypts every backup. Whoever holds it can read them all; if it is lost, every backup is lost with it",
		Secret: true,
	})
	rec := Item{Title: "Age public recipient (age1…)", Where: "backup.env, " + RecipientKey,
		For: "the backup service encrypts each snapshot to it; it cannot decrypt anything"}
	var ue *UnclearError
	switch {
	case errors.As(recErr, &ue):
		rec.Missing = ue.Error()
	case recErr != nil:
		rec.Missing = "cannot be read (" + recErr.Error() + ")"
	case recipient == "":
		rec.Missing = "not set: run `scripts/setup kit` (or `scripts/setup kit --age-recipient age1…` with a key you made on the recovery workstation)"
	case values:
		rec.Value = recipient
	}
	items = append(items, rec)
	url := Item{Title: "Backup sink URL (the backup Worker's hostname)", Where: "backup.env, BACKUP_SINK_URL",
		For: "where the backup service uploads snapshots, and where a restore downloads them from"}
	if sink == "" {
		url.Missing = "not set: run `scripts/setup host --yes --app-url https://<dashboard hostname>` (or --backup-hostname)"
	} else if values {
		url.Value = sink
	}
	items = append(items, url)

	// A lost secret needs Rotate (Refresh only extends the token); the Client ID stays on the token's page.
	backupToken := "run `scripts/setup apply`, which creates the token and writes both files. If the token already exists, Cloudflare never shows its secret again: " +
		"Zero Trust → Access controls → Service credentials → Service Tokens → " + backupsName + " → Rotate, then save the new secret to %s (owner 10001:10001, mode 0400)"
	servicesToken := "run `scripts/setup apply`, which creates the token and writes both files. If the token already exists, Cloudflare never shows its secret again: " +
		"Zero Trust → Access controls → Service credentials → Service Tokens → " + servicesName + " → Rotate, then save the new secret to %s (owner root, mode 0400) and give it to the bots and agents that use it"
	clientID := "run `scripts/setup apply`, which creates the token and writes both files. If the token already exists, copy its Client ID from " +
		"Zero Trust → Access controls → Service credentials → Service Tokens → %s and save it to %%s (owner %s, mode 0400)"
	for _, f := range []struct {
		name, title, purpose, fix string
	}{
		{"backup-bearer", "Backup bearer", "the backup Worker's BACKUP_BEARER_SECRET: the backup service and a restore send it with every request",
			"run `scripts/setup host --yes`, which generates it; a Worker that already exists must then get the same value (npx wrangler secret put BACKUP_BEARER_SECRET, docs/deploy/fresh-install.md step 4.5)"},
		{"token-sealing-key", "Token sealing key", "seals the Google accounts the dashboard stores (officers' calendars, the organization calendar, Drive). Database backups hold those only in sealed form: " +
			"a restore without this key keeps them only until each is connected again. It is never rotated",
			"run `scripts/setup host --yes`, which generates it. After a restore on a new machine, bring the old one instead so restored Google accounts stay connected: `scripts/setup export`/`import`, or move the new key aside (mv secrets/app/token-sealing-key secrets/app/token-sealing-key.replaced) and run `scripts/setup host --yes --secrets-stdin` with {\"token-sealing-key\": \"…\"}"},
		{"backup-access-client-id", "Backup Access client ID (" + backupsName + ")", "with the client secret, lets the backup service and a restore past Cloudflare Access on the backup hostname", fmt.Sprintf(clientID, backupsName, "10001:10001")},
		{"backup-access-client-secret", "Backup Access client secret (" + backupsName + ")", "with the client ID, lets the backup service and a restore past Cloudflare Access on the backup hostname", backupToken},
		{"services-access-client-id", "Services token client ID (" + servicesName + ")", "with the client secret, lets bots and agents past Cloudflare Access to the dashboard; no container reads it, so this file is its only copy on the host", fmt.Sprintf(clientID, servicesName, "root")},
		{"services-access-client-secret", "Services token client secret (" + servicesName + ")", "with the client ID, lets bots and agents past Cloudflare Access to the dashboard; no container reads it, so this file is its only copy on the host", servicesToken},
	} {
		items = append(items, secretItem(dir, f.name, f.title, f.purpose, f.fix, values))
	}
	items = append(items, expiryItem(state, backupsName, servicesName, values))
	shown := ""
	if values {
		shown = sink
	}
	items = append(items, managedItem(dir))
	items = append(items, Item{
		Title: "Restore on a new machine",
		Where: "run on the recovery workstation (Python 3, the age CLI and a checkout of this repository)",
		For:   "fetches the latest snapshot, checks its hash and integrity, and writes restored.db; it never overwrites",
		Note:  RestoreCommand(shown),
	})
	items = append(items, Item{
		Title: "Move this install to another machine",
		Where: "`scripts/setup export` on this host, `scripts/setup import` on the new one",
		For:   "carries the env files and every file under secrets/ in one passphrase-encrypted file; it never carries the age private key, which stays where you saved it",
	})
	return items
}

// managedItem is the directory holding the keys an owner pasted into the dashboard. Its
// files are named, never read: the kit lists where they are and that no backup has them.
func managedItem(dir string) Item {
	it := Item{
		Title: "Keys saved in the dashboard (Settings > Connections)",
		Where: hostfiles.ManagedDir.Path + "/ on this host",
		For: "the Discord bot token, the notification webhook and the Google keys an owner pasted into the dashboard. " +
			"They are files on this host, not rows in the database, so no backup holds them: after a restore on a new machine, " +
			"bring them with `scripts/setup export` and `scripts/setup import`, or paste them again in Settings > Connections",
	}
	var saved []string
	for _, name := range managed.FileNames() {
		if info, err := os.Lstat(filepath.Join(dir, hostfiles.ManagedDir.Path, name)); err == nil && info.Mode().IsRegular() {
			saved = append(saved, name)
		}
	}
	switch info, err := os.Lstat(filepath.Join(dir, hostfiles.ManagedDir.Path)); {
	case err != nil || !info.IsDir():
		it.Note = "The directory does not exist yet, so the dashboard cannot save keys: run `scripts/setup host --yes`, then recreate the dashboard container."
	case len(saved) == 0:
		it.Note = "No key is saved there now."
	default:
		it.Note = "Saved now: " + strings.Join(saved, ", ") + "."
	}
	return it
}

func secretItem(dir, name, title, purpose, fix string, values bool) Item {
	spec, known := hostfiles.LookupSecret(name)
	rel, owner := hostfiles.SecretPath(name)
	it := Item{Title: title, For: purpose, Secret: true,
		Where: fmt.Sprintf("%s (owner %d:%d, mode 0400)", rel, owner.UID, owner.GID)}
	if known && spec.EnvKey != "" {
		set, _ := envRaw(dir, spec.EnvFile, spec.EnvKey)
		if set != "" && set != spec.EnvValue {
			it.Where = fmt.Sprintf("%s=%s in %s, a file you manage (setup does not read it)", spec.EnvKey, set, spec.EnvFile)
			return it
		}
		it.Where += ", named by " + spec.EnvKey + " in " + spec.EnvFile
	}
	path := filepath.Join(dir, rel)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		it.Missing = "missing: " + strings.ReplaceAll(fix, "%s", rel)
		return it
	case err != nil:
		it.Missing = "cannot be read (" + reason(err) + ")"
		return it
	case !info.Mode().IsRegular():
		it.Missing = "is not a regular file; setup does not read through it"
		return it
	}
	if !values {
		return it
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		it.Missing = "cannot be read (" + reason(err) + ")"
		return it
	}
	v := strings.TrimSpace(string(raw))
	if v == "" {
		it.Missing = "is empty: " + strings.ReplaceAll(fix, "%s", rel)
		return it
	}
	it.Value = v
	return it
}

func envRaw(dir, file, key string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return "", false
	}
	v, ok := hostfiles.ParseEnv(raw).Get(key)
	return strings.TrimSpace(v), ok
}

func reason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// expiryItem shows the tokens' expiry dates recorded in setup-state.json by
// `scripts/setup apply`. Until one is recorded it names no file, only where Cloudflare
// shows them (review N-5 of #133).
func expiryItem(state map[string]string, backupsName, servicesName string, values bool) Item {
	it := Item{Title: "When the service tokens expire",
		For: "an expired backup token stops every backup; an expired services token locks out the bots and agents"}
	var got []string
	for _, k := range []struct{ key, name string }{{StateBackupsExpiry, backupsName}, {StateServicesExpiry, servicesName}} {
		if v := state[k.key]; v != "" {
			got = append(got, k.name+": "+v)
		}
	}
	if len(got) == 0 {
		it.Where = "Zero Trust → Access controls → Service credentials → Service Tokens (not recorded on this host yet: `scripts/setup apply` records the dates when it runs)"
		it.Note = "write the dates down with this kit"
		return it
	}
	it.Where = StateFile + ", recorded by `scripts/setup apply` (Cloudflare shows them in Zero Trust → Access controls → Service credentials → Service Tokens)"
	it.Note = strings.Join(got, "; ")
	if !values {
		it.Note = fmt.Sprintf("recorded for %d of the 2 tokens (dates shown with the values)", len(got))
	}
	return it
}

func printable(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// RestoreCommand is the restore on a new machine, with the sink URL filled in when known.
func RestoreCommand(sinkURL string) string {
	if sinkURL == "" {
		sinkURL = "<BACKUP_SINK_URL>"
	}
	return "save the backup bearer, the backup client ID and the backup client secret each in its own file (mode 0600) in a private directory <dir>, then, from the checkout:\n" +
		"  BACKUP_SINK_URL=" + sinkURL + " \\\n" +
		"  BACKUP_BEARER_SECRET_FILE=<dir>/bearer \\\n" +
		"  BACKUP_ACCESS_CLIENT_ID_FILE=<dir>/access-client-id \\\n" +
		"  BACKUP_ACCESS_CLIENT_SECRET_FILE=<dir>/access-client-secret \\\n" +
		"  DB_PATH=./restore-lock.db scripts/restore-from-d1 --snapshot latest \\\n" +
		"    --identity <your age key file> --output ./restored.db\n" +
		"This proves that the snapshot is intact, not who made it: check the date and ID it prints, and who the owners in restored.db are, before you use it.\n" +
		"Then set up the new host with docs/deploy/fresh-install.md and install restored.db as its step 6 says"
}

// WriteList prints the kit. Values are printed only when values is true; the caller
// decides that only for a private terminal.
func WriteList(w io.Writer, items []Item, values bool) error {
	var b strings.Builder
	for i, it := range items {
		fmt.Fprintf(&b, "%2d. %s\n", i+1, it.Title)
		fmt.Fprintf(&b, "    where: %s\n", it.Where)
		fmt.Fprintf(&b, "    for:   %s\n", it.For)
		if it.Missing != "" {
			fmt.Fprintf(&b, "    MISSING: %s\n", it.Missing)
		}
		if values && it.Value != "" {
			fmt.Fprintf(&b, "    value: %s\n", it.Value)
		}
		if it.Note != "" {
			fmt.Fprintf(&b, "    %s\n", strings.ReplaceAll(it.Note, "\n", "\n    "))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
