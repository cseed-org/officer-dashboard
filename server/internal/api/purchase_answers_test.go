package api

import (
	"context"
	"slices"
	"testing"
	"time"

	"officerdashboard/internal/purchases"
	"officerdashboard/internal/store"
)

// duringWrite sends a request while another write is under way, and lets it go on once that write,
// change, has committed.
func duringWrite(t *testing.T, e *testEnv, change string, send func() reply) reply {
	t.Helper()
	answer := make(chan reply, 1)
	err := e.db.Write(context.Background(), func(w *store.Queries) error {
		waiting := e.db.W.Stats().WaitCount
		go func() { answer <- send() }()
		for deadline := time.Now().Add(10 * time.Second); e.db.W.Stats().WaitCount == waiting; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Error("the request never waited for the writer")
				break
			}
		}
		return w.Exec(context.Background(), change)
	})
	if err != nil {
		t.Fatal(err)
	}
	return <-answer
}

// Every answer to a change of a purchase offers the moves its officer has once the change is made,
// not the ones they had when they sent it.
func TestPurchaseAnswersOfferTheMovesLeft(t *testing.T) {
	t.Parallel()
	const demote = `UPDATE users SET role='officer', is_owner=0 WHERE id='user-leadership'`
	for _, c := range []struct {
		name, status string // of the request, "" for a new one
		own          bool
		approves     bool // still holds Approve purchases once they are no longer an owner
		method, path string
		body         any
		want         []string
		ceiling      any
	}{
		{name: "create", method: "POST", body: purchase, want: []string{"submitted"}},
		{name: "create and submit", method: "POST", body: with(purchase, "submit", true), want: []string{}},
		{name: "edit", status: "draft", own: true, method: "PATCH", body: map[string]any{"title": "Edited"}, want: []string{"submitted"}},
		{name: "submit", status: "draft", own: true, method: "POST", path: "/submit", want: []string{}},
		{name: "approve", status: "submitted", approves: true, method: "POST", path: "/approve", body: map[string]any{}, want: []string{"fulfilling", "cancelled"}},
		{name: "deny", status: "submitted", approves: true, method: "POST", path: "/deny", body: map[string]any{"comment": "No"}, want: []string{}},
		{name: "transition", status: "approved", approves: true, method: "POST", path: "/transition", body: map[string]any{"to": "fulfilling"}, want: []string{"fulfilled", "approved"}, ceiling: float64(12_500)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.exec(`UPDATE users SET role='leadership', is_owner=1 WHERE id='user-director'`) // the last owner can't be demoted
			if c.approves {
				e.exec(`INSERT INTO officer_subteams(user_id, subteam_id) VALUES('user-leadership', 'team-coordination')`)
			}
			lead := e.owner()
			path := "/api/requests"
			if c.status != "" {
				requester := lead
				if !c.own {
					requester = e.officer()
				}
				path += "/" + e.purchaseIn(requester, purchases.ClubPurchase, c.status) + c.path
			}
			r := e.mustOK(duringWrite(t, e, demote, func() reply { return e.do(c.method, path, c.body, lead) }))
			if got := strs(r.list("request", "allowedTransitions")); !slices.Equal(got, c.want) {
				t.Errorf("offered %v, want %v", got, c.want)
			}
			if got := r.at("request", "maxSettlementCents"); got != c.ceiling {
				t.Errorf("ceiling %v, want %v", got, c.ceiling)
			}
			now := e.mustOK(e.get("/api/requests/"+r.str("request", "id"), lead))
			if got := strs(now.list("request", "allowedTransitions")); !slices.Equal(got, c.want) {
				t.Errorf("reading it again offers %v, want %v", got, c.want)
			}
		})
	}
}
