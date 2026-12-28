package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/lumasync"
	"officerdashboard/internal/lumasync/plus"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/store"
)

// CI runs the tests named TestRouteAuthorizationMatrix… with the dev tag too.

// withoutContract are the routes that have no ENDPOINTS entry, and why.
var withoutContract = []struct{ why, routes string }{
	{"an event stream and its messages (docs/live-typing.md)", `
GET /api/live
POST /api/live`},
	{"called by Google, Luma and crawlers, not by the web app", `
/api/hooks/google-calendar
POST /api/hooks/luma
GET /robots.txt`},
	{"OAuth and MCP follow their own standards (docs/mcp.md)", `
GET /.well-known/oauth-protected-resource
GET /.well-known/oauth-protected-resource/mcp
GET /.well-known/oauth-authorization-server
POST /oauth/register
GET /oauth/authorize
POST /oauth/authorize
POST /oauth/token
POST /mcp
POST /mcp/{$}
GET /mcp
DELETE /mcp
OPTIONS /.well-known/oauth-protected-resource
OPTIONS /.well-known/oauth-protected-resource/mcp
OPTIONS /.well-known/oauth-authorization-server
OPTIONS /oauth/register
OPTIONS /oauth/token
OPTIONS /mcp
OPTIONS /mcp/{$}`},
	{"the 404 of an unknown API path", `
/api/`},
	{"pages, not an API", `
GET /speakers
GET /speakers/
/`},
	{"the confirmation page of the developer sign-in", `
GET /auth/dev`},
}

func uncontracted() (routes []string) {
	for _, group := range withoutContract {
		routes = append(routes, strings.Split(strings.TrimSpace(group.routes), "\n")...)
	}
	return routes
}

// devRoute: registered in builds with the dev tag only.
func devRoute(pattern string) bool { return strings.Contains(pattern, " /auth/dev") }

// contractAuth reads the auth of every ENDPOINTS entry, by route pattern.
func contractAuth(t *testing.T) map[string]string {
	t.Helper()
	entry := regexp.MustCompile(`^\s*\w+:\s*\{\s*method:\s*'(\w+)',\s*path:\s*'([^']+)',\s*auth:\s*'([^']+)'`)
	param := regexp.MustCompile(`:(\w+)`)
	out := map[string]string{}
	for _, file := range []string{"contracts.ts", "dev-contracts.ts"} {
		raw, err := os.ReadFile("../../../src/core/" + file)
		if err != nil {
			t.Fatal(err)
		}
		_, block, found := strings.Cut(strings.ReplaceAll(string(raw), "\r\n", "\n"), "export const ENDPOINTS = {\n")
		block, _, ended := strings.Cut(block, "\n} as const")
		if !found || !ended {
			t.Fatalf("no ENDPOINTS in %s", file)
		}
		for _, line := range strings.Split(block, "\n") {
			if !strings.Contains(line, "method:") {
				continue
			}
			m := entry.FindStringSubmatch(line)
			if m == nil {
				t.Fatalf("%s: write method, path and auth first, on one line: %s", file, line)
			}
			out[m[1]+" "+param.ReplaceAllString(m[2], "{$1}")] = m[3]
		}
	}
	return out
}

// recordProblems compares the recorded needs with the routes in the source and the contract.
func recordProblems(needs map[string]need, registered []string, contract map[string]string, uncontracted []string) (problems []string) {
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	for _, pattern := range registered {
		if n := needs[pattern]; (n.auth == "" || n.by == "") && (DevBuild || !devRoute(pattern)) {
			add("%q doesn't say what it requires: register it with a need (route_need.go)", pattern)
		}
	}
	for pattern, n := range needs {
		if !slices.Contains(registered, pattern) {
			add("%q has a need but is not registered", pattern)
		}
		want, inContract := contract[pattern]
		listed := slices.Contains(uncontracted, pattern)
		switch {
		case inContract && listed:
			add("%q is in ENDPOINTS: take it out of withoutContract", pattern)
		case inContract && n.auth != want:
			add("%q is registered with auth %q, ENDPOINTS says %q", pattern, n.auth, want)
		case !inContract && !listed:
			add("%q has no ENDPOINTS entry: add one, or a reason to withoutContract", pattern)
		}
	}
	for pattern := range contract {
		if _, ok := needs[pattern]; !ok && (DevBuild || !devRoute(pattern)) {
			add("ENDPOINTS has %q, which is not registered", pattern)
		}
	}
	for _, pattern := range uncontracted {
		if _, ok := needs[pattern]; !ok && (DevBuild || !devRoute(pattern)) {
			add("withoutContract has %q, which is not registered", pattern)
		}
	}
	return problems
}

func TestRouteAuthorizationMatrixNeedsMatchTheContract(t *testing.T) {
	t.Parallel()
	needs := newEnv(t).srv.routes(http.NewServeMux())
	registered, contract := sourceRoutes(t), contractAuth(t)
	for _, problem := range recordProblems(needs, registered, contract, uncontracted()) {
		t.Error(problem)
	}

	// The comparison notices each kind of mistake.
	const route = "GET /api/members/export"
	for name, spoil := range map[string]func(needs map[string]need, registered *[]string){
		"a wrong need":           func(needs map[string]need, _ *[]string) { needs[route] = officer },
		"no need":                func(needs map[string]need, _ *[]string) { delete(needs, route) },
		"an empty need":          func(needs map[string]need, _ *[]string) { needs[route] = need{} },
		"a route without a need": func(_ map[string]need, registered *[]string) { *registered = append(*registered, "GET /api/new") },
		"a route without a contract": func(needs map[string]need, registered *[]string) {
			*registered = append(*registered, "GET /api/new")
			needs["GET /api/new"] = officer
		},
	} {
		wrong, routes := maps.Clone(needs), slices.Clone(registered)
		spoil(wrong, &routes)
		if len(recordProblems(wrong, routes, contract, uncontracted())) == 0 {
			t.Errorf("%s was not noticed", name)
		}
	}
}

// caller is somebody who tries a route, with one kind of credential.
type caller struct {
	name  string
	by    credential
	who   func() actor
	owner bool
	holds []auth.Permission
	agent *store.User // an MCP tool call acting for this user
	scope string
	kind  string
}

// expected is the refusal n promises c: 401, 403, or 0 for none. What a further condition changes
// about that is in otherwise.
func (n need) expected(c caller) int {
	switch {
	case n.by == byNothing:
		return 0
	case n.by == bySession && c.by == byToken && len(n.scopes) > 0, n.by == byToken && c.by == byToken:
		if !slices.Contains(n.scopes, c.scope) {
			return 403
		}
	case n.by != c.by:
		if !n.signedOut {
			return 401
		}
	case n.by == byPortal:
		if _, kind, one := strings.Cut(n.auth, ":"); one && kind != c.kind {
			return 403
		}
	case n.by == bySession:
		if n.auth != "officer" && !c.owner && !slices.Contains(c.holds, auth.Permission(n.auth)) || n.browser && c.agent != nil {
			return 403
		}
	}
	return 0
}

// otherwise has every probe that a further condition answers differently from the rest of the need,
// by route (and the body, for one of probeBodies) and caller: the exact status, or 0 for let in.
// Only a route with andMore may be here.
var otherwise = map[string]map[string]int{
	"GET /api/admin/users":                    {"all but edit_officers": 0, "only deactivate_accounts": 200},
	"PATCH /api/admin/users/{id} " + activate: {"only edit_officers": 403, "all but edit_officers": 0, "only deactivate_accounts": 0},
	"POST /api/admin/tokens":                  {"only audit_log_and_tokens": 403},
	"GET /api/members/{id}/merge/found":       {"only admin": 403},
	"POST /api/members/{id}/merge/look-again": {"only admin": 403},
	"GET /api/finance/reports/{report}":       {"an officer": 403},
	"POST /api/ingest/buildspace-launchpad":   {"a limited creator's token for ingest:buildspace": 403},
	"GET /api/bot/launchpad-roles":            {"a limited creator's token for bot:launchpad-roles": 403},
	"GET /api/bot/settings":                   {"a limited creator's token for bot:settings": 403},
	"POST /api/bot/settings/current":          {"a limited creator's token for bot:settings": 403},
	"GET /api/agent/jobs":                     {"a limited creator's token for agent:jobs": 403},
	"POST /api/agent/jobs/{id}/claim":         {"a limited creator's token for agent:jobs": 403},
	"POST /api/agent/jobs/{id}/complete":      {"a limited creator's token for agent:jobs": 403},
}

// Dobby's token acts as any officer it names, so its creator needs Admin where that matters.
func init() {
	for scope, patterns := range map[string][]string{
		"dobby:write": {"PATCH events/{id}", "PATCH projects/{id}", "POST meetings", "PATCH meetings/{id}", "DELETE meetings/{id}", "GET calendar-email", "PUT calendar-email",
			"GET meeting-notes/{id}", "POST meeting-notes", "PUT meeting-notes/{id}/state", "PUT meeting-notes/{id}/result"},
		"dobby:requests": {"GET request-options", "GET purchase-requests", "POST purchase-requests", "GET purchase-requests/{id}", "POST purchase-requests/{id}/submit",
			"POST purchase-requests/{id}/attachments", "GET design-requests", "POST design-requests", "GET design-requests/{id}"},
	} {
		for _, pattern := range patterns {
			otherwise[strings.Replace(pattern, " ", " /api/agent/dobby/", 1)] = map[string]int{"a limited creator's token for " + scope: 403}
		}
	}
}

// forPriya names an officer for Dobby. Other routes ignore the header.
func forPriya(who actor) actor {
	return withHeaders(who, map[string]string{dobbyOfficerHeader: "100000000000000002"})
}

// probeBodies are second bodies for routes whose rule depends on what is asked.
var probeBodies = map[string]string{"PATCH /api/admin/users/{id}": activate}

const activate = `{"active":true}`

// unavailable are the routes that answer 503 to whoever is let in, since the test server lacks
// what they need. No other route may.
var unavailable = map[string]bool{
	// Discord sign-in, Google and the connections folder aren't set up.
	"GET /auth/login": true, "GET /api/settings/org-google/connect": true, "GET /api/settings/drive/connect": true,
	"DELETE /api/settings/connections/{name}": true,
	// Nor is the member directory in Cloudflare D1.
	"PATCH /api/members/{id}": true, "GET /api/members/{id}/delete-preview": true,
	"PUT /api/members/{id}/former-officer": true, "DELETE /api/members/{id}/former-officer": true,
	"POST /api/members/{id}/remove": true, "POST /api/members/{id}/restore": true,
	"GET /api/members/{id}/merge/undo": true, "POST /api/members/{id}/merge/look-again": true,
}

// prober sends requests to routes as different callers.
type prober struct {
	*testEnv
	callers   []caller
	authorize string // a valid /oauth/authorize form
}

func newProber(t *testing.T) *prober {
	e := newEnv(t, func(c *Config) {
		c.AuthRateLimit, c.UploadRateLimit = -1, -1
		c.Connections = &Connections{Host: map[string]string{managed.LumaWebhookSecret: probeSecret}}
	})
	e.srv.dobbyLimit = newDobbyLimits(-1, -1, -1, -1, e.cfg.Now)
	e.srv.dobbySignInLimit = newRateLimiter(-1, e.cfg.Now)
	t.Cleanup(e.srv.WaitBackground)
	p := &prober{testEnv: e}
	_, challenge := pkcePair()
	p.authorize = authorizeForm(registerClient(t, e, "Prober"), challenge, "allow").Encode()
	signedIn := func(id string) func() actor { return func() actor { return e.as(id) } }

	p.callers = []caller{
		{name: "nobody", by: byNothing, who: func() actor { return anon }},
		{name: "an officer", by: bySession, who: signedIn("user-priya")},
		{name: "an owner", by: bySession, who: signedIn("user-leadership"), owner: true},
		{name: "a builder", by: byPortal, kind: "builder", who: func() actor { return e.portalLogin("lp-account-alex") }},
		{name: "a mentor", by: byPortal, kind: "mentor", who: func() actor { return e.portalLogin("lp-account-maya") }},
	}
	ownerUser, err := e.db.Read().UserByID(context.Background(), "user-leadership")
	if err != nil {
		t.Fatal(err)
	}
	p.callers = append(p.callers, caller{name: "an owner's agent", by: bySession, who: func() actor { return anon }, owner: true, agent: ownerUser})

	// One officer who holds only each permission, one who holds every other, and one who holds all.
	officerWith := func(id string, held []auth.Permission) {
		e.exec(`INSERT INTO users(id, discord_id, name) VALUES(?, ?, ?)`, id, id, id)
		e.exec(`INSERT INTO subteams(id, name) VALUES(?, ?)`, id, id)
		e.exec(`INSERT INTO officer_subteams(user_id, subteam_id) VALUES(?, ?)`, id, id)
		for _, permission := range held {
			e.exec(`INSERT INTO team_permissions(subteam_id, permission) VALUES(?, ?)`, id, permission)
		}
		p.callers = append(p.callers, caller{name: id, by: bySession, who: signedIn(id), holds: held})
	}
	for _, permission := range auth.Permissions() {
		officerWith("only "+string(permission), []auth.Permission{permission})
		officerWith("all but "+string(permission), slices.DeleteFunc(auth.Permissions(), func(p auth.Permission) bool { return p == permission }))
	}
	officerWith("every permission", auth.Permissions())

	for _, scope := range serviceScopes {
		token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": scope, "scopes": []string{scope}}, e.owner())).str("plaintext")
		p.callers = append(p.callers, caller{name: "a token for " + scope, by: byToken, scope: scope, who: func() actor { return forPriya(bearer(token)) }})
	}
	// The same tokens, from someone with only the permission every token's creator needs.
	for _, scope := range serviceScopes {
		token := auth.RandomToken(32)
		if err := e.db.Write(context.Background(), func(w *store.Queries) error {
			return w.InsertToken(context.Background(), store.ServiceToken{ID: token, Name: scope, TokenHash: auth.SHA256Hex(token), Prefix: "probe",
				Scopes: []string{scope}, CreatedBy: "only audit_log_and_tokens", CreatedAt: 1})
		}); err != nil {
			t.Fatal(err)
		}
		p.callers = append(p.callers, caller{name: "a limited creator's token for " + scope, by: byToken, scope: scope, who: func() actor { return forPriya(bearer(token)) }})
	}
	_, grant := connectAgent(t, e, "user-priya", "Prober's agent")
	p.callers = append(p.callers, caller{name: "a connected agent", by: byMCP, who: func() actor { return bearer(grant.str("access_token")) }})
	return p
}

// tries: these callers can tell a right need from a wrong one. Others would only repeat them.
func (n need) tries(c caller) bool {
	if n.by == byNothing {
		return c.by == byNothing
	}
	if len(c.holds) == 0 {
		return true
	}
	return n.by == bySession && (len(c.holds) == len(auth.Permissions()) || strings.HasSuffix(c.name, " "+n.auth))
}

// probeSecret is what both webhooks are set up with, and wrongSecret another.
var probeSecret, wrongSecret = hookSecret("probe"), hookSecret("wrong")

func hookSecret(s string) string { return "whsec_" + base64.StdEncoding.EncodeToString([]byte(s)) }

// fallbackPaths are paths without a route, and whether withAuth asks for a session there.
var fallbackPaths = map[string]bool{
	"/api/missing": true, "/api/hooks/missing": true,
	"/api/health/missing": false, "/api/hooks/luma/missing": false, "/api/hooks/google-calendar/missing": false,
	"/api/portal/missing": false, "/api/ingest/missing": false, "/api/bot/missing": false, "/api/agent/missing": false, "/api/orgcal/missing": false,
	"/api/dobby/missing": true, "/api/dobby/sign-in/missing": false,
}

// firstFlush is a response whose reader leaves once the first part of it arrives.
type firstFlush struct {
	*httptest.ResponseRecorder
	leave func()
}

func (w firstFlush) Flush() {
	w.ResponseRecorder.Flush()
	w.leave()
}

// delivered sends a webhook with the credential by, right or wrong, and reports whether the message
// was acted on. Google's gets the same 204 either way.
func (p *prober) delivered(pattern string, by credential, secret string) bool {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		method, path = http.MethodPost, pattern
	}
	p.exec(`DELETE FROM org_cal_channels`) // new each time: another probe disconnects the calendar
	p.exec(`INSERT INTO org_cal_channels(calendar_ref, channel_id, resource_id, token_hash, address, expires_at, created_at)
		VALUES('internal', 'probe', 'probe-resource', ?, 'https://example.org', ?, 0)`, auth.SHA256Hex(probeSecret), testNow.Add(time.Hour).UnixMilli())
	p.exec(`DELETE FROM luma_webhook_events`)
	body := `{"type":"probe","data":{}}`
	headers := map[string]string{}
	switch by {
	case bySignature:
		headers[plus.SignatureHeader] = plus.Sign(secret, p.clock, []byte(body))
	case byChannel:
		headers = map[string]string{"X-Goog-Channel-ID": "probe", "X-Goog-Resource-ID": "probe-resource", "X-Goog-Channel-Token": secret, "X-Goog-Resource-State": "sync"}
	}
	p.do(method, path, body, actor{headers: headers})
	return p.scalar(`SELECT (SELECT count(*) FROM org_cal_channels WHERE confirmed_at IS NOT NULL) + (SELECT count(*) FROM luma_webhook_events)`) != int64(0)
}

var probeValues = strings.NewReplacer("{$}", "", "{report}", "trial-balance", "{name}", "discord-bot", "{permission}", "admin", "{link}", "notion")

// status calls a route as c. IDs are of nothing and bodies hold next to nothing, so that a caller
// who is let in is stopped by the request itself, unless the probe has a body of its own.
func (p *prober) status(pattern, own string, c caller) int {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		method, path = http.MethodPost, pattern
	}
	path = regexp.MustCompile(`\{\w+\}`).ReplaceAllString(probeValues.Replace(path), "missing")
	var body io.Reader
	ctype := ""
	switch {
	case path == "/oauth/authorize" && method == http.MethodGet:
		path += "?" + p.authorize
	case path == "/oauth/authorize":
		body, ctype = strings.NewReader(p.authorize), "application/x-www-form-urlencoded"
	case own != "":
		body, ctype = strings.NewReader(own), "application/json"
	case path == "/api/admin/tokens" && method == http.MethodPost: // a scope that takes another permission
		body, ctype = strings.NewReader(`{"name":"Probe","scopes":["agent:jobs"]}`), "application/json"
	case method != http.MethodGet && method != http.MethodDelete:
		// A meeting without a calendar counts as one in a locked calendar, which is a 403.
		body, ctype = strings.NewReader(`{"calendarKey":"internal"}`), "application/json"
	}
	ctx := context.Background()
	rec := httptest.NewRecorder()
	var w http.ResponseWriter = rec
	if path == "/api/live" && method == http.MethodGet { // a stream lasts until its reader leaves
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Minute) // only for a stream that never starts
		defer cancel()
		w = firstFlush{rec, cancel}
	}
	if c.agent != nil {
		ctx = context.WithValue(ctx, agentPrincipalKey{}, principal{user: c.agent, agentID: "grant-1"})
	}
	req := httptest.NewRequest(method, "http://localhost:8090"+path, body).WithContext(ctx)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	who := c.who()
	if who.cookie != nil {
		req.AddCookie(who.cookie)
	}
	for name, value := range who.headers {
		req.Header.Set(name, value)
	}
	if who.token != "" {
		req.Header.Set("Authorization", "Bearer "+who.token)
	}
	p.h.ServeHTTP(w, req)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return http.StatusGatewayTimeout
	}
	return rec.Code
}

// problems are the answers of a route that n does not describe.
func (p *prober) problems(pattern string, n need) (problems []string) {
	if n.by == bySignature || n.by == byChannel {
		for secret, want := range map[string]bool{probeSecret: true, wrongSecret: false} {
			if got := p.delivered(pattern, n.by, secret); got != want {
				problems = append(problems, fmt.Sprintf("%s with a %s, the right one %t: acted on %t", pattern, n.by, want, got))
			}
		}
		if p.delivered(pattern, byNothing, "") {
			problems = append(problems, pattern+" acted on a message without a credential")
		}
		return problems
	}
	if pattern == "/api/" {
		return p.fallbackProblems(n)
	}
	problems = p.probe(pattern, "", n)
	if body := probeBodies[pattern]; body != "" {
		problems = append(problems, p.probe(pattern, body, n)...)
	}
	for _, by := range []credential{bySignature, byChannel} {
		if n.by == byNothing && p.delivered(pattern, by, probeSecret) {
			problems = append(problems, fmt.Sprintf("%s acts on a %s, recorded as %q", pattern, by, n.by))
		}
	}
	return problems
}

// probe calls a route as every caller who can tell, with a body of its own or the usual one for "".
func (p *prober) probe(pattern, body string, n need) (problems []string) {
	name := strings.TrimSpace(pattern + " " + body)
	for _, c := range p.callers {
		want := n.expected(c)
		status, listed := otherwise[name][c.name]
		if listed && n.varies {
			want = status
		} else if !n.tries(c) {
			continue
		}
		got := p.status(pattern, body, c)
		switch {
		case want != 0 && got != want:
			problems = append(problems, fmt.Sprintf("%s as %s: %d, want %d", name, c.name, got, want))
		case want == 0 && unavailable[pattern] && got != 503:
			problems = append(problems, fmt.Sprintf("%s as %s: %d, want the 503 that unavailable lists", name, c.name, got))
		case want == 0 && !unavailable[pattern] && (got == 401 || got == 403 || got == 429 || got >= 500):
			problems = append(problems, fmt.Sprintf("%s as %s: %d, want to be let in", name, c.name, got))
		}
	}
	return problems
}

// fallbackProblems: a path without a route is a 404, after a 401 where a session comes first. That
// is the officer need with a further condition, the path.
func (p *prober) fallbackProblems(n need) (problems []string) {
	if n.auth != "officer" || n.by != bySession || !n.varies {
		problems = append(problems, fmt.Sprintf("/api/ is recorded as %+v", n))
	}
	for path, session := range fallbackPaths {
		for _, c := range p.callers {
			if !officer.tries(c) {
				continue
			}
			want := http.StatusNotFound
			if session && c.by != bySession {
				want = http.StatusUnauthorized
			}
			if got := p.status("GET "+path, "", c); got != want {
				problems = append(problems, fmt.Sprintf("%s as %s: %d, want %d", path, c.name, got, want))
			}
		}
	}
	return problems
}

// TestRouteAuthorizationMatrixNeedsMatchTheAnswers: each route lets in and refuses the callers its
// need says, but for the probes in otherwise. An andMore that no probe runs into is not checked here;
// devauth_on_test.go has the developer sign-in's.
func TestRouteAuthorizationMatrixNeedsMatchTheAnswers(t *testing.T) {
	t.Parallel()
	p := newProber(t)
	needs := p.srv.routes(http.NewServeMux())
	for _, pattern := range slices.Sorted(maps.Keys(needs)) {
		for _, problem := range p.problems(pattern, needs[pattern]) {
			t.Error(problem)
		}
	}

	for name, answers := range otherwise {
		pattern, body, own := strings.Cut(name, " {\"")
		n := needs[pattern]
		made := n.varies && (!own || probeBodies[pattern] == "{\""+body)
		for who, status := range answers {
			if !made || !slices.ContainsFunc(p.callers, func(c caller) bool { return c.name == who && n.expected(c) != status }) {
				t.Errorf("%s as %s: otherwise has a probe that is not made, or that the need %+v already covers", name, who, n)
			}
		}
	}
	for pattern := range unavailable {
		if n, ok := needs[pattern]; !ok || pattern == "/api/" || n.by == bySignature || n.by == byChannel {
			t.Errorf("unavailable has %s, which is no route or is tried another way", pattern)
		}
	}

	// A wrong need shows in the answers.
	for _, wrong := range []struct {
		pattern string
		n       need
	}{
		{"GET /api/me", public},
		{"GET /api/me", owner},
		{"GET /api/me", officer.browserOnly()},
		{"GET /api/me", officer.orToken("agent:jobs")},
		{"GET /api/health", officer},
		{"GET /api/settings/backups", holds(auth.ManageConnections)},
		{"GET /api/admin/tokens", officer},
		{"GET /api/admin/tokens", owner},
		{"GET /api/admin/tokens", holds(auth.EditOfficers)},
		{"POST /api/admin/owners/transfer", holds(auth.Admin)},
		{"POST /api/ingest/luma", serviceToken("agent:jobs")},
		{"GET /api/orgcal/events", officer},
		{"GET /api/orgcal/events", officer.orToken("calendar:write")},
		{"GET /api/portal/mentor", portalUser("builder")},
		{"GET /api/portal/mentor", portalUser("")},
		{"POST /mcp", officer},
		{"POST /auth/logout", officer},
		{"GET /api/requests/{id}", public},
		{"POST /api/ingest/buildspace-launchpad", serviceToken("ingest:buildspace")},
		{"GET /api/bot/launchpad-roles", serviceToken("bot:launchpad-roles")},
		{"GET /api/bot/settings", serviceToken("bot:settings")},
		{"POST /api/bot/settings/current", serviceToken("bot:settings")},
		{"GET /api/settings/discord-bot", owner},
		{"GET /api/agent/jobs", serviceToken("agent:jobs")},
		{"POST /api/admin/tokens", holds(auth.AuditLogAndTokens)},
		{"/api/", officer},
		{"/api/", public.andMore()},
		{"GET /auth/org-google/callback", holds(auth.ManageConnections).andMore()},
		{"GET /auth/drive-google/callback", holds(auth.ManageConnections).andMore()},
		{"POST /api/members/{id}/remove", holds(auth.EditOfficers).andMore()},
		{orgHookPath, signed},
		{orgHookPath, public},
		{"POST " + lumasync.HookPath, channel},
		{"POST " + lumasync.HookPath, public},
	} {
		if len(p.problems(wrong.pattern, wrong.n)) == 0 {
			t.Errorf("%s: the wrong need %+v was not noticed", wrong.pattern, wrong.n)
		}
	}

	// So does a wrong answer, also where the need has andMore.
	const ingest = "/api/ingest/buildspace-launchpad"
	right := p.h
	for _, wrong := range []struct {
		pattern, path string
		status        int
	}{
		{"POST " + ingest, ingest, 403}, // refuses the right token too
		{"POST " + ingest, ingest, 400}, // lets everyone in
		{"POST " + ingest, ingest, 503}, // to those let in, as below
		{"/api/", "/api/portal/missing", 500},
		{"/api/", "/api/portal/missing", 401},
		{"/api/", "/api/missing", 404},
	} {
		p.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != wrong.path {
				right.ServeHTTP(w, r)
				return
			}
			status := wrong.status
			if status == 503 {
				rec := httptest.NewRecorder()
				right.ServeHTTP(rec, r)
				if rec.Code == 401 || rec.Code == 403 {
					status = rec.Code
				}
			}
			w.WriteHeader(status)
		})
		if len(p.problems(wrong.pattern, needs[wrong.pattern])) == 0 {
			t.Errorf("%s: a wrong %d at %s was not noticed", wrong.pattern, wrong.status, wrong.path)
		}
	}
}
