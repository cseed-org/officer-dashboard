package api

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"officerdashboard/internal/store"
)

func upcomingByID(r reply) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, v := range r.list("upcomingEvents") {
		m, _ := v.(map[string]any)
		id, _ := m["id"].(string)
		out[id] = m
	}
	return out
}

// The Design page's rail: events being planned in the next six weeks, each with a design
// indicator derived from design_need and the linked requests.
func TestDesignUpcomingEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	priya, ava, designer := e.officer(), e.as("user-ava"), e.as("user-riley")

	// A draft Priya does not host, inside the window; one past the six weeks; one cancelled.
	draft := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Pitch practice", "startsAt": "2026-11-20T18:00:00-08:00", "hostUserId": "user-ava"}, priya))
	draftID := draft.str("event", "id")
	if draft.str("event", "designNeed") != "unknown" {
		t.Fatalf("new events start unknown: %s", draft.Raw)
	}
	e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Spring gala", "startsAt": "2027-02-20T18:00:00-08:00"}, priya))
	e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Called off", "startsAt": "2026-11-21T18:00:00-08:00", "status": "cancelled"}, priya))

	board := e.mustOK(e.get("/api/design-requests", priya))
	up := upcomingByID(board)
	if len(up) != 2 || up["event-hack-night"] == nil || up[draftID] == nil {
		t.Fatalf("window holds Hack Night and the draft only: %s", board.Raw)
	}
	if first, _ := board.list("upcomingEvents")[0].(map[string]any); first["id"] != "event-hack-night" {
		t.Fatalf("soonest first: %v", first)
	}
	// Hack Night has the seeded open poster request; the draft has nothing yet (unknown counts as needed).
	if up["event-hack-night"]["indicator"] != "requested" || len(up["event-hack-night"]["requests"].([]any)) != 1 {
		t.Fatalf("hack night %v", up["event-hack-night"])
	}
	if up[draftID]["indicator"] != "needs-design" || up[draftID]["canSetNotNeeded"] != false {
		t.Fatalf("draft for priya %v", up[draftID])
	}

	// Not needed is the host's call or needs Handles design requests; anyone may say it is needed.
	expectStatus(t, "officer not host", e.do("PUT", "/api/events/"+draftID+"/design-need", map[string]any{"designNeed": "not_needed"}, priya), 403)
	expectStatus(t, "bad value", e.do("PUT", "/api/events/"+draftID+"/design-need", map[string]any{"designNeed": "maybe"}, priya), 400)
	host := e.mustOK(e.do("PUT", "/api/events/"+draftID+"/design-need", map[string]any{"designNeed": "not_needed"}, ava))
	if host.str("event", "indicator") != "not-needed" || host.str("event", "designNeed") != "not_needed" {
		t.Fatalf("host marks not needed: %s", host.Raw)
	}
	if e.auditCount("event.design_need", draftID) != 1 {
		t.Fatal("design need not audited")
	}
	// Repeating the same value writes nothing.
	e.mustOK(e.do("PUT", "/api/events/"+draftID+"/design-need", map[string]any{"designNeed": "not_needed"}, designer))
	if e.auditCount("event.design_need", draftID) != 1 {
		t.Fatal("a no-op was audited")
	}
	e.mustOK(e.do("PUT", "/api/events/"+draftID+"/design-need", map[string]any{"designNeed": "needed"}, priya))
	e.mustOK(e.do("PUT", "/api/events/"+draftID+"/design-need", map[string]any{"designNeed": "not_needed"}, designer))

	// A request on a not-needed event wins: requested, then done once delivered.
	req := e.mustOK(e.post("/api/events/"+draftID+"/design-requests", map[string]any{}, priya))
	rid := req.str("request", "id")
	if upcomingByID(e.mustOK(e.get("/api/design-requests", priya)))[draftID]["indicator"] != "requested" {
		t.Fatal("linked open request shows requested")
	}
	riley := e.as("user-riley")
	e.mustOK(e.post("/api/design-requests/"+rid+"/move", map[string]any{"stage": "in-review"}, riley))
	e.mustOK(e.post("/api/design-requests/"+rid+"/approve", nil, priya))
	if upcomingByID(e.mustOK(e.get("/api/design-requests", priya)))[draftID]["indicator"] != "done" {
		t.Fatal("all delivered shows done")
	}

	// The event editor carries the same rule.
	expectStatus(t, "editor not host", e.do("PATCH", "/api/events/event-hack-night", map[string]any{"designNeed": "not_needed"}, priya), 403)
	edited := e.mustOK(e.do("PATCH", "/api/events/event-hack-night", map[string]any{"designNeed": "not_needed"}, ava))
	if edited.str("event", "designNeed") != "not_needed" {
		t.Fatalf("host edits design need: %s", edited.Raw)
	}
	// Saving the editor again with the stored value is fine for anyone.
	e.mustOK(e.do("PATCH", "/api/events/event-hack-night", map[string]any{"designNeed": "not_needed", "name": "Hack Night"}, priya))
	expectStatus(t, "create not needed for another host", e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "X", "startsAt": "2026-11-22T18:00:00-08:00", "designNeed": "not_needed", "hostUserId": "user-ava"}, priya), 403)
	e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Y", "startsAt": "2026-11-22T18:00:00-08:00", "designNeed": "not_needed", "hostUserId": "user-priya"}, priya))
	expectStatus(t, "unknown event", e.do("PUT", "/api/events/nope/design-need", map[string]any{"designNeed": "needed"}, priya), 404)
}

// The board shows six delivered requests per event; the answer to a saved need has them all,
// and only the event's own.
func TestDesignNeedAnswerListsEveryRequestOfTheEvent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	if err := e.db.Write(ctx, func(q *store.Queries) error {
		for i := range 9 {
			r := store.DesignRequest{ID: fmt.Sprintf("need-%d", i), Title: "Past work", Brief: "Done", Type: "poster", Stage: "delivered", Urgency: "normal", RequesterID: "user-priya", CreatedAt: int64(i), UpdatedAt: int64(i)}
			if i < 8 {
				r.EventID = strp("event-hack-night")
			}
			if err := q.InsertDesignRequest(ctx, r); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r := e.mustOK(e.do("PUT", "/api/events/event-hack-night/design-need", map[string]any{"designNeed": "needed"}, e.officer()))
	var ids []string
	for i := range r.list("event", "requests") {
		ids = append(ids, r.str("event", "requests", i, "id"))
	}
	// The seeded open poster first, then the delivered ones, newest first.
	want := []string{"need-7", "need-6", "need-5", "need-4", "need-3", "need-2", "need-1", "need-0"}
	if len(ids) != 9 || !slices.Equal(ids[1:], want) {
		t.Fatalf("requests %v, want the open one and %v", ids, want)
	}
}

// Home's Upcoming tile counts what is on the calendar: drafts and cancelled events are left out,
// as on the Events page.
func TestOverviewUpcomingSkipsDraftsAndCancelled(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d := e.director()
	count := func() float64 {
		n, _ := e.mustOK(e.get("/api/overview", e.officer())).at("kpis", "upcomingEvents").(float64)
		return n
	}
	base := count()
	for i, status := range []string{"draft", "cancelled", "published"} {
		e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Upcoming " + status, "startsAt": "2026-12-0" + string(rune('1'+i)) + "T18:00:00Z", "status": status}, d))
	}
	if got := count(); got != base+1 {
		t.Fatalf("upcomingEvents %v, want %v (only the published event)", got, base+1)
	}
}
