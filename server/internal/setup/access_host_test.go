package setup

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"officerdashboard/internal/accesssync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/setup/cffake"
	"officerdashboard/internal/setup/cfprovision"
	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/plan"
)

// syncToken is the narrow token an admin makes for the dashboard's sync. Built at run
// time, like applyToken, so the source holds nothing that looks like a credential.
var syncToken = "cf-sync-" + strings.Repeat("Zy9", 10)

var (
	syncKeys   = []string{"CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE", "CLOUDFLARE_ACCESS_SYNC_GROUP_ID", "CLOUDFLARE_ACCOUNT_ID"}
	verifyKeys = []string{"CLOUDFLARE_ACCESS_TEAM_DOMAIN", "CLOUDFLARE_ACCESS_AUD", "CLOUDFLARE_ACCESS_SERVICE_AUD"}
)

const fakeAccount = "/accounts/" + cffake.AccountID

var fakeSigningKeys = sync.OnceValues(func() (string, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", err
	}
	return `{"keys":[{"kid":"fake-key","kty":"RSA","alg":"RS256","use":"sig","n":"` +
		base64.RawURLEncoding.EncodeToString(key.N.Bytes()) + `","e":"AQAB"}]}`, nil
})

type signingKeyTransport func(*http.Request) (*http.Response, error)

func (f signingKeyTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func withFakeSigningKeys(t *testing.T, client *http.Client, status int) *http.Client {
	t.Helper()
	doc, err := fakeSigningKeys()
	if err != nil {
		t.Fatal(err)
	}
	if status == 0 {
		status = http.StatusOK
	}
	var fake http.Client
	if client != nil {
		fake = *client
	}
	fake.Transport = signingKeyTransport(func(r *http.Request) (*http.Response, error) {
		if client != nil && r.URL.Host != "club.cloudflareaccess.com" {
			return client.Transport.RoundTrip(r)
		}
		if r.Method != http.MethodGet || r.URL.String() != "https://club.cloudflareaccess.com/cdn-cgi/access/certs" || len(r.Header) != 0 {
			t.Error("unexpected Access signing key request")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(doc))}, nil
	})
	return &fake
}

func TestApplyLeavesVerificationOffWhenSigningKeysAreUnavailable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.env")
	const before = "APP_URL=https://dash.club.example\n"
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	deps := Deps{Stdout: &out, Stderr: &stderr, HTTPClient: withFakeSigningKeys(t, nil, http.StatusServiceUnavailable)}
	final := []plan.Action{
		{ID: "access.app." + plan.AppSite, Kind: plan.OK, ExistingID: "site"},
		{ID: "access.app." + plan.AppServices, Kind: plan.OK, ExistingID: "services"},
	}
	ids := cfprovision.AccessIDs{TeamDomain: "club.cloudflareaccess.com", SiteAUD: "aud-site", ServicesAUD: "aud-services"}
	code := accessHostValues(t.Context(), deps, dir, &memOwner{}, final, ids, "", "")
	if code != 0 || !strings.Contains(out.String(), "Access verification settings left untouched: Access signing key endpoint returned HTTP 503") {
		t.Fatalf("apply did not warn about the key fetch failure (exit %d)", code)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != before {
		t.Fatal("apply enabled verification with unreachable signing keys")
	}
}

// An apply that turns verification on writes CLOUDFLARE_ACCESS_MODE=report with the three
// settings, so the first restart refuses nobody, and the write-back of settings someone
// commented out to stop an outage cannot quietly start enforcing again. A mode that is set
// is never changed, and an install whose three settings are all set already (it may be
// enforcing) gets no mode added.
func TestApplyStartsVerificationInReportModeAndKeepsASetMode(t *testing.T) {
	const (
		team = "CLOUDFLARE_ACCESS_TEAM_DOMAIN=club.cloudflareaccess.com\n"
		set  = team + "CLOUDFLARE_ACCESS_AUD=aud-site\nCLOUDFLARE_ACCESS_SERVICE_AUD=aud-services\n"
		// What production holds after the rollback in docs/deploy/updating.md.
		commented = "#CLOUDFLARE_ACCESS_TEAM_DOMAIN=club.cloudflareaccess.com\n#CLOUDFLARE_ACCESS_AUD=aud-site\n#CLOUDFLARE_ACCESS_SERVICE_AUD=aud-services\n"
	)
	for name, tc := range map[string]struct {
		before, mode, says string
		written            bool
	}{
		"fresh":                         {"APP_URL=https://dash.club.example\n", "report", "CLOUDFLARE_ACCESS_MODE=report: the dashboard checks every assertion and logs each refusal, but refuses nothing yet. After restarting, watch the refusals for a day of normal use (in server/deploy: `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --since 24h dashboard | grep 'Cloudflare Access assertion refused'`)", true},
		"commented out after rollback":  {commented, "report", "refuses nothing yet", true},
		"one of the three missing":      {team + "CLOUDFLARE_ACCESS_AUD=aud-site\n", "report", "refuses nothing yet", true},
		"a commented-out mode":          {commented + "#CLOUDFLARE_ACCESS_MODE=off\n", "report", "refuses nothing yet", true},
		"off":                           {commented + "CLOUDFLARE_ACCESS_MODE=off\n", "off", "CLOUDFLARE_ACCESS_MODE=off is kept as it is", true},
		"report":                        {commented + "CLOUDFLARE_ACCESS_MODE=report\n", "report", "CLOUDFLARE_ACCESS_MODE=report is kept as it is", true},
		"enforce chosen by hand":        {commented + "CLOUDFLARE_ACCESS_MODE=enforce\n", "enforce", "CLOUDFLARE_ACCESS_MODE=enforce is kept as it is", true},
		"a value the dashboard refuses": {"CLOUDFLARE_ACCESS_MODE=Bogus\n", "Bogus", "problem      dashboard.env CLOUDFLARE_ACCESS_MODE  is \"Bogus\", which the dashboard does not accept: it will refuse to start", true},
		"all three set, no mode":        {set, "", "CLOUDFLARE_ACCESS_MODE is not set, so the dashboard enforces", false},
		"all three set, off":            {set + "CLOUDFLARE_ACCESS_MODE=off\n", "off", "CLOUDFLARE_ACCESS_MODE=off is kept as it is", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "dashboard.env")
			if err := os.WriteFile(path, []byte(tc.before), 0o600); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			deps := Deps{Stdout: &out, Stderr: &stderr, HTTPClient: withFakeSigningKeys(t, nil, 0)}
			final := []plan.Action{
				{ID: "access.app." + plan.AppSite, Kind: plan.OK, ExistingID: "site"},
				{ID: "access.app." + plan.AppServices, Kind: plan.OK, ExistingID: "services"},
			}
			ids := cfprovision.AccessIDs{TeamDomain: "club.cloudflareaccess.com", SiteAUD: "aud-site", ServicesAUD: "aud-services"}
			if code := accessHostValues(t.Context(), deps, dir, &memOwner{}, final, ids, "", ""); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			env := hostfiles.ParseEnv(raw)
			for key, want := range map[string]string{envAccessTeam: "club.cloudflareaccess.com", envAccessAUD: "aud-site", envAccessSvcAUD: "aud-services"} {
				if got, _ := env.Get(key); got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
			if got, _ := env.Get(cloudflare.AccessModeEnv); got != tc.mode {
				t.Errorf("%s = %q, want %q\n%s", cloudflare.AccessModeEnv, got, tc.mode, raw)
			}
			if !strings.Contains(out.String(), tc.says) {
				t.Errorf("the output does not say %q:\n%s", tc.says, out.String())
			}
			if wrote := string(raw) != tc.before; wrote != tc.written {
				t.Errorf("wrote %v, want %v:\n%s", wrote, tc.written, raw)
			}
			// A second run changes nothing: the mode it wrote is now one that is set.
			again := string(raw)
			out.Reset()
			if code := accessHostValues(t.Context(), deps, dir, &memOwner{}, final, ids, "", ""); code != 0 {
				t.Fatalf("second run exit %d", code)
			}
			if raw, _ := os.ReadFile(path); string(raw) != again {
				t.Errorf("a second apply changed dashboard.env:\n%s", raw)
			}
		})
	}
}

func TestVerifyChecksSigningKeys(t *testing.T) {
	dir := t.TempDir()
	config := envAccessTeam + "=club.cloudflareaccess.com\n" + envAccessAUD + "=aud-site\n" + envAccessSvcAUD + "=aud-services\n"
	if err := os.WriteFile(filepath.Join(dir, "dashboard.env"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		status int
		code   int
		found  string
	}{
		{http.StatusOK, 0, "usable signing keys loaded"},
		{http.StatusServiceUnavailable, 1, "Access signing key endpoint returned HTTP 503"},
	} {
		v := verifyRun{dir: dir, deps: Deps{HTTPClient: withFakeSigningKeys(t, nil, tc.status)}}
		v.accessSettings(t.Context())
		if v.report.Code() != tc.code || !strings.Contains(v.report.Checks[0].Found, tc.found) {
			t.Fatalf("unexpected verify report for HTTP %d: %+v", tc.status, v.report.Checks)
		}
	}
}

// syncTokenFile writes value to a value file outside the deploy directory, as the admin does.
func syncTokenFile(t *testing.T, value string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cloudflare-access-sync-token")
	if err := os.WriteFile(path, []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// runQuiet is run, plus the rule that the sync's token never reaches the output.
func (r *applyRig) runQuiet(args ...string) applyResult {
	r.t.Helper()
	res := r.run(args...)
	if strings.Contains(res.stdout+res.stderr, syncToken) {
		r.t.Fatalf("the sync token was printed:\n%s\n%s", res.stdout, res.stderr)
	}
	return res
}

func (r *applyRig) envValues(keys []string) map[string]string {
	r.t.Helper()
	out := map[string]string{}
	f := env(r.t, filepath.Join(r.dir, "dashboard.env"))
	for _, k := range keys {
		if v, ok := f.Get(k); ok && v != "" {
			out[k] = v
		}
	}
	return out
}

func (r *applyRig) writesSince(n int) []string {
	var out []string
	for _, w := range r.acct.Writes()[n:] {
		out = append(out, w.Method+" "+w.Path)
	}
	return out
}

// An install finished before this version gains exactly the new pieces: the sign-in
// group, its place in the allow policy, the token file and the two sets of settings. A
// second apply changes nothing, in Cloudflare or on the host.
func TestExistingInstallGetsTheSignInSyncAndNothingElse(t *testing.T) {
	r := newApplyRig(t, cffake.BeforeSignIn())
	file := syncTokenFile(t, syncToken)
	res := r.runQuiet("--yes", "--access-sync-token-file", file)
	if res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	if got, want := r.writesSince(0), []string{"POST " + fakeAccount + "/access/groups", "PUT " + fakeAccount + "/access/policies/pol-site"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("writes = %v, want %v", got, want)
	}
	for _, want := range []string{"create Access group Officer Dashboard sign-in emails for the dashboard's sync",
		"add Access group Officer Dashboard sign-in emails in Officer Dashboard, to its allow policy, keeping every rule it has",
		"create       secrets/app/cloudflare-access-sync-token  mode 0400, owner 10001:10001",
		"The first pass is a preview: someone with Approve sign-in changes approves it", "Access signing keys loaded and both audiences read back from Cloudflare"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("the output does not say %q:\n%s", want, res.stdout)
		}
	}
	// The token is where the dashboard reads it, for the app user alone.
	spec := hostfiles.AccessSyncToken
	if got := r.file(spec.Path); got != syncToken {
		t.Errorf("the token file does not hold the token given (%d bytes)", len(got))
	}
	info, err := os.Lstat(filepath.Join(r.dir, spec.Path))
	if err != nil || info.Mode().Perm() != 0o400 {
		t.Errorf("token file mode: %v %v", info, err)
	}
	if ids, err := r.owner.Owner(filepath.Join(r.dir, spec.Path)); err != nil || ids != hostfiles.AppIDs {
		t.Errorf("token file owner %v (%v), want %v", ids, err, hostfiles.AppIDs)
	}
	// Both sets, whole.
	sync := r.envValues(syncKeys)
	if len(sync) != 3 || sync["CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE"] != "/run/secrets/app/cloudflare-access-sync-token" || sync["CLOUDFLARE_ACCOUNT_ID"] != cffake.AccountID {
		t.Fatalf("sync settings = %v", sync)
	}
	groups, _ := r.acct.Route(fakeAccount + "/access/groups")
	created := groups.Result.([]any)[len(groups.Result.([]any))-1].(map[string]any)
	if created["name"] != plan.SignInGroupName || created["id"] != sync["CLOUDFLARE_ACCESS_SYNC_GROUP_ID"] {
		t.Errorf("CLOUDFLARE_ACCESS_SYNC_GROUP_ID = %q, the group created is %v", sync["CLOUDFLARE_ACCESS_SYNC_GROUP_ID"], created["id"])
	}
	if got, want := r.envValues(verifyKeys), map[string]string{"CLOUDFLARE_ACCESS_TEAM_DOMAIN": "club.cloudflareaccess.com", "CLOUDFLARE_ACCESS_AUD": "aud-app-site", "CLOUDFLARE_ACCESS_SERVICE_AUD": "aud-app-services"}; !reflect.DeepEqual(got, want) {
		t.Errorf("verification settings = %v, want %v", got, want)
	}

	// Idempotent: no write to Cloudflare, no byte changed on the host.
	envBefore, n := r.file("dashboard.env"), r.writes()
	for _, args := range [][]string{{"--yes", "--access-sync-token-file", file}, {"--yes"}} {
		res = r.runQuiet(args...)
		if res.code != 0 || r.writes() != n || r.file("dashboard.env") != envBefore || r.file(spec.Path) != syncToken {
			t.Fatalf("second apply %v: exit %d, writes %v\n%s\n%s", args, res.code, r.writesSince(n), res.stdout, res.stderr)
		}
		if strings.Contains(res.stdout, "New: restart") {
			t.Errorf("second apply %v asks for a restart though it wrote nothing:\n%s", args, res.stdout)
		}
		for _, k := range append(append([]string{}, syncKeys...), verifyKeys...) {
			if !strings.Contains(res.stdout, "exists       dashboard.env "+k) {
				t.Errorf("second apply %v does not list %s as there:\n%s", args, k, res.stdout)
			}
		}
		if strings.Contains(res.stdout, "Access sync token") && strings.Contains(res.stdout, "For information") && strings.Contains(res.stdout[strings.LastIndex(res.stdout, "Sign-in email sync"):], "a preview cannot see") {
			t.Errorf("the closing lists still say the token cannot be seen:\n%s", res.stdout)
		}
	}
}

// What setup writes is what the dashboard's own reader accepts, so it never leaves a
// dashboard that refuses to start.
func TestAccessSettingsAreOnesTheDashboardAccepts(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if res := r.runQuiet(append([]string{"--yes", "--access-sync-token-file", syncTokenFile(t, syncToken)}, groupArgs...)...); res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	values := r.envValues(append(append([]string{}, syncKeys...), verifyKeys...))
	if len(values) != 6 {
		t.Fatalf("a new install gets both sets: %v", values)
	}
	// The dashboard resolves the *_FILE secret into the variable first (secret_files.go).
	getenv := func(k string) string {
		if k == accesssync.EnvToken {
			return r.file(hostfiles.AccessSyncToken.Path)
		}
		return values[k]
	}
	cfg, on, err := accesssync.ConfigFromEnv(getenv, values[accesssync.EnvTokenFile] != "")
	if err != nil || !on || cfg.GroupID != values[accesssync.EnvGroupID] || cfg.AccountID != cffake.AccountID {
		t.Fatalf("the dashboard's reader: on=%v err=%v cfg=%v", on, err, cfg)
	}
	if !cloudflare.ValidAccessTeamDomain(values["CLOUDFLARE_ACCESS_TEAM_DOMAIN"]) || values["CLOUDFLARE_ACCESS_AUD"] == values["CLOUDFLARE_ACCESS_SERVICE_AUD"] {
		t.Errorf("verification settings = %v", values)
	}
	// A first enablement starts in report mode, which the dashboard accepts.
	if mode, err := cloudflare.ParseAccessMode(r.envValues([]string{cloudflare.AccessModeEnv})[cloudflare.AccessModeEnv]); err != nil || mode != cloudflare.AccessReport {
		t.Errorf("a new install's Access mode = %q (%v), want report", mode, err)
	}
	// A new install never edits a policy: the group is in it from the start.
	for _, w := range r.acct.Writes() {
		if w.Method == "PUT" && strings.Contains(w.Path, "/access/policies") {
			t.Errorf("a new install sent %s %s", w.Method, w.Path)
		}
	}
}

// Without its token the sync stays off, whole: no setting of it is written, so the
// dashboard still starts. The verification settings do not wait for it.
func TestNoSyncSettingWithoutItsToken(t *testing.T) {
	r := newApplyRig(t, cffake.BeforeSignIn())
	res := r.runQuiet("--yes")
	if res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	if got := r.envValues(syncKeys); len(got) != 0 {
		t.Fatalf("sync settings written without a token: %v", got)
	}
	if got := r.envValues(verifyKeys); len(got) != 3 {
		t.Errorf("verification settings = %v", got)
	}
	if exists(filepath.Join(r.dir, hostfiles.AccessSyncToken.Path)) {
		t.Error("a token file appeared")
	}
	for _, want := range []string{"missing      secrets/app/cloudflare-access-sync-token", "Account → Access: Groups → Edit", "--access-sync-token-file", "it stays off"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("the output does not say %q:\n%s", want, res.stdout)
		}
	}
	// The group and its place in the policy are done all the same, so the next run only
	// installs the token and writes the three settings.
	n := r.writes()
	res = r.runQuiet("--yes", "--access-sync-token-file", syncTokenFile(t, syncToken))
	if res.code != 0 || r.writes() != n || len(r.envValues(syncKeys)) != 3 {
		t.Fatalf("exit %d, writes %v, settings %v\n%s", res.code, r.writesSince(n), r.envValues(syncKeys), res.stdout)
	}
}

// The sync's token is never the setup token, and never the analytics token: both are
// refused before Cloudflare is read, and nothing is written.
func TestSyncTokenMustBeItsOwn(t *testing.T) {
	t.Run("the setup token", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		res := r.run("--yes", "--access-sync-token-file", syncTokenFile(t, applyToken))
		if res.code != 1 || len(r.acct.Requests()) != 0 || !strings.Contains(res.stderr, "holds the setup token itself") {
			t.Fatalf("exit %d, %d requests\n%s", res.code, len(r.acct.Requests()), res.stderr)
		}
		if exists(filepath.Join(r.dir, hostfiles.AccessSyncToken.Path)) || len(r.envValues(syncKeys)) != 0 {
			t.Error("something was written")
		}
	})
	t.Run("the analytics token", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		if err := os.WriteFile(filepath.Join(r.dir, "secrets/app/cloudflare-api-token"), []byte(syncToken+"\n"), 0o400); err != nil {
			t.Fatal(err)
		}
		raw := r.file("dashboard.env") + "\nCLOUDFLARE_API_TOKEN_FILE=/run/secrets/app/cloudflare-api-token\n"
		if err := os.WriteFile(filepath.Join(r.dir, "dashboard.env"), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		res := r.runQuiet("--yes", "--access-sync-token-file", syncTokenFile(t, syncToken))
		if res.code != 1 || len(r.acct.Requests()) != 0 || !strings.Contains(res.stderr, "the same token as CLOUDFLARE_API_TOKEN in dashboard.env") {
			t.Fatalf("exit %d, %d requests\n%s", res.code, len(r.acct.Requests()), res.stderr)
		}
		if exists(filepath.Join(r.dir, hostfiles.AccessSyncToken.Path)) || len(r.envValues(syncKeys)) != 0 {
			t.Error("something was written")
		}
	})
	t.Run("the analytics token set directly", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		raw := r.file("dashboard.env") + "\nCLOUDFLARE_API_TOKEN=" + syncToken + "\n"
		if err := os.WriteFile(filepath.Join(r.dir, "dashboard.env"), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		res := r.runQuiet("--yes", "--access-sync-token-file", syncTokenFile(t, syncToken))
		if res.code != 1 || len(r.acct.Requests()) != 0 || !strings.Contains(res.stderr, "the same token as CLOUDFLARE_API_TOKEN in dashboard.env") {
			t.Fatalf("exit %d, %d requests\n%s", res.code, len(r.acct.Requests()), res.stderr)
		}
		if exists(filepath.Join(r.dir, hostfiles.AccessSyncToken.Path)) || len(r.envValues(syncKeys)) != 0 {
			t.Error("something was written")
		}
	})
	t.Run("not a token", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		res := r.run("--yes", "--access-sync-token-file", syncTokenFile(t, "two words"))
		if res.code != 1 || len(r.acct.Requests()) != 0 || !strings.Contains(res.stderr, "--access-sync-token-file: that does not look like a Cloudflare API token") {
			t.Fatalf("exit %d\n%s", res.code, res.stderr)
		}
	})
	t.Run("a file that is not there", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		res := r.run("--yes", "--access-sync-token-file", filepath.Join(t.TempDir(), "none"))
		if res.code != 1 || len(r.acct.Requests()) != 0 || !strings.Contains(res.stderr, "cannot read --access-sync-token-file") {
			t.Fatalf("exit %d\n%s", res.code, res.stderr)
		}
	})
	t.Run("a dry run takes none", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		res := r.run("--dry-run", "--access-sync-token-file", syncTokenFile(t, syncToken))
		if res.code != 2 || len(r.acct.Requests()) != 0 {
			t.Fatalf("exit %d\n%s", res.code, res.stderr)
		}
	})
}

// A set is written whole or not at all: one setting that already holds another value
// keeps every setting of its set unwritten, and is itself kept.
func TestAccessSettingsAreNeverLeftPartial(t *testing.T) {
	appendEnv := func(r *applyRig, lines string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(r.dir, "dashboard.env"), []byte(r.file("dashboard.env")+"\n"+lines+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("a verification value set by hand", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		appendEnv(r, "CLOUDFLARE_ACCESS_AUD=an-older-application")
		res := r.runQuiet("--yes", "--access-sync-token-file", syncTokenFile(t, syncToken))
		if res.code != 0 {
			t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
		}
		if got := r.envValues(verifyKeys); !reflect.DeepEqual(got, map[string]string{"CLOUDFLARE_ACCESS_AUD": "an-older-application"}) {
			t.Fatalf("verification settings = %v", got)
		}
		if !strings.Contains(res.stdout, `conflict     dashboard.env CLOUDFLARE_ACCESS_AUD`) || !strings.Contains(res.stdout, "Nothing of it was written") ||
			!strings.Contains(res.stdout, "not written  dashboard.env CLOUDFLARE_ACCESS_TEAM_DOMAIN") {
			t.Errorf("output:\n%s", res.stdout)
		}
		// The other set does not depend on this one.
		if len(r.envValues(syncKeys)) != 3 {
			t.Errorf("sync settings = %v", r.envValues(syncKeys))
		}
	})
	t.Run("a sync set up by hand on another group", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		byHand := "CLOUDFLARE_ACCESS_SYNC_GROUP_ID=" + syncGroup
		appendEnv(r, byHand)
		res := r.runQuiet("--yes", "--access-sync-token-file", syncTokenFile(t, syncToken))
		if res.code != 0 {
			t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
		}
		if got := r.envValues(syncKeys); !reflect.DeepEqual(got, map[string]string{"CLOUDFLARE_ACCESS_SYNC_GROUP_ID": syncGroup}) {
			t.Fatalf("sync settings = %v", got)
		}
		if !strings.Contains(res.stdout, "conflict     dashboard.env CLOUDFLARE_ACCESS_SYNC_GROUP_ID") || !strings.Contains(res.stdout, "Setup leaves it") {
			t.Errorf("output:\n%s", res.stdout)
		}
	})
	t.Run("an account ID already there for analytics is kept", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		appendEnv(r, "CLOUDFLARE_ACCOUNT_ID="+cffake.AccountID)
		res := r.runQuiet("--yes", "--access-sync-token-file", syncTokenFile(t, syncToken))
		if res.code != 0 || len(r.envValues(syncKeys)) != 3 || !strings.Contains(res.stdout, "exists       dashboard.env CLOUDFLARE_ACCOUNT_ID") {
			t.Fatalf("exit %d, %v\n%s", res.code, r.envValues(syncKeys), res.stdout)
		}
	})
	t.Run("another account's ID", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		appendEnv(r, "CLOUDFLARE_ACCOUNT_ID="+strings.Repeat("b", 32))
		res := r.runQuiet("--yes", "--access-sync-token-file", syncTokenFile(t, syncToken))
		if got := r.envValues(syncKeys); res.code != 0 || len(got) != 1 {
			t.Fatalf("exit %d, %v\n%s", res.code, got, res.stdout)
		}
	})
	t.Run("another token already in the file", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		path := filepath.Join(r.dir, hostfiles.AccessSyncToken.Path)
		older := "cf-older-" + strings.Repeat("Qw7", 10)
		if err := os.WriteFile(path, []byte(older), 0o400); err != nil {
			t.Fatal(err)
		}
		if err := r.owner.Chown(path, hostfiles.AppIDs); err != nil {
			t.Fatal(err)
		}
		res := r.runQuiet("--yes", "--access-sync-token-file", syncTokenFile(t, syncToken))
		if res.code != 0 || r.file(hostfiles.AccessSyncToken.Path) != older || strings.Contains(res.stdout+res.stderr, older) {
			t.Fatalf("exit %d; the existing token must be kept and never printed\n%s", res.code, res.stdout)
		}
		if !strings.Contains(res.stdout, "already holds another token; setup never replaces a secret") {
			t.Errorf("output:\n%s", res.stdout)
		}
	})
	t.Run("a token file the app user cannot read", func(t *testing.T) {
		r := newApplyRig(t, cffake.BeforeSignIn())
		path := filepath.Join(r.dir, hostfiles.AccessSyncToken.Path)
		if err := os.WriteFile(path, []byte(syncToken), 0o400); err != nil { // owned by root, not 10001
			t.Fatal(err)
		}
		res := r.runQuiet("--yes")
		if res.code != 0 || len(r.envValues(syncKeys)) != 0 || !strings.Contains(res.stdout, "chown 10001:10001 secrets/app/cloudflare-access-sync-token") {
			t.Fatalf("exit %d, %v\n%s", res.code, r.envValues(syncKeys), res.stdout)
		}
	})
}

// While the allow policy does not include the group, the sync would add people who then
// get no code: its settings wait, though the token is kept.
func TestSyncWaitsForThePolicy(t *testing.T) {
	routes := cffake.BeforeSignIn()
	for _, p := range routes[fakeAccount+"/access/policies"].Result.([]any) {
		if m := p.(map[string]any); m["id"] == "pol-site" {
			m["app_count"] = 3
		}
	}
	r := newApplyRig(t, routes)
	res := r.runQuiet("--yes", "--access-sync-token-file", syncTokenFile(t, syncToken))
	if res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	if got := r.writesSince(0); !reflect.DeepEqual(got, []string{"POST " + fakeAccount + "/access/groups"}) {
		t.Fatalf("writes = %v", got)
	}
	if len(r.envValues(syncKeys)) != 0 || r.file(hostfiles.AccessSyncToken.Path) != syncToken {
		t.Errorf("settings %v; the token is kept for the next run", r.envValues(syncKeys))
	}
	for _, want := range []string{"3 applications use it", "does not include the sign-in group yet", "the sync stays off"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("the output does not say %q:\n%s", want, res.stdout)
		}
	}
}

// `setup host` checks the token file's owner and mode when it is there, and never writes
// its env key on its own: that would be a partial set, which stops the dashboard.
func TestHostNeverWritesTheSyncKeyAlone(t *testing.T) {
	r := newApplyRig(t, cffake.BeforeSignIn())
	path := filepath.Join(r.dir, hostfiles.AccessSyncToken.Path)
	if err := os.WriteFile(path, []byte(syncToken), 0o400); err != nil {
		t.Fatal(err)
	}
	owner := r.owner.(*memOwner)
	h := hostCmd(t, owner, "", "--yes", "--deploy-dir", r.dir)
	if h.code != 0 || strings.Contains(h.stdout+h.stderr, syncToken) {
		t.Fatalf("exit %d\n%s\n%s", h.code, h.stdout, h.stderr)
	}
	if len(r.envValues(syncKeys)) != 0 {
		t.Fatalf("host wrote %v", r.envValues(syncKeys))
	}
	if !regexp.MustCompile(`conflict +secrets/app/cloudflare-access-sync-token`).MatchString(h.stdout) || !strings.Contains(h.stdout, "the containers need 0400, 10001:10001") {
		t.Errorf("host does not report the file's owner:\n%s", h.stdout)
	}
	if err := owner.Chown(path, hostfiles.AppIDs); err != nil {
		t.Fatal(err)
	}
	if h = hostCmd(t, owner, "", "--dry-run", "--deploy-dir", r.dir); !regexp.MustCompile(`exists +secrets/app/cloudflare-access-sync-token +secret kept`).MatchString(h.stdout) {
		t.Errorf("host does not list the file:\n%s", h.stdout)
	}
}
