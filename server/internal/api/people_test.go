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
		if preview.str("hold", "candidate", "id") != id || preview.at("hold", "id") != nil || preview.str("status") != "previewed" {
			t.Fatalf("preview %s", preview.Raw)
		}
		events := e.scalar(`SELECT count(*) FROM events`)
		held := e.importCSV(csv, copyFields...)
		if held.Status != 200 || held.str("status") != "held" || held.at("eventId") != nil || held.str("hold", "candidate", "name") != "Hack Night" || held.num("hold", "rows") != 2 || held.num("created") != 0 {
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
		r := e.post("/api/people/holds/"+hold, map[string]any{"decision": "same"}, e.officer())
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
		expectStatus(t, "same", e.post("/api/people/holds/"+hold, map[string]any{"decision": "same"}, e.officer()), 409)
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
	e.member("m-jordan", "Jordan", "Lee", "jordan@uw.example")
	id := e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...).str("eventId")
	review := func() string {
		r := e.mustOK(e.get("/api/people/reviews", e.officer()))
		if len(r.list("matches")) == 0 {
			return ""
		}
		if len(r.list("matches")) != 1 || r.str("matches", 0, "member", "id") != "m-jordan" || r.num("matches", 0, "events") != 1 {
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
	expectStatus(t, "unknown", e.post("/api/people/reviews/nope", map[string]any{"decision": "confirm"}, e.officer()), 404)
	e.mustOK(e.post("/api/people/reviews/"+rid, map[string]any{"decision": "confirm"}, e.officer()))
	expectStatus(t, "twice", e.post("/api/people/reviews/"+rid, map[string]any{"decision": "reject"}, e.officer()), 409)
	if owner() != "m-jordan alias" || review() != "" {
		t.Fatalf("after the answer %v", owner())
	}
	if n := e.scalar(`SELECT count(*) FROM attendees WHERE email = 'jlee.dev@mail.example'`); n != int64(0) {
		t.Error("the attendee row was kept")
	}
	if a := e.scalar(`SELECT actor_user_id FROM audit_log WHERE action = 'attendee.merged'`); a != "user-priya" {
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
	e.mustOK(e.do("PATCH", "/api/members/m-lena", map[string]any{"personal_email": "lena.torres@mail.example", "auditNote": "She told us"}, e.director()))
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
