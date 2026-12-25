package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/purchases"
)

// purchaseOfficers are the kinds of officer the purchase rules tell apart, each filing the
// request or not. user-ava files it when the officer doesn't.
var purchaseOfficers = []struct {
	kind, user string
	files      bool
}{
	{"requester", "user-priya", true},
	{"other officer", "user-marcus", false},
	{"requester who approves", "user-director", true},
	{"other approver", "user-director", false},
	{"requester who owns", "user-leadership", true},
	{"other owner", "user-leadership", false},
}

// purchaseMoves is every move each kind of officer has, by status. "type/status" is for one
// type only. A status or an officer that is missing has none.
var purchaseMoves = map[string]map[string][]string{
	"draft": {
		"requester":              {"submitted"},
		"requester who approves": {"submitted", "cancelled"},
		"requester who owns":     {"submitted", "cancelled"},
		"other approver":         {"cancelled"},
		"other owner":            {"cancelled"},
	},
	"submitted": {
		"requester who approves": {"denied", "cancelled"},
		"requester who owns":     {"denied", "cancelled"},
		"other approver":         {"approved", "denied", "cancelled"},
		"other owner":            {"approved", "denied", "cancelled"},
	},
	"club_purchase/approved": {
		"requester who approves": {"fulfilling", "cancelled"},
		"requester who owns":     {"fulfilling", "cancelled"},
		"other approver":         {"fulfilling", "cancelled"},
		"other owner":            {"fulfilling", "cancelled"},
	},
	"club_purchase/fulfilling": {
		"other approver": {"fulfilled", "approved"},
		"other owner":    {"fulfilled", "approved"},
	},
	"club_purchase/fulfilled": {
		"other approver": {"closed"},
		"other owner":    {"closed"},
	},
	"reimbursement/approved": {
		"requester who approves": {"cancelled"},
		"requester who owns":     {"cancelled"},
		"other approver":         {"reimbursed", "cancelled"},
		"other owner":            {"reimbursed", "cancelled"},
	},
	"reimbursement/reimbursed": {
		"other approver": {"closed"},
		"other owner":    {"closed"},
	},
}

// purchaseIn files a request (2 × $50) as `requester` and puts it straight into a status, the
// ones its type never reaches too.
func (e *testEnv) purchaseIn(requester actor, typ, status string) string {
	e.t.Helper()
	id := e.mustOK(e.post("/api/requests", with(purchase, "type", typ), requester)).str("request", "id")
	e.setPurchase(id, status)
	return id
}

func (e *testEnv) setPurchase(id, status string) {
	e.t.Helper()
	var actual any
	if slices.Contains([]string{"fulfilled", "reimbursed", "closed"}, status) {
		actual = 10_000
	}
	e.exec(`UPDATE purchase_requests SET status = ?, actual_total_cents = ? WHERE id = ?`, status, actual, id)
}

func (e *testEnv) purchaseStatus(id string) string {
	e.t.Helper()
	return fmt.Sprint(e.scalar(`SELECT status FROM purchase_requests WHERE id = ?`, id))
}

func (e *testEnv) movePurchase(id, to string, who actor, kv ...any) reply {
	e.t.Helper()
	return e.post("/api/requests/"+id+"/transition", with(map[string]any{"to": to}, kv...), who)
}

func strs(list []any) []string {
	out := []string{}
	for _, v := range list {
		out = append(out, fmt.Sprint(v))
	}
	return out
}

func refusedWith(t *testing.T, label string, r reply, status int, message string) {
	t.Helper()
	if r.Status != status || r.str("error", "message") != message {
		t.Errorf("%s: %d %q, want %d %q", label, r.Status, r.str("error", "message"), status, message)
	}
}

// A move is offered exactly when that officer has a valid action that makes it, and both are
// what purchaseMoves says.
func TestPurchaseMovesOfferedAreTheMovesAccepted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := map[string]actor{}
	for _, id := range []string{"user-ava", "user-priya", "user-marcus", "user-director", "user-leadership"} {
		who[id] = e.as(id)
	}
	for _, typ := range purchaseTypes {
		for _, status := range purchaseStatuses {
			for _, o := range purchaseOfficers {
				t.Run(typ+"/"+status+"/"+o.kind, func(t *testing.T) {
					requester := who["user-ava"]
					if o.files {
						requester = who[o.user]
					}
					id := e.purchaseIn(requester, typ, status)
					want := append([]string{}, purchaseMoves[status][o.kind]...)
					want = append(want, purchaseMoves[typ+"/"+status][o.kind]...)
					if status == "draft" && o.kind == "other officer" {
						expectStatus(t, "another officer's draft", e.get("/api/requests/"+id, who[o.user]), 404)
					} else {
						checkPurchaseOffer(t, e, id, who[o.user], want, o.kind == "other approver")
					}
					checkPurchaseActions(t, e, id, status, who[o.user], want)
				})
			}
		}
	}
}

// checkPurchaseOffer: the request offers exactly want. Whoever may settle it sees their ceiling,
// if they have one: an owner has none.
func checkPurchaseOffer(t *testing.T, e *testEnv, id string, who actor, want []string, capped bool) {
	t.Helper()
	shown := e.mustOK(e.get("/api/requests/"+id, who))
	if got := strs(shown.list("request", "allowedTransitions")); !slices.Equal(got, want) {
		t.Errorf("offered %v, want %v", got, want)
	}
	var ceiling any
	if capped && (slices.Contains(want, "fulfilled") || slices.Contains(want, "reimbursed")) {
		ceiling = float64(12_500)
	}
	if got := shown.at("request", "maxSettlementCents"); got != ceiling {
		t.Errorf("ceiling %v, want %v", got, ceiling)
	}
}

// checkPurchaseActions tries every action to every status: exactly want is accepted, and a
// refusal changes nothing.
func checkPurchaseActions(t *testing.T, e *testEnv, id, status string, who actor, want []string) {
	t.Helper()
	actions := [][2]string{{"submit", "submitted"}, {"approve", "approved"}, {"deny", "denied"}}
	for _, to := range purchaseStatuses {
		actions = append(actions, [2]string{"transition", to})
	}
	accepted := map[string]bool{}
	for _, a := range actions {
		name, to := a[0], a[1]
		r := e.post("/api/requests/"+id+"/"+name, map[string]any{"to": to, "comment": "Table", "actualTotalCents": 10_000}, who)
		now := e.purchaseStatus(id)
		if r.Status == http.StatusOK {
			accepted[to] = true
			if now != to || r.str("request", "status") != to {
				t.Errorf("%s to %s left it %s and answered %s", name, to, now, r.str("request", "status"))
			}
			e.setPurchase(id, status)
		} else if r.Status >= 500 || now != status {
			t.Errorf("%s to %s: %d, now %s (%s)", name, to, r.Status, now, r.Raw)
		}
	}
	for _, to := range purchaseStatuses {
		if accepted[to] != slices.Contains(want, to) {
			t.Errorf("%s accepted: %v, want %v", to, accepted[to], !accepted[to])
		}
	}
}

// Each move has one endpoint: no other makes it, also for an officer who may make the move.
func TestPurchaseMoveThroughTheWrongEndpoint(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ava, dir := e.as("user-ava"), e.director()
	for _, c := range []struct {
		status, action, to string
		who                actor
		code               int
		message            string
	}{
		{"submitted", "transition", "approved", dir, 409, "Approve a submitted request with Approve"},
		{"submitted", "transition", "denied", dir, 400, ""},
		{"draft", "transition", "submitted", dir, 400, ""},
		{"fulfilling", "approve", "", dir, 409, "Cannot move fulfilling to approved"},
		{"fulfilling", "deny", "", dir, 409, "Cannot move fulfilling to denied"},
		{"approved", "deny", "", dir, 409, "Cannot move approved to denied"},
		{"draft", "approve", "", dir, 409, "Cannot move draft to approved"},
		{"draft", "submit", "", dir, 403, "Only requester may submit"},
		{"draft", "transition", "cancelled", ava, 403, "Requires permission: approve_purchases"},
	} {
		label := c.status + " " + c.action + " " + c.to
		id := e.purchaseIn(ava, purchases.ClubPurchase, c.status)
		r := e.post("/api/requests/"+id+"/"+c.action, map[string]any{"to": c.to, "comment": "Wrong way"}, c.who)
		if c.message == "" {
			expectStatus(t, label, r, c.code)
		} else {
			refusedWith(t, label, r, c.code, c.message)
		}
		if got := e.purchaseStatus(id); got != c.status {
			t.Errorf("%s left it %s", label, got)
		}
		if n := e.scalar(`SELECT count(*) FROM approvals WHERE request_id = ?`, id); n != int64(0) {
			t.Errorf("%s recorded a decision", label)
		}
	}
}

// When several rules refuse a move, the officer is told the same one each time.
func TestPurchaseRefusalOrder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ava, dir := e.as("user-ava"), e.director()
	const club, reimbursement = purchases.ClubPurchase, purchases.Reimbursement
	for _, c := range []struct {
		label          string
		requester, who actor
		typ, status    string
		action, to     string
		cents          int
		code           int
		message        string
	}{
		{"own approval before its status", dir, dir, club, "closed", "approve", "", 0, 403, "You cannot approve your own request"},
		{"own denial of a decided request", dir, dir, club, "approved", "deny", "", 0, 409, "Cannot move approved to denied"},
		{"the wrong endpoint before own request", dir, dir, club, "submitted", "transition", "approved", 0, 409, "Approve a submitted request with Approve"},
		{"own request sent back", dir, dir, club, "fulfilling", "transition", "approved", 0, 403, "Another purchase approver must send your request back"},
		{"own request sent back, wrong type", dir, dir, reimbursement, "fulfilling", "transition", "approved", 0, 403, "Another purchase approver must send your request back"},
		{"request sent back, wrong type", ava, dir, reimbursement, "fulfilling", "transition", "approved", 0, 409, "Cannot move fulfilling to approved"},
		{"the status before own payout", dir, dir, club, "approved", "transition", "closed", 0, 409, "Cannot move approved to closed"},
		{"own payout", dir, dir, reimbursement, "reimbursed", "transition", "closed", 0, 403, "Another purchase approver must settle or close your request"},
		{"own settlement before its ceiling", dir, dir, club, "fulfilling", "transition", "fulfilled", 99_999, 403, "Another purchase approver must settle or close your request"},
		{"the status before the ceiling", ava, dir, club, "approved", "transition", "fulfilled", 99_999, 409, "Cannot move approved to fulfilled"},
		{"submitting for another, before its status", ava, dir, club, "closed", "submit", "", 0, 403, "Only requester may submit"},
		{"submitting twice", ava, ava, club, "submitted", "submit", "", 0, 409, "Cannot move submitted to submitted"},
	} {
		id := e.purchaseIn(c.requester, c.typ, c.status)
		r := e.post("/api/requests/"+id+"/"+c.action, map[string]any{"to": c.to, "comment": "Order", "actualTotalCents": c.cents}, c.who)
		refusedWith(t, c.label, r, c.code, c.message)
	}
	// Another officer's draft is missing for someone who may not read it, not forbidden.
	draft := e.purchaseIn(ava, club, "draft")
	expectStatus(t, "submitting a hidden draft", e.post("/api/requests/"+draft+"/submit", nil, e.as("user-marcus")), 404)
}

func TestPurchaseDenialNeedsAComment(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	dir := e.director()
	id := e.purchaseIn(e.officer(), purchases.ClubPurchase, "submitted")
	for _, body := range []map[string]any{{}, {"comment": ""}, {"comment": "  "}} {
		expectStatus(t, fmt.Sprintf("deny with %v", body), e.post("/api/requests/"+id+"/deny", body, dir), 400)
	}
	if got := e.purchaseStatus(id); got != "submitted" {
		t.Fatalf("a denial without a comment left it %s", got)
	}
	// The move is offered all the same, and only a denial needs one.
	if got := strs(e.mustOK(e.get("/api/requests/"+id, dir)).list("request", "allowedTransitions")); !slices.Contains(got, "denied") {
		t.Errorf("offered %v", got)
	}
	e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, dir))
}

func TestPurchaseSettlementReceipts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	priya, dir := e.officer(), e.director()
	attach := func(id string) string {
		t.Helper()
		return e.mustOK(e.do("POST", "/api/requests/"+id+"/attachments", formBody{
			fields: map[string]string{"kind": "receipt"}, files: []formFile{{"file", "r.pdf", "application/pdf", "%PDF-1.4\nTest"}},
		}, priya)).str("attachment", "id")
	}
	for typ, m := range map[string]struct{ from, to string }{
		purchases.ClubPurchase:  {"fulfilling", "fulfilled"},
		purchases.Reimbursement: {"approved", "reimbursed"},
	} {
		id := e.purchaseIn(priya, typ, m.from)
		own, other := attach(id), attach(e.purchaseIn(priya, typ, m.from))
		const wrong = "Receipts must belong to this request and be unposted"
		for label, ids := range map[string][]string{"another request's": {own, other}, "unknown": {"nope"}} {
			refusedWith(t, typ+" with "+label+" receipt", e.movePurchase(id, m.to, dir, "actualTotalCents", 10_000, "attachmentIds", ids), 400, wrong)
		}
		// The ceiling is checked before the receipts.
		if r := e.movePurchase(id, m.to, dir, "actualTotalCents", 12_501, "attachmentIds", []string{other}); r.str("error", "code") != "over_tolerance" {
			t.Errorf("%s over the ceiling with a wrong receipt: %d %s", typ, r.Status, r.Raw)
		}
		if n := e.scalar(`SELECT count(*) FROM journal_entries WHERE purchase_request_id = ?`, id); n != int64(0) || e.purchaseStatus(id) != m.from {
			t.Fatalf("%s: a refused settlement left %v entries and status %s", typ, n, e.purchaseStatus(id))
		}
		// No receipt is needed; one that is named is linked to the entry.
		done := e.mustOK(e.movePurchase(id, m.to, dir, "actualTotalCents", 10_000, "attachmentIds", []string{own}))
		if got := e.scalar(`SELECT journal_entry_id FROM attachments WHERE id = ?`, own); got != done.str("request", "journalEntryIds", 0) {
			t.Errorf("%s: receipt linked to %v", typ, got)
		}
		e.mustOK(e.movePurchase(e.purchaseIn(priya, typ, m.from), m.to, dir, "actualTotalCents", 10_000))
	}
}

// The ceiling shown is the one enforced, to the cent, and an owner has none.
func TestPurchaseSettlementCeilingShownIsEnforced(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		tol purchases.Tolerance
		max int64
	}{{purchases.DefaultTolerance, 12_500}, {purchases.Tolerance{Percent: 40}, 14_000}, {purchases.Tolerance{}, 10_000}} {
		e := newEnv(t, func(cfg *Config) { cfg.Tolerance = c.tol })
		priya, dir, lead := e.officer(), e.director(), e.owner()
		for typ, m := range map[string]struct{ from, to string }{
			purchases.ClubPurchase:  {"fulfilling", "fulfilled"},
			purchases.Reimbursement: {"approved", "reimbursed"},
		} {
			id, second := e.purchaseIn(priya, typ, m.from), e.purchaseIn(priya, typ, m.from)
			if got := e.mustOK(e.get("/api/requests/"+id, dir)).num("request", "maxSettlementCents"); got != c.max {
				t.Errorf("%s %+v: shown %d, want %d", typ, c.tol, got, c.max)
			}
			over := e.movePurchase(id, m.to, dir, "actualTotalCents", c.max+1)
			if over.Status != 409 || over.str("error", "code") != "over_tolerance" || !strings.HasSuffix(over.str("error", "message"), "An owner must settle it.") {
				t.Errorf("%s %+v: a cent over → %d %s", typ, c.tol, over.Status, over.Raw)
			}
			e.mustOK(e.movePurchase(id, m.to, dir, "actualTotalCents", c.max))
			if got := e.mustOK(e.get("/api/requests/"+second, lead)).at("request", "maxSettlementCents"); got != nil {
				t.Errorf("%s: owner's ceiling %v", typ, got)
			}
			e.mustOK(e.movePurchase(second, m.to, lead, "actualTotalCents", c.max+1))
		}
	}
}

// An approver who loses Approve purchases while their request is being read moves no money, and
// is offered nothing after.
func TestPurchasePayoutUsesAuthorityAtCommit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ typ, from, to string }{
		{purchases.ClubPurchase, "fulfilling", "fulfilled"},
		{purchases.ClubPurchase, "fulfilling", "approved"},
		{purchases.Reimbursement, "approved", "reimbursed"},
		{purchases.Reimbursement, "reimbursed", "closed"},
	} {
		t.Run(c.from+" to "+c.to, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			dir := e.director()
			id := e.purchaseIn(e.officer(), c.typ, c.from)
			code := pausedMutation(t, e, http.MethodPost, "/api/requests/"+id+"/transition",
				map[string]any{"to": c.to, "actualTotalCents": 10_000}, dir, func() { demoteDirector(e) })
			if code != http.StatusForbidden || e.purchaseStatus(id) != c.from {
				t.Errorf("%d, now %s", code, e.purchaseStatus(id))
			}
			if n := e.scalar(`SELECT count(*) FROM journal_entries WHERE purchase_request_id = ?`, id); n != int64(0) {
				t.Errorf("%v entries posted", n)
			}
			after := e.mustOK(e.get("/api/requests/"+id, dir))
			if got := after.list("request", "allowedTransitions"); len(got) != 0 || after.at("request", "maxSettlementCents") != nil {
				t.Errorf("still offered %v up to %v", got, after.at("request", "maxSettlementCents"))
			}
		})
	}
}

// An agent's claim changes no officer's moves, and its settlement has an approver's ceiling: more
// is held for an owner.
func TestPurchaseMovesDuringAnAgentClaim(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ava, dir, lead := e.as("user-ava"), e.director(), e.owner()
	token := bearer(e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "agent", "scopes": []string{"agent:jobs"}}, dir)).str("plaintext"))
	claim := func() (id, job string) {
		t.Helper()
		id = e.mustOK(e.post("/api/requests", with(purchase, "submit", true), ava)).str("request", "id")
		e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, dir))
		job = findJob(e.get("/api/agent/jobs", token), id)
		e.mustOK(e.post("/api/agent/jobs/"+job+"/claim", nil, token))
		return id, job
	}
	offers := func(label, id string, who actor, want ...string) {
		t.Helper()
		if got := strs(e.mustOK(e.get("/api/requests/"+id, who)).list("request", "allowedTransitions")); !slices.Equal(got, want) {
			t.Errorf("%s: offered %v, want %v", label, got, want)
		}
	}
	jobIs := func(job, want string) {
		t.Helper()
		if got := e.scalar(`SELECT status FROM fulfillment_jobs WHERE id = ?`, job); got != want {
			t.Errorf("job %v, want %s", got, want)
		}
	}
	complete := func(job string, cents int64) reply {
		return e.post("/api/agent/jobs/"+job+"/complete", map[string]any{"outcome": "done", "actualTotalCents": cents}, token)
	}

	// Claimed: an approver may still settle it, which ends the claim.
	id, job := claim()
	offers("claimed, approver", id, dir, "fulfilled", "approved")
	offers("claimed, requester", id, ava)
	e.mustOK(e.movePurchase(id, "fulfilled", dir, "actualTotalCents", 10_000))
	jobIs(job, "done")
	expectStatus(t, "completing after a person settled", complete(job, 10_000), 409)

	// Held: the agent's cent over the ceiling is over an approver's too.
	id, job = claim()
	limit := e.mustOK(e.get("/api/requests/"+id, dir)).num("request", "maxSettlementCents")
	expectStatus(t, "agent over the ceiling", complete(job, limit+1), 409)
	jobIs(job, "held")
	offers("held, approver", id, dir, "fulfilled", "approved")
	expectStatus(t, "approver over the ceiling", e.movePurchase(id, "fulfilled", dir, "actualTotalCents", limit+1), 409)
	jobIs(job, "held")
	e.mustOK(e.movePurchase(id, "fulfilled", lead, "actualTotalCents", limit+1))
	jobIs(job, "done")

	// At the ceiling the agent settles it, and someone else closes it.
	id, job = claim()
	e.mustOK(complete(job, limit))
	offers("settled, approver", id, dir, "closed")
}
