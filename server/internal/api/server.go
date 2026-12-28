// Package api is the HTTP layer: the JSON API of v1 (docs/api.md), the auth routes and
// static file serving. Handlers hold the rules; SQL lives in the store package.
package api

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"officerdashboard/internal/accesssync"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/calendar"
	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/files"
	"officerdashboard/internal/live"
	"officerdashboard/internal/lumasync"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/notion"
	"officerdashboard/internal/purchases"
	"officerdashboard/internal/store"
	"officerdashboard/internal/web"
)

// Config wires the server to its collaborators.
type Config struct {
	// Setup holds presence flags, captured after host secret files are resolved, and the
	// documentation URL.
	Setup SetupConfig
	// Connections lets an owner replace the Discord and Google keys in Settings; nil (tests,
	// seed) leaves the page read-only. The clients below are the ones in effect at startup.
	Connections *Connections
	// SealingKey is the token sealing key (TOKEN_SEALING_KEY_FILE, 32 bytes) stored Google
	// tokens are sealed with; nil on an install that has not run `scripts/setup host`
	// since it was added, which then seals with the client secret and cannot change the
	// Google OAuth client from the dashboard.
	SealingKey []byte
	// AccessSync keeps the dashboard's Cloudflare Access group in step with the officers; nil
	// unless the club configured it (CLOUDFLARE_ACCESS_SYNC_*), and then no Cloudflare code runs.
	AccessSync *accesssync.Service
	Cloudflare *cfsync.Service
	DB         *store.DB
	Files      files.Store
	// DriveRootEnv is DRIVE_ROOT_FOLDER_ID; when set it wins over the folder chosen in Settings.
	DriveRootEnv string
	// DriveQuotaBytes is DRIVE_QUOTA_BYTES (0 = 100 GB): the daily check alerts at 70%.
	DriveQuotaBytes int64
	// DriveHTTP carries Drive API calls for the connected account (tests); nil = default client.
	DriveHTTP files.Doer
	// Alerts posts operational alerts (Drive full, revoked); nil logs them.
	Alerts   *notify.Alerter
	Notifier notify.Notifier
	// DM sends invite DMs through the Discord bot; nil when DISCORD_BOT_TOKEN is unset,
	// and invites fall back to copy-link only.
	DM notify.DirectMessenger
	// Mailer sends Launchpad invitations; nil when SMTP is not configured.
	Mailer calendar.Mailer
	// OrgCalendarPushOff (ORG_CALENDAR_PUSH=off) keeps the org calendar on its five-minute
	// pull: no push channels are opened even on a public https APP_URL.
	OrgCalendarPushOff bool
	// OrgCalendarPersonalMode (ORG_CALENDAR_PERSONAL_MODE=1) offers officers the CSEED
	// calendar delivery mode. Off by default until its operator live check passes.
	OrgCalendarPersonalMode bool
	// LiveTypingOff (LIVE_TYPING=off) turns the live typing channel off: /api/live answers 404
	// and the editors work without presence.
	LiveTypingOff bool
	// MemberMergingOff (MEMBER_MERGING=off) stops new merges of two members. Undoing and settling
	// one goes on.
	MemberMergingOff bool
	// Google is the OAuth client for the club calendar and Google Drive; nil when it is not
	// configured.
	Google *calendar.Google
	// Notion drafts each event's Notion page. TODO(notion): only the stub exists so far.
	Notion notion.NotionSync
	// Now is the clock; tests fix it.
	Now       func() time.Time
	Tolerance purchases.Tolerance
	Discord   *auth.Discord // nil when Discord sign-in is not configured
	AppURL    string
	// DevAuth enables /auth/dev, but only in binaries built with the `dev` tag.
	DevAuth bool
	// DevAuthKey, when set, gates /auth/dev behind ?key=<DevAuthKey>. Dev builds only;
	// never logged.
	DevAuthKey string
	// AuthRateLimit and UploadRateLimit are the requests per minute one client IP may make
	// to /auth/* and to the upload/import routes. 0 uses the defaults; negative disables.
	AuthRateLimit, UploadRateLimit int
	// MCPRateLimit is the JSON-RPC calls per minute one agent connection (OAuth grant) may
	// make to /mcp. 0 uses the default (120); negative disables.
	MCPRateLimit int
	// TrustedProxies are the peers whose X-Forwarded-For names the client (TRUSTED_PROXIES).
	// nil means loopback only.
	TrustedProxies []*net.IPNet
	// Access is optional verification of the Cloudflare edge assertion.
	Access *AccessVerifier
	// Dobby is the page of the club's Discord bot (DOBBY_URL); nil when unset, and then none of it exists.
	Dobby *DobbyPage
	// LumaProvider replaces the Luma plan's provider (tests); LumaPlusBase points Luma Plus
	// at another API (the mock server). Both nil/empty in production.
	LumaProvider func(plan string) lumasync.Provider
	LumaPlusBase string
	LumaHTTP     *http.Client
	// Static serves the front end for every non-API path; nil answers 404 JSON.
	Static  http.Handler
	Version string
	Log     *slog.Logger
}

// Server is the application.
type Server struct {
	cfg    Config
	db     *store.DB
	log    *slog.Logger
	secure bool
	host   string // APP_URL host, for the Origin check
	// hostWarned is set once a proxied request named another host (withForwardedHostCheck).
	hostWarned atomic.Bool
	// relaySeen holds the setup states whose code page was shown, and startedAt is when this
	// server was built: setup states minted before it are refused (setuprelay.go).
	relaySeen relaySeen
	startedAt time.Time

	// captureSeen holds the person-and-address pairs whose sign-in email capture was already
	// tried by this process (access_capture.go).
	captureSeen sync.Map

	// inner is the routed handler behind withAuth; MCP tool calls run through it in-process.
	inner http.Handler

	// luma is the Luma integration (internal/lumasync): plan, status, Plus sync, webhook.
	luma *lumasync.Service

	authLimit, uploadLimit      *rateLimiter
	hookLimit                   *rateLimiter
	refreshLimit, registerLimit *rateLimiter
	registerIPLimit             *rateLimiter
	mcpLimit                    *rateLimiter // keyed by OAuth grant id
	dobbyLimit                  dobbyLimits
	dobbySignInLimit            *rateLimiter
	bots                        *botWatch
	mcpInFlight                 chan struct{} // global upload/body memory budget
	mcpGrantMu                  sync.Mutex
	mcpGrantInFlight            map[string]int // per-grant fairness within the global budget
	trustedProxies              []*net.IPNet
	plainHTTPRefusals           refusalLog // withHTTPSOnly

	memberMu         sync.Mutex
	memberEmails     map[string]string
	memberGeneration int64
	memberReads      map[int64]*memberRead // by generation, while they run
	// removalReminder is when MemberUpkeep, its only user, last reminded about an unfinished removal.
	removalReminder time.Time
	// mergeReminder is the same for a merge that waits for a person.
	mergeReminder time.Time

	// live holds the clients built from keys an owner can replace in Settings; handlers read
	// it through the accessors in connections_live.go and a save swaps it whole.
	live atomic.Pointer[liveClients]
	// sealingMismatch: the token sealing key is not the one the stored tokens were sealed
	// with (StartGoogle). Nothing sealed is written and the Google client cannot change.
	sealingMismatch atomic.Bool
	// clientChanging is set while a change of the Google OAuth client is under way,
	// including undoing a failed one: no OAuth callback binds a grant meanwhile.
	clientChanging          atomic.Bool
	connMu                  sync.Mutex // one connection change at a time
	connLimit               *rateLimiter
	botReportLimit          *rateLimiter
	bg                      sync.WaitGroup // background calendar and Luma work
	retireMu                sync.Mutex     // one personal-Google retire run at a time
	orgMu                   sync.Mutex
	orgRunMu                sync.Mutex
	orgRunning, orgKicked   bool
	orgCtx                  context.Context
	orgNextPull, orgNextACL time.Time
	orgMissing              map[string]bool // calendars Google answered 404 for when last read
	orgACLGeneration        int64
	// Roster requeue (orgRequeueRoster): the invite generation last checked, and whether
	// this process checked at all (the first pass looks at every row).
	orgInviteGeneration int64
	orgInvitesChecked   bool
	// orgQuotaUntil holds back every push after one of Google's usage limits (quotaError).
	orgQuotaUntil time.Time
	// Push channels (orgcal_push.go). Guarded by orgRunMu: the calendars push messages
	// marked dirty, whether a debounced kick is pending, the last refused-message log, and
	// the channel state Settings shows. orgPushNextTry backs off a failing watch.
	orgDirty        map[string]bool
	orgHookPending  bool
	orgHookDebounce time.Duration
	orgHookWarnAt   time.Time
	orgPushReason   string
	orgPushFailures int
	orgPushNextTry  time.Time
	orgACLFailures  int
	// Guarded by orgRunMu: the running pass's cancel (account changes pre-empt it) and the
	// last sync outcome shown on the Settings status.
	orgPassCancel  context.CancelFunc
	orgLastError   string
	orgNeedsReauth bool
	orgFailures    int
	orgRetryAt     time.Time
	// typing is the live typing hub (live.go); nil when LIVE_TYPING=off.
	typing *live.Hub
	// The last Drive usage measurement, shown by the Settings status (drive.go).
	driveUsageMu sync.Mutex
	driveUsage   *driveUsageSnap
}

// New builds a server from its config.
func New(cfg Config) *Server {
	if cfg.Cloudflare == nil {
		cfg.Cloudflare = &cfsync.Service{Client: cloudflare.New(cloudflare.Config{}), DB: cfg.DB, Log: cfg.Log}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Notifier == nil {
		cfg.Notifier = notify.Console{Log: cfg.Log}
	}
	if cfg.Notion == nil {
		cfg.Notion = notion.Stub{}
	}
	if cfg.Files == nil {
		cfg.Files = files.Unavailable{}
	}
	if cfg.Alerts == nil {
		cfg.Alerts = notify.NewAlerter("", cfg.Log)
	}
	if cfg.Version == "" {
		cfg.Version = "0.1.0"
	}
	s := &Server{cfg: cfg, db: cfg.DB, log: cfg.Log, mcpInFlight: make(chan struct{}, mcpGlobalInFlight), mcpGrantInFlight: map[string]int{}, orgMissing: map[string]bool{}}
	s.startedAt = cfg.Now()
	if !cfg.LiveTypingOff {
		s.typing = live.New(s.liveAllow, liveFields)
	}
	cfg.Alerts.DiscordEnabled = s.discordEnabled
	s.trustedProxies = cfg.TrustedProxies
	if s.trustedProxies == nil {
		s.trustedProxies = DefaultTrustedProxies()
	}
	s.authLimit = newRateLimiter(orDefault(cfg.AuthRateLimit, defaultAuthRateLimit), cfg.Now)
	s.refreshLimit = newRateLimiter(120, cfg.Now)
	s.registerLimit = newRateLimiter(60, cfg.Now)
	s.registerIPLimit = newRateLimiter(5, cfg.Now)
	s.uploadLimit = newRateLimiter(orDefault(cfg.UploadRateLimit, defaultUploadRateLimit), cfg.Now)
	s.hookLimit = newRateLimiter(120, cfg.Now)
	s.orgHookDebounce = 3 * time.Second
	s.mcpLimit = newRateLimiter(orDefault(cfg.MCPRateLimit, defaultMCPRateLimit), cfg.Now)
	s.dobbyLimit = newDobbyLimits(dobbyReadsPerMinute, dobbyWritesPerMinute, dobbyOfficerWritesPerMinute, dobbyChecksPerMinute, cfg.Now)
	s.dobbySignInLimit = newRateLimiter(dobbySignInsPerMinute, cfg.Now)
	s.bots = newBotWatch(cfg.Now)
	s.connLimit = newRateLimiter(connectionTestsPerMinute, cfg.Now)
	s.botReportLimit = newRateLimiter(botReportsPerMinute, cfg.Now)
	lc := &liveClients{google: cfg.Google, notifier: cfg.Notifier, dm: cfg.DM, driveRoot: cfg.DriveRootEnv, webhook: cfg.Setup.DiscordWebhook}
	secret := ""
	if cfg.Google != nil {
		secret = cfg.Google.ClientSecret
	}
	lc.sealer = s.sealerFor(secret)
	s.live.Store(lc)
	// An owner can connect a Google account for Drive at runtime, and save or remove the
	// OAuth client and the service account in Settings; until an account is connected (or
	// after a disconnect) the configured store is used.
	s.cfg.Files = &storeSwitch{s: s, fallback: cfg.Files}
	if u, err := url.Parse(cfg.AppURL); err == nil {
		s.secure = u.Scheme == "https"
		s.host = u.Host
	}
	s.luma = s.newLuma()
	return s
}

func (s *Server) now() time.Time { return s.cfg.Now() }

// WaitBackground blocks until background calendar deliveries finish (tests, shutdown).
func (s *Server) WaitBackground() { s.bg.Wait() }

// WaitBackgroundFor waits at most d for background deliveries; it reports whether they finished.
func (s *Server) WaitBackgroundFor(d time.Duration) bool {
	done := make(chan struct{})
	go func() { s.bg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}
func (s *Server) nowMs() int64 { return s.now().UnixMilli() }

// Ctx carries one request through a handler.
type Ctx struct {
	S *Server
	W http.ResponseWriter
	R *http.Request
	// User is the signed-in user (session cookie); nil for anonymous and service-token calls.
	User *store.User
	// Token is the authenticated service token, for /api/ingest, /api/bot and /api/agent.
	Token *store.ServiceToken
	// SessionID is the sha256 of the session cookie, used by logout.
	SessionID string
	// Agent is the MCP agent grant id when an agent is acting as User; "" otherwise.
	Agent string
	// dobby is the change Dobby is making as User; nil otherwise.
	dobby *dobbyWrite
}

func (c *Ctx) Context() context.Context { return c.R.Context() }

// officer requires a signed-in user.
func (c *Ctx) officer() (*store.User, error) {
	if c.User == nil {
		return nil, fail(401, "unauthenticated", "Sign in first")
	}
	return c.User, nil
}

// directorWriteHook lets race tests pause before a write rechecks the caller's permissions.
var directorWriteHook = func() {}

type handlerFunc func(c *Ctx) error

// Handler returns the full http.Handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.routes(mux)
	s.luma.Routes(mux)
	var h http.Handler = mux
	h = s.withAuth(h)
	s.inner = h
	h = s.withRateLimit(h)
	h = s.withAccess(h)
	h = s.withHTTPSOnly(h)
	h = s.withAPIHygiene(h)
	h = s.withForwardedHostCheck(h)
	h = s.withRecover(h)
	return h
}

func (s *Server) wrap(fn handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := &Ctx{S: s, W: w, R: r}
		if v, ok := r.Context().Value(principalKey{}).(principal); ok {
			c.User, c.SessionID, c.Agent = v.user, v.sessionID, v.agentID
		}
		if err := fn(c); err != nil {
			writeError(w, toAPIError(err, s.log))
		}
	}
}

// withRecover logs a handler's panic with its stack and answers 500, unless the response has
// started with WriteHeader or a flush. A handler that panics after an implicit-200 Write still
// gets the error JSON appended to its body.
func (s *Server) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw, ok := w.(*statusWriter)
		if !ok {
			sw = &statusWriter{ResponseWriter: w}
		}
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.Error("panic serving request", "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
				if sw.status == 0 {
					writeError(sw, fail(500, "internal", "Operation failed"))
				}
			}
		}()
		next.ServeHTTP(sw, r)
	})
}

// withAPIHygiene normalises trailing slashes on API paths and adds security headers.
func (s *Server) withAPIHygiene(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		// Nothing but a page may load or run anything; the static handler replaces this with
		// the page policy (script hashes) on HTML documents.
		h.Set("Content-Security-Policy", apiCSP)
		h.Set("Permissions-Policy", web.PermissionsPolicy)
		// A body is never sent untyped: Go would sniff it, and a sniffed text/html body is a
		// reflected-XSS vector. Every handler sets its real type with Set, which replaces this
		// default; one that forgot sends inert bytes. Setting it up front (rather than wrapping
		// the writer) keeps response bytes flowing straight to the real ResponseWriter.
		h.Set("Content-Type", "application/octet-stream")
		if s.secure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if p := r.URL.Path; len(p) > 5 && strings.HasPrefix(p, "/api/") && strings.HasSuffix(p, "/") {
			r2 := r.Clone(r.Context())
			r2.URL.Path = strings.TrimRight(p, "/")
			r = r2
		}
		next.ServeHTTP(w, r)
	})
}

// apiCSP is the policy of every non-page response (JSON, files, redirects, errors).
const apiCSP = "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// CloudflareDaily runs the daily job until shutdown.
func (s *Server) CloudflareDaily(ctx context.Context) { s.cfg.Cloudflare.Daily(ctx) }
