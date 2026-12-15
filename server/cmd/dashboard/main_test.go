package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/api"
	"officerdashboard/internal/store"
	"officerdashboard/internal/store/storetest"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestSettingsFromEnvAndFlags(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	s, err := loadSettings(fs, nil, env(map[string]string{"ADDR": ":9000", "DB_PATH": "/tmp/x.db", "DEV_AUTH": "1", "DRIVE_ROOT_FOLDER_ID": "root", "ORG_CALENDAR_PERSONAL_MODE": "1"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.Addr != ":9000" || !s.OrgCalendarPersonalMode || s.DBPath != "/tmp/x.db" || !s.DevAuth || s.DriveRoot != "root" || s.AppURL != "http://localhost:9000" || s.StaticFallback != "404.html" || s.StaticFallbackStatus != 404 {
		t.Errorf("settings %+v", s)
	}
	fs = flag.NewFlagSet("t", flag.ContinueOnError)
	s, _ = loadSettings(fs, []string{"-addr", ":1234", "-app-url", "https://officers.example/"}, env(nil))
	if s.Addr != ":1234" || s.OrgCalendarPersonalMode || s.AppURL != "https://officers.example" || s.DBPath != "./data/dashboard.db" {
		t.Errorf("defaults/flags %+v", s)
	}
	fs = flag.NewFlagSet("t", flag.ContinueOnError)
	if s, _ = loadSettings(fs, nil, env(nil)); s.Addr != "127.0.0.1:8090" {
		t.Errorf("default addr %q", s.Addr)
	}
}

func TestSeedMigrateAndServeWiring(t *testing.T) {
	dir := t.TempDir()
	e := env(map[string]string{"DB_PATH": filepath.Join(dir, "d", "dash.db"), "RECEIPTS_DIR": filepath.Join(dir, "r")})
	var out, errb bytes.Buffer
	if testDBCommand == "seed" {
		if code := run([]string{"seed", "-reset"}, e, &out, &errb); code != 0 {
			t.Fatalf("seed → %d %s", code, errb.String())
		}
		if !strings.Contains(out.String(), "6 users, 6 events, 6 requests, 18 journal lines (FY2027)") {
			t.Errorf("seed output %q", out.String())
		}
	}
	out.Reset()
	if code := run([]string{"migrate"}, e, &out, &errb); code != 0 || !strings.Contains(out.String(), fmt.Sprintf("%d migrations applied", store.MigrationCount())) {
		t.Errorf("migrate → %d %q", code, out.String())
	}
	out.Reset()
	if code := run([]string{"version"}, e, &out, &errb); code != 0 || strings.TrimSpace(out.String()) != version {
		t.Errorf("version → %q", out.String())
	}
	if code := run([]string{"bogus"}, e, &out, &errb); code != 2 {
		t.Errorf("unknown command → %d", code)
	}

	// The handler built from settings serves the API and the static directory.
	site := filepath.Join(dir, "site")
	_ = os.MkdirAll(site, 0o755)
	_ = os.WriteFile(filepath.Join(site, "index.html"), []byte("<h1>hi</h1>"), 0o644)
	_ = os.WriteFile(filepath.Join(site, "404.html"), []byte("<h1>gone</h1>"), 0o644)
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	s, _ := loadSettings(fs, []string{"-static", site}, e)
	db, err := openDB(s.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv, err := buildServer(s, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	for path, want := range map[string]int{"/": 200, "/api/health": 200, "/missing": 404, "/api/me": 401, "/auth/login": 503} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("GET %s → %d want %d (%s)", path, rec.Code, want, rec.Body.String())
		}
	}
}

func TestColdStartIsFast(t *testing.T) {
	dir := t.TempDir()
	e := env(map[string]string{"DB_PATH": filepath.Join(dir, "dash.db")})
	var out, errb bytes.Buffer
	if run([]string{testDBCommand}, e, &out, &errb) != 0 {
		t.Fatal(errb.String())
	}
	start := time.Now()
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	s, _ := loadSettings(fs, nil, e)
	db, err := openDB(s.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := buildServer(s, db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 300*time.Millisecond {
		t.Errorf("open + migrate-check + wire took %s, budget 300ms", d)
	}
}

func TestHealthcheckCommand(t *testing.T) {
	dir := t.TempDir()
	e := env(map[string]string{"DB_PATH": filepath.Join(dir, "dash.db"), "RECEIPTS_DIR": filepath.Join(dir, "r")})
	var out, errb bytes.Buffer
	if run([]string{testDBCommand}, e, &out, &errb) != 0 {
		t.Fatal(errb.String())
	}
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	s, _ := loadSettings(fs, nil, e)
	db, err := openDB(s.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv, err := buildServer(s, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	addr := strings.TrimPrefix(ts.URL, "http://")
	if code := run([]string{"healthcheck", "-addr", addr}, e, &out, &errb); code != 0 {
		t.Errorf("healthy server → %d %s", code, errb.String())
	}
	ts.Close()
	errb.Reset()
	if code := run([]string{"healthcheck", "-addr", addr}, e, &out, &errb); code != 1 {
		t.Errorf("a dead server should fail the check, got %d", code)
	}
}

// #4: production must be https, or the Secure flag, __Host- prefix and HSTS silently vanish.
func TestAppURLMustBeHTTPSExceptOnLocalhost(t *testing.T) {
	ok := []string{"https://officers.cseed.co", "http://localhost:8090", "http://127.0.0.1:9000", "http://[::1]:8090", "http://localhost"}
	bad := []string{"http://officers.cseed.co", "http://192.168.1.20:8090", "ftp://x", "officers.cseed.co", "http://localhost.evil.example"}
	for _, u := range ok {
		if err := validateAppURL(u); err != nil {
			t.Errorf("%s should be allowed: %v", u, err)
		}
	}
	for _, u := range bad {
		if err := validateAppURL(u); err == nil {
			t.Errorf("%s should be refused", u)
		}
	}
	var out, errb bytes.Buffer
	e := env(map[string]string{"DB_PATH": filepath.Join(t.TempDir(), "d.db"), "APP_URL": "http://officers.cseed.co", "ADDR": "127.0.0.1:0"})
	if code := run([]string{"serve"}, e, &out, &errb); code != 1 || !strings.Contains(errb.String(), "https") {
		t.Errorf("serve with an http APP_URL → %d %s", code, errb.String())
	}
}

// DEV_AUTH / DEV_AUTH_KEY from the environment: the release build ignores both (no route,
// no panel probe); the dev build requires the key. The key never reaches the log.
func TestDevAuthKeyWiring(t *testing.T) {
	const key = "wiring-key-0123456789abcdef"
	dir := t.TempDir()
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	s, _ := loadSettings(fs, nil, env(map[string]string{"DB_PATH": filepath.Join(dir, "dash.db"), "DEV_AUTH": "1", "DEV_AUTH_KEY": key}))
	if s.DevAuthKey != key {
		t.Fatalf("DEV_AUTH_KEY not read: %+v", s.DevAuthKey)
	}
	db, err := openDB(s.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var logs bytes.Buffer
	srv, err := buildServer(s, db, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	get := func(path string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code
	}
	want := map[string]int{"/auth/dev?as=director": 404, "/auth/dev/info": 404, "/auth/dev?as=director&key=" + key: 404}
	if api.DevBuild {
		want = map[string]int{"/auth/dev?as=director": 404, "/auth/dev/info": 200, "/auth/dev?as=director&key=" + key: 200}
	}
	for p, code := range want {
		if got := get(p); got != code {
			t.Errorf("DevBuild=%v GET %s → %d want %d", api.DevBuild, p, got, code)
		}
	}
	if strings.Contains(logs.String(), key) {
		t.Errorf("the dev key was logged: %s", logs.String())
	}
}

// CLOUDFLARE_API_URL decides where the Cloudflare token goes, so only a dev build follows it.
func TestCloudflareAPIURLOnlyInADevBuild(t *testing.T) {
	const elsewhere = "http://127.0.0.1:1/elsewhere"
	s, err := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, env(map[string]string{"CLOUDFLARE_API_URL": elsewhere, "CLOUDFLARE_API_TOKEN": "made-up-token"}))
	if err != nil || s.CloudflareURL != elsewhere {
		t.Fatalf("CLOUDFLARE_API_URL not read: %q %v", s.CloudflareURL, err)
	}
	want := "https://api.cloudflare.com/client/v4"
	if api.DevBuild {
		want = elsewhere
	}
	if got := cloudflareClient(s, slog.New(slog.NewTextHandler(io.Discard, nil))).BaseURL; got != want {
		t.Errorf("DevBuild=%v: the token goes to %s, want %s", api.DevBuild, got, want)
	}
}

// A server reachable beyond this machine must know its public origin, and a dev build that
// serves the keyless-or-weak dev login there refuses to start.
func TestExposureChecks(t *testing.T) {
	load := func(m map[string]string) settings {
		t.Helper()
		s, err := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, env(m))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	strong := "0123456789abcdef0123"
	cases := []struct {
		name     string
		env      map[string]string
		devBuild bool
		wantErr  string
	}{
		{"default listens on loopback", nil, false, ""},
		{"loopback without APP_URL", map[string]string{"ADDR": "127.0.0.1:9000"}, false, ""},
		{"all interfaces without APP_URL", map[string]string{"ADDR": ":9000"}, false, "APP_URL"},
		{"public address without APP_URL", map[string]string{"ADDR": "10.0.0.5:9000"}, false, "APP_URL"},
		{"all interfaces with APP_URL", map[string]string{"ADDR": ":9000", "APP_URL": "https://dash.example.org"}, false, ""},
		{"dev login on localhost, no key", map[string]string{"DEV_AUTH": "1"}, true, ""},
		{"dev login public, no key", map[string]string{"DEV_AUTH": "1", "ADDR": ":9000", "APP_URL": "https://test.example.org"}, true, "DEV_AUTH_KEY"},
		{"dev login public, short key", map[string]string{"DEV_AUTH": "1", "DEV_AUTH_KEY": "short", "ADDR": ":9000", "APP_URL": "https://test.example.org"}, true, "DEV_AUTH_KEY"},
		{"dev login on all interfaces, localhost APP_URL, no key", map[string]string{"DEV_AUTH": "1", "ADDR": ":9000", "APP_URL": "http://localhost:9000"}, true, "DEV_AUTH_KEY"},
		{"dev login on all interfaces, localhost APP_URL, strong key", map[string]string{"DEV_AUTH": "1", "DEV_AUTH_KEY": strong, "ADDR": ":9000", "APP_URL": "http://localhost:9000"}, true, ""},
		{"dev login public, strong key", map[string]string{"DEV_AUTH": "1", "DEV_AUTH_KEY": strong, "ADDR": ":9000", "APP_URL": "https://test.example.org"}, true, ""},
		{"release build ignores DEV_AUTH", map[string]string{"DEV_AUTH": "1", "ADDR": ":9000", "APP_URL": "https://dash.example.org"}, false, ""},
	}
	for _, c := range cases {
		err := checkExposure(load(c.env), c.devBuild)
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", c.name, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%s: error %v, want one naming %s", c.name, err, c.wantErr)
		}
	}
}

// TRUSTED_PROXIES is read from the environment; a malformed entry stops startup.
func TestTrustedProxiesSetting(t *testing.T) {
	dir := t.TempDir()
	build := func(v string) error {
		s, _ := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, env(map[string]string{"DB_PATH": filepath.Join(dir, "d.db"), "TRUSTED_PROXIES": v}))
		if s.TrustedProxies != v {
			t.Fatalf("TRUSTED_PROXIES not read: %q", s.TrustedProxies)
		}
		db, err := openDB(s.DBPath)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		_, err = buildServer(s, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
		return err
	}
	if err := build("172.18.0.0/16, 10.0.0.7, ::1"); err != nil {
		t.Errorf("valid list refused: %v", err)
	}
	if err := build("172.18.0.0/16, proxy.local"); err == nil || !strings.Contains(err.Error(), "TRUSTED_PROXIES") {
		t.Errorf("malformed list → %v", err)
	}
}

// M-021: the service manager's stop timeout must exceed the server's own shutdown budget,
// with room for db.Close (systemd) and Litestream's final flush (compose).
func TestStopTimeoutsExceedShutdownBudget(t *testing.T) {
	read := func(path, key string) time.Duration {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if v, ok := strings.CutPrefix(line, key); ok {
				d, err := time.ParseDuration(strings.TrimSpace(strings.TrimLeft(v, "=:")))
				if err != nil {
					t.Fatalf("%s %s: %v", path, key, err)
				}
				return d
			}
		}
		t.Fatalf("%s has no %s", path, key)
		return 0
	}
	if d := read("../../deploy/dashboard.service", "TimeoutStopSec"); d < ShutdownBudget+10*time.Second {
		t.Errorf("TimeoutStopSec %s leaves under 10 s past the %s shutdown budget", d, ShutdownBudget)
	}
	if d := read("../../deploy/compose.cloudflare.yml", "stop_grace_period"); d < ShutdownBudget+20*time.Second {
		t.Errorf("stop_grace_period %s leaves under 20 s past the %s shutdown budget for Litestream", d, ShutdownBudget)
	}
}

// M-060: `seed` refuses a database that already has real data (here, the owner serve
// provisions), and a release build refuses `seed -reset` on an existing file, unless -force.
func TestSeedRefusesALiveDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.db")
	e := env(map[string]string{"DB_PATH": path})
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.BootstrapOwner(context.Background(), "200000000000000042", "Real Owner", time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	db.Close()
	var out, errb bytes.Buffer
	if code := run([]string{"seed"}, e, &out, &errb); code == 0 {
		t.Fatalf("seed on a live database succeeded: %s", out.String())
	}
	check, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	var periods, sample int
	_ = check.R.QueryRow(`SELECT count(*) FROM fiscal_periods WHERE id = 'period-2026-07'`).Scan(&periods)
	_ = check.R.QueryRow(`SELECT count(*) FROM users WHERE id = 'user-leadership'`).Scan(&sample)
	check.Close()
	if periods != 0 || sample != 0 {
		t.Fatalf("refused seed still wrote: periods=%d sample users=%d", periods, sample)
	}
	errb.Reset()
	code := run([]string{"seed", "-reset"}, e, &out, &errb)
	_, statErr := os.Stat(path)
	if api.DevBuild && testDBCommand == "seed" {
		if code != 0 {
			t.Fatalf("dev build seed -reset → %d %s", code, errb.String())
		}
	} else if code == 0 || statErr != nil {
		t.Fatalf("release build seed -reset → %d (file kept: %v)", code, statErr == nil)
	}
	if code := run([]string{"seed", "-reset", "-force"}, e, &out, &errb); (code == 0) != (testDBCommand == "seed") {
		t.Fatalf("seed -reset -force has wrong availability → %d %s", code, errb.String())
	}
}

func TestServeLogsAbsoluteDatabasePath(t *testing.T) {
	// Stop before opening a database, but after startup resolves its path.
	var out, errb bytes.Buffer
	code := run([]string{"serve", "-db", "./data/dashboard.db", "-app-url", "http://invalid.example.org"}, env(nil), &out, &errb)
	want, err := filepath.Abs("./data/dashboard.db")
	if err != nil {
		t.Fatal(err)
	}
	if code != 1 || !strings.Contains(errb.String(), "database path") || (!strings.Contains(errb.String(), want) && !strings.Contains(errb.String(), strconv.Quote(want))) {
		t.Fatalf("startup did not log absolute database path %q: %s", want, errb.String())
	}
}

func TestVerifyDiscordFromProductionFileSettings(t *testing.T) {
	var payloads []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/private-hook" || r.URL.Query().Get("wait") != "true" {
			t.Error("unexpected delivery request")
		}
		b, _ := io.ReadAll(r.Body)
		payloads = append(payloads, string(b))
		fmt.Fprint(w, `{"id":"123"}`)
	}))
	defer hook.Close()
	path := filepath.Join(t.TempDir(), "webhook")
	if err := os.WriteFile(path, []byte(hook.URL+"/private-hook"), 0600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	if run([]string{"verify-discord"}, env(map[string]string{"DISCORD_WEBHOOK_URL_FILE": path}), io.Discard, &logs) != 0 {
		t.Fatal("verification failed")
	}
	if len(payloads) != 2 || !strings.Contains(payloads[0], `"embeds"`) || !strings.Contains(payloads[1], `"content"`) {
		t.Fatal("missing purchase or operations test message")
	}
	if strings.Contains(logs.String(), "private-hook") {
		t.Fatal("logged webhook path")
	}
}

func TestDiscordDeliveryChecksRespectBothHostSwitches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard.db")
	db, err := storetest.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sent := 0
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent++
		fmt.Fprint(w, `{"id":"receipt"}`)
	}))
	defer hook.Close()
	set := func(id string, enabled bool) {
		t.Helper()
		if err := db.Write(context.Background(), func(q *store.Queries) error { return q.SetDiscordMessage(context.Background(), id, enabled) }); err != nil {
			t.Fatal(err)
		}
	}
	set("host.test.purchase", false)
	set("host.test.ops", false)
	config := env(map[string]string{"DB_PATH": path, "DISCORD_WEBHOOK_URL": hook.URL})
	if run([]string{"verify-discord"}, config, io.Discard, io.Discard) != 0 || sent != 0 {
		t.Fatal("muted tests sent")
	}
	set("host.test.ops", true)
	if run([]string{"verify-discord"}, config, io.Discard, io.Discard) != 0 || sent != 1 {
		t.Fatal("ops test switch did not apply independently")
	}
}
