package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

const (
	sessionTTL    = 30 * 24 * time.Hour
	renewWhenLeft = 15 * 24 * time.Hour
	// sessionMaxAge caps a session however often it is renewed: everyone signs in again
	// 30 days after signing in, however active. Equal to sessionTTL, so the renewal below
	// never moves the expiry past created_at + 30 days (it only matters if the TTL shrinks).
	sessionMaxAge    = 30 * 24 * time.Hour
	oauthStateName   = "cseed_oauth_state"
	oauthVerifier    = "cseed_oauth_verifier"
	nextCookieName   = "cseed_next"
	inviteCookieName = "cseed_invite"
)

type principalKey struct{}

type principal struct {
	user      *store.User
	sessionID string
	// agentID is the MCP agent grant the user is acting through (mcp.go); "" for a browser.
	agentID string
}

// agentPrincipalKey carries the principal of an MCP tool call into the in-process API
// request it makes. Only this package can set it, so no client can forge one.
type agentPrincipalKey struct{}

// sessionCookieName: `__Host-` pins the cookie to this origin over HTTPS; the plain name
// is used on http://localhost.
func (s *Server) sessionCookieName() string {
	return s.hostPrefixed("cseed_session")
}

// hostPrefixed adds the `__Host-` prefix over HTTPS so a sibling subdomain or a plain-http
// attacker cannot plant or shadow the cookie. Plain names are kept on http://localhost.
func (s *Server) hostPrefixed(name string) string {
	if s.secure {
		return "__Host-" + name
	}
	return name
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, expires time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode, Expires: expires, MaxAge: maxAge})
}

func (s *Server) clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(0, 0)})
}

// newSession signs this browser in as userID, replacing the session it already had (if any)
// so a re-login never leaves the old token alive.
func (c *Ctx) newSession(ctx context.Context, userID string) error {
	return c.S.createSession(ctx, c.W, userID, c.R.UserAgent(), c.SessionID)
}

// createSession stores a session and sets the cookie. Only sha256(token) is kept. replaces,
// when set, is the hash of the browser's previous session, deleted in the same transaction.
func (s *Server) createSession(ctx context.Context, w http.ResponseWriter, userID, userAgent, replaces string) error {
	token := auth.RandomToken(32)
	expires := s.now().Add(min(sessionTTL, sessionMaxAge)) // never past created_at + sessionMaxAge
	if len(userAgent) > 300 {
		userAgent = userAgent[:300]
	}
	err := s.db.Write(ctx, func(q *store.Queries) error {
		if replaces != "" {
			if err := q.DeleteSession(ctx, replaces); err != nil {
				return err
			}
		}
		return q.InsertSession(ctx, auth.SHA256Hex(token), userID, expires.UnixMilli(), userAgent, s.nowMs())
	})
	if err != nil {
		return err
	}
	s.setCookie(w, s.sessionCookieName(), token, expires, 0)
	return nil
}

// slideSession moves the expiry of a used officer or portal session, never past created +
// sessionMaxAge, and writes only when it actually moves later. The caller names its own cookie
// and its own table (extend).
func (s *Server) slideSession(w http.ResponseWriter, cookie, token string, created, expires int64, extend func(exp int64) error) {
	if time.UnixMilli(expires).Sub(s.now()) >= renewWhenLeft {
		return
	}
	exp := min(s.now().Add(sessionTTL).UnixMilli(), created+sessionMaxAge.Milliseconds())
	if exp > expires && extend(exp) == nil {
		s.setCookie(w, cookie, token, time.UnixMilli(exp), 0)
	}
}

// withAuth attaches the session user, then requires an officer session for private dashboard paths: API paths
// answer 401/403 JSON. Static pages stay public; the data behind them is API-protected.
func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Public static files never need session state (or a renewal cookie on a cacheable response).
		assetPath := cleanPath(r.URL.Path)
		protected := func(prefix string) bool { return assetPath == prefix || strings.HasPrefix(assetPath, prefix+"/") }
		if !protected("/api") && !protected("/auth") && !protected("/oauth") && !protected("/mcp") && (strings.HasPrefix(assetPath, "/_astro/") || (path.Ext(assetPath) != "" && path.Ext(assetPath) != ".html")) {
			next.ServeHTTP(w, r)
			return
		}
		// The setup relay page shows a code and nothing else: no session lookup, so no
		// renewal write and no Set-Cookie (setuprelay.go).
		// The claim is made here, once: a request that loses it to a simultaneous one gets the
		// whole normal path below, session handling included.
		if state, code, ok := s.setupRelay(r); ok && s.claimSetupRelay(state) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), relayPageKey{}, relayPage{state, code})))
			return
		}
		var p principal
		agent, isAgent := r.Context().Value(agentPrincipalKey{}).(principal)
		if isAgent {
			// An MCP tool call: mcp.go already authenticated the bearer token and loaded the
			// user fresh from the database. Cookies are ignored.
			p = agent
		} else if ck, err := r.Cookie(s.sessionCookieName()); err == nil && ck.Value != "" {
			id := auth.SHA256Hex(ck.Value)
			sess, err := s.db.Read().SessionByHash(r.Context(), id, s.nowMs())
			if err == nil && !s.now().Before(time.UnixMilli(sess.CreatedAt).Add(sessionMaxAge)) {
				// Past the absolute lifetime: the session is over however recently used.
				_ = s.db.Write(r.Context(), func(q *store.Queries) error { return q.DeleteSession(r.Context(), id) })
				err = store.ErrNotFound
			}
			switch {
			case err == nil:
				p = principal{user: &sess.User, sessionID: id}
				// A browser session that came through Cloudflare Access: compare the address they
				// signed in with against their sign-in email (access_capture.go).
				if email, ok := r.Context().Value(accessEmailKey{}).(string); ok && (sess.User.AccessEmail == nil || *sess.User.AccessEmail != email) {
					s.captureAccessEmail(r.Context(), &sess.User, email)
				}
				w.Header().Set(permVersionHeader, permVersion(sess))
				s.slideSession(w, s.sessionCookieName(), ck.Value, sess.CreatedAt, sess.ExpiresAt, func(exp int64) error {
					return s.db.Write(r.Context(), func(q *store.Queries) error { return q.ExtendSession(r.Context(), id, exp) })
				})
			case errors.Is(err, store.ErrNotFound):
				s.clearCookie(w, s.sessionCookieName())
			case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
				writeError(w, toAPIError(err, s.log))
				return
			default:
				if strings.HasPrefix(assetPath, "/api/") && auth.RequiresOfficerSession(assetPath) {
					writeError(w, toAPIError(err, s.log))
					return
				}
				s.log.Error("session lookup failed", "error", err)
			}
		}
		// Require a session on the canonical path so "//" and dot segments cannot dodge a
		// prefix, even if the router behind this middleware later changes.
		path := cleanPath(r.URL.Path)
		if strings.HasPrefix(path, "/api/") {
			if auth.RequiresOfficerSession(path) {
				if p.user == nil {
					writeError(w, fail(401, "unauthenticated", "Sign in first"))
					return
				}
			}
			if p.user != nil && !onboardingOpenPath(r.Method, path) {
				pending, err := s.onboardingPending(r.Context(), p.user.ID)
				if err != nil {
					writeError(w, toAPIError(err, s.log))
					return
				}
				if pending {
					writeError(w, fail(403, "onboarding_required", "Finish setting up your account first"))
					return
				}
			}
		}
		if p.user != nil && !isAgent && !s.originOK(r) {
			writeError(w, forbidden("Cross-origin request blocked"))
			return
		}
		if path != r.URL.Path && strings.HasPrefix(path, "/api/") {
			u := *r.URL
			u.Path, u.RawPath = path, ""
			http.Redirect(w, r, u.RequestURI(), http.StatusMovedPermanently)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	})
}

// permVersionHeader carries a short fingerprint of everything that decides what the signed-in
// user may see and do. It is computed from the same row every request reads, so any change
// (owner flag, team memberships, and team permissions) shows on the very next response; the web client compares it
// with the value it loaded with and refetches /api/me when it differs. Deactivation needs no
// version: the session stops resolving and the next request answers 401.
const permVersionHeader = "X-Perm-Version"

func permVersion(s *store.Session) string {
	owner := "0"
	if s.User.IsOwner {
		owner = "1"
	}
	return auth.SHA256Hex(owner + "|" + s.Teams)[:16]
}

// originOK blocks cross-site writes that ride a session cookie: an unsafe request whose
// Origin names another origin is refused. SameSite=Lax already stops most of these; this is
// the belt to that braces. Requests without an Origin header (curl, server-to-server) pass.
func (s *Server) originOK(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.User != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	// The public origin is authoritative behind a tunnel. Neither a caller-controlled
	// Host nor an http origin on the https host grants cookie authority.
	base := s.cfg.AppURL
	if base == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	want, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Scheme != want.Scheme {
		return false
	}
	port := func(v *url.URL) string {
		if p := v.Port(); p != "" {
			return p
		}
		if v.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	return strings.EqualFold(u.Hostname(), want.Hostname()) && port(u) == port(want)
}

// cleanPath collapses repeated slashes and resolves dot segments, keeping a rooted path.
func cleanPath(p string) string {
	return path.Clean("/" + p)
}

// onboardingOpenPath lists the API an invitee may use before finishing setup: their own
// account (/api/me and everything under it: profile, prefs, calendar, onboarding), the club
// time zone the app shell reads, the pictures on the hello screen, health, and the way back to
// Dobby's page, which refuses them itself. Everything else answers 403 onboarding_required.
func onboardingOpenPath(method, p string) bool {
	switch {
	case p == "/api/me", strings.HasPrefix(p, "/api/me/"), p == "/api/health":
		return true
	case p == dobbySignInPath:
		// It sends them back to Dobby, unnamed.
		return true
	case p == "/api/join": // a group invite's link, opened by someone who joined through it
		return true
	case p == "/api/portal", strings.HasPrefix(p, "/api/portal/"):
		// Portal handlers never consult the officer identity.
		return true
	case p == "/api/club/settings", p == "/api/club/welcome-pictures", strings.HasPrefix(p, "/api/club/welcome-pictures/"):
		return method == http.MethodGet || method == http.MethodHead
	}
	return false
}

// onboardingPending reports whether the user came in through an invite (or was created
// by an admin) and hasn't finished setup yet.
func (s *Server) onboardingPending(ctx context.Context, userID string) (bool, error) {
	return onboardingPendingIn(ctx, s.db.Read(), userID)
}

func onboardingPendingIn(ctx context.Context, q *store.Queries, userID string) (bool, error) {
	inv, err := q.InviteForUser(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return inv.OnboardedAt == nil, nil
}
