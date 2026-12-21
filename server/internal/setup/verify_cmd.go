package setup

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/setup/cfapi"
	"officerdashboard/internal/setup/discord"
	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/kit"
	"officerdashboard/internal/setup/sinkbundle"
	"officerdashboard/internal/setup/verify"
)

const verifyUsage = `usage: dashboard setup verify [--deploy-dir DIR] [--services-stdin]

Checks that a finished install works, and changes nothing: it writes no file and sends
nothing to Cloudflare or Discord that changes them. It asks for no Cloudflare API token;
with the dashboard's own, if it has one, it only lists databases.

It checks the host files setup writes (owners, modes, lines setup cannot read), the
stack's services (from ` + "`docker compose ps`" + `, which scripts/setup verify passes on standard
input), the dashboard through its public hostname and Cloudflare Access in front of it
(the checks of mcp-check), the backup store and the last backup, whether the dashboard's
own Cloudflare token reaches the backup database (a warning), the service tokens'
expiry dates recorded in setup-state.json, and the Discord client credentials.

Each check is ok, a problem, could not be checked, pending (a step still to take, such
as switching Access from report mode to enforce) or for information, with what was found,
what was expected and what to do. Exit codes: 0 no problem (pending and for-information
checks included), 1 a problem, 2 usage, 3 no problem but something could not be checked.

Flags:
`

// verifyExpiryWarning is how far ahead a service token's expiry is a problem (plan risk 16).
const verifyExpiryWarning = 30 * 24 * time.Hour

var pinnedImage = regexp.MustCompile(`^[^@\s]+@sha256:[0-9a-f]{64}$`)

// composeService is the part of one `docker compose ps --format json` entry verify reads.
type composeService struct {
	Service  string `json:"Service"`
	State    string `json:"State"`
	Health   string `json:"Health"`
	ExitCode int    `json:"ExitCode"`
	Status   string `json:"Status"`
	Name     string `json:"Name"`
	Labels   string `json:"Labels"`
}

// servicesInput is what scripts/setup verify passes on standard input: the output of
// `docker compose ps --all --format json`, or why it could not be read.
type servicesInput struct {
	PS    string `json:"ps"`
	Error string `json:"error"`
	// AccessSync is what `dashboard access-sync status` printed in the running dashboard
	// container (one JSON line, no secret), or AccessSyncError why it could not run.
	AccessSync          string `json:"access_sync"`
	AccessSyncError     string `json:"access_sync_error"`
	BackupSchedule      string `json:"backup_schedule"`
	BackupScheduleError string `json:"backup_schedule_error"`
}

func runVerify(ctx context.Context, args []string, deps Deps) int {
	fs := flag.NewFlagSet("setup verify", flag.ContinueOnError)
	fs.SetOutput(deps.Stderr)
	fs.Usage = func() {
		fmt.Fprint(deps.Stderr, verifyUsage)
		fs.PrintDefaults()
	}
	var dir string
	var servicesStdin bool
	fs.StringVar(&dir, "deploy-dir", ".", "the deployment directory (server/deploy)")
	fs.BoolVar(&servicesStdin, "services-stdin", false, "read the stack's state from standard input (set by scripts/setup verify)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(deps.Stderr, "setup verify: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	now := time.Now
	if deps.Now != nil {
		now = deps.Now
	}
	v := &verifyRun{deps: deps, dir: dir, now: now()}
	app := realValue(dir, ".env", "APP_URL")
	v.report.Target = app
	if app == "" {
		v.report.Target = dir
	}
	v.host()
	v.services(servicesStdin)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	v.dashboard(ctx, app)
	v.backups(ctx)
	v.tokens()
	v.discord(ctx)
	v.accessSettings(ctx)
	v.backupReach(ctx) // optional, so it gets what the other checks leave of the time
	v.accessSync()
	if err := v.report.Write(deps.Stdout, v.hide...); err != nil {
		fmt.Fprintln(deps.Stderr, "setup verify:", err)
		return 1
	}
	return v.report.Code()
}

type verifyRun struct {
	deps   Deps
	dir    string
	now    time.Time
	report verify.Report
	stack  *servicesInput // what scripts/setup read from the running stack
	hide   []string       // every secret read, kept out of the output
}

func (v *verifyRun) add(c ...verify.Check) { v.report.Add(c...) }

// secret reads one secret setup manages from its host file. It returns "" and a check
// that could not run when the file is missing, empty, or one the admin keeps elsewhere.
func (v *verifyRun) secret(section, name string) (string, *verify.Check) {
	s, err := storedSecret(v.dir, name)
	switch {
	case err != nil:
		return "", &verify.Check{Section: section, Name: name, Status: verify.Unchecked, Found: err.Error(),
			Expected: "a file setup can read", Do: []string{"check its mode and owner (the Host files lines above)"}}
	case s.elsewhere != "":
		return "", &verify.Check{Section: section, Name: name, Status: verify.Unchecked,
			Found:    fmt.Sprintf("%s in %s points at %s, a file you manage", s.spec.EnvKey, s.spec.EnvFile, s.elsewhere),
			Expected: s.spec.EnvKey + "=" + s.spec.EnvValue + ", the file setup manages",
			Do:       []string{"check this by hand, or point " + s.spec.EnvKey + " at " + s.spec.EnvValue + " and move the value to " + s.spec.Path}}
	case !s.here || s.value == "":
		return "", nil
	}
	v.hide = append(v.hide, s.value)
	return s.value, nil
}

// rawSecret reads a file under the deploy directory that no env key names (the services
// token in secrets/admin).
func (v *verifyRun) rawSecret(rel string) string {
	raw, err := os.ReadFile(filepath.Join(v.dir, rel))
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(raw))
	if s != "" {
		v.hide = append(v.hide, s)
	}
	return s
}

// host checks the files `setup host --yes` and `setup apply` write: the host plan (owners,
// modes, settings) must have nothing left to do, no env file may hold a line setup cannot
// read, prod-image.env must pin a digest, and setup-state.json must be setup's.
func (v *verifyRun) host() {
	sec := verify.SectionHost
	p, _, err := planHost(v.deps, hostInputs{dir: v.dir, noBearer: true})
	if err != nil {
		v.add(verify.Check{Section: sec, Name: "host files", Status: verify.Problem, Found: err.Error(),
			Expected: "the deploy directory as `scripts/setup host --yes` leaves it",
			Do:       []string{"run `scripts/setup host --dry-run`, which says the same and plans the fix"}})
	} else {
		fine := 0
		for _, a := range p.Actions {
			name := a.Path
			if a.Key != "" {
				name += " " + a.Key
			}
			c := verify.Check{Section: sec, Name: name, Status: verify.Problem, Found: string(a.Kind) + ": " + a.Detail}
			switch {
			case a.Kind == hostfiles.Exists:
				fine++
				continue
			case a.Kind == hostfiles.Missing && (coveredLater[a.Key] || coveredLater[a.Path]):
				continue // its own section says what is missing and what to do
			}
			switch a.Kind {
			case hostfiles.Create, hostfiles.Update:
				c.Found = "not there yet (`scripts/setup host` would " + string(a.Kind) + " it: " + a.Detail + ")"
				c.Expected = "what `scripts/setup host --yes` writes"
				c.Do = []string{"run `scripts/setup host --dry-run` to see the line, then `scripts/setup host --yes`, which only adds what is missing"}
			case hostfiles.Missing:
				c.Found = "no value: " + a.Detail
				c.Expected = "a value setup cannot make itself"
				c.Do = []string{"give it as the line says, then run `scripts/setup host --yes`"}
			case hostfiles.Conflict:
				c.Found = a.Detail
				c.Expected = "what docs/deploy/fresh-install.md step 5 describes"
				c.Do = []string{"fix it by hand as the line says (setup never changes what exists); `scripts/setup host --dry-run` shows it again"}
			}
			v.add(c)
		}
		v.add(verify.Check{Section: sec, Name: "env and secret files", Status: verify.OK,
			Found: fmt.Sprintf("%d files, directories and settings as setup writes them, owners and modes included", fine)})
	}
	for _, name := range []string{".env", "dashboard.env", "backup.env", "prod-image.env"} {
		raw, err := os.ReadFile(filepath.Join(v.dir, name))
		if err != nil {
			continue // a missing file is the plan's line above (prod-image.env is checked below)
		}
		if bad := hostfiles.ParseEnv(raw).UnreadableLines(); len(bad) > 0 {
			v.add(verify.Check{Section: sec, Name: name, Status: verify.Problem,
				Found:    fmt.Sprintf("line %s cannot be read as KEY=value", joinInts(bad)),
				Expected: "only KEY=value settings, comments (#) and blank lines: Docker Compose refuses or misreads anything else",
				Do:       []string{"open " + name + " and fix or comment out those lines (setup never edits a line it cannot read)"}})
		}
	}
	v.pin()
	v.stateFile()
}

// coveredLater are the settings and files whose absence a later section reports with its
// own fix, so the host section does not list them twice.
var coveredLater = map[string]bool{
	kit.RecipientKey: true, "DISCORD_CLIENT_ID": true, "BOOTSTRAP_OWNER_DISCORD_ID": true, "secrets/app/discord-client-secret": true,
}

func joinInts(n []int) string {
	s := make([]string, len(n))
	for i, x := range n {
		s[i] = fmt.Sprint(x)
	}
	return strings.Join(s, ", ")
}

func (v *verifyRun) pin() {
	c := verify.Check{Section: verify.SectionHost, Name: "prod-image.env", Expected: "DASHBOARD_IMAGE=<registry>/<name>@sha256:<digest>, the approved image pinned by digest"}
	raw, err := os.ReadFile(filepath.Join(v.dir, "prod-image.env"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		c.Status, c.Found = verify.Problem, "there is no prod-image.env"
		c.Do = []string{"run `scripts/setup host --yes --image <registry>/<name>`, which pins the approved :prod digest"}
	case err != nil:
		c.Status, c.Found, c.Do = verify.Problem, "cannot read it: "+unwrapPath(err).Error(), []string{"check its mode and owner"}
	default:
		img, _ := hostfiles.ParseEnv(raw).Get("DASHBOARD_IMAGE")
		if pinnedImage.MatchString(strings.TrimSpace(img)) {
			c.Status, c.Found = verify.OK, "DASHBOARD_IMAGE is pinned by digest"
		} else {
			c.Status, c.Found = verify.Problem, "DASHBOARD_IMAGE is not pinned by a sha256 digest"
			c.Do = []string{"fix it by hand (docs/deploy/fresh-install.md step 5); setup never replaces a pin"}
		}
	}
	v.add(c)
}

// readState reads setup-state.json: nil when it does not exist, an error when it is not
// setup's (not a regular file, or not a JSON object).
func (v *verifyRun) readState() (map[string]any, error) {
	path := filepath.Join(v.dir, kit.StateFile)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, unwrapPath(err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("it is not a regular file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, unwrapPath(err)
	}
	state := map[string]any{}
	if err := json.Unmarshal(raw, &state); err != nil || state == nil {
		return nil, errors.New("it is not a JSON object")
	}
	return state, nil
}

func (v *verifyRun) stateFile() {
	c := verify.Check{Section: verify.SectionHost, Name: kit.StateFile, Expected: "a JSON object, mode 0600, owner root, as `scripts/setup apply` writes it"}
	state, err := v.readState()
	switch {
	case err != nil:
		c.Status, c.Found = verify.Problem, err.Error()
		c.Do = []string{"move it aside and run `scripts/setup apply`, which writes it again (it holds only names and dates, no secret)"}
	case state == nil:
		c.Status, c.Found = verify.OK, "not there: `scripts/setup apply` writes it (an install made by hand has none)"
	default:
		path := filepath.Join(v.dir, kit.StateFile)
		info, err := os.Lstat(path)
		if err != nil {
			c.Status, c.Found = verify.Problem, "stat failed: "+unwrapPath(err).Error()
		} else if ids, err := cmp.Or(v.deps.Owner, hostfiles.SystemOwner()).Owner(path); err != nil {
			c.Status, c.Found = verify.Problem, "owner lookup failed: "+unwrapPath(err).Error()
		} else if info.Mode().Perm() == 0o600 && ids == hostfiles.Root {
			c.Status, c.Found = verify.OK, "mode 0600, owner root"
		} else {
			c.Status = verify.Problem
			c.Found = fmt.Sprintf("mode %04o, owner %d:%d", info.Mode().Perm(), ids.UID, ids.GID)
			c.Do = []string{"chown root:root " + kit.StateFile + " && chmod 600 " + kit.StateFile + " in the deploy directory"}
		}
	}
	v.add(c)
}

// services reads the stack's state from what scripts/setup verify ran (`docker compose ps
// --all --format json` in the deploy directory): the container cannot run Compose itself.
func (v *verifyRun) services(fromStdin bool) {
	sec := verify.SectionServices
	unchecked := func(found string) {
		v.add(verify.Check{Section: sec, Name: "the stack", Status: verify.Unchecked, Found: found,
			Expected: "dashboard healthy, backup and cloudflared running",
			Do: []string{"run `scripts/setup verify` on the host, which reads them with docker compose", "or look yourself: " +
				"`docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps` in the deploy directory"}})
	}
	if !fromStdin {
		unchecked("not given (`dashboard setup verify` runs in a container, which cannot run Compose)")
		return
	}
	var in servicesInput
	raw, err := io.ReadAll(io.LimitReader(v.deps.Stdin, 1<<20))
	if err != nil || json.Unmarshal(raw, &in) != nil {
		unchecked("scripts/setup did not pass the stack's state")
		return
	}
	v.stack = &in
	if in.Error != "" {
		unchecked("docker compose ps failed: " + in.Error)
		return
	}
	got, err := parseComposePS(in.PS)
	if err != nil {
		unchecked("the output of docker compose ps cannot be read")
		return
	}
	logs := func(name string) string {
		return "read its log: `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --tail 50 " + name + "` in the deploy directory"
	}
	up := "start the stack: `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d` in the deploy directory (docs/deploy/fresh-install.md step 6)"
	for _, want := range []struct{ name, needs string }{
		{"dashboard", "running and healthy (its health check)"},
		{"backup", "running (it has no health check)"},
		{"cloudflared", "running"},
	} {
		c := verify.Check{Section: sec, Name: want.name, Expected: want.needs}
		s, ok := got[want.name]
		switch {
		case !ok:
			c.Status, c.Found, c.Do = verify.Problem, "no container", []string{up}
		case s.State != "running":
			c.Status, c.Found = verify.Problem, fmt.Sprintf("%s (exit code %d)", s.State, s.ExitCode)
			c.Do = []string{logs(want.name), up}
		case want.name == "dashboard" && s.Health == "starting":
			c.Status, c.Found, c.Do = verify.Unchecked, "running, health check still starting", []string{"run `scripts/setup verify` again in a minute"}
		case want.name == "dashboard" && s.Health != "healthy":
			c.Status, c.Found = verify.Problem, "running, health "+or(s.Health, "unknown")
			c.Do = []string{logs(want.name)}
		default:
			c.Status, c.Found = verify.OK, strings.TrimSpace(s.State+" "+s.Health)
		}
		v.add(c)
	}
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// parseComposePS reads `docker compose ps --format json`: a JSON array (Compose before
// 2.21) or one JSON object per line (later), keyed by service.
func parseComposePS(s string) (map[string]composeService, error) {
	out := map[string]composeService{}
	s = strings.TrimSpace(s)
	if s == "" {
		return out, nil
	}
	var list []composeService
	if strings.HasPrefix(s, "[") {
		if err := json.Unmarshal([]byte(s), &list); err != nil {
			return nil, err
		}
	} else {
		dec := json.NewDecoder(bytes.NewReader([]byte(s)))
		for dec.More() {
			var c composeService
			if err := dec.Decode(&c); err != nil {
				return nil, err
			}
			list = append(list, c)
		}
	}
	for _, c := range list {
		// A one-off `compose run` container shares its service name; it says nothing about
		// the service, so it is skipped, and a running entry wins (review N-2 of #134).
		if strings.Contains(c.Labels, "com.docker.compose.oneoff=True") {
			continue
		}
		if prev, ok := out[c.Service]; ok && prev.State == "running" && c.State != "running" {
			continue
		}
		out[c.Service] = c
	}
	return out, nil
}

func (v *verifyRun) dashboard(ctx context.Context, app string) {
	if app == "" {
		v.add(verify.Check{Section: verify.SectionDashboard, Name: "public hostname", Status: verify.Problem, Found: "APP_URL is not set in .env",
			Expected: "APP_URL=https://<dashboard hostname>", Do: []string{"run `scripts/setup host --app-url https://<dashboard hostname> --yes`"}})
		return
	}
	id := v.rawSecret("secrets/admin/services-access-client-id")
	secret := v.rawSecret("secrets/admin/services-access-client-secret")
	if id == "" || secret == "" {
		id, secret = "", "" // mcp-check then reports the service path as information only
	}
	v.add(verify.Dashboard(ctx, v.deps.HTTPClient, app, id, secret)...)
}

func (v *verifyRun) backups(ctx context.Context) {
	sec := verify.SectionBackups
	var maxAge time.Duration
	switch {
	case v.stack != nil && (v.stack.BackupScheduleError != "" || v.stack.Error != ""):
		// With a saved policy, backup.env can describe a different cadence.
	case v.stack != nil && v.stack.BackupSchedule != "":
		var saved backupcadence.Settings
		if err := json.Unmarshal([]byte(v.stack.BackupSchedule), &saved); err == nil && saved.Valid() {
			maxAge = saved.D1().MaxAge()
		}
	default:
		initial, err := backupcadence.FromEnv(func(key string) string { return realValue(v.dir, "backup.env", key) })
		if err != nil {
			v.add(verify.Check{Section: sec, Name: "backup schedule", Status: verify.Problem, Found: err.Error(),
				Do: []string{"correct the initial setting in backup.env and recreate the backup service"}})
		} else {
			maxAge = initial.D1().MaxAge()
		}
	}
	rc := verify.Check{Section: sec, Name: kit.RecipientKey, Expected: "set to the club's age recipient, so the backup service can encrypt"}
	switch r, err := kit.ReadRecipient(v.dir); {
	case err != nil:
		rc.Status, rc.Found = verify.Problem, err.Error()
		rc.Do = []string{"fix backup.env by hand as the message says; then run `scripts/setup verify` again"}
	case r == "":
		rc.Status, rc.Found = verify.Problem, "not set: scheduled backups cannot encrypt"
		rc.Do = []string{"run `scripts/setup kit --age-recipient age1…` with a key made on the recovery workstation (recommended)",
			"or `scripts/setup kit`, which makes the key on this host and shows it once"}
	default:
		if err := kit.CheckRecipient(r); err != nil {
			rc.Status, rc.Found = verify.Problem, "set, but "+err.Error()
			rc.Do = []string{"fix it by hand in backup.env; setup never replaces a recipient, because earlier backups open only with its key"}
		} else {
			rc.Status, rc.Found = verify.OK, "set"
		}
	}
	v.add(rc)
	sink := realValue(v.dir, "backup.env", "BACKUP_SINK_URL")
	if sink == "" {
		v.add(verify.Check{Section: sec, Name: "backup store", Status: verify.Problem, Found: "BACKUP_SINK_URL is not set in backup.env",
			Expected: "BACKUP_SINK_URL=https://<backup hostname>",
			Do:       []string{"run `scripts/setup apply`, which writes it once the backup Worker's custom domain reads back"}})
		return
	}
	var b verify.Backup
	b.SinkURL = sink
	for _, s := range []struct {
		name string
		to   *string
	}{{"backup-access-client-id", &b.AccessID}, {"backup-access-client-secret", &b.AccessSecret}, {"backup-bearer", &b.Bearer}} {
		val, c := v.secret(sec, s.name)
		if c != nil {
			v.add(*c)
			return
		}
		*s.to = val
	}
	b.MinRevision, b.ImageRevision = sinkbundle.MinRevision, sinkbundle.Revision
	b.Now, b.MaxAge = v.now, maxAge
	v.add(verify.BackupStore(ctx, v.deps.HTTPClient, b)...)
}

// backupReach warns when the dashboard's own Cloudflare token reaches the backup database: a
// D1 permission covers every database of the account. It is a warning at most, because the
// install works and setup itself makes the backup database in that account.
func (v *verifyRun) backupReach(ctx context.Context) {
	get := func(key string) string { return realValue(v.dir, "dashboard.env", key) }
	token, account := get("CLOUDFLARE_API_TOKEN"), get(envSyncAccount)
	if rel, ok := hostfiles.HostPath("dashboard.env", get(envAnalyticsFile)); ok {
		token = v.rawSecret(rel)
	}
	c := verify.Check{Section: verify.SectionBackups, Name: "app token and backups"}
	if token == "" && get(envAnalyticsFile) != "" {
		c.Status, c.Found = verify.Info, "could not be checked: verify cannot read the file in "+envAnalyticsFile
		v.add(c)
		return
	}
	if token == "" || account == "" {
		return
	}
	v.hide = append(v.hide, token)
	state, _ := v.readState()
	prefix, ok := state[kit.StateNamePrefix].(string) // "" without a prefix; setup always writes it
	if !ok {
		c.Status, c.Found = verify.Info, "could not be checked: "+kit.StateFile+", which names the backup database, is missing, unreadable or incomplete"
		v.add(c)
		return
	}
	name := prefix + "dashboard-backups"
	type database struct {
		Name string `json:"name"`
	}
	all, err := cfapi.ListAll[database](ctx, v.deps.NewReader(token), "/accounts/"+url.PathEscape(account)+"/d1/database", url.Values{"name": {name}})
	c.Status, c.Found = verify.OK, "the dashboard's Cloudflare token does not reach "+name
	switch {
	case cfapi.IsForbidden(err):
	case err != nil:
		c.Status, c.Found = verify.Info, "could not be checked: "+err.Error()
	case slices.Contains(all, database{name}):
		c.Status, c.Found = verify.Pending, "the dashboard's Cloudflare token reaches "+name+": with D1 Edit, whoever holds it can change or delete the backups"
		c.Expected = "a token that does not reach the backup database"
		c.Do = []string{"keep the backup database and Worker in a Cloudflare account of their own (docs/configuration.md, CLOUDFLARE_API_TOKEN)",
			"if nobody edits members in the dashboard, give its token D1 Read instead of D1 Edit"}
	}
	v.add(c)
}

// tokens checks the service tokens' expiry dates that `setup apply` recorded.
func (v *verifyRun) tokens() {
	state, err := v.readState()
	for _, t := range []struct{ label, nameKey, expiryKey, def string }{
		{"services token", kit.StateServicesName, kit.StateServicesExpiry, "officer-dashboard services"},
		{"backups token", kit.StateBackupsName, kit.StateBackupsExpiry, "officer-dashboard backups"},
	} {
		name := t.def
		if s, ok := state[t.nameKey].(string); ok && s != "" {
			name = s
		}
		c := verify.Check{Section: verify.SectionTokens, Name: name, Expected: "more than 30 days before it expires"}
		where := "Zero Trust → Access controls → Service credentials → Service Tokens → " + name
		raw, _ := state[t.expiryKey].(string)
		at, perr := time.Parse(time.RFC3339Nano, raw)
		switch {
		case err != nil || raw == "" || perr != nil:
			c.Status = verify.Unchecked
			c.Found = kit.StateFile + " records no expiry date for it"
			if err != nil {
				c.Found = kit.StateFile + " cannot be read (" + err.Error() + ")"
			}
			c.Do = []string{"read the date in Cloudflare: " + where,
				"or run `scripts/setup apply`, which records it (it changes nothing in Cloudflare when nothing is missing)"}
		default:
			left := at.Sub(v.now)
			date := at.UTC().Format("2006-01-02")
			renew := "extend it in Cloudflare: " + where + " → Refresh, which keeps its Client ID and secret; then run `scripts/setup apply` to record the new date"
			switch {
			case left <= 0:
				c.Status, c.Found = verify.Problem, "expired on "+date
				c.Do = []string{renew}
			case left <= verifyExpiryWarning:
				c.Status, c.Found = verify.Problem, fmt.Sprintf("expires on %s, in %d days", date, int(left.Hours()/24))
				c.Do = []string{renew}
			default:
				c.Status, c.Found = verify.OK, fmt.Sprintf("expires on %s, in %d days", date, int(left.Hours()/24))
			}
		}
		v.add(c)
	}
}

func (v *verifyRun) discord(ctx context.Context) {
	sec := verify.SectionDiscord
	id := realValue(v.dir, "dashboard.env", "DISCORD_CLIENT_ID")
	secret, sc := v.secret(sec, "discord-client-secret")
	cred := verify.Check{Section: sec, Name: "client ID and secret", Expected: "Discord accepts them (a client-credentials request)"}
	switch {
	case sc != nil:
		v.add(*sc)
	case id == "" || secret == "":
		cred.Status, cred.Found = verify.Problem, "DISCORD_CLIENT_ID in dashboard.env or secrets/app/discord-client-secret is missing"
		cred.Do = []string{"run `scripts/setup discord --yes` (docs/deploy/fresh-install.md step 3)"}
		v.add(cred)
	default:
		err := discordClient(v.deps).CheckClient(ctx, id, discord.Secret(secret))
		switch {
		case err == nil:
			cred.Status, cred.Found = verify.OK, "accepted"
		case discord.IsRejected(err):
			cred.Status, cred.Found = verify.Problem, "Discord refuses them"
			cred.Do = []string{"check that DISCORD_CLIENT_ID in dashboard.env is this application's (Developer Portal → your app → OAuth2)",
				"if the client secret was reset there, store the new one: `scripts/setup host --rotate discord-client-secret --secret discord-client-secret=FILE --yes` " +
					"(this replaces secrets/app/discord-client-secret), then restart the dashboard"}
		default:
			cred.Status, cred.Found = verify.Unchecked, err.Error()
			cred.Do = []string{"run `scripts/setup verify` again later"}
		}
		v.add(cred)
	}
	own := verify.Check{Section: sec, Name: "first owner", Expected: "BOOTSTRAP_OWNER_DISCORD_ID set in dashboard.env; the dashboard makes that Discord user its owner when it starts with none"}
	if o := realValue(v.dir, "dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID"); o != "" {
		own.Status, own.Found = verify.OK, "BOOTSTRAP_OWNER_DISCORD_ID is set (the setup page shows whether the owner has signed in)"
	} else {
		own.Status, own.Found = verify.Problem, "BOOTSTRAP_OWNER_DISCORD_ID is not set, so the dashboard has no way to name its first owner"
		own.Do = []string{"with the stack running, run `scripts/setup discord connect`, which writes your Discord ID as the first owner"}
	}
	v.add(own)
	v.inviteDMs(ctx)
}

func (v *verifyRun) inviteDMs(ctx context.Context) {
	sec := verify.SectionDiscord
	dir := managed.Dir{Path: filepath.Join(v.dir, hostfiles.ManagedDir.Path)}
	token, _, saved, _ := dir.Read(managed.DiscordBotToken)
	if !saved {
		token = realValue(v.dir, "dashboard.env", managed.DiscordBotToken)
		if realValue(v.dir, "dashboard.env", "DISCORD_BOT_TOKEN_FILE") != "" {
			var issue *verify.Check
			token, issue = v.secret(sec, "discord-bot-token")
			if issue != nil {
				v.add(*issue)
				return
			}
		}
	}
	if token == "" {
		return
	} // Invite DMs are optional.
	v.hide = append(v.hide, token)
	bot := discord.Secret(token)
	client := discordClient(v.deps)
	joined, err := client.HasGuild(ctx, bot)
	c := verify.Check{Section: sec, Name: "invite DMs", Expected: "the bot belongs to a server shared with invite recipients"}
	switch {
	case discord.IsRejected(err):
		c.Status, c.Found = verify.Problem, "Discord rejected the bot token"
		c.Do = []string{"check the bot token saved in Settings or configured on the host"}
	case err != nil:
		c.Status, c.Found = verify.Unchecked, "Discord could not confirm the bot's server membership"
		c.Do = []string{"run scripts/setup verify again later"}
	case !joined:
		c.Status, c.Found = verify.Problem, "the bot is in no server, so it cannot deliver invite DMs"
		c.Do = []string{"open the bot's application in the Discord Developer Portal and invite it to the club server with the bot scope and zero permissions"}
		// A bot saved in Settings may belong to a different app than the sign-in client.
		if app, err := client.Application(ctx, bot); err == nil && snowflake.MatchString(app.ID) {
			c.Do = []string{"add the bot to the club server using " + discord.InviteURL(app.ID)}
		}
	default:
		c.Status, c.Found = verify.OK, "the bot belongs to a server"
	}
	v.add(c)
}

// siteAudience compares the configured team and site audience with the application
// Cloudflare actually sends a signed-out visitor of APP_URL to sign in to. A mismatch
// means the dashboard would refuse every browser request once restarted with these
// settings; it is reported before the restart, not found after it. In report mode the
// requests are let through and only logged as refused, which the finding says (report).
func (v *verifyRun) siteAudience(ctx context.Context, c *verify.Check, team, aud, svc string, report bool) {
	app := realValue(v.dir, ".env", "APP_URL")
	if app == "" {
		return
	}
	gotTeam, gotAUD, ok, err := verify.AccessSignIn(ctx, v.deps.HTTPClient, app)
	if err != nil || !ok {
		c.Found += "; the site application's audience was not compared (Cloudflare's sign-in redirect for " + app + "/ could not be read)"
		return
	}
	aud, svc = strings.ToLower(strings.TrimSpace(aud)), strings.ToLower(strings.TrimSpace(svc))
	switch {
	case gotTeam != team:
		c.Status, c.Found = verify.Problem, "Cloudflare sends sign-ins for "+app+" to the team "+gotTeam+", but "+envAccessTeam+" is "+team+
			": with these settings "+refusesEvery("", report)
		c.Do = []string{"set " + envAccessTeam + "=" + gotTeam + " in dashboard.env, or remove all three Access verification settings, before restarting"}
	case gotAUD == svc:
		c.Status, c.Found = verify.Problem, "the site is gated by the application whose audience is in "+envAccessSvcAUD+" ("+gotAUD+"): "+
			envAccessAUD+" and "+envAccessSvcAUD+" are swapped, so "+refusesEvery("browser ", report)
		c.Do = []string{"swap the two values in dashboard.env, or remove all three Access verification settings, before restarting"}
	case gotAUD != aud:
		c.Status, c.Found = verify.Problem, "Cloudflare sends sign-ins for "+app+" to the application with audience "+gotAUD+", but "+envAccessAUD+" is "+aud+
			": with these settings "+refusesEvery("browser ", report)+" (reason=wrong_audience in its log)"
		c.Do = []string{"`scripts/setup preview` names the application that gates the site; set " + envAccessAUD + "=" + gotAUD +
			" if that is the Officer Dashboard application, or remove all three Access verification settings, before restarting"}
	default:
		c.Found += "; Cloudflare's sign-in for " + app + " names the same application (" + gotAUD + ")"
	}
}

// refusesEvery says what a mismatched setting does to every request of a kind ("" or
// "browser "): enforce refuses each one; report lets it through but logs it as refused.
func refusesEvery(kind string, report bool) string {
	if report {
		return "the dashboard logs every " + kind + "request as refused (mode=report) and would refuse them all once " + cloudflare.AccessModeEnv + "=enforce"
	}
	return "the dashboard refuses every " + kind + "request"
}

// accessMode reports CLOUDFLARE_ACCESS_MODE: what the dashboard does with an assertion
// that does not verify. Enforce (or unset) is ok. Report is a temporary state with a step
// still to take (pending: switch to enforce after a day with no refusals). Off is listed for
// information with the way back. A value the dashboard does not accept is a problem,
// because it then does not start. set says how many of the three settings are set and
// usable is whether they form a set the dashboard accepts (all three, a valid team domain,
// two different audiences).
func (v *verifyRun) accessMode(sec, raw string, mode cloudflare.AccessMode, err error, set int, usable bool) {
	env := cloudflare.AccessModeEnv
	c := verify.Check{Section: sec, Name: "Access verification mode", Expected: env + "=enforce (or unset) once report mode has logged no refusals for a day of normal use"}
	switch {
	case err != nil:
		c.Status, c.Found = verify.Problem, err.Error()+": the dashboard does not start"
		c.Do = []string{"set " + env + "=report in dashboard.env (or enforce, or off), then recreate the dashboard"}
	case mode == cloudflare.AccessOff:
		c.Status, c.Found = verify.Info, "off: the dashboard checks no assertion and learns no sign-in email, whatever the three settings say. "+
			"To turn verification on, set "+env+"=report first (docs/deploy/updating.md, \"Re-enable Access verification\")"
	case set == 0 && raw == "":
		return // Verification is off because the settings are absent; the line above says so.
	case set == 0:
		c.Status, c.Found = verify.Info, env+"="+string(mode)+", but none of the three settings is set, so verification is off whatever the mode"
	case !usable:
		// A partial or invalid set stops the dashboard in report and enforce alike; the
		// settings line above is that problem, and the mode changes nothing until it is fixed.
		return
	case mode == cloudflare.AccessReport:
		c.Status, c.Found = verify.Pending, "report mode: switch to enforce after 24h with zero refusals. Until then the dashboard checks every assertion and logs each refusal with mode=report, but refuses no request"
		c.Do = []string{"in server/deploy, list the last day's refusals with " + accessRefusalWatch + "; once a full day of normal use shows none, set " + env +
			"=enforce in dashboard.env and recreate the dashboard (docs/deploy/updating.md, \"Re-enable Access verification\")"}
	default:
		c.Status, c.Found = verify.OK, "enforce: a request without a valid assertion is refused (401), and each refusal is logged with mode=enforce"
		if raw == "" {
			c.Found += " (" + env + " is not set, which means enforce)"
		}
	}
	v.add(c)
}

// accessSettings checks the two sets of Access settings an apply writes into dashboard.env
// (access_host.go). Each set is whole or absent, configured signing keys load, and the sync's
// token file is the app user's, mode 0400, and is neither the analytics token nor missing
// while the settings name it, and the group is the one setup recorded. Whether the group
// and its place in the policy still exist in Cloudflare is the preview's to say: verify
// carries no Cloudflare token that can read them.
func (v *verifyRun) accessSettings(ctx context.Context) {
	sec := verify.SectionSync
	get := func(key string) string { return realValue(v.dir, "dashboard.env", key) }
	again := "run `scripts/setup apply`, which writes them together once Cloudflare reads back as planned"

	c := verify.Check{Section: sec, Name: "Access verification settings", Expected: envAccessTeam + ", " + envAccessAUD + " and " + envAccessSvcAUD + " all set in dashboard.env"}
	team, aud, svc := get(envAccessTeam), get(envAccessAUD), get(envAccessSvcAUD)
	rawMode := get(cloudflare.AccessModeEnv)
	mode, modeErr := cloudflare.ParseAccessMode(rawMode)
	off := modeErr == nil && mode == cloudflare.AccessOff
	switch n := count(team, aud, svc); {
	case n == 0:
		c.Status, c.Found = verify.OK, "off: none of the three is set, so the dashboard does not check Cloudflare's assertion and cannot learn the email a person signed in with; "+again
	case n < 3:
		c.Status, c.Found = verify.Problem, fmt.Sprintf("only %d of the three are set: the dashboard does not start with a partial set", n)
		c.Do = []string{again, "or remove the ones that are set, to leave verification off"}
	case !cloudflare.ValidAccessTeamDomain(team) || aud == svc:
		c.Status, c.Found = verify.Problem, "the team domain is not a <team>.cloudflareaccess.com hostname, or both audiences are the same application's"
		c.Do = []string{"`scripts/setup preview` and then `scripts/setup apply` show the values Cloudflare has; replace all three by hand (setup never replaces a value)"}
	default:
		if _, err := cloudflare.FetchAccessSigningKeys(ctx, team, v.deps.HTTPClient); err != nil {
			c.Status, c.Found = verify.Problem, err.Error()
			c.Do = []string{"check that the setup container can reach the team's HTTPS signing key endpoint, then run setup verify again before restarting with verification enabled"}
		} else {
			c.Status, c.Found = verify.OK, "all three set for "+team+" and usable signing keys loaded"
			v.siteAudience(ctx, &c, team, aud, svc, modeErr == nil && mode == cloudflare.AccessReport)
		}
	}
	if off {
		// The dashboard reads none of the three while the mode is off
		// (api.NewAccessVerifierMode), so nothing here stops it now. What would stop it, or
		// refuse every request, once the mode is switched to report or enforce is still said.
		switch c.Status {
		case verify.Problem:
			c.Status, c.Found = verify.Info, "ignored while "+cloudflare.AccessModeEnv+"=off, but switching to report or enforce would fail: "+c.Found
		case verify.OK:
			c.Found = "ignored while " + cloudflare.AccessModeEnv + "=off; " + c.Found
		}
	}
	v.add(c)
	n := count(team, aud, svc)
	v.accessMode(sec, rawMode, mode, modeErr, n, n == 3 && cloudflare.ValidAccessTeamDomain(team) && aud != svc)

	spec := hostfiles.AccessSyncToken
	file, group, account := get(spec.EnvKey), get(envSyncGroup), get(envSyncAccount)
	s := verify.Check{Section: sec, Name: "sign-in sync settings", Expected: spec.EnvKey + ", " + envSyncGroup + " and " + envSyncAccount + " all set in dashboard.env, or neither of the first two"}
	switch {
	case file == "" && group == "":
		// CLOUDFLARE_ACCOUNT_ID alone is the analytics setting; it never turns the sync on.
		s.Status, s.Found = verify.OK, "off: not set. New officers get a sign-in code only once someone adds them to the Officers group by hand. To turn it on: "+strings.ToLower(syncTokenHowTo[:1])+syncTokenHowTo[1:]
	case count(file, group, account) < 3:
		s.Status, s.Found = verify.Problem, "only some of the three are set: the dashboard does not start with a partial set"
		s.Do = []string{"run `scripts/setup apply --access-sync-token-file <file>`, which writes them together", "or remove " + spec.EnvKey + " and " + envSyncGroup + " to leave the sync off"}
	case !uuidShape.MatchString(group) || !accountIDShape.MatchString(account):
		s.Status, s.Found = verify.Problem, envSyncGroup+" is not a group ID (a UUID) or "+envSyncAccount+" is not a 32-character account ID: the dashboard does not start"
		s.Do = []string{"fix them by hand as docs/deploy/cloudflare.md step 11 describes; `scripts/setup preview` shows the group's ID"}
	default:
		s.Status, s.Found = verify.OK, "all three set"
		if recorded, _ := v.stateString(stateSignInGroup); recorded != "" && !strings.EqualFold(recorded, group) {
			s.Found += "; the group is not the one setup created (" + recorded + "), so it was set by hand: `scripts/setup preview` shows whether the Officer Dashboard policy includes it"
		}
	}
	v.add(s)
	if file == "" && group == "" {
		return
	}

	t := verify.Check{Section: sec, Name: spec.Path, Expected: fmt.Sprintf("the sync's own token: a file owned by %d:%d, mode %04o, holding a token that is not the analytics one", spec.Owner.UID, spec.Owner.GID, hostfiles.SecretMode)}
	rel, managed := hostfiles.HostPath("dashboard.env", file)
	switch {
	case file != "" && (!managed || rel != spec.Path):
		t.Status, t.Found = verify.Unchecked, spec.EnvKey+" points at "+file+", a file you manage"
		t.Do = []string{"check by hand that the app user (UID 10001) alone can read it and that it is not the analytics token"}
	default:
		raw, err := os.ReadFile(filepath.Join(v.dir, spec.Path))
		tok := strings.TrimSpace(string(raw))
		if tok != "" {
			v.hide = append(v.hide, tok)
		}
		switch {
		case err != nil || tok == "":
			t.Status, t.Found = verify.Problem, "missing or empty, though dashboard.env names it: the dashboard does not start"
			t.Do = []string{"run `scripts/setup apply --access-sync-token-file <file>` with the sync's token"}
		case sameAsAnalyticsToken(v.dir, tok):
			t.Status, t.Found = verify.Problem, "holds the same token as "+envAnalyticsFile+" (CLOUDFLARE_API_TOKEN): the dashboard refuses to start that way"
			t.Do = []string{"create a token for the sync alone, with only " + syncTokenPermission + ", and replace this file's content with it (docs/deploy/cloudflare.md step 11)"}
		default:
			// Its owner and mode are in the Host files section, with every other secret's.
			t.Status, t.Found = verify.OK, "present, and not the analytics token; its expiry shows on the Officers page"
		}
	}
	v.add(t)
}

func count(values ...string) int {
	n := 0
	for _, s := range values {
		if s != "" {
			n++
		}
	}
	return n
}

// stateString reads one string from setup-state.json ("" when the file or key is absent).
func (v *verifyRun) stateString(key string) (string, error) {
	state, err := v.readState()
	if err != nil {
		return "", err
	}
	s, _ := state[key].(string)
	return s, nil
}

// accessSync reports the optional access sync, from the dashboard's own saved state
// (`dashboard access-sync status`, run by scripts/setup in the dashboard container: the
// database only, no call to Cloudflare). Its token's expiry is known to the running
// dashboard only, and shows on the Officers page.
func (v *verifyRun) accessSync() {
	sec := verify.SectionSync
	configured := realValue(v.dir, "dashboard.env", "CLOUDFLARE_ACCESS_SYNC_GROUP_ID") != "" || realValue(v.dir, "dashboard.env", "CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE") != ""
	where := "someone with Approve sign-in changes acts on it on the Officers page, Cloudflare access card"
	var sum struct{ State, Detail string }
	switch {
	case v.stack != nil && v.stack.AccessSync != "" && json.Unmarshal([]byte(strings.TrimSpace(v.stack.AccessSync)), &sum) == nil && sum.State != "":
	case !configured:
		v.add(verify.Check{Section: sec, Name: "state", Status: verify.OK, Found: "off: not configured in dashboard.env (it is optional)"})
		return
	default:
		why := "not passed (run `scripts/setup verify` on the host, with the stack running)"
		if v.stack != nil && v.stack.AccessSyncError != "" {
			why = v.stack.AccessSyncError
		}
		v.add(verify.Check{Section: sec, Name: "state", Status: verify.Unchecked, Found: "configured in dashboard.env, but its state could not be read: " + why,
			Expected: "the dashboard's own status of the sync", Do: []string{"start the stack, then run `scripts/setup verify` again", "or look at " + strings.TrimPrefix(where, "someone with Approve sign-in changes acts on it on ")}})
		return
	}
	c := verify.Check{Section: sec, Name: "state", Found: sum.Detail, Expected: "off, or running with nothing held, paused or failing"}
	switch sum.State {
	case "off":
		c.Status, c.Found = verify.OK, "off: "+sum.Detail
	case "running":
		c.Status, c.Found = verify.OK, sum.Detail+" Its token's expiry shows on the Officers page."
	case "misconfigured":
		c.Status, c.Do = verify.Problem, []string{"run `scripts/setup apply --access-sync-token-file <file>`, which writes the CLOUDFLARE_ACCESS_SYNC_* settings together (docs/deploy/cloudflare.md step 11); the dashboard does not start with a partial set"}
	default:
		c.Status, c.Do = verify.Problem, []string{where + " (docs/deploy/cloudflare.md step 11)"}
	}
	v.add(c)
}
