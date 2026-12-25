package api

import (
	"context"
	"encoding/base64"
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

// expected is the refusal n promises c: 401, 403, or 0 for none. sure is false when n leaves it open.
func (n need) expected(c caller) (status int, sure bool) {
	switch {
	case n.by == byNothing:
		return 0, !n.varies
	case n.by == bySession && c.by == byToken && len(n.scopes) > 0, n.by == byToken && c.by == byToken:
		if !slices.Contains(n.scopes, c.scope) {
			return 403, true
		}
		return 0, !n.varies
	case n.by != c.by:
		if n.signedOut {
			return 0, true
		}
		return 401, true
	case n.by == byPortal:
		if _, kind, one := strings.Cut(n.auth, ":"); one && kind != c.kind {
			return 403, true
		}
	case n.by == bySession:
		if n.auth != "officer" && !c.owner && !slices.Contains(c.holds, auth.Permission(n.auth)) {
			// Another permission may do as well where the rule varies.
			return 403, !n.varies || len(c.holds) == 0
		}
		if n.browser && c.agent != nil {
			return 403, true
		}
	}
	return 0, !n.varies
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

	for _, scope := range []string{"ingest:luma", "ingest:buildspace", "agent:jobs", "calendar:read", "calendar:write"} {
		token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": scope, "scopes": []string{scope}}, e.owner())).str("plaintext")
		p.callers = append(p.callers, caller{name: "a token for " + scope, by: byToken, scope: scope, who: func() actor { return bearer(token) }})
	}
	// The same tokens, from someone with only the permission every token's creator needs.
	for _, scope := range []string{"ingest:luma", "ingest:buildspace", "agent:jobs", "calendar:read", "calendar:write"} {
		token := auth.RandomToken(32)
		if err := e.db.Write(context.Background(), func(w *store.Queries) error {
			return w.InsertToken(context.Background(), store.ServiceToken{ID: token, Name: scope, TokenHash: auth.SHA256Hex(token), Prefix: "probe",
				Scopes: []string{scope}, CreatedBy: "only audit_log_and_tokens", CreatedAt: 1})
		}); err != nil {
			t.Fatal(err)
		}
		p.callers = append(p.callers, caller{name: "a limited creator's token for " + scope, by: byToken, scope: scope, who: func() actor { return bearer(token) }})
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

// elsewhere has more paths of a route that answers some of its paths differently.
var elsewhere = map[string][]string{
	"/api/": {"/api/portal/missing", "/api/ingest/missing", "/api/agent/missing", "/api/orgcal/missing"},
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

// status calls a path of a route as c, or the usual one for "". IDs are of nothing and bodies hold next to nothing, so that a caller who is let
// in is stopped by the request itself.
func (p *prober) status(pattern, at string, c caller) int {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		method, path = http.MethodPost, pattern
	}
	path = regexp.MustCompile(`\{\w+\}`).ReplaceAllString(probeValues.Replace(path), "missing")
	if path == "/api/" {
		path += "missing"
	}
	if at != "" {
		path = at
	}
	var body io.Reader
	ctype := ""
	switch {
	case path == "/oauth/authorize" && method == http.MethodGet:
		path += "?" + p.authorize
	case path == "/oauth/authorize":
		body, ctype = strings.NewReader(p.authorize), "application/x-www-form-urlencoded"
	case path == "/api/admin/tokens" && method == http.MethodPost: // a scope that takes another permission
		body, ctype = strings.NewReader(`{"name":"Probe","scopes":["agent:jobs"]}`), "application/json"
	case method != http.MethodGet && method != http.MethodDelete:
		// A meeting without a calendar counts as one in a locked calendar, which is a 403.
		body, ctype = strings.NewReader(`{"calendarKey":"internal"}`), "application/json"
	}
	ctx := context.Background()
	if path == "/api/live" && method == http.MethodGet { // a stream lasts until its reader leaves
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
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
	if who.token != "" {
		req.Header.Set("Authorization", "Bearer "+who.token)
	}
	rec := httptest.NewRecorder()
	p.h.ServeHTTP(rec, req)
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
	problems = p.problemsAt(pattern, "", n)
	for _, by := range []credential{bySignature, byChannel} {
		if n.by == byNothing && p.delivered(pattern, by, probeSecret) {
			problems = append(problems, fmt.Sprintf("%s acts on a %s, recorded as %q", pattern, by, n.by))
		}
	}
	for _, path := range elsewhere[pattern] {
		plain := n
		plain.varies = false
		if differs := len(p.problemsAt(pattern, path, plain)) > 0; differs != n.varies {
			problems = append(problems, fmt.Sprintf("%s: %s follows another rule: %t, recorded: %t", pattern, path, differs, n.varies))
		}
	}
	return problems
}

func (p *prober) problemsAt(pattern, path string, n need) (problems []string) {
	for _, c := range p.callers {
		if !n.tries(c) {
			continue
		}
		got := p.status(pattern, path, c)
		want, sure := n.expected(c)
		refused := got == 401 || got == 403
		switch {
		case !sure:
		case want != 0 && got != want:
			problems = append(problems, fmt.Sprintf("%s as %s: %d, want %d", pattern, c.name, got, want))
		case want == 0 && (refused || got == 429 || got >= 500 && got != 503):
			problems = append(problems, fmt.Sprintf("%s as %s: %d, want to be let in", pattern, c.name, got))
		}
	}
	return problems
}

// TestRouteAuthorizationMatrixNeedsMatchTheAnswers: each route lets in and refuses the callers its
// need says. It can't tell whether a need that has andMore should, except at /api/ and, in
// devauth_on_test.go, for the developer sign-in.
func TestRouteAuthorizationMatrixNeedsMatchTheAnswers(t *testing.T) {
	t.Parallel()
	p := newProber(t)
	needs := p.srv.routes(http.NewServeMux())
	for _, pattern := range slices.Sorted(maps.Keys(needs)) {
		for _, problem := range p.problems(pattern, needs[pattern]) {
			t.Error(problem)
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
		{"GET /api/agent/jobs", serviceToken("agent:jobs")},
		{"POST /api/admin/tokens", holds(auth.AuditLogAndTokens)},
		{"/api/", officer},
		{orgHookPath, signed},
		{orgHookPath, public},
		{"POST " + lumasync.HookPath, channel},
		{"POST " + lumasync.HookPath, public},
	} {
		if len(p.problems(wrong.pattern, wrong.n)) == 0 {
			t.Errorf("%s: the wrong need %+v was not noticed", wrong.pattern, wrong.n)
		}
	}
}
