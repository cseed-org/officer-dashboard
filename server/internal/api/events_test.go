package api

import (
	"context"
	"strings"
	"testing"
	"time"
)

// plusEvent is a published event that Luma Plus put on Luma.
func plusEvent(t *testing.T, e *testEnv) string {
	t.Helper()
	owner := e.owner()
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
	id := e.mustOK(e.post("/api/events", with(draftEvent, "status", "published"), e.officer())).str("event", "id")
	e.srv.luma.Pass(context.Background())
	if e.scalar(`SELECT luma_event_id FROM luma_links WHERE event_id = ?`, id) == nil {
		t.Fatal("the event is not on Luma")
	}
	e.clock = e.clock.Add(time.Minute)
	return id
}

// 03-events-013: Plus keeps the Luma event it is linked to, so a new link is refused.
func TestPlusRefusesANewLumaLink(t *testing.T) {
	t.Parallel()
	e, _, _ := lumaEnv(t)
	id := plusEvent(t, e)
	path := "/api/events/" + id
	r := e.do("PATCH", path, map[string]any{"lumaUrl": "https://lu.ma/another"}, e.officer())
	expectStatus(t, "new link", r, 400)
	if !strings.Contains(string(r.Raw), `"lumaUrl"`) {
		t.Errorf("no lumaUrl issue: %s", r.Raw)
	}
	e.exec(`UPDATE events SET luma_url = 'https://lu.ma/same' WHERE id = ?`, id)
	e.mustOK(e.do("PATCH", path, map[string]any{"lumaUrl": "https://lu.ma/same", "name": "Renamed"}, e.officer()))
	e.mustOK(e.do("PATCH", path, map[string]any{"lumaUrl": nil}, e.officer()))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "free"}, e.owner()))
	e.mustOK(e.do("PATCH", path, map[string]any{"lumaUrl": "https://lu.ma/another"}, e.officer()))
}

// 03-events-008: a cover saved after publishing goes to Luma Plus.
func TestCoverAfterPublishingGoesToLuma(t *testing.T) {
	t.Parallel()
	e, mock, _ := lumaEnv(t)
	id := plusEvent(t, e)
	for n := 1; n <= 2; n++ { // added, then replaced
		e.mustOK(e.do("PUT", "/api/events/"+id+"/cover", formBody{files: []formFile{{"file", "c.png", "image/png", "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 64)}}}, e.officer()))
		e.srv.luma.Pass(context.Background())
		e.clock = e.clock.Add(time.Minute)
		const update = "POST /v1/events/update"
		if got := mock.Called(update); got != n {
			t.Fatalf("%d updates sent to Luma, want %d", got, n)
		}
		if url, _ := mock.Last(update)["cover_url"].(string); url == "" {
			t.Errorf("update without the cover: %v", mock.Last(update))
		}
	}
}

// 03-events-017: only a missing event is a 404.
func TestEventReadFailureIsNotNotFound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	calls := []struct {
		method, path string
		body         any
	}{
		{"GET", "", nil},
		{"PATCH", "", map[string]any{"name": "Renamed"}},
		{"GET", "/metrics", nil},
		{"GET", "/cover", nil},
		{"GET", "/luma/guests", nil},
		{"PUT", "/design-need", map[string]any{"designNeed": "needed"}},
	}
	officer := e.officer()
	for _, c := range calls {
		expectStatus(t, "missing "+c.method+c.path, e.do(c.method, "/api/events/nope"+c.path, c.body, officer), 404)
	}
	e.exec(`ALTER TABLE event_covers RENAME TO event_covers_gone`)
	for _, c := range calls {
		expectStatus(t, "broken "+c.method+c.path, e.do(c.method, "/api/events/event-hack-night"+c.path, c.body, officer), 500)
	}
}

// 03-events-018: an event without a date has no start to cut its registrations off at.
func TestTentativeEventRegistrationsChart(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := tentativeEvent(t, e)
	e.exec(`INSERT INTO event_guests (id, event_id, email, approval_status, registered_at) VALUES ('g-tentative', ?, 'pat@example.org', 'approved', ?)`, id, testNow.UnixMilli())
	r := e.mustOK(e.get("/api/events/"+id+"/metrics", e.officer()))
	if len(r.list("registrationsByDay")) != 1 || r.num("registrationsByDay", 0, "cumulative") != 1 {
		t.Errorf("chart: %s", r.Raw)
	}
}

// 03-events-019: the audit entry of a deleted event names its host teams and officers.
func TestDeletedEventAuditNamesItsHosts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/events", with(draftEvent, "hostTeamIds", []string{"team-events", "team-coordination"}, "hostOfficerIds", []string{"user-priya", "user-director"}), e.officer())).str("event", "id")
	e.mustOK(e.do("DELETE", "/api/events/"+id, nil, e.officer()))
	got := e.scalar(`SELECT json_array_length(before_json, '$.hostTeamIds') || ' ' || json_array_length(before_json, '$.hostOfficerIds') FROM audit_log WHERE action = 'event.deleted' AND entity_id = ?`, id)
	if got != "2 2" {
		t.Errorf("host teams and officers in the entry: %v", got)
	}
}

// 14-store-027: an event that is not an object gets that message, as a guest does.
func TestIngestRefusesAnEventThatIsNoObject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "import", "scopes": []string{"ingest:luma"}}, e.director())).str("plaintext")
	for _, event := range []string{"null", "5"} {
		r := e.do("POST", "/api/ingest/luma", `{"event":`+event+`,"guests":[]}`, bearer(token))
		expectStatus(t, event, r, 400)
		if !strings.Contains(string(r.Raw), `"event":["Invalid input: expected object"]`) || strings.Contains(string(r.Raw), "lumaId") {
			t.Errorf("event %s: %s", event, r.Raw)
		}
	}
}

// 17c-security-deep-005: an officer deactivated while their request is under way changes nothing.
func TestOfficerWritesRecheckTheAccountAtCommit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/events", draftEvent, e.officer())).str("event", "id")
	contact := e.mustOK(e.post("/api/contacts", map[string]any{"name": "Ada Example", "types": []string{"speaker"}}, e.officer())).str("contact", "id")
	if contact == "" {
		t.Fatal("no contact id")
	}
	request := e.mustOK(e.post("/api/requests", purchase, e.officer())).str("request", "id")
	design := e.mustOK(e.post("/api/design-requests", designBody(), e.officer())).str("request", "id")
	body := map[string]any{"calendarKey": "internal", "title": "Sync", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}}
	meeting := e.mustOK(e.post("/api/orgcal/events", body, e.officer())).str("event", "id")
	if request == "" || design == "" || meeting == "" {
		t.Fatalf("request %q, design %q, meeting %q", request, design, meeting)
	}
	program := e.mustOK(e.post("/api/programs", weeklyProgram, e.officer())).str("program", "id")
	if program == "" {
		t.Fatal("no program id")
	}
	const register = "/api/buildspace-launchpad"
	project := map[string]any{"name": "Late", "description": "", "track": "Software", "stage": "Building", "links": []string{}, "mentorIds": []string{}}
	builder := map[string]any{"name": "Late", "projectId": "bs-moss", "joinedOn": "2026-10-05"}
	entry := map[string]any{"projectId": "bs-moss", "kind": "absence", "date": "2026-10-30", "body": "Late", "status": "on-track"}
	cover := formBody{files: []formFile{{"file", "c.png", "image/png", "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 64)}}}
	guests := formBody{fields: map[string]string{"kind": "luma_guests", "eventId": id}, files: []formFile{{"file", "guests.csv", "text/csv", "Name,Email\nAnn,ann@example.org\n"}}}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/events", with(draftEvent, "name", "Late")},
		{"PATCH", "/api/events/" + id, map[string]any{"name": "Late"}},
		{"PUT", "/api/events/" + id + "/cover", cover},
		{"DELETE", "/api/events/" + id + "/cover", nil},
		{"POST", "/api/events/import", guests},
		{"DELETE", "/api/events/" + id, nil},
		{"POST", "/api/people/reviews/nope", map[string]any{"decision": "reject"}},
		{"POST", "/api/people/holds/nope", map[string]any{"decision": "discard"}},
		{"POST", "/api/contacts", map[string]any{"name": "Late", "types": []string{"speaker"}}},
		{"PATCH", "/api/contacts/" + contact, map[string]any{"name": "Late"}},
		{"POST", "/api/contacts/" + contact + "/outreach", map[string]any{"date": "2026-11-01T10:00:00Z", "channel": "email", "outcome": "interested"}},
		{"DELETE", "/api/contacts/" + contact, nil},
		{"POST", "/api/requests", purchase},
		{"PATCH", "/api/requests/" + request, map[string]any{"title": "Late"}},
		{"POST", "/api/requests/" + request + "/submit", nil},
		{"DELETE", "/api/requests/" + request, nil},
		{"POST", "/api/design-requests", designBody()},
		{"POST", "/api/design-requests/" + design + "/comments", map[string]any{"body": "Late"}},
		{"POST", "/api/orgcal/events", body},
		{"PATCH", "/api/orgcal/events/" + meeting, map[string]any{"title": "Late"}},
		{"POST", "/api/orgcal/events/" + meeting + "/rsvp", map[string]any{"status": "accepted"}},
		{"DELETE", "/api/orgcal/events/" + meeting, nil},
		{"PUT", register + "/projects/bs-moss", project},
		{"PUT", register + "/people/late", builder},
		{"POST", register + "/activity", entry},
		{"POST", register + "/activity/bs-a2/resolve", nil},
		{"POST", register + "/people/bs-person-01/archive", nil},
		{"POST", register + "/people/bs-person-01/restore", nil},
		{"POST", register + "/projects/bs-moss/archive", nil},
		{"POST", register + "/projects/bs-moss/restore", nil},
		{"POST", "/api/programs", weeklyProgram},
		{"PATCH", "/api/programs/" + program, map[string]any{"name": "Late"}},
		{"POST", "/api/programs/" + program + "/exceptions", map[string]any{"onDate": "2026-11-01", "kind": "skip"}},
		{"DELETE", "/api/programs/" + program + "/exceptions?onDate=2026-11-01", nil},
		{"DELETE", "/api/programs/" + program, nil},
	} {
		e.exec(`UPDATE users SET active = 1 WHERE id = 'user-priya'`)
		officer := e.officer()
		r := changedAtCommit(t, e, `UPDATE users SET active = 0 WHERE id = 'user-priya'`, func() reply { return e.do(c.method, c.path, c.body, officer) })
		if expectStatus(t, c.method+" "+c.path, r, 403); !strings.Contains(string(r.Raw), "Account inactive") {
			t.Errorf("%s %s: refused for another reason: %s", c.method, c.path, r.Raw)
		}
	}
}
