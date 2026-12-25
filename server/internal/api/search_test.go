package api

import (
	"context"
	"testing"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

func kinds(r reply) map[string]int {
	out := map[string]int{}
	for _, it := range r.list("results") {
		out[it.(map[string]any)["kind"].(string)]++
	}
	return out
}

func TestSearchFindsEventsAndRequestsForOfficers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.mustOK(e.get("/api/search?q=demo", e.officer()))
	k := kinds(r)
	if k["event"] != 1 || k["request"] != 1 || k["user"] != 0 || k["account"] != 0 {
		t.Fatalf("kinds %v in %s", k, r.Raw)
	}
	var ev, rq map[string]any
	for _, it := range r.list("results") {
		m := it.(map[string]any)
		if m["kind"] == "event" {
			ev = m
		} else {
			rq = m
		}
	}
	if ev["id"] != "event-buildspace-demo" || ev["title"] != "Buildspace + Launchpad Demo Night" || ev["href"] != "/events?id=event-buildspace-demo" || ev["subtitle"] != "2026-10-09 · Engineering Atrium" {
		t.Errorf("event hit %v", ev)
	}
	if rq["id"] != "req-0005" || rq["title"] != "Demo night banner printing" || rq["href"] != "/finance?id=req-0005" || rq["subtitle"] != "2027-0005 · FedEx Office · submitted" {
		t.Errorf("request hit %v", rq)
	}
	for _, key := range []string{"kind", "id", "title", "subtitle", "href"} {
		if _, ok := ev[key].(string); !ok {
			t.Errorf("event hit lacks string %q: %v", key, ev)
		}
	}
}

func TestSearchMatchesNumbersVendorsAndIgnoresCase(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if r := e.mustOK(e.get("/api/search?q=2027-0003", e.officer())); kinds(r)["request"] != 1 || r.str("results", 0, "id") != "req-0003" {
		t.Errorf("by number: %s", r.Raw)
	}
	if r := e.mustOK(e.get("/api/search?q=ADAFRUIT", e.officer())); r.str("results", 0, "id") != "req-0002" {
		t.Errorf("by vendor: %s", r.Raw)
	}
	if r := e.mustOK(e.get("/api/search?q=%20pizza%20", e.officer())); r.str("results", 0, "id") != "req-0001" {
		t.Errorf("trimmed query: %s", r.Raw)
	}
	if r := e.mustOK(e.get("/api/search?q=zzzz-nothing", e.officer())); len(r.list("results")) != 0 || r.at("results") == nil {
		t.Errorf("no match must be an empty array: %s", r.Raw)
	}
	// LIKE wildcards in the query are literal.
	if r := e.mustOK(e.get("/api/search?q=%25", e.officer())); len(r.list("results")) != 0 {
		t.Errorf("%% matched everything: %s", r.Raw)
	}
	if r := e.mustOK(e.get("/api/search?q=_", e.officer())); len(r.list("results")) != 0 {
		t.Errorf("_ matched everything: %s", r.Raw)
	}
}

func TestSearchShowsUsersAndAccountsOnlyToPermissionHolders(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if r := e.mustOK(e.get("/api/search?q=priya", e.officer())); kinds(r)["user"] != 0 {
		t.Errorf("officer saw users: %s", r.Raw)
	}
	r := e.mustOK(e.get("/api/search?q=priya", e.director()))
	if kinds(r)["user"] != 1 {
		t.Fatalf("director should see Priya: %s", r.Raw)
	}
	var user map[string]any
	for _, it := range r.list("results") {
		if m := it.(map[string]any); m["kind"] == "user" {
			user = m
		}
	}
	if user["title"] != "Priya Shah" || user["subtitle"] != "VP Events · priya@example.org" || user["href"] != "/officers?person=user-priya" {
		t.Errorf("user hit %v", user)
	}
	// By email, case-insensitively.
	if r := e.mustOK(e.get("/api/search?q=MARCUS@EXAMPLE", e.director())); r.str("results", 0, "title") != "Marcus Chen" {
		t.Errorf("by email: %s", r.Raw)
	}
	acc := e.mustOK(e.get("/api/search?q=checking", e.director()))
	if acc.str("results", 0, "kind") != "account" || acc.str("results", 0, "title") != "1000 Checking" || acc.str("results", 0, "subtitle") != "asset" || acc.str("results", 0, "href") != "/finance?tab=reports&report=trial-balance" {
		t.Errorf("account hit: %s", acc.Raw)
	}
	if r := e.mustOK(e.get("/api/search?q=1000", e.director())); r.str("results", 0, "id") != "acct-1000" {
		t.Errorf("by account code: %s", r.Raw)
	}
	if r := e.mustOK(e.get("/api/search?q=checking", e.officer())); len(r.list("results")) != 0 {
		t.Errorf("officer saw accounts: %s", r.Raw)
	}
}

func TestSearchRanksPrefixMatchesFirstAndHonoursLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// "hack": the event "Hack Night" starts with it; the request "Hack Night prizes" starts with it too,
	// while a request merely mentioning it in the vendor would rank lower. That request is
	// Marcus' draft, which only he and Approve purchases holders can find.
	r := e.mustOK(e.get("/api/search?q=hack", e.as("user-marcus")))
	if len(r.list("results")) < 2 || r.str("results", 0, "kind") != "event" || r.str("results", 0, "title") != "Hack Night" {
		t.Errorf("ranking: %s", r.Raw)
	}
	if r := e.mustOK(e.get("/api/search?q=a&limit=3", e.director())); len(r.list("results")) != 3 {
		t.Errorf("limit 3 returned %d", len(r.list("results")))
	}
	if r := e.mustOK(e.get("/api/search?q=a", e.director())); len(r.list("results")) > 20 {
		t.Errorf("default limit is 20, got %d", len(r.list("results")))
	}
}

func TestSearchValidatesAndRequiresSignIn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	expectStatus(t, "anonymous", e.get("/api/search?q=demo", anon), 401)
	expectStatus(t, "missing q", e.get("/api/search", e.officer()), 400)
	expectStatus(t, "blank q", e.get("/api/search?q=%20%20", e.officer()), 400)
	expectStatus(t, "limit 0", e.get("/api/search?q=a&limit=0", e.officer()), 400)
	expectStatus(t, "limit 51", e.get("/api/search?q=a&limit=51", e.officer()), 400)
	expectStatus(t, "limit 50", e.get("/api/search?q=a&limit=50", e.officer()), 200)
}

// Each kind follows the permission that guards it elsewhere: another officer's draft and
// the chart of accounts need Approve purchases (as the request list and the accounts
// route), people need Edit officers or Deactivate accounts (as GET /api/admin/users).
// Holding one never reveals the other's records.
func TestSearchFollowsThePermissionOfEachKind(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	grant := func(permission auth.Permission, on bool) {
		t.Helper()
		if err := e.db.Write(ctx, func(q *store.Queries) error {
			return q.SetTeamPermission(ctx, "team-events", permission, on)
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Priya (Events team) searches for Marcus' draft "Hack Night prizes", the account
	// "Checking" and the person "Marcus".
	look := func(who actor) (draft, account, person bool) {
		t.Helper()
		for _, q := range []string{"prizes", "checking", "marcus"} {
			r := e.mustOK(e.get("/api/search?q="+q, who))
			for _, it := range r.list("results") {
				m := it.(map[string]any)
				switch {
				case m["kind"] == "request" && m["id"] == "req-0006":
					draft = true
				case m["kind"] == "account":
					account = true
				case m["kind"] == "user" && m["id"] == "user-marcus":
					person = true
				}
			}
		}
		return
	}
	check := func(name string, who actor, wantDraft, wantAccount, wantPerson bool) {
		t.Helper()
		d, a, p := look(who)
		if d != wantDraft || a != wantAccount || p != wantPerson {
			t.Errorf("%s: draft %v account %v person %v, want %v %v %v", name, d, a, p, wantDraft, wantAccount, wantPerson)
		}
	}
	check("no permission", e.officer(), false, false, false)
	check("requester", e.as("user-marcus"), true, false, false)
	grant(auth.EditOfficers, true)
	check("Edit officers only", e.officer(), false, false, true)
	grant(auth.EditOfficers, false)
	grant(auth.DeactivateAccounts, true)
	check("Deactivate accounts only", e.officer(), false, false, true)
	grant(auth.DeactivateAccounts, false)
	grant(auth.ApprovePurchases, true)
	check("Approve purchases only", e.officer(), true, true, false)
	grant(auth.ApprovePurchases, false)
	check("owner", e.owner(), true, true, true)
}
