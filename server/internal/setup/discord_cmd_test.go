package setup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/setup/discord"
	"officerdashboard/internal/setup/discord/discordfake"
	"officerdashboard/internal/setup/hostfiles"
)

const appURL = "https://dash.club.example"

// discordHarness runs `dashboard setup discord …` against a fake Discord in a deploy
// directory. answers feed the hidden prompts in order; each gets everything printed so
// far, so it can play the admin approving the last link printed.
type discordHarness struct {
	t       *testing.T
	f       *discordfake.Server
	dir     string
	private string // the admin's private directory for value files
	owner   *memOwner
	tty     bool
	ttyFor  int    // when > 0, the terminal goes away after this many IsTerminal calls
	stdin   string // typed at visible prompts (the owner question), after it is asked; default "yes"
	// pending is input already queued on the terminal before the owner question, such as a
	// second pasted line; a flush discards it.
	pending    string
	flushes    int
	flushedErr error
	onFlush    func() // runs just before the owner question
	askedFirst bool   // the owner question was printed before a flush
	now        time.Time
	answers    []func(printed string) string
	prompts    []string
	waits      []time.Duration
	pasted     []string // every value typed or pasted, for the no-secret-in-output check
}

func newDiscordHarness(t *testing.T) *discordHarness {
	f := discordfake.New()
	t.Cleanup(f.Close)
	f.RedirectURIs = []string{appURL + "/auth/callback"}
	f.CombinedWebhook = true
	h := &discordHarness{t: t, f: f, dir: deployDir(t), private: t.TempDir(), owner: &memOwner{}, stdin: "yes\n",
		now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	// What `setup host --yes --app-url` leaves: .env and dashboard.env with APP_URL.
	if r := hostCmd(t, h.owner, "", "--deploy-dir", h.dir, "--yes", "--app-url", appURL); r.code != 0 {
		t.Fatalf("host: %d %s", r.code, r.stderr)
	}
	return h
}

func (h *discordHarness) file(name, value string) string {
	p := filepath.Join(h.private, name)
	if err := os.WriteFile(p, []byte(value+"\n"), 0o600); err != nil {
		h.t.Fatal(err)
	}
	return p
}

func (h *discordHarness) type_(values ...string) {
	for _, v := range values {
		v := v
		h.answers = append(h.answers, func(string) string { return v })
	}
}

// approve answers a paste prompt the way an admin would: open the last link printed,
// approve it, and paste the line the relay page shows.
func (h *discordHarness) approve() {
	h.answers = append(h.answers, func(printed string) string {
		link := lastLink(h.t, printed)
		code, state, err := h.f.Approve(link)
		if err != nil {
			h.t.Fatalf("approving %s: %v", link, err)
		}
		return state + ":" + code
	})
}

var linkRE = regexp.MustCompile(`https://discord\.com/oauth2/authorize\?\S*response_type=code\S*`)

func lastLink(t *testing.T, printed string) string {
	links := linkRE.FindAllString(printed, -1)
	if len(links) == 0 {
		t.Fatalf("no consent link printed:\n%s", printed)
	}
	return links[len(links)-1]
}

func (h *discordHarness) run(args ...string) hostResult {
	h.t.Helper()
	var out, errb bytes.Buffer
	c := discord.New()
	c.BaseURL = h.f.URL + "/api"
	c.Sleep = func(_ context.Context, d time.Duration) error { h.waits = append(h.waits, d); return nil }
	calls := 0
	in := &ttyInput{pending: strings.NewReader(h.pending), typed: strings.NewReader(h.stdin)}
	code := Run(context.Background(), append([]string{"discord"}, args...), Deps{
		Getenv:   func(string) string { return "" },
		Stdout:   &out,
		Stderr:   &errb,
		ReadFile: os.ReadFile,
		IsTerminal: func(int) bool {
			calls++
			return h.tty && (h.ttyFor == 0 || calls <= h.ttyFor)
		},
		ReadPassword: func(int) ([]byte, error) {
			h.prompts = append(h.prompts, lastLine(errb.String()))
			if len(h.answers) == 0 {
				return nil, errors.New("no more answers")
			}
			a := h.answers[0]
			h.answers = h.answers[1:]
			v := a(out.String())
			h.pasted = append(h.pasted, v)
			return []byte(v), nil
		},
		Stdin:   in,
		Owner:   h.owner,
		Discord: c,
		Now:     func() time.Time { return h.now },
		FlushInput: func(int) error {
			h.flushes++
			if h.onFlush != nil {
				h.onFlush()
			}
			h.askedFirst = h.askedFirst || strings.Contains(errb.String(), "Type yes")
			if h.flushedErr != nil {
				return h.flushedErr
			}
			in.flushed = true
			return nil
		},
	})
	r := hostResult{code, out.String(), errb.String()}
	h.noSecretPrinted(r)
	return r
}

// ttyInput is a terminal's input queue: what was already queued (pending) comes first,
// unless a flush discarded it; then what is typed after the question.
type ttyInput struct {
	pending, typed *strings.Reader
	flushed        bool
}

func (t *ttyInput) Read(b []byte) (int, error) {
	if !t.flushed && t.pending.Len() > 0 {
		return t.pending.Read(b)
	}
	return t.typed.Read(b)
}

func lastLine(s string) string {
	s = strings.TrimRight(s, "\n")
	return s[strings.LastIndex(s, "\n")+1:]
}

// noSecretPrinted fails if any credential the fake knows, or anything pasted, was printed.
func (h *discordHarness) noSecretPrinted(r hostResult) {
	h.t.Helper()
	secrets := []string{h.f.ClientSecret, h.f.BotToken}
	for _, w := range h.f.Webhooks() {
		secrets = append(secrets, w.URL, w.Token)
	}
	secrets = append(secrets, h.f.AccessTokens()...)
	secrets = append(secrets, h.f.Codes()...)
	for _, p := range h.pasted {
		if strings.Contains(p, ":") { // a pasted state:code; the code is the secret part
			p = p[strings.LastIndex(p, ":")+1:]
		}
		if p != h.f.ClientID && p != "" {
			secrets = append(secrets, p)
		}
	}
	for _, s := range secrets {
		if s != "" && strings.Contains(r.stdout+r.stderr, s) {
			h.t.Fatalf("a secret was printed (%.6s…):\n%s\n%s", s, r.stdout, r.stderr)
		}
	}
}

func (h *discordHarness) read(rel string) string {
	raw, err := os.ReadFile(filepath.Join(h.dir, rel))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(raw)
}

func (h *discordHarness) env(file, key string) string {
	v, _ := hostfiles.ParseEnv([]byte(h.read(file))).Get(key)
	return v
}

// snapshot is every file and directory in the deploy directory: content, mode, owner and
// modification time.
func (h *discordHarness) snapshot() string {
	h.t.Helper()
	var lines []string
	err := filepath.WalkDir(h.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		ids, _ := h.owner.Owner(p)
		line := fmt.Sprintf("%s %v %v %d", strings.TrimPrefix(p, h.dir), info.Mode(), ids, info.ModTime().UnixNano())
		if info.Mode().IsRegular() {
			raw, _ := os.ReadFile(p)
			line += fmt.Sprintf(" %x", sha256.Sum256(raw))
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		h.t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func (h *discordHarness) credentials() []string {
	return []string{
		"--client-id-file", h.file("client-id", h.f.ClientID),
		"--client-secret-file", h.file("client-secret", h.f.ClientSecret),
		"--bot-token-file", h.file("bot-token", h.f.BotToken),
	}
}

func checkSecretFile(t *testing.T, h *discordHarness, rel, want string) {
	t.Helper()
	info, err := os.Lstat(filepath.Join(h.dir, rel))
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	ids, _ := h.owner.Owner(filepath.Join(h.dir, rel))
	if info.Mode().Perm() != hostfiles.SecretMode || ids != hostfiles.AppIDs {
		t.Errorf("%s is %v %v, want 0400 10001:10001", rel, info.Mode().Perm(), ids)
	}
	if got := h.read(rel); got != want {
		t.Errorf("%s holds the wrong value", rel)
	}
}

func TestDiscordStoresValidatedCredentials(t *testing.T) {
	h := newDiscordHarness(t)
	r := h.run(append([]string{"--deploy-dir", h.dir, "--yes"}, h.credentials()...)...)
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	checkSecretFile(t, h, "secrets/app/discord-client-secret", h.f.ClientSecret)
	checkSecretFile(t, h, "secrets/app/discord-bot-token", h.f.BotToken)
	for key, want := range map[string]string{
		"DISCORD_CLIENT_ID":          h.f.ClientID,
		"DISCORD_CLIENT_SECRET_FILE": "/run/secrets/app/discord-client-secret",
		"DISCORD_BOT_TOKEN_FILE":     "/run/secrets/app/discord-bot-token",
	} {
		if got := h.env("dashboard.env", key); got != want {
			t.Errorf("dashboard.env %s = %q, want %q", key, got, want)
		}
	}
	for _, want := range []string{
		"Discord accepted the client ID and secret",
		"Discord accepted the bot token (application " + h.f.ClientID + ")",
		"  " + appURL + "/auth/callback",
		"is registered",
		"https://discord.com/oauth2/authorize?client_id=" + h.f.ClientID + "&permissions=0&scope=bot",
		"scripts/setup discord connect",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, r.stdout)
		}
	}
	// The client credentials check, then the bot token check; nothing else.
	if got := strings.Join(h.f.Requests(), ","); got != "POST /api/oauth2/token,GET /api/v10/applications/@me" {
		t.Errorf("requests %s", got)
	}
}

func TestDiscordReadsHiddenValuesAtATerminal(t *testing.T) {
	h := newDiscordHarness(t)
	h.tty = true
	h.type_(h.f.ClientID, h.f.ClientSecret, "") // no bot token
	r := h.run("--deploy-dir", h.dir, "--yes")
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if len(h.prompts) != 3 || !strings.Contains(h.prompts[1], "input hidden") || !strings.Contains(h.prompts[2], "optional") {
		t.Errorf("prompts %q", h.prompts)
	}
	checkSecretFile(t, h, "secrets/app/discord-client-secret", h.f.ClientSecret)
	if _, err := os.Lstat(filepath.Join(h.dir, "secrets/app/discord-bot-token")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a bot token file was written without a token")
	}
	if h.env("dashboard.env", "DISCORD_BOT_TOKEN_FILE") != "" {
		t.Error("DISCORD_BOT_TOKEN_FILE points at a file that does not exist")
	}
	if !strings.Contains(r.stdout, "could not check") {
		t.Errorf("without a bot token the redirect cannot be checked; output:\n%s", r.stdout)
	}
}

func TestDiscordRefusesBadValuesAndWritesNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(h *discordHarness) []string
		want   string
	}{
		"wrong secret": {func(h *discordHarness) []string {
			return []string{"--client-id-file", h.file("id", h.f.ClientID), "--client-secret-file", h.file("s", h.f.ClientSecret+"x")}
		}, "Discord refused the client ID and secret"},
		"bot of another application": {func(h *discordHarness) []string {
			h.f.BotAppID = "999999999999999999"
			return h.credentials()
		}, "the bot token belongs to application 999999999999999999, not " + "123456789012345678"},
		"rejected bot token": {func(h *discordHarness) []string {
			args := h.credentials()
			args[5] = h.file("bot2", h.f.BotToken+"x")
			return args
		}, "Discord refused the bot token"},
		"client ID not an ID": {func(h *discordHarness) []string {
			return []string{"--client-id-file", h.file("id", "my-app"), "--client-secret-file", h.file("s", h.f.ClientSecret)}
		}, "not a Discord client ID"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newDiscordHarness(t)
			before := h.snapshot()
			r := h.run(append([]string{"--deploy-dir", h.dir, "--yes"}, tc.mutate(h)...)...)
			if r.code != 1 || !strings.Contains(r.stderr, tc.want) {
				t.Errorf("exit %d, want 1 and %q:\n%s\n%s", r.code, tc.want, r.stdout, r.stderr)
			}
			if h.snapshot() != before {
				t.Error("files changed after a refusal")
			}
		})
	}
}

func TestDiscordWithoutYesWritesNothing(t *testing.T) {
	for _, mode := range [][]string{{}, {"--dry-run"}} {
		h := newDiscordHarness(t)
		before := h.snapshot()
		r := h.run(append(append([]string{"--deploy-dir", h.dir}, mode...), h.credentials()...)...)
		if r.code != 0 || !strings.Contains(r.stdout, "create  secrets/app/discord-client-secret") {
			t.Errorf("%v: %d\n%s\n%s", mode, r.code, r.stdout, r.stderr)
		}
		if h.snapshot() != before {
			t.Errorf("%v: files changed", mode)
		}
	}
}

func TestDiscordOnACompleteInstallChangesNothing(t *testing.T) {
	h := newDiscordHarness(t)
	if r := h.run(append([]string{"--deploy-dir", h.dir, "--yes"}, h.credentials()...)...); r.code != 0 {
		t.Fatal(r.stderr)
	}
	before := h.snapshot()
	time.Sleep(20 * time.Millisecond) // a rewrite would show in the modification times
	// No values given: what is on disk is checked again, and nothing is written.
	r := h.run("--deploy-dir", h.dir, "--yes")
	if r.code != 0 || !strings.Contains(r.stdout, "nothing to do") || !strings.Contains(r.stdout, "Discord accepted the client ID and secret") {
		t.Errorf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	// The same values given again: still nothing written.
	r = h.run(append([]string{"--deploy-dir", h.dir, "--yes"}, h.credentials()...)...)
	if r.code != 0 || !strings.Contains(r.stdout, "nothing to do") {
		t.Errorf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if after := h.snapshot(); after != before {
		t.Errorf("files changed:\n%s\n---\n%s", before, after)
	}
}

func TestDiscordKeepsDifferentExistingValues(t *testing.T) {
	h := newDiscordHarness(t)
	if r := h.run(append([]string{"--deploy-dir", h.dir, "--yes"}, h.credentials()...)...); r.code != 0 {
		t.Fatal(r.stderr)
	}
	before := h.snapshot()
	args := []string{"--deploy-dir", h.dir, "--yes",
		"--client-id-file", h.file("id2", "223456789012345678"),
		"--client-secret-file", h.file("s2", h.f.ClientSecret+"-other"),
		"--bot-token-file", h.file("b2", h.f.BotToken+"-other")}
	r := h.run(args...)
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	for _, want := range []string{
		`conflict  dashboard.env DISCORD_CLIENT_ID`,
		`conflict  secrets/app/discord-client-secret`,
		`conflict  secrets/app/discord-bot-token`,
		"--rotate discord-client-secret",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, r.stdout)
		}
	}
	if h.snapshot() != before {
		t.Error("an existing value was replaced")
	}
}

func TestDiscordRedirectNotRegisteredIsSaid(t *testing.T) {
	h := newDiscordHarness(t)
	h.f.RedirectURIs = []string{"https://elsewhere.example/auth/callback"}
	r := h.run(append([]string{"--deploy-dir", h.dir, "--dry-run"}, h.credentials()...)...)
	if r.code != 0 || !strings.Contains(r.stdout, "is NOT registered") {
		t.Errorf("%d\n%s", r.code, r.stdout)
	}
	h.f.OmitRedirectURIs = true
	r = h.run(append([]string{"--deploy-dir", h.dir, "--dry-run"}, h.credentials()...)...)
	if r.code != 0 || !strings.Contains(r.stdout, "could not check") {
		t.Errorf("%d\n%s", r.code, r.stdout)
	}
}

func TestDiscordWaitsOutARateLimit(t *testing.T) {
	h := newDiscordHarness(t)
	h.f.RateLimit, h.f.RetryAfter = 1, 2.25
	if r := h.run(append([]string{"--deploy-dir", h.dir, "--dry-run"}, h.credentials()...)...); r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	if len(h.waits) != 1 || h.waits[0] != 2250*time.Millisecond {
		t.Errorf("waits %v", h.waits)
	}
}

func TestDiscordValuesNeverComeFromFlags(t *testing.T) {
	h := newDiscordHarness(t)
	for _, flag := range []string{"--client-secret", "--bot-token", "--client-id"} {
		if r := h.run("--deploy-dir", h.dir, flag, "x"); r.code != 2 {
			t.Errorf("%s accepted: %d", flag, r.code)
		}
	}
}

// connected sets up a deploy directory with stored credentials, ready for connect.
func connected(t *testing.T) *discordHarness {
	h := newDiscordHarness(t)
	if r := h.run(append([]string{"--deploy-dir", h.dir, "--yes"}, h.credentials()...)...); r.code != 0 {
		t.Fatal(r.stderr)
	}
	h.tty = true
	return h
}

func linkScopes(t *testing.T, link string) string {
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("scope")
}

func TestConnectOneConsentGivesOwnerAndWebhook(t *testing.T) {
	h := connected(t)
	h.approve()
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	links := linkRE.FindAllString(r.stdout, -1)
	if len(links) != 1 || linkScopes(t, links[0]) != "identify webhook.incoming" {
		t.Fatalf("links %q", links)
	}
	hooks := h.f.Webhooks()
	if len(hooks) != 1 {
		t.Fatalf("webhooks %d", len(hooks))
	}
	if h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID") != h.f.UserID || h.env("dashboard.env", "BOOTSTRAP_OWNER_NAME") != "Club Admin" {
		t.Errorf("owner not written:\n%s", h.read("dashboard.env"))
	}
	checkSecretFile(t, h, "secrets/app/discord-webhook-url", hooks[0].URL)
	checkSecretFile(t, h, "secrets/backup/discord-webhook-url", hooks[0].URL)
	if h.env("dashboard.env", "DISCORD_WEBHOOK_URL_FILE") != "/run/secrets/app/discord-webhook-url" ||
		h.env("backup.env", "DISCORD_WEBHOOK_URL_FILE") != "/run/secrets/backup/discord-webhook-url" {
		t.Error("webhook file keys not set")
	}
	for _, want := range []string{"up -d --force-recreate dashboard backup", "  ID:       " + h.f.UserID + "\n  Name:     Club Admin\n  Username: @admin", "channel " + hooks[0].ChannelID,
		`webhook named "dashboard"`, "Integrations → Webhooks", "Delete Webhook", "works for 10 minutes",
		"shows a setup code, once", "If the dashboard shows a sign-in error instead of a setup code", "restart it so it reads the current client secret",
		"check the host clock"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, r.stdout)
		}
	}
	// connect restarts nothing and the paste was read hidden.
	if !strings.Contains(h.prompts[0], "input hidden") {
		t.Errorf("prompt %q", h.prompts[0])
	}
	// Run again: nothing left to ask, no link, no request, no write.
	before, requests := h.snapshot(), len(h.f.Requests())
	r = h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 || linkRE.MatchString(r.stdout) || !strings.Contains(r.stdout, "nothing to do") {
		t.Errorf("second connect: %d\n%s", r.code, r.stdout)
	}
	if h.snapshot() != before || len(h.f.Requests()) != requests {
		t.Error("the second connect changed something or called Discord")
	}
}

func TestConnectFallsBackToASecondLinkForTheWebhook(t *testing.T) {
	h := connected(t)
	h.f.CombinedWebhook = false
	h.approve()
	h.approve()
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	links := linkRE.FindAllString(r.stdout, -1)
	if len(links) != 2 || linkScopes(t, links[0]) != "identify webhook.incoming" || linkScopes(t, links[1]) != "webhook.incoming" {
		t.Fatalf("links %q", links)
	}
	if h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID") != h.f.UserID || len(h.f.Webhooks()) != 1 {
		t.Errorf("owner %q, webhooks %d", h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID"), len(h.f.Webhooks()))
	}
	checkSecretFile(t, h, "secrets/app/discord-webhook-url", h.f.Webhooks()[0].URL)
}

// An owner under the old name is not "no owner": connect asks for the rename instead of for
// another first owner.
func TestConnectStopsAtTheOldOwnerName(t *testing.T) {
	h := connected(t)
	renamed := strings.Replace(h.read("dashboard.env"), "BOOTSTRAP_OWNER_DISCORD_ID=", "BOOTSTRAP_DIRECTOR_DISCORD_ID=123456789012345699", 1)
	if err := os.WriteFile(filepath.Join(h.dir, "dashboard.env"), []byte(renamed), 0o600); err != nil {
		t.Fatal(err)
	}
	before, requests := h.snapshot(), len(h.f.Requests())
	for _, args := range [][]string{{"connect", "--deploy-dir", h.dir}, {"connect", "--deploy-dir", h.dir, "--dry-run"}} {
		r := h.run(args...)
		if r.code != 1 || !strings.Contains(r.stderr, "BOOTSTRAP_DIRECTOR_DISCORD_ID is now named BOOTSTRAP_OWNER_DISCORD_ID") {
			t.Errorf("%v: %d\n%s\n%s", args, r.code, r.stdout, r.stderr)
		}
	}
	if h.snapshot() != before || len(h.f.Requests()) != requests {
		t.Error("connect wrote something or called Discord")
	}
}

func TestConnectAsksOnlyForWhatIsMissing(t *testing.T) {
	h := connected(t)
	// The owner is already set (by `setup host --owner-discord-id`): only the webhook is asked for.
	if r := hostCmd(t, h.owner, "", "--deploy-dir", h.dir, "--yes", "--owner-discord-id", "123456789012345699"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	h.approve()
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if links := linkRE.FindAllString(r.stdout, -1); len(links) != 1 || linkScopes(t, links[0]) != "webhook.incoming" {
		t.Errorf("links %q", links)
	}
	if h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID") != "123456789012345699" {
		t.Error("the configured owner was replaced")
	}
	if !strings.Contains(r.stdout, "up -d --force-recreate dashboard backup") {
		t.Errorf("restart line:\n%s", r.stdout)
	}
}

func TestConnectRefusesAnotherStateAndAReusedCode(t *testing.T) {
	h := connected(t)
	h.f.CombinedWebhook = false
	var first string
	// Round one: a paste from another link (wrong state) is refused, then the right one.
	h.answers = append(h.answers, func(string) string {
		other, err := auth.MintSetupState(h.f.ClientSecret, h.now, nil)
		if err != nil {
			t.Fatal(err)
		}
		return other + ":abcdefghij0123456789"
	})
	h.answers = append(h.answers, func(printed string) string {
		code, state, err := h.f.Approve(lastLink(t, printed))
		if err != nil {
			t.Fatal(err)
		}
		first = code
		return state + ":" + code
	})
	// Round two: the first code again, under the new state, is refused without asking
	// Discord; then a code Discord already took (invalid_grant); then a fresh one.
	h.answers = append(h.answers, func(printed string) string {
		_, state, _ := h.f.Approve(lastLink(t, printed))
		return state + ":" + first
	})
	h.answers = append(h.answers, func(printed string) string {
		code, state, _ := h.f.Approve(lastLink(t, printed))
		h.f.Burn(code) // Discord already took it
		return state + ":" + code
	})
	h.approve()
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	for _, want := range []string{"not from a link above", "already used", "Discord refused that code"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.stderr)
		}
	}
	tokens := 0
	for _, req := range h.f.Requests() {
		if req == "POST /api/oauth2/token" {
			tokens++
		}
	}
	// credentials check (1, from connected) + round one + the refused code + the fresh one;
	// the wrong state and the locally reused code never reached Discord.
	if tokens != 4 {
		t.Errorf("%d token requests, want 4: %q", tokens, h.f.Requests())
	}
}

func TestConnectGivesUpAfterThreeBadPastesAndWritesNothing(t *testing.T) {
	h := connected(t)
	before := h.snapshot()
	// ~ is allowed in a code but never printed in a link, so the short one can't turn up there by chance.
	h.type_("garbage", "setup.short:~short~", "setup."+strings.Repeat("Z", 43)+":abcdefghij0123456789")
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 1 {
		t.Errorf("exit %d\n%s", r.code, r.stderr)
	}
	if h.snapshot() != before || len(h.f.Webhooks()) != 0 {
		t.Error("something was written")
	}
}

func TestConnectNeedsATerminalAndStoredCredentials(t *testing.T) {
	h := connected(t)
	h.tty = false
	if r := h.run("connect", "--deploy-dir", h.dir); r.code != 1 || !strings.Contains(r.stderr, "terminal") {
		t.Errorf("no terminal: %d %s", r.code, r.stderr)
	}
	fresh := newDiscordHarness(t)
	fresh.tty = true
	if r := fresh.run("connect", "--deploy-dir", fresh.dir); r.code != 1 || !strings.Contains(r.stderr, "scripts/setup discord") {
		t.Errorf("no credentials: %d %s", r.code, r.stderr)
	}
	if n := len(fresh.f.Requests()); n != 0 {
		t.Errorf("%d requests", n)
	}
}

func TestConnectDryRunReadsOnly(t *testing.T) {
	h := connected(t)
	before, requests := h.snapshot(), len(h.f.Requests())
	r := h.run("connect", "--deploy-dir", h.dir, "--dry-run")
	if r.code != 0 || !strings.Contains(r.stdout, "identify webhook.incoming") || linkRE.MatchString(r.stdout) {
		t.Errorf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if h.snapshot() != before || len(h.f.Requests()) != requests || len(h.prompts) != 0 {
		t.Error("the dry run wrote, called Discord or asked")
	}
}

// Review F-2: the account that approved the link becomes owner only after a typed "yes".
func TestConnectAsksBeforeMakingTheOwner(t *testing.T) {
	for name, tc := range map[string]struct {
		stdin  string
		ttyFor int
	}{
		"answered no":           {"no\n", 0},
		"answered y":            {"y\n", 0},
		"nothing typed":         {"", 0},
		"no terminal to ask on": {"yes\n", 1}, // the terminal is gone by the question
	} {
		t.Run(name, func(t *testing.T) {
			h := connected(t)
			h.stdin, h.ttyFor = tc.stdin, tc.ttyFor
			h.approve()
			r := h.run("connect", "--deploy-dir", h.dir)
			if r.code != 0 {
				t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
			}
			if got := h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID"); got != "" {
				t.Errorf("owner written: %q", got)
			}
			if !strings.Contains(r.stdout, "  ID:       "+h.f.UserID+"\n") || !strings.Contains(strings.ToLower(r.stdout), "no owner was written") {
				t.Errorf("output:\n%s", r.stdout)
			}
			// The webhook Discord made is written anyway.
			checkSecretFile(t, h, "secrets/app/discord-webhook-url", h.f.Webhooks()[0].URL)
		})
	}
}

// Review F-1: the link expires with its state; a slow admin gets a new one.
func TestConnectMakesANewLinkWhenTheFirstExpires(t *testing.T) {
	h := connected(t)
	h.answers = append(h.answers, func(printed string) string {
		code, state, err := h.f.Approve(lastLink(t, printed))
		if err != nil {
			t.Fatal(err)
		}
		h.now = h.now.Add(auth.SetupStateTTL) // the admin took ten minutes
		return state + ":" + code
	})
	h.approve()
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	links := linkRE.FindAllString(r.stdout, -1)
	if len(links) != 2 || !strings.Contains(r.stdout, "That link has expired") || !strings.Contains(r.stderr, "after its link expired") {
		t.Fatalf("links %d\n%s\n%s", len(links), r.stdout, r.stderr)
	}
	// Each link's state is one the dashboard verifies with the client secret, at the time
	// it was printed.
	u0, _ := url.Parse(links[0])
	u1, _ := url.Parse(links[1])
	if !auth.VerifySetupState(h.f.ClientSecret, u1.Query().Get("state"), h.now) || auth.VerifySetupState(h.f.ClientSecret, u0.Query().Get("state"), h.now) {
		t.Error("the new link's state does not verify now, or the old one still does")
	}
	if h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID") != h.f.UserID {
		t.Error("owner not written")
	}
}

// withAppWebhook gives the install an owner and the app webhook, but no backup copy.
func withAppWebhook(t *testing.T, h *discordHarness) string {
	t.Helper()
	if r := hostCmd(t, h.owner, "", "--deploy-dir", h.dir, "--yes", "--owner-discord-id", "123456789012345699"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	value := "https://discord.com/api/webhooks/200000000000000077/" + strings.Repeat("Wh", 20)
	if r := hostCmd(t, h.owner, `{"discord-webhook-url":"`+value+`"}`, "--deploy-dir", h.dir, "--yes", "--secrets-stdin"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	h.pasted = append(h.pasted, value)
	return value
}

// Review F-8: an install with the app webhook but no backup copy gets the copy, from the
// app's file, without Discord.
func TestConnectCopiesTheWebhookForTheBackupService(t *testing.T) {
	h := connected(t)
	h.tty = false // no terminal needed: nothing is asked
	value := withAppWebhook(t, h)
	requests := len(h.f.Requests())
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 || !strings.Contains(r.stdout, "copying it from secrets/app/discord-webhook-url") || !strings.Contains(r.stdout, "up -d --force-recreate backup") {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	checkSecretFile(t, h, "secrets/backup/discord-webhook-url", value)
	if h.env("backup.env", "DISCORD_WEBHOOK_URL_FILE") != "/run/secrets/backup/discord-webhook-url" {
		t.Error("backup.env key not set")
	}
	if len(h.f.Requests()) != requests {
		t.Error("Discord was called")
	}
	before := h.snapshot()
	if r := h.run("connect", "--deploy-dir", h.dir); r.code != 0 || !strings.Contains(r.stdout, "nothing to do") || h.snapshot() != before {
		t.Errorf("second run: %d\n%s", r.code, r.stdout)
	}
}

// Review F-7 (M9): a webhook file the admin keeps elsewhere is left alone.
func TestConnectLeavesAWebhookKeptElsewhere(t *testing.T) {
	h := connected(t)
	raw := h.read("backup.env") + "DISCORD_WEBHOOK_URL_FILE=/run/secrets/backup/my-own-hook\n"
	if err := os.WriteFile(filepath.Join(h.dir, "backup.env"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	h.approve()
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Lstat(filepath.Join(h.dir, "secrets/backup/discord-webhook-url")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("wrote a backup webhook file the admin keeps elsewhere")
	}
	if h.read("backup.env") != raw || !strings.Contains(r.stdout, "keeps its own webhook file") {
		t.Errorf("backup.env changed or not reported:\n%s", r.stdout)
	}
	checkSecretFile(t, h, "secrets/app/discord-webhook-url", h.f.Webhooks()[0].URL)
}

// Review F-7 (M10, M11): a malformed answer from Discord writes nothing of it.
func TestConnectRefusesMalformedAnswers(t *testing.T) {
	t.Run("user ID", func(t *testing.T) {
		h := connected(t)
		h.f.UserIDOverride = "12345"
		h.approve()
		r := h.run("connect", "--deploy-dir", h.dir)
		if r.code != 1 || h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID") != "" {
			t.Errorf("%d, owner %q\n%s", r.code, h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID"), r.stderr)
		}
		checkSecretFile(t, h, "secrets/app/discord-webhook-url", h.f.Webhooks()[0].URL) // kept: Discord made it
	})
	t.Run("webhook URL", func(t *testing.T) {
		h := connected(t)
		h.f.WebhookURLOverride = "https://attacker.example/api/webhooks/200000000000000077/" + strings.Repeat("x", 30)
		before := h.snapshot()
		h.approve()
		r := h.run("connect", "--deploy-dir", h.dir)
		if r.code != 1 || h.snapshot() != before || strings.Contains(r.stdout+r.stderr, "attacker.example") {
			t.Errorf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
		}
	})
}

// Review S-1: input already waiting on the terminal (a second pasted line) never answers
// the owner question. The flush comes before the question; the answer is read after it.
func TestConnectOwnerQuestionIgnoresInputQueuedBeforeIt(t *testing.T) {
	for name, tc := range map[string]struct {
		pending, typed string
		owner          bool
	}{
		"pasted yes, nothing typed": {"yes\n", "", false},
		"pasted yes, typed no":      {"yes\nyes\n", "no\n", false},
		"nothing pasted, typed yes": {"", "yes\n", true},
		"pasted no, typed yes":      {"no\n", "yes\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			h := connected(t)
			h.pending, h.stdin = tc.pending, tc.typed
			h.approve()
			if r := h.run("connect", "--deploy-dir", h.dir); r.code != 0 {
				t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
			}
			if got := h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID") != ""; got != tc.owner {
				t.Errorf("owner written %v, want %v", got, tc.owner)
			}
			if h.flushes != 1 || h.askedFirst {
				t.Errorf("flushes %d, question printed before the flush %v", h.flushes, h.askedFirst)
			}
		})
	}
	// If the pending input cannot be discarded, nobody is made owner.
	h := connected(t)
	h.flushedErr = errors.New("not a terminal")
	h.approve()
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 || h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID") != "" || !strings.Contains(r.stdout, "no owner was written") {
		t.Errorf("flush failure: %d, owner %q\n%s", r.code, h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID"), r.stdout)
	}
}

// Review S-2: Discord names lose control and format characters (terminal escapes, bidi
// overrides, zero-width characters) before they are printed or written, and the ID comes
// first, on its own line.
func TestConnectStripsControlAndFormatCharactersFromNames(t *testing.T) {
	h := connected(t)
	h.f.GlobalName = "\x1b[2JClub‮ nimdA​"
	h.f.Username = "ad⁦min\x07​"
	h.approve()
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	env := h.read("dashboard.env")
	for _, bad := range []string{"\x1b", "‮", "⁦", "​", "\x07"} {
		if strings.Contains(r.stdout, bad) || strings.Contains(r.stderr, bad) {
			t.Errorf("%q printed", bad)
		}
		if strings.Contains(env, bad) {
			t.Errorf("%q written to dashboard.env", bad)
		}
	}
	if got := h.env("dashboard.env", "BOOTSTRAP_OWNER_NAME"); got != "[2JClub nimdA" {
		t.Errorf("BOOTSTRAP_OWNER_NAME = %q", got)
	}
	i := strings.Index(r.stdout, "  ID:       "+h.f.UserID+"\n")
	j := strings.Index(r.stdout, "  Name:     [2JClub nimdA\n  Username: @admin\n")
	if i < 0 || j < 0 || i > j {
		t.Errorf("the ID is not on its own line before the names:\n%s", r.stdout)
	}
}

// Fix round 2: the dashboard shows each link's code once, so a failed paste gets a new
// link; a code from an earlier link that is still fresh is taken too.
func TestConnectPrintsANewLinkAfterAFailedPaste(t *testing.T) {
	h := connected(t)
	var first string
	h.answers = append(h.answers, func(printed string) string {
		first = lastLink(t, printed)
		return "garbage"
	})
	h.answers = append(h.answers, func(string) string {
		code, state, err := h.f.Approve(first) // the earlier link, still fresh
		if err != nil {
			t.Fatal(err)
		}
		return state + ":" + code
	})
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	links := linkRE.FindAllString(r.stdout, -1)
	if len(links) != 2 || links[0] == links[1] || !strings.Contains(r.stdout, "Here is a new link (the dashboard shows each setup code once)") ||
		!strings.Contains(r.stdout, "If you saw a sign-in error before you used the link yourself, someone else may have opened it. Tell the dashboard owner.") {
		t.Fatalf("links %d\n%s", len(links), r.stdout)
	}
	if h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID") != h.f.UserID {
		t.Error("the code from the earlier link was not taken")
	}
}

// Review S-4: with the app webhook present and the backup's kept elsewhere, nothing is
// copied for the backup service.
func TestConnectCopiesNoBackupWebhookKeptElsewhere(t *testing.T) {
	h := connected(t)
	h.tty = false
	withAppWebhook(t, h)
	raw := h.read("backup.env") + "DISCORD_WEBHOOK_URL_FILE=/run/secrets/backup/my-own-hook\n"
	if err := os.WriteFile(filepath.Join(h.dir, "backup.env"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	before := h.snapshot()
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 || !strings.Contains(r.stdout, "nothing to do") || strings.Contains(r.stdout, "copying") {
		t.Errorf("%d\n%s", r.code, r.stdout)
	}
	if h.snapshot() != before {
		t.Error("files changed")
	}
	if _, err := os.Lstat(filepath.Join(h.dir, "secrets/backup/discord-webhook-url")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a backup webhook file was written")
	}
}

// Stopping at the owner question loses nothing: the webhook Discord made is already kept.
func TestConnectWritesTheWebhookBeforeTheOwnerQuestion(t *testing.T) {
	h := connected(t)
	h.onFlush = func() {
		for _, rel := range []string{"secrets/app/discord-webhook-url", "secrets/backup/discord-webhook-url"} {
			checkSecretFile(t, h, rel, h.f.Webhooks()[0].URL)
		}
		if h.env("dashboard.env", "DISCORD_WEBHOOK_URL_FILE") == "" || h.env("backup.env", "DISCORD_WEBHOOK_URL_FILE") == "" {
			t.Error("the env files do not name the webhook files yet")
		}
	}
	h.approve()
	if r := h.run("connect", "--deploy-dir", h.dir); r.code != 0 || h.flushes != 1 {
		t.Fatalf("%d, %d questions\n%s\n%s", r.code, h.flushes, r.stdout, r.stderr)
	}
}

// A display name no env file can hold is left out; the owner and the webhook are kept.
func TestConnectLeavesOutANameAnEnvFileCannotHold(t *testing.T) {
	h := connected(t)
	h.f.GlobalName = "Sam's #1"
	h.approve()
	r := h.run("connect", "--deploy-dir", h.dir)
	if r.code != 0 || !strings.Contains(r.stdout, "BOOTSTRAP_OWNER_NAME is left out") {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if id, name := h.env("dashboard.env", "BOOTSTRAP_OWNER_DISCORD_ID"), h.env("dashboard.env", "BOOTSTRAP_OWNER_NAME"); id != h.f.UserID || name != "" {
		t.Errorf("owner ID %q, name %q", id, name)
	}
	checkSecretFile(t, h, "secrets/app/discord-webhook-url", h.f.Webhooks()[0].URL)
	checkSecretFile(t, h, "secrets/backup/discord-webhook-url", h.f.Webhooks()[0].URL)
}

// A stored bot token wins over a given one, so a refused one needs host --rotate.
func TestDiscordRefusedStoredBotTokenSaysHowToReplaceIt(t *testing.T) {
	h := connected(t)
	h.f.BotToken += "x" // reset in the Developer Portal
	r := h.run(append([]string{"--deploy-dir", h.dir, "--yes"}, h.credentials()...)...)
	if r.code != 1 || !strings.Contains(r.stderr, "scripts/setup host --yes --rotate discord-bot-token --secret discord-bot-token=FILE") {
		t.Errorf("%d\n%s", r.code, r.stderr)
	}
}
