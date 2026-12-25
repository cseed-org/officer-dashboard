package setup

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"officerdashboard/internal/setup/cfapi"
	"officerdashboard/internal/setup/cffake"
	"officerdashboard/internal/setup/cfprovision"
	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/plan"
	"officerdashboard/internal/setup/sinkbundle"
)

// applyToken is the setup token the tests hand the command. It is built at run time so
// the source holds nothing that looks like a credential.
var applyToken = "cf-apply-" + strings.Repeat("Ab3", 8)

// applyRig is one fake Cloudflare account and one deploy directory on which the host
// phase (`setup host --yes`) already ran, as the documented order requires.
type applyRig struct {
	t         *testing.T
	acct      *cffake.Account
	dir       string
	owner     hostfiles.Owner
	tokenFile string
	tty       bool
	stdin     io.Reader
	ctx       context.Context
	engines   int
	bundle    *sinkbundle.Bundle // the image's backup Worker, built from the repo's sources
}

type applyResult struct {
	code           int
	stdout, stderr string
}

func newApplyRig(t *testing.T, routes map[string]cffake.Response) *applyRig {
	t.Helper()
	return newApplyRigOwned(t, routes, &memOwner{})
}

func newApplyRigOwned(t *testing.T, routes map[string]cffake.Response, owner hostfiles.Owner) *applyRig {
	t.Helper()
	acct := cffake.NewAccount(routes)
	t.Cleanup(acct.Close)
	r := &applyRig{t: t, acct: acct, dir: deployDir(t), owner: owner, ctx: context.Background(), bundle: testBundle(t)}
	var hout, herr bytes.Buffer
	if code := Run(context.Background(), []string{"host", "--yes", "--deploy-dir", r.dir, "--app-url", "https://" + cffake.Host}, Deps{
		Getenv: func(string) string { return "" }, Stdout: &hout, Stderr: &herr, ReadFile: os.ReadFile,
		IsTerminal: func(int) bool { return false }, Stdin: strings.NewReader(""), Owner: owner,
	}); code != 0 {
		t.Fatalf("host phase: exit %d\n%s\n%s", code, hout.String(), herr.String())
	}
	r.tokenFile = filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(r.tokenFile, []byte(applyToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, w := range acct.Writes() {
			if w.Method != http.MethodPost && w.Method != http.MethodPut {
				t.Errorf("sent %s %s", w.Method, w.Path)
			}
		}
	})
	return r
}

// groupArgs are the members the two Access groups are created with.
var groupArgs = []string{"--officers-email", "president@example.org", "--launchpad-email", "mentor@example.org"}

func (r *applyRig) run(args ...string) applyResult {
	r.t.Helper()
	env := map[string]string{"APP_URL": "https://" + cffake.Host, TokenFileEnv: r.tokenFile}
	var out, errb bytes.Buffer
	stdin := r.stdin
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	code := Run(r.ctx, append([]string{"--deploy-dir", r.dir}, args...), Deps{
		Getenv:       func(k string) string { return env[k] },
		Stdout:       &out,
		Stderr:       &errb,
		ReadFile:     os.ReadFile,
		IsTerminal:   func(int) bool { return r.tty },
		ReadPassword: func(int) ([]byte, error) { return nil, errors.New("no terminal") },
		NewReader: func(tok string) cfapi.Reader {
			return cfapi.New(tok, cfapi.WithBaseURL(r.acct.URL), cfapi.WithRetry())
		},
		NewEngine: func(tok string, d plan.Desired, sink cfprovision.SecretSink, w io.Writer, opt cfprovision.Options) *cfprovision.Engine {
			r.engines++
			return cfprovision.NewEngine(tok, d, sink, w, opt, cfprovision.WithAPIBase(r.acct.URL), cfprovision.WithReadRetry())
		},
		Stdin:      stdin,
		Owner:      r.owner,
		Bundle:     r.bundle,
		HTTPClient: withFakeSigningKeys(r.t, nil, 0),
	})
	res := applyResult{code, out.String(), errb.String()}
	all := res.stdout + res.stderr
	if strings.Contains(all, applyToken) {
		r.t.Fatal("the setup token was printed")
	}
	for _, s := range r.acct.Secrets() {
		if strings.Contains(all, s) {
			r.t.Fatalf("a secret Cloudflare handed out was printed:\n%s", all)
		}
	}
	return res
}

func (r *applyRig) writes() int { return len(r.acct.Writes()) }

// creates counts the POSTs to a path ending in suffix, across every run so far.
func (r *applyRig) creates(suffix string) int {
	n := 0
	for _, w := range r.acct.Writes() {
		if w.Method == http.MethodPost && strings.HasSuffix(w.Path, suffix) {
			n++
		}
	}
	return n
}

// createsNamed counts the POSTs to a path ending in suffix whose body names name: since
// the backup Worker apply there are two service tokens, so a count of one token's
// creates must say which.
func (r *applyRig) createsNamed(suffix, name string) int {
	n := 0
	for _, w := range r.acct.Writes() {
		var body struct {
			Name string `json:"name"`
		}
		if w.Method == http.MethodPost && strings.HasSuffix(w.Path, suffix) && json.Unmarshal([]byte(w.Body), &body) == nil && body.Name == name {
			n++
		}
	}
	return n
}

func (r *applyRig) file(rel string) string {
	r.t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.dir, rel))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(raw)
}

func (r *applyRig) isSecretFromCloudflare(value string) bool {
	for _, s := range r.acct.Secrets() {
		if strings.Contains(value, s) {
			return true
		}
	}
	return false
}

// requireSecretFile checks the file holds a value Cloudflare handed out, with the
// container's owner and mode 0400.
func (r *applyRig) requireSecretFile(rel string, ids hostfiles.IDs) {
	r.t.Helper()
	path := filepath.Join(r.dir, rel)
	info, err := os.Lstat(path)
	if err != nil {
		r.t.Fatalf("%s: %v", rel, err)
	}
	if info.Mode().Perm() != 0o400 && filepath.Separator == '/' {
		r.t.Errorf("%s has mode %04o, want 0400", rel, info.Mode().Perm())
	}
	got, err := r.owner.Owner(path)
	if err != nil || got != ids {
		r.t.Errorf("%s is owned by %v (%v), want %v", rel, got, err, ids)
	}
}

func TestApplyFreshAccountWithYesThenDryRunHasNothingToCreate(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	for _, want := range []string{
		"Created in Cloudflare:",
		"create tunnel officer-dashboard and keep its token",
		"Secrets kept on the host (paths only):",
		"secrets/tunnel-token",
		"secrets/admin/services-access-client-id",
		"secrets/admin/services-access-client-secret",
		"Needs your attention (",
		"Global session duration",
		"Agents and services: bypass cache",
		"Bot Fight Mode",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "it has no host file") {
		t.Error("the report says the services secret has no host file right after storing it")
	}
	// The bearer was just uploaded from the host's file: the report says so, and does not
	// call the Worker's secret unknowable.
	left := res.stdout[strings.Index(res.stdout, "Needs your attention ("):]
	if strings.Contains(left, "Worker secret") || !strings.Contains(res.stdout, "uploaded as the Worker's BACKUP_BEARER_SECRET") {
		t.Errorf("the report doubts the bearer it just uploaded:\n%s", res.stdout)
	}
	r.requireSecretFile("secrets/tunnel-token", hostfiles.TunnelIDs)
	r.requireSecretFile("secrets/admin/services-access-client-id", hostfiles.Root)
	r.requireSecretFile("secrets/admin/services-access-client-secret", hostfiles.Root)
	if !strings.HasPrefix(r.file("secrets/tunnel-token"), "eyJ") || !r.isSecretFromCloudflare(r.file("secrets/tunnel-token")) {
		t.Error("secrets/tunnel-token does not hold the tunnel token Cloudflare returned")
	}
	if !r.isSecretFromCloudflare(r.file("secrets/admin/services-access-client-secret")) {
		t.Error("the services client secret file does not hold the secret Cloudflare returned")
	}
	if !strings.HasSuffix(r.file("secrets/admin/services-access-client-id"), ".access") {
		t.Errorf("client ID file holds %q", r.file("secrets/admin/services-access-client-id"))
	}

	writes := r.writes()
	dry := r.run("--dry-run")
	if dry.code != 0 || r.writes() != writes {
		t.Fatalf("dry run: exit %d, %d new writes\n%s", dry.code, r.writes()-writes, dry.stderr)
	}
	for _, line := range strings.Split(dry.stdout, "\n") {
		if strings.HasPrefix(line, "  create ") {
			t.Errorf("the dry run after apply still wants: %s", line)
		}
		if strings.HasPrefix(line, "  drift ") {
			t.Errorf("drift after apply: %s", line)
		}
	}
	// A second apply finds nothing to do and needs no confirmation.
	again := r.run()
	if again.code != 0 || r.writes() != writes || !strings.Contains(again.stdout, "Nothing to create") {
		t.Fatalf("second apply: exit %d, %d writes\n%s\n%s", again.code, r.writes()-writes, again.stdout, again.stderr)
	}
}

func TestDryRunNeverBuildsTheWriteEngine(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if res := r.run("--dry-run"); res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if r.engines != 0 {
		t.Fatal("the dry run constructed the apply engine (and its write client)")
	}
}

func TestApplyWithoutConfirmationAndNoTerminalWritesNothing(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	res := r.run(groupArgs...)
	if res.code == 0 || r.writes() != 0 {
		t.Fatalf("exit %d, %d writes", res.code, r.writes())
	}
	if !strings.Contains(res.stderr, "--yes") || !strings.Contains(res.stderr, "nothing was changed") {
		t.Fatalf("stderr: %s", res.stderr)
	}
	// The plan was shown, so the admin can review it before passing --yes.
	if !strings.Contains(res.stdout, "Cloudflare apply plan for "+cffake.Host) {
		t.Fatalf("no plan printed:\n%s", res.stdout)
	}
}

func TestApplyAtATerminalNeedsTheHostnameTyped(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	r.tty = true
	for _, typed := range []string{"", "yes\n", "y\n", "officers.example.org.evil\n"} {
		r.stdin = strings.NewReader(typed)
		res := r.run(groupArgs...)
		if res.code == 0 || r.writes() != 0 {
			t.Fatalf("typed %q: exit %d, %d writes", typed, res.code, r.writes())
		}
		if !strings.Contains(res.stderr, "Type the dashboard hostname") || !strings.Contains(res.stderr, "nothing was changed") {
			t.Fatalf("typed %q: %s", typed, res.stderr)
		}
	}
	r.stdin = strings.NewReader(cffake.Host + "\n")
	if res := r.run(groupArgs...); res.code != 0 || r.writes() == 0 {
		t.Fatalf("typed the hostname: exit %d, %d writes\n%s", res.code, r.writes(), res.stderr)
	}
}

func TestApplyNeedsTheHostPhaseFirst(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	r.dir = deployDir(t) // templates only: `setup host --yes` never ran here
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code == 0 || len(r.acct.Requests()) != 0 {
		t.Fatalf("exit %d, %d requests", res.code, len(r.acct.Requests()))
	}
	if !strings.Contains(res.stderr, "scripts/setup host --yes") {
		t.Fatalf("stderr: %s", res.stderr)
	}
}

// The person confirmed one plan; if Cloudflare changes while they read it, the run
// stops before the first write.
func TestApplyStopsWhenTheAccountChangedAfterThePlanWasShown(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	r.tty = true
	r.stdin = &changeThenType{r: r, typed: cffake.Host + "\n"}
	res := r.run(groupArgs...)
	if res.code == 0 || !strings.Contains(res.stderr, "changed since the preview") {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	if r.writes() != 1 { // the test's own group create
		t.Fatalf("%d writes, want only the test's own", r.writes())
	}
}

// changeThenType creates the Officers group behind setup's back, then types.
type changeThenType struct {
	r     *applyRig
	typed string
	done  bool
}

func (c *changeThenType) Read(p []byte) (int, error) {
	if !c.done {
		c.done = true
		body := `{"name":"Officers","include":[{"email":{"email":"someone@example.org"}}]}`
		resp, err := http.Post(c.r.acct.URL+"/accounts/"+cffake.AccountID+"/access/groups", "application/json", strings.NewReader(body))
		if err != nil {
			c.r.t.Fatal(err)
		}
		resp.Body.Close()
	}
	if c.typed == "" {
		return 0, io.EOF
	}
	n := copy(p, c.typed)
	c.typed = c.typed[n:]
	return n, nil
}

func TestMissingPermissionReachesTheAdminIntact(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	r.acct.Inject(cffake.Injection{Method: http.MethodPost, Path: "/accounts/" + cffake.AccountID + "/access/groups", Status: http.StatusUnauthorized, Code: 1001, Message: "Not authorized"})
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code == 0 {
		t.Fatal("exit 0")
	}
	for _, want := range []string{
		`the setup token lacks the "Access: Groups Edit" permission: Cloudflare refused POST /accounts/` + cffake.AccountID + `/access/groups`,
		"Add it to the token and run setup again",
		"An apply token needs",
	} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, res.stderr)
		}
	}
}

// failingOwner refuses to give a file to one owner, as a full disk or a broken mount
// refuses a write: the sink must then report the secret as not stored.
type failingOwner struct {
	*memOwner
	refuse hostfiles.IDs
}

func (o failingOwner) Chown(path string, ids hostfiles.IDs) error {
	if ids == o.refuse {
		return &fs.PathError{Op: "lchown", Path: path, Err: errors.New("operation not permitted")}
	}
	return o.memOwner.Chown(path, ids)
}

func TestSinkFailureStopsTheRunAndARerunRecoversWithoutADuplicate(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	mem := r.owner.(*memOwner)
	r.owner = failingOwner{mem, hostfiles.TunnelIDs}
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code == 0 || !strings.Contains(res.stderr, "could not keep the tunnel-token") {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	if r.creates("/cfd_tunnel") != 1 || r.creates("/dns_records") != 0 {
		t.Fatalf("tunnel creates %d, DNS creates %d", r.creates("/cfd_tunnel"), r.creates("/dns_records"))
	}
	if _, err := os.Lstat(filepath.Join(r.dir, "secrets/tunnel-token")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("secrets/tunnel-token after a failed store: %v", err)
	}

	r.owner = mem
	again := r.run(append([]string{"--yes"}, groupArgs...)...)
	if again.code != 0 {
		t.Fatalf("re-run: exit %d\n%s\n%s", again.code, again.stdout, again.stderr)
	}
	if !strings.Contains(again.stdout, "fetch the token of tunnel") {
		t.Errorf("the re-run did not fetch the token Cloudflare still has:\n%s", again.stdout)
	}
	if r.creates("/cfd_tunnel") != 1 || r.createsNamed("/access/service_tokens", "officer-dashboard services") != 1 || r.creates("/dns_records") != 1 {
		t.Fatalf("duplicates: tunnel %d, service token %d, DNS %d", r.creates("/cfd_tunnel"), r.createsNamed("/access/service_tokens", "officer-dashboard services"), r.creates("/dns_records"))
	}
	r.requireSecretFile("secrets/tunnel-token", hostfiles.TunnelIDs)
}

// An existing secret file is never replaced. The new value is kept aside, the run stops
// before anything else, later runs refuse to start until the admin decides, and then the
// run completes without a second service token.
func TestExistingSecretFileIsKeptAndTheRunStops(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	old := "old-services-secret-" + strings.Repeat("x", 12)
	main := filepath.Join(r.dir, "secrets/admin/services-access-client-secret")
	if err := os.MkdirAll(filepath.Dir(main), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, []byte(old), 0o400); err != nil {
		t.Fatal(err)
	}
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code == 0 {
		t.Fatalf("exit 0\n%s", res.stdout)
	}
	aside := regexp.MustCompile(`secrets/admin/services-access-client-secret\.\d{8}T\d{6}\.\d{9}Z`).FindString(res.stderr)
	if aside == "" || !strings.Contains(res.stderr, "not where the install reads it") || strings.Contains(res.stderr, "now lost") {
		t.Fatalf("stderr: %s", res.stderr)
	}
	if got := r.file("secrets/admin/services-access-client-secret"); got != old {
		t.Fatal("the existing secret file was replaced")
	}
	if !r.isSecretFromCloudflare(r.file(aside)) {
		t.Fatal("the set-aside file does not hold the new secret")
	}
	if r.creates("/access/apps") != 0 || r.creates("/cfd_tunnel") != 0 {
		t.Fatal("the run went on after the secret was kept aside")
	}
	// Review F-2: the message names the token the new value belongs to, says the existing
	// file is the older one, and never offers deleting the new copy.
	tokenID := serviceTokenID(t, r.run("--dry-run").stdout)
	requireAsideGuidance(t, res.stderr, "service token "+tokenID, aside, "secrets/admin/services-access-client-secret")

	writes := r.writes()
	blocked := r.run(append([]string{"--yes"}, groupArgs...)...)
	if blocked.code == 0 || r.writes() != writes || !strings.Contains(blocked.stderr, aside) {
		t.Fatalf("re-run with the aside file: exit %d, %d writes\n%s", blocked.code, r.writes()-writes, blocked.stderr)
	}
	requireAsideGuidance(t, blocked.stderr, "service token "+tokenID, aside, "secrets/admin/services-access-client-secret")

	// The admin keeps the new value.
	if err := os.Rename(filepath.Join(r.dir, aside), main); err != nil {
		t.Fatal(err)
	}
	done := r.run(append([]string{"--yes"}, groupArgs...)...)
	if done.code != 0 || r.createsNamed("/access/service_tokens", "officer-dashboard services") != 1 {
		t.Fatalf("exit %d, %d service tokens\n%s", done.code, r.createsNamed("/access/service_tokens", "officer-dashboard services"), done.stderr)
	}
}

// A run interrupted right after a create (the response never arrives) is re-run through
// the command: it matches what the first run made and creates no second copy.
func TestInterruptedAfterACreateThenRerunMakesNoDuplicate(t *testing.T) {
	// Review F-12 of #129: the crash comes either before the create's answer (a secret in
	// it is lost for certain) or right after it (kept for certain), never by a race.
	for _, mode := range []struct {
		name string
		mode cffake.CrashMode
	}{{"answer lost", cffake.AnswerLost}, {"after the answer", cffake.AfterAnswer}} {
		for _, suffix := range []string{"/access/service_tokens", "/cfd_tunnel"} {
			t.Run(mode.name+strings.ReplaceAll(suffix, "/", " "), func(t *testing.T) {
				r := newApplyRig(t, cffake.Fresh())
				r.acct.CrashAt(func(req cffake.Request) bool {
					return req.Method == http.MethodPost && strings.HasSuffix(req.Path, suffix)
				}, mode.mode)
				if res := r.run(append([]string{"--yes"}, groupArgs...)...); res.code == 0 {
					t.Fatal("the interrupted run exited 0")
				}
				r.acct.CrashAt(nil, 0)
				res := r.run(append([]string{"--yes"}, groupArgs...)...)
				if res.code != 0 {
					t.Fatalf("re-run: exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
				}
				if n := r.createsNamed(suffix, map[string]string{"/access/service_tokens": "officer-dashboard services", "/cfd_tunnel": "officer-dashboard"}[suffix]); n != 1 {
					t.Fatalf("%d creates of %s", n, suffix)
				}
				switch {
				case suffix != "/access/service_tokens":
				case mode.mode == cffake.AnswerLost && !strings.Contains(res.stdout, "Rotate"):
					t.Errorf("the lost client secret is not reported as a manual rotation:\n%s", res.stdout)
				case mode.mode == cffake.AfterAnswer && !r.isSecretFromCloudflare(r.file("secrets/admin/services-access-client-secret")):
					t.Error("the client secret the crashed run received is gone")
				}
				if suffix == "/cfd_tunnel" {
					r.requireSecretFile("secrets/tunnel-token", hostfiles.TunnelIDs)
				}
			})
		}
	}
}

func TestApplyFlagsAreUsageErrorsWithDryRun(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if res := r.run("--dry-run", "--yes"); res.code != 2 {
		t.Errorf("exit %d, want 2", res.code)
	}
}

// Every permission the engine names when Cloudflare refuses a request is in the list
// the command prints for an apply token.
func TestApplyTokenPermissionsCoverWhatTheEngineCalls(t *testing.T) {
	quoted := regexp.MustCompile(`"((?:Access: )?[A-Z][A-Za-z0-9 ]+ (?:Edit|Read))"`)
	found := map[string]bool{}
	for _, file := range sourceFiles(t)["cfprovision"] {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range quoted.FindAllStringSubmatch(string(raw), -1) {
			found[m[1]] = true
		}
	}
	if len(found) < 10 {
		t.Fatalf("found only %v; the scan is broken", found)
	}
	found["Zone Read"] = true // discovery needs it to find the zone, but never names it
	for perm := range found {
		if !strings.Contains(ApplyPermissions, perm) && !strings.Contains(ApplyPermissions, strings.TrimSuffix(perm, " Read")+" Edit") {
			t.Errorf("the engine names %q, which the apply permission list lacks", perm)
		}
	}
}

// fakeTunnelToken is a token in the shape cloudflared takes (base64 JSON with the
// account tag, tunnel ID and secret), built at run time.
func fakeTunnelToken(t *testing.T, tunnelID string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"a": cffake.AccountID, "t": tunnelID, "s": "host-" + strings.Repeat("s3", 10)})
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// Q-3: once apply wrote the token, a re-run finds the tunnel by the ID in it.
func TestRerunMatchesTheTunnelByTheIDInItsToken(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if res := r.run(append([]string{"--yes"}, groupArgs...)...); res.code != 0 {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	id, err := tunnelIDFromFile(os.ReadFile, filepath.Join(r.dir, "secrets/tunnel-token"))
	if err != nil {
		t.Fatalf("the token apply wrote does not name its tunnel: %v", err)
	}
	again := r.run()
	if again.code != 0 || strings.Contains(again.stderr, "matching the tunnel by name") || !strings.Contains(again.stdout, "["+id+"]") {
		t.Fatalf("exit %d, tunnel %s\n%s\n%s", again.code, id, again.stdout, again.stderr)
	}
}

// Q-3: a host token for a tunnel this account does not have blocks the tunnel create.
func TestHostTokenForAnotherTunnelBlocksBeforeAnyWrite(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	other := "0badc0de-0000-4000-8000-000000000001"
	if err := os.WriteFile(filepath.Join(r.dir, "secrets/tunnel-token"), []byte(fakeTunnelToken(t, other)), 0o400); err != nil {
		t.Fatal(err)
	}
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code == 0 || r.writes() != 0 || !strings.Contains(res.stdout, "the host's tunnel token names tunnel "+other+", which is not in this account") {
		t.Fatalf("exit %d, %d writes\n%s\n%s", res.code, r.writes(), res.stdout, res.stderr)
	}
}

// requireRefusedBeforeCloudflare runs an apply that must stop before any request.
func (r *applyRig) requireRefusedBeforeCloudflare(want string, args ...string) {
	r.t.Helper()
	res := r.run(append(append([]string{"--yes"}, groupArgs...), args...)...)
	if res.code == 0 || len(r.acct.Requests()) != 0 || !strings.Contains(res.stderr, want) {
		r.t.Fatalf("exit %d, %d requests, want stderr with %q:\n%s", res.code, len(r.acct.Requests()), want, res.stderr)
	}
}

// Review M8: secrets for one install never go to another's deploy directory.
func TestApplyRefusesAnAppURLThatIsNotThisInstalls(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	r.requireRefusedBeforeCloudflare("setup writes this install's secrets for its own hostname only", "--app-url", "https://staging.example.org")
}

// Review M6: the tunnel token goes only where cloudflared reads it.
func TestApplyRefusesATunnelTokenFileElsewhere(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	envPath := filepath.Join(r.dir, ".env")
	raw := strings.ReplaceAll(r.file(".env"), "TUNNEL_TOKEN_FILE=./secrets/tunnel-token", "TUNNEL_TOKEN_FILE=/etc/cloudflared/token")
	if err := os.WriteFile(envPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	r.requireRefusedBeforeCloudflare(`TUNNEL_TOKEN_FILE in .env is "/etc/cloudflared/token"`)
}

// Review M7: secrets are written only into real directories.
func TestApplyRefusesASymlinkedSecretsDirectory(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	app := filepath.Join(r.dir, "secrets/app")
	if err := os.RemoveAll(app); err != nil { // holds the token sealing key `setup host` made
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), app); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	r.requireRefusedBeforeCloudflare("secrets/app is not a directory")
}

// Review M9: a staging prefix on the real install's hostname never applies.
func TestApplyRefusesAPrefixOnAnotherInstallsHostname(t *testing.T) {
	r := newApplyRig(t, cffake.Complete())
	res := r.run(append([]string{"--yes", "--name-prefix", "staging-"}, groupArgs...)...)
	if res.code == 0 || r.writes() != 0 || !strings.Contains(res.stderr, "this hostname belongs to another install") {
		t.Fatalf("exit %d, %d writes\n%s", res.code, r.writes(), res.stderr)
	}
}

// Review M12: a directory (or link) where a secret file belongs stops the run.
func TestApplyRefusesASecretPathThatIsNotAFile(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if err := os.Mkdir(filepath.Join(r.dir, "secrets/tunnel-token"), 0o700); err != nil {
		t.Fatal(err)
	}
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code == 0 || r.writes() != 0 || !strings.Contains(res.stderr, "secrets/tunnel-token exists and is not a regular file") {
		t.Fatalf("exit %d, %d writes\n%s", res.code, r.writes(), res.stderr)
	}
}

// serviceTokenID is the ID of the "officer-dashboard services" token in a dry run's output.
func serviceTokenID(t *testing.T, dryRun string) string {
	t.Helper()
	m := regexp.MustCompile(`Service token +officer-dashboard services +\[([^\]]+)\]`).FindStringSubmatch(dryRun)
	if m == nil {
		t.Fatalf("no services token in:\n%s", dryRun)
	}
	return m[1]
}

// requireAsideGuidance checks a set-aside message: it names the resource the new value
// belongs to, calls the existing file the older one, gives the command that puts the new
// file in place, and does not offer deleting the new copy as an equal choice.
func requireAsideGuidance(t *testing.T, msg, resource, aside, main string) {
	t.Helper()
	for _, want := range []string{resource, "Cloudflare now holds", main + " is older", "mv " + aside + " " + main} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
	for _, bad := range []string{"delete", "Decide which"} {
		if strings.Contains(msg, bad) {
			t.Errorf("message says %q:\n%s", bad, msg)
		}
	}
}

// F-2 for the tunnel token: the aside file is root's, so putting it in place also gives
// it to cloudflared's UID.
func TestTunnelTokenKeptAsideSaysHowToPutItInPlace(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if err := os.WriteFile(filepath.Join(r.dir, "secrets/tunnel-token"), []byte("not-a-token-"+strings.Repeat("q", 20)), 0o400); err != nil {
		t.Fatal(err)
	}
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	aside := regexp.MustCompile(`secrets/admin/tunnel-token\.\d{8}T\d{6}\.\d{9}Z`).FindString(res.stderr)
	if res.code == 0 || aside == "" || r.creates("/dns_records") != 0 {
		t.Fatalf("exit %d, aside %q\n%s", res.code, aside, res.stderr)
	}
	id, err := tunnelIDFromFile(os.ReadFile, filepath.Join(r.dir, aside))
	if err != nil {
		t.Fatal(err)
	}
	requireAsideGuidance(t, res.stderr, "tunnel "+id, aside, "secrets/tunnel-token")
	if !strings.Contains(res.stderr, "chown 65532:65532 secrets/tunnel-token") {
		t.Errorf("no chown to cloudflared's UID:\n%s", res.stderr)
	}
}

// Review F-1: a kept client secret without its client ID file is a half-stored
// credential. Every run lists the missing file with the copy step and exits 1 until it
// is there.
func TestMissingClientIDIsReportedUntilItIsThere(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if res := r.run(append([]string{"--yes"}, groupArgs...)...); res.code != 0 {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	idFile := filepath.Join(r.dir, "secrets/admin/services-access-client-id")
	saved := r.file("secrets/admin/services-access-client-id")
	if err := os.Remove(idFile); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		writes := r.writes()
		res := r.run()
		if res.code == 0 || r.writes() != writes {
			t.Fatalf("run %d: exit %d, %d writes\n%s", i, res.code, r.writes()-writes, res.stdout)
		}
		requireMissingClientID(t, res.stdout)
	}
	if err := os.WriteFile(idFile, []byte(saved), 0o400); err != nil {
		t.Fatal(err)
	}
	if res := r.run(); res.code != 0 || strings.Contains(res.stdout, "missing:") {
		t.Fatalf("with the file back: exit %d\n%s", res.code, res.stdout)
	}
}

func requireMissingClientID(t *testing.T, stdout string) {
	t.Helper()
	left := stdout[strings.Index(stdout, "Needs your attention ("):]
	for _, want := range []string{"missing: secrets/admin/services-access-client-id", "Service Tokens → officer-dashboard services", "Client ID", "mode 0400"} {
		if !strings.Contains(left, want) {
			t.Errorf("\"Needs your attention\" lacks %q:\n%s", want, left)
		}
	}
	if strings.Contains(stdout, "every step read back ok") {
		t.Errorf("a half-stored credential reads as success:\n%s", stdout)
	}
}

// pathRefusingOwner refuses chown for one file name, so only that write fails.
type pathRefusingOwner struct {
	*memOwner
	part string
}

func (o pathRefusingOwner) Chown(path string, ids hostfiles.IDs) error {
	if strings.Contains(filepath.Base(path), o.part) {
		return &fs.PathError{Op: "lchown", Path: path, Err: errors.New("operation not permitted")}
	}
	return o.memOwner.Chown(path, ids)
}

// Review F-1: when only the client ID cannot be written, the message says so, with the
// copy step, and nothing about set-aside copies; the next runs report the missing file.
func TestClientIDWriteFailureHasItsOwnMessage(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	mem := r.owner.(*memOwner)
	r.owner = pathRefusingOwner{mem, "services-access-client-id"}
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code == 0 || r.creates("/access/apps") != 0 {
		t.Fatalf("exit %d, %d app creates", res.code, r.creates("/access/apps"))
	}
	for _, want := range []string{"client ID could not be written", "secrets/admin/services-access-client-secret", "Service Tokens → officer-dashboard services"} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, res.stderr)
		}
	}
	for _, bad := range []string{"aside", "Decide which", "now lost", "keep the value and retry"} {
		if strings.Contains(res.stderr, bad) {
			t.Errorf("stderr says %q:\n%s", bad, res.stderr)
		}
	}
	r.owner = mem
	again := r.run(append([]string{"--yes"}, groupArgs...)...)
	if again.code == 0 || r.createsNamed("/access/service_tokens", "officer-dashboard services") != 1 {
		t.Fatalf("re-run: exit %d, %d tokens\n%s", again.code, r.createsNamed("/access/service_tokens", "officer-dashboard services"), again.stderr)
	}
	requireMissingClientID(t, again.stdout)
}

// Review N-5: the closing line admits what is left, and does not say to start the stack
// while a drift line concerns Access or the hostname.
func TestClosingLineNeverOverstates(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 0 || !strings.Contains(res.stdout, "every step read back ok, except the items under Needs your attention above.") || !strings.Contains(res.stdout, "then start the stack") {
		t.Fatalf("fresh: exit %d\n%s", res.code, res.stdout)
	}

	c := newApplyRig(t, cffake.Complete())
	path := "/accounts/" + cffake.AccountID + "/access/apps"
	cur, _ := c.acct.Route(path)
	for _, a := range cur.Result.([]any) {
		if m := a.(map[string]any); m["name"] == "Officer Dashboard" {
			// A policy that lets in only Officers decides who reaches the hostname (S2-1).
			m["policies"] = []any{map[string]any{"id": "pol-site", "uid": "pol-site", "name": "Officers only", "decision": "allow",
				"include": []any{map[string]any{"group": map[string]any{"id": "g-officers"}}}, "exclude": []any{}, "require": []any{}, "precedence": 1}}
		}
	}
	c.acct.Set(path, cur)
	res = c.run(append([]string{"--yes"}, groupArgs...)...)
	if !strings.Contains(res.stdout, "drift: Access application Officer Dashboard") {
		t.Fatalf("the fixture change gave no drift:\n%s", res.stdout)
	}
	// Review F-1 of #134: a run that says not to start the stack exits 3, not 0.
	if res.code != 3 || strings.Contains(res.stdout, "then start the stack") || !strings.Contains(res.stdout, "Do not start the stack yet") || !strings.Contains(res.stdout, "drift Access application Officer Dashboard") {
		t.Fatalf("exit %d\n%s", res.code, res.stdout)
	}
}

// Review N-3: --json belongs to the dry run.
func TestJSONWithoutDryRunIsAUsageError(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if res := r.run("--json"); res.code != 2 || len(r.acct.Requests()) != 0 || !strings.Contains(res.stderr, "--json") {
		t.Fatalf("exit %d, %d requests\n%s", res.code, len(r.acct.Requests()), res.stderr)
	}
}

// Review N-3: when the host's tunnel token and --tunnel-id name different tunnels, setup
// stops instead of picking one.
func TestTunnelIDThatDisagreesWithTheHostTokenStops(t *testing.T) {
	r := newApplyRig(t, cffake.Complete())
	if err := os.WriteFile(filepath.Join(r.dir, "secrets/tunnel-token"), []byte(fakeTunnelToken(t, cffake.TunnelID)), 0o400); err != nil {
		t.Fatal(err)
	}
	other := "0badc0de-0000-4000-8000-000000000002"
	r.requireRefusedBeforeCloudflare("--tunnel-id "+other+" disagrees with secrets/tunnel-token, which names tunnel "+cffake.TunnelID, "--tunnel-id", other)
	if res := r.run("--tunnel-id", cffake.TunnelID); res.code != 0 {
		t.Fatalf("the same ID: exit %d\n%s", res.code, res.stderr)
	}
}

// Review S-1 of #127: a client secret left over from an earlier install, with no ID file,
// on an account that has no services token. The run creates the token, sets the new
// secret aside and writes the new client ID in place. The report must not then call the
// ID file missing, nor call the old secret "already on the host, left as it was" next to
// the set-aside line.
func TestLeftoverSecretWithoutIDReportsOnlyWhatIsTrue(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	main := filepath.Join(r.dir, "secrets/admin/services-access-client-secret")
	if err := os.MkdirAll(filepath.Dir(main), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, []byte("old-services-secret-"+strings.Repeat("y", 12)), 0o400); err != nil {
		t.Fatal(err)
	}
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code == 0 {
		t.Fatalf("exit 0\n%s", res.stdout)
	}
	if !strings.HasSuffix(r.file("secrets/admin/services-access-client-id"), ".access") {
		t.Fatal("the new client ID was not written in place")
	}
	if strings.Contains(res.stdout, "missing: secrets/admin/services-access-client-id") {
		t.Errorf("the report calls the client ID file missing right after writing it:\n%s", res.stdout)
	}
	if strings.Contains(res.stdout, "services token client secret: secrets/admin/services-access-client-secret (already on the host, left as it was)") {
		t.Errorf("the report calls the set-aside secret kept:\n%s", res.stdout)
	}
	if !strings.Contains(res.stdout, "set aside") {
		t.Errorf("the report does not say the new secret was set aside:\n%s", res.stdout)
	}
}

// Review S-2 of #127: a set-aside note is printed only when it is one line of the shape
// setup writes ("tunnel <id>" or "service token <id> (<name>)"); anything else reads as
// "(not recorded)".
func TestAsideNoteIsPrintedOnlyInItsOwnShape(t *testing.T) {
	for _, tc := range []struct {
		note, want string
		bad        []string
	}{
		{"service token st-5 (officer-dashboard services)", "service token st-5 (officer-dashboard services)", nil},
		{"tunnel SOMEONE-ELSES\nrm -rf /", "(not recorded)", []string{"rm -rf", "SOMEONE-ELSES"}},
		{"service token st-5 (x)\x1b[2J", "(not recorded)", []string{"\x1b"}},
		{"anything else", "(not recorded)", []string{"anything else"}},
	} {
		r := newApplyRig(t, cffake.Fresh())
		aside := "secrets/admin/services-access-client-secret.20260101T000000.000000000Z"
		if err := os.MkdirAll(filepath.Join(r.dir, "secrets/admin"), 0o700); err != nil {
			t.Fatal(err)
		}
		for name, body := range map[string]string{aside: "set-aside-secret-" + strings.Repeat("z", 12), aside + ".about": tc.note} {
			if err := os.WriteFile(filepath.Join(r.dir, name), []byte(body), 0o400); err != nil {
				t.Fatal(err)
			}
		}
		res := r.run(append([]string{"--yes"}, groupArgs...)...)
		if res.code == 0 || r.writes() != 0 || !strings.Contains(res.stderr, tc.want) {
			t.Fatalf("note %q: exit %d, %d writes, want %q in:\n%s", tc.note, res.code, r.writes(), tc.want, res.stderr)
		}
		for _, b := range tc.bad {
			if strings.Contains(res.stderr, b) {
				t.Errorf("note %q: stderr prints %q:\n%s", tc.note, b, res.stderr)
			}
		}
	}
}

// Review S2-1 of #134: apply ends 3 ("Do not start the stack yet") only for lines that
// decide who can reach the hostname. Lines the tool says may stay (a session length
// chosen on purpose, instant authentication) end 0 with the start-the-stack line; an
// open or missing Access application still ends 3; a route setup cannot read (a local
// cloudflared file) ends 3 with what to check by hand.
func TestOnlyReachLinesHoldTheStack(t *testing.T) {
	apps := "/accounts/" + cffake.AccountID + "/access/apps"
	org := "/accounts/" + cffake.AccountID + "/access/organizations"
	t.Run("session lengths and instant authentication", func(t *testing.T) {
		c := newApplyRig(t, cffake.Complete())
		cur, _ := c.acct.Route(apps)
		for _, a := range cur.Result.([]any) {
			if m := a.(map[string]any); m["name"] == "Officer Dashboard" {
				m["session_duration"], m["auto_redirect_to_identity"] = "24h", false
			}
		}
		c.acct.Set(apps, cur)
		o, _ := c.acct.Route(org)
		o.Result.(map[string]any)["session_duration"] = "24h"
		c.acct.Set(org, o)
		res := c.run(append([]string{"--yes"}, groupArgs...)...)
		if res.code != 0 || !strings.Contains(res.stdout, "then start the stack") || strings.Contains(res.stdout, "Do not start the stack yet") ||
			!strings.Contains(res.stdout, "drift: Global session duration") || !strings.Contains(res.stdout, "session duration is 24h") {
			t.Fatalf("exit %d\n%s", res.code, res.stdout)
		}
	})
	t.Run("open Access application", func(t *testing.T) {
		c := newApplyRig(t, cffake.Complete())
		cur, _ := c.acct.Route(apps)
		for _, a := range cur.Result.([]any) {
			if m := a.(map[string]any); m["name"] == "Officer Dashboard" {
				m["policies"] = append(m["policies"].([]any), map[string]any{"id": "pol-open", "uid": "pol-open", "name": "Anyone", "decision": "allow",
					"include": []any{map[string]any{"everyone": map[string]any{}}}, "exclude": []any{}, "require": []any{}, "precedence": 2})
			}
		}
		c.acct.Set(apps, cur)
		res := c.run(append([]string{"--yes"}, groupArgs...)...)
		if res.code != 3 || !strings.Contains(res.stdout, "Do not start the stack yet") || strings.Contains(res.stdout, "then start the stack") {
			t.Fatalf("exit %d\n%s", res.code, res.stdout)
		}
	})
	t.Run("missing Access application", func(t *testing.T) {
		c := newApplyRig(t, cffake.Complete())
		cur, _ := c.acct.Route(apps)
		var kept []any
		for _, a := range cur.Result.([]any) {
			if m := a.(map[string]any); m["name"] != "Officer Dashboard" {
				kept = append(kept, a)
			}
		}
		// Another application on the dashboard's hostname stops setup from creating it.
		kept = append(kept, map[string]any{"id": "app-y", "uid": "app-y", "type": "self_hosted", "name": "Old site", "aud": "aud-y", "domain": cffake.Host + "/launchpad",
			"self_hosted_domains": []any{cffake.Host + "/launchpad"}, "destinations": []any{map[string]any{"type": "public", "uri": cffake.Host + "/launchpad"}},
			"allowed_idps": []any{}, "policies": []any{}, "session_duration": "24h"})
		cur.Result = kept
		c.acct.Set(apps, cur)
		res := c.run(append([]string{"--yes"}, groupArgs...)...)
		if res.code != 3 || !strings.Contains(res.stdout, "Do not start the stack yet") {
			t.Fatalf("exit %d\n%s", res.code, res.stdout)
		}
	})
	t.Run("route in a local cloudflared file", func(t *testing.T) {
		c := newApplyRig(t, cffake.Complete())
		tun := "/accounts/" + cffake.AccountID + "/cfd_tunnel"
		cur, _ := c.acct.Route(tun)
		for _, x := range cur.Result.([]any) {
			if m := x.(map[string]any); m["id"] == cffake.TunnelID {
				m["config_src"], m["remote_config"] = "local", false
			}
		}
		c.acct.Set(tun, cur)
		res := c.run(append([]string{"--yes"}, groupArgs...)...)
		if res.code != 3 || strings.Contains(res.stdout, "then start the stack (docs") ||
			!strings.Contains(res.stdout, "check by hand that its ingress rules send officers.example.org to http://dashboard:8090") ||
			!strings.Contains(res.stdout, "then you may start the stack") {
			t.Fatalf("exit %d\n%s", res.code, res.stdout)
		}
	})
}

func TestASecondApplyStopsWhileTheFirstWrites(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	writing, resume := make(chan struct{}), make(chan struct{})
	var held atomic.Bool // only the first run's write waits: without the lock, the second would run on and write
	r.acct.OnWrite(func(req cffake.Request) {
		if req.Method == http.MethodPut && strings.HasSuffix(req.Path, "/configurations") {
			if held.CompareAndSwap(false, true) {
				close(writing)
				<-resume
			}
		}
	})
	first := make(chan applyResult)
	go func() { first <- r.run(append([]string{"--yes"}, groupArgs...)...) }()
	<-writing
	n := r.writes()
	second := r.run(append([]string{"--yes"}, groupArgs...)...)
	// Counted while the first run still waits, so these are the second's.
	added := r.writes() - n
	close(resume)
	if second.code != 1 || !strings.Contains(second.stderr, "another `scripts/setup apply` running") || added != 0 {
		t.Errorf("second run: exit %d, %d writes\n%s\n%s", second.code, added, second.stdout, second.stderr)
	}
	if res := <-first; res.code != 0 {
		t.Errorf("first run: exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
}

// The zone cannot be read at the last check: the run says so, exits 1 and leaves the host's
// settings alone; the next run finishes them.
func TestAnUnreadableLastCheckIsNoSuccess(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	before := r.file("backup.env") + r.file("dashboard.env")
	r.acct.OnWrite(func(req cffake.Request) {
		if strings.HasSuffix(req.Path, "/workers/domains") {
			r.acct.Inject(cffake.Injection{Method: http.MethodGet, Path: "/zones", Status: http.StatusTooManyRequests})
		}
	})
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 1 || !strings.Contains(res.stderr, "the last check of the whole account failed") || !strings.Contains(res.stderr, "Zone") ||
		strings.Contains(res.stdout, "Cloudflare is set up") || r.file("backup.env")+r.file("dashboard.env") != before {
		t.Errorf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	n := r.writes()
	if res = r.run("--yes"); res.code != 0 || r.writes() != n || !strings.Contains(r.file("backup.env"), "\nBACKUP_SINK_URL=https://") {
		t.Errorf("second run: exit %d, %d writes\n%s\n%s", res.code, r.writes()-n, res.stdout, res.stderr)
	}
}

func TestAnUnreadableBackupDomainSaysBackupEnvIsNotWritten(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	if res := r.run(append([]string{"--yes"}, groupArgs...)...); res.code != 0 {
		t.Fatalf("first run: exit %d\n%s", res.code, res.stderr)
	}
	before := r.file("backup.env")
	r.acct.Inject(cffake.Injection{Method: http.MethodGet, Path: "/accounts/" + cffake.AccountID + "/workers/domains", Status: http.StatusForbidden, Times: 99})
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if !strings.Contains(res.stdout, "Backup settings: not written to backup.env") || r.file("backup.env") != before {
		t.Errorf("exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
}

func TestTheReportNamesAResourceCreatedButNotConfirmed(t *testing.T) {
	r := newApplyRig(t, cffake.Fresh())
	providers := "/accounts/" + cffake.AccountID + "/access/identity_providers"
	r.acct.Inject(cffake.Injection{Method: http.MethodPost, Path: providers, After: func() {
		r.acct.Inject(cffake.Injection{Method: http.MethodGet, Path: providers, Status: http.StatusBadRequest})
	}})
	res := r.run(append([]string{"--yes"}, groupArgs...)...)
	if res.code != 1 || !strings.Contains(res.stdout, "(created, but not confirmed: the run stopped there)") || strings.Contains(res.stdout, "Created in Cloudflare:\n  nothing") {
		t.Errorf("%d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
}
