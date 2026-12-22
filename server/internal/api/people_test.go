package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

func lumaCSV(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/luma/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n") // a Windows checkout
}

// importCSV uploads a guest file. fields are alternating names and values.
func (e *testEnv) importCSV(content string, fields ...string) reply {
	e.t.Helper()
	f := map[string]string{"kind": "luma_guests"}
	for i := 0; i < len(fields); i += 2 {
		f[fields[i]] = fields[i+1]
	}
	return e.do("POST", "/api/events/import", formBody{fields: f, files: []formFile{{"file", "guests.csv", "text/csv", content}}}, e.officer())
}

func (e *testEnv) member(id, first, last, uw string) {
	e.t.Helper()
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		return q.SaveMember(context.Background(), cloudflare.Person{ID: id, FirstName: first, LastName: last, UWEmail: &uw, JoinDate: "2026-01-01"})
	}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) people(r reply, members, reviews, attendeesNew, attendeesKnown, already int64) {
	e.t.Helper()
	got := [5]int64{r.num("people", "members"), r.num("people", "reviews"), r.num("people", "attendeesNew"), r.num("people", "attendeesKnown"), r.num("people", "alreadyImported")}
	if want := [5]int64{members, reviews, attendeesNew, attendeesKnown, already}; r.Status != 200 || r.at("people") == nil || got != want {
		e.t.Fatalf("groups %v want %v: %d %s", got, want, r.Status, r.Raw)
	}
}

var hackNight = []string{"lumaEventId", "evt-hack", "eventName", "Hack Night", "eventStartsAt", "2026-10-23T18:00:00-07:00"}

func TestGuestImportPreviewGroupsPeopleAndWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.member("m-maya", "Maya", "Osei", "maya.osei@uw.example")
	e.member("m-jordan", "Jordan", "Lee", "jordan@uw.example")
	counts := `SELECT (SELECT count(*) FROM events) || ' ' || (SELECT count(*) FROM event_guests) || ' ' || (SELECT count(*) FROM attendees) || ' ' || (SELECT count(*) FROM match_reviews) || ' ' || (SELECT count(*) FROM import_batches) || ' ' || (SELECT count(*) FROM audit_log)`
	before := e.scalar(counts)
	csv := lumaCSV(t, "hack-night.csv")
	r := e.importCSV(csv, append(hackNight, "dryRun", "true")...)
	e.people(r, 1, 1, 3, 0, 0)
	if r.str("status") != "previewed" || r.at("eventId") != nil || r.at("hold") != nil || r.at("previousImport") != nil || r.num("skipped") != 1 || r.num("errors", 0, "row") != 7 {
		t.Fatalf("preview %s", r.Raw)
	}
	if len(r.list("nameMatches")) != 1 || r.at("nameMatches", 0, "id") != nil || r.str("nameMatches", 0, "member", "name") != "Jordan Lee" || r.str("nameMatches", 0, "member", "email") != "jordan@uw.example" || r.str("nameMatches", 0, "email") != "jlee.dev@mail.example" {
		t.Fatalf("name match %s", r.Raw)
	}
	if after := e.scalar(counts); after != before {
		t.Fatalf("the preview wrote: %v → %v", before, after)
	}

	done := e.importCSV(csv, hackNight...)
	e.people(done, 1, 1, 3, 0, 0)
	if done.str("status") != "imported" || done.str("eventId") == "" || done.str("nameMatches", 0, "id") == "" {
		t.Fatalf("import %s", done.Raw)
	}
	if b := e.scalar(`SELECT status || ' ' || rows_total || ' ' || file_name || ' ' || created_by || ' ' || counts_json FROM import_batches`); b != `applied 6 guests.csv user-priya {"members":1,"reviews":1,"attendeesNew":3,"attendeesKnown":0,"alreadyImported":0}` {
		t.Errorf("batch %v", b)
	}
	if n := e.scalar(`SELECT count(*) FROM event_guests WHERE batch_id = (SELECT id FROM import_batches) AND source = 'csv'`); n != int64(5) {
		t.Errorf("rows tied to the batch: %v", n)
	}
}

func TestTheSameFileTwiceChangesNothing(t *testing.T) {
	e := newEnv(t)
	csv := lumaCSV(t, "hack-night.csv")
	first := e.importCSV(csv, hackNight...)
	id := first.str("eventId")
	e.clock = e.clock.Add(48 * time.Hour)
	state := `SELECT (SELECT group_concat(email || coalesce(checked_in_at, '') || coalesce(attendee_id, '')) FROM event_guests WHERE event_id = ?) || (SELECT count(*) FROM audit_log)`
	before := e.scalar(state, id)
	for _, dry := range []string{"true", "false"} {
		r := e.importCSV(csv, "eventId", id, "dryRun", dry)
		e.people(r, 0, 0, 0, 0, 5)
		if r.num("created")+r.num("updated") != 0 || r.str("previousImport", "at") != "2026-10-31T18:00:00.000Z" || r.str("previousImport", "by") == "" || r.num("metrics", "registered") != first.num("metrics", "registered") {
			t.Fatalf("again (dry %s) %s", dry, r.Raw)
		}
		if want := map[string]string{"true": "previewed", "false": "already_imported"}[dry]; r.str("status") != want {
			t.Fatalf("status %q want %q", r.str("status"), want)
		}
	}
	if after := e.scalar(state, id); after != before {
		t.Fatal("a repeated file changed guests or the audit log")
	}
	if n := e.scalar(`SELECT count(*) FROM import_batches WHERE status = 'duplicate' AND duplicate_of IS NOT NULL`); n != int64(1) {
		t.Errorf("duplicate batches %v", n)
	}
	// The same guests in a newer export (a check-in added) are updated, not added.
	newer := e.importCSV(strings.Replace(csv, "2026-10-21T18:00:00Z,approved,", "2026-10-21T18:00:00Z,approved,2026-10-24T02:00:00Z", 1), "eventId", id)
	e.people(newer, 0, 0, 0, 0, 5)
	if newer.num("updated") != 5 || newer.num("created") != 0 || newer.num("metrics", "checkedIn") != 4 {
		t.Fatalf("newer export %s", newer.Raw)
	}
}

func TestARenamedCopyOfAnEventWaitsForAnOfficer(t *testing.T) {
	copyFields := []string{"lumaEventId", "evt-copy", "eventName", "HACK-NIGHT!", "eventStartsAt", "2026-10-23T20:30:00-07:00"}
	setup := func(t *testing.T) (*testEnv, string, string) {
		e := newEnv(t)
		e.member("m-maya", "Maya", "Osei", "maya.osei@uw.example")
		id := e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...).str("eventId")
		csv := lumaCSV(t, "hack-night-copy.csv")
		preview := e.importCSV(csv, append(copyFields, "dryRun", "true")...)
		e.people(preview, 1, 0, 1, 0, 0)
		if len(preview.list("hold", "candidates")) != 1 || preview.str("hold", "candidates", 0, "id") != id || preview.at("hold", "id") != nil || preview.str("status") != "previewed" {
			t.Fatalf("preview %s", preview.Raw)
		}
		events := e.scalar(`SELECT count(*) FROM events`)
		held := e.importCSV(csv, copyFields...)
		if held.Status != 200 || held.str("status") != "held" || held.at("eventId") != nil || held.str("hold", "candidates", 0, "name") != "Hack Night" || held.num("hold", "rows") != 2 || held.num("created") != 0 {
			t.Fatalf("held %s", held.Raw)
		}
		// Uploading it again keeps one question.
		again := e.importCSV(csv, copyFields...)
		if n := e.scalar(`SELECT count(*) FROM event_holds`); again.str("status") != "held" || n != int64(1) {
			t.Fatalf("holds %v: %s", n, again.Raw)
		}
		if n := e.scalar(`SELECT count(*) FROM events`); n != events || e.scalar(`SELECT count(*) FROM event_guests WHERE luma_guest_id LIKE 'gst-hc-%'`) != int64(0) {
			t.Fatal("a held import wrote events or guests")
		}
		list := e.get("/api/people/reviews", e.officer())
		if len(list.list("holds")) != 1 || list.str("holds", 0, "id") != again.str("hold", "id") || list.str("holds", 0, "fileName") != "guests.csv" || list.str("holds", 0, "createdBy") == "" {
			t.Fatalf("needs review %s", list.Raw)
		}
		return e, id, again.str("hold", "id")
	}

	t.Run("same event", func(t *testing.T) {
		e, id, hold := setup(t)
		expectStatus(t, "bad answer", e.post("/api/people/holds/"+hold, map[string]any{"decision": "maybe"}, e.officer()), 400)
		expectStatus(t, "which event?", e.post("/api/people/holds/"+hold, map[string]any{"decision": "same"}, e.officer()), 400)
		expectStatus(t, "not a choice", e.post("/api/people/holds/"+hold, map[string]any{"decision": "same", "eventId": "event-kickoff"}, e.officer()), 409)
		r := e.post("/api/people/holds/"+hold, map[string]any{"decision": "same", "eventId": id}, e.officer())
		e.people(r, 0, 0, 1, 0, 1) // Maya was there already
		if r.str("eventId") != id || r.str("status") != "imported" {
			t.Fatalf("resolved %s", r.Raw)
		}
		if n := e.scalar(`SELECT count(*) FROM event_guests WHERE event_id = ?`, id); n != int64(6) {
			t.Errorf("guests %v", n)
		}
		expectStatus(t, "answered twice", e.post("/api/people/holds/"+hold, map[string]any{"decision": "different"}, e.officer()), 409)
		if n := e.scalar(`SELECT count(*) FROM import_batches WHERE held_json IS NOT NULL`); n != int64(0) {
			t.Error("the held guests were kept after the answer")
		}
		// The answer is remembered for the next export of that Luma event.
		next := e.importCSV(strings.Replace(lumaCSV(t, "hack-night-copy.csv"), ",approved,\n", ",declined,\n", 1), copyFields...)
		if next.str("status") != "imported" || next.str("eventId") != id {
			t.Errorf("asked again %s", next.Raw)
		}
	})
	t.Run("different event", func(t *testing.T) {
		e, id, hold := setup(t)
		r := e.post("/api/people/holds/"+hold, map[string]any{"decision": "different"}, e.officer())
		e.people(r, 1, 0, 1, 0, 0)
		if r.str("eventId") == id || e.scalar(`SELECT name || '/' || luma_id FROM events WHERE id = ?`, r.str("eventId")) != "HACK-NIGHT!/evt-copy" {
			t.Fatalf("resolved %s", r.Raw)
		}
		if n := len(e.get("/api/people/reviews", e.officer()).list("holds")); n != 0 {
			t.Errorf("%d holds left", n)
		}
		if same := e.importCSV(lumaCSV(t, "hack-night-copy.csv"), copyFields...); same.str("status") != "already_imported" {
			t.Errorf("the resolved file again: %s", same.Raw)
		}
	})
	t.Run("the event was deleted meanwhile", func(t *testing.T) {
		e, id, hold := setup(t)
		e.mustOK(e.do("DELETE", "/api/events/"+id, nil, e.officer()))
		expectStatus(t, "same", e.post("/api/people/holds/"+hold, map[string]any{"decision": "same", "eventId": id}, e.officer()), 409)
		e.mustOK(e.post("/api/people/holds/"+hold, map[string]any{"decision": "different"}, e.officer()))
	})
}

func TestOtherTitlesAndDaysAreNotHeld(t *testing.T) {
	e := newEnv(t)
	e.mustOK(e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...))
	for i, f := range [][2]string{{"Hack Night 2", "2026-10-23T18:00:00-07:00"}, {"Hack Night", "2026-10-30T18:00:00-07:00"}} {
		r := e.importCSV("Name,Email\nA B,a@mail.example\n", "lumaEventId", "evt-other-"+string(rune('a'+i)), "eventName", f[0], "eventStartsAt", f[1])
		if r.str("status") != "imported" {
			t.Errorf("%v: %s", f, r.Raw)
		}
	}
}

func TestNameMatchesWaitForAnOfficer(t *testing.T) {
	e := newEnv(t)
	memberID := strings.Repeat("b", 71)
	e.member(memberID, "Jordan", "Lee", "jordan@uw.example")
	id := e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...).str("eventId")
	review := func() string {
		r := e.mustOK(e.get("/api/people/reviews", e.officer()))
		if len(r.list("matches")) == 0 {
			return ""
		}
		if len(r.list("matches")) != 1 || r.str("matches", 0, "member", "id") != memberID || r.num("matches", 0, "events") != 1 {
			t.Fatalf("matches %s", r.Raw)
		}
		return r.str("matches", 0, "id")
	}
	owner := func() any {
		return e.scalar(`SELECT coalesce(member_id, 'attendee') || ' ' || match FROM event_guests WHERE event_id = ? AND email = 'jlee.dev@mail.example'`, id)
	}
	rid := review()
	if owner() != "attendee name_pending" {
		t.Fatalf("before the answer %v", owner())
	}
	expectStatus(t, "anonymous list", e.get("/api/people/reviews", anon), 401)
	expectStatus(t, "anonymous", e.post("/api/people/reviews/"+rid, map[string]any{"decision": "confirm"}, anon), 401)
	expectStatus(t, "no answer", e.post("/api/people/reviews/"+rid, map[string]any{}, e.officer()), 400)
	expectStatus(t, "unknown", e.post("/api/people/reviews/nope", map[string]any{"decision": "confirm"}, e.director()), 404)
	// A yes gives the member an address, which takes Edit officers like any member edit.
	expectStatus(t, "a plain officer", e.post("/api/people/reviews/"+rid, map[string]any{"decision": "confirm"}, e.officer()), 403)
	if owner() != "attendee name_pending" || review() != rid {
		t.Fatalf("after a refused answer %v", owner())
	}
	e.mustOK(e.post("/api/people/reviews/"+rid, map[string]any{"decision": "confirm"}, e.director()))
	expectStatus(t, "twice", e.post("/api/people/reviews/"+rid, map[string]any{"decision": "reject"}, e.officer()), 409)
	if owner() != memberID+" alias" || review() != "" {
		t.Fatalf("after the answer %v", owner())
	}
	if n := e.scalar(`SELECT count(*) FROM attendees WHERE email = 'jlee.dev@mail.example'`); n != int64(0) {
		t.Error("the attendee row was kept")
	}
	if a := e.scalar(`SELECT actor_user_id FROM audit_log WHERE action = 'attendee.merged'`); a != "user-director" {
		t.Errorf("merge audited as %v", a)
	}
	// From now on the address is known.
	e.people(e.importCSV(lumaCSV(t, "demo-day.csv"), "lumaEventId", "evt-demo", "eventName", "Demo day", "eventStartsAt", "2026-10-29T18:00:00-07:00"), 1, 0, 1, 1, 0)
}

// A guest of two events joins the club: the member edit that records their address moves the
// history and removes the attendee.
func TestMemberEditMovesAttendeeHistory(t *testing.T) {
	p := cloudflare.Person{ID: "m-lena", FirstName: "Lena", LastName: "T.", JoinDate: "2026-10-30"}
	uw := "ltorres@uw.example"
	p.UWEmail = &uw
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Params []any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		email := b.Params[0].(string)
		p.PersonalEmail = &email
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []any{map[string]any{"success": true, "results": []any{p}}}})
	}))
	defer fake.Close()
	e := newEnv(t, func(cfg *Config) {
		client := cloudflare.New(cloudflare.Config{Token: "secret", AccountID: "a", DatabaseID: "d"})
		client.BaseURL = fake.URL
		cfg.Cloudflare = &cfsync.Service{Client: client, DB: cfg.DB}
	})
	e.mustOK(e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...))
	e.member(p.ID, p.FirstName, p.LastName, uw)
	demo := e.importCSV(lumaCSV(t, "demo-day.csv"), "lumaEventId", "evt-demo", "eventName", "Demo day", "eventStartsAt", "2026-10-29T18:00:00-07:00").str("eventId")
	lena := `SELECT count(*) FROM attendees WHERE email = 'lena.torres@mail.example'`
	if e.scalar(lena) != int64(1) {
		t.Fatal("Lena should be an attendee before the edit")
	}
	if r := e.mustOK(e.do("PATCH", "/api/members/m-lena", map[string]any{"personal_email": "lena.torres@mail.example", "auditNote": "She told us"}, e.director())); r.num("eventsMoved") != 2 {
		t.Errorf("events moved: %s", r.Raw)
	}
	if e.scalar(lena) != int64(0) {
		t.Error("the attendee row was kept")
	}
	if got := e.scalar(`SELECT count(*) || ' ' || sum(attended) FROM person_events WHERE person_kind = 'member' AND person_id = 'm-lena'`); got != "2 2" {
		t.Errorf("history %v", got)
	}
	// She had registered twice for Demo day.
	if got := e.scalar(`SELECT count(*) || ' ' || (min(registered_at) = ?) FROM event_guests WHERE event_id = ? AND member_id = 'm-lena'`, time.Date(2026, 10, 25, 17, 0, 0, 0, time.UTC).UnixMilli(), demo); got != "1 1" {
		t.Errorf("demo day rows %v", got)
	}
}

func TestNotThemNeedsNoPermissionAndAnOutdatedYesIsRefused(t *testing.T) {
	e := newEnv(t)
	e.member("m-jordan", "Jordan", "Lee", "jordan@uw.example")
	e.mustOK(e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...))
	rid := e.get("/api/people/reviews", e.officer()).str("matches", 0, "id")
	e.member("m-jordan2", "Jordan", "Lee", "jordan2@uw.example")
	r := e.post("/api/people/reviews/"+rid, map[string]any{"decision": "confirm"}, e.director())
	if r.Status != 409 || !strings.Contains(string(r.Raw), "out of date") {
		t.Fatalf("two members have the name: %d %s", r.Status, r.Raw)
	}
	e.mustOK(e.post("/api/people/reviews/"+rid, map[string]any{"decision": "reject"}, e.officer()))
}

var hackNightCopy = []string{"lumaEventId", "evt-copy", "eventName", "Hack Night", "eventStartsAt", "2026-10-23T18:00:00-07:00"}

const survey = "Email,Timestamp\nlena.torres@mail.example,2026-10-24T09:00:00Z\n"

// A survey file can make an event too, so it waits like a guest file, and one answer about
// the event settles both.
func TestASurveyOfALikelyDuplicateWaitsToo(t *testing.T) {
	e := newEnv(t)
	id := e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...).str("eventId")
	asSurvey := append([]string{"kind", "reflections"}, hackNightCopy...)
	if r := e.importCSV(survey, append(asSurvey, "dryRun", "true")...); r.str("hold", "kind") != "reflections" || r.at("eventId") != nil || r.at("people") != nil {
		t.Fatalf("preview %s", r.Raw)
	}
	held := e.importCSV(survey, asSurvey...)
	if held.str("status") != "held" || held.num("hold", "rows") != 1 || e.scalar(`SELECT count(*) FROM reflections WHERE email = 'lena.torres@mail.example'`) != int64(0) {
		t.Fatalf("survey %s", held.Raw)
	}
	guests := e.importCSV(lumaCSV(t, "hack-night-copy.csv"), hackNightCopy...)
	if guests.str("status") != "held" || len(e.get("/api/people/reviews", e.officer()).list("holds")) != 2 {
		t.Fatalf("guests %s", guests.Raw)
	}
	r := e.post("/api/people/holds/"+held.str("hold", "id"), map[string]any{"decision": "same", "eventId": id}, e.officer())
	if r.Status != 200 || r.str("status") != "imported" || r.str("kind") != "reflections" || r.num("created") != 1 || r.str("eventId") != id {
		t.Fatalf("answer %s", r.Raw)
	}
	if n := len(e.get("/api/people/reviews", e.officer()).list("holds")); n != 0 {
		t.Errorf("%d holds left", n)
	}
	if got := e.scalar(`SELECT (SELECT count(*) FROM events WHERE name = 'Hack Night' AND luma_id IS NOT NULL) || ' ' || (SELECT count(*) FROM event_guests WHERE event_id = ?1 AND luma_guest_id LIKE 'gst-hc-%') || ' ' || (SELECT count(*) FROM reflections WHERE event_id = ?1)`, id); got != "2 2 1" { // the seed has a Hack Night of its own
		t.Errorf("events, guests and answers: %v", got)
	}
	if again := e.importCSV(survey, asSurvey...); again.str("status") != "already_imported" || again.str("previousImport", "by") == "" {
		t.Errorf("the same survey again %s", again.Raw)
	}
}

func TestADiscardedImportLeavesNothingBehind(t *testing.T) {
	e := newEnv(t)
	e.mustOK(e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...))
	people := `SELECT (SELECT count(*) FROM attendees) || ' ' || (SELECT count(*) FROM event_guests) || ' ' || (SELECT count(*) FROM events) || ' ' || (SELECT count(*) FROM import_batches) || ' ' || (SELECT count(*) FROM event_holds)`
	before := e.scalar(people)
	hold := e.importCSV(lumaCSV(t, "hack-night-copy.csv"), hackNightCopy...).str("hold", "id")
	r := e.post("/api/people/holds/"+hold, map[string]any{"decision": "discard"}, e.officer())
	if r.Status != 200 || r.str("status") != "discarded" || r.at("eventId") != nil || r.num("created") != 0 {
		t.Fatalf("discard %d %s", r.Status, r.Raw)
	}
	if after := e.scalar(people); after != before {
		t.Errorf("left behind: %v, was %v", after, before)
	}
	a := e.scalar(`SELECT actor_user_id || ' ' || before_json FROM audit_log WHERE action = 'event.import_discarded'`).(string)
	if !strings.HasPrefix(a, "user-priya ") || !strings.Contains(a, `"rows":2`) || strings.Contains(a, "mail.example") {
		t.Errorf("audit %s", a)
	}
	expectStatus(t, "answered twice", e.post("/api/people/holds/"+hold, map[string]any{"decision": "different"}, e.officer()), 404)
}

func TestEveryPossibleDuplicateIsOffered(t *testing.T) {
	e := newEnv(t)
	ids := []string{}
	for i, status := range []string{"cancelled", "published", "published"} {
		id := "ev-w" + string(rune('0'+i))
		if err := e.db.Write(context.Background(), func(q *store.Queries) error {
			return q.InsertEvent(context.Background(), store.Event{ID: id, Name: "Workshop", StartsAt: "2026-10-23T1" + string(rune('0'+i)) + ":00:00-07:00", Status: status, CreatedAt: store.Ms(i)})
		}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	r := e.importCSV(lumaCSV(t, "hack-night.csv"), "lumaEventId", "evt-w", "eventName", "Workshop", "eventStartsAt", "2026-10-23T15:00:00-07:00")
	if r.str("status") != "held" || len(r.list("hold", "candidates")) != 2 || r.str("hold", "candidates", 0, "id") != ids[1] || r.str("hold", "candidates", 1, "id") != ids[2] {
		t.Fatalf("candidates %s", r.Raw)
	}
	done := e.post("/api/people/holds/"+r.str("hold", "id"), map[string]any{"decision": "same", "eventId": ids[2]}, e.officer())
	if done.str("eventId") != ids[2] || done.num("created") != 5 {
		t.Fatalf("into the second one: %s", done.Raw)
	}
}

// The ingest API has nobody to ask, so it imports and an officer is shown the pair.
func TestAnIngestedDuplicateIsListed(t *testing.T) {
	e := newEnv(t)
	first := e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...).str("eventId")
	tok := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "t", "scopes": []string{"ingest:luma"}}, e.owner())).str("plaintext")
	ingest := func(lumaID string) string {
		return e.mustOK(e.post("/api/ingest/luma", map[string]any{"event": map[string]any{"lumaId": lumaID, "name": "hack night", "startsAt": "2026-10-23T19:00:00-07:00"}, "guests": []any{map[string]any{"email": "new@mail.example", "name": "New"}}}, bearer(tok))).str("eventId")
	}
	made := ingest("evt-ing")
	ingest("evt-ing")
	list := e.get("/api/people/reviews", e.officer())
	if len(list.list("holds")) != 1 || list.str("holds", 0, "eventId") != made || list.str("holds", 0, "name") != "hack night" || list.str("holds", 0, "candidates", 0, "id") != first || list.num("holds", 0, "rows") != 0 {
		t.Fatalf("needs review %s", list.Raw)
	}
	hold := "/api/people/holds/" + list.str("holds", 0, "id")
	for _, answer := range []map[string]any{{"decision": "discard"}, {"decision": "same", "eventId": first}} {
		expectStatus(t, "nothing waits", e.post(hold, answer, e.officer()), 409)
	}
	r := e.post(hold, map[string]any{"decision": "different"}, e.officer())
	if r.Status != 200 || r.str("status") != "separate" || r.str("eventId") != made || r.num("metrics", "registered") != 1 {
		t.Fatalf("different %d %s", r.Status, r.Raw)
	}
	ingest("evt-ing")
	if n := len(e.get("/api/people/reviews", e.officer()).list("holds")); n != 0 {
		t.Errorf("%d listed after the answer", n)
	}
	// Another one, settled by deleting it.
	copied := ingest("evt-ing2")
	if n := len(e.get("/api/people/reviews", e.officer()).list("holds")); n != 1 {
		t.Fatalf("%d listed", n)
	}
	e.mustOK(e.do("DELETE", "/api/events/"+copied, nil, e.officer()))
	if n := len(e.get("/api/people/reviews", e.officer()).list("holds")); n != 0 {
		t.Errorf("%d listed after the delete", n)
	}
}

// The same guest with another email stays one row, however the id was sent.
func TestIngestTrimsTheLumaGuestID(t *testing.T) {
	e := newEnv(t)
	tok := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "t", "scopes": []string{"ingest:luma"}}, e.owner())).str("plaintext")
	for _, g := range [][2]string{{" g-1 ", "new@mail.example"}, {"g-1", "other@mail.example"}} {
		e.mustOK(e.post("/api/ingest/luma", map[string]any{"event": map[string]any{"lumaId": "evt-ing", "name": "hack night", "startsAt": "2026-10-23T19:00:00-07:00"}, "guests": []any{map[string]any{"email": g[1], "name": "New", "lumaGuestId": g[0]}}}, bearer(tok)))
	}
	if got := e.scalar(`SELECT group_concat(email || '|' || luma_guest_id) FROM event_guests WHERE trim(luma_guest_id) = 'g-1'`); got != "other@mail.example|g-1" {
		t.Errorf("rows %v", got)
	}
}

// Luma Plus keeps the Luma event id in luma_links, not on the event.
func TestACSVFindsTheEventPlusPublished(t *testing.T) {
	for _, name := range []string{"Hack Night", "Renamed on Luma"} {
		e := newEnv(t)
		if err := e.db.Write(context.Background(), func(q *store.Queries) error {
			if err := q.InsertEvent(context.Background(), store.Event{ID: "ev-plus", Name: "Hack Night", StartsAt: "2026-10-23T18:00:00-07:00", Status: "published"}); err != nil {
				return err
			}
			return q.Exec(context.Background(), `INSERT INTO luma_links(event_id, luma_event_id, url) VALUES('ev-plus', 'evt-hack', 'https://luma.com/abcd')`)
		}); err != nil {
			t.Fatal(err)
		}
		r := e.importCSV(lumaCSV(t, "hack-night.csv"), "lumaEventId", "evt-hack", "eventName", name, "eventStartsAt", "2026-10-23T18:00:00-07:00")
		if r.str("status") != "imported" || r.str("eventId") != "ev-plus" {
			t.Errorf("%s: %s", name, r.Raw)
		}
	}
}

func TestTheSameFileAfterATimeZoneFixIsImported(t *testing.T) {
	e := newEnv(t)
	csv := "name,email,created_at,checked_in_at\nAnn Lee,ann@mail.example,2026-10-20 10:00,2026-10-23 18:10\n"
	id := e.importCSV(csv, hackNight...).str("eventId")
	at := func() int64 { return e.scalar(`SELECT checked_in_at FROM event_guests WHERE event_id = ?`, id).(int64) }
	before := at()
	if _, err := e.db.W.Exec(`UPDATE club_settings SET club_timezone = 'America/New_York'`); err != nil {
		t.Fatal(err)
	}
	r := e.importCSV(csv, "eventId", id)
	if r.str("status") != "imported" || before-at() != (3*time.Hour).Milliseconds() {
		t.Errorf("%s: %d → %d", r.str("status"), before, at())
	}
	if again := e.importCSV(csv, "eventId", id); again.str("status") != "already_imported" {
		t.Errorf("and then a repeat: %s", again.Raw)
	}
}

func TestUnreadableAndHugeFilesAreRefused(t *testing.T) {
	e := newEnv(t)
	u16 := "\xff\xfe"
	for _, c := range utf16.Encode([]rune("name,email\nZoë,zoe@mail.example\n")) {
		u16 += string([]byte{byte(c), byte(c >> 8)})
	}
	events := e.scalar(`SELECT count(*) FROM events`)
	for what, c := range map[string]struct{ csv, says string }{
		"Windows-1252": {"name,email\nZo\xeb M\xfcller,zoe@mail.example\n", "UTF-8"},
		"UTF-16":       {u16, "UTF-8"},
		"5,001 rows":   {"name,email\n" + strings.Repeat("A B,a@mail.example\n", 5001), "5001 rows. The limit is 5000"},
	} {
		for _, kind := range []string{"luma_guests", "reflections"} {
			r := e.importCSV(strings.Replace(c.csv, "name,email", map[string]string{"luma_guests": "name,email", "reflections": "timestamp,email"}[kind], 1), append([]string{"kind", kind}, hackNight...)...)
			if r.Status != 422 || !strings.Contains(string(r.Raw), c.says) {
				t.Errorf("%s as %s: %d %.200s", what, kind, r.Status, r.Raw)
			}
		}
	}
	if n := e.scalar(`SELECT count(*) FROM events`); n != events {
		t.Error("a refused file made an event")
	}
	if r := e.importCSV("\ufeffname,email\nZoë Müller,zoe@mail.example\n", hackNight...); r.str("status") != "imported" {
		t.Errorf("UTF-8 with a byte order mark: %s", r.Raw)
	}
}

func TestAFileWithNothingToImportSavesNothing(t *testing.T) {
	e := newEnv(t)
	saved := `SELECT (SELECT count(*) FROM events) || ' ' || (SELECT count(*) FROM import_batches)`
	before := e.scalar(saved)
	for what, c := range map[string]struct {
		args      []string
		csv, says string
	}{
		"header only":        {hackNight, "name,email\n", "nothing under it"},
		"header only, check": {append([]string{"dryRun", "true"}, hackNight...), "name,email\n\n", "nothing under it"},
		"header only survey": {append([]string{"kind", "reflections"}, hackNight...), "email,timestamp\n", "nothing under it"},
		"no readable row":    {hackNight, "name,email\nAnn,not-an-email\n", "No row in this file could be read"},
		"an image":           {hackNight, "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\"x\"", "isn't a readable CSV file"},
		"a spreadsheet":      {hackNight, "PK\x03\x04\x14\x00\x06\x00", "isn't a readable CSV file"},
	} {
		if r := e.importCSV(c.csv, c.args...); r.Status != 422 || !strings.Contains(string(r.Raw), c.says) {
			t.Errorf("%s: %d %s", what, r.Status, r.Raw)
		}
	}
	if after := e.scalar(saved); after != before {
		t.Errorf("events and batches %v, were %v", after, before)
	}
	// A check still shows which rows are bad.
	if r := e.importCSV("name,email\nAnn,not-an-email\n", append([]string{"dryRun", "true"}, hackNight...)...); r.Status != 200 || len(r.list("errors")) != 1 {
		t.Errorf("check %d %s", r.Status, r.Raw)
	}
}

// Same day and mostly the same people under another title: a notice, never a hold.
func TestARenamedEventWithTheSameGuestsIsPointedOut(t *testing.T) {
	e := newEnv(t)
	first := e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...).str("eventId")
	renamed := []string{"lumaEventId", "evt-renamed", "eventName", "Autumn Hackathon", "eventStartsAt", "2026-10-23T12:00:00-07:00"}
	check := func(csv string, args []string) reply {
		t.Helper()
		return e.mustOK(e.importCSV(csv, append([]string{"dryRun", "true"}, args...)...))
	}
	r := check(lumaCSV(t, "hack-night.csv"), renamed)
	if r.str("similarEvent", "id") != first || r.str("similarEvent", "name") != "Hack Night" || r.num("similarEvent", "shared") != r.num("similarEvent", "people") || r.at("hold") != nil {
		t.Fatalf("preview %s", r.Raw)
	}
	half := "email\nlena.torres@mail.example\nsomeone.else@mail.example\n"
	if r := check(half, renamed); r.str("similarEvent", "id") != first || r.num("similarEvent", "shared") != 1 || r.num("similarEvent", "people") != 2 {
		t.Errorf("half of them: %s", r.Raw)
	}
	for what, r := range map[string]reply{
		"a third of them":  check(half+"third@mail.example\n", renamed),
		"another day":      check(half, []string{"lumaEventId", "evt-renamed", "eventName", "Autumn Hackathon", "eventStartsAt", "2026-10-24T12:00:00-07:00"}),
		"the event itself": check(half, []string{"eventId", first}),
	} {
		if r.at("similarEvent") != nil {
			t.Errorf("%s: %s", what, r.Raw)
		}
	}
	// "Import into that event" is remembered like an answer, for the ingest API too.
	into := e.mustOK(e.importCSV(half, append([]string{"eventId", first}, renamed...)...))
	if into.str("eventId") != first || into.str("status") != "imported" {
		t.Fatalf("into %s", into.Raw)
	}
	if again := e.importCSV(half, renamed...); again.str("status") != "already_imported" || again.str("eventId") != first {
		t.Errorf("the next import forgot: %s", again.Raw)
	}
	// Without the button the import goes ahead on its own.
	other := e.mustOK(e.importCSV(lumaCSV(t, "hack-night.csv"), "lumaEventId", "evt-other", "eventName", "Robot Night", "eventStartsAt", "2026-10-23T12:00:00-07:00"))
	if other.str("status") != "imported" || other.str("eventId") == first || other.at("similarEvent") != nil {
		t.Errorf("a notice held the import: %s", other.Raw)
	}
}

func TestANameTwoMembersHaveIsExplained(t *testing.T) {
	e := newEnv(t)
	e.member("m-jordan", "Jordan", "Lee", "jordan@uw.example")
	e.member("m-jordan2", "Jordan", "Lee", "jordan2@uw.example")
	csv := "name,email\nJordan Lee,jlee@mail.example\nJordan Lee,jordan@uw.example\nAnn Yu,ann@mail.example\n"
	r := e.importCSV(csv, append([]string{"dryRun", "true"}, hackNight...)...)
	if len(r.list("sharedNames")) != 1 || r.str("sharedNames", 0, "email") != "jlee@mail.example" || r.num("sharedNames", 0, "members") != 2 || len(r.list("nameMatches")) != 0 {
		t.Fatalf("preview %s", r.Raw)
	}
}
