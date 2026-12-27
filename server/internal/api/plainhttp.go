package api

import (
	"net/http"
	"strings"
)

const plainHTTPMessage = "This address answers over https only: use the https:// address of the dashboard"

// withHTTPSOnly refuses agents and service tokens that called over plain http, before anything
// reads their token. Only a trusted proxy (TRUSTED_PROXIES) can say so, with X-Forwarded-Proto;
// a direct request carries no such header, and with an http APP_URL (local use) nothing is refused.
//
// Cloudflare writes the visitor's scheme in X-Forwarded-Proto, and cloudflared passes it on. A
// second proxy behind cloudflared (Caddy, say) may replace it with the scheme of its own hop, so
// a Cf-Visitor that says https wins.
func (s *Server) withHTTPSOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := cleanPath(r.URL.Path)
		if !s.secure || !carriesToken(p) || !strings.EqualFold(strings.TrimSpace(strings.Join(r.Header.Values("X-Forwarded-Proto"), ",")), "http") ||
			strings.Contains(strings.ReplaceAll(r.Header.Get("Cf-Visitor"), " ", ""), `"scheme":"https"`) || !s.fromTrustedProxy(r) {
			next.ServeHTTP(w, r)
			return
		}
		s.logPlainHTTP(r, p)
		switch {
		case strings.HasPrefix(p, "/api/"):
			writeError(w, badRequest(plainHTTPMessage))
		case p == "/mcp":
			allowCORS(w)
			writeJSON(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: []byte("null"), Error: &rpcError{-32600, plainHTTPMessage}})
		default:
			allowCORS(w)
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": plainHTTPMessage})
		}
	})
}

// logPlainHTTP writes one rate-limited line about a refusal: the path, and what the two headers
// say reduced to a fixed word. Never their text, the caller's address or a token.
func (s *Server) logPlainHTTP(r *http.Request, p string) {
	key := p
	for _, prefix := range []string{"/api/agent", "/api/ingest"} { // the caller picks the rest
		if strings.HasPrefix(p, prefix) {
			key = prefix
		}
	}
	suppressed, ok := s.plainHTTPRefusals.allow(key, s.now())
	if !ok {
		return
	}
	visitor := "none"
	if v := strings.ReplaceAll(r.Header.Get("Cf-Visitor"), " ", ""); strings.Contains(v, `"scheme":"http"`) {
		visitor = "http"
	} else if v != "" {
		visitor = "other"
	}
	// Only a forwarded http is refused, and a visitor on https never is (withHTTPSOnly).
	s.log.Warn("refused a request that a trusted proxy says came over plain http: the caller must use the https:// address, or the proxy must report the visitor's scheme",
		"path", logSafe(p, 120), "forwarded_proto", "http", "cf_visitor", visitor, "suppressed", suppressed)
}

// carriesToken reports whether callers send a bearer token, code or refresh token to p.
func carriesToken(p string) bool {
	return p == "/mcp" || p == "/oauth/token" || p == "/oauth/register" ||
		p == "/api/agent" || strings.HasPrefix(p, "/api/agent/") || p == "/api/ingest" || strings.HasPrefix(p, "/api/ingest/")
}
