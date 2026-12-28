package api

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"officerdashboard/internal/lumasync"
)

const (
	defaultAuthRateLimit   = 30  // /auth/* requests per minute per client IP
	defaultUploadRateLimit = 30  // upload and import requests per minute per client IP
	defaultMCPRateLimit    = 120 // /mcp JSON-RPC calls per minute per agent connection (OAuth grant)
	// Dobby acts for every officer with one token, so its writes, which can email people, have
	// their own limit, and one officer can't use all of it.
	dobbyReadsPerMinute         = 120 // per token
	dobbyWritesPerMinute        = 20  // per token
	dobbyOfficerWritesPerMinute = 10  // per officer it acts for
	dobbySignInsPerMinute       = 30  // per client IP, apart from the dashboard's own sign-ins
	dobbyChecksPerMinute        = 30  // addresses per token, so it can't be used to find out who is an officer
	// maxLimiterKeys bounds each limiter's memory: past it, an arbitrary bucket is dropped
	// for each new client (at worst that client starts over with a full bucket).
	maxLimiterKeys = 10_000
)

// DefaultTrustedProxies is loopback: the supported single-host deployments put Caddy or
// cloudflared on this machine.
func DefaultTrustedProxies() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{"127.0.0.0/8", "::1/128"} {
		_, n, _ := net.ParseCIDR(c)
		out = append(out, n)
	}
	return out
}

// ParseTrustedProxies reads TRUSTED_PROXIES: comma-separated CIDRs or bare IPs.
func ParseTrustedProxies(v string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, f := range strings.Split(v, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if !strings.Contains(f, "/") {
			ip := net.ParseIP(f)
			if ip == nil {
				return nil, fmt.Errorf("TRUSTED_PROXIES: %q is not an IP or CIDR", f)
			}
			bits := 128
			if ip.To4() != nil {
				ip, bits = ip.To4(), 32
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, n, err := net.ParseCIDR(f)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXIES: %q is not an IP or CIDR", f)
		}
		out = append(out, n)
	}
	return out, nil
}

func orDefault(n, def int) int {
	if n == 0 {
		return def
	}
	return n
}

// rateLimiter is a per-key token bucket: `perMinute` requests, refilled continuously.
// perMinute < 0 disables it. Idle buckets are swept so the map stays small.
type rateLimiter struct {
	perMinute float64
	now       func() time.Time

	maxKeys int

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

func newRateLimiter(perMinute int, now func() time.Time) *rateLimiter {
	return &rateLimiter{perMinute: float64(perMinute), now: now, maxKeys: maxLimiterKeys, buckets: map[string]*bucket{}}
}

// allow takes one token for key; when none is left it reports how long until one is.
func (l *rateLimiter) allow(key string) (bool, time.Duration) { return l.allowN(key, 1) }

// refund releases a reservation when a parsed batch cannot reserve its remaining
// messages. Rejected batches retain the existing all-or-none charging behavior.
func (l *rateLimiter) refund(key string, n int) {
	if l.perMinute < 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if b := l.buckets[key]; b != nil {
		b.tokens = min(l.perMinute, b.tokens+float64(n))
	}
}

// allowN takes n tokens for key, all or none; when too few are left it reports how long
// until there are. n is capped at the bucket size so a large request can always go eventually.
func (l *rateLimiter) allowN(key string, n int) (bool, time.Duration) {
	if n <= 0 {
		return true, 0
	}
	if l.perMinute < 0 {
		return true, 0
	}
	need := min(max(float64(n), 1), l.perMinute)
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.lastSweep) > 5*time.Minute {
		for k, b := range l.buckets {
			if now.Sub(b.at) > 2*time.Minute {
				delete(l.buckets, k)
			}
		}
		l.lastSweep = now
	}
	b, ok := l.buckets[key]
	if !ok {
		for k := range l.buckets { // map order is random: drop arbitrary entries, O(1) each
			if len(l.buckets) < l.maxKeys {
				break
			}
			delete(l.buckets, k)
		}
		b = &bucket{tokens: l.perMinute, at: now}
		l.buckets[key] = b
	}
	if el := now.Sub(b.at); el > 0 {
		b.tokens = min(l.perMinute, b.tokens+el.Minutes()*l.perMinute)
		b.at = now
	}
	if b.tokens >= need {
		b.tokens -= need
		return true, 0
	}
	wait := time.Duration((need - b.tokens) / l.perMinute * float64(time.Minute))
	return false, wait
}

// retryAfter is the Retry-After value for a wait: whole seconds, rounded up, at least 1.
func retryAfter(wait time.Duration) int { return int(wait/time.Second) + 1 }

// clientIP is the address a request is limited by. The peer, unless it is a trusted proxy
// (TRUSTED_PROXIES, loopback by default): then X-Forwarded-For is read from the right,
// skipping trusted hops, and the first untrusted hop is the client. Each proxy appends the
// address it received from, so anything the client wrote itself sits further left and is
// never reached. IPv6 clients are keyed by their /48. A direct loopback request without the
// header (local tools, tests) is reported as local and not limited.
func clientIP(r *http.Request, trusted []*net.IPNet) (key string, local bool) {
	host := peerHost(r)
	peer := net.ParseIP(host)
	if peer == nil {
		return host, false
	}
	xff := r.Header.Values("X-Forwarded-For")
	if len(xff) == 0 && peer.IsLoopback() {
		return host, true
	}
	if !inNets(peer, trusted) {
		return ipKey(peer), false
	}
	hops := strings.Split(strings.Join(xff, ","), ",")
	client := peer
	for i := len(hops) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(hops[i]))
		if ip == nil {
			break // a malformed hop: trust nothing further left
		}
		client = ip
		if !inNets(ip, trusted) {
			break
		}
	}
	return ipKey(client), false
}

func inNets(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// ipKey is the bucket key: the IPv4 address, or the /48 of an IPv6 one.
func ipKey(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.Mask(net.CIDRMask(48, 128)).String() + "/48"
}

// limitedRoute names the budget a request draws on: sign-in routes and the upload/import
// routes (expensive, and the ones a script would hammer). Everything else is unlimited.
func limitedRoute(r *http.Request) string {
	p := cleanPath(r.URL.Path)
	if p == "/oauth/token" {
		return ""
	} // parsed and limited by grant type in oauthToken
	if p == orgHookPath || p == lumasync.HookPath {
		return "hook" // Google's push messages: their own budget, so sign-in never shares it
	}
	if p == dobbySignInPath {
		return "dobby"
	}
	if p == "/oauth/register" && r.Method == http.MethodPost {
		return "register"
	}
	if strings.HasPrefix(p, "/auth/") || p == "/api/portal/invite" || p == "/api/join" || (strings.HasPrefix(p, "/oauth/") && r.Method == http.MethodPost) {
		return "auth"
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return ""
	}
	seg := strings.Split(strings.TrimPrefix(p, "/"), "/")
	switch {
	case p == "/api/events/import", p == "/api/ingest/luma":
		return "upload"
	case len(seg) == 4 && seg[0] == "api" && seg[1] == "requests" && seg[3] == "attachments":
		return "upload"
	case len(seg) == 6 && strings.HasPrefix(p, "/api/agent/dobby/purchase-requests/") && seg[5] == "attachments":
		return "upload"
	case len(seg) == 4 && seg[0] == "api" && seg[1] == "design-requests" && seg[3] == "files":
		return "upload"
	case len(seg) == 4 && seg[0] == "api" && seg[1] == "events" && seg[3] == "cover" && r.Method == http.MethodPut:
		return "upload"
	case p == "/api/club/welcome-pictures" && r.Method == http.MethodPost:
		return "upload"
	case len(seg) == 4 && seg[0] == "api" && seg[1] == "club" && seg[2] == "link-icons":
		return "upload"
	}
	return ""
}

// allowRoute takes one request from the per-IP budget of a limitedRoute kind ("" is
// unlimited); client is the request whose peer and X-Forwarded-For name the client. Both the
// HTTP middleware and MCP tool calls (whose routed request is in-process) use it.
func (s *Server) allowRoute(kind string, client *http.Request) (bool, time.Duration) {
	if kind == "" {
		return true, 0
	}
	ip, local := clientIP(client, s.trustedProxies)
	if local {
		return true, 0
	}
	l := s.authLimit
	if kind == "refresh" {
		l = s.refreshLimit
	}
	if kind == "register" {
		l = s.registerIPLimit
	}
	if kind == "upload" {
		l = s.uploadLimit
	}
	if kind == "hook" {
		l = s.hookLimit
	}
	if kind == "dobby" {
		l = s.dobbySignInLimit
	}
	return l.allow(ip)
}

func (s *Server) withRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := s.allowRoute(limitedRoute(r), r); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter(wait)))
			if p := cleanPath(r.URL.Path); p == "/oauth/register" {
				// Registration's 429 is no-store and readable by browser-based clients, like
				// every other answer there. /oauth/token answers its own 429.
				allowCORS(w)
				writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "temporarily_unavailable", "error_description": "Too many requests; try again later"})
				return
			} else if strings.HasPrefix(p, "/oauth/") {
				w.Header().Set("Cache-Control", "no-store")
			}
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeError(w, fail(http.StatusTooManyRequests, "rate_limited", "Too many requests; try again in a minute"))
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("Too many requests; try again in a minute.\n"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// peerHost is the address of the request's peer, without its port.
func peerHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
