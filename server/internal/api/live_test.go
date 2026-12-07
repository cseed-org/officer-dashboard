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
		if got := e.srv.liveAllow(ctx, c.user, c.record); got != c.want {
			t.Errorf("%s reading %s: %v, want %v", c.user, c.record, got, c.want)
		}
	}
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
