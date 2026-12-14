package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/live"
	"officerdashboard/internal/store"
)

func TestLiveTypingOffAnswers404(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.LiveTypingOff = true })
	expectStatus(t, "stream", e.get("/api/live", e.officer()), 404)
	expectStatus(t, "post", e.post("/api/live", map[string]any{"op": "join", "record": "event:event-hack-night"}, e.officer()), 404)
}

// Each record kind follows the read rule of its own endpoint.
func TestLiveJoinUsesEachRecordsReadRule(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.db.Write(ctx, func(q *store.Queries) error {
		return q.SaveBuildspaceProject(ctx, store.BuildspaceProject{ID: "live-project", Name: "Live project", Track: "Software", Stage: "Building", Links: []string{}, MentorIDs: []string{}, CohortID: "cohort-fall-2026"})
	}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		user, record string
		want         bool
	}{
		{"user-priya", "event:event-hack-night", true},
		{"user-priya", "event:missing", false},
		{"user-priya", "design:design-hack-poster", true},
		{"user-priya", "request:req-0004", true},
		// A draft request: its requester and approvers only, as GET /api/requests/{id}.
		{"user-priya", "request:req-0006", false},
		{"user-marcus", "request:req-0006", true},
		{"user-director", "request:req-0006", true},
		{"user-priya", "project:live-project", true},
		{"user-priya", "project:missing", false},
		{"user-priya", "person:any", false},
		{"user-priya", "secret:x", false},
		{"user-nobody", "event:event-hack-night", false},
	}
	for _, c := range cases {
		if got, err := e.srv.liveAllow(ctx, c.user, c.record); err != nil || got != c.want {
			t.Errorf("%s reading %s: %v %v, want %v", c.user, c.record, got, err, c.want)
		}
	}
}

// A meeting follows the calendar page, which lists only meetings that still stand.
func TestLiveMeetingsAreTheOnesTheCalendarLists(t *testing.T) {
	e := newEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "allDay": true, "startsAt": "2026-11-24", "endsAt": "2026-11-25"})
	readable := func(want bool) {
		t.Helper()
		if got, err := e.srv.liveAllow(context.Background(), "user-priya", "meeting:"+id); err != nil || got != want {
			t.Fatalf("meeting: %v %v, want %v", got, err, want)
		}
	}
	readable(true)
	e.mustOK(e.do("DELETE", "/api/orgcal/events/"+id, nil, e.officer()))
	readable(false)
}

// Two officers on a real HTTP server: one types, the other sees it, through the full
// middleware stack (session cookie, Origin check, route).
func TestLiveTypingEndToEnd(t *testing.T) {
	e := newEnv(t)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	t.Cleanup(e.srv.CloseLive)
	priya, director := e.officer(), e.director()

	open := func(who actor) (string, <-chan string) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/live", nil)
		req.AddCookie(who.cookie)
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" || res.Header.Get("Cache-Control") != "no-cache, no-transform" {
			t.Fatalf("stream: %d %v", res.StatusCode, res.Header)
		}
		lines := make(chan string, 32)
		go func() {
			defer res.Body.Close()
			sc := bufio.NewScanner(res.Body)
			for sc.Scan() {
				if l := sc.Text(); strings.HasPrefix(l, "data: ") {
					lines <- l[6:]
				}
			}
		}()
		var hello struct{ Conn string }
		select {
		case l := <-lines:
			_ = json.Unmarshal([]byte(l), &hello)
		case <-time.After(3 * time.Second):
			t.Fatal("no hello")
		}
		return hello.Conn, lines
	}
	send := func(who actor, body map[string]any) int {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", srv.URL+"/api/live", strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://localhost:8090")
		req.AddCookie(who.cookie)
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}

	pc, plines := open(priya)
	dc, _ := open(director)
	if code := send(priya, map[string]any{"conn": pc, "op": "join", "record": "event:event-hack-night"}); code != 204 {
		t.Fatalf("priya join: %d", code)
	}
	if code := send(director, map[string]any{"conn": dc, "op": "join", "record": "event:event-hack-night"}); code != 204 {
		t.Fatalf("director join: %d", code)
	}
	if code := send(priya, map[string]any{"conn": pc, "op": "join", "record": "request:req-0006"}); code != 404 {
		t.Fatalf("priya joined someone else's draft request: %d", code)
	}
	if code := send(director, map[string]any{"conn": pc, "op": "join", "record": "event:event-hack-night"}); code != 404 {
		t.Fatalf("director used priya's connection: %d", code)
	}
	if code := send(director, map[string]any{"conn": dc, "op": "typing", "record": "event:event-hack-night", "field": "description", "editing": true, "text": "## Agenda"}); code != 204 {
		t.Fatalf("typing: %d", code)
	}
	select {
	case l := <-plines:
		var ev struct {
			User  struct{ ID, Name string }
			Field string
			Text  string
		}
		_ = json.Unmarshal([]byte(l), &ev)
		if ev.User.ID != "user-director" || ev.Field != "description" || ev.Text != "## Agenda" {
			t.Fatalf("priya saw %s", l)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("priya never saw the draft")
	}
	// A cross-site post riding the cookie is refused like any other API write.
	raw := `{"conn":"` + dc + `","op":"leave","record":"event:event-hack-night"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/live", strings.NewReader(raw))
	req.Header.Set("Origin", "https://evil.example")
	req.AddCookie(director.cookie)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("cross-origin post: %d", res.StatusCode)
	}
}

// liveTab is one browser tab on a real HTTP server: its event stream, and posts with its
// session cookie.
type liveTab struct {
	t      *testing.T
	srv    *httptest.Server
	who    actor
	conn   string
	events chan liveEvent // closed when the stream ends
}

type liveEvent struct {
	Type, Record, Conn, Field string
	User                      struct{ ID string }
	Editing, Saved            bool
	Text                      *string
}

func liveServer(e *testEnv) *httptest.Server {
	srv := httptest.NewServer(e.h)
	e.t.Cleanup(srv.Close)
	e.t.Cleanup(e.srv.CloseLive)
	return srv
}

func openLive(t *testing.T, srv *httptest.Server, who actor) *liveTab {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/live", nil)
	req.AddCookie(who.cookie)
	res, err := srv.Client().Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("stream: %v %v", res, err)
	}
	l := &liveTab{t: t, srv: srv, who: who, events: make(chan liveEvent, 256)}
	go func() {
		defer close(l.events)
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(nil, 1<<20)
		typ := ""
		for sc.Scan() {
			if v, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				typ = v
			} else if v, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				ev := liveEvent{Type: typ}
				_ = json.Unmarshal([]byte(v), &ev)
				ev.Type = typ
				l.events <- ev
			}
		}
	}()
	l.conn = l.next("hello").Conn
	return l
}

func (l *liveTab) send(body map[string]any) int {
	l.t.Helper()
	body["conn"] = l.conn
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", l.srv.URL+"/api/live", strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:8090")
	req.AddCookie(l.who.cookie)
	res, err := l.srv.Client().Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func (l *liveTab) must(body map[string]any) {
	l.t.Helper()
	if code := l.send(body); code != 204 {
		l.t.Fatalf("%v: %d", body, code)
	}
}

func (l *liveTab) next(want string) liveEvent {
	l.t.Helper()
	select {
	case ev, ok := <-l.events:
		if !ok {
			l.t.Fatalf("stream ended waiting for %s", want)
		}
		if ev.Type != want {
			l.t.Fatalf("got %+v, want %s", ev, want)
		}
		return ev
	case <-time.After(3 * time.Second):
		l.t.Fatalf("timed out waiting for %s", want)
	}
	return liveEvent{}
}

// A peer adopts saved text into its form, so "saved" must be what the record holds.
func TestLiveSavedNoticeReflectsTheRecord(t *testing.T) {
	e := newEnv(t)
	srv := liveServer(e)
	priya, director := openLive(t, srv, e.officer()), openLive(t, srv, e.director())
	const rec = "contact:live-contact"
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		return q.SaveContact(context.Background(), store.Contact{ID: "live-contact", Name: "Live", Type: "speaker", Topics: []string{}, Notes: "Stored"})
	}); err != nil {
		t.Fatal(err)
	}
	save := func(l *liveTab, notes string) {
		t.Helper()
		e.mustOK(e.do("PATCH", "/api/contacts/live-contact", map[string]any{"notes": notes}, l.who))
	}
	// notice says text was saved; the tab then hears holds, what the record has ("": no such text).
	notice := func(l *liveTab, field, text, holds string) {
		t.Helper()
		l.must(map[string]any{"op": "typing", "record": rec, "field": field, "editing": false, "saved": true, "text": text})
		if ev := l.next("saved"); ev.Field != field || (ev.Text == nil) != (holds == "") || (ev.Text != nil && *ev.Text != holds) {
			t.Fatalf("the saver of %q heard %+v, want %q", text, ev, holds)
		}
	}
	for _, l := range []*liveTab{priya, director} {
		l.must(map[string]any{"op": "join", "record": rec})
	}

	notice(priya, "notes", "Never saved", "Stored")
	if ev := director.next("state"); ev.Saved || ev.Text != nil {
		t.Fatalf("peer was told %q is saved: %+v", "Never saved", ev)
	}
	// A create-only field has no stored text to replace.
	notice(priya, "outreach", "Stored", "")
	if ev := director.next("state"); ev.Saved {
		t.Fatalf("create-only field: %+v", ev)
	}
	save(priya, "Prefers mornings")
	notice(priya, "notes", "Prefers mornings", "Prefers mornings")
	if ev := director.next("state"); !ev.Saved || ev.Text == nil || *ev.Text != "Prefers mornings" {
		t.Fatalf("real save: %+v", ev)
	}
	// Replaced before its notice: peers hear only of the newer save.
	save(priya, "Older")
	save(director, "Newer")
	notice(priya, "notes", "Older", "Newer")
	if ev := director.next("state"); ev.Saved {
		t.Fatalf("a replaced save was announced: %+v", ev)
	}
	notice(director, "notes", "Newer", "Newer")
	if ev := priya.next("state"); !ev.Saved || *ev.Text != "Newer" {
		t.Fatalf("newer save: %+v", ev)
	}
}

// The fields of the usePresence calls in web/src; anything else is refused.
func TestLiveAcceptsOnlyTheFieldsOfTheRecord(t *testing.T) {
	e := newEnv(t)
	srv := liveServer(e)
	tab := openLive(t, srv, e.officer())
	for rec, fields := range map[string][]string{
		"event:event-hack-night":    {"description"},
		"design:design-hack-poster": {"brief", "references", "comment"},
		"request:req-0004":          {"justification", "comment"},
	} {
		tab.must(map[string]any{"op": "join", "record": rec})
		for _, f := range fields {
			tab.must(map[string]any{"op": "typing", "record": rec, "field": f, "editing": true, "text": "x"})
		}
		if code := tab.send(map[string]any{"op": "typing", "record": rec, "field": "title", "editing": true, "text": "x"}); code != 400 {
			t.Errorf("%s title: %d, want 400", rec, code)
		}
	}
}

func TestLiveDraftsOfOneTabAreBounded(t *testing.T) {
	e := newEnv(t)
	srv := liveServer(e)
	tab := openLive(t, srv, e.officer())
	draft := strings.Repeat("😀", 20000) // the longest draft: 80 KB
	held := 0
	for i := range 16 {
		id := "live-" + string(rune('a'+i))
		if err := e.db.Write(context.Background(), func(q *store.Queries) error {
			return q.SaveContact(context.Background(), store.Contact{ID: id, Name: id, Type: "speaker", Topics: []string{}})
		}); err != nil {
			t.Fatal(err)
		}
		tab.must(map[string]any{"op": "join", "record": "contact:" + id})
		if tab.send(map[string]any{"op": "typing", "record": "contact:" + id, "field": "notes", "editing": true, "text": draft}) == 204 {
			held += len(draft)
		}
	}
	if held > 1<<20 {
		t.Fatalf("one tab holds %d bytes of drafts, want at most 1 MB", held)
	}
	if held < 900<<10 {
		t.Fatalf("drafts refused at %d bytes, well under the cap", held)
	}
}

// Access is checked again on the heartbeat: the stream of a person who may no longer sign in
// ends, and their draft leaves the record.
func TestLiveStreamEndsWithTheSession(t *testing.T) {
	old := live.Heartbeat
	live.Heartbeat = 50 * time.Millisecond
	t.Cleanup(func() { live.Heartbeat = old })
	const rec = "event:event-hack-night"
	for name, revoke := range map[string]func(e *testEnv, who actor){
		"deactivated": func(e *testEnv, _ actor) {
			e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": false}, e.director()))
		},
		"signed out": func(e *testEnv, who actor) { e.do("POST", "/auth/logout", nil, who) },
		"session expired": func(e *testEnv, _ actor) {
			e.exec(`UPDATE sessions SET expires_at = ? WHERE user_id = 'user-priya'`, testNow.UnixMilli())
		},
		"past the longest session": func(e *testEnv, _ actor) {
			e.exec(`UPDATE sessions SET created_at = ? WHERE user_id = 'user-priya'`, testNow.Add(-sessionMaxAge).UnixMilli())
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			srv := liveServer(e)
			priya, marcus := openLive(t, srv, e.officer()), openLive(t, srv, e.as("user-marcus"))
			for _, l := range []*liveTab{priya, marcus} {
				l.must(map[string]any{"op": "join", "record": rec})
			}
			priya.must(map[string]any{"op": "typing", "record": rec, "field": "description", "editing": true, "text": "Held draft"})
			marcus.next("state")
			time.Sleep(4 * live.Heartbeat) // checks that find nothing wrong
			marcus.must(map[string]any{"op": "typing", "record": rec, "field": "description", "editing": true, "text": "Still here"})
			priya.next("state")

			revoke(e, priya.who)
			if ev := marcus.next("gone"); ev.Conn != priya.conn {
				t.Fatalf("gone: %+v", ev)
			}
			select {
			case ev, ok := <-priya.events:
				if ok {
					t.Fatalf("still delivered %+v", ev)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("stream still open")
			}
			marcus.must(map[string]any{"op": "leave", "record": rec}) // everyone else stays connected
		})
	}
}

func TestLiveRecordDropsWithItsPermission(t *testing.T) {
	old := live.Heartbeat
	live.Heartbeat = 50 * time.Millisecond
	t.Cleanup(func() { live.Heartbeat = old })
	e := newEnv(t)
	srv := liveServer(e)
	director, marcus := openLive(t, srv, e.director()), openLive(t, srv, e.as("user-marcus"))
	const draft, open = "request:req-0006", "event:event-hack-night" // a draft: its requester (Marcus) and approvers
	for _, rec := range []string{draft, open} {
		for _, l := range []*liveTab{director, marcus} {
			l.must(map[string]any{"op": "join", "record": rec})
		}
	}
	marcus.must(map[string]any{"op": "typing", "record": draft, "field": "justification", "editing": true, "text": "Why"})
	director.next("state")

	e.exec(`DELETE FROM team_permissions WHERE permission = 'approve_purchases'`)
	if ev := marcus.next("gone"); ev.Conn != director.conn || ev.Record != draft {
		t.Fatalf("marcus: %+v", ev)
	}
	// The tab that lost access forgets the draft it was showing.
	if ev := director.next("gone"); ev.Conn != marcus.conn || ev.Record != draft {
		t.Fatalf("director: %+v", ev)
	}
	marcus.must(map[string]any{"op": "typing", "record": draft, "field": "justification", "editing": true, "text": "Why not"})
	marcus.must(map[string]any{"op": "typing", "record": open, "field": "description", "editing": true, "text": "Agenda"})
	if ev := director.next("state"); ev.Record != open {
		t.Fatalf("after losing access the director got %+v", ev)
	}
}
