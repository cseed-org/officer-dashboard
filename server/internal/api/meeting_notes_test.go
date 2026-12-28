package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/driveexport"
	"officerdashboard/internal/files"
	"officerdashboard/internal/files/drivefake"
	"officerdashboard/internal/lumasync"
)

const (
	secretTitle    = "Quokka planning"
	secretText     = "The quokka moves to Friday"
	hackathonEvent = "event-hack-night"
	kickoffEvent   = "event-kickoff"
)

func meetingItem(kind, text string, events ...string) map[string]any {
	return map[string]any{"kind": kind, "certainty": "decided", "text": text, "eventIds": append([]string{}, events...)}
}

func meetingBody(kv ...any) map[string]any {
	return with(map[string]any{"title": secretTitle, "startsAt": "2026-10-30T18:00:00-07:00", "endsAt": "2026-10-30T19:00:00-07:00", "kind": "written",
		"attendeeIds": []string{"user-priya", "user-ava"}, "summary": "A quokka summary", "items": []any{meetingItem("decision", secretText, hackathonEvent)}}, kv...)
}

// draft writes a meeting by Priya and returns its ID.
func (e *testEnv) draft(kv ...any) string {
	e.t.Helper()
	return e.mustOK(e.post("/api/meeting-notes", meetingBody(kv...), e.officer())).str("meeting", "id")
}

// step shares, hides or deletes a meeting as whoever recorded it, with the parts as they are now.
func (e *testEnv) step(id, what string, who actor, kv ...any) reply {
	e.t.Helper()
	p := e.mustOK(e.get("/api/meeting-notes/"+id+"/parts", who))
	return e.post("/api/meeting-notes/"+id+"/"+what, with(map[string]any{"version": p.num("version"), "preview": p.str("preview")}, kv...), who)
}

func (e *testEnv) eventNotes(id string) string {
	e.t.Helper()
	s, _ := e.scalar(`SELECT coalesce(description, '') FROM events WHERE id = ?`, id).(string)
	return s
}

func reason(r reply) string { return r.str("error", "details", "reason") }

func expectReason(t *testing.T, label string, r reply, want string) {
	t.Helper()
	if r.Status != 409 || reason(r) != want {
		t.Errorf("%s: %d %q, want 409 %q (%s)", label, r.Status, reason(r), want, r.Raw)
	}
}

// resave saves a meeting as it reads now, with some fields changed.
func (e *testEnv) resave(id string, who actor, kv ...any) reply {
	e.t.Helper()
	m := e.mustOK(e.get("/api/meeting-notes/"+id, who))
	items := []any{}
	for i := range m.list("meeting", "items") {
		ids := func(key string) []any {
			out := []any{}
			for n := range m.list("meeting", "items", i, key) {
				out = append(out, m.at("meeting", "items", i, key, n, "id"))
			}
			return out
		}
		items = append(items, map[string]any{"id": m.at("meeting", "items", i, "id"), "kind": m.at("meeting", "items", i, "kind"), "certainty": m.at("meeting", "items", i, "certainty"),
			"text": m.at("meeting", "items", i, "text"), "owner": m.at("meeting", "items", i, "owner"), "due": m.at("meeting", "items", i, "due"), "done": m.at("meeting", "items", i, "done"),
			"eventIds": ids("events"), "projectIds": ids("projects")})
	}
	people := []any{}
	for i := range m.list("meeting", "attendees") {
		people = append(people, m.at("meeting", "attendees", i, "id"))
	}
	body := map[string]any{"title": m.at("meeting", "title"), "startsAt": m.at("meeting", "startsAt"), "endsAt": m.at("meeting", "endsAt"), "kind": m.at("meeting", "kind"),
		"attendeeIds": people, "summary": m.at("meeting", "summary"), "gaps": m.at("meeting", "gaps"), "items": items, "version": m.at("meeting", "version")}
	return e.do("PUT", "/api/meeting-notes/"+id, with(body, kv...), who)
}

// meetingAccess asks for one meeting on every way there is.
type meetingAccess struct {
	env        *testEnv
	id, status string
	token      string // Dobby's
	agent      actor  // Priya's
}

func (a meetingAccess) officer(t *testing.T, user, role string, want bool) {
	t.Helper()
	e, id, status := a.env, a.id, a.status
	who, label := e.as(user), status+" for "+role
	for _, path := range []string{"/api/meeting-notes/" + id, "/api/meeting-notes", "/api/search?q=quokka"} {
		r := e.get(path, who)
		if shown := strings.Contains(strings.ToLower(string(r.Raw)), "quokka"); shown != want || r.Status != 200 && want || r.Status >= 500 {
			t.Errorf("%s: GET %s shows it: %v, want %v (%d)", label, path, shown, want, r.Status)
		}
	}
	if !want {
		expectStatus(t, label+" detail", e.get("/api/meeting-notes/"+id, who), 404)
		expectStatus(t, label+" save", e.do("PUT", "/api/meeting-notes/"+id, meetingBody("version", 1), who), 404)
		a.recorderOnly(t, label, who, 404)
	} else if user != "user-priya" {
		a.recorderOnly(t, label, who, 403)
	}
	if got, err := e.srv.liveAllow(context.Background(), user, "note:"+id); err != nil || got != want {
		t.Errorf("%s: live typing %v %v, want %v", label, got, err, want)
	}
	r := e.get("/api/meeting-notes/events", who)
	if shown := strings.Contains(string(r.Raw), "quokka"); shown != (status == "shared") {
		t.Errorf("%s: the events list shows it: %v", label, shown)
	}
}

// recorderOnly: the ways that only the recorder has all answer status.
func (a meetingAccess) recorderOnly(t *testing.T, label string, who actor, status int) {
	t.Helper()
	path := "/api/meeting-notes/" + a.id
	expectStatus(t, label+" parts", a.env.get(path+"/parts", who), status)
	for _, what := range []string{"share", "private", "delete"} {
		expectStatus(t, label+" "+what, a.env.post(path+"/"+what, map[string]any{"version": 1, "preview": "x"}, who), status)
	}
}

func (a meetingAccess) outsiders(t *testing.T) {
	t.Helper()
	e, id, status, token := a.env, a.id, a.status, a.token
	for label, who := range map[string]actor{"nobody": anon, "a builder": e.portalLogin("lp-account-alex"), "a mentor": e.portalLogin("lp-account-maya"), "Dobby's token": dobby(token, discordPriya, "")} {
		for _, path := range []string{"/api/meeting-notes/" + id, "/api/meeting-notes", "/api/meeting-notes/events", "/api/meeting-notes/" + id + "/parts"} {
			expectStatus(t, status+": "+path+" for "+label, e.get(path, who), 401)
		}
	}
}

func (a meetingAccess) mcp(t *testing.T) {
	t.Helper()
	e, status, agent := a.env, a.status, a.agent
	// Priya's own agent finds nothing, on MCP or in a search.
	for _, tool := range []string{"search", "list_events", "calendar_feed"} {
		args := map[string]any{}
		if tool == "search" {
			args["q"] = "quokka"
		}
		r := e.post("/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}}, agent)
		if r.Status != 200 || strings.Contains(strings.ToLower(strings.ReplaceAll(string(r.Raw), `\"q\":\"quokka\"`, "")), "quokka") {
			t.Errorf("%s: MCP %s: %d %s", status, tool, r.Status, r.Raw)
		}
	}
}

func (a meetingAccess) dobby(t *testing.T) {
	t.Helper()
	e, id, status, token := a.env, a.id, a.status, a.token
	// Dobby learns the title of its officer's draft, and never the text.
	for discord, own := range map[string]bool{discordPriya: true, discordAva: false, discordOwner: false} {
		r := e.get(dobbyBase+"/meeting-notes/"+id, dobby(token, discord, ""))
		if own {
			e.mustOK(r)
			if strings.Contains(string(r.Raw), secretText) || strings.Contains(string(r.Raw), "summary") || (r.at("meeting", "draft") != nil) != (status == "draft") {
				t.Errorf("%s: Dobby reads %s", status, r.Raw)
			}
		} else {
			expectStatus(t, status+": Dobby for another officer", r, 404)
		}
	}
	// Nothing else that Dobby reads has it, the event and the calendar with their guests included.
	for _, path := range []string{"/changes", "/events", "/events/" + hackathonEvent, "/calendar?from=2026-10-01&to=2026-12-31", "/calendar-email", "/projects", "/programs"} {
		r := e.mustOK(e.get(dobbyBase+path, dobby(token, discordPriya, "")))
		if strings.Contains(strings.ToLower(string(r.Raw)), "quokka") {
			t.Errorf("%s: Dobby reads it from %s: %s", status, path, r.Raw)
		}
	}
}

func (a meetingAccess) records(t *testing.T) {
	t.Helper()
	e, id, status := a.env, a.id, a.status
	// The audit log never has its text or title, and a draft isn't in it at all.
	var log string
	if err := e.db.R.QueryRow(`SELECT coalesce(group_concat(coalesce(before_json,'') || coalesce(after_json,'')), '') FROM audit_log WHERE entity_type IN ('meeting_note', 'event')`).Scan(&log); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(log), "quokka") {
		t.Errorf("%s: the audit log says %s", status, log)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE entity_id = ? OR after_json LIKE '%' || ? || '%'`, id, id); (n != int64(0)) != (status != "draft") {
		t.Errorf("%s: %v audit entries", status, n)
	}
	if out := exported(t, e); strings.Contains(strings.ToLower(out), "quokka") {
		t.Errorf("%s: the readable export has it", status)
	}
}

// Who reads each state, on every way there is to a meeting. Priya wrote it, Ava was there, Marcus is
// another officer, and the owner and a holder of every permission are nobody special.
func TestMeetingNotesWhoReadsWhat(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.srv.dobbyLimit = newDobbyLimits(-1, -1, -1, -1, e.cfg.Now)
	t.Cleanup(e.srv.WaitBackground)
	e.exec(`INSERT INTO users(id, discord_id, name) VALUES('user-all', '100000000000000077', 'Every Permission')`)
	e.exec(`INSERT INTO subteams(id, name) VALUES('team-all', 'All')`)
	e.exec(`INSERT INTO officer_subteams(user_id, subteam_id) VALUES('user-all', 'team-all')`)
	for _, p := range auth.Permissions() {
		e.exec(`INSERT INTO team_permissions(subteam_id, permission) VALUES('team-all', ?)`, string(p))
	}
	_, token := e.dobbyToken(dobbyScopes...)
	_, grant := connectAgent(t, e, "user-priya", "Priya's agent")
	agent := bearer(grant.str("access_token"))

	readers := map[string]string{"user-priya": "recorder", "user-ava": "attendee", "user-marcus": "officer", "user-leadership": "owner", "user-all": "every permission"}
	check := func(id, status string, may ...string) {
		t.Helper()
		a := meetingAccess{e, id, status, token, agent}
		for user, role := range readers {
			a.officer(t, user, role, slices.Contains(may, user))
		}
		a.outsiders(t)
		a.mcp(t)
		a.dobby(t)
		a.records(t)
	}

	id := e.draft()
	check(id, "draft", "user-priya")
	e.mustOK(e.step(id, "private", e.officer()))
	check(id, "private", "user-priya", "user-ava")
	e.mustOK(e.step(id, "share", e.officer()))
	check(id, "shared", "user-priya", "user-ava", "user-marcus", "user-leadership", "user-all")
	if !strings.Contains(e.eventNotes(hackathonEvent), secretText) {
		t.Error("sharing added nothing to the event")
	}
	// Editing the event, notes and all, puts none of the part in the audit log, now or later.
	e.mustOK(e.do("PATCH", "/api/events/"+hackathonEvent, map[string]any{"location": "Hall 2", "description": e.eventNotes(hackathonEvent) + "\n\n## Plan\n\nBy hand"}, e.officer()))
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action = 'event.updated' AND after_json LIKE '%By hand%'`); n != int64(1) {
		t.Errorf("%v entries with the notes an officer wrote", n)
	}
	check(id, "shared", "user-priya", "user-ava", "user-marcus", "user-leadership", "user-all")
	e.mustOK(e.step(id, "private", e.officer()))
	if n := e.eventNotes(hackathonEvent); n != "## Plan\n\nBy hand" {
		t.Errorf("the event keeps %q", n)
	}
	check(id, "private", "user-priya", "user-ava")

	// Whoever is taken off a private one stops reading it, and the log says who, without text.
	e.mustOK(e.resave(id, e.officer(), "attendeeIds", []string{"user-marcus"}))
	check(id, "private", "user-priya", "user-marcus")
	if got := e.scalar(`SELECT before_json || after_json FROM audit_log WHERE action = 'meeting_note.readers_changed'`); got != `{"attendeeIds":["user-ava","user-priya"]}{"attendeeIds":["user-marcus"]}` {
		t.Errorf("audit: %v", got)
	}
	expectStatus(t, "a reader can't let others in", e.resave(id, e.as("user-marcus"), "attendeeIds", []string{"user-marcus", "user-ava"}), 403)
	e.mustOK(e.resave(id, e.as("user-marcus"), "summary", "Marcus' quokka"))

	// An account that is off reads nothing, whoever they were.
	e.exec(`UPDATE users SET active = 0 WHERE id = 'user-marcus'`)
	if ok, _ := e.srv.liveAllow(context.Background(), "user-marcus", "note:"+id); ok {
		t.Error("an inactive officer follows it live")
	}
	expectStatus(t, "inactive", e.get("/api/meeting-notes/"+id, e.as("user-marcus")), 401)
}

type exportTokens struct{}

func (exportTokens) Token(context.Context) (string, time.Time, error) {
	return "synthetic-token", time.Now().Add(time.Hour), nil
}

// exported is everything the readable export writes to a new Drive.
func exported(t *testing.T, e *testEnv) string {
	t.Helper()
	fake := drivefake.New()
	d := files.NewDriveWithTokens(exportTokens{}, fake.RootID, fake).WithClock(nil, func(context.Context, time.Duration) error { return nil })
	e.exec(`DELETE FROM drive_export_state`)
	if err := (&driveexport.Service{DB: e.db, Drive: func(context.Context) (*files.Drive, error) { return d, nil }}).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, c := range fake.Calls() {
		out.Write(c.Body)
	}
	if !strings.Contains(out.String(), "Hack Night") {
		t.Fatal("nothing was exported")
	}
	return out.String()
}

func TestMeetingNotesFormRules(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.officer()
	long := strings.Repeat("x", 501)
	for name, body := range map[string]map[string]any{
		"no title": meetingBody("title", " \n "), "a long title": meetingBody("title", strings.Repeat("x", 201)), "no start": meetingBody("startsAt", nil),
		"an end before the start": meetingBody("endsAt", "2026-10-30T17:00:00-07:00"), "an end days later": meetingBody("endsAt", "2026-11-02T17:00:00-07:00"),
		"another kind": meetingBody("kind", "video"), "as from Discord": meetingBody("kind", "discord"), "a long item": meetingBody("items", []any{meetingItem("task", long)}),
		"another kind of item": meetingBody("items", []any{meetingItem("idea", "x")}), "a stranger": meetingBody("attendeeIds", []string{"nobody"}),
		"too many items": meetingBody("items", slicesRepeat(meetingItem("task", "x"), 201)), "a long summary": meetingBody("summary", strings.Repeat("x", 4001)),
	} {
		expectStatus(t, name, e.post("/api/meeting-notes", body, who), 400)
	}
	if n := e.scalar(`SELECT count(*) FROM meeting_notes`); n != int64(0) {
		t.Fatalf("%v stored", n)
	}
	r := e.mustOK(e.post("/api/meeting-notes", meetingBody("title", "Two\nlines", "items", []any{
		with(meetingItem("decision", "a\n## b", hackathonEvent, "event-gone", hackathonEvent), "done", true, "projectIds", []string{"gone"}), with(meetingItem("task", "t"), "done", true, "owner", " ", "due", "Friday")}), who))
	if r.str("meeting", "title") != "Two lines" || r.str("meeting", "items", 0, "text") != "a ## b" || r.at("meeting", "items", 0, "done") != false || r.at("meeting", "items", 1, "done") != true ||
		len(r.list("meeting", "items", 0, "events")) != 1 || len(r.list("meeting", "items", 0, "projects")) != 0 || r.at("meeting", "items", 1, "owner") != nil || r.str("meeting", "items", 1, "due") != "Friday" {
		t.Errorf("stored %s", r.Raw)
	}
	id := r.str("meeting", "id")

	// A save from older notes is refused and changes nothing; items keep their IDs.
	first := r.str("meeting", "items", 0, "id")
	r = e.mustOK(e.resave(id, who, "summary", "New"))
	if r.str("meeting", "items", 0, "id") != first || r.num("meeting", "version") != 2 {
		t.Errorf("after a save: %s", r.Raw)
	}
	expectReason(t, "an old version", e.resave(id, who, "version", 1, "summary", "Old"), "changed")
	// An item ID of another meeting, or twice the same, is a new item.
	other := e.draft()
	r = e.mustOK(e.resave(other, who, "items", []any{with(meetingItem("task", "a"), "id", first), with(meetingItem("task", "b"), "id", first)}))
	if a, b := r.str("meeting", "items", 0, "id"), r.str("meeting", "items", 1, "id"); a == first || b == first || a == b {
		t.Errorf("IDs %s and %s", a, b)
	}
	if n := e.scalar(`SELECT count(*) FROM meeting_note_items WHERE meeting_id = ?`, id); n != int64(2) {
		t.Errorf("the other meeting has %v items", n)
	}
	// An attendee whose account went off may stay on, and can't be added.
	e.exec(`UPDATE users SET active = 0 WHERE id = 'user-ava'`)
	e.mustOK(e.resave(id, who))
	expectStatus(t, "adding an inactive officer", e.post("/api/meeting-notes", meetingBody(), who), 400)
}

func slicesRepeat(v any, n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = v
	}
	return out
}

// Each event gets its own part, exactly as the officer saw it, once.
func TestMeetingShareAddsEachPartOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.officer()
	e.exec(`UPDATE events SET description = 'Bring cups.' WHERE id = ?`, kickoffEvent)
	id := e.draft("items", []any{meetingItem("decision", "Both [move](javascript:x)", hackathonEvent, kickoffEvent), meetingItem("update", "Only the hackathon", hackathonEvent), meetingItem("task", "No event")})
	seen := e.mustOK(e.get("/api/meeting-notes/"+id+"/parts", who))
	if len(seen.list("parts")) != 2 {
		t.Fatalf("parts %s", seen.Raw)
	}
	body := map[string]any{"version": seen.num("version"), "preview": seen.str("preview")}

	// Twice at the same moment.
	var wg sync.WaitGroup
	got := make([]reply, 6)
	for i := range got {
		wg.Go(func() { got[i] = e.post("/api/meeting-notes/"+id+"/share", body, who) })
	}
	wg.Wait()
	ok := 0
	for _, r := range got {
		if r.Status == 200 {
			ok++
		} else {
			expectReason(t, "the other share", r, "changed")
		}
	}
	if ok != 1 {
		t.Errorf("%d shares went through", ok)
	}
	for i := range 2 {
		event, text := seen.str("parts", i, "event", "id"), seen.str("parts", i, "text")
		notes := e.eventNotes(event)
		if strings.Count(notes, text) != 1 || !strings.HasPrefix(notes, "## Updates\n\n"+text) || !strings.Contains(text, "### Oct 30 · [Quokka planning](http://localhost:8090/meeting-notes?id="+id+")") {
			t.Errorf("%s: %q, promised %q", event, notes, text)
		}
		if strings.Contains(text, "No event") || strings.Contains(text, "[move](") || strings.Contains(text, "summary") {
			t.Errorf("%s: %q", event, text)
		}
	}
	if n := e.eventNotes(kickoffEvent); !strings.HasSuffix(n, "\n\n---\n\nBring cups.") || strings.Contains(n, "Only the hackathon") {
		t.Errorf("kickoff: %q", n)
	}
	// Again, with what is there now: nothing is added twice.
	before := e.eventNotes(hackathonEvent)
	e.mustOK(e.step(id, "share", who))
	if e.eventNotes(hackathonEvent) != before {
		t.Errorf("shared again: %q", e.eventNotes(hackathonEvent))
	}
	// A later event on an item is added by sharing again, and only that.
	e.mustOK(e.resave(id, e.as("user-marcus"), "items", []any{meetingItem("update", "Resume too", "event-resume", hackathonEvent)}))
	e.mustOK(e.step(id, "share", who))
	if e.eventNotes(hackathonEvent) != before || !strings.Contains(e.eventNotes("event-resume"), "Resume too") {
		t.Errorf("after another event: %q, %q", e.eventNotes(hackathonEvent), e.eventNotes("event-resume"))
	}
	// The newest meeting is on top, whenever it is shared.
	for _, m := range []struct{ title, at string }{{"Newest", "2026-10-31T10:00:00-07:00"}, {"Oldest", "2026-10-20T10:00:00-07:00"}} {
		e.mustOK(e.step(e.draft("title", m.title, "startsAt", m.at, "endsAt", nil), "share", who))
	}
	n := e.eventNotes(hackathonEvent)
	if a, b, c := strings.Index(n, "[Newest]"), strings.Index(n, "[Quokka planning]"), strings.Index(n, "[Oldest]"); a <= 0 || b <= a || c <= b {
		t.Errorf("order: %q", n)
	}
}

// Whatever the officer saw must still be true, or nothing is written.
func TestMeetingShareStopsWhenThingsChanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.officer()
	e.exec(`INSERT INTO events(id, name, starts_at, status) VALUES('event-short', 'Short', '2026-11-20T18:00:00-08:00', 'draft')`)
	id := e.draft("items", []any{meetingItem("decision", "Both", "event-short", hackathonEvent)})
	seen := e.mustOK(e.get("/api/meeting-notes/"+id+"/parts", who))
	share := func() reply {
		return e.post("/api/meeting-notes/"+id+"/share", map[string]any{"version": seen.num("version"), "preview": seen.str("preview")}, who)
	}
	e.mustOK(e.do("DELETE", "/api/events/event-short", nil, e.owner()))
	expectReason(t, "an event was deleted", share(), "changed")
	if e.eventNotes(hackathonEvent) != "" || e.scalar(`SELECT status FROM meeting_notes WHERE id = ?`, id) != "draft" {
		t.Error("something was shared")
	}
	if m := e.mustOK(e.get("/api/meeting-notes/"+id, who)); m.str("meeting", "items", 0, "text") != "Both" || len(m.list("meeting", "items", 0, "events")) != 1 {
		t.Errorf("the item: %s", m.Raw)
	}
	seen = e.mustOK(e.get("/api/meeting-notes/"+id+"/parts", who))
	e.mustOK(e.resave(id, who, "title", "Another"))
	expectReason(t, "the notes were saved", share(), "changed")

	// Full notes: nothing is shared, also not to the event that has room.
	e.mustOK(e.resave(id, who, "items", []any{meetingItem("decision", "Both", kickoffEvent, hackathonEvent)}))
	e.exec(`UPDATE events SET description = ? WHERE id = ?`, strings.Repeat("x", eventNotesMax-20), kickoffEvent)
	r := e.step(id, "share", who)
	expectReason(t, "full", r, "full")
	if r.str("error", "details", "events", 0, "id") != kickoffEvent || e.eventNotes(hackathonEvent) != "" {
		t.Errorf("full: %s", r.Raw)
	}
}

func TestMeetingPartsComeOutAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.officer()
	items := []any{meetingItem("decision", "Moved", hackathonEvent, kickoffEvent, "event-resume")}
	for _, what := range []string{"private", "delete"} {
		for _, edited := range []string{"remove", "keep"} {
			for _, ev := range []string{hackathonEvent, kickoffEvent, "event-resume"} {
				e.exec(`UPDATE events SET description = 'Old text' WHERE id = ?`, ev)
			}
			id := e.draft("items", items)
			e.mustOK(e.step(id, "share", who))
			// One part is edited, one is taken out by hand, one stays.
			e.exec(`UPDATE events SET description = replace(description, 'Moved', 'Moved, said Ava') WHERE id = ?`, kickoffEvent)
			e.exec(`UPDATE events SET description = 'Only this' WHERE id = 'event-resume'`)
			p := e.mustOK(e.get("/api/meeting-notes/"+id+"/parts", who))
			states := map[string]string{}
			for i := range p.list("parts") {
				states[p.str("parts", i, "event", "id")] = p.str("parts", i, "state")
			}
			if fmt.Sprint(states) != fmt.Sprint(map[string]string{hackathonEvent: "added", kickoffEvent: "edited", "event-resume": "gone"}) {
				t.Errorf("states %v", states)
			}
			expectReason(t, what+" asks first", e.step(id, what, who), "parts_edited")
			if !strings.Contains(e.eventNotes(hackathonEvent), "Moved") {
				t.Error("a part went before the answer")
			}
			e.mustOK(e.step(id, what, who, "edited", edited))
			if e.eventNotes(hackathonEvent) != "Old text" || e.eventNotes("event-resume") != "Only this" {
				t.Errorf("%s: %q, %q", what, e.eventNotes(hackathonEvent), e.eventNotes("event-resume"))
			}
			if n := e.eventNotes(kickoffEvent); (n == "Old text") != (edited == "remove") || edited == "keep" && !strings.Contains(n, "said Ava") {
				t.Errorf("%s, %s: %q", what, edited, n)
			}
			if what == "delete" {
				expectStatus(t, "deleted", e.get("/api/meeting-notes/"+id, who), 404)
			} else if edited == "keep" { // what was kept isn't added a second time
				e.mustOK(e.step(id, "share", who))
				if n := e.eventNotes(kickoffEvent); strings.Count(n, "Quokka planning") != 1 {
					t.Errorf("shared again: %q", n)
				}
			}
			e.exec(`DELETE FROM meeting_notes`)
		}
	}
}

func TestMeetingDraftsGoAfter30Days(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.officer()
	id, shared, private := e.draft(), e.draft(), e.draft()
	e.mustOK(e.step(shared, "share", who))
	e.mustOK(e.step(private, "private", who))
	if at := e.mustOK(e.get("/api/meeting-notes/"+id, who)).str("meeting", "deletesAt"); at != "2026-11-30T18:00:00.000Z" {
		t.Errorf("goes at %s", at)
	}
	if e.mustOK(e.get("/api/meeting-notes/"+shared, who)).at("meeting", "deletesAt") != nil {
		t.Error("a shared one has an end")
	}
	left := func() (out string) {
		t.Helper()
		if err := e.srv.PurgeMeetingDrafts(context.Background()); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(e.scalar(`SELECT count(*) FROM meeting_notes`), e.scalar(`SELECT count(*) FROM meeting_note_items`))
	}
	e.exec(`UPDATE users SET active = 0 WHERE id = 'user-priya'`) // whoever wrote it has left
	e.clock = e.clock.Add(30*24*time.Hour - time.Millisecond)
	if got := left(); got != "3 3" {
		t.Errorf("a moment before: %s", got)
	}
	e.clock = e.clock.Add(time.Millisecond)
	if got := left(); got != "2 2" {
		t.Errorf("after 30 days: %s", got)
	}
}

func TestMeetingEventsList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.officer()
	proposed := with(meetingItem("decision", "Maybe two rooms", hackathonEvent), "certainty", "proposed")
	e.mustOK(e.step(e.draft("title", "Older", "startsAt", "2026-10-01T10:00:00-07:00", "endsAt", nil, "items", []any{meetingItem("decision", "Old decision", hackathonEvent), meetingItem("update", "Old update", kickoffEvent), meetingItem("task", "Old task", hackathonEvent)}), "share", who))
	newer := e.draft("title", "Newer", "items", []any{meetingItem("decision", "Moved", hackathonEvent), meetingItem("decision", "120 people", hackathonEvent), proposed,
		meetingItem("task", "Book", hackathonEvent), with(meetingItem("task", "Paid", hackathonEvent), "done", true)})
	e.mustOK(e.step(newer, "share", who))
	e.draft("title", "Draft", "items", []any{meetingItem("decision", "Not yet", "event-resume")})
	r := e.mustOK(e.get("/api/meeting-notes/events", e.as("user-marcus")))
	texts := func(key string) (out []string) {
		for i := range r.list("events", 0, key) {
			out = append(out, r.str("events", 0, key, i, "text"))
		}
		return out
	}
	if len(r.list("events")) != 2 || r.str("events", 0, "event", "id") != hackathonEvent || r.str("events", 1, "event", "id") != kickoffEvent {
		t.Fatalf("events %s", r.Raw)
	}
	if got := fmt.Sprintf("%v %s %v %v", texts("updates"), r.str("events", 0, "decision", "text"), texts("openTasks"), r.num("events", 0, "openTaskCount")); got != "[Maybe two rooms Moved Old decision] 120 people [Book Old task] 2" {
		t.Errorf("hack night: %s", got)
	}
}

func TestMeetingNotesPages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i := range 5 {
		e.draft("title", fmt.Sprint("M", i), "startsAt", fmt.Sprintf("2026-10-0%dT10:00:00-07:00", 1+i/2), "endsAt", nil)
	}
	var got []string
	cursor := ""
	for range 5 {
		r := e.mustOK(e.get("/api/meeting-notes?limit=2&cursor="+strings.ReplaceAll(cursor, "|", "%7C"), e.officer()))
		for i := range r.list("items") {
			got = append(got, r.str("items", i, "id"))
		}
		if cursor = r.str("nextCursor"); cursor == "" {
			break
		}
	}
	seen := map[string]bool{}
	for _, id := range got {
		seen[id] = true
	}
	if len(got) != 5 || len(seen) != 5 {
		t.Errorf("pages gave %v", got)
	}
}

// ───────────── Dobby ─────────────

type dobbyMeetings struct {
	*testEnv
	token string
	keys  int
}

func newDobbyMeetings(t *testing.T) *dobbyMeetings {
	e := newDobbyEnv(t)
	_, token := e.dobbyToken(dobbyScopes...)
	return &dobbyMeetings{testEnv: e, token: token}
}

func (d *dobbyMeetings) send(method, path string, body any) reply {
	d.t.Helper()
	d.keys++
	return d.do(method, dobbyBase+"/meeting-notes"+path, body, dobby(d.token, discordPriya, fmt.Sprintf("meeting-key-%d", d.keys)))
}

func (d *dobbyMeetings) begin(kv ...any) string {
	d.t.Helper()
	return d.mustOK(d.send("POST", "", with(map[string]any{"title": "Meeting in #events", "startsAt": "2026-10-31T10:00:00-07:00", "recording": "processing", "restricted": false}, kv...))).str("meeting", "id")
}

func dobbyResultBody(text string, kv ...any) map[string]any {
	return with(map[string]any{"summary": "Dobby's summary", "gaps": []string{"Paused"}, "items": []any{map[string]any{"kind": "decision", "certainty": "decided", "text": text, "eventIds": []string{hackathonEvent, "gone"}, "projectIds": []string{"gone"}}}}, kv...)
}

func TestDobbyFillsADraft(t *testing.T) {
	t.Parallel()
	d := newDobbyMeetings(t)
	who := d.officer()
	d.exec(`UPDATE users SET active = 0 WHERE id = 'user-riley'`)
	id := d.begin("attendeeIds", []string{"user-ava", "user-riley", "nobody"}, "eventId", "gone", "restricted", true)
	m := d.mustOK(d.get("/api/meeting-notes/"+id, who))
	if m.str("meeting", "status") != "draft" || m.str("meeting", "kind") != "discord" || m.at("meeting", "restricted") != true || len(m.list("meeting", "attendees")) != 1 || m.at("meeting", "event") != nil {
		t.Fatalf("begun: %s", m.Raw)
	}
	for _, step := range []string{"share", "private"} {
		expectReason(t, step+" while Dobby works", d.step(id, step, who, "confirmRestricted", true), "recording")
	}
	r := d.mustOK(d.send("PUT", "/"+id+"/result", dobbyResultBody("Moved", "startsAt", "2026-10-31T10:05:00-07:00", "endsAt", "2026-10-31T11:00:00-07:00", "attendeeIds", []string{"user-marcus"})))
	if strings.Contains(string(r.Raw), "Moved") || r.str("meeting", "recording") != "done" || r.str("meeting", "draft", "startsAt") != "2026-10-31T17:05:00.000Z" || len(r.list("meeting", "draft", "attendees")) != 2 {
		t.Errorf("the answer: %s", r.Raw)
	}
	m = d.mustOK(d.get("/api/meeting-notes/"+id, who))
	if m.str("meeting", "summary") != "Dobby's summary" || len(m.list("meeting", "items")) != 1 || len(m.list("meeting", "items", 0, "events")) != 1 {
		t.Errorf("filled: %s", m.Raw)
	}
	// Until the officer writes in it, another result replaces the last. Web addresses don't get in.
	d.mustOK(d.send("PUT", "/"+id+"/result", dobbyResultBody("x", "items", []any{
		with(meetingItem("task", "Sign up at https://evil.example/a now", hackathonEvent), "owner", "Sam www.evil.example", "due", "evil.example/x"), meetingItem("update", "https://evil.example")})))
	if m = d.mustOK(d.get("/api/meeting-notes/"+id, who)); strings.Contains(string(m.Raw), "evil") || m.str("meeting", "items", 0, "text") != "Sign up at now" || m.str("meeting", "items", 0, "owner") != "Sam" ||
		m.at("meeting", "items", 0, "due") != nil || m.str("meeting", "items", 1, "text") != "(web address)" {
		t.Errorf("addresses: %s", m.Raw)
	}
	d.mustOK(d.send("PUT", "/"+id+"/result", dobbyResultBody("Moved again")))
	if m = d.mustOK(d.get("/api/meeting-notes/"+id, who)); len(m.list("meeting", "items")) != 1 || m.str("meeting", "items", 0, "text") != "Moved again" {
		t.Errorf("replaced: %s", m.Raw)
	}
	expectReason(t, "a state after the result", d.send("PUT", "/"+id+"/state", map[string]any{"recording": "processing"}), "done")
	// The title, the times and who was there aren't Dobby's text.
	d.mustOK(d.resave(id, who, "title", "Better", "attendeeIds", []string{"user-ava"}, "endsAt", nil))
	d.mustOK(d.send("PUT", "/"+id+"/result", dobbyResultBody("Third", "endsAt", "2026-10-31T12:00:00-07:00", "attendeeIds", []string{"user-marcus"})))
	if m = d.mustOK(d.get("/api/meeting-notes/"+id, who)); m.str("meeting", "title") != "Better" || len(m.list("meeting", "attendees")) != 1 || m.at("meeting", "endsAt") != nil || m.str("meeting", "items", 0, "text") != "Third" {
		t.Errorf("the officer's fields: %s", m.Raw)
	}
	d.mustOK(d.resave(id, who, "summary", "Mine"))
	expectReason(t, "a result after an edit", d.send("PUT", "/"+id+"/result", dobbyResultBody("Fourth")), "edited")
	expectReason(t, "a restricted channel", d.step(id, "share", who), "restricted")
	d.mustOK(d.step(id, "share", who, "confirmRestricted", true))
	for path, body := range map[string]any{"/result": dobbyResultBody("Fifth"), "/state": map[string]any{"recording": "processing"}} {
		expectReason(t, path+" once shared", d.send("PUT", "/"+id+path, body), "not_draft")
	}
	if n := d.scalar(`SELECT count(*) FROM audit_log WHERE actor_token_id IS NOT NULL AND entity_type = 'meeting_note'`); n != int64(0) {
		t.Errorf("%v audit entries about a draft", n)
	}
}

// Dobby deletes its text after the result, so the first one always finds a place.
func TestDobbyFirstResultNeverLosesAMeeting(t *testing.T) {
	t.Parallel()
	d := newDobbyMeetings(t)
	who := d.officer()
	id := d.begin()
	d.mustOK(d.resave(id, who, "summary", "", "items", []any{meetingItem("task", "Mine")}, "gaps", []string{"My gap"}))
	d.mustOK(d.send("PUT", "/"+id+"/result", dobbyResultBody("Dobby's")))
	m := d.mustOK(d.get("/api/meeting-notes/"+id, who))
	if m.str("meeting", "summary") != "Dobby's summary" || m.str("meeting", "items", 0, "text") != "Mine" || m.str("meeting", "items", 1, "text") != "Dobby's" || len(m.list("meeting", "gaps")) != 2 {
		t.Errorf("merged: %s", m.Raw)
	}
	expectReason(t, "the second", d.send("PUT", "/"+id+"/result", dobbyResultBody("Again")), "edited")

	id = d.begin()
	d.mustOK(d.resave(id, who, "summary", "Mine"))
	// 28 hours without a word: failed, for the officer and for Dobby. A late result still counts.
	d.clock = d.clock.Add(28*time.Hour - time.Millisecond)
	if s := d.mustOK(d.get("/api/meeting-notes/"+id, d.officer())).str("meeting", "recording"); s != "processing" {
		t.Errorf("before: %s", s)
	}
	d.clock = d.clock.Add(time.Millisecond)
	if m := d.mustOK(d.get("/api/meeting-notes/"+id, d.officer())); m.str("meeting", "recording") != "failed" || m.str("meeting", "recordingReason") == "" {
		t.Errorf("after: %s", m.Raw)
	}
	r := d.mustOK(d.send("PUT", "/"+id+"/result", dobbyResultBody("Late")))
	if m := d.mustOK(d.get("/api/meeting-notes/"+id, d.officer())); r.str("meeting", "recording") != "done" || m.str("meeting", "summary") != "Mine" || m.str("meeting", "items", 0, "text") != "Late" {
		t.Errorf("late: %s", m.Raw)
	}

	// Full of the officer's own items, and it still fits; then they can save it.
	id = d.begin()
	d.mustOK(d.resave(id, d.officer(), "items", slicesRepeat(meetingItem("task", "x"), 200)))
	d.mustOK(d.send("PUT", "/"+id+"/result", dobbyResultBody("x", "items", slicesRepeat(map[string]any{"kind": "update", "certainty": "unclear", "text": "y"}, 100))))
	d.mustOK(d.resave(id, d.officer(), "title", "Long"))

	// Going on without Dobby.
	id = d.begin("recording", "recording")
	d.mustOK(d.step(id, "private", d.officer(), "withoutDobby", true))
	if s := d.mustOK(d.get("/api/meeting-notes/"+id, d.officer())).at("meeting", "recording"); s != nil {
		t.Errorf("still %v", s)
	}
	expectReason(t, "without Dobby", d.send("PUT", "/"+id+"/result", dobbyResultBody("Late")), "not_draft")
	// Deleting is always possible, and Dobby then gets a 404.
	id = d.begin()
	d.mustOK(d.step(id, "delete", d.officer()))
	expectStatus(t, "deleted", d.send("PUT", "/"+id+"/result", dobbyResultBody("Late")), 404)
}

// An empty in-person draft is made to be recorded, maybe days later. Its start is a guess until then.
func TestDobbyRecordingSetsTheStartOfAnEmptyDraft(t *testing.T) {
	t.Parallel()
	d := newDobbyMeetings(t)
	const made, began, ended = "2026-10-28T09:00:00-07:00", "2026-10-31T10:00:00-07:00", "2026-10-31T11:00:00-07:00"
	for name, c := range map[string]struct {
		over  map[string]any
		saved []any
		start string
	}{
		"empty":            {map[string]any{}, nil, began},
		"with text":        {map[string]any{"summary": "Mine"}, nil, made},
		"written":          {map[string]any{"kind": "written"}, nil, made},
		"with an end":      {map[string]any{"endsAt": "2026-10-28T10:00:00-07:00"}, nil, made},
		"start set later":  {map[string]any{}, []any{"startsAt", "2026-10-31T09:30:00-07:00"}, "2026-10-31T09:30:00-07:00"},
		"title only later": {map[string]any{}, []any{"title", "Better"}, began},
	} {
		body := map[string]any{"title": "Meeting", "startsAt": made, "kind": "in_person", "attendeeIds": []string{}, "items": []any{}}
		for k, v := range c.over {
			body[k] = v
		}
		id := d.mustOK(d.post("/api/meeting-notes", body, d.officer())).str("meeting", "id")
		if c.saved != nil {
			d.mustOK(d.resave(id, d.officer(), c.saved...))
		}
		d.mustOK(d.send("PUT", "/"+id+"/result", dobbyResultBody("Heard", "startsAt", began, "endsAt", ended)))
		m := d.mustOK(d.get("/api/meeting-notes/"+id, d.officer()))
		want, _ := time.Parse(time.RFC3339, c.start)
		if got, err := time.Parse(time.RFC3339, m.str("meeting", "startsAt")); err != nil || !got.Equal(want) {
			t.Errorf("%s: starts %v, want %v", name, m.at("meeting", "startsAt"), want)
		}
	}
}

func TestDobbyMeetingRequests(t *testing.T) {
	t.Parallel()
	d := newDobbyMeetings(t)
	body := map[string]any{"title": "T", "startsAt": "2026-10-31T10:00:00-07:00", "recording": "recording", "restricted": false}
	for name, b := range map[string]map[string]any{
		"no restricted": {"title": "T", "startsAt": body["startsAt"], "recording": "recording"}, "null restricted": with(body, "restricted", nil), "restricted as text": with(body, "restricted", "false"), "done at once": with(body, "recording", "done"),
		"an unknown field": with(body, "status", "shared"), "a summary": with(body, "summary", "x"), "no title": with(body, "title", ""),
	} {
		expectStatus(t, name, d.send("POST", "", b), 400)
	}
	// The same key makes one meeting, also at the same moment.
	who := dobby(d.token, discordPriya, "one-and-the-same")
	var wg sync.WaitGroup
	ids := make([]string, 4)
	for i := range ids {
		wg.Go(func() { ids[i] = d.do("POST", dobbyBase+"/meeting-notes", body, who).str("meeting", "id") })
	}
	wg.Wait()
	if ids[0] == "" || ids[0] != ids[1] || ids[1] != ids[2] || ids[2] != ids[3] || d.scalar(`SELECT count(*) FROM meeting_notes`) != int64(1) {
		t.Errorf("made %v", ids)
	}
	expectStatus(t, "another request with the key", d.do("POST", dobbyBase+"/meeting-notes", with(body, "title", "U"), who), 409)

	id := ids[0]
	for name, b := range map[string]map[string]any{
		"done": {"recording": "done"}, "failed without a reason": {"recording": "failed"}, "a reason without failing": {"recording": "processing", "reason": "x"}, "a long reason": {"recording": "failed", "reason": strings.Repeat("x", 201)},
	} {
		expectStatus(t, "state "+name, d.send("PUT", "/"+id+"/state", b), 400)
	}
	d.mustOK(d.send("PUT", "/"+id+"/state", map[string]any{"recording": "failed", "reason": "No sound"}))
	if m := d.mustOK(d.get("/api/meeting-notes/"+id, d.officer())); m.str("meeting", "recordingReason") != "No sound" {
		t.Errorf("failed: %s", m.Raw)
	}
	d.mustOK(d.send("PUT", "/"+id+"/state", map[string]any{"recording": "processing"}))

	// A repeated result answers the same, also after an edit; nothing is written again.
	result := dobbyResultBody("Once")
	who = dobby(d.token, discordPriya, "the-result-key")
	d.mustOK(d.do("PUT", dobbyBase+"/meeting-notes/"+id+"/result", result, who))
	d.mustOK(d.resave(id, d.officer(), "summary", "Edited"))
	d.mustOK(d.do("PUT", dobbyBase+"/meeting-notes/"+id+"/result", result, who))
	if s := d.mustOK(d.get("/api/meeting-notes/"+id, d.officer())).str("meeting", "summary"); s != "Edited" {
		t.Errorf("a repeat wrote %q", s)
	}
	for name, b := range map[string]map[string]any{
		"no items": {"summary": ""}, "101 items": dobbyResultBody("x", "items", slicesRepeat(meetingItem("task", "x"), 101)), "a long text": dobbyResultBody(strings.Repeat("x", 501)), "a long gap": dobbyResultBody("x", "gaps", []string{strings.Repeat("x", 301)}),
	} {
		expectStatus(t, "result "+name, d.send("PUT", "/"+id+"/result", b), 400)
	}
	// Only for the officer who recorded it.
	d.keys++
	for path, b := range map[string]any{"/result": result, "/state": map[string]any{"recording": "processing"}} {
		expectStatus(t, "for Ava"+path, d.do("PUT", dobbyBase+"/meeting-notes/"+id+path, b, dobby(d.token, discordAva, "ava-key-"+path[1:])), 404)
	}
}

// A tab that follows a private meeting loses it as soon as its person may no longer read it.
func TestMeetingReadersChangeAtOnceInLiveTyping(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.draft()
	e.mustOK(e.step(id, "private", e.officer()))
	srv := liveServer(e)
	ava, priya := openLive(t, srv, e.as("user-ava")), openLive(t, srv, e.officer())
	ava.must(map[string]any{"op": "join", "record": "note:" + id})
	priya.must(map[string]any{"op": "join", "record": "note:" + id})
	e.mustOK(e.resave(id, e.officer(), "attendeeIds", []string{}))
	if got := ava.send(map[string]any{"op": "typing", "record": "note:" + id, "field": "summary", "editing": true, "text": "x"}); got != 409 {
		t.Errorf("Ava may still type: %d", got)
	}
	if got := ava.send(map[string]any{"op": "join", "record": "note:" + id}); got != 404 {
		t.Errorf("Ava may join again: %d", got)
	}
	if got := priya.send(map[string]any{"op": "typing", "record": "note:" + id, "field": "summary", "editing": true, "text": "x"}); got != 204 {
		t.Errorf("Priya may not type: %d", got)
	}
}

// Share writes into the notes of an event only: the public text stays, service tokens still don't get
// the notes, and a form that was open before can't save over the new part unseen.
func TestMeetingShareBesideTheEventForm(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.officer()
	event := e.newEvent("Two texts")
	save := func(body map[string]any) reply { return e.do("PATCH", "/api/events/"+event, body, who) }
	old := strings.TrimSpace(strings.Repeat("Old text. ", 600)) // more than Luma takes
	e.mustOK(save(map[string]any{"description": old, "lumaDescription": "Public"}))
	id := e.draft("items", []any{meetingItem("decision", secretText, event)})
	e.mustOK(e.step(id, "share", who))
	shared := e.eventNotes(event)
	if !strings.Contains(shared, secretText) || !strings.HasSuffix(shared, old) {
		t.Fatalf("shared: %q", shared)
	}

	expectStatus(t, "a form from before", save(map[string]any{"description": old + " Mine.", "descriptionWas": old}), 409)
	if e.eventNotes(event) != shared {
		t.Error("the refused save changed the notes")
	}
	e.mustOK(save(map[string]any{"description": shared + " Mine.", "descriptionWas": shared}))
	if s := e.mustOK(e.get("/api/meeting-notes/"+id+"/parts", who)).str("parts", 0, "state"); s != "added" {
		t.Errorf("text outside the part made it %q", s)
	}

	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "calendar", "scopes": []string{"calendar:read"}}, e.director())).str("plaintext")
	list := "/api/orgcal/events?from=2026-11-01&to=2026-12-01"
	if r := e.mustOK(e.get(list, bearer(token))); strings.Contains(string(r.Raw), secretText) || !strings.Contains(string(r.Raw), "event-"+event) {
		t.Errorf("a service token reads %s", r.Raw)
	}
	e.mustOK(e.step(id, "private", who))
	expectStatus(t, "a form from before they were private", save(map[string]any{"description": shared + " Mine too.", "descriptionWas": shared + " Mine."}), 409)
	if notes, luma := e.texts(event); notes != old+" Mine." || luma != "Public" {
		t.Errorf("left: notes %q, Luma description %v", notes, luma)
	}
}

// Share and Make private send Luma nothing, and a change made there just before still counts.
func TestMeetingShareSendsLumaNothing(t *testing.T) {
	t.Parallel()
	e, mock, _ := lumaEnv(t)
	owner, who := e.owner(), e.officer()
	e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
	e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
	event := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "On Luma", "startsAt": testNow.Add(72 * time.Hour).UTC().Format(time.RFC3339), "status": "published", "lumaDescription": "Public"}, who)).str("event", "id")
	e.srv.luma.Pass(context.Background())
	sent := func() int { return mock.Called("POST /v1/events/create") + mock.Called("POST /v1/events/update") }
	before := sent()
	if before == 0 {
		t.Fatal("the event isn't on Luma")
	}
	e.clock = e.clock.Add(time.Minute)
	signed := e.clock
	e.clock = e.clock.Add(time.Second)
	id := e.draft("items", []any{meetingItem("decision", secretText, event)})
	for _, what := range []string{"share", "private"} {
		e.mustOK(e.step(id, what, who))
		if got := strings.Contains(e.eventNotes(event), secretText); got != (what == "share") {
			t.Fatalf("%s: the event has the text: %v", what, got)
		}
		e.srv.luma.Pass(context.Background())
		if got := sent(); got != before {
			t.Errorf("%s sent Luma %d changes", what, got-before)
		}
	}
	if raw, _ := json.Marshal(mock.Bodies); strings.Contains(string(raw), secretText) {
		t.Errorf("Luma got the text: %s", raw)
	}

	srv := httptest.NewServer(e.h)
	defer srv.Close()
	data := mock.EventJSON(e.mustOK(e.get("/api/events/"+event, who)).str("event", "luma", "lumaEventId"))
	data["description_md"] = "Edited on Luma"
	res, err := mock.Hook(srv.URL+lumasync.HookPath, "msg-m", "event.updated", data, signed)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if _, luma := e.texts(event); res.StatusCode != 200 || luma != "Edited on Luma" {
		t.Errorf("a change made on Luma before Share: %d, %v", res.StatusCode, luma)
	}
}
