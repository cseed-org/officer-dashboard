// Package verifytest is the outside world `setup verify` checks, for tests: the real
// dashboard handler behind an imitation of Cloudflare Access, and an imitation of the
// backup Worker behind its own Access application, both reached over TLS by hostname
// through one client. Only tests import it.
package verifytest

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/api"
	"officerdashboard/internal/store/storetest"
)

// Random is a value made at run time, so no secret-looking literal is in the repository.
func Random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Site is the dashboard as the world sees it. Set its fields before the first request.
type Site struct {
	// NoAccess serves the dashboard with nothing in front, as a missing Access application
	// leaves it. Down makes the hostname not answer at all (no tunnel, no DNS).
	NoAccess, Down bool
	// ServicesID and ServicesSecret are the Access service token the services application
	// lets through to /api/ingest and /api/agent.
	ServicesID, ServicesSecret string
	// RateLimited answers the sign-in and upload endpoints with 429, as the dashboard does
	// once an address used up its budget.
	RateLimited bool
	// Challenge answers every request with a Cloudflare managed challenge, as Bot Fight
	// Mode does to a client it does not trust.
	Challenge bool
}

// Worker is the backup Worker behind its Access application.
type Worker struct {
	NoAccess               bool   // the Worker answers without Access in front
	AccessID, AccessSecret string // the backup service token Access lets through
	Bearer                 string // the Worker's BACKUP_BEARER_SECRET
	IgnoreBearer           bool   // a broken Worker that accepts any request
	Revision               int    // 1 answers GET /version with 404, as before it existed
	Snapshots              []string
	Down                   bool

	mu   sync.Mutex
	seen []Request
}

// Request is one request the Worker saw: its path and whether the bearer came with it.
type Request struct {
	Host       string
	Path       string
	WithBearer bool
}

// Seen is every request that reached the backup hostname (including those Access stopped).
func (w *Worker) Seen() []Request {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Request(nil), w.seen...)
}

// World serves both hostnames from one TLS server.
type World struct {
	AppHost, SinkHost string
	Site              *Site
	Worker            *Worker
	ts                *httptest.Server
	dash              http.Handler
	// Bearers lists every request anywhere that carried an Authorization header, by host.
	mu      sync.Mutex
	bearers []string
	headers []sent
	log     []string
}

// Requests lists every request the world saw, as "METHOD host path".
func (w *World) Requests() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.log...)
}

type sent struct{ host, value string }

// New starts the world with appHost serving the dashboard and sinkHost the Worker.
func New(t *testing.T, appHost, sinkHost string) *World {
	t.Helper()
	db, err := storetest.Open(t.TempDir() + "/d.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	w := &World{AppHost: appHost, SinkHost: sinkHost, Site: &Site{}, Worker: &Worker{Revision: 6}}
	w.dash = api.New(api.Config{DB: db, AppURL: "https://" + appHost, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}).Handler()
	w.ts = httptest.NewTLSServer(http.HandlerFunc(w.serve))
	t.Cleanup(w.ts.Close)
	return w
}

// Client reaches every hostname at the world's server. TLS is not verified: the test
// certificate names no club hostname.
func (w *World) Client() *http.Client {
	addr := w.ts.Listener.Addr().String()
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // test server
	}
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}
}

// HostsWithAuthorization lists the hosts that received an Authorization header.
func (w *World) HostsWithAuthorization() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.bearers...)
}

func hostOf(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		return r.Host
	}
	return h
}

// HostsGiven lists the hosts that received value anywhere in a request header.
func (w *World) HostsGiven(value string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for _, h := range w.headers {
		if strings.Contains(h.value, value) {
			out = append(out, h.host)
		}
	}
	return out
}

func (w *World) serve(rw http.ResponseWriter, r *http.Request) {
	host := hostOf(r)
	w.mu.Lock()
	w.log = append(w.log, r.Method+" "+host+" "+r.URL.Path)
	if r.Header.Get("Authorization") != "" {
		w.bearers = append(w.bearers, host)
	}
	for _, vs := range r.Header {
		for _, v := range vs {
			w.headers = append(w.headers, sent{host, v})
		}
	}
	w.mu.Unlock()
	switch host {
	case w.AppHost:
		w.site(rw, r)
	case w.SinkHost:
		w.worker(rw, r)
	default:
		hangUp(rw)
	}
}

// hangUp closes the connection without an answer: a hostname that does not resolve or a
// tunnel that is down looks like this to a client.
func hangUp(rw http.ResponseWriter) {
	if hj, ok := rw.(http.Hijacker); ok {
		if c, _, err := hj.Hijack(); err == nil {
			_ = c.Close()
			return
		}
	}
	rw.WriteHeader(http.StatusBadGateway)
}

func agentPath(p string) bool {
	return p == "/mcp" || strings.HasPrefix(p, "/mcp/") || p == "/oauth/register" || p == "/oauth/token" ||
		strings.HasPrefix(p, "/.well-known/oauth-protected-resource") || p == "/.well-known/oauth-authorization-server" ||
		p == "/api/hooks/google-calendar" || p == "/robots.txt"
}

func signIn(rw http.ResponseWriter, r *http.Request) {
	http.SetCookie(rw, &http.Cookie{Name: "CF_AppSession", Value: "n0", Path: "/", HttpOnly: true, Secure: true})
	rw.Header().Set("Location", "https://club.cloudflareaccess.com/cdn-cgi/access/login/"+hostOf(r)+"?kid=abc&redirect_url="+r.URL.Path)
	rw.WriteHeader(http.StatusFound)
}

func (w *World) site(rw http.ResponseWriter, r *http.Request) {
	s := w.Site
	if s.Down {
		hangUp(rw)
		return
	}
	rw.Header().Set("Cf-Ray", "8f00000000000001-SEA")
	rw.Header().Set("Server", "cloudflare")
	if s.Challenge {
		rw.Header().Set("Cf-Mitigated", "challenge")
		rw.Header().Set("Content-Type", "text/html")
		rw.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(rw, "<title>Just a moment...</title><script src=\"/cdn-cgi/challenge-platform/h/b/orchestrate\"></script>")
		return
	}
	if s.RateLimited && r.Method == http.MethodPost && (r.URL.Path == "/oauth/token" || r.URL.Path == "/api/ingest/luma") {
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(rw, `{"error":{"code":"rate_limited","message":"slow down"}}`)
		return
	}
	if s.NoAccess || agentPath(r.URL.Path) {
		w.dash.ServeHTTP(rw, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/ingest/") || strings.HasPrefix(r.URL.Path, "/api/agent/") {
		if s.ServicesID != "" && r.Header.Get("CF-Access-Client-Id") == s.ServicesID && r.Header.Get("CF-Access-Client-Secret") == s.ServicesSecret {
			w.dash.ServeHTTP(rw, r)
			return
		}
		rw.Header().Set("Content-Type", "text/html")
		rw.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(rw, "<title>Unauthorized</title>")
		return
	}
	signIn(rw, r)
}

func (w *World) worker(rw http.ResponseWriter, r *http.Request) {
	k := w.Worker
	k.mu.Lock()
	k.seen = append(k.seen, Request{Host: hostOf(r), Path: r.URL.Path, WithBearer: r.Header.Get("Authorization") != ""})
	k.mu.Unlock()
	if k.Down {
		hangUp(rw)
		return
	}
	if !k.NoAccess && (r.Header.Get("CF-Access-Client-Id") != k.AccessID || r.Header.Get("CF-Access-Client-Secret") != k.AccessSecret || k.AccessID == "") {
		if r.Header.Get("CF-Access-Client-Id") != "" {
			// A Service Auth application with "401 Response for Service Auth policies".
			rw.Header().Set("Content-Type", "text/html")
			rw.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(rw, "<title>Unauthorized</title>")
			return
		}
		signIn(rw, r)
		return
	}
	reply := func(status int, v any) {
		rw.Header().Set("Content-Type", "application/json")
		rw.Header().Set("Cache-Control", "no-store")
		rw.WriteHeader(status)
		_ = json.NewEncoder(rw).Encode(v)
	}
	if !k.IgnoreBearer && r.Header.Get("Authorization") != "Bearer "+k.Bearer {
		reply(http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/version" && k.Revision != 1:
		reply(http.StatusOK, map[string]int{"revision": k.Revision})
	case r.Method == http.MethodGet && r.URL.Path == "/usage":
		reply(http.StatusOK, map[string]int{"bytes": 0, "writes": 0})
	case r.Method == http.MethodGet && r.URL.Path == "/snapshots":
		list := []map[string]any{}
		for i, at := range k.Snapshots {
			list = append(list, map[string]any{"id": "s" + string(rune('a'+i)), "kind": "hourly", "created_at": at, "sha256": strings.Repeat("0", 64), "size": 1, "chunks": 1})
		}
		reply(http.StatusOK, list)
	default:
		reply(http.StatusNotFound, map[string]string{"error": "not found"})
	}
}
