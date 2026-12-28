package api

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// The seeded officers' made-up Discord IDs.
const (
	discordOwner  = "100000000000000005"
	discordPriya  = "100000000000000002"
	discordMarcus = "100000000000000003"
	discordAva    = "100000000000000004"
	discordRiley  = "100000000000000006"
)

const dobbyBase = "/api/agent/dobby"

var dobbyScopes = []string{"dobby:read", "dobby:write", "dobby:requests"}

func (e *testEnv) dobbyToken(scopes ...string) (id, secret string) {
	e.t.Helper()
	r := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "Dobby", "scopes": scopes}, e.owner()))
	return r.str("token", "id"), r.str("plaintext")
}

// newDobbyEnv has no limits, since the clock stands still. TestDobbyLimits puts them back.
func newDobbyEnv(t *testing.T) *testEnv {
	t.Helper()
	e := newEnv(t)
	e.srv.dobbyLimit = newDobbyLimits(-1, -1, -1, -1, e.cfg.Now)
	t.Cleanup(e.srv.WaitBackground)
	return e
}

// dobby is a token acting for an officer, with an Idempotency-Key when key isn't "".
func dobby(token, discordID, key string) actor {
	h := map[string]string{}
	if discordID != "" {
		h[dobbyOfficerHeader] = discordID
	}
	if key != "" {
		h["Idempotency-Key"] = key
	}
	return withHeaders(bearer(token), h)
}

// dobbyRoutes are the registered routes under /api/agent/dobby, with the scope of each.
func dobbyRoutes(e *testEnv) map[string]string {
	out := map[string]string{}
	for pattern, n := range e.srv.routes(http.NewServeMux()) {
		if strings.Contains(pattern, dobbyBase) {
			out[pattern] = strings.Join(n.scopes, ",")
		}
	}
	return out
}

var pathParam = regexp.MustCompile(`\{\w+\}`)

func (e *testEnv) dobbyCall(pattern string, who actor) reply {
	method, path, _ := strings.Cut(pattern, " ")
	return e.do(method, pathParam.ReplaceAllString(path, "missing"), nil, who)
}

func TestDobbyRoutesNeedTheirToken(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	routes := dobbyRoutes(e)
	if len(routes) != 28 {
		t.Errorf("%d Dobby routes; docs/integrations.md#dobby lists 28", len(routes))
	}
	issue := func(scopes ...string) string { _, secret := e.dobbyToken(scopes...); return secret }
	all := issue(dobbyScopes...)
	revokedID, revoked := e.dobbyToken(dobbyScopes...)
	e.mustOK(e.do("DELETE", "/api/admin/tokens/"+revokedID, nil, e.owner()))
	expiredID, expired := e.dobbyToken(dobbyScopes...)
	e.exec(`UPDATE service_tokens SET expires_at = ? WHERE id = ?`, e.clock.UnixMilli(), expiredID)
	// Made while its creator could, by somebody who has left since.
	goneID, gone := e.dobbyToken(dobbyScopes...)
	e.exec(`UPDATE service_tokens SET created_by = 'user-riley' WHERE id = ?`, goneID)
	e.exec(`UPDATE users SET active = 0 WHERE id = 'user-riley'`)
	limitedID, limited := e.dobbyToken(dobbyScopes...)
	e.exec(`INSERT INTO subteams(id, name) VALUES('tokens-only', 'Tokens only')`)
	e.exec(`INSERT INTO team_permissions(subteam_id, permission) VALUES('tokens-only', 'audit_log_and_tokens')`)
	e.exec(`INSERT INTO officer_subteams(user_id, subteam_id) VALUES('user-ava', 'tokens-only')`)
	e.exec(`UPDATE service_tokens SET created_by = 'user-ava' WHERE id = ?`, limitedID)

	// Scopes nobody can put together any more, on a token from before that rule.
	mixed := func(scopes []string) string {
		id, secret := e.dobbyToken("dobby:read")
		list, _ := json.Marshal(scopes)
		e.exec(`UPDATE service_tokens SET scopes = ? WHERE id = ?`, string(list), id)
		return secret
	}

	for _, pattern := range slices.Sorted(maps.Keys(routes)) {
		scope := routes[pattern]
		var others []string
		for _, s := range serviceScopes {
			if s != scope {
				others = append(others, s)
			}
		}
		for name, c := range map[string]struct {
			token string
			want  int
		}{
			"missing": {"", 401}, "unknown": {"nonsense", 401}, "expired": {expired, 401}, "revoked": {revoked, 401},
			"inactive creator": {gone, 401}, "every other scope": {mixed(others), 403},
		} {
			expectStatus(t, pattern+" with token: "+name, e.dobbyCall(pattern, dobby(c.token, discordPriya, "key-refused")), c.want)
		}
		if r := e.dobbyCall(pattern, dobby(all, discordPriya, "key-let-in")); r.Status == 401 || r.Status == 403 || r.Status >= 500 {
			t.Errorf("%s with the right token: %d %s", pattern, r.Status, r.Raw)
		}
		// A session is no token, and doesn't add to one.
		expectStatus(t, pattern+" signed in", e.dobbyCall(pattern, withHeaders(e.owner(), map[string]string{dobbyOfficerHeader: discordPriya})), 401)
		// Acting as any officer takes a creator who may grant any permission.
		want := 403
		if scope == "dobby:read" {
			want = e.dobbyCall(pattern, dobby(all, discordPriya, "key-limited")).Status
		}
		expectStatus(t, pattern+" with a limited creator's token", e.dobbyCall(pattern, dobby(limited, discordPriya, "key-limited")), want)
	}
	if n := e.scalar(`SELECT count(*) FROM dobby_requests`); n != int64(0) {
		t.Errorf("%v refused requests were recorded", n)
	}
	expectStatus(t, "a limited creator can't make one", e.post("/api/admin/tokens", map[string]any{"name": "Dobby", "scopes": []string{"dobby:write"}}, e.as("user-ava")), 403)
}

func TestDobbyNamesAnActiveOfficer(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	_, token := e.dobbyToken(dobbyScopes...)
	e.exec(`UPDATE users SET active = 0 WHERE id = 'user-riley'`)
	e.exec(`INSERT INTO invites(id, name, discord_id, invited_by, method, token_hash, accepted_at, user_id) VALUES('dobby-invite', 'Ava', ?, 'user-leadership', 'link', 'dobby-hash', 1, 'user-ava')`, "188888888888888888")
	for pattern, scope := range dobbyRoutes(e) {
		forSomebody := scope != "dobby:read" || strings.HasSuffix(pattern, "/officers/check")
		missing := e.dobbyCall(pattern, dobby(token, "", "key-nobody"))
		if forSomebody {
			expectStatus(t, pattern+" for nobody", missing, 403)
		} else if missing.Status == 403 {
			t.Errorf("%s needs an officer: %s", pattern, missing.Raw)
		}
		// Signed in, but the token names nobody: the session is not used instead.
		if forSomebody {
			both := dobby(token, "", "key-nobody")
			both.cookie = e.login("user-priya")
			expectStatus(t, pattern+" for nobody, signed in", e.dobbyCall(pattern, both), 403)
		}
		unknown := e.dobbyCall(pattern, dobby(token, "199999999999999999", "key-unknown"))
		inactive := e.dobbyCall(pattern, dobby(token, discordRiley, "key-inactive"))
		expectStatus(t, pattern+" for a stranger", unknown, 403)
		expectStatus(t, pattern+" for a former officer", inactive, 403)
		if string(unknown.Raw) != string(inactive.Raw) {
			t.Errorf("%s tells a former officer from a stranger: %s, %s", pattern, unknown.Raw, inactive.Raw)
		}
		expectStatus(t, pattern+" for a name", e.dobbyCall(pattern, dobby(token, "user-priya", "key-name")), 403)
		expectStatus(t, pattern+" for two", e.dobbyCall(pattern, dobby(token, discordPriya+", "+discordMarcus, "key-two")), 403)
		if r := e.dobbyCall(pattern, dobby(token, discordAva, "key-pending")); r.Status != 403 || r.str("error", "code") != "onboarding_required" {
			t.Errorf("%s before onboarding: %d %s", pattern, r.Status, r.Raw)
		}
	}
}

// keys lists an object's fields.
func keys(v any) string {
	m, _ := v.(map[string]any)
	return strings.Join(slices.Sorted(maps.Keys(m)), " ")
}

func wantKeys(t *testing.T, what string, v any, want string) {
	t.Helper()
	fields := strings.Fields(want)
	slices.Sort(fields)
	if got := keys(v); got != strings.Join(fields, " ") {
		t.Errorf("%s has fields %q, want %q", what, got, strings.Join(fields, " "))
	}
}

const dobbyEventFields = "id name status startsAt endsAt tentativeFrom tentativeTo location capacity lumaUrl lead hosts hostTeams design purchases rsvps updatedAt"

func TestDobbyReads(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	_, token := e.dobbyToken("dobby:read")
	who := dobby(token, "", "")
	e.mustOK(e.post("/api/requests", with(purchase, "submit", true, "eventId", "event-hack-night", "neededBy", "2026-11-05"), e.officer()))
	e.mustOK(e.post("/api/requests", with(purchase, "eventId", "event-hack-night", "neededBy", "2026-11-01"), e.officer())) // a draft stays private
	e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "Board", "description": "Write to desk@example.org", "startsAt": "2026-11-03T18:00:00-08:00", "endsAt": "2026-11-03T19:00:00-08:00",
		"sendInvites": false, "invitees": []any{map[string]any{"kind": "email", "ref": "guest@example.org"}}}, e.officer()))
	e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "Weekly", "startsAt": "2026-11-02T18:00:00-08:00", "endsAt": "2026-11-02T19:00:00-08:00",
		"rrule": "RRULE:FREQ=WEEKLY;COUNT=3", "sendInvites": false}, e.officer()))
	e.exec(`UPDATE users SET active = 0 WHERE id = 'user-riley'`)

	read := map[string]reply{}
	for name, path := range map[string]string{"events": "/events", "event": "/events/event-hack-night", "programs": "/programs", "projects": "/projects",
		"calendar": "/calendar?from=2026-11-01&to=2026-12-01", "officers": "/officers", "changes": "/changes"} {
		read[name] = e.mustOK(e.get(dobbyBase+path, who))
		if strings.Contains(string(read[name].Raw), "@") {
			t.Errorf("%s has an email address: %s", name, read[name].Raw)
		}
		// An officer sees what nobody sees: no less, no more.
		if as := e.mustOK(e.get(dobbyBase+path, dobby(token, discordMarcus, ""))); string(as.Raw) != string(read[name].Raw) {
			t.Errorf("%s differs for an officer", name)
		}
	}

	wantKeys(t, "events", read["events"].Body, "items nextCursor")
	wantKeys(t, "event in the list", read["events"].at("items", 0), dobbyEventFields)
	ev := read["event"]
	wantKeys(t, "event answer", ev.Body, "event")
	wantKeys(t, "event", ev.at("event"), dobbyEventFields)
	wantKeys(t, "lead", ev.at("event", "lead"), "id name")
	wantKeys(t, "design", ev.at("event", "design"), "indicator open dueDate")
	wantKeys(t, "purchases", ev.at("event", "purchases"), "waiting approved done neededBy")
	wantKeys(t, "rsvps", ev.at("event", "rsvps"), "registered checkedIn")
	if ev.str("event", "lead", "id") != "user-ava" || ev.str("event", "design", "indicator") != "requested" || ev.num("event", "design", "open") < 1 || ev.str("event", "design", "dueDate") != "2026-11-06" {
		t.Errorf("readiness: %s", ev.Raw)
	}
	if ev.num("event", "purchases", "waiting") < 1 || ev.str("event", "purchases", "neededBy") != "2026-11-05" || ev.num("event", "rsvps", "registered") != 44 {
		t.Errorf("purchases or guests: %s", ev.Raw)
	}
	expectStatus(t, "an unknown event", e.get(dobbyBase+"/events/nothing", who), 404)
	if r := e.mustOK(e.get(dobbyBase+"/events?when=upcoming&limit=1", who)); len(r.list("items")) != 1 {
		t.Errorf("one upcoming event: %s", r.Raw)
	}

	if len(read["projects"].list("projects")) == 0 {
		t.Error("no projects")
	}
	wantKeys(t, "project", read["projects"].at("projects", 0), "id name description track stage cohort updatedAt")
	wantKeys(t, "programs", read["programs"].Body, "programs")
	for _, p := range read["programs"].list("programs") {
		wantKeys(t, "program", p, "id name track weekday startTime durationMin location startsOn endsOn exceptions")
	}
	editable := map[string]bool{}
	for _, m := range read["calendar"].list("items") {
		wantKeys(t, "calendar item", m, "id calendarKey title startsAt endsAt allDay tentativeFrom tentativeTo location kind done sourceKind sourceId sendInvites guests editable updatedAt")
		item := m.(map[string]any)
		editable[item["title"].(string)] = item["editable"].(bool)
	}
	if single, there := editable["Board"]; !there || !single {
		t.Errorf("the single meeting: %v", editable)
	}
	if weekly, there := editable["Weekly"]; !there || weekly {
		t.Errorf("the repeating meeting: %v", editable)
	}
	for _, query := range []string{"", "?from=2026-11-01", "?from=2026-12-01&to=2026-11-01", "?from=2026-11-01&to=2028-11-01", "?from=2026-11-01&to=2026-12-01&mine=1"} {
		expectStatus(t, "calendar"+query, e.get(dobbyBase+"/calendar"+query, who), 400)
	}

	for _, o := range read["officers"].list("officers") {
		wantKeys(t, "officer", o, "id discordId name teams active")
		o := o.(map[string]any)
		if o["id"] == "user-riley" && (o["active"] != false || o["discordId"] != nil || o["name"] != store.FormerOfficer || len(o["teams"].([]any)) != 0) {
			t.Errorf("a former officer: %v", o)
		}
		if o["id"] == "user-priya" && (o["active"] != true || o["discordId"] != discordPriya) {
			t.Errorf("an officer: %v", o)
		}
	}
}

func TestDobbyChanges(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	_, readOnly := e.dobbyToken("dobby:read")
	bothID, both := e.dobbyToken("dobby:read", "dobby:requests")
	since := func(token, cursor string) reply {
		t.Helper()
		return e.mustOK(e.get(dobbyBase+"/changes?cursor="+cursor, dobby(token, "", "")))
	}
	first := e.mustOK(e.get(dobbyBase+"/changes", dobby(both, "", "")))
	wantKeys(t, "changes", first.Body, "items cursor more reset")
	if first.at("reset") != true || len(first.list("items")) != 0 {
		t.Fatalf("first call: %s", first.Raw)
	}
	cursor := first.str("cursor")
	if r := since(both, cursor); r.at("reset") != false || r.str("cursor") != cursor || len(r.list("items")) != 0 {
		t.Errorf("nothing new: %s", r.Raw)
	}
	if r := since(both, "forged"); r.at("reset") != true || r.str("cursor") != cursor {
		t.Errorf("an unknown cursor: %s", r.Raw)
	}

	e.mustOK(e.do("PATCH", "/api/events/event-founder-talk", map[string]any{"status": "completed"}, e.officer()))
	id := e.mustOK(e.post("/api/requests", with(purchase, "eventId", "event-hack-night"), e.officer())).str("request", "id")
	if r := since(both, cursor); len(r.list("items")) != 1 || r.str("items", 0, "type") != "event" {
		t.Errorf("a draft is private: %s", r.Raw)
	}
	e.mustOK(e.post("/api/requests/"+id+"/submit", nil, e.officer()))
	e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, e.director()))
	e.exec(`INSERT INTO audit_log(id, action, entity_type, entity_id, created_at) VALUES('dobby-ledger', 'x', 'journal_entry', 'secret-entry', 1), ('dobby-member', 'x', 'member', 'secret-member', 1)`)

	list := func(r reply) (out []string) {
		for _, i := range r.list("items") {
			wantKeys(t, "change", i, "type id officerId")
			i := i.(map[string]any)
			out = append(out, fmt.Sprint(i["type"], " ", i["id"], " ", i["officerId"]))
		}
		return out
	}
	want := []string{"event event-founder-talk <nil>", "purchase_request " + id + " user-priya", "event event-hack-night <nil>"}
	r := since(both, cursor)
	if got := list(r); !slices.Equal(got, want) {
		t.Errorf("changes %q, want %q", got, want)
	}
	if r.str("cursor") != "dobby-member" {
		t.Errorf("the cursor passes what is left out: %s", r.Raw)
	}
	if got := list(since(readOnly, cursor)); !slices.Equal(got, []string{want[0], want[2]}) {
		t.Errorf("a token without dobby:requests is told %q", got)
	}

	// Its creator lost Admin: the requests' own routes refuse the token, so the feed leaves them out.
	e.exec(`INSERT INTO subteams(id, name) VALUES('tokens-only', 'Tokens only')`)
	e.exec(`INSERT INTO team_permissions(subteam_id, permission) VALUES('tokens-only', 'audit_log_and_tokens')`)
	e.exec(`INSERT INTO officer_subteams(user_id, subteam_id) VALUES('user-ava', 'tokens-only')`)
	e.exec(`UPDATE service_tokens SET created_by = 'user-ava' WHERE id = ?`, bothID)
	expectStatus(t, "requests after Admin is lost", e.get(dobbyBase+"/purchase-requests", dobby(both, discordPriya, "")), 403)
	if got := list(since(both, cursor)); !slices.Equal(got, []string{want[0], want[2]}) {
		t.Errorf("a token whose creator lost Admin is told %q", got)
	}

	for i := range dobbyChangesPage + 1 {
		e.exec(`INSERT INTO audit_log(id, action, entity_type, entity_id, created_at) VALUES(?, 'x', 'event', ?, 1)`, fmt.Sprintf("bulk-%d", i), fmt.Sprintf("bulk-event-%d", i))
	}
	page := since(both, "dobby-member")
	rest := since(both, page.str("cursor"))
	if page.at("more") != true || len(page.list("items")) != dobbyChangesPage || rest.at("more") != false || len(rest.list("items")) != 1 {
		t.Errorf("pages of %d and %d", len(page.list("items")), len(rest.list("items")))
	}
}

func TestDobbyEventAndProjectChanges(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	tokenID, token := e.dobbyToken(dobbyScopes...)
	const path = dobbyBase + "/events/event-hack-night"
	at := func() string { return e.mustOK(e.get(path, dobby(token, "", ""))).str("event", "updatedAt") }
	patch := func(path, officer, key string, body map[string]any) reply {
		e.clock = e.clock.Add(time.Second)
		return e.do("PATCH", path, body, dobby(token, officer, key))
	}
	read := at()
	body := map[string]any{"expectedUpdatedAt": read, "location": "Room 5", "capacity": 80}
	r := e.mustOK(patch(path, discordMarcus, "event-key-1", body))
	wantKeys(t, "answer", r.Body, "event")
	wantKeys(t, "event", r.at("event"), dobbyEventFields)
	if r.str("event", "location") != "Room 5" || r.num("event", "capacity") != 80 || r.str("event", "name") != "Hack Night" {
		t.Errorf("changed event: %s", r.Raw)
	}
	if got := e.scalar(`SELECT actor_user_id || ' ' || actor_token_id || ' ' || (actor_agent_id IS NULL) FROM audit_log WHERE action = 'event.updated' ORDER BY rowid DESC LIMIT 1`); got != "user-marcus "+tokenID+" 1" {
		t.Errorf("audited as %v", got)
	}
	if e.scalar(`SELECT last_used_at FROM service_tokens WHERE id = ?`, tokenID) != e.clock.UnixMilli() {
		t.Error("the token's use was not recorded")
	}
	audits := e.scalar(`SELECT count(*) FROM audit_log`)
	if again := e.mustOK(patch(path, discordMarcus, "event-key-1", body)); string(again.Raw) != string(r.Raw) {
		t.Errorf("a repeat answers %s", again.Raw)
	}
	expectStatus(t, "what it was read as is gone", patch(path, discordMarcus, "event-key-2", body), 409)
	expectStatus(t, "the key for another change", patch(path, discordMarcus, "event-key-1", with(body, "capacity", 81)), 409)
	expectStatus(t, "the key for another event", patch(dobbyBase+"/events/event-kickoff", discordMarcus, "event-key-1", body), 409)
	expectStatus(t, "no key", patch(path, discordMarcus, "", body), 400)
	expectStatus(t, "a short key", patch(path, discordMarcus, "short", body), 400)
	fresh := map[string]any{"expectedUpdatedAt": at()}
	expectStatus(t, "only the host hands an event over", patch(path, discordMarcus, "event-key-3", with(fresh, "hostUserId", "user-marcus")), 403)
	expectStatus(t, "nothing to change", patch(path, discordMarcus, "event-key-4", fresh), 400)
	expectStatus(t, "no expectedUpdatedAt", patch(path, discordMarcus, "event-key-5", map[string]any{"location": "x"}), 400)
	expectStatus(t, "the handler's own rules", patch(path, discordMarcus, "event-key-6", with(fresh, "capacity", 0)), 400)
	expectStatus(t, "an unknown event", patch(dobbyBase+"/events/nothing", discordMarcus, "event-key-7", with(fresh, "location", "x")), 404)
	for _, field := range []string{"status", "designNeed", "lumaUrl", "lumaId", "noLuma", "description", "url", "Location", "hostSubteamId"} {
		expectStatus(t, "field "+field, patch(path, discordMarcus, "event-key-field", with(fresh, field, "cancelled")), 400)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log`); n != audits {
		t.Errorf("a refused or repeated change was audited: %v, %v", n, audits)
	}
	if r := e.mustOK(patch(path, discordAva, "event-key-3", with(fresh, "hostUserId", "user-marcus"))); r.str("event", "lead", "id") != "user-marcus" {
		t.Errorf("the host's own change, with a key another officer used: %s", r.Raw)
	}

	const project = dobbyBase + "/projects/bs-moss"
	projectAt := func() string {
		return isoMs(e.scalar(`SELECT updated_at FROM buildspace_launchpad_projects WHERE id = 'bs-moss'`).(int64))
	}
	was := map[string]any{"expectedUpdatedAt": projectAt(), "stage": "Demo-ready"}
	p := e.mustOK(patch(project, discordMarcus, "project-key-1", was))
	wantKeys(t, "project", p.at("project"), "id name description track stage cohort updatedAt")
	if p.str("project", "stage") != "Demo-ready" || p.str("project", "name") != "Moss" || !strings.HasPrefix(p.str("project", "description"), "A calmer way") {
		t.Errorf("project: %s", p.Raw)
	}
	kept := e.mustOK(e.get("/api/buildspace-launchpad", e.officer()))
	for _, v := range kept.list("projects") {
		if v := v.(map[string]any); v["id"] == "bs-moss" && (len(v["links"].([]any)) != 1 || len(v["mentorIds"].([]any)) != 1) {
			t.Errorf("links and mentors must stay: %v", v)
		}
	}
	e.mustOK(patch(project, discordMarcus, "project-key-1", was))
	expectStatus(t, "a stale project", patch(project, discordMarcus, "project-key-2", was), 409)
	expectStatus(t, "an unknown stage", patch(project, discordMarcus, "project-key-3", map[string]any{"expectedUpdatedAt": projectAt(), "stage": "Done"}), 400)
	expectStatus(t, "mentors", patch(project, discordMarcus, "project-key-3", map[string]any{"expectedUpdatedAt": projectAt(), "mentorIds": []string{}}), 400)
	expectStatus(t, "an unknown project makes none", patch(dobbyBase+"/projects/nothing", discordMarcus, "project-key-4", was), 404)
}

func TestDobbyMeetings(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	tokenID, token := e.dobbyToken(dobbyScopes...)
	send := func(method, path, key string, body any) reply {
		e.clock = e.clock.Add(time.Second)
		return e.do(method, dobbyBase+path, body, dobby(token, discordPriya, key))
	}
	meeting := map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-marcus"}}}
	r := e.mustOK(send("POST", "/meetings", "meeting-key-1", meeting))
	wantKeys(t, "meeting", r.at("meeting"), "id calendarKey title startsAt endsAt allDay tentativeFrom tentativeTo location kind done sourceKind sourceId sendInvites guests editable updatedAt")
	id := r.str("meeting", "id")
	if r.at("meeting", "sendInvites") != false || r.at("meeting", "editable") != true {
		t.Errorf("a new meeting: %s", r.Raw)
	}
	if again := e.mustOK(send("POST", "/meetings", "meeting-key-1", meeting)); again.str("meeting", "id") != id {
		t.Errorf("a repeat made another: %s", again.Raw)
	}
	if n := e.scalar(`SELECT count(*) FROM org_cal_events WHERE title = 'Planning'`); n != int64(1) {
		t.Errorf("%v meetings", n)
	}
	if got := e.scalar(`SELECT actor_user_id || ' ' || actor_token_id FROM audit_log WHERE entity_type = 'org_cal_event' AND entity_id = ?`, id); got != "user-priya "+tokenID {
		t.Errorf("audited as %v", got)
	}
	expectStatus(t, "an email address", send("POST", "/meetings", "meeting-key-2", with(meeting, "invitees", []any{map[string]any{"kind": "email", "ref": "guest@example.org"}})), 400)
	expectStatus(t, "a locked calendar", send("POST", "/meetings", "meeting-key-2", with(meeting, "calendarKey", "events")), 403)
	expectStatus(t, "a repeating one", send("POST", "/meetings", "meeting-key-2", with(meeting, "rrule", "RRULE:FREQ=DAILY;COUNT=2")), 400)
	expectStatus(t, "a deadline", send("POST", "/meetings", "meeting-key-2", with(meeting, "kind", "deadline")), 400)

	at := r.str("meeting", "updatedAt")
	r = e.mustOK(send("PATCH", "/meetings/"+id, "meeting-key-3", map[string]any{"expectedUpdatedAt": at, "title": "Planning 2", "sendInvites": true}))
	if r.str("meeting", "title") != "Planning 2" || r.at("meeting", "sendInvites") != true {
		t.Errorf("changed: %s", r.Raw)
	}
	expectStatus(t, "stale", send("PATCH", "/meetings/"+id, "meeting-key-4", map[string]any{"expectedUpdatedAt": at, "title": "Planning 3"}), 409)
	at = r.str("meeting", "updatedAt")
	expectStatus(t, "its guests are emailed, or not?", send("PATCH", "/meetings/"+id, "meeting-key-4", map[string]any{"expectedUpdatedAt": at, "title": "Planning 3"}), 400)
	expectStatus(t, "its guests stay", send("PATCH", "/meetings/"+id, "meeting-key-4", map[string]any{"expectedUpdatedAt": at, "sendInvites": true, "invitees": []any{}}), 400)
	if n := e.scalar(`SELECT count(*) FROM org_cal_invitees WHERE event_id = ?`, id); n != int64(1) {
		t.Errorf("%v guests are left", n)
	}

	expectStatus(t, "delete unread", send("DELETE", "/meetings/"+id, "meeting-key-5", nil), 400)
	gone := "/meetings/" + id + "?expectedUpdatedAt=" + at
	e.mustOK(send("DELETE", gone, "meeting-key-5", nil))
	e.mustOK(send("DELETE", gone, "meeting-key-5", nil))
	expectStatus(t, "deleted already", send("DELETE", gone, "meeting-key-6", nil), 404)

	for name, item := range map[string]map[string]any{
		"weekly":     {"calendarKey": "internal", "title": "Weekly", "startsAt": "2026-11-23T18:00:00Z", "endsAt": "2026-11-23T19:00:00Z", "rrule": "RRULE:FREQ=WEEKLY;COUNT=3"},
		"a deadline": {"calendarKey": "internal", "title": "Grant due", "startsAt": "2026-11-23", "endsAt": "2026-11-24", "kind": "deadline"},
	} {
		made := e.mustOK(e.post("/api/orgcal/events", item, e.officer()))
		id, at := made.str("event", "id"), isoMs(made.num("event", "updatedAt"))
		expectStatus(t, name+" changed", send("PATCH", "/meetings/"+id, "meeting-key-7", map[string]any{"expectedUpdatedAt": at, "title": "x", "sendInvites": false}), 403)
		expectStatus(t, name+" deleted", send("DELETE", "/meetings/"+id+"?expectedUpdatedAt="+at, "meeting-key-7", nil), 403)
	}
	e.mustOK(e.do("PATCH", "/api/events/event-hack-night", map[string]any{"location": "Room 5"}, e.officer()))
	locked := e.scalar(`SELECT id FROM org_cal_events WHERE source_kind = 'event' AND deleted_at IS NULL LIMIT 1`).(string)
	expectStatus(t, "an event's own date", send("DELETE", "/meetings/"+locked+"?expectedUpdatedAt="+at, "meeting-key-7", nil), 403)
}

const dobbyPurchaseFields = "id number type title vendor status totalCents eventId neededBy submittedAt decidedAt comment attachments updatedAt"

// dobbyPurchaseBody is purchase without what Dobby can't send.
func dobbyPurchaseBody() map[string]any {
	body := maps.Clone(purchase)
	delete(body, "functionalClass")
	return body
}

func TestDobbyPurchaseRequests(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	tokenID, token := e.dobbyToken("dobby:requests")
	send := func(path, officer, key string, body any) reply {
		return e.post(dobbyBase+path, body, dobby(token, officer, key))
	}
	see := func(path, officer string) reply { return e.get(dobbyBase+path, dobby(token, officer, "")) }

	options := e.mustOK(see("/request-options", discordPriya))
	wantKeys(t, "options", options.Body, "expenseAccounts funds")
	wantKeys(t, "account", options.at("expenseAccounts", 0), "id name")
	wantKeys(t, "fund", options.at("funds", 0), "id name")

	r := e.mustOK(send("/purchase-requests", discordMarcus, "buy-key-1", dobbyPurchaseBody()))
	wantKeys(t, "answer", r.Body, "request")
	wantKeys(t, "request", r.at("request"), dobbyPurchaseFields)
	id := r.str("request", "id")
	if r.str("request", "status") != "draft" || r.num("request", "totalCents") != 10000 {
		t.Errorf("a draft: %s", r.Raw)
	}
	if again := e.mustOK(send("/purchase-requests", discordMarcus, "buy-key-1", dobbyPurchaseBody())); again.str("request", "id") != id {
		t.Errorf("a repeat made another: %s", again.Raw)
	}
	if got := e.scalar(`SELECT group_concat(requester_id) FROM purchase_requests WHERE title = 'API test'`); got != "user-marcus" {
		t.Errorf("requests of %v, want one of user-marcus", got)
	}
	if got := e.scalar(`SELECT actor_user_id || ' ' || actor_token_id FROM audit_log WHERE entity_type = 'purchase_request' AND entity_id = ?`, id); got != "user-marcus "+tokenID {
		t.Errorf("audited as %v", got)
	}
	expectStatus(t, "the key for another request", send("/purchase-requests", discordMarcus, "buy-key-1", with(dobbyPurchaseBody(), "title", "Other")), 409)
	expectStatus(t, "a field Dobby can't send", send("/purchase-requests", discordMarcus, "buy-key-2", with(dobbyPurchaseBody(), "functionalClass", "program")), 400)
	expectStatus(t, "for someone else", send("/purchase-requests", discordMarcus, "buy-key-2", with(dobbyPurchaseBody(), "requesterId", "user-priya")), 400)
	expectStatus(t, "an unknown account", send("/purchase-requests", discordMarcus, "buy-key-2", with(dobbyPurchaseBody(), "expenseAccountId", "acct-none")), 400)

	form := func(content string) formBody {
		return formBody{fields: map[string]string{"kind": "receipt"}, files: []formFile{{"file", "r.pdf", "application/pdf", "%PDF-1.4\n" + content}}}
	}
	a := e.mustOK(send("/purchase-requests/"+id+"/attachments", discordMarcus, "file-key-1", form("one")))
	wantKeys(t, "attachment", a.at("attachment"), "id requestId kind filename sizeBytes")
	if again := e.mustOK(send("/purchase-requests/"+id+"/attachments", discordMarcus, "file-key-1", form("one"))); again.str("attachment", "id") != a.str("attachment", "id") {
		t.Errorf("a repeat stored it twice: %s", again.Raw)
	}
	expectStatus(t, "the key for another file", send("/purchase-requests/"+id+"/attachments", discordMarcus, "file-key-1", form("two")), 409)
	if r := e.mustOK(see("/purchase-requests/"+id, discordMarcus)); r.num("request", "attachments") != 1 {
		t.Errorf("attachments: %s", r.Raw)
	}

	// Nobody else reaches it, whatever they may do in the dashboard: an owner can approve purchases.
	for name, officer := range map[string]string{"an owner": discordOwner, "an officer": discordPriya} {
		expectStatus(t, name+" reads it", see("/purchase-requests/"+id, officer), 404)
		expectStatus(t, name+" submits it", send("/purchase-requests/"+id+"/submit", officer, "other-key-1", nil), 404)
		expectStatus(t, name+" attaches to it", send("/purchase-requests/"+id+"/attachments", officer, "other-key-1", form("x")), 404)
	}

	e.webhooks.mu.Lock()
	e.webhooks.list = nil
	e.webhooks.mu.Unlock()
	s := e.mustOK(send("/purchase-requests/"+id+"/submit", discordMarcus, "submit-key-1", nil))
	if s.str("request", "status") != "submitted" {
		t.Errorf("submitted: %s", s.Raw)
	}
	e.mustOK(send("/purchase-requests/"+id+"/submit", discordMarcus, "submit-key-1", nil))
	expectStatus(t, "submitted already", send("/purchase-requests/"+id+"/submit", discordMarcus, "submit-key-2", nil), 409)
	for name, officer := range map[string]string{"an owner": discordOwner, "an officer": discordPriya} {
		expectStatus(t, name+" reads it once submitted", see("/purchase-requests/"+id, officer), 404)
	}
	for _, action := range []string{"approve", "deny", "transition"} {
		expectStatus(t, action, send("/purchase-requests/"+id+"/"+action, discordOwner, "decide-key-1", map[string]any{"to": "approved", "comment": "x"}), 404)
		if r := e.post("/api/requests/"+id+"/"+action, map[string]any{"to": "approved", "comment": "x"}, dobby(token, discordOwner, "decide-key-1")); r.Status != 401 {
			t.Errorf("the dashboard's own %s took a Dobby token: %d", action, r.Status)
		}
	}
	e.mustOK(e.post("/api/requests/"+id+"/deny", map[string]any{"comment": "Out of budget"}, e.director()))
	list := e.mustOK(see("/purchase-requests", discordMarcus))
	wantKeys(t, "list", list.Body, "requests")
	if list.str("requests", 0, "id") != id || list.str("requests", 0, "status") != "denied" || list.str("requests", 0, "comment") != "Out of budget" {
		t.Errorf("status: %s", list.Raw)
	}
	for _, r := range list.list("requests") {
		wantKeys(t, "listed", r, dobbyPurchaseFields)
		if owner := e.scalar(`SELECT requester_id FROM purchase_requests WHERE id = ?`, r.(map[string]any)["id"]); owner != "user-marcus" {
			t.Errorf("lists a request of %v", owner)
		}
	}
}

func TestDobbyDesignRequests(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	tokenID, token := e.dobbyToken("dobby:requests")
	who := func(key string) actor { return dobby(token, discordMarcus, key) }
	body := map[string]any{"title": "Poster", "type": "poster", "brief": "Warm", "eventId": "event-hack-night", "dueDate": "2026-11-08"}
	r := e.mustOK(e.post(dobbyBase+"/design-requests", body, who("design-key-1")))
	const fields = "id title type stage urgency dueDate eventId assignee updatedAt"
	wantKeys(t, "design request", r.at("request"), fields)
	id := r.str("request", "id")
	if again := e.mustOK(e.post(dobbyBase+"/design-requests", body, who("design-key-1"))); again.str("request", "id") != id {
		t.Errorf("a repeat made another: %s", again.Raw)
	}
	if got := e.scalar(`SELECT group_concat(requester_id) FROM design_requests WHERE title = 'Poster'`); got != "user-marcus" {
		t.Errorf("requests of %v, want one of user-marcus", got)
	}
	if got := e.scalar(`SELECT actor_user_id || ' ' || actor_token_id FROM audit_log WHERE entity_type = 'design_request' AND entity_id = ?`, id); got != "user-marcus "+tokenID {
		t.Errorf("audited as %v", got)
	}
	expectStatus(t, "a stage", e.post(dobbyBase+"/design-requests", with(body, "stage", "delivered"), who("design-key-2")), 400)
	expectStatus(t, "an unknown event", e.post(dobbyBase+"/design-requests", with(body, "eventId", "nothing"), who("design-key-2")), 400)
	list := e.mustOK(e.get(dobbyBase+"/design-requests", who("")))
	if len(list.list("requests")) != 1 {
		t.Errorf("only their own: %s", list.Raw)
	}
	wantKeys(t, "listed", list.at("requests", 0), fields)
	e.mustOK(e.get(dobbyBase+"/design-requests/"+id, who("")))
	expectStatus(t, "another officer's", e.get(dobbyBase+"/design-requests/"+id, dobby(token, discordOwner, "")), 404)
}

// Two requests at once with one key make one record.
func TestDobbyRepeatsAtOnce(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	_, token := e.dobbyToken("dobby:requests")
	var wg sync.WaitGroup
	got := make([]reply, 6)
	for i := range got {
		wg.Go(func() {
			got[i] = e.post(dobbyBase+"/purchase-requests", dobbyPurchaseBody(), dobby(token, discordMarcus, "same-key-1"))
		})
	}
	wg.Wait()
	for _, r := range got {
		if r.Status != 200 || r.str("request", "id") != got[0].str("request", "id") {
			t.Errorf("%d %s", r.Status, r.Raw)
		}
	}
	if n := e.scalar(`SELECT count(*) FROM purchase_requests WHERE title = 'API test'`); n != int64(1) {
		t.Errorf("%v requests", n)
	}
}

// What was true when the request came is checked again where it is saved.
func TestDobbyIsCheckedAgainAtCommit(t *testing.T) {
	t.Parallel()
	for change, want := range map[string]int{"revoke": 401, "expire": 401, "scope": 403, "demote creator": 403, "deactivate creator": 401, "deactivate officer": 403, "move the Discord ID": 403} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			e := newDobbyEnv(t)
			id, token := e.dobbyToken(dobbyScopes...)
			e.exec(`INSERT INTO subteams(id, name) VALUES('admins', 'Admins'), ('tokens', 'Tokens')`)
			e.exec(`INSERT INTO team_permissions(subteam_id, permission) VALUES('admins', 'admin'), ('tokens', 'audit_log_and_tokens')`)
			e.exec(`INSERT INTO officer_subteams(user_id, subteam_id) VALUES('user-ava', 'admins'), ('user-ava', 'tokens')`)
			e.exec(`UPDATE service_tokens SET created_by = 'user-ava' WHERE id = ?`, id)
			audits := e.scalar(`SELECT count(*) FROM audit_log`)
			code := pausedMutation(t, e, http.MethodPost, dobbyBase+"/purchase-requests", dobbyPurchaseBody(), dobby(token, discordMarcus, "commit-key-1"), func() {
				switch change {
				case "revoke":
					e.exec(`UPDATE service_tokens SET revoked_at = 1 WHERE id = ?`, id)
				case "expire":
					e.exec(`UPDATE service_tokens SET expires_at = 1 WHERE id = ?`, id)
				case "scope":
					e.exec(`UPDATE service_tokens SET scopes = '["dobby:read"]' WHERE id = ?`, id)
				case "demote creator":
					e.exec(`DELETE FROM officer_subteams WHERE user_id = 'user-ava' AND subteam_id = 'admins'`)
				case "deactivate creator":
					e.exec(`UPDATE users SET active = 0 WHERE id = 'user-ava'`)
				case "deactivate officer":
					e.exec(`UPDATE users SET active = 0 WHERE id = 'user-marcus'`)
				case "move the Discord ID":
					e.exec(`UPDATE users SET discord_id = '199999999999999998' WHERE id = 'user-marcus'`)
					e.exec(`UPDATE users SET discord_id = ? WHERE id = 'user-riley'`, discordMarcus)
				}
			})
			if code != want {
				t.Errorf("%d, want %d", code, want)
			}
			if n := e.scalar(`SELECT (SELECT count(*) FROM audit_log) + (SELECT count(*) FROM dobby_requests) + (SELECT count(*) FROM purchase_requests WHERE title = 'API test')`); n != audits {
				t.Errorf("something was saved: %v, want %v", n, audits)
			}
		})
	}
}

func TestDobbyKeysAreForgotten(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	_, token := e.dobbyToken("dobby:requests")
	who := dobby(token, discordMarcus, "monthly-key-1")
	first := e.mustOK(e.post(dobbyBase+"/purchase-requests", dobbyPurchaseBody(), who)).str("request", "id")
	e.clock = e.clock.Add(29 * 24 * time.Hour)
	if r := e.mustOK(e.post(dobbyBase+"/purchase-requests", dobbyPurchaseBody(), who)); r.str("request", "id") != first {
		t.Error("forgotten after 29 days")
	}
	if err := e.db.Write(context.Background(), func(w *store.Queries) error {
		return w.InsertDobbyRequest(context.Background(), store.DobbyRequest{UserID: "user-ava", Key: "later-key-1", Fingerprint: auth.SHA256Hex("x"), ResultID: "x", CreatedAt: e.clock.Add(2 * 24 * time.Hour).UnixMilli()})
	}); err != nil {
		t.Fatal(err)
	}
	if n := e.scalar(`SELECT count(*) FROM dobby_requests`); n != int64(1) {
		t.Errorf("%v keys kept, want the new one", n)
	}
}

func TestDobbyLimits(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	e.srv.dobbyLimit = newDobbyLimits(dobbyReadsPerMinute, dobbyWritesPerMinute, dobbyOfficerWritesPerMinute, dobbyChecksPerMinute, e.cfg.Now)
	_, token := e.dobbyToken(dobbyScopes...)
	_, other := e.dobbyToken(dobbyScopes...)
	n := 0
	buy := func(token, officer, key string) reply {
		if key == "" {
			n++
			key = fmt.Sprintf("limit-key-%d", n)
		}
		return e.post(dobbyBase+"/purchase-requests", dobbyPurchaseBody(), dobby(token, officer, key))
	}
	limited := func(what string, r reply) {
		t.Helper()
		if secs, err := strconv.Atoi(r.Header.Get("Retry-After")); r.Status != 429 || r.str("error", "code") != "rate_limited" || err != nil || secs < 1 || secs > 60 {
			t.Fatalf("%s: %d, Retry-After %q, %s", what, r.Status, r.Header.Get("Retry-After"), r.Raw)
		}
	}
	saved := func(want int) {
		t.Helper()
		if got := e.scalar(`SELECT count(*) FROM purchase_requests WHERE title = 'API test'`); got != int64(want) {
			t.Fatalf("%v requests saved, want %d", got, want)
		}
	}
	first := e.mustOK(buy(token, discordMarcus, "limit-first")).str("request", "id")
	for range dobbyOfficerWritesPerMinute - 1 {
		e.mustOK(buy(token, discordMarcus, ""))
	}
	limited("an officer's 11th change", buy(token, discordMarcus, ""))
	limited("an officer's 11th change, with another token", buy(other, discordMarcus, ""))
	if r := e.mustOK(buy(token, discordMarcus, "limit-first")); r.str("request", "id") != first {
		t.Error("a repeat over the limit answers with another request")
	}
	saved(dobbyOfficerWritesPerMinute)
	// One officer can't use up what the others need, and the refused ones took nothing from them.
	for range dobbyWritesPerMinute - dobbyOfficerWritesPerMinute {
		e.mustOK(buy(token, discordPriya, ""))
	}
	limited("the token's 21st change", buy(token, discordOwner, ""))
	e.mustOK(buy(other, discordOwner, ""))
	saved(dobbyWritesPerMinute + 1)

	// Reads: the two refused changes and the repeat were counted as reads, the made ones were not.
	for range dobbyReadsPerMinute - 3 {
		e.mustOK(e.get(dobbyBase+"/programs", dobby(token, "", "")))
	}
	limited("the token's 121st read", e.get(dobbyBase+"/programs", dobby(token, "", "")))
	limited("a repeat is a read too", buy(token, discordMarcus, "limit-first"))
	limited("before the officer is looked at", e.get(dobbyBase+"/programs", dobby(token, "nobody", "")))
	e.mustOK(e.get(dobbyBase+"/programs", dobby(other, "", "")))
	expectStatus(t, "a refused token has no limit to use up", e.get(dobbyBase+"/programs", dobby("nonsense", "", "")), 401)

	e.srv.WaitBackground()
	e.clock = e.clock.Add(time.Minute)
	e.mustOK(e.get(dobbyBase+"/programs", dobby(token, "", "")))
	e.mustOK(buy(token, discordMarcus, ""))
}

// A token used only for reads shows when, and a read never waits for the writer to say so.
func TestDobbyReadsShowTheTokenIsUsed(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	id, token := e.dobbyToken("dobby:read")
	used := func() any { return e.scalar(`SELECT last_used_at FROM service_tokens WHERE id = ?`, id) }
	read := func() { t.Helper(); e.mustOK(e.get(dobbyBase+"/programs", dobby(token, "", ""))) }

	free, held := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- e.db.Write(context.Background(), func(*store.Queries) error { close(held); <-free; return nil })
	}()
	<-held
	read()
	read()
	if got := used(); got != nil {
		t.Errorf("used at %v while the writer was busy", got)
	}
	close(free)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	e.srv.WaitBackground()
	first := e.clock.UnixMilli()
	if got := used(); got != first {
		t.Errorf("used at %v, want %d", got, first)
	}
	for _, step := range []struct {
		wait time.Duration
		want int64
	}{{tokenUsedEvery - time.Second, first}, {time.Second, first + tokenUsedEvery.Milliseconds()}} {
		e.clock = e.clock.Add(step.wait)
		read()
		e.srv.WaitBackground()
		if got := used(); got != step.want {
			t.Errorf("used at %v, want %d", got, step.want)
		}
	}
}
