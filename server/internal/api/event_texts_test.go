package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/lumasync"
	"officerdashboard/internal/orgcal"
)

const internalText = "INTERNAL-NOTES: the speaker fee is 200 dollars"

func (e *testEnv) texts(id string) (notes, luma any) {
	e.t.Helper()
	d := e.mustOK(e.get("/api/events/"+id, e.officer()))
	return d.at("event", "description"), d.at("event", "lumaDescription")
}

// The two texts are apart: each is set, cleared and limited on its own, and nobody having written a
// Luma description (null) isn't the same as an officer clearing it ("").
func TestEventNotesAndLumaDescriptionAreApart(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.newEvent("Two texts")
	patch := func(body map[string]any, status int) {
		t.Helper()
		expectStatus(t, "patch", e.do("PATCH", "/api/events/"+id, body, e.officer()), status)
	}
	want := func(step string, notes, luma any) {
		t.Helper()
		if n, l := e.texts(id); n != notes || l != luma {
			t.Fatalf("%s: notes %v, Luma description %v", step, n, l)
		}
	}
	patch(map[string]any{"description": internalText}, 200)
	want("notes only", internalText, nil)
	patch(map[string]any{"lumaDescription": " \n"}, 200)
	patch(map[string]any{"lumaDescription": nil}, 200)
	want("an empty text over none", internalText, nil)
	patch(map[string]any{"lumaDescription": "Doors at six"}, 200)
	patch(map[string]any{"name": "Renamed"}, 200)
	want("both", internalText, "Doors at six")
	patch(map[string]any{"lumaDescription": nil}, 200)
	want("cleared", internalText, "")
	patch(map[string]any{"description": strings.Repeat("é", 20000), "lumaDescription": strings.Repeat("é", 5000)}, 200)
	patch(map[string]any{"description": strings.Repeat("é", 20001)}, 400)
	patch(map[string]any{"lumaDescription": strings.Repeat("é", 5001)}, 400)
	made := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Made", "startsAt": "2026-11-20T18:00:00-08:00", "description": "n", "lumaDescription": "l"}, e.officer()))
	if n, l := e.texts(made.str("event", "id")); n != "n" || l != "l" {
		t.Fatalf("created with %v and %v", n, l)
	}
}

// A save made from an older text is refused, whoever wrote the newer one, and saves nothing at all.
func TestEventTextFromAnOlderVersionIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.newEvent("Two writers")
	for _, field := range []string{"description", "lumaDescription"} {
		save := func(text, was any, status int) reply {
			t.Helper()
			r := e.do("PATCH", "/api/events/"+id, map[string]any{field: text, field + "Was": was, "location": "Hall " + field}, e.officer())
			expectStatus(t, field, r, status)
			return r
		}
		save("First", nil, 200)
		e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{field: "First\n\n## Updates\nAdded by the dashboard", "location": "Kept"}, e.officer()))
		r := save("First, edited", "First", 409)
		if !strings.Contains(string(r.Raw), `"`+field+`":["This text changed`) {
			t.Fatalf("the answer doesn't name the field: %s", r.Raw)
		}
		d := e.mustOK(e.get("/api/events/"+id, e.officer()))
		if !strings.Contains(d.str("event", field), "## Updates") || d.str("event", "location") != "Kept" {
			t.Fatalf("overwritten: %s", d.Raw)
		}
		save("First, edited", "First\n\n## Updates\nAdded by the dashboard\n", 200) // spaces at the end don't count
		save("First, edited", "anything", 200)                                      // the same text again
		// Without the older text (agents, scripts) the save goes through, as before.
		e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{field: "From a script"}, e.officer()))
	}
}

// The notes reach no request to Luma through the API, and a change made on Luma comes back into the
// Luma description only.
func TestEventNotesStayOffLuma(t *testing.T) {
	t.Parallel()
	e, mock, _ := lumaEnv(t)
	owner, officer := e.owner(), e.officer()
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
	id := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Notes", "startsAt": testNow.Add(72 * time.Hour).UTC().Format(time.RFC3339), "status": "published", "description": internalText}, officer)).str("event", "id")
	e.srv.luma.Pass(context.Background())
	if b := mock.Last("POST /v1/events/create"); b == nil || b["description_md"] != nil {
		t.Fatalf("create %v", b)
	}
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"description": internalText + " again", "lumaDescription": "Public text"}, officer))
	e.srv.luma.Pass(context.Background())
	if b := mock.Last("POST /v1/events/update"); b == nil || b["description_md"] != "Public text" {
		t.Fatalf("update %v", b)
	}
	// The form sends every field with each save. Saving only the notes sends Luma nothing.
	n := mock.Called("POST /v1/events/update")
	d := e.mustOK(e.get("/api/events/"+id, officer))
	form := map[string]any{"noLuma": false, "description": internalText + " and more"}
	for _, key := range []string{"name", "startsAt", "endsAt", "location", "capacity", "status"} {
		form[key] = d.at("event", key)
	}
	e.mustOK(e.do("PATCH", "/api/events/"+id, form, officer))
	e.srv.luma.Pass(context.Background())
	if got := mock.Called("POST /v1/events/update"); got != n {
		t.Fatalf("a save of only the notes sent %d updates", got-n)
	}
	raw, _ := json.Marshal(mock.Bodies)
	if strings.Contains(string(raw), "INTERNAL-NOTES") {
		t.Fatalf("the notes went to Luma: %s", raw)
	}
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	data := mock.EventJSON(e.mustOK(e.get("/api/events/"+id, officer)).str("event", "luma", "lumaEventId"))
	data["description_md"] = "Edited on Luma"
	res, err := mock.Hook(srv.URL+lumasync.HookPath, "msg-n", "event.updated", data, e.clock.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("hook %d", res.StatusCode)
	}
	if notes, luma := e.texts(id); notes != internalText+" and more" || luma != "Edited on Luma" {
		t.Fatalf("notes %v, Luma description %v", notes, luma)
	}
}

// Officers read the notes on the calendar entry. With one guest who is no active officer, the entry
// leaves them out; officers' own copies keep them, and they are back once the guest is gone.
func TestOutsideGuestsNeverGetTheNotes(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	cal := calendarOfficer(t, e)
	id := e.newEvent("Panel")
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"status": "published", "description": internalText}, e.officer()))
	e.srv.WaitBackground()
	gid := e.orgGoogleID("event-" + id)
	entry := func(step string, notes bool) {
		t.Helper()
		e.syncOrg(time.Minute)
		g, _ := f.event("events", gid)
		if strings.Contains(g.Description, "INTERNAL-NOTES") != notes {
			t.Fatalf("%s: %q", step, g.Description)
		}
		if !strings.Contains(g.Description, orgBlockLink) || stripOrgBlock(g.Description) != map[bool]string{true: internalText}[notes] {
			t.Fatalf("%s: %q", step, g.Description)
		}
		if c := e.onlyCopy(f, cal); !strings.Contains(c.Description, "INTERNAL-NOTES") {
			t.Fatalf("%s: the officer's own copy lost the notes: %q", step, c.Description)
		}
	}
	guests := func(more ...any) {
		t.Helper()
		list := append([]any{map[string]any{"kind": "all", "ref": ""}}, more...)
		e.mustOK(e.do("PATCH", "/api/orgcal/events/event-"+id, map[string]any{"sendInvites": true, "invitees": list}, e.officer()))
	}
	entry("officers only", true)
	guests(map[string]any{"kind": "email", "ref": "priya@example.org"})
	entry("an officer by address", true)
	f.clear()
	guests(map[string]any{"kind": "email", "ref": "speaker@partner.example"})
	entry("an outside guest", false)
	// Not in any request since that guest was added, except to the officer's own calendar.
	for _, method := range []string{"POST", "PATCH", "PUT"} {
		for _, w := range f.writes(method, "") {
			if raw, _ := json.Marshal(w.Body); strings.Contains(string(raw), "INTERNAL-NOTES") && !strings.HasPrefix(w.Path, "/calendars/"+cal+"/") {
				t.Fatalf("%s %s sent the notes", method, w.Path)
			}
		}
	}
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"description": internalText, "location": "Hall C"}, e.officer()))
	entry("edited with an outside guest", false)
	guests()
	entry("the guest is gone", true)
	// Someone who was an officer is outside too.
	guests(map[string]any{"kind": "email", "ref": "priya@example.org"})
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	e.syncOrg(24 * time.Hour)
	if g, _ := f.event("events", gid); strings.Contains(g.Description, "INTERNAL-NOTES") {
		t.Fatalf("a former officer still gets the notes: %q", g.Description)
	}
}

// Google takes 8,192 characters: only its copy is cut, with a link to the event, and what Google
// has never comes back.
func TestLongNotesAreCutForGoogleOnly(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := e.newEvent("Long notes")
	notes := strings.TrimSpace(strings.Repeat("Bring 🎉 cables and the big banner.\n", 550))
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"status": "published", "description": notes}, e.officer()))
	e.srv.WaitBackground()
	gid := e.orgGoogleID("event-" + id)
	g, _ := f.event("events", gid)
	if n := utf16Len(g.Description); n > googleDescriptionMax || n < googleDescriptionMax-1200 {
		t.Fatalf("Google has %d characters", n)
	}
	cut := stripOrgBlock(g.Description)
	text, link, _ := strings.Cut(cut, "…\n\n")
	if !strings.HasPrefix(notes, text+"\n") || !strings.HasSuffix(link, "/events?id="+id) || !strings.Contains(g.Description, "No reply (") {
		t.Fatalf("cut to %q … %q", text[max(0, len(text)-60):], link)
	}
	// An answer changes the guest list, not where the text is cut.
	f.rsvp("events", gid, "priya@example.org", "accepted")
	e.syncOrg(6 * time.Minute)
	e.syncOrg(6 * time.Minute)
	if g, _ = f.event("events", gid); stripOrgBlock(g.Description) != cut || !strings.Contains(g.Description, "Going (1)") {
		t.Fatalf("after an answer: %q", g.Description[len(g.Description)-300:])
	}
	// Someone edits the entry in Google: it is put back, and the notes here stay whole.
	f.edit("events", gid, func(g *orgcal.Event) { g.Description = "Typed in Google" })
	e.syncOrg(6 * time.Minute)
	e.syncOrg(6 * time.Minute)
	if g, _ = f.event("events", gid); stripOrgBlock(g.Description) != cut {
		t.Fatalf("Google keeps %q", g.Description)
	}
	if got, _ := e.texts(id); got != notes {
		t.Fatal("the cut text came back")
	}
	if got := e.scalar(`SELECT description FROM org_cal_events WHERE id=?`, "event-"+id); got != notes {
		t.Fatal("the calendar row was cut")
	}
}

func TestCutTextEndsCleanly(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"short", 10, "short"},
		{"one two three four", 16, "one two three"},
		{"a whole first line\nsecond", 22, "a whole first line"},
		{"xxxxxxxxxx", 4, "xxxx"},
		{"ab🎉cd", 3, "ab"}, // never half a character
		{"ab🎉cd", 4, "ab🎉"},
	} {
		if got := cutText(c.in, c.n); got != c.want {
			t.Errorf("%q in %d: %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

// Service tokens read the calendar without the notes; officers and their agents read them.
func TestCalendarTokensDoNotGetTheNotes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.newEvent("Token view")
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"description": internalText}, e.officer()))
	meeting := e.meeting(map[string]any{"calendarKey": "internal", "title": "Board", "description": "Agenda", "startsAt": "2026-11-21T18:00:00Z", "endsAt": "2026-11-21T19:00:00Z"})
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "both", "scopes": []string{"calendar:read", "calendar:write"}}, e.director())).str("plaintext")
	list := "/api/orgcal/events?from=2026-11-01&to=2026-12-01"
	if r := e.mustOK(e.get(list, e.officer())); !strings.Contains(string(r.Raw), "INTERNAL-NOTES") {
		t.Fatal("an officer doesn't see the notes on the calendar")
	}
	r := e.mustOK(e.get(list, bearer(token)))
	if strings.Contains(string(r.Raw), "INTERNAL-NOTES") || !strings.Contains(string(r.Raw), "event-"+id) || !strings.Contains(string(r.Raw), "Agenda") || !strings.Contains(string(r.Raw), meeting) {
		t.Fatalf("token list %s", r.Raw)
	}
	w := e.mustOK(e.do("PATCH", "/api/orgcal/events/event-"+id, map[string]any{"sendInvites": false}, bearer(token)))
	if strings.Contains(string(w.Raw), "INTERNAL-NOTES") {
		t.Fatalf("token write %s", w.Raw)
	}
	if got := e.scalar(`SELECT description FROM org_cal_events WHERE id=?`, "event-"+id); got != internalText {
		t.Fatalf("the token's write changed the row: %v", got)
	}
}
