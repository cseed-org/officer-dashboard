package setup

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"officerdashboard/internal/setup/cffake"
	"officerdashboard/internal/setup/cfprovision"
	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/sinkbundle"
)

const acctPath = "/accounts/" + cffake.AccountID

func TestApplyInstallsBackupWebhook(t *testing.T) {
	const path = acctPath + "/workers/scripts/dashboard-backup-sink/secrets"
	const token = "synthetic-webhook-token"
	const hook = "https://discord.invalid/api/webhooks/123/" + token
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing=%t", existing), func(t *testing.T) {
			routes := cffake.Fresh()
			if existing {
				routes = cffake.Live()
			}
			r := newApplyRig(t, routes)
			if err := os.WriteFile(filepath.Join(r.dir, "secrets/backup/discord-webhook-url"), []byte(hook+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				res := r.run(append([]string{"--yes"}, groupArgs...)...)
				if strings.Contains(res.stdout+res.stderr, token) {
					t.Fatal("apply printed webhook secret material")
				}
				if res.code != 0 {
					t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
				}
			}
			if existing {
				writes := 0
				for _, w := range r.acct.Writes() {
					if w.Method == http.MethodPut && w.Path == path && strings.Contains(w.Body, hook) {
						writes++
					}
				}
				if len(r.acct.Uploads()) != 0 || writes != 1 {
					t.Fatal("expected a single secret write to the existing Worker")
				}
				return
			}
			uploads := r.acct.Uploads()
			if len(uploads) != 1 {
				t.Fatalf("got %d Worker uploads", len(uploads))
			}
			for _, raw := range uploads[0].Metadata["bindings"].([]any) {
				b := raw.(map[string]any)
				if b["name"] == "DISCORD_WEBHOOK_URL" && b["type"] == "secret_text" && b["text"] == hook {
					return
				}
			}
			t.Fatal("fresh Worker upload lacks the webhook secret")
		})
	}
}

// bearer is the backup bearer `setup host` generated in the rig's deploy directory.
func (r *applyRig) bearer() string { return strings.TrimSpace(r.file("secrets/backup/bearer")) }

func (r *applyRig) requireBearerNeverPrinted(res applyResult) {
	r.t.Helper()
	if b := r.bearer(); len(b) < 32 || strings.Contains(res.stdout+res.stderr, b) {
		r.t.Fatal("the backup bearer was printed (or is missing)")
	}
}

// Fresh account → apply → dry run: every backup piece is there and ok, the backup token's
// secret is where the backup sidecar reads it, and backup.env names the sink.
func TestApplyCreatesTheBackupPiecesAndTheDryRunAfterIsOK(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	r.requireBearerNeverPrinted(res)
	r.requireSecretFile("secrets/backup/access-client-secret", hostfiles.AppIDs)
	r.requireSecretFile("secrets/backup/access-client-id", hostfiles.AppIDs)
	if !r.isSecretFromCloudflare(r.file("secrets/backup/access-client-secret")) || !strings.HasSuffix(r.file("secrets/backup/access-client-id"), ".access") {
		t.Fatal("the backup token's files do not hold what Cloudflare returned")
	}
	if v, _ := env(t, filepath.Join(r.dir, "backup.env")).Get("BACKUP_SINK_URL"); v != "https://"+cffake.Backup {
		t.Fatalf("BACKUP_SINK_URL = %q", v)
	}
	if !strings.Contains(res.stdout, "Backups stay off until BACKUP_AGE_RECIPIENT is set") {
		t.Error("the run does not say backups stay off without the age recipient")
	}
	if v, _ := env(t, filepath.Join(r.dir, "backup.env")).Get("BACKUP_AGE_RECIPIENT"); v != "age1..." {
		t.Errorf("BACKUP_AGE_RECIPIENT was written: %q", v)
	}
	dry := r.run("--dry-run")
	if dry.code != 0 {
		t.Fatalf("dry run: exit %d", dry.code)
	}
	for _, want := range []string{
		"ok          Service token                        dashboard-backups-host",
		"ok          Access application                   Dashboard backups (service token)",
		"ok          D1 database                          dashboard-backups",
		"ok          Worker                               dashboard-backup-sink",
		fmt.Sprintf("ok          Worker version                       revision %d", sinkbundle.Revision),
		"ok          workers.dev and preview URLs         off",
		"ok          Worker custom domain                 backups.example.org",
	} {
		if !strings.Contains(dry.stdout, want) {
			t.Errorf("dry run lacks %q:\n%s", want, dry.stdout)
		}
	}
	// The engine, which can list the tables, finds them ok on the next apply.
	again := r.run()
	if again.code != 0 || !strings.Contains(again.stdout, "ok          D1 migrations                        dashboard-backups") {
		t.Fatalf("second apply: exit %d\n%s", again.code, again.stdout)
	}
}

// The live-shaped account (Worker, custom domain and backup app present, and a backup
// database whose file size is that of the migrated schema): the Worker is not uploaded
// again and the database gets no migration (review F-4 of #129).
func TestLiveAccountKeepsItsWorkerAndDatabase(t *testing.T) {
	r := newApplyRig(t, cffake.Live())
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	if n := len(r.acct.Uploads()); n != 0 {
		t.Fatalf("%d uploads over the live Worker", n)
	}
	if n := r.creates("/d1/database/d1-backups/query"); n != 0 || strings.Contains(res.stdout, "create the backup tables") {
		t.Fatalf("%d migration queries on the migrated database\n%s", n, res.stdout)
	}
	if !strings.Contains(res.stdout, "ok          D1 migrations                        dashboard-backups") {
		t.Errorf("the migrated database is not ok:\n%s", res.stdout)
	}
	for _, w := range r.acct.Writes() {
		if strings.Contains(w.Path, "/workers/") || strings.Contains(w.Path, "/d1/") {
			t.Errorf("touched the live backup pieces: %s %s", w.Method, w.Path)
		}
	}
	// The Worker was not uploaded by this run, so its secret stays unknowable (mutant B18).
	info := res.stdout[strings.LastIndex(res.stdout, "For information ("):]
	if !strings.Contains(info, "  - Worker secret BACKUP_BEARER_SECRET: set, but") {
		t.Errorf("the Wrangler-made Worker's secret line is hidden:\n%s", res.stdout)
	}
	if !strings.Contains(info, fmt.Sprintf("  - Worker version revision %d: Cloudflare shows no SINK_REVISION binding", sinkbundle.Revision)) {
		t.Errorf("the Wrangler-made Worker's revision is not reported unknowable:\n%s", res.stdout)
	}
}

// A backup database with no tables at all gets the migration once, through the command.
func TestEmptyBackupDatabaseIsMigratedOnce(t *testing.T) {
	r := newApplyRig(t, cffake.LiveEmptyD1())
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stdout, "create the backup tables in dashboard-backups") || r.creates("/d1/database/d1-backups/query") != 1 || len(r.acct.Uploads()) != 0 {
		t.Fatalf("migration queries %d, uploads %d\n%s", r.creates("/d1/database/d1-backups/query"), len(r.acct.Uploads()), res.stdout)
	}
	if again := r.run(); again.code != 0 || r.creates("/d1/database/d1-backups/query") != 1 {
		t.Fatalf("second run: exit %d, %d migrations", again.code, r.creates("/d1/database/d1-backups/query"))
	}
}

// A run interrupted after each write (the process dies with the write stored), then run
// again through the command: no second database, Worker, application or token, the
// bearer untouched, and each token secret either kept or reported for rotation.
func TestBackupApplyInterruptedAfterEachWriteThenRerun(t *testing.T) {
	full := newApplyRig(t, cffake.Fresh())
	if res := full.run(append([]string{"--yes"}, groupArgs...)...); res.code != 0 {
		t.Fatalf("full run: exit %d\n%s", res.code, res.stderr)
	}
	writes := full.acct.Writes()
	// Review F-12 of #129: two crash modes, so neither outcome depends on a race.
	for _, mode := range []struct {
		name string
		mode cffake.CrashMode
	}{{"answer lost", cffake.AnswerLost}, {"after the answer", cffake.AfterAnswer}} {
		for k := 1; k <= len(writes); k++ {
			crashed := writes[k-1]
			t.Run(fmt.Sprintf("%s, write %d", mode.name, k), func(t *testing.T) {
				r := newApplyRig(t, cffake.Fresh())
				bearer := r.bearer()
				r.acct.CrashAfterWrite(k, mode.mode)
				if res := r.run(append([]string{"--yes"}, groupArgs...)...); res.code == 0 {
					t.Fatalf("the run survived a crash at %s %s", crashed.Method, crashed.Path)
				}
				r.acct.CrashAfterWrite(0, 0)
				res := r.run(append([]string{"--yes"}, groupArgs...)...)
				if res.code != 0 {
					t.Fatalf("re-run after %s %s: exit %d\n%s\n%s", crashed.Method, crashed.Path, res.code, res.stdout, res.stderr)
				}
				r.requireBearerNeverPrinted(res)
				if r.bearer() != bearer {
					t.Fatal("the bearer file changed")
				}
				for _, c := range []struct{ suffix, name string }{
					{"/d1/database", "dashboard-backups"}, {"/access/service_tokens", "dashboard-backups-host"},
					{"/access/service_tokens", "officer-dashboard services"}, {"/access/apps", "Dashboard backups (service token)"},
					{"/access/policies", "Backup host token"},
				} {
					if got := r.createsNamed(c.suffix, c.name); got != 1 {
						t.Errorf("%s %q created %d times", c.suffix, c.name, got)
					}
				}
				if ups := len(r.acct.Uploads()); ups != 1 {
					t.Errorf("%d Worker uploads", ups)
				}
				for _, q := range r.acct.Requests() {
					if q.Method != http.MethodGet && q.Method != http.MethodPost && q.Method != http.MethodPut {
						t.Errorf("sent %s %s", q.Method, q.Path)
					}
				}
				lost := mode.mode == cffake.AnswerLost && strings.HasSuffix(crashed.Path, "/access/service_tokens") && strings.Contains(crashed.Body, "dashboard-backups-host")
				_, err := os.Lstat(filepath.Join(r.dir, "secrets/backup/access-client-secret"))
				switch {
				case lost && (err == nil || !strings.Contains(res.stdout, "Service Tokens → dashboard-backups-host → Rotate")):
					t.Errorf("the lost backup token secret is not reported for rotation:\n%s", res.stdout)
				case !lost && (err != nil || !r.isSecretFromCloudflare(r.file("secrets/backup/access-client-secret"))):
					t.Errorf("the backup token's secret was lost after %s %s", crashed.Method, crashed.Path)
				}
			})
		}
	}
}

// A CNAME on the backup hostname blocks the run, with the step, before any write.
func TestBackupHostnameCNAMEBlocksTheRun(t *testing.T) {
	routes := cffake.Fresh()
	routes["/zones/"+cffake.ZoneID+"/dns_records"] = cffake.Response{Result: []any{
		map[string]any{"id": "dns-old", "name": cffake.Backup, "type": "CNAME", "content": "old-host.example.net", "proxied": true}}}
	r := newApplyRig(t, routes)
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 1 || r.writes() != 0 {
		t.Fatalf("exit %d, %d writes\n%s", res.code, r.writes(), res.stdout)
	}
	for _, want := range []string{"backups.example.org already has a CNAME record to old-host.example.net [dns-old]", "setup never removes a record", "--backup-hostname"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, res.stdout)
		}
	}
}

// A binary built without the bundle (any build but the release image's) creates nothing.
func TestApplyWithoutTheBundleWritesNothing(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	r.bundle = nil
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 1 || r.writes() != 0 || !strings.Contains(res.stdout, "carries no backup Worker bundle") {
		t.Fatalf("exit %d, %d writes\n%s", res.code, r.writes(), res.stdout)
	}
}

// The bearer is generated by `setup host` only: without it the run stops and points there.
func TestApplyWithoutTheBearerPointsAtTheHostPhase(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if err := os.Remove(filepath.Join(r.dir, "secrets/backup/bearer")); err != nil {
		t.Fatal(err)
	}
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 1 || r.writes() != 0 || !strings.Contains(res.stdout, "secrets/backup/bearer is missing: run `scripts/setup host --yes` first") {
		t.Fatalf("exit %d, %d writes\n%s", res.code, r.writes(), res.stdout)
	}
	if _, err := os.Lstat(filepath.Join(r.dir, "secrets/backup/bearer")); err == nil {
		t.Fatal("apply made a bearer")
	}
}

// An existing backup.env value is kept under the adopt rule, and reported.
func TestBackupEnvAdoptRule(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	// The template's example value (https://backups.example.org) counts as unset under the
	// adopt rule, so the admin's own value is a different one.
	path := filepath.Join(r.dir, "backup.env")
	raw := strings.Replace(r.file("backup.env"), "BACKUP_SINK_URL=https://"+cffake.Backup, "BACKUP_SINK_URL=https://store.example.org", 1)
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	res := r.run(append([]string{"--yes", "--backup-hostname", "vault.example.org"}, groupArgs...)...)
	if res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	if v, _ := env(t, path).Get("BACKUP_SINK_URL"); v != "https://store.example.org" {
		t.Fatalf("BACKUP_SINK_URL was replaced: %q", v)
	}
	if !regexp.MustCompile(`conflict +backup\.env BACKUP_SINK_URL`).MatchString(res.stdout) || !strings.Contains(res.stdout, `setup would write "https://vault.example.org"; kept`) {
		t.Fatalf("no conflict line:\n%s", res.stdout)
	}
}

// A kept backup token secret without its client ID file is reported until it is there,
// with the owner the backup sidecar needs.
func TestMissingBackupClientIDIsReported(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if res := r.run(append([]string{"--yes"}, groupArgs...)...); res.code != 0 {
		t.Fatalf("exit %d", res.code)
	}
	if err := os.Remove(filepath.Join(r.dir, "secrets/backup/access-client-id")); err != nil {
		t.Fatal(err)
	}
	res := r.run()
	if res.code != 1 || !strings.Contains(res.stdout, "missing: secrets/backup/access-client-id. The backup token's client secret is kept") ||
		!strings.Contains(res.stdout, "chown 10001:10001 secrets/backup/access-client-id") {
		t.Fatalf("exit %d\n%s", res.code, res.stdout)
	}
}

// The template's example value counts as unset under the adopt rule, so it is replaced
// (mutant B22: planning without the template would keep it as a conflict).
func TestBackupEnvReplacesTheTemplateExample(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	res := r.run(append([]string{"--yes", "--backup-hostname", "vault.example.org"}, groupArgs...)...)
	if res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	if v, _ := env(t, filepath.Join(r.dir, "backup.env")).Get("BACKUP_SINK_URL"); v != "https://vault.example.org" {
		t.Fatalf("BACKUP_SINK_URL = %q\n%s", v, res.stdout)
	}
}

// Review F-14 of #129: a sink URL on workers.dev (or outside the zone) blocks the whole
// run, and the message says how to go on.
func TestBackupHostOutsideTheZoneBlocksWithTheFlag(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	path := filepath.Join(r.dir, "backup.env")
	raw := strings.Replace(r.file("backup.env"), "BACKUP_SINK_URL=https://"+cffake.Backup, "BACKUP_SINK_URL=https://dashboard-backup-sink.club.workers.dev", 1)
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 1 || r.writes() != 0 {
		t.Fatalf("exit %d, %d writes\n%s", res.code, r.writes(), res.stdout)
	}
	for _, want := range []string{"dashboard-backup-sink.club.workers.dev is not in the zone example.org", "a workers.dev URL never is", "--backup-hostname backups.example.org"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, res.stdout)
		}
	}
}

// Issued secrets remain write-only even when their files are already there.
func TestHostSinkKeepsIssuedSecretsWriteOnly(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if res := r.run(append([]string{"--yes"}, groupArgs...)...); res.code != 0 {
		t.Fatalf("exit %d", res.code)
	}
	sink := newHostSecretSink(r.dir, r.owner, nil)
	for _, name := range []cfprovision.SecretName{cfprovision.SecretServicesToken, cfprovision.SecretBackupsToken, cfprovision.SecretTunnelToken} {
		if v, err := sink.Load(context.Background(), name); err == nil || v != "" {
			t.Errorf("Load(%s) = %d bytes, %v", name, len(v), err)
		}
	}
	if v, err := sink.Load(context.Background(), cfprovision.SecretBackupBearer); err != nil || v != r.bearer() {
		t.Fatalf("the bearer did not load: %v", err)
	}
}

// The person's request in fix round 1 of #129: a backup database and Worker that exist in
// another format are reported with what was found, what was expected and what to do, and
// the preview closes with one "Needs your attention" section.
func TestPreviewOfMismatchedBackupPieces(t *testing.T) {
	r := newApplyRig(t, cffake.Mismatched())
	res := r.run(groupArgs...)
	if res.code == 0 {
		t.Fatalf("an unconfirmed preview exited 0\n%s", res.stdout)
	}
	att := res.stdout[strings.Index(res.stdout, "Needs your attention ("):]
	for _, want := range []string{
		`table budgets is defined as "create table budgets(day text primary key,writes integer)"`,
		"found BACKUPS bound to D1 database d1-old; expected dashboard-backups (d1-backups)",
		"found compatibility date 2025-01-01; expected 2026-07-30",
		"your existing backups are in D1 database d1-old; keep that binding unless you mean to start the backups over",
		"Or: setup never changes an existing Worker",
		"--name-prefix",
	} {
		if !strings.Contains(att, want) {
			t.Errorf("Needs your attention lacks %q", want)
		}
	}
	if len(r.acct.Writes()) != 0 {
		t.Errorf("an unconfirmed preview wrote: %v", r.acct.Writes())
	}
	golden(t, "apply-preview-mismatched.txt", strings.ReplaceAll(res.stdout, r.dir, "<deploy-dir>"))
}

// Review G-2 of #129 (second pass), the reviewer's reproduction: the database is migrated,
// but D1 sends its rows without their definitions, and no Worker exists yet. The line is
// unknowable, not drift; the upload waits; the steps say how to go on without touching the
// database. Once the admin deploys the Worker by hand, setup adopts it and finishes.
func TestDefinitionsNotReturnedThenAWorkerDeployedByHandLetsTheRunFinish(t *testing.T) {
	routes := cffake.Live()
	routes[cffake.D1SQLKey("d1-backups")] = cffake.Response{Result: map[string]any{}}
	worker := map[string]cffake.Response{}
	for _, p := range []string{"/workers/scripts", "/workers/scripts/dashboard-backup-sink/settings",
		"/workers/scripts/dashboard-backup-sink/secrets", "/workers/scripts/dashboard-backup-sink/subdomain"} {
		worker[acctPath+p] = routes[acctPath+p]
		delete(routes, acctPath+p)
	}
	routes[acctPath+"/workers/scripts"] = cffake.Response{Result: []any{}}
	routes[acctPath+"/workers/domains"] = cffake.Response{Result: []any{}}
	r := newApplyRig(t, routes)

	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code == 0 || r.writes() != 0 {
		t.Fatalf("exit %d, %d writes\n%s", res.code, r.writes(), res.stdout)
	}
	for _, want := range []string{
		"unknowable  D1 migrations",
		"D1 did not return the definition of table budgets",
		"upload Worker",
		"deploy the Worker yourself (docs/deploy/fresh-install.md step 4, items 5 and 6) and run setup again: it adopts the Worker and continues",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("first run lacks %q:\n%s", want, res.stdout)
		}
	}

	for p, resp := range worker { // the admin deploys the Worker with Wrangler
		r.acct.Set(p, resp)
	}
	res = r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 0 {
		t.Fatalf("after the Worker was deployed: exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	attached := false
	for _, w := range r.acct.Writes() {
		if strings.Contains(w.Path, "/d1/") || strings.Contains(w.Path, "/workers/scripts") {
			t.Errorf("touched the database or the Worker: %s %s", w.Method, w.Path)
		}
		attached = attached || strings.HasSuffix(w.Path, "/workers/domains")
	}
	if !attached {
		t.Errorf("the custom domain was not attached to the adopted Worker:\n%s", res.stdout)
	}
}

// Review G-4 of #129 (second pass): a complete, healthy install (made by setup, with the
// session duration set) closes with no "Needs your attention" section, and its closing
// line does not point at one.
func TestHealthyInstallNeedsNoAttention(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if res := r.run(append([]string{"--yes", "--allow-org-session-write"}, groupArgs...)...); res.code != 0 {
		t.Fatalf("first run: exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	if strings.Contains(res.stdout, "Needs your attention") || strings.Contains(res.stdout, "except the items") ||
		!strings.Contains(res.stdout, "every step read back ok.\n") {
		t.Errorf("a healthy install is told it needs attention:\n%s", res.stdout)
	}
	golden(t, "apply-healthy.txt", strings.ReplaceAll(res.stdout, r.dir, "<deploy-dir>"))
}

// Review G-4 of #129 (second pass): an apply's closing section lists a manual step and its
// own drift line once (Bot Fight Mode on the live zone is both).
func TestClosingSectionListsAManualStepOnce(t *testing.T) {
	r := newApplyRig(t, cffake.Live())
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	att := res.stdout[strings.LastIndex(res.stdout, "Needs your attention ("):]
	if !strings.Contains(att, "  - manual: Bot Fight Mode is on") || strings.Contains(att, "  - drift: Bot Fight Mode") {
		t.Errorf("Bot Fight Mode is not listed once, as its manual step: %s", att)
	}
}

// Merging #128: `setup discord connect` writes DISCORD_WEBHOOK_URL_FILE into backup.env
// (hostfiles' backup-discord-webhook-url entry). The apply's backup.env writes, under the
// adopt rule, leave that key and its value as they are.
func TestApplyKeepsTheDiscordWebhookKeyInBackupEnv(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	path := filepath.Join(r.dir, "backup.env")
	const line = "DISCORD_WEBHOOK_URL_FILE=/run/secrets/backup/discord-webhook-url"
	raw := r.file("backup.env")
	if !strings.Contains(raw, line) {
		raw = strings.TrimRight(raw, "\n") + "\n" + line + "\n"
	}
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := r.run(append([]string{"--yes"}, groupArgs...)...); res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	after := r.file("backup.env")
	if strings.Count(after, "DISCORD_WEBHOOK_URL_FILE=") != 1 || !strings.Contains(after, line) {
		t.Errorf("the Discord webhook key changed:\n%s", after)
	}
	if !strings.Contains(after, "BACKUP_SINK_URL=https://"+cffake.Backup) {
		t.Errorf("the backup sink URL was not written:\n%s", after)
	}
}
