package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/purchases"
)

// tokenFiledRefusal is what this creator of a token reads. Only owners settle far above the estimate.
func tokenFiledRefusal(creator string) string {
	owner := ""
	if creator == "user-leadership" {
		owner = "An amount over the approved estimate needs another owner. "
	}
	return "A service token you created filed this request, so another purchase approver must approve, settle or close it. " + owner +
		"If nobody else can, give another officer Approve purchases in Settings, under Teams."
}

// dobbyTokenOf is a token of this officer, who gets the permissions its scopes need.
func (e *testEnv) dobbyTokenOf(creator string, scopes ...string) (id, secret string) {
	e.t.Helper()
	id, secret = e.dobbyToken(scopes...)
	team := "tokens-" + creator
	e.exec(`INSERT OR IGNORE INTO subteams(id, name) VALUES(?, ?)`, team, team)
	e.exec(`INSERT OR IGNORE INTO team_permissions(subteam_id, permission) VALUES(?1, 'admin'), (?1, 'audit_log_and_tokens'), (?1, 'approve_purchases')`, team)
	e.exec(`INSERT OR IGNORE INTO officer_subteams(user_id, subteam_id) VALUES(?, ?)`, creator, team)
	e.exec(`UPDATE service_tokens SET created_by = ? WHERE id = ?`, creator, id)
	return id, secret
}

// filings are the ways a request of user-marcus comes to be filed through a token.
var filings = map[string]func(e *testEnv, token, typ, key string) (id string){
	"created and submitted by the token": func(e *testEnv, token, typ, key string) string {
		return e.mustOK(e.post(dobbyBase+"/purchase-requests", with(dobbyPurchaseBody(), "type", typ, "submit", true), dobby(token, discordMarcus, key))).str("request", "id")
	},
	"created by the token, submitted in the dashboard": func(e *testEnv, token, typ, key string) string {
		id := e.mustOK(e.post(dobbyBase+"/purchase-requests", with(dobbyPurchaseBody(), "type", typ), dobby(token, discordMarcus, key))).str("request", "id")
		e.mustOK(e.post("/api/requests/"+id+"/submit", nil, e.as("user-marcus")))
		return id
	},
	"created in the dashboard, submitted by the token": func(e *testEnv, token, typ, key string) string {
		id := e.mustOK(e.post("/api/requests", with(purchase, "type", typ), e.as("user-marcus"))).str("request", "id")
		e.mustOK(e.post(dobbyBase+"/purchase-requests/"+id+"/submit", nil, dobby(token, discordMarcus, key)))
		return id
	},
}

// The creator of the token has the moves of a requester who approves, owner or not, and every other
// approver has all of them.
func TestTokenFiledPurchaseNeedsAnotherApprover(t *testing.T) {
	t.Parallel()
	for how, file := range filings {
		for creator, other := range map[string]string{"user-director": "user-leadership", "user-leadership": "user-director"} {
			t.Run(how+"/"+creator, func(t *testing.T) {
				t.Parallel()
				e := newDobbyEnv(t)
				_, token := e.dobbyTokenOf(creator, "dobby:requests")
				n := 0
				f := tokenFiled{e: e, creator: creator, other: other, as: map[string]actor{creator: e.as(creator), other: e.as(other)}}
				f.made = func(typ, status string) string {
					n++
					id := file(e, token, typ, fmt.Sprintf("filed-key-%d", n))
					e.setPurchase(id, status)
					return id
				}
				for _, typ := range purchaseTypes {
					for _, status := range purchaseStatuses[1:] { // it is submitted already
						f.checkOffer(t, typ, status)
						f.checkMoves(t, typ, status)
					}
				}
			})
		}
	}
}

// tokenFiled makes requests filed by a token of creator; other approves purchases too.
type tokenFiled struct {
	e              *testEnv
	creator, other string
	as             map[string]actor
	made           func(typ, status string) (id string)
}

func (f tokenFiled) checkOffer(t *testing.T, typ, status string) {
	t.Helper()
	id := f.made(typ, status)
	for user, kind := range map[string]string{f.creator: "requester who approves", f.other: "other approver"} {
		want := append(append([]string{}, purchaseMoves[status][kind]...), purchaseMoves[typ+"/"+status][kind]...)
		shown := f.e.mustOK(f.e.get("/api/requests/"+id, f.as[user]))
		if got := strs(shown.list("request", "allowedTransitions")); !slices.Equal(got, want) {
			t.Errorf("%s/%s offers %s %v, want %v", typ, status, user, got, want)
		}
		needed := user == f.creator && (status == "submitted" || ownPayouts[typ+"/"+status] != "")
		if got := shown.at("request", "otherApproverNeeded"); got != needed {
			t.Errorf("%s/%s tells %s another approver is needed: %v", typ, status, user, got)
		}
	}
}

func (f tokenFiled) checkMoves(t *testing.T, typ, status string) {
	t.Helper()
	if status == "submitted" {
		f.refused(t, typ, status, "approve", "approved")
		f.e.mustOK(f.e.post("/api/requests/"+f.made(typ, status)+"/deny", map[string]any{"comment": "Out of budget"}, f.as[f.creator]))
	}
	if to := ownPayouts[typ+"/"+status]; to != "" {
		f.refused(t, typ, status, "transition", to)
	}
	if typ == purchases.ClubPurchase && status == "fulfilling" {
		f.refused(t, typ, status, "transition", "approved")
	}
}

// refused: the creator's move is refused and writes nothing, then the other approver makes it.
func (f tokenFiled) refused(t *testing.T, typ, status, action, to string) {
	t.Helper()
	id := f.made(typ, status)
	path, body := "/api/requests/"+id+"/"+action, map[string]any{"to": to, "actualTotalCents": 10_000}
	before := f.e.purchaseRecords(id)
	refusedWith(t, typ+"/"+status+" "+action+" "+to, f.e.post(path, body, f.as[f.creator]), 403, tokenFiledRefusal(f.creator))
	if f.e.purchaseRecords(id) != before {
		t.Errorf("%s/%s %s was refused but wrote", typ, status, to)
	}
	f.e.mustOK(f.e.post(path, body, f.as[f.other]))
}

// It holds whatever becomes of the token, and once the keys of its requests are forgotten.
func TestTokenFiledPurchaseOutlivesItsToken(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]string{
		"revoked": `UPDATE service_tokens SET revoked_at = 1 WHERE id = ?`, "expired": `UPDATE service_tokens SET expires_at = 1 WHERE id = ?`,
		"narrowed": `UPDATE service_tokens SET scopes = '[]' WHERE id = ?`, "deleted": `DELETE FROM service_tokens WHERE id = ?`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newDobbyEnv(t)
			tokenID, token := e.dobbyTokenOf("user-director", "dobby:requests")
			id := filings["created and submitted by the token"](e, token, purchases.ClubPurchase, "outlive-key")
			e.exec(`DELETE FROM dobby_requests`)
			e.exec(`PRAGMA foreign_keys = OFF`) // the audit log keeps a used token from being deleted
			e.exec(change, tokenID)
			e.exec(`PRAGMA foreign_keys = ON`)
			refusedWith(t, "approving", e.post("/api/requests/"+id+"/approve", map[string]any{}, e.director()), 403, tokenFiledRefusal("user-director"))
			e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, e.owner()))
		})
	}
}

func TestTokenFiledPurchaseThroughAnAgent(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	_, token := e.dobbyTokenOf("user-director", "dobby:requests")
	id := filings["created and submitted by the token"](e, token, purchases.ClubPurchase, "agent-key-1")
	agentOf := func(user string) string {
		_, tokens := connectAgent(t, e, user, "Claude Code")
		return tokens.str("access_token")
	}
	args := map[string]any{"id": id, "body": map[string]any{}}
	if text, isErr := toolCall(e, agentOf("user-director"), "approve_purchase_request", args); !isErr || !strings.Contains(text, "another purchase approver") {
		t.Errorf("the creator's agent: %v %s", isErr, text)
	}
	if got := e.purchaseStatus(id); got != "submitted" {
		t.Fatalf("left it %s", got)
	}
	if text, isErr := toolCall(e, agentOf("user-leadership"), "approve_purchase_request", args); isErr {
		t.Errorf("another approver's agent: %s", text)
	}
}

// The rule is read where the move is saved: here the token submits while the approval is on its way.
func TestTokenFiledPurchaseIsCheckedAtCommit(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	_, token := e.dobbyTokenOf("user-director", "dobby:requests")
	id := e.mustOK(e.post("/api/requests", purchase, e.as("user-marcus"))).str("request", "id")
	code := pausedMutation(t, e, http.MethodPost, "/api/requests/"+id+"/approve", map[string]any{}, e.director(), func() {
		e.mustOK(e.post(dobbyBase+"/purchase-requests/"+id+"/submit", nil, dobby(token, discordMarcus, "commit-key-1")))
	})
	if got := e.purchaseStatus(id); code != 403 || got != "submitted" {
		t.Errorf("%d, and it is %s", code, got)
	}
}

func TestTokenFiledPurchaseKeepsEveryCreator(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	_, first := e.dobbyTokenOf("user-director", "dobby:requests")
	_, second := e.dobbyTokenOf("user-leadership", "dobby:requests")
	_, third := e.dobbyTokenOf("user-marcus", "dobby:requests")
	draft := func(key string) string {
		return e.mustOK(e.post(dobbyBase+"/purchase-requests", dobbyPurchaseBody(), dobby(first, discordMarcus, key))).str("request", "id")
	}
	id := draft("two-tokens-1")
	e.mustOK(e.post(dobbyBase+"/purchase-requests/"+id+"/submit", nil, dobby(second, discordMarcus, "two-tokens-2")))
	for _, who := range []string{"user-director", "user-leadership"} {
		refusedWith(t, "either creator", e.post("/api/requests/"+id+"/approve", map[string]any{}, e.as(who)), 403, tokenFiledRefusal(who))
	}
	// The requester's own rule comes first, also when it is their token.
	own := filings["created and submitted by the token"](e, third, purchases.ClubPurchase, "own-token-1")
	refusedWith(t, "their own request", e.post("/api/requests/"+own+"/approve", map[string]any{}, e.as("user-marcus")), 403, "You cannot approve your own request")
	if e.mustOK(e.get("/api/requests/"+own, e.as("user-marcus"))).at("request", "otherApproverNeeded") != false {
		t.Error("their own request is said to be their token's")
	}
	// Such a draft can still be deleted.
	gone := draft("two-tokens-3")
	e.mustOK(e.do("DELETE", "/api/requests/"+gone, nil, e.as("user-marcus")))
	if n := e.scalar(`SELECT count(*) FROM purchase_request_token_creators WHERE request_id = ?`, gone); n != int64(0) {
		t.Errorf("%v rows of a deleted draft", n)
	}
}

// A purchasing agent's token is refused as its creator is, and somebody else's is not.
func TestTokenFiledPurchaseJobs(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	_, token := e.dobbyTokenOf("user-director", "dobby:requests")
	sameID, same := e.dobbyTokenOf("user-director", "agent:jobs")
	_, other := e.dobbyToken("agent:jobs")
	id := filings["created and submitted by the token"](e, token, purchases.ClubPurchase, "job-key-1")
	e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, e.owner()))
	job := fmt.Sprint(e.scalar(`SELECT id FROM fulfillment_jobs WHERE request_id = ?`, id))
	listed := func(token string) bool {
		return strings.Contains(string(e.mustOK(e.get("/api/agent/jobs", bearer(token))).Raw), job)
	}
	if listed(same) || !listed(other) {
		t.Errorf("listed to the creator's token: %v, to another: %v", listed(same), listed(other))
	}
	expectStatus(t, "claim", e.post("/api/agent/jobs/"+job+"/claim", nil, bearer(same)), 409)
	if got := e.purchaseStatus(id); got != "approved" {
		t.Fatalf("a refused claim left it %s", got)
	}
	e.mustOK(e.post("/api/agent/jobs/"+job+"/claim", nil, bearer(other)))
	// A claim that is theirs all the same is held, whatever its outcome.
	e.exec(`UPDATE fulfillment_jobs SET claimed_by_token_id = ? WHERE id = ?`, sameID, job)
	expectStatus(t, "complete", e.post("/api/agent/jobs/"+job+"/complete", map[string]any{"outcome": "failed", "error": "Out of stock"}, bearer(same)), 409)
	if got := fmt.Sprint(e.scalar(`SELECT status FROM fulfillment_jobs WHERE id = ?`, job), " ", e.purchaseStatus(id)); got != "held fulfilling" {
		t.Errorf("job and request are %s", got)
	}
	e.mustOK(e.post("/api/requests/"+id+"/transition", map[string]any{"to": "fulfilled", "actualTotalCents": 10_000}, e.owner()))
}
