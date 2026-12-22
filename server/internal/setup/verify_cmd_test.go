package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/setup/cfapi"
	"officerdashboard/internal/setup/cffake"
	"officerdashboard/internal/setup/discord"
	"officerdashboard/internal/setup/discord/discordfake"
	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/kit"
	"officerdashboard/internal/setup/sinkbundle"
	"officerdashboard/internal/setup/verify"
	"officerdashboard/internal/setup/verify/verifytest"
)

const (
	verifyAppHost  = "dash.club.example" // freshArgs' --app-url
	verifySinkHost = "backups.club.example"
)

var verifyNow = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func TestVerifyBackupFreshnessFollowsSchedule(t *testing.T) {
	for _, c := range []struct {
		name, setting string
		age           time.Duration
		want          verify.Status
	}{
		{"default", "", 5 * time.Hour, verify.OK},
		{"daily at the threshold", "daily", 26 * time.Hour, verify.OK},
		{"daily past the threshold", "daily", 26*time.Hour + time.Second, verify.Problem},
		{"hourly at the threshold", "hourly", 3 * time.Hour, verify.OK},
		{"hourly past the threshold", "hourly", 3*time.Hour + time.Second, verify.Problem},
		{"six-hour at the threshold", "6h", 8 * time.Hour, verify.OK},
		{"six-hour past the threshold", "6h", 8*time.Hour + time.Second, verify.Problem},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newVerifyInstall(t)
			v.world.Worker.Snapshots = []string{verifyNow.Add(-c.age).Format(time.RFC3339)}
			run := verifyRun{dir: v.dir, now: verifyNow, deps: Deps{HTTPClient: v.world.Client()}}
			if c.setting != "" {
				// A valid saved setting takes precedence even over an invalid environment value.
				v.edit("backup.env", "BACKUP_SINK_URL=", "BACKUP_D1_SCHEDULE=invalid\nBACKUP_SINK_URL=")
				run.stack = &servicesInput{BackupSchedule: fmt.Sprintf(`{"d1Schedule":%q,"d1UtcHour":3,"driveSchedule":"monthly"}`, c.setting)}
			}
			run.backups(context.Background())
			for _, check := range run.report.Checks {
				if check.Name == "last backup" {
					if check.Status != c.want {
						t.Fatalf("last backup = %+v, want %v", check, c.want)
					}
					return
				}
			}
			t.Fatal("last backup check missing")
		})
	}
}

// verifyInstall is a finished install as setup leaves it, and the world it talks to.
type verifyInstall struct {
	t        *testing.T
	dir      string
	owner    *memOwner
	world    *verifytest.World
	discord  *discordfake.Server
	ps       string // what `docker compose ps --format json` printed; "-" for no --services-stdin
	sync     string // what `dashboard access-sync status` printed in the dashboard container
	secrets  []string
	services struct{ id, secret string }
	bearer   string
	cf       *cffake.Server            // the Cloudflare API, for the app's own token
	reader   func(string) cfapi.Reader // reads cf
}

func healthyServices() string {
	return `{"Service":"dashboard","State":"running","Health":"healthy","ExitCode":0}` + "\n" +
		`{"Service":"backup","State":"running","Health":"","ExitCode":0}` + "\n" +
		`{"Service":"cloudflared","State":"running","Health":"","ExitCode":0}` + "\n"
}

func newVerifyInstall(t *testing.T) *verifyInstall {
	t.Helper()
	v := &verifyInstall{t: t, dir: deployDir(t), owner: &memOwner{}, ps: healthyServices()}
	v.discord = discordfake.New()
	t.Cleanup(v.discord.Close)
	v.cf = cffake.Start(map[string]cffake.Response{})
	t.Cleanup(v.cf.Close)
	v.reader = func(tok string) cfapi.Reader { return cfapi.New(tok, cfapi.WithBaseURL(v.cf.URL), cfapi.WithRetry()) }
	secrets, _ := json.Marshal(map[string]string{
		"discord-client-secret": v.discord.ClientSecret, "tunnel-token": tunnelToken,
		"backup-access-client-id": accessID, "backup-access-client-secret": accessSecret,
	})
	args := append([]string{"--yes", "--deploy-dir", v.dir, "--secrets-stdin", "--age-recipient", recipientOf(t).Recipient()}, freshArgs...)
	args[len(args)-len(freshArgs)+3] = v.discord.ClientID // --discord-client-id
	if r := hostCmd(t, v.owner, string(secrets), args...); r.code != 0 {
		t.Fatalf("host: %d %s", r.code, r.stderr)
	}
	raw, err := os.ReadFile(filepath.Join(v.dir, "secrets/backup/bearer"))
	if err != nil {
		t.Fatal(err)
	}
	v.bearer = strings.TrimSpace(string(raw))
	v.services.id, v.services.secret = verifytest.Random(8)+".access", verifytest.Random(16)
	v.write("secrets/admin/services-access-client-id", v.services.id, 0o400)
	v.write("secrets/admin/services-access-client-secret", v.services.secret, 0o400)
	v.write("prod-image.env", "DASHBOARD_IMAGE=ghcr.io/club/dashboard@sha256:"+strings.Repeat("ab", 32)+"\n", 0o600)
	v.state(map[string]any{
		kit.StateNamePrefix: "", kit.StateServicesName: kit.ServicesTokenName, kit.StateBackupsName: kit.BackupsTokenName,
		kit.StateServicesExpiry: verifyNow.AddDate(0, 0, 300).Format(time.RFC3339), kit.StateBackupsExpiry: verifyNow.AddDate(0, 0, 301).Format(time.RFC3339),
	})
	v.world = verifytest.New(t, verifyAppHost, verifySinkHost)
	v.world.Site.ServicesID, v.world.Site.ServicesSecret = v.services.id, v.services.secret
	w := v.world.Worker
	w.AccessID, w.AccessSecret, w.Bearer = accessID, accessSecret, v.bearer
	w.Snapshots = []string{verifyNow.Add(-40 * time.Minute).Format("2006-01-02T15:04:05.000Z")}
	v.secrets = []string{v.discord.ClientSecret, tunnelToken, accessSecret, v.bearer, v.services.secret}
	return v
}

func (v *verifyInstall) write(rel, body string, mode os.FileMode) {
	v.t.Helper()
	p := filepath.Join(v.dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		v.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		v.t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		v.t.Fatal(err)
	}
}

// syncGroup is a sign-in group ID as dashboard.env holds it.
const syncGroup = "3f2c1a9e-0000-4000-8000-00000000abcd"

// syncOn sets the sign-in sync up as `setup apply --access-sync-token-file` leaves it: the
// three settings together and the token file, owned by the app user.
func (v *verifyInstall) syncOn() {
	v.t.Helper()
	spec := hostfiles.AccessSyncToken
	v.write(spec.Path, "sync-token-"+strings.Repeat("s", 30), 0o400)
	if err := v.owner.Chown(filepath.Join(v.dir, spec.Path), spec.Owner); err != nil {
		v.t.Fatal(err)
	}
	v.edit("dashboard.env", "APP_URL=", spec.EnvKey+"="+spec.EnvValue+"\nCLOUDFLARE_ACCESS_SYNC_GROUP_ID="+syncGroup+"\nCLOUDFLARE_ACCOUNT_ID="+strings.Repeat("a", 32)+"\nAPP_URL=")
}

func (v *verifyInstall) state(m map[string]any) {
	v.t.Helper()
	raw, _ := json.Marshal(m)
	v.write(hostfiles.StateFile, string(raw)+"\n", 0o600)
}

// edit replaces old with new in the deploy directory's file rel.
func (v *verifyInstall) edit(rel, old, new string) {
	v.t.Helper()
	p := filepath.Join(v.dir, rel)
	raw, err := os.ReadFile(p)
	if err != nil {
		v.t.Fatal(err)
	}
	if !strings.Contains(string(raw), old) {
		v.t.Fatalf("%s has no %q", rel, old)
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(raw), old, new, 1)), 0o600); err != nil {
		v.t.Fatal(err)
	}
}

type verifyResult struct {
	code           int
	stdout, stderr string
}

func (v *verifyInstall) run() verifyResult {
	v.t.Helper()
	var out, errb bytes.Buffer
	c := discord.New()
	c.BaseURL = v.discord.URL + "/api"
	args := []string{"verify", "--deploy-dir", v.dir}
	stdin := ""
	if v.ps != "-" {
		args = append(args, "--services-stdin")
		raw, _ := json.Marshal(servicesInput{PS: v.ps, AccessSync: v.sync})
		stdin = string(raw)
	}
	code := Run(context.Background(), args, Deps{
		Getenv: func(string) string { return "" }, Stdout: &out, Stderr: &errb, ReadFile: os.ReadFile,
		IsTerminal: func(int) bool { return false }, Stdin: strings.NewReader(stdin), Owner: v.owner,
		Discord: c, Now: func() time.Time { return verifyNow }, HTTPClient: withFakeSigningKeys(v.t, v.world.Client(), 0), NewReader: v.reader,
	})
	r := verifyResult{code, out.String(), errb.String()}
	for _, s := range v.secrets {
		if strings.Contains(r.stdout+r.stderr, s) {
			v.t.Errorf("the output holds a secret")
		}
	}
	// The bearer goes to the backup hostname only.
	for _, h := range v.world.HostsGiven(v.bearer) {
		if h != verifySinkHost {
			v.t.Errorf("the backup bearer was sent to %s", h)
		}
	}
	return r
}

var attentionCount = regexp.MustCompile(`Needs your attention \((\d+)\):`)

// attention is the "Needs your attention" section, checked to hold only items that need
// action, each with a way forward.
func attention(t *testing.T, out string) string {
	t.Helper()
	i := strings.Index(out, "Needs your attention (")
	if i < 0 {
		return ""
	}
	sec := out[i:]
	if j := strings.Index(sec, "\n\n"); j >= 0 {
		sec = sec[:j]
	}
	items := regexp.MustCompile(`(?m)^  - (problem|could not check): `).FindAllString(sec, -1)
	if n := regexp.MustCompile(`(?m)^  - `).FindAllString(sec, -1); len(n) != len(items) {
		t.Errorf("an item in Needs your attention is neither a problem nor a check that could not run:\n%s", sec)
	}
	if m := attentionCount.FindStringSubmatch(sec); m == nil || m[1] != fmt.Sprint(len(items)) {
		t.Errorf("the count does not match the items:\n%s", sec)
	}
	for _, block := range strings.Split(sec, "\n  - ")[1:] {
		if !strings.Contains(block, "What to do: ") {
			t.Errorf("an item has no way forward:\n%s", block)
		}
	}
	return sec
}

func TestVerifyHealthyInstallIsAllOK(t *testing.T) {
	v := newVerifyInstall(t)
	before := snapshot(t, v.dir)
	r := v.run()
	if r.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if strings.Contains(r.stdout, "Needs your attention") || !strings.Contains(r.stdout, "0 problems, 0 could not be checked") ||
		!strings.Contains(r.stdout, "The install works as the documentation describes.") {
		t.Errorf("a healthy install is not reported as one:\n%s", r.stdout)
	}
	for _, want := range []string{
		"Host files:", "Services:", "Dashboard and Access:", "Backups:", "Service tokens:", "Discord:",
		"the site without signing in: Access stops it (HTTP 302 to https://club.cloudflareaccess.com/cdn-cgi/access/login/dash.club.example)",
		"backup store without Access credentials: Access stops it", `backup store without the bearer: the Worker's 401 {"error":"unauthorized"}`,
		fmt.Sprintf("backup Worker revision: revision %d", sinkbundle.Revision), "last backup: 2026-11-28 11:20 UTC (40m0s ago)", "officer-dashboard services: expires on 2027-09-24, in 300 days",
		"client ID and secret: accepted", "dashboard: running healthy",
		"POST /api/ingest/luma", "Access let the service token through",
		"Access sync:", "state: off: not configured in dashboard.env (it is optional)",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("lacks %q", want)
		}
	}
	if !equalFiles(before, snapshot(t, v.dir)) {
		t.Error("verify changed a file")
	}
	// Review F-2 of #134: verify sends GET requests, plus exactly the four requests
	// mcp-check sends that the dashboard refuses. Checked on what was sent, not on source.
	var other []string
	for _, req := range v.world.Requests() {
		if !strings.HasPrefix(req, "GET ") {
			other = append(other, req)
		}
	}
	sort.Strings(other)
	want := []string{"OPTIONS " + verifyAppHost + " /mcp", "POST " + verifyAppHost + " /api/hooks/google-calendar", "POST " + verifyAppHost + " /api/ingest/luma", "POST " + verifyAppHost + " /mcp", "POST " + verifyAppHost + " /oauth/token"}
	if strings.Join(other, ",") != strings.Join(want, ",") {
		t.Errorf("requests other than GET: %q, want %q", other, want)
	}
	for _, req := range v.world.Worker.Seen() {
		if req.Path != "/usage" && req.Path != "/version" && req.Path != "/snapshots" {
			t.Errorf("verify asked the Worker for %s", req.Path)
		}
	}
	if strings.Contains(strings.Join(v.discord.Requests(), " "), "webhook") {
		t.Error("verify did more than check the client credentials with Discord")
	}
}

// Verify warns, and never fails, when the dashboard's own Cloudflare token reaches the
// account that holds the backup database. It finds out with GET requests only.
func TestVerifyWarnsWhenTheAppTokenReachesTheBackups(t *testing.T) {
	const list = "/accounts/" + cffake.AccountID + "/d1/database"
	db := func(name string) cffake.Response {
		return cffake.Response{Result: []any{map[string]any{"uuid": "d1", "name": name}}}
	}
	appToken := func(v *verifyInstall) string {
		token := verifytest.Random(20)
		v.secrets = append(v.secrets, token)
		v.write("secrets/app/cloudflare-api-token", token, 0o400)
		v.edit("dashboard.env", "APP_URL=", "CLOUDFLARE_API_TOKEN_FILE=/run/secrets/app/cloudflare-api-token\nCLOUDFLARE_ACCOUNT_ID="+cffake.AccountID+"\nAPP_URL=")
		return token
	}
	for _, c := range []struct {
		name, want string
		prefix     string
		answer     cffake.Response
	}{
		{"same account", "pending          app token and backups", "", db("dashboard-backups")},
		{"same account, named install", "pending          app token and backups", "staging-", db("staging-dashboard-backups")},
		{"another account", "ok               app token and backups", "", db("membership")},
		{"no D1 permission", "ok               app token and backups", "", cffake.Response{Status: 403, Code: 10000, Message: "Authentication error"}},
		{"no answer", "info             app token and backups", "", cffake.Response{Status: 500, Code: 1, Message: "down"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newVerifyInstall(t)
			v.cf.Set(list, c.answer)
			token := appToken(v)
			read := v.reader
			v.reader = func(tok string) cfapi.Reader {
				if tok != token {
					t.Error("not the dashboard's own token")
				}
				return read(tok)
			}
			v.state(map[string]any{
				kit.StateNamePrefix: c.prefix, kit.StateServicesExpiry: verifyNow.AddDate(0, 0, 300).Format(time.RFC3339), kit.StateBackupsExpiry: verifyNow.AddDate(0, 0, 301).Format(time.RFC3339),
			})
			r := v.run()
			if r.code != 0 || !strings.Contains(r.stdout, c.want) {
				t.Errorf("exit %d, want 0 and %q:\n%s", r.code, c.want, r.stdout)
			}
			for _, req := range v.cf.Requests() {
				if req.Method != "GET" || req.Path != list {
					t.Errorf("sent %s %s", req.Method, req.Path)
				}
			}
		})
	}
	v := newVerifyInstall(t)
	v.edit("dashboard.env", "APP_URL=", "CLOUDFLARE_API_TOKEN_FILE=/elsewhere/token\nCLOUDFLARE_ACCOUNT_ID="+cffake.AccountID+"\nAPP_URL=")
	if r := v.run(); !strings.Contains(r.stdout, "info             app token and backups") {
		t.Errorf("no line about a token file verify cannot read:\n%s", r.stdout)
	}
	// Without setup-state.json, or its name_prefix, the backup database's name is not known.
	for name, lose := range map[string]func(*verifyInstall){
		"state":  func(v *verifyInstall) { _ = os.Remove(filepath.Join(v.dir, hostfiles.StateFile)) },
		"prefix": func(v *verifyInstall) { v.state(map[string]any{}) },
	} {
		v := newVerifyInstall(t)
		v.cf.Set(list, db("staging-dashboard-backups"))
		appToken(v)
		lose(v)
		if r := v.run(); !strings.Contains(r.stdout, "info             app token and backups") {
			t.Errorf("a named install without its %s:\n%s", name, r.stdout)
		}
	}
}

func TestVerifyInviteBotMembership(t *testing.T) {
	v := newVerifyInstall(t)
	v.discord.BotAppID = "123456789012345699"
	// A key saved in Settings takes precedence over the host token.
	v.edit("dashboard.env", "APP_URL=", "DISCORD_BOT_TOKEN=unused-host-token\nAPP_URL=")
	v.write("secrets/app-managed/discord-bot-token", v.discord.BotToken, 0400)
	v.secrets = append(v.secrets, v.discord.BotToken)
	r := v.run()
	if r.code != 1 || !strings.Contains(r.stdout, "the bot is in no server") || !strings.Contains(r.stdout, discord.InviteURL(v.discord.BotAppID)) {
		t.Fatal("missing zero-server finding or correct invite link")
	}
	v.discord.InGuild = true
	r = v.run()
	if r.code != 0 || !strings.Contains(r.stdout, "invite DMs: the bot belongs to a server") {
		t.Fatal("joined bot failed verification")
	}
}

// Every failure verify must name, one at a time, each with the words that name it.
func TestVerifyNamesEachFailure(t *testing.T) {
	for _, c := range []struct {
		name   string
		break_ func(v *verifyInstall)
		want   []string // in the attention section
		code   int
	}{
		{"site without Access", func(v *verifyInstall) { v.world.Site.NoAccess = true },
			[]string{"problem: Dashboard and Access: the site without signing in", "without any sign-in", "docs/deploy/cloudflare.md step 3"}, 1},
		{"site does not answer", func(v *verifyInstall) { v.world.Site.Down = true },
			[]string{"problem: Dashboard and Access: the site without signing in", "does not answer", "logs --tail 50 cloudflared"}, 1},
		{"service token refused", func(v *verifyInstall) { v.world.Site.ServicesSecret = verifytest.Random(16) },
			[]string{"problem: Dashboard and Access: POST /api/ingest/luma", "Access refused the service token"}, 1},
		{"backup store without Access", func(v *verifyInstall) { v.world.Worker.NoAccess = true },
			[]string{"problem: Backups: backup store without Access credentials", "reached the Worker"}, 1},
		{"backup store does not answer", func(v *verifyInstall) { v.world.Worker.Down = true },
			[]string{"problem: Backups: backup store without Access credentials", "does not answer"}, 1},
		{"Access refuses the backup token", func(v *verifyInstall) { v.world.Worker.AccessSecret = verifytest.Random(16) },
			[]string{"problem: Backups: backup store without the bearer", "Access refused the backup service token", "expired"}, 1},
		{"Worker takes no bearer", func(v *verifyInstall) { v.world.Worker.IgnoreBearer = true },
			[]string{"problem: Backups: backup store without the bearer", "without the bearer"}, 1},
		{"Worker has another bearer", func(v *verifyInstall) { v.world.Worker.Bearer = verifytest.Random(32) },
			[]string{"problem: Backups: backup Worker revision", "refuses the bearer in secrets/backup/bearer",
				// Review F-3 of #134: whose Worker it is comes first; replacing its secret last.
				"What to do: check that BACKUP_SINK_URL in backup.env is this install's own backup hostname", "Or: if both are right, give the Worker the host's bearer",
				"This replaces the Worker's secret"}, 1},
		{"rate limited", func(v *verifyInstall) { v.world.Site.RateLimited = true },
			[]string{"could not check: Dashboard and Access: POST /oauth/token", "wait a minute and run `scripts/setup verify` again"}, 3},
		{"challenge in front", func(v *verifyInstall) { v.world.Site.Challenge = true },
			[]string{"problem: Dashboard and Access: the site without signing in", "challenge or firewall page", "not Access's sign-in"}, 1},
		{"Worker too old", func(v *verifyInstall) { v.world.Worker.Revision = 4 },
			[]string{"problem: Backups: backup Worker revision", "revision 4", "revision 6 features", "Backup uploads can continue", "redeploy the Worker"}, 1},
		{"no backup yet", func(v *verifyInstall) { v.world.Worker.Snapshots = nil },
			[]string{"problem: Backups: last backup", "no backup has succeeded yet", "--force-recreate backup"}, 1},
		{"last backup too old", func(v *verifyInstall) {
			v.world.Worker.Snapshots = []string{verifyNow.Add(-27 * time.Hour).Format("2006-01-02T15:04:05.000Z")}
		}, []string{"problem: Backups: last backup", "(27h0m0s ago)", "logs --tail 50 backup"}, 1},
		{"no recipient", func(v *verifyInstall) {
			r, _ := kit.ReadRecipient(v.dir)
			v.edit("backup.env", "BACKUP_AGE_RECIPIENT="+r, "BACKUP_AGE_RECIPIENT=age1...")
		}, []string{"problem: Backups: BACKUP_AGE_RECIPIENT", "not set", "scripts/setup kit --age-recipient"}, 1},
		{"token expires soon", func(v *verifyInstall) {
			v.state(map[string]any{kit.StateServicesName: "officer-dashboard services", kit.StateServicesExpiry: verifyNow.AddDate(0, 0, 12).Format(time.RFC3339),
				kit.StateBackupsExpiry: verifyNow.AddDate(0, 0, 300).Format(time.RFC3339)})
		}, []string{"problem: Service tokens: officer-dashboard services", "expires on 2026-12-10, in 12 days", "Refresh"}, 1},
		{"token expired", func(v *verifyInstall) {
			v.state(map[string]any{kit.StateServicesExpiry: verifyNow.AddDate(0, 0, 300).Format(time.RFC3339),
				kit.StateBackupsExpiry: verifyNow.AddDate(0, 0, -2).Format(time.RFC3339)})
		}, []string{"problem: Service tokens: dashboard-backups-host", "expired on 2026-11-26"}, 1},
		{"Discord refuses the secret", func(v *verifyInstall) { v.discord.ClientSecret = verifytest.Random(16) },
			[]string{"problem: Discord: client ID and secret", "Discord refuses them", "this replaces secrets/app/discord-client-secret"}, 1},
		{"no first owner", func(v *verifyInstall) {
			v.edit("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID=123456789012345679", "BOOTSTRAP_OWNER_DISCORD_ID=")
		},
			[]string{"problem: Discord: first owner", "scripts/setup discord connect"}, 1},
		{"secret file mode", func(v *verifyInstall) {
			if err := os.Chmod(filepath.Join(v.dir, "secrets/backup/bearer"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, []string{"problem: Host files: secrets/backup/bearer", "mode 0644", "the containers need 0400"}, 1},
		{"no token sealing key", func(v *verifyInstall) {
			if err := os.Remove(filepath.Join(v.dir, "secrets/app/token-sealing-key")); err != nil {
				t.Fatal(err)
			}
		}, []string{"problem: Host files: secrets/app/token-sealing-key", "scripts/setup host --yes"}, 1},
		{"line setup cannot read", func(v *verifyInstall) { v.edit("dashboard.env", "APP_URL=", "this is not a setting\nAPP_URL=") },
			[]string{"problem: Host files: dashboard.env", "cannot be read as KEY=value"}, 1},
		{"image not pinned", func(v *verifyInstall) {
			v.write("prod-image.env", "DASHBOARD_IMAGE=ghcr.io/club/dashboard:prod\n", 0o600)
		},
			[]string{"problem: Host files: prod-image.env", "not pinned by a sha256 digest"}, 1},
		{"dashboard unhealthy", func(v *verifyInstall) {
			v.ps = strings.Replace(healthyServices(), `"Health":"healthy"`, `"Health":"unhealthy"`, 1)
		}, []string{"problem: Services: dashboard", "health unhealthy", "logs --tail 50 dashboard"}, 1},
		{"cloudflared stopped", func(v *verifyInstall) {
			v.ps = strings.Replace(healthyServices(), `"Service":"cloudflared","State":"running","Health":"","ExitCode":0`, `"Service":"cloudflared","State":"exited","Health":"","ExitCode":1`, 1)
		}, []string{"problem: Services: cloudflared", "exited (exit code 1)"}, 1},
		{"no stack", func(v *verifyInstall) { v.ps = "" },
			[]string{"problem: Services: dashboard", "no container", "up -d"}, 1},
		{"stack state not given", func(v *verifyInstall) { v.ps = "-" },
			[]string{"could not check: Services: the stack", "scripts/setup verify"}, 3},
		{"access sync held", func(v *verifyInstall) {
			v.syncOn()
			v.sync = `{"state":"held","detail":"A change is held for someone with Approve sign-in changes to approve on the Officers page, Cloudflare access card."}`
		}, []string{"problem: Access sync: state", "A change is held for someone with Approve sign-in changes to approve", "someone with Approve sign-in changes acts on it on the Officers page, Cloudflare access card"}, 1},
		{"access sync configured, state unread", func(v *verifyInstall) {
			v.syncOn()
		}, []string{"could not check: Access sync: state", "configured in dashboard.env, but its state could not be read", "or look at the Officers page, Cloudflare access card"}, 3},
		{"only part of the sign-in sync is set", func(v *verifyInstall) {
			v.edit("dashboard.env", "APP_URL=", "CLOUDFLARE_ACCESS_SYNC_GROUP_ID="+syncGroup+"\nAPP_URL=")
			v.sync = `{"state":"misconfigured","detail":"The settings are incomplete."}`
		}, []string{"problem: Access sync: sign-in sync settings", "only some of the three are set", "scripts/setup apply --access-sync-token-file"}, 1},
		{"the sync's token file is gone", func(v *verifyInstall) {
			v.syncOn()
			v.sync = `{"state":"running","detail":"Running."}`
			_ = os.Remove(filepath.Join(v.dir, hostfiles.AccessSyncToken.Path))
		}, []string{"problem: Access sync: secrets/app/cloudflare-access-sync-token", "missing or empty, though dashboard.env names it"}, 1},
		{"the sync shares the analytics token", func(v *verifyInstall) {
			v.syncOn()
			v.sync = `{"state":"running","detail":"Running."}`
			raw, _ := os.ReadFile(filepath.Join(v.dir, hostfiles.AccessSyncToken.Path))
			v.write("secrets/app/cloudflare-api-token", string(raw), 0o400)
			v.edit("dashboard.env", "APP_URL=", "CLOUDFLARE_API_TOKEN_FILE=/run/secrets/app/cloudflare-api-token\nAPP_URL=")
		}, []string{"problem: Access sync: secrets/app/cloudflare-access-sync-token", "the same token as CLOUDFLARE_API_TOKEN: the dashboard refuses", "Account → Access: Groups → Edit"}, 1},
		{"the sync shares an analytics token set directly", func(v *verifyInstall) {
			v.syncOn()
			v.sync = `{"state":"running","detail":"Running."}`
			raw, _ := os.ReadFile(filepath.Join(v.dir, hostfiles.AccessSyncToken.Path))
			v.edit("dashboard.env", "APP_URL=", "CLOUDFLARE_API_TOKEN="+string(raw)+"\nAPP_URL=")
		}, []string{"problem: Access sync: secrets/app/cloudflare-access-sync-token", "the same token as CLOUDFLARE_API_TOKEN: the dashboard refuses"}, 1},
		{"the sync's token file belongs to root", func(v *verifyInstall) {
			v.syncOn()
			v.sync = `{"state":"running","detail":"Running."}`
			if err := v.owner.Chown(filepath.Join(v.dir, hostfiles.AccessSyncToken.Path), hostfiles.Root); err != nil {
				t.Fatal(err)
			}
		}, []string{"problem: Host files: secrets/app/cloudflare-access-sync-token", "the containers need 0400, 10001:10001"}, 1},
		{"only part of Access verification is set", func(v *verifyInstall) {
			v.edit("dashboard.env", "APP_URL=", "CLOUDFLARE_ACCESS_TEAM_DOMAIN=club.cloudflareaccess.com\nCLOUDFLARE_ACCESS_AUD=aud-site\nAPP_URL=")
		}, []string{"problem: Access sync: Access verification settings", "only 2 of the three are set", "scripts/setup apply"}, 1},
		{"no setup-state.json", func(v *verifyInstall) { _ = os.Remove(filepath.Join(v.dir, hostfiles.StateFile)) },
			[]string{"could not check: Service tokens: officer-dashboard services", "could not check: Service tokens: dashboard-backups-host", "records no expiry date", "scripts/setup apply"}, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newVerifyInstall(t)
			c.break_(v)
			r := v.run()
			if r.code != c.code {
				t.Fatalf("exit %d, want %d\n%s\n%s", r.code, c.code, r.stdout, r.stderr)
			}
			att := attention(t, r.stdout)
			for _, w := range c.want {
				if !strings.Contains(att, w) {
					t.Errorf("Needs your attention lacks %q:\n%s", w, r.stdout)
				}
			}
		})
	}
}

// Review N-2 of #134: a one-off `compose run` container left behind does not make a
// healthy service read as exited.
func TestVerifyIgnoresOneOffContainers(t *testing.T) {
	v := newVerifyInstall(t)
	v.ps = healthyServices() + `{"Service":"backup","State":"exited","Health":"","ExitCode":1,"Name":"officer-dashboard-backup-run-1a2b3c","Labels":"com.docker.compose.oneoff=True,com.docker.compose.service=backup"}` + "\n"
	if r := v.run(); r.code != 0 || !strings.Contains(r.stdout, "backup: running") {
		t.Fatalf("exit %d\n%s", r.code, r.stdout)
	}
}

func TestVerifyTakesNoToken(t *testing.T) {
	v := newVerifyInstall(t)
	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"verify", "--deploy-dir", v.dir, "--token-file", "x"}, Deps{Stdout: &out, Stderr: &errb})
	if code != 2 {
		t.Fatalf("exit %d", code)
	}
}

// The settings an apply writes for Access read as fine when whole: verify says the sync
// runs, names no problem, and never prints the sync's token.
func TestVerifyAccessSettingsWhole(t *testing.T) {
	v := newVerifyInstall(t)
	v.syncOn()
	v.sync = `{"state":"running","detail":"Running: the last pass succeeded."}`
	v.edit("dashboard.env", "APP_URL=", "CLOUDFLARE_ACCESS_TEAM_DOMAIN=club.cloudflareaccess.com\nCLOUDFLARE_ACCESS_AUD=aud-site\nCLOUDFLARE_ACCESS_SERVICE_AUD=aud-services\nAPP_URL=")
	r := v.run()
	if r.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	for _, want := range []string{"all three set for club.cloudflareaccess.com", "sign-in sync settings", "present, and not the analytics token"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("verify does not say %q:\n%s", want, r.stdout)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(v.dir, hostfiles.AccessSyncToken.Path))
	if strings.Contains(r.stdout+r.stderr, strings.TrimSpace(string(raw))) {
		t.Fatal("verify printed the sync's token")
	}
}
