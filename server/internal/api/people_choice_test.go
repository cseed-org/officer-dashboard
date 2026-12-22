package api

import (
	"context"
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

// An event linked to the Luma event gets its imports with or without an answer, so taking the
// answer back would change nothing: it is refused, and says what to do first.
func TestAChoiceALinkAlsoMakesIsNotTakenBack(t *testing.T) {
	const (
		plus, paste   = `INSERT INTO luma_links(event_id, luma_event_id) VALUES(?, 'evt-robot')`, `UPDATE events SET luma_url = 'https://lu.ma/event/evt-robot' WHERE id = ?`
		noLuma, unset = `INSERT INTO luma_links(event_id, no_luma) VALUES(?, 1) ON CONFLICT(event_id) DO UPDATE SET no_luma = 1`, `UPDATE events SET luma_url = NULL WHERE id = ?`
	)
	// Each refusal names what undoes that link, and doing so is enough.
	for what, link := range map[string]struct {
		made, undone []string
		says         string
	}{
		"Luma Plus":                 {[]string{plus}, []string{noLuma}, "First edit the event and choose No Luma."},
		"a pasted link":             {[]string{paste}, []string{unset}, "First open its handoff kit and choose Unlink."},
		"a pasted link, No Luma on": {[]string{paste, noLuma}, []string{unset}, "First open its handoff kit and choose Unlink."},
		"both":                      {[]string{plus, paste}, []string{unset, noLuma}, "First open its handoff kit and choose Unlink, then edit the event and choose No Luma."},
	} {
		e := newEnv(t)
		hack := e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...).str("eventId")
		e.mustOK(e.importCSV(robotCSV, and(robotNight, "eventId", hack)...))
		for _, q := range link.made {
			e.exec(q, hack)
		}
		more := robotCSV + "New Person,new@mail.example\n"
		answer := "/api/people/holds/" + e.mustOK(e.importCSV(more, and(robotNight, "dryRun", "true")...)).str("chosen", "id")
		r := e.post(answer, map[string]any{"decision": "forget"}, e.officer())
		expectStatus(t, what, r, 409)
		if got, want := r.str("error", "message"), "“Hack Night” is linked to this event on Luma, so its imports still go there. "+link.says; got != want {
			t.Errorf("%s: the refusal says %q, want %q", what, got, want)
		}
		if p := e.mustOK(e.importCSV(more, and(robotNight, "dryRun", "true")...)); p.str("chosen", "id") == "" {
			t.Errorf("%s: the choice is gone although it was refused: %s", what, p.Raw)
		}
		for i, q := range link.undone {
			if i > 0 {
				expectStatus(t, what+", half undone", e.post(answer, map[string]any{"decision": "forget"}, e.officer()), 409)
			}
			e.exec(q, hack)
		}
		e.mustOK(e.post(answer, map[string]any{"decision": "forget"}, e.officer()))
		if p := e.mustOK(e.importCSV(more, and(robotNight, "dryRun", "true")...)); p.at("eventId") != nil {
			t.Errorf("%s: still goes into Hack Night: %s", what, p.Raw)
		}
	}
}

// On Luma Plus, Unlink alone makes a published event publish a new Luma event. The refusal says to
// choose No Luma first, and following it publishes none.
func TestTakingAChoiceBackPublishesNothingOnLumaPlus(t *testing.T) {
	for _, follow := range []bool{true, false} {
		e, mock, _ := lumaEnv(t)
		owner, officer := e.owner(), e.officer()
		patch := func(id string, body map[string]any) {
			t.Helper()
			e.mustOK(e.do("PATCH", "/api/events/"+id, body, officer))
			e.srv.luma.Pass(context.Background())
		}
		id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Robot Social", "startsAt": "2026-10-23T18:00:00-07:00", "status": "published", "noLuma": true}, officer)).str("event", "id")
		e.mustOK(e.importCSV(robotCSV, and(robotNight, "eventId", id)...))
		e.exec(`UPDATE events SET luma_url = 'https://lu.ma/event/evt-robot' WHERE id = ?`, id)
		e.exec(`UPDATE luma_links SET no_luma = 0 WHERE event_id = ?`, id)
		e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
		e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
		e.srv.luma.Pass(context.Background())

		more := robotCSV + "New Person,new@mail.example\n"
		answer := "/api/people/holds/" + e.mustOK(e.importCSV(more, and(robotNight, "dryRun", "true")...)).str("chosen", "id")
		r := e.post(answer, map[string]any{"decision": "forget"}, officer)
		expectStatus(t, "linked", r, 409)
		if got, want := r.str("error", "message"), "“Robot Social” is linked to this event on Luma, so its imports still go there. First edit the event, choose No Luma and save. Then open its handoff kit and choose Unlink."; got != want {
			t.Errorf("the refusal says %q, want %q", got, want)
		}
		want := 1 // what the advice prevents
		if follow {
			want = 0
			patch(id, map[string]any{"noLuma": true})
		}
		patch(id, map[string]any{"lumaUrl": nil})
		if n := mock.Called("POST /v1/events/create"); n != want {
			t.Errorf("No Luma first %v: %d Luma events created, want %d", follow, n, want)
		}
		if follow {
			e.mustOK(e.post(answer, map[string]any{"decision": "forget"}, officer))
		}
	}
}

// The files that waited come in with the answer, so it says how many guests they brought.
func TestAChoiceCountsTheGuestsThatWaited(t *testing.T) {
	waits := []string{"lumaEventId", "evt-copy", "eventName", "Hack Night", "eventStartsAt", "2026-10-23T18:00:00-07:00"}
	old, newer := "name,email\nOne,one@mail.example\nTwo,two@mail.example\n", "name,email\nTwo,two@mail.example\nThree,three@mail.example\n"
	survey := "Email,Timestamp\none@mail.example,2026-10-24T09:00:00Z\n"
	setup := func() (*testEnv, string) {
		e := newEnv(t)
		hack := e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...).str("eventId")
		for _, r := range []reply{e.importCSV(old, waits...), e.importCSV(survey, and(waits, "kind", "reflections")...)} {
			if r.str("status") != "held" {
				t.Fatalf("held %s", r.Raw)
			}
		}
		return e, hack
	}
	e, hack := setup()
	into := e.mustOK(e.importCSV(newer, and([]string{"lumaEventId", "evt-copy", "eventName", "Autumn Hack", "eventStartsAt", "2026-10-23T18:00:00-07:00"}, "eventId", hack)...))
	if into.num("created") != 1 || into.num("waiting", "files") != 2 || into.num("waiting", "guests") != 2 {
		t.Errorf("import into: %s", into.Raw)
	}
	// Answered from the survey's question, the guest file that waited counts as well.
	e, hack = setup()
	id := ""
	for _, h := range e.get("/api/people/reviews", e.officer()).list("holds") {
		if h := h.(map[string]any); h["kind"] == "reflections" {
			id = h["id"].(string)
		}
	}
	r := e.mustOK(e.post("/api/people/holds/"+id, map[string]any{"decision": "same", "eventId": hack}, e.officer()))
	if r.num("waiting", "files") != 1 || r.num("waiting", "guests") != 2 {
		t.Errorf("answer: %s", r.Raw)
	}
	// Nothing waited: nothing is said.
	if r := e.mustOK(e.importCSV(newer, robotNight...)); r.at("waiting") != nil {
		t.Errorf("alone: %s", r.Raw)
	}
}

// Someone twice in a file, checked in under one row only, has come.
func TestAnAddressTwiceInAFileKeepsItsCheckIn(t *testing.T) {
	e := newEnv(t)
	id := e.mustOK(e.importCSV("name,email,approval_status,checked_in_at\nSam,sam@mail.example,approved,2026-10-24T01:00:00Z\nSam Lee,sam@mail.example,approved,\n", robotNight...)).str("eventId")
	if got := e.scalar(`SELECT name || '|' || (checked_in_at IS NOT NULL) FROM event_guests WHERE event_id = ?`, id); got != "Sam Lee|1" {
		t.Errorf("got %v", got)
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

// A second Luma listing of Hack Night has Maya under another guest id and not checked in, Sam
// on its waitlist, and one more guest who came. Maya's check-in and Sam's registration stay,
// however the file gets there.
func TestASecondListingKeepsTheCheckIns(t *testing.T) {
	const late = "api_id,name,email,approval_status,checked_in_at\n" +
		"gst-late-01,Maya Osei,maya.osei@uw.example,approved,\ngst-late-02,Nia Cole,nia.cole@mail.example,approved,2026-10-24T02:00:00Z\n" +
		"gst-late-03,Sam Kim,sam.kim@mail.example,waitlist,\n"
	first := lumaCSV(t, "hack-night.csv") + "gst-hn-90,Sam Kim,Sam,Kim,sam.kim@mail.example,2026-10-21T17:00:00Z,approved,\n"
	alone := newEnv(t)
	was := alone.mustOK(alone.importCSV(first, hackNight...))
	registered, checkedIn := was.num("metrics", "registered"), was.num("metrics", "checkedIn")
	check := func(t *testing.T, e *testEnv, event string) {
		t.Helper()
		survey := e.mustOK(e.importCSV("Email,Timestamp\nmaya.osei@uw.example,2026-10-24T09:00:00Z\n", "kind", "reflections", "eventId", event))
		got := [4]int64{survey.num("metrics", "registered"), survey.num("metrics", "checkedIn"), survey.num("metrics", "matchedReflections"), survey.num("metrics", "unmatchedReflections")}
		if want := [4]int64{registered + 1, checkedIn + 1, 1, 0}; got != want {
			t.Errorf("registered, checked in, answers matched and not: %v, want %v", got, want)
		}
	}
	for order, files := range map[string][2]string{"the late list second": {first, late}, "the late list first": {late, first}} {
		t.Run("same event/"+order, func(t *testing.T) {
			e := newEnv(t)
			event := e.mustOK(e.importCSV(files[0], hackNight...)).str("eventId")
			hold := e.importCSV(files[1], "lumaEventId", "evt-second", "eventName", "hack night!", "eventStartsAt", "2026-10-23T18:00:00-07:00").str("hold", "id")
			e.mustOK(e.post("/api/people/holds/"+hold, map[string]any{"decision": "same", "eventId": event}, e.officer()))
			check(t, e, event)
		})
		t.Run("import into that event/"+order, func(t *testing.T) {
			e := newEnv(t)
			event := e.mustOK(e.importCSV(files[0], hackNight...)).str("eventId")
			e.mustOK(e.importCSV(files[1], and(robotNight, "eventId", event)...))
			check(t, e, event)
		})
	}
	// The ingest API says "not checked in" as null. For a listing an officer sent into the event
	// that only means "not on this list". The event's own listing can still clear a check-in.
	t.Run("ingest", func(t *testing.T) {
		e := newEnv(t)
		event := e.mustOK(e.importCSV(first, hackNight...)).str("eventId")
		tok := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "t", "scopes": []string{"ingest:luma"}}, e.owner())).str("plaintext")
		ingest := func(luma, guest string) {
			t.Helper()
			body := map[string]any{"event": map[string]any{"lumaId": luma, "name": "Hack Night", "startsAt": "2026-10-23T18:00:00-07:00"},
				"guests": []any{map[string]any{"email": "maya.osei@uw.example", "lumaGuestId": guest, "checkedInAt": nil}}}
			if got := e.mustOK(e.post("/api/ingest/luma", body, bearer(tok))).str("eventId"); got != event {
				t.Fatalf("%s went into %s", luma, got)
			}
		}
		e.mustOK(e.importCSV(late, and(robotNight, "eventId", event)...))
		ingest("evt-robot", "gst-late-01")
		check(t, e, event)
		ingest("evt-hack", "gst-hn-01")
		if got := e.scalar(`SELECT count(checked_in_at) FROM event_guests WHERE event_id = ?`, event); got != checkedIn {
			t.Errorf("after the event's own listing took Maya's check-in back: %v checked in, want %v", got, checkedIn)
		}
	})
}

// "Nothing changed" for a file the event has must not hide that the choice was saved.
func TestAFileThatIsThereAlreadyStillSaysTheChoiceWasSaved(t *testing.T) {
	e := newEnv(t)
	hack := e.mustOK(e.importCSV(robotCSV, hackNight...)).str("eventId")
	into := e.mustOK(e.importCSV(robotCSV, and(robotNight, "eventId", hack)...))
	if into.str("status") != "already_imported" || into.str("chosen", "id") == "" || into.str("chosen", "by") == "" {
		t.Errorf("import into that event: %s", into.Raw)
	}
	hold := e.importCSV(robotCSV, "lumaEventId", "evt-copy", "eventName", "Hack Night", "eventStartsAt", "2026-10-23T18:00:00-07:00").str("hold", "id")
	same := e.mustOK(e.post("/api/people/holds/"+hold, map[string]any{"decision": "same", "eventId": hack}, e.officer()))
	if same.str("status") != "already_imported" || same.str("chosen", "id") == "" {
		t.Errorf("same event: %s", same.Raw)
	}
	if again := e.mustOK(e.importCSV(robotCSV, hackNight...)); again.str("status") != "already_imported" || again.at("chosen") != nil {
		t.Errorf("its own list, no choice: %s", again.Raw)
	}
}

// An officer corrects Ann's email to one that Bob's record still has.
func TestACorrectedEmailOnAnotherRecordIsNamed(t *testing.T) {
	uw, wrong := "ann@uw.example", "old@mail.example"
	p := cloudflare.Person{ID: "m-ann", FirstName: "Ann", LastName: "Lee", UWEmail: &uw, PersonalEmail: &wrong, JoinDate: "2026-01-01"}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Params []any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		if email := b.Params[0].(string); strings.Contains(email, "@") {
			p.PersonalEmail = &email
			if len(b.Params) == 3 { // cs_email and personal_email, one address
				p.CSEmail = &email
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []any{map[string]any{"success": true, "results": []any{p}}}})
	}))
	defer fake.Close()
	e := newEnv(t, func(cfg *Config) {
		client := cloudflare.New(cloudflare.Config{Token: "secret", AccountID: "a", DatabaseID: "d"})
		client.BaseURL = fake.URL
		cfg.Cloudflare = &cfsync.Service{Client: client, DB: cfg.DB}
	})
	e.member("m-ann", "Ann", "Lee", uw)
	e.member("m-bob", "Bob", "Ray", "Bob@Mail.example")
	edit := func(body map[string]any) reply {
		t.Helper()
		body["auditNote"] = "fix"
		return e.mustOK(e.do("PATCH", "/api/members/m-ann", body, e.director()))
	}
	r := edit(map[string]any{"personal_email": "bob@mail.example"})
	if l := r.list("emailsShared"); len(l) != 1 || r.str("emailsShared", 0, "email") != "bob@mail.example" || r.str("emailsShared", 0, "member") != "Bob Ray" {
		t.Errorf("shared: %s", r.Raw)
	}
	if r := edit(map[string]any{"major": "Design"}); len(r.list("emailsShared")) != 0 {
		t.Errorf("an edit that leaves the emails alone: %s", r.Raw)
	}
	if r := edit(map[string]any{"personal_email": "free@mail.example"}); r.at("emailsShared") == nil || len(r.list("emailsShared")) != 0 {
		t.Errorf("nobody else's: %s", r.Raw)
	}
	e.member("m-cy", "Cy", "Ito", "cy@cs.washington.edu")
	both := edit(map[string]any{"cs_email": "cy@cs.washington.edu", "personal_email": "cy@cs.washington.edu"})
	if l := both.list("emailsShared"); len(l) != 1 || both.str("emailsShared", 0, "member") != "Cy Ito" {
		t.Errorf("one address in two fields: %s", both.Raw)
	}
}
