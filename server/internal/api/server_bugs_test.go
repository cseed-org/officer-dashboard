package api

import (
	"context"
	"strings"
	"testing"

	"officerdashboard/internal/accounting"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// M-123: a restricted gift posted with a future date is not available to a purchase settled today.
func TestRestrictedAvailabilityIgnoresFutureDatedGifts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	today := "2026-10-31"
	var before int64
	if err := e.db.Write(ctx, func(w *store.Queries) error {
		var err error
		before, err = w.AvailableRestricted(ctx, "fund-buildspace", today)
		if err != nil {
			return err
		}
		return w.InsertPostedEntry(ctx, accounting.Entry{ID: "je-future-gift", EntryDate: "2026-11-20", Memo: "Pledged gift", Source: "contribution",
			Lines: []accounting.Line{
				{AccountID: "acct-1000", FundID: "fund-buildspace", DebitCents: 900_000},
				{AccountID: "acct-4110", FundID: "fund-buildspace", CreditCents: 900_000},
			}}, store.EntryLinks{}, e.clock.UnixMilli(), auth.UUID)
	}); err != nil {
		t.Fatal(err)
	}
	if before <= 0 {
		t.Fatalf("seeded availability %d", before)
	}
	made := e.mustOK(e.post("/api/requests", with(purchase, "type", "reimbursement", "fundId", "fund-buildspace", "submit", true), e.officer()))
	id := made.str("request", "id")
	e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, e.director()))
	over := before + 100_000 // covered only by the future-dated gift
	expectStatus(t, "settle against a future gift", e.post("/api/requests/"+id+"/transition", map[string]any{"to": "reimbursed", "actualTotalCents": over}, e.director()), 409)
	e.mustOK(e.post("/api/requests/"+id+"/transition", map[string]any{"to": "reimbursed", "actualTotalCents": 8000}, e.director()))
}

// M-020: the first profile save during setup keeps the title a director gave the account.
func TestFirstProfileSaveKeepsDirectorTitle(t *testing.T) {
	e := newEnv(t)
	created := e.mustOK(e.post("/api/admin/users", map[string]any{"discordId": "100000000000000098", "accessEmail": "u100000000000000098@signin.example", "name": "Tess Reyes", "subteamId": "team-events", "title": "Treasurer"}, e.director()))
	id := created.str("user", "id")
	if id == "" {
		t.Fatalf("created %s", created.Raw)
	}
	e.mustOK(e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0199", "birthday": "03-04"}, e.as(id)))
	if got := e.mustOK(e.get("/api/officers/"+id, e.director())).str("officer", "title"); got != "Treasurer" {
		t.Fatalf("title after first profile save = %q, want Treasurer", got)
	}
	// Choosing a title later still replaces it.
	e.mustOK(e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0199", "birthday": "03-04", "title": "Finance lead"}, e.as(id)))
	if got := e.mustOK(e.get("/api/officers/"+id, e.director())).str("officer", "title"); got != "Finance lead" {
		t.Fatalf("title after choosing one = %q", got)
	}
}

// M-075: a weekly entry dated later this week does not complete today's check-in (the
// builder's thisWeek and the mentor's awaiting flag both use weekStatus).
func TestWeekStatusIgnoresFutureDatedEntries(t *testing.T) {
	e := newEnv(t)
	pid := "bs-person-01"
	cohort := e.scalar(`SELECT r.cohort_id FROM buildspace_launchpad_people p JOIN buildspace_launchpad_projects r ON r.id=p.project_id WHERE p.id=?`, pid).(string)
	sched := store.BuildspaceSchedule{Today: "2026-11-17", Week: store.BuildspaceWeek{Start: "2026-11-16", Due: "2026-11-22"}}
	person := &store.BuildspacePerson{ID: pid, JoinedOn: "2026-09-01"}
	with := func(date string) *store.Buildspace {
		t.Helper()
		e.exec(`DELETE FROM buildspace_launchpad_activity WHERE person_id=? AND kind='weekly'`, pid)
		e.exec(`INSERT INTO buildspace_launchpad_activity(id,project_id,person_id,kind,date,body,status,source,created_at) SELECT 'week-status',project_id,id,'weekly',?,'Progress','on-track','manual',1 FROM buildspace_launchpad_people WHERE id=?`, date, pid)
		b, err := e.db.Read().BuildspaceCohortPage(context.Background(), cohort, store.BuildspaceActivityPage{WeekStart: sched.Week.Start, WeekDue: sched.Week.Due, Today: sched.Today, PersonID: pid, Visibility: []string{"team"}})
		if err != nil {
			t.Fatal(err)
		}
		return &b
	}
	if got := weekStatus(with("2026-11-22"), sched, person); got != "awaiting" {
		t.Errorf("future-only entry: %q, want awaiting", got)
	}
	past := sched
	past.PastDue = true
	if got := weekStatus(with("2026-11-22"), past, person); got != "past-due" {
		t.Errorf("future-only entry past due: %q, want past-due", got)
	}
	for _, d := range []string{"2026-11-16", "2026-11-17"} {
		if got := weekStatus(with(d), sched, person); got != "done" {
			t.Errorf("entry on %s: %q, want done", d, got)
		}
	}
}

// M-082: with a frozen clock, a builder archived on their own in the same millisecond as
// their project's archive stays archived when the project is restored.
func TestProjectRestoreKeepsIndependentlyArchivedBuilder(t *testing.T) {
	e := newEnv(t) // e.clock does not move between requests
	d := e.director()
	e.mustOK(e.post("/api/buildspace-launchpad/people/bs-person-01/archive", map[string]any{}, d))
	e.mustOK(e.post("/api/buildspace-launchpad/projects/bs-moss/archive", map[string]any{}, d))
	e.mustOK(e.post("/api/buildspace-launchpad/projects/bs-moss/restore", map[string]any{}, d))
	if v := e.scalar(`SELECT archived_at IS NOT NULL FROM buildspace_launchpad_people WHERE id='bs-person-01'`); v != int64(1) {
		t.Errorf("independently archived builder was restored with the project")
	}
	if v := e.scalar(`SELECT archived_at IS NULL FROM buildspace_launchpad_people WHERE id='bs-person-02'`); v != int64(1) {
		t.Errorf("builder archived with the project was not restored")
	}
}

// M-039: CSV import and Luma ingest apply the editor's field limits and chronology check,
// and an event matched through its lu.ma/event/<id> link stores that Luma id.
func TestImportAndIngestValidateEventsAndStoreMatchedLumaID(t *testing.T) {
	e := newEnv(t)
	csv := []formFile{{"file", "guests.csv", "text/csv", "Email,Name\nnew@example.org,New Guest"}}
	long := strings.Repeat("n", 201)
	for name, fields := range map[string]map[string]string{
		"201-character name":    {"kind": "luma_guests", "lumaEventId": "evt-long", "eventName": long, "eventStartsAt": "2026-11-01T10:00:00Z"},
		"whitespace name":       {"kind": "luma_guests", "lumaEventId": "evt-blank", "eventName": "   ", "eventStartsAt": "2026-11-01T10:00:00Z"},
		"101-character luma id": {"kind": "luma_guests", "lumaEventId": strings.Repeat("x", 101), "eventName": "Ok", "eventStartsAt": "2026-11-01T10:00:00Z"},
	} {
		expectStatus(t, "import "+name, e.do("POST", "/api/events/import", formBody{fields: fields, files: csv}, e.officer()), 400)
	}
	issued := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "ingest", "scopes": []string{"ingest:luma"}}, e.director()))
	tok := bearer(issued.str("plaintext"))
	guests := []any{map[string]any{"email": "g@example.org"}}
	expectStatus(t, "ingest ends before it starts", e.post("/api/ingest/luma", map[string]any{
		"event": map[string]any{"lumaId": "evt-order", "name": "Backwards", "startsAt": "2026-11-01T10:00:00Z", "endsAt": "2026-11-01T09:00:00Z"}, "guests": guests}, tok), 400)
	expectStatus(t, "ingest 201-character name", e.post("/api/ingest/luma", map[string]any{
		"event": map[string]any{"lumaId": "evt-n", "name": long, "startsAt": "2026-11-01T10:00:00Z"}, "guests": guests}, tok), 400)

	// An officer pasted the lu.ma/event link before any import.
	linked := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Linked first", "startsAt": "2026-11-05T18:00:00-08:00", "lumaUrl": "https://lu.ma/event/evt-Linked1"}, e.officer())).str("event", "id")
	before := e.scalar(`SELECT count(*) FROM events`)
	got := e.mustOK(e.post("/api/ingest/luma", map[string]any{"event": map[string]any{"lumaId": "evt-Linked1", "name": "Linked first", "startsAt": "2026-11-06T02:00:00Z"}, "guests": guests}, tok))
	if got.str("eventId") != linked {
		t.Fatalf("ingest made a new event %s instead of %s", got.str("eventId"), linked)
	}
	if after := e.scalar(`SELECT count(*) FROM events`); after != before {
		t.Fatalf("events %v → %v: ingest created a duplicate", before, after)
	}
	if ev, err := e.db.Read().EventByLumaID(context.Background(), "evt-Linked1"); err != nil || ev.ID != linked || ev.Status != "published" {
		t.Fatalf("EventByLumaID after ingest: %+v %v", ev, err)
	}
	// The CSV path stores it too.
	csvLinked := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "CSV linked", "startsAt": "2026-11-07T18:00:00-08:00", "lumaUrl": "https://lu.ma/event/evt-csv01"}, e.officer())).str("event", "id")
	e.mustOK(e.do("POST", "/api/events/import", formBody{fields: map[string]string{"kind": "luma_guests", "lumaEventId": "evt-csv01"}, files: csv}, e.officer()))
	if ev, err := e.db.Read().EventByLumaID(context.Background(), "evt-csv01"); err != nil || ev.ID != csvLinked {
		t.Fatalf("EventByLumaID after CSV import: %v %v", ev, err)
	}
}

// M-040 (D-22): a purchase draft is private to its requester and directors in the list
// (scope=all and its counts), detail, search and calendar.
func TestDraftsArePrivateToRequesterAndDirectors(t *testing.T) {
	e := newEnv(t)
	draft := e.mustOK(e.post("/api/requests", with(purchase, "title", "Zq7private kit", "neededBy", "2026-11-12"), e.officer()))
	id := draft.str("request", "id")
	other, director := e.as("user-ava"), e.director()
	listed := func(who actor) (bool, int64) {
		r := e.mustOK(e.get("/api/requests?scope=all&q=Zq7private", who))
		found := false
		for _, it := range r.list("items") {
			found = found || it.(map[string]any)["id"] == id
		}
		return found, r.num("counts", "draft")
	}
	searched := func(who actor) bool {
		for _, it := range e.mustOK(e.get("/api/search?q=Zq7private", who)).list("results") {
			if it.(map[string]any)["id"] == id {
				return true
			}
		}
		return false
	}
	onCalendar := func(who actor) bool {
		r := e.mustOK(e.get("/api/calendar/feed?start=2026-11-09&end=2026-11-16&sources=purchase-deadlines", who))
		for _, it := range r.list("items") {
			if it.(map[string]any)["id"] == id {
				return true
			}
		}
		return false
	}
	if found, n := listed(other); found || n != 0 {
		t.Errorf("another officer lists the draft (found %v, draft count %d)", found, n)
	}
	expectStatus(t, "another officer opens the draft", e.get("/api/requests/"+id, other), 404)
	if searched(other) {
		t.Error("another officer finds the draft in search")
	}
	if onCalendar(other) {
		t.Error("another officer sees the draft on the calendar")
	}
	for name, who := range map[string]actor{"requester": e.officer(), "director": director} {
		if found, n := listed(who); !found || n != 1 {
			t.Errorf("%s: list found %v, draft count %d", name, found, n)
		}
		expectStatus(t, name+" opens the draft", e.get("/api/requests/"+id, who), 200)
		if !searched(who) {
			t.Errorf("%s does not find the draft in search", name)
		}
	}
	// The calendar feed and its MCP tool (calendar_feed) follow the same rule (R-06).
	onMCPCalendar := func(userID string) bool {
		_, tok := connectAgent(t, e, userID, "Claude Code")
		text, isErr := toolCall(e, tok.str("access_token"), "calendar_feed", map[string]any{"start": "2026-11-09", "end": "2026-11-16", "sources": "purchase-deadlines"})
		if isErr {
			t.Fatalf("calendar_feed as %s: %s", userID, text)
		}
		return strings.Contains(text, id)
	}
	for name, c := range map[string]struct {
		who    actor
		userID string
		want   bool
	}{"requester": {e.officer(), "user-priya", true}, "director": {director, "user-director", true}, "another officer": {other, "user-ava", false}} {
		if got := onCalendar(c.who); got != c.want {
			t.Errorf("%s sees the draft on the calendar feed: %v, want %v", name, got, c.want)
		}
		if got := onMCPCalendar(c.userID); got != c.want {
			t.Errorf("%s sees the draft through MCP calendar_feed: %v, want %v", name, got, c.want)
		}
	}
}

// R-06: a director sees an officer's dated draft on their calendar (D-22).
func TestReviewDirectorSeesDraftOnCalendar(t *testing.T) {
	e := newEnv(t)
	id := e.mustOK(e.post("/api/requests", with(purchase, "neededBy", "2026-11-12"), e.officer())).str("request", "id")
	r := e.mustOK(e.get("/api/calendar/feed?start=2026-11-09&end=2026-11-16&sources=purchase-deadlines", e.director()))
	for _, it := range r.list("items") {
		if it.(map[string]any)["id"] == id {
			return
		}
	}
	t.Fatalf("director cannot see officer draft %s on calendar: %s", id, r.Raw)
}
