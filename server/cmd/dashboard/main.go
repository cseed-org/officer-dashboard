// Command dashboard is the CSEED officer dashboard server: the JSON API, the Discord sign-in
// and the static front end in one binary, backed by one SQLite file.
//
//	dashboard [serve]      run the server (default)
//	dashboard seed [-reset] load the sample data (FY2027), optionally into a fresh database
//	dashboard migrate      apply pending migrations and exit
//	dashboard healthcheck  exit 0 if the local server answers /api/health (container HEALTHCHECK)
//	dashboard mcp-check [-register] <public url>
//	                       check from outside that agents can reach /mcp (Cloudflare Tunnel + Access);
//	                       with CF_ACCESS_CLIENT_ID/_SECRET set, also that service calls pass Access
//	dashboard drive-backup list|restore
//	                       list or fetch the encrypted snapshots uploaded to Google Drive
//	                       (ciphertext; decryption happens offline with the age identity)
//	dashboard setup --dry-run
//	                       read the Cloudflare account and print what the install still needs
//	                       (read-only; the token comes from CLOUDFLARE_SETUP_TOKEN_FILE or a prompt)
//	dashboard setup host [--dry-run|--yes]
//	                       plan the deployment's env and secret files; write them only with --yes
//	                       (scripts/setup runs it from the pinned image)
//	dashboard access-sync plan|check
//	                       print what the Cloudflare Access sync would change (GET requests only), or
//	                       check its token, group and revoke permission (CLOUDFLARE_ACCESS_SYNC_*)
//	dashboard version
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"officerdashboard/internal/accesssync"
	"officerdashboard/internal/api"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/calendar"
	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/drivebackup"
	"officerdashboard/internal/driveexport"
	"officerdashboard/internal/files"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/mcpcheck"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/purchases"
	"officerdashboard/internal/setup"
	"officerdashboard/internal/store"
	"officerdashboard/internal/web"
)

// version is stamped by the build: -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() { os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr)) }

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "setup" {
		// Before fileSettings: setup runs while *_FILE targets may not exist yet.
		setup.Version = version
		return setup.Main(args[1:], getenv, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "version" {
		fmt.Fprintln(stdout, version)
		return 0
	}
	resolved, warnings, err := resolveSettings(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "invalid application secret file configuration:", err)
		return 1
	}
	for _, w := range warnings {
		fmt.Fprintln(stderr, "warning:", w)
	}
	getenv = resolved
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	err = nil
	switch cmd {
	case "calendar-copy-check":
		err = calendarCopyCheckCmd(args, getenv, stdout, log)
	case "verify-discord":
		var s settings
		s, err = loadSettings(flag.NewFlagSet(cmd, flag.ContinueOnError), args, getenv)
		if err == nil {
			n, a := discordSenders(s, log)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			messages, err := store.ReadHostDiscordMessages(ctx, s.DBPath)
			cancel()
			if err != nil {
				fmt.Fprintln(stderr, "message settings could not be read; muted messages are tested too") // scripts/update relays this line
			}
			enabled := func(id string) bool { on, exists := messages[id]; return !exists || on }
			if err := notify.VerifyDelivery(context.Background(), n, a, s.AppURL, enabled); err != nil {
				// These delivery diagnostics contain only sender names and safe reasons.
				fmt.Fprintln(stderr, err)
				return 1
			}
		}
	case "serve":
		err = serve(args, getenv, log)
	case "seed":
		err = seedCmd(args, getenv, stdout, log)
	case "migrate":
		err = migrateCmd(args, getenv, stdout)
	case "accept-sealing-key":
		err = acceptSealingKeyCmd(args, getenv, stdout)
	case "provision-leadership":
		err = leadershipCmd(args, getenv, stdout)
	case "healthcheck":
		err = healthcheck(args, getenv)
	case "mcp-check":
		return mcpCheckCmd(args, getenv, stdout, stderr)
	case "drive-backup":
		err = driveBackupCmd(args, getenv, stdout)
	case "access-sync":
		return accessSyncCmd(args, getenv, stdout, stderr, accesssync.DefaultBaseURL)
	case "luma-check":
		return lumaCheckCmd(args, getenv, stdout, stderr, "")
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\nusage: dashboard [serve|seed|migrate|accept-sealing-key|provision-leadership|healthcheck|mcp-check|luma-check|drive-backup|access-sync|setup|verify-discord|version]\n", cmd)
		return 2
	}
	if err != nil {
		log.Error("fatal", "error", err)
		return 1
	}
	return 0
}

// settings is the process configuration: environment variables, overridable by flags.
type settings struct {
	Cloudflare                      cloudflare.Config
	CloudflareURL                   string // CLOUDFLARE_API_URL; only a dev build uses it
	Addr, DBPath, AppURL, StaticDir string
	SetupDocsURL                    string
	AppURLSet                       bool // APP_URL came from the environment or a flag
	StaticFallback                  string
	StaticFallbackStatus            int
	DiscordClientID, DiscordSecret  string
	BootstrapDirector               string
	BootstrapOwnerName              string
	WebhookURL                      string
	DiscordBotToken                 string
	SMTPHost, SMTPPort, SMTPUser    string
	SMTPPassword, SMTPFrom          string
	GoogleClientID, GoogleSecret    string
	// SealingKey is TOKEN_SEALING_KEY(_FILE), the key stored Google tokens are sealed with
	// (secrets/app/token-sealing-key, generated by `scripts/setup host`); nil when unset.
	SealingKey                       []byte
	ServiceAccountJSON, DriveRoot    string
	DriveQuotaBytes                  int64
	ReceiptsDir                      string
	OrgCalendarPushOff               bool // ORG_CALENDAR_PUSH=off
	OrgCalendarPersonalMode          bool // ORG_CALENDAR_PERSONAL_MODE=1
	LiveTypingOff                    bool // LIVE_TYPING=off
	DevAuth                          bool
	DevAuthKey                       string
	TolerancePercent, ToleranceCents string
	AccessTeam, AccessAudience       string
	AccessServiceAudience            string
	// AccessMode is CLOUDFLARE_ACCESS_MODE; enforce when unset. AccessModeErr is set when
	// the value is not one the dashboard accepts. Only serve refuses it (serve,
	// buildServer), so a typo there does not stop migrate, backups, restores or the other
	// subcommands that never check Access.
	AccessMode     cloudflare.AccessMode
	AccessModeErr  error
	TrustedProxies string // TRUSTED_PROXIES: CIDRs/IPs whose X-Forwarded-For is believed
	// ManagedDir is MANAGED_SECRETS_DIR, where keys saved in the dashboard live; Host holds
	// what the host sets for each of those keys, the value a removed key falls back to.
	ManagedDir string
	Host       map[string]string
}

func loadSettings(fs *flag.FlagSet, args []string, getenv func(string) string) (settings, error) {
	env := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	s := settings{Cloudflare: cloudflare.FromEnv(getenv)}
	s.CloudflareURL = env("CLOUDFLARE_API_URL", "")
	s.SetupDocsURL = env("SETUP_DOCS_URL", "")
	fs.StringVar(&s.Addr, "addr", env("ADDR", "127.0.0.1:8090"), "listen address (ADDR); bind beyond loopback only with APP_URL set")
	fs.StringVar(&s.DBPath, "db", env("DB_PATH", "./data/dashboard.db"), "SQLite file (DB_PATH)")
	fs.StringVar(&s.AppURL, "app-url", env("APP_URL", ""), "public origin, used for OAuth redirects and links (APP_URL)")
	fs.StringVar(&s.StaticDir, "static", env("STATIC_DIR", ""), "serve the front end from this directory instead of the embedded build (STATIC_DIR)")
	fs.StringVar(&s.StaticFallback, "static-fallback", env("STATIC_FALLBACK", "404.html"), "page for unknown paths, relative to the front-end root (STATIC_FALLBACK)")
	fs.IntVar(&s.StaticFallbackStatus, "static-fallback-status", atoiOr(env("STATIC_FALLBACK_STATUS", ""), 404), "status code of the fallback page (STATIC_FALLBACK_STATUS)")
	if err := fs.Parse(args); err != nil {
		return s, err
	}
	s.DiscordClientID, s.DiscordSecret = env("DISCORD_CLIENT_ID", ""), env("DISCORD_CLIENT_SECRET", "")
	s.BootstrapDirector = env("BOOTSTRAP_OWNER_DISCORD_ID", env("BOOTSTRAP_DIRECTOR_DISCORD_ID", ""))
	s.BootstrapOwnerName = env("BOOTSTRAP_OWNER_NAME", "")
	s.WebhookURL = env("DISCORD_WEBHOOK_URL", "")
	s.DiscordBotToken = env("DISCORD_BOT_TOKEN", "")
	s.SMTPHost, s.SMTPPort = env("SMTP_HOST", ""), env("SMTP_PORT", "587")
	s.SMTPUser, s.SMTPPassword, s.SMTPFrom = env("SMTP_USERNAME", ""), env("SMTP_PASSWORD", ""), env("SMTP_FROM", "")
	s.GoogleClientID, s.GoogleSecret = env("GOOGLE_OAUTH_CLIENT_ID", ""), env("GOOGLE_OAUTH_CLIENT_SECRET", "")
	if raw := env("TOKEN_SEALING_KEY", ""); raw != "" {
		key, err := calendar.ParseSealingKey(raw)
		if err != nil {
			return s, errors.New("TOKEN_SEALING_KEY_FILE: " + err.Error())
		}
		s.SealingKey = key
	}
	s.ServiceAccountJSON = env("GOOGLE_SERVICE_ACCOUNT_JSON", "")
	s.DriveRoot = env("DRIVE_ROOT_FOLDER_ID", env("GOOGLE_DRIVE_FOLDER_ID", ""))
	s.ReceiptsDir = env("RECEIPTS_DIR", "")
	s.OrgCalendarPushOff = strings.EqualFold(env("ORG_CALENDAR_PUSH", ""), "off")
	s.OrgCalendarPersonalMode = env("ORG_CALENDAR_PERSONAL_MODE", "") == "1"
	s.LiveTypingOff = strings.EqualFold(env("LIVE_TYPING", ""), "off")
	s.ManagedDir, s.Host = env(managed.EnvDir, ""), map[string]string{}
	for _, key := range managed.Keys() {
		if getenv(hostValuesKey) == "1" {
			s.Host[key] = strings.TrimSpace(getenv(hostValuePrefix + key))
		} else {
			s.Host[key] = env(key, "")
		}
	}
	if getenv(hostValuesKey) != "1" {
		s.Host[managed.DriveRootFolderID] = s.DriveRoot
	}
	if q := env("DRIVE_QUOTA_BYTES", ""); q != "" {
		n, err := strconv.ParseFloat(q, 64)
		if err != nil || n < 1e6 || n > 1e15 {
			return s, errors.New("DRIVE_QUOTA_BYTES must be a byte count such as 100e9")
		}
		s.DriveQuotaBytes = int64(n)
	}
	s.DevAuth = env("DEV_AUTH", "") == "1"
	s.DevAuthKey = env("DEV_AUTH_KEY", "")
	s.AccessTeam, s.AccessAudience = env("CLOUDFLARE_ACCESS_TEAM_DOMAIN", ""), env("CLOUDFLARE_ACCESS_AUD", "")
	s.AccessServiceAudience = env("CLOUDFLARE_ACCESS_SERVICE_AUD", "")
	s.AccessMode, s.AccessModeErr = cloudflare.ParseAccessMode(env(cloudflare.AccessModeEnv, ""))
	s.TrustedProxies = env("TRUSTED_PROXIES", "")
	s.TolerancePercent, s.ToleranceCents = env("AGENT_SETTLEMENT_TOLERANCE_PERCENT", ""), env("AGENT_SETTLEMENT_TOLERANCE_CENTS", "")
	s.AppURLSet = s.AppURL != ""
	if s.AppURL == "" {
		port := s.Addr
		if i := strings.LastIndex(port, ":"); i >= 0 {
			port = port[i+1:]
		}
		s.AppURL = "http://localhost:" + port
	}
	s.AppURL = strings.TrimRight(s.AppURL, "/")
	return s, nil
}

// logAccessMode states at startup what the dashboard does with Cloudflare Access
// assertions, so the log says which mode a restart came up in.
func logAccessMode(log *slog.Logger, s settings, access *api.AccessVerifier) {
	configured := s.AccessTeam != "" || s.AccessAudience != "" || s.AccessServiceAudience != ""
	switch mode := access.Mode(); {
	case mode == cloudflare.AccessEnforce:
		log.Info("Cloudflare Access verification on: requests without a valid assertion are refused", "mode", string(mode), "team", s.AccessTeam)
	case mode == cloudflare.AccessReport:
		log.Warn("Cloudflare Access verification in report mode: refusals are logged with mode=report but no request is refused", "mode", string(mode), "team", s.AccessTeam)
	case s.AccessMode == cloudflare.AccessOff && configured:
		log.Info("Cloudflare Access verification off: "+cloudflare.AccessModeEnv+"=off, so the team domain and audience settings are ignored", "mode", string(mode))
	default:
		log.Info("Cloudflare Access verification off: CLOUDFLARE_ACCESS_TEAM_DOMAIN, CLOUDFLARE_ACCESS_AUD and CLOUDFLARE_ACCESS_SERVICE_AUD are not set", "mode", string(mode))
	}
}

func atoiOr(s string, def int) int {
	var n int
	if _, err := fmt.Sscan(s, &n); err != nil || n == 0 {
		return def
	}
	return n
}

func openDB(path string) (*store.DB, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, err
		}
	}
	return store.Open(path)
}

// openExistingDB is openDB for a maintenance command: it never creates the database, because
// an empty one at the real path would pass the entrypoint's missing-database check.
func openExistingDB(path string) (*store.DB, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("there is no database at %s: check DB_PATH and that the data volume is mounted; nothing was created", path)
	} else if err != nil {
		return nil, err
	}
	return openDB(path)
}

func discordSenders(s settings, log *slog.Logger) (notify.Notifier, *notify.Alerter) {
	var n notify.Notifier
	if s.WebhookURL != "" {
		n = notify.NewDiscord(s.WebhookURL)
	} else {
		n = notify.Console{Log: log}
	}
	// Ops alerts (Drive full, Drive disconnected) go to the same webhook, or the log.
	return n, notify.NewAlerter(s.WebhookURL, log)
}

// cloudflareClient is where the Cloudflare token goes. Browser tests put a stand-in for D1 at
// CLOUDFLARE_API_URL; a release build never sends anything there.
func cloudflareClient(s settings, log *slog.Logger) *cloudflare.Client {
	c := cloudflare.New(s.Cloudflare)
	c.Log = log
	if api.DevBuild && s.CloudflareURL != "" {
		log.Warn("Cloudflare calls go to CLOUDFLARE_API_URL (dev build)", "url", s.CloudflareURL)
		c.BaseURL = s.CloudflareURL
	}
	return c
}

// buildServer wires configuration into an api.Server.
func buildServer(s settings, db *store.DB, log *slog.Logger) (*api.Server, error) {
	mismatch, err := db.BootstrapOwner(context.Background(), s.BootstrapDirector, s.BootstrapOwnerName, time.Now().UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("provision dashboard owner: %w", err)
	}
	if mismatch {
		log.Warn("bootstrap owner configuration ignored: ownership already belongs to another account")
	}

	var trusted []*net.IPNet // nil: loopback only
	if s.TrustedProxies != "" {
		var err error
		if trusted, err = api.ParseTrustedProxies(s.TrustedProxies); err != nil {
			return nil, err
		}
	}
	if s.AccessModeErr != nil {
		return nil, s.AccessModeErr
	}
	access, err := api.NewAccessVerifierMode(s.AccessMode, s.AccessTeam, s.AccessAudience, s.AccessServiceAudience)
	if err != nil {
		return nil, err
	}
	logAccessMode(log, s, access)
	cfClient := cloudflareClient(s, log)
	cfg := api.Config{
		Setup:          api.SetupConfig{BootstrapOwner: s.BootstrapDirector != "", DiscordWebhook: s.WebhookURL != "", DocsURL: s.SetupDocsURL},
		Access:         access,
		TrustedProxies: trusted,
		Cloudflare:     &cfsync.Service{Client: cfClient, DB: db, Log: log},
		DB:             db, Now: time.Now, AppURL: s.AppURL, Version: version, Log: log,
		Tolerance: purchases.ToleranceFromEnv(s.TolerancePercent, s.ToleranceCents),
		DevAuth:   s.DevAuth, DevAuthKey: s.DevAuthKey,
		OrgCalendarPushOff: s.OrgCalendarPushOff, OrgCalendarPersonalMode: s.OrgCalendarPersonalMode,
		LiveTypingOff: s.LiveTypingOff,
	}
	if s.DevAuth && !api.DevBuild {
		log.Warn("DEV_AUTH=1 is ignored: this binary was not built with -tags dev, so /auth/dev does not exist")
		cfg.DevAuth = false
	}
	if !api.DevBuild {
		cfg.DevAuthKey = ""
	}
	if cfg.DevAuth && cfg.DevAuthKey != "" && len(cfg.DevAuthKey) < minDevKeyLen {
		log.Warn("DEV_AUTH_KEY is shorter than 16 characters; use a long random value (e.g. openssl rand -hex 24)")
	}
	if s.DiscordClientID != "" && s.DiscordSecret != "" {
		cfg.Discord = auth.NewDiscord(s.DiscordClientID, s.DiscordSecret, s.AppURL+"/auth/callback")
	} else {
		log.Warn("Discord sign-in is not configured (DISCORD_CLIENT_ID / DISCORD_CLIENT_SECRET)")
	}
	cfg.Notifier, cfg.Alerts = discordSenders(s, log)
	cfg.DriveRootEnv, cfg.DriveQuotaBytes = s.DriveRoot, s.DriveQuotaBytes
	if s.DiscordBotToken != "" {
		cfg.DM = notify.NewDiscordBot(s.DiscordBotToken)
	} else {
		log.Warn("Discord invite DMs are not configured (DISCORD_BOT_TOKEN): invites are copy-link only")
	}
	if s.SMTPHost != "" && s.SMTPFrom != "" {
		cfg.Mailer = &calendar.SMTP{Host: s.SMTPHost, Port: s.SMTPPort, Username: s.SMTPUser, Password: s.SMTPPassword, Sender: s.SMTPFrom}
	} else {
		log.Warn(".ics calendar invites are not configured (SMTP_HOST / SMTP_FROM)")
	}
	if s.GoogleClientID != "" && s.GoogleSecret != "" {
		cfg.Google = calendar.NewGoogle(s.GoogleClientID, s.GoogleSecret, s.AppURL+"/auth/google/callback")
	} else {
		log.Warn("Google Calendar sync is not configured (GOOGLE_OAUTH_CLIENT_ID / GOOGLE_OAUTH_CLIENT_SECRET)")
	}
	// base is the store used when no service account is: local disk, or none. The server
	// keeps it so a service account saved or removed in Settings can switch at runtime.
	var base files.Store = files.Unavailable{}
	switch {
	case s.ReceiptsDir != "":
		base = files.Local{Root: s.ReceiptsDir}
	case cfg.DevAuth:
		base = files.Local{Root: filepath.Join(filepath.Dir(s.DBPath), "receipts")}
	}
	cfg.Files = base
	switch {
	case s.ServiceAccountJSON != "" && s.DriveRoot != "":
		d, err := files.NewDrive(s.ServiceAccountJSON, s.DriveRoot, nil)
		switch {
		case err == nil:
			cfg.Files = d
		case s.Host[managed.GoogleServiceAcct] != s.ServiceAccountJSON:
			// Saved from the dashboard: an owner replaces it there, so the server must start.
			log.Warn("the Google service account key saved in Settings cannot be parsed: replace it in Settings > Connections")
			cfg.Files = files.Unavailable{}
		default:
			return nil, err
		}
	case s.ServiceAccountJSON != "":
		log.Warn("GOOGLE_SERVICE_ACCOUNT_JSON_FILE is set without DRIVE_ROOT_FOLDER_ID: the service account is not used")
		cfg.Files = files.Unavailable{}
	case s.ReceiptsDir != "", cfg.DevAuth:
	case cfg.Google != nil:
		log.Info("file storage waits for an owner to connect Google Drive in Settings; uploads answer 503 until then")
	default:
		log.Warn("no file storage configured (connect Google Drive in Settings, which needs GOOGLE_OAUTH_CLIENT_ID; or RECEIPTS_DIR for local disk): uploads answer 503")
	}
	cfg.Connections = &api.Connections{Dir: managed.Dir{Path: s.ManagedDir}, Host: s.Host, BaseFiles: base}
	cfg.SealingKey = s.SealingKey
	if len(s.SealingKey) == 0 && s.ManagedDir != "" {
		log.Warn("no token sealing key (TOKEN_SEALING_KEY_FILE): the Google OAuth client cannot be changed in Settings > Connections until `scripts/setup host --yes` runs on the host")
	}
	if err := (managed.Dir{Path: s.ManagedDir}).Writable(); s.ManagedDir != "" && err != nil {
		log.Warn("keys cannot be saved in Settings > Connections: "+err.Error(), "dir", s.ManagedDir)
	}
	var root fs.FS
	switch {
	case s.StaticDir != "":
		root = os.DirFS(s.StaticDir)
	default:
		if e, ok := web.Embedded(); ok {
			root = e
		}
	}
	if root != nil {
		cfg.Static = web.Handler(root, web.Options{Fallback: s.StaticFallback, FallbackStatus: s.StaticFallbackStatus})
	} else {
		log.Warn("no front end to serve (set STATIC_DIR, or build with -tags embedweb)")
	}
	return api.New(cfg), nil
}

func serve(args []string, getenv func(string) string, log *slog.Logger) error {
	started := time.Now()
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	s, err := loadSettings(fs, args, getenv)
	if err != nil {
		return err
	}
	if s.AccessModeErr != nil {
		return s.AccessModeErr
	}
	s.DBPath, err = filepath.Abs(s.DBPath)
	if err != nil {
		return fmt.Errorf("resolve DB_PATH: %w", err)
	}
	log.Info("database path", "path", s.DBPath)
	if err := validateAppURL(s.AppURL); err != nil {
		return err
	}
	if err := checkExposure(s, api.DevBuild); err != nil {
		return err
	}
	accessCfg, accessOn, err := accessSyncSettings(getenv)
	if err != nil {
		return err
	}
	db, err := openDB(s.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	srv, err := buildServer(s, db, log)
	if err != nil {
		return err
	}
	// Before serving: check the token sealing key against the database, move rows still
	// sealed under the client secret to it, and bind grants to the client in effect.
	if err := srv.StartGoogle(context.Background()); err != nil {
		log.Error("stored Google tokens: " + err.Error())
	}
	if accessOn {
		// Off unless configured: without the three settings no Access code path exists.
		worker := accesssync.New(accessCfg, db, log, srv.Alerts())
		srv.SetAccessSync(worker)
		log.Info("Cloudflare Access sync is on", "group_id", accessCfg.GroupID)
	}
	httpSrv := &http.Server{
		Addr: s.Addr, Handler: api.AccessLog(srv.Handler(), log),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 60 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 2 * time.Minute,
		MaxHeaderBytes: 1 << 16,
	}
	// Live typing streams stay open until the tab closes; end them so Shutdown can finish.
	httpSrv.RegisterOnShutdown(srv.CloseLive)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// Resolve the server's current Drive each pass so Settings connections and
	// root changes take effect without restarting. Disconnected passes do no work.
	exportDone := make(chan struct{})
	var exportDeadline time.Time
	exporter := &driveexport.Service{DB: db, Drive: exportDriveResolver(srv.Drive), Alerts: srv.Alerts(), Log: log}
	go func() { defer close(exportDone); exporter.Hourly(ctx) }()
	defer func() {
		stop()
		if exportDeadline.IsZero() {
			exportDeadline = time.Now().Add(ShutdownBudget)
		}
		wait := time.NewTimer(max(0, time.Until(exportDeadline)))
		defer wait.Stop()
		select {
		case <-exportDone:
		case <-wait.C:
			log.Warn("Drive export still stopping")
		}
	}()
	go sessionJanitor(ctx, db, log)
	// Deliver calendar jobs a previous run left in the outbox, and retry failed
	// ones hourly.
	srv.StartOrgCalendar(ctx)
	srv.ResumeCalendar()
	go calendarRetry(ctx, srv)
	go srv.CloudflareDaily(ctx)
	srv.StartMemberUpkeep(ctx)
	srv.StartAccessSync(ctx)
	// Upload the sidecar's encrypted snapshots to Drive according to its outbox schedule.
	// The service resolves the current Drive each pass and idles while the outbox is
	// empty or Drive is not connected. Like the exporter, it stops within ShutdownBudget.
	backupDone := make(chan struct{})
	go func() {
		defer close(backupDone)
		(&drivebackup.Service{
			Drive:  func(ctx context.Context) (drivebackup.Store, error) { return srv.Drive(ctx) },
			Outbox: drivebackup.OutboxDir(s.DBPath),
			Schedule: func(ctx context.Context) (backupcadence.Drive, error) {
				s, err := db.Read().BackupSettings(ctx)
				return s.DriveSchedule, err
			},
			Alert: func(ctx context.Context, key, msg string) { srv.Alerts().Alert(ctx, key, msg) },
			Log:   log,
		}).Hourly(ctx)
	}()
	defer func() {
		stop()
		deadline := exportDeadline
		if deadline.IsZero() {
			deadline = time.Now().Add(ShutdownBudget)
		}
		wait := time.NewTimer(max(0, time.Until(deadline)))
		defer wait.Stop()
		select {
		case <-backupDone:
		case <-wait.C:
			log.Warn("Drive backup uploader still stopping")
		}
	}()
	go srv.DriveQuotaDaily(ctx)
	srv.StartLuma(ctx)
	errc := make(chan error, 1)
	go func() { errc <- httpSrv.ListenAndServe() }()
	log.Info("listening", "addr", s.Addr, "db", s.DBPath, "app_url", s.AppURL, "version", version, "dev_build", api.DevBuild, "startup_ms", time.Since(started).Milliseconds())
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
		// One deadline for the whole stop, so it fits inside the service manager's timeout.
		deadline := time.Now().Add(ShutdownBudget)
		exportDeadline = deadline
		shutdown, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()
		err := httpSrv.Shutdown(shutdown)
		// Let the calendar and Luma workers finish (and record) what they are sending, within the budget.
		if !srv.WaitBackgroundFor(time.Until(deadline)) {
			log.Warn("calendar or Luma deliveries still running at shutdown; the next start resumes them")
		}
		return err
	}
	return nil
}

// ShutdownBudget is the most serve spends stopping after SIGTERM: draining HTTP requests,
// then waiting for the calendar and Drive export workers. The service manager must allow more, with room
// for db.Close and Litestream's final flush: deploy/dashboard.service TimeoutStopSec and
// deploy/compose.cloudflare.yml stop_grace_period (checked by TestStopTimeoutsExceedShutdownBudget).
const ShutdownBudget = 15 * time.Second

// A connected account without a selected root is configuration state, not an
// operational export failure. The API owns that error; the worker sees a skip.
func exportDriveResolver(resolve func(context.Context) (*files.Drive, error)) func(context.Context) (*files.Drive, error) {
	return func(ctx context.Context) (*files.Drive, error) {
		drive, err := resolve(ctx)
		var apiErr *api.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusServiceUnavailable && apiErr.Code == "not_configured" {
			return nil, files.ErrNotConnected
		}
		return drive, err
	}
}

// calendarRetry reruns the calendar work hourly: a full org calendar pass, whatever its
// backoff, and the job that retires personal Google Calendar grants until none are left.
func calendarRetry(ctx context.Context, srv *api.Server) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			srv.ResumeCalendar()
		}
	}
}

// sessionJanitor deletes expired sessions, OAuth codes and unused MCP clients hourly.
func sessionJanitor(ctx context.Context, db *store.DB, log *slog.Logger) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			err := db.Write(ctx, func(w *store.Queries) error {
				n, err := w.PurgeExpiredSessions(ctx, time.Now().UnixMilli())
				if err == nil && n > 0 {
					log.Info("purged expired sessions", "count", n)
				}
				return err
			})
			if err != nil {
				log.Error("session purge failed", "error", err)
			}
			// Expired OAuth codes and abandoned MCP client registrations (docs/mcp.md), in
			// their own transaction so a failure here never undoes the session purge.
			err = db.Write(ctx, func(w *store.Queries) error {
				n, err := w.PurgeOAuth(ctx, time.Now().UnixMilli())
				if err == nil && n > 0 {
					log.Info("purged unused MCP clients", "count", n)
				}
				return err
			})
			if err != nil {
				log.Error("MCP OAuth purge failed", "error", err)
			}
		}
	}
}

// acceptSealingKeyCmd records the token sealing key in TOKEN_SEALING_KEY_FILE as the one
// the database's Google tokens are sealed with. It is the way out when the original key is
// lost: tokens sealed under it stay unreadable, and those accounts must reconnect. It first
// says how many stored grants the host key cannot open and changes nothing without --yes;
// with it, it records the key and an audit entry (actor: host CLI). No token changes.
// Restart the server afterwards.
func acceptSealingKeyCmd(args []string, getenv func(string) string, stdout io.Writer) error {
	fs := flag.NewFlagSet("accept-sealing-key", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "record the key on this host as the database's; Google accounts it cannot open must reconnect")
	s, err := loadSettings(fs, args, getenv)
	if err != nil {
		return err
	}
	if len(s.SealingKey) == 0 {
		return errors.New("no token sealing key: TOKEN_SEALING_KEY_FILE is not set (run `scripts/setup host --yes` on the host)")
	}
	db, err := openExistingDB(s.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	// What the next start can still open: the host key, and the client secret for rows it
	// would move to the key.
	sealer := calendar.NewKeyedSealer(s.SealingKey, s.GoogleSecret)
	opens := func(sealed string) bool { _, err := sealer.Open(sealed); return err == nil }
	unreadable, err := db.Read().UnopenableGoogleGrants(ctx, opens)
	if err != nil {
		return err
	}
	grants := fmt.Sprintf("%d stored Google grants", unreadable)
	if unreadable == 1 {
		grants = "1 stored Google grant"
	}
	fmt.Fprintf(stdout, "%s cannot be opened with the token sealing key on this host; those accounts must be connected again once it is accepted.\n", grants)
	if !*yes {
		return errors.New("nothing was changed: if the original key is lost, run again with --yes; otherwise put the original secrets/app/token-sealing-key back")
	}
	err = db.WriteDurable(ctx, func(q *store.Queries) error {
		if err := q.SetSealingKeyFingerprint(ctx, calendar.SealingKeyFingerprint(s.SealingKey), time.Now().UnixMilli()); err != nil {
			return err
		}
		id, after := "1", fmt.Sprintf(`{"actor":"host CLI","unreadableGrants":%d}`, unreadable)
		return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), Action: "token_sealing_key.accepted", EntityType: "token_sealing_key", EntityID: &id, AfterJSON: &after, CreatedAt: store.Ms(time.Now().UnixMilli())})
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "The token sealing key on this host is now the one the database expects. Recreate the dashboard container. "+
		"Google accounts whose tokens were sealed with the previous key must be connected again.")
	return nil
}

func migrateCmd(args []string, getenv func(string) string, stdout io.Writer) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	s, err := loadSettings(fs, args, getenv)
	if err != nil {
		return err
	}
	db, err := openDB(s.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	var n int
	if err := db.R.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s: %d migrations applied\n", s.DBPath, n)
	return nil
}

// healthcheck asks the server on this machine whether it is up; the runtime image has no curl.
func healthcheck(args []string, getenv func(string) string) error {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	s, err := loadSettings(fs, args, getenv)
	if err != nil {
		return err
	}
	addr := s.Addr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 2 * time.Second}
	res, err := client.Get("http://" + addr + "/api/health")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok":true`) || !strings.Contains(string(body), `"db":true`) {
		return fmt.Errorf("unhealthy: %d %s", res.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// mcpCheckCmd checks a deployed dashboard's MCP endpoint from outside (docs/deployment.md):
// exit 0 when every check passes, 1 when one fails, 2 for bad usage. CF_ACCESS_CLIENT_ID and
// CF_ACCESS_CLIENT_SECRET (an Access service token) come from the environment, never a flag,
// so the secret stays out of the process list and shell history.
func mcpCheckCmd(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcp-check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	register := fs.Bool("register", false, "also check POST /oauth/register (creates one unused OAuth client in the dashboard)")
	timeout := fs.Duration("timeout", 15*time.Second, "timeout of each request")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: dashboard mcp-check [-register] [-timeout 15s] https://<dashboard host>[/mcp]")
		fs.PrintDefaults()
		fmt.Fprintln(stderr, "environment: CF_ACCESS_CLIENT_ID and CF_ACCESS_CLIENT_SECRET (an Access service token) also check that service calls pass Access")
	}
	// Flags may come before or after the URL.
	var target []string
	for {
		if err := fs.Parse(args); err != nil {
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		target, args = append(target, fs.Arg(0)), fs.Args()[1:]
	}
	if len(target) != 1 {
		fs.Usage()
		return 2
	}
	results, err := mcpcheck.Run(context.Background(), mcpcheck.Options{
		URL: target[0], Register: *register, Client: &http.Client{Timeout: *timeout},
		AccessClientID:     strings.TrimSpace(getenv("CF_ACCESS_CLIENT_ID")),
		AccessClientSecret: strings.TrimSpace(getenv("CF_ACCESS_CLIENT_SECRET")),
	})
	if err != nil {
		fmt.Fprintln(stderr, "mcp-check:", err)
		return 2
	}
	// Report the normalised origin, never the raw argument (it may carry userinfo or a query).
	base, _ := mcpcheck.Base(target[0])
	if !mcpcheck.Report(stdout, base, results) {
		return 1
	}
	return 0
}

// validateAppURL refuses to serve unless APP_URL is https (localhost excepted). The Secure
// cookie flag, the __Host- prefix and HSTS all follow the URL scheme, so an http:// URL in
// production would silently drop them.
func validateAppURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("APP_URL %q is not a URL", raw)
	}
	if u.Scheme == "https" {
		return nil
	}
	if isLoopbackHost(u.Hostname()) && u.Scheme == "http" {
		return nil
	}
	return fmt.Errorf("APP_URL %q must be https (plain http is allowed only for localhost): cookies would lose Secure, __Host- and HSTS", raw)
}

// minDevKeyLen is the shortest DEV_AUTH_KEY a dev build accepts on a non-loopback APP_URL.
const minDevKeyLen = 16

// checkExposure refuses configurations that are only safe on this machine:
//   - listening beyond loopback without APP_URL (the default http://localhost origin would
//     drop Secure cookies, __Host- and HSTS, and break OAuth redirects);
//   - a dev build answering DEV_AUTH=1 on a non-loopback APP_URL or listen address without a
//     DEV_AUTH_KEY of at least 16 characters (anyone reaching it could sign in as leadership).
func checkExposure(s settings, devBuild bool) error {
	if !s.AppURLSet && !isLoopbackAddr(s.Addr) {
		return fmt.Errorf("ADDR %q listens beyond loopback but APP_URL is not set; set APP_URL to the public origin, or ADDR=127.0.0.1:<port>", s.Addr)
	}
	if devBuild && s.DevAuth && len(s.DevAuthKey) < minDevKeyLen {
		// Reachable from elsewhere if either the public origin or the listener is: a
		// localhost APP_URL on ADDR=:8090 (Docker, port mapping) still faces the network.
		u, err := url.Parse(s.AppURL)
		if err != nil || !isLoopbackHost(u.Hostname()) || !isLoopbackAddr(s.Addr) {
			return fmt.Errorf("DEV_AUTH=1 on %s (listening on %s) needs DEV_AUTH_KEY of at least %d characters (openssl rand -hex 24)", s.AppURL, s.Addr, minDevKeyLen)
		}
	}
	return nil
}

func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	return isLoopbackHost(host)
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
