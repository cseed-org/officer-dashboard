package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
)

// "Import into that event" is remembered for later imports of that Luma event. These are the
// ways that choice can go wrong.

const robotCSV = "name,email\nLena Torres,lena.torres@mail.example\n"

var robotNight = []string{"lumaEventId", "evt-robot", "eventName", "Robot Night", "eventStartsAt", "2026-10-23T12:00:00-07:00"}

func and(first []string, more ...string) []string {
	return append(append([]string{}, first...), more...)
}

func TestImportIntoThatEventCanBeTakenBack(t *testing.T) {
	for _, known := range []bool{true, false} { // whether Hack Night has a Luma id of its own
		e := newEnv(t)
		hack := e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...).str("eventId")
		if !known {
			e.exec(`UPDATE events SET luma_id = NULL WHERE id = ?`, hack)
		}
		tok := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "t", "scopes": []string{"ingest:luma"}}, e.owner())).str("plaintext")
		ingest := func(email string) string {
			t.Helper()
			return e.mustOK(e.post("/api/ingest/luma", map[string]any{"event": map[string]any{"lumaId": "evt-robot", "name": "Robot Night", "startsAt": "2026-10-23T12:00:00-07:00", "location": "Lab"}, "guests": []any{map[string]any{"email": email}}}, bearer(tok))).str("eventId")
		}
		stored := func() any {
			t.Helper()
			return e.scalar(`SELECT name || '|' || starts_at || '|' || coalesce(location,'') || '|' || coalesce(luma_id,'') FROM events WHERE id = ?`, hack)
		}
		was := stored()

		into := e.mustOK(e.importCSV(robotCSV, and(robotNight, "eventId", hack)...))
		if into.str("status") != "imported" || into.str("event", "name") != "Hack Night" || into.str("event", "id") != hack {
			t.Fatalf("known %v: the result does not name the event: %s", known, into.Raw)
		}
		more := robotCSV + "New Person,new@mail.example\n"
		preview := e.mustOK(e.importCSV(more, and(robotNight, "dryRun", "true")...))
		if preview.str("eventId") != hack || preview.str("event", "name") != "Hack Night" || preview.str("chosen", "at") == "" || preview.str("chosen", "by") == "" {
			t.Fatalf("known %v: the preview does not say where the file goes and why: %s", known, preview.Raw)
		}
		if got := ingest("one@mail.example"); got != hack {
			t.Errorf("known %v: ingest went to %s", known, got)
		}
		if got := stored(); got != was {
			t.Errorf("known %v: ingest for Robot Night changed Hack Night: %v, was %v", known, got, was)
		}

		answer := "/api/people/holds/" + preview.str("chosen", "id")
		r := e.mustOK(e.post(answer, map[string]any{"decision": "forget"}, e.officer()))
		if r.str("status") != "separate" || r.at("eventId") != nil {
			t.Errorf("known %v: %s", known, r.Raw)
		}
		expectStatus(t, "taken back twice", e.post(answer, map[string]any{"decision": "forget"}, e.officer()), 409)
		if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action = 'event.import_answer_closed' AND entity_id = ?`, hack); n != int64(1) {
			t.Errorf("known %v: %v audit entries", known, n)
		}
		if p := e.mustOK(e.importCSV(more, and(robotNight, "dryRun", "true")...)); p.at("eventId") != nil || p.at("event") != nil || p.at("chosen") != nil {
			t.Errorf("known %v: still goes into Hack Night: %s", known, p.Raw)
		}
		own := e.mustOK(e.importCSV(more, robotNight...))
		if own.str("status") != "imported" || own.str("event", "name") != "Robot Night" {
			t.Errorf("known %v: %s", known, own.Raw)
		}
		if got := ingest("two@mail.example"); got != own.str("eventId") || got == hack {
			t.Errorf("known %v: the next ingest went to %s", known, got)
		}
	}
}

// An officer's "same event" about a held file can be taken back as well.
func TestASameEventAnswerCanBeTakenBack(t *testing.T) {
	e := newEnv(t)
	made := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Hack Night", "startsAt": "2026-10-23T18:00:00-07:00"}, e.officer())).str("event", "id")
	hold := e.importCSV(robotCSV, hackNight...).str("hold", "id")
	expectStatus(t, "nothing to take back yet", e.post("/api/people/holds/"+hold, map[string]any{"decision": "forget"}, e.officer()), 409)
	e.mustOK(e.post("/api/people/holds/"+hold, map[string]any{"decision": "same", "eventId": made}, e.officer()))
	p := e.mustOK(e.importCSV(robotCSV+"New,new@mail.example\n", and(hackNight, "dryRun", "true")...))
	if p.str("event", "id") != made || p.str("chosen", "id") == "" {
		t.Fatalf("preview %s", p.Raw)
	}
	e.mustOK(e.post("/api/people/holds/"+p.str("chosen", "id"), map[string]any{"decision": "forget"}, e.officer()))
	if p := e.importCSV(robotCSV, and(hackNight, "dryRun", "true")...); p.at("eventId") != nil || p.num("hold", "rows") != 1 {
		t.Errorf("not asked again: %s", p.Raw)
	}
}

// A file for that Luma event already waits when the officer imports into another event.
func TestAChoiceAnswersTheQuestionThatWaits(t *testing.T) {
	renamed := []string{"lumaEventId", "evt-copy", "eventName", "Autumn Hack", "eventStartsAt", "2026-10-23T18:00:00-07:00"}
	waits := []string{"lumaEventId", "evt-copy", "eventName", "Hack Night", "eventStartsAt", "2026-10-23T18:00:00-07:00"}
	for what, upload := range map[string]string{"the same file": robotCSV, "a newer file": "name,email\nLena T.,lena.torres@mail.example\nNew,new@mail.example\n"} {
		e := newEnv(t)
		hack := e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...).str("eventId")
		if h := e.importCSV(robotCSV, waits...); h.str("status") != "held" {
			t.Fatalf("held %s", h.Raw)
		}
		survey := e.importCSV("Email,Timestamp\nlena.torres@mail.example,2026-10-24T09:00:00Z\n", and(waits, "kind", "reflections")...)
		if survey.str("status") != "held" {
			t.Fatalf("held survey %s", survey.Raw)
		}
		into := e.mustOK(e.importCSV(upload, and(renamed, "eventId", hack)...))
		if into.str("status") != "imported" || into.str("eventId") != hack || into.num("rows") != int64(strings.Count(upload, "\n")-1) {
			t.Fatalf("%s: into %s", what, into.Raw)
		}
		if n := len(e.get("/api/people/reviews", e.officer()).list("holds")); n != 0 {
			t.Errorf("%s: %d questions still wait", what, n)
		}
		if n := e.scalar(`SELECT count(*) FROM import_batches WHERE held_json IS NOT NULL`); n != int64(0) {
			t.Errorf("%s: %v files still held", what, n)
		}
		if n := e.scalar(`SELECT count(*) FROM reflections WHERE event_id = ?`, hack); n != int64(1) {
			t.Errorf("%s: the survey that waited was dropped (%v)", what, n)
		}
		if what == "a newer file" {
			if n := e.scalar(`SELECT name FROM event_guests WHERE event_id = ? AND email = 'lena.torres@mail.example'`, hack); n != "Lena T." {
				t.Errorf("the waiting file overwrote the newer one: %v", n)
			}
		}
		next := e.mustOK(e.importCSV(robotCSV+"Later,later@mail.example\n", renamed...))
		if next.str("eventId") != hack || e.scalar(`SELECT count(*) FROM events WHERE luma_id = 'evt-copy'`) != int64(0) {
			t.Errorf("%s: the next file made a second event: %s", what, next.Raw)
		}
	}
}

// Plus linked the event to evt-a. A file or an answer for evt-b must not give it that id too.
func TestAnEventHasOneLumaID(t *testing.T) {
	setup := func(t *testing.T) (*testEnv, string) {
		e := newEnv(t)
		hack := e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...).str("eventId")
		e.exec(`UPDATE events SET luma_id = NULL WHERE id = ?`, hack)
		e.exec(`INSERT INTO luma_links(event_id, luma_event_id, url) VALUES(?, 'evt-a', 'https://luma.com/abcd')`, hack)
		return e, hack
	}
	check := func(t *testing.T, e *testEnv, hack string, args []string) {
		t.Helper()
		if got := e.scalar(`SELECT luma_id FROM events WHERE id = ?`, hack); got != nil {
			t.Errorf("the event Plus links to evt-a got Luma id %v", got)
		}
		if next := e.importCSV(robotCSV+"Next,next@mail.example\n", args...); next.str("eventId") != hack {
			t.Errorf("not remembered: %s", next.Raw)
		}
		if got := e.scalar(`SELECT luma_id FROM events WHERE id = ?`, hack); got != nil {
			t.Errorf("the next import gave it Luma id %v", got)
		}
	}
	t.Run("import into that event", func(t *testing.T) {
		e, hack := setup(t)
		e.mustOK(e.importCSV(robotCSV, and(robotNight, "eventId", hack)...))
		check(t, e, hack, robotNight)
	})
	t.Run("same event", func(t *testing.T) {
		e, hack := setup(t)
		args := []string{"lumaEventId", "evt-b", "eventName", "Hack Night", "eventStartsAt", "2026-10-23T18:00:00-07:00"}
		hold := e.importCSV(robotCSV, args...).str("hold", "id")
		e.mustOK(e.post("/api/people/holds/"+hold, map[string]any{"decision": "same", "eventId": hack}, e.officer()))
		check(t, e, hack, args)
	})
}

// An officer types a guest's address into a member's record, then takes it out again. The
// events stay with the member, and the answer says so.
func TestRemovingAWrongEmailSaysWhatStays(t *testing.T) {
	uw := "ann@uw.example"
	p := cloudflare.Person{ID: "m-ann", FirstName: "Ann", LastName: "Lee", UWEmail: &uw, JoinDate: "2026-01-01"}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Params []any  `json:"params"`
			SQL    string `json:"sql"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		if p.PersonalEmail = nil; !strings.Contains(b.SQL, "personal_email=NULL") {
			email := b.Params[0].(string)
			p.PersonalEmail = &email
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []any{map[string]any{"success": true, "results": []any{p}}}})
	}))
	defer fake.Close()
	e := newEnv(t, func(cfg *Config) {
		client := cloudflare.New(cloudflare.Config{Token: "secret", AccountID: "a", DatabaseID: "d"})
		client.BaseURL = fake.URL
		cfg.Cloudflare = &cfsync.Service{Client: client, DB: cfg.DB}
	})
	e.mustOK(e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...))
	e.member("m-ann", "Ann", "Lee", uw)
	edit := func(email any) reply {
		t.Helper()
		return e.mustOK(e.do("PATCH", "/api/members/m-ann", map[string]any{"personal_email": email, "auditNote": "fix"}, e.director()))
	}
	if r := edit("lena.torres@mail.example"); r.num("eventsMoved") != 1 || r.num("eventsKept") != 0 {
		t.Fatalf("typo %s", r.Raw)
	}
	if r := edit(nil); r.num("eventsMoved") != 0 || r.at("eventsKept") == nil || r.num("eventsKept") != 1 {
		t.Errorf("removed: %s", r.Raw)
	}
	if r := edit("nobody@mail.example"); r.num("eventsKept") != 0 {
		t.Errorf("an unrelated edit: %s", r.Raw)
	}
}
