package live

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A test server: the X-User header names the signed-in user; only "ada" and "bo" may read
// "event:open", and nobody may read "event:secret".
func testHub(t *testing.T) (*Hub, *httptest.Server) {
	t.Helper()
	return hubWith(t, func(_ context.Context, userID, record string) (bool, error) {
		return record == "event:open" && (userID == "ada" || userID == "bo"), nil
	}, func(context.Context) (bool, error) { return true, nil })
}

func hubWith(t *testing.T, allow Allow, signedIn func(context.Context) (bool, error)) (*Hub, *httptest.Server) {
	t.Helper()
	h := New(allow, map[string][]string{"event": {"description", "notes"}})
	mux := http.NewServeMux()
	user := func(r *http.Request) User {
		id := r.Header.Get("X-User")
		return User{ID: id, Name: strings.ToUpper(id)}
	}
	mux.HandleFunc("GET /live", func(w http.ResponseWriter, r *http.Request) { h.ServeStream(w, r, user(r), signedIn) })
	mux.HandleFunc("POST /live", func(w http.ResponseWriter, r *http.Request) { h.ServePost(w, r, user(r)) })
	srv := httptest.NewServer(mux)
	t.Cleanup(func() { h.Close(); srv.Close() })
	return h, srv
}

type stream struct {
	t      *testing.T
	conn   string
	events chan [2]string // event type, data
	cancel context.CancelFunc
}

func open(t *testing.T, srv *httptest.Server, user string) *stream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/live", nil)
	req.Header.Set("X-User", user)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := res.Header.Get("Content-Type"); res.StatusCode != 200 || ct != "text/event-stream" {
		t.Fatalf("stream: %d %s", res.StatusCode, ct)
	}
	s := &stream{t: t, events: make(chan [2]string, 64), cancel: cancel}
	go func() {
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		var typ, data string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				typ = line[7:]
			case strings.HasPrefix(line, "data: "):
				data = line[6:]
			case strings.HasPrefix(line, ":"):
				s.events <- [2]string{"comment", line}
			case line == "" && typ != "":
				s.events <- [2]string{typ, data}
				typ, data = "", ""
			}
		}
		close(s.events)
	}()
	t.Cleanup(cancel)
	hello := s.next("hello")
	s.conn = hello.Conn
	return s
}

func (s *stream) next(want string) Event {
	s.t.Helper()
	for {
		select {
		case e, ok := <-s.events:
			if !ok {
				s.t.Fatalf("stream closed waiting for %s", want)
			}
			if e[0] == "comment" && want != "comment" {
				continue
			}
			if e[0] != want {
				s.t.Fatalf("got %s %s, want %s", e[0], e[1], want)
			}
			var ev Event
			_ = json.Unmarshal([]byte(e[1]), &ev)
			return ev
		case <-time.After(3 * time.Second):
			s.t.Fatalf("timed out waiting for %s", want)
		}
	}
}

func (s *stream) quiet() {
	s.t.Helper()
	select {
	case e := <-s.events:
		if e[0] != "comment" {
			s.t.Fatalf("unexpected event %s %s", e[0], e[1])
		}
	case <-time.After(150 * time.Millisecond):
	}
}

func post(t *testing.T, srv *httptest.Server, user string, op Op) int {
	t.Helper()
	b, _ := json.Marshal(op)
	req, _ := http.NewRequest("POST", srv.URL+"/live", strings.NewReader(string(b)))
	req.Header.Set("X-User", user)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func ptr(s string) *string { return &s }

func TestDraftsReachOnlyPeersOnTheSameRecord(t *testing.T) {
	_, srv := testHub(t)
	ada, bo := open(t, srv, "ada"), open(t, srv, "bo")
	for _, s := range []*stream{ada, bo} {
		user := map[*stream]string{ada: "ada", bo: "bo"}[s]
		if code := post(t, srv, user, Op{Conn: s.conn, Op: "join", Record: "event:open"}); code != 204 {
			t.Fatalf("join: %d", code)
		}
	}
	if code := post(t, srv, "ada", Op{Conn: ada.conn, Op: "typing", Record: "event:open", Field: "description", Editing: true, Text: ptr("## Plan")}); code != 204 {
		t.Fatalf("typing: %d", code)
	}
	got := bo.next("state")
	if got.User == nil || got.User.ID != "ada" || got.Field != "description" || !got.Editing || got.Text == nil || *got.Text != "## Plan" {
		t.Fatalf("peer saw %+v", got)
	}
	ada.quiet() // the sender does not hear its own draft

	// Saving is announced, so the other editor can ask before overwriting. It brings no text.
	post(t, srv, "ada", Op{Conn: ada.conn, Op: "typing", Record: "event:open", Field: "description", Editing: true, Saved: true})
	if got := bo.next("state"); !got.Saved || got.Text != nil {
		t.Fatalf("save: %+v", got)
	}
	// Leaving the field without saving clears the draft for everyone.
	post(t, srv, "ada", Op{Conn: ada.conn, Op: "typing", Record: "event:open", Field: "description"})
	if got := bo.next("state"); got.Editing || got.Text != nil {
		t.Fatalf("blur: %+v", got)
	}
	post(t, srv, "ada", Op{Conn: ada.conn, Op: "leave", Record: "event:open"})
	if got := bo.next("gone"); got.Conn != ada.conn {
		t.Fatalf("leave: %+v", got)
	}
}

func TestTypingAfterLeaveRequiresRejoin(t *testing.T) {
	_, srv := testHub(t)
	ada, bo := open(t, srv, "ada"), open(t, srv, "bo")
	for _, op := range []string{"join", "leave"} {
		if code := post(t, srv, "ada", Op{Conn: ada.conn, Record: "event:open", Op: op}); code != 204 {
			t.Fatalf("%s: %d", op, code)
		}
	}
	post(t, srv, "bo", Op{Conn: bo.conn, Record: "event:open", Op: "join"})
	cleanup := Op{Conn: ada.conn, Record: "event:open", Op: "typing", Field: "description"}
	if code := post(t, srv, "ada", cleanup); code != 409 {
		t.Fatalf("field cleanup after leave: %d", code)
	}
	bo.quiet()
}

func TestJoinAsksThePermissionCheck(t *testing.T) {
	_, srv := testHub(t)
	ada, cy := open(t, srv, "ada"), open(t, srv, "cy")
	if code := post(t, srv, "ada", Op{Conn: ada.conn, Op: "join", Record: "event:secret"}); code != 404 {
		t.Fatalf("join a record ada cannot read: %d", code)
	}
	if code := post(t, srv, "cy", Op{Conn: cy.conn, Op: "join", Record: "event:open"}); code != 404 {
		t.Fatalf("join by a user who cannot read it: %d", code)
	}
	// Without a join, typing is refused and nothing is broadcast.
	if code := post(t, srv, "cy", Op{Conn: cy.conn, Op: "typing", Record: "event:open", Field: "description", Editing: true, Text: ptr("x")}); code != 409 {
		t.Fatalf("typing without join: %d", code)
	}
	// A connection id is useless to anyone but its owner.
	if code := post(t, srv, "bo", Op{Conn: ada.conn, Op: "join", Record: "event:open"}); code != 404 {
		t.Fatalf("someone else's connection: %d", code)
	}
	for _, bad := range []Op{
		{Conn: ada.conn, Op: "join", Record: "event"},
		{Conn: ada.conn, Op: "join", Record: "Event:1"},
		{Conn: ada.conn, Op: "typing", Record: "event:open", Field: "a b"},
		{Conn: ada.conn, Op: "shout", Record: "event:open"},
	} {
		if code := post(t, srv, "ada", bad); code != 400 {
			t.Fatalf("%+v: %d", bad, code)
		}
	}
	ada.quiet()
}

func TestReconnectDropsTheOldTabAndCatchesUpTheNewOne(t *testing.T) {
	h, srv := testHub(t)
	ada, bo := open(t, srv, "ada"), open(t, srv, "bo")
	post(t, srv, "ada", Op{Conn: ada.conn, Op: "join", Record: "event:open"})
	post(t, srv, "bo", Op{Conn: bo.conn, Op: "join", Record: "event:open"})
	post(t, srv, "bo", Op{Conn: bo.conn, Op: "typing", Record: "event:open", Field: "notes", Editing: true, Text: ptr("draft")})
	ada.next("state")

	// Bo's network drops: Ada sees Bo leave.
	bo.cancel()
	if got := ada.next("gone"); got.Conn != bo.conn {
		t.Fatalf("gone: %+v", got)
	}
	// The old connection id is dead; the client reconnects, joins again and resends its draft.
	if code := post(t, srv, "bo", Op{Conn: bo.conn, Op: "typing", Record: "event:open", Field: "notes", Editing: true}); code != 404 {
		t.Fatalf("stale connection: %d", code)
	}
	bo2 := open(t, srv, "bo")
	post(t, srv, "bo", Op{Conn: bo2.conn, Op: "join", Record: "event:open"})
	post(t, srv, "bo", Op{Conn: bo2.conn, Op: "typing", Record: "event:open", Field: "notes", Editing: true, Text: ptr("draft 2")})
	if got := ada.next("state"); got.Conn != bo2.conn || *got.Text != "draft 2" {
		t.Fatalf("after reconnect: %+v", got)
	}
	// Ada reconnects too and is caught up on Bo's open draft.
	ada.cancel()
	ada2 := open(t, srv, "ada")
	post(t, srv, "ada", Op{Conn: ada2.conn, Op: "join", Record: "event:open"})
	if got := ada2.next("state"); got.User.ID != "bo" || *got.Text != "draft 2" {
		t.Fatalf("catch-up: %+v", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for h.Conns() != 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := h.Conns(); n != 2 {
		t.Fatalf("%d connections left open", n)
	}
}

func TestHeartbeatKeepsAnIdleStreamOpen(t *testing.T) {
	old := Heartbeat
	Heartbeat = 50 * time.Millisecond
	t.Cleanup(func() { Heartbeat = old })
	_, srv := testHub(t)
	s := open(t, srv, "ada")
	for range 2 {
		s.next("comment")
	}
}

func TestDraftBytesAreCappedAndFreed(t *testing.T) {
	oldUser, oldHub := MaxUserBytes, MaxHubBytes
	MaxUserBytes, MaxHubBytes = 15, 20
	t.Cleanup(func() { MaxUserBytes, MaxHubBytes = oldUser, oldHub })
	h, srv := testHub(t)
	ada, ada2, bo := open(t, srv, "ada"), open(t, srv, "ada"), open(t, srv, "bo")
	join := func(user string, s *stream) {
		post(t, srv, user, Op{Conn: s.conn, Op: "join", Record: "event:open"})
	}
	join("ada", ada)
	join("ada", ada2)
	join("bo", bo)
	draft := func(user string, s *stream, op Op, n, want int) {
		t.Helper()
		op.Conn, op.Op, op.Record, op.Text = s.conn, "typing", "event:open", ptr(strings.Repeat("x", n))
		if code := post(t, srv, user, op); code != want {
			t.Fatalf("%s %s with %d bytes: %d, want %d", user, op.Field, n, code, want)
		}
	}
	notes, description := Op{Field: "notes", Editing: true}, Op{Field: "description", Editing: true}
	draft("ada", ada, notes, 10, 204)
	draft("ada", ada2, notes, 5, 204)
	draft("ada", ada2, notes, 6, 413) // this person's tabs together
	draft("bo", bo, notes, 5, 204)
	draft("bo", bo, notes, 6, 413) // everyone

	// A refused draft leaves the earlier one; less text always goes through.
	draft("ada", ada, notes, 4, 204)
	draft("ada", ada, description, 7, 413)
	draft("ada", ada, description, 6, 204)
	// Saved, left and disconnected all free their text.
	draft("ada", ada, Op{Field: "description", Editing: true, Saved: true}, 6, 204)
	draft("ada", ada, Op{Field: "notes"}, 4, 204)
	draft("ada", ada, notes, 10, 204)
	post(t, srv, "ada", Op{Conn: ada.conn, Op: "leave", Record: "event:open"})
	join("ada", ada)
	draft("ada", ada, notes, 10, 204)
	ada2.cancel()
	for deadline := time.Now().Add(2 * time.Second); h.Conns() != 2 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	draft("ada", ada, notes, 15, 204)
}

// Only a clear no ends a stream: while the database fails or hangs, everyone stays connected.
func TestAFailedCheckKeepsTheStream(t *testing.T) {
	oldBeat, oldCheck := Heartbeat, CheckTimeout
	Heartbeat, CheckTimeout = 20*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { Heartbeat, CheckTimeout = oldBeat, oldCheck })
	const fine, failing, hanging, refusing = 0, 1, 2, 3
	var mode, asked atomic.Int32
	check := func(ctx context.Context) (bool, error) {
		asked.Add(1)
		switch mode.Load() {
		case failing:
			return false, errors.New("database is locked")
		case hanging:
			<-ctx.Done()
			return false, ctx.Err()
		case refusing:
			return false, nil
		}
		return true, nil
	}
	_, srv := hubWith(t, func(ctx context.Context, _, _ string) (bool, error) { return check(ctx) }, check)
	ada, bo := open(t, srv, "ada"), open(t, srv, "bo")
	post(t, srv, "ada", Op{Conn: ada.conn, Op: "join", Record: "event:open"})
	post(t, srv, "bo", Op{Conn: bo.conn, Op: "join", Record: "event:open"})
	for _, m := range []int32{failing, hanging, fine} {
		mode.Store(m)
		// Two tabs, each asked about its session and its record, several times over.
		for from, deadline := asked.Load(), time.Now().Add(3*time.Second); asked.Load() < from+12; {
			if time.Now().After(deadline) {
				t.Fatalf("mode %d: the checks stopped", m)
			}
			time.Sleep(5 * time.Millisecond)
		}
		if code := post(t, srv, "bo", Op{Conn: bo.conn, Op: "typing", Record: "event:open", Field: "notes", Editing: true, Text: ptr("still here")}); code != 204 {
			t.Fatalf("mode %d: typing: %d", m, code)
		}
		if got := ada.next("state"); *got.Text != "still here" {
			t.Fatalf("mode %d: %+v", m, got)
		}
	}
	mode.Store(refusing)
	deadline := time.After(3 * time.Second)
	for {
		select {
		case _, ok := <-ada.events:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("stream still open after a refusal")
		}
	}
}

// Records too slow for one pass: the session is still checked on time, and every record gets
// its turn before any gets a second one.
func TestSlowRecordsTakeTurns(t *testing.T) {
	oldBeat, oldCheck := Heartbeat, CheckTimeout
	Heartbeat, CheckTimeout = 50*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { Heartbeat, CheckTimeout = oldBeat, oldCheck })
	const records = 6
	var joined, out atomic.Bool
	checked := make(chan string, 100)
	_, srv := hubWith(t, func(ctx context.Context, userID, record string) (bool, error) {
		if !joined.Load() || userID == "bo" {
			return true, nil
		}
		slow := 120 * time.Millisecond // one fits in a pass, the second is cut short
		if record == "event:0" {
			slow = time.Hour
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(slow):
			checked <- record
			return record != "event:1", nil
		}
	}, func(context.Context) (bool, error) { return !out.Load(), nil })
	ada, bo := open(t, srv, "ada"), open(t, srv, "bo")
	for i := range records {
		post(t, srv, "ada", Op{Conn: ada.conn, Op: "join", Record: "event:" + strconv.Itoa(i)})
	}
	post(t, srv, "bo", Op{Conn: bo.conn, Op: "join", Record: "event:1"})
	joined.Store(true)
	seen := map[string]bool{}
	for range records - 1 { // all but the one that never answers
		select {
		case rec := <-checked:
			if seen[rec] {
				t.Fatalf("%s was checked again after only %v", rec, seen)
			}
			seen[rec] = true
		case <-time.After(3 * time.Second):
			t.Fatalf("checked only %v", seen)
		}
	}
	if got := bo.next("gone"); got.Record != "event:1" || got.Conn != ada.conn {
		t.Fatalf("the refused record: %+v", got)
	}
	out.Store(true)
	for deadline := time.After(time.Second); ; {
		select {
		case _, ok := <-ada.events:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("signed out, and the stream is still open")
		}
	}
}

// Joins that ask for permission at the same moment share the free places.
func TestSimultaneousJoinsKeepTheRecordLimit(t *testing.T) {
	limit := MaxRecords
	MaxRecords = 2
	t.Cleanup(func() { MaxRecords = limit })
	const joins = 6
	var asking sync.WaitGroup
	asking.Add(joins)
	h, srv := hubWith(t, func(context.Context, string, string) (bool, error) {
		asking.Done()
		asking.Wait()
		return true, nil
	}, func(context.Context) (bool, error) { return true, nil })
	ada := open(t, srv, "ada")
	codes := make(chan int, joins)
	for i := range joins {
		b, _ := json.Marshal(Op{Conn: ada.conn, Op: "join", Record: "event:" + strconv.Itoa(i)})
		go func() {
			w := httptest.NewRecorder()
			h.ServePost(w, httptest.NewRequest("POST", "/live", strings.NewReader(string(b))), User{ID: "ada"})
			codes <- w.Code
		}()
	}
	got := map[int]int{}
	for range joins {
		got[<-codes]++
	}
	h.mu.Lock()
	records, members := len(h.conns[ada.conn].records), len(h.byRecord)
	h.mu.Unlock()
	if got[204] != 2 || got[429] != joins-2 || records != 2 || members != 2 {
		t.Fatalf("answers %v, %d records followed, %d with members; want 2 joined", got, records, members)
	}
}

func TestLimitsAndShutdown(t *testing.T) {
	h, srv := testHub(t)
	oldConns, oldText, oldOps := MaxConnsPerUser, MaxText, OpsPerWindow
	MaxConnsPerUser, MaxText, OpsPerWindow = 2, 5, 4
	t.Cleanup(func() { MaxConnsPerUser, MaxText, OpsPerWindow = oldConns, oldText, oldOps })
	a := open(t, srv, "ada")
	open(t, srv, "ada")
	req, _ := http.NewRequest("GET", srv.URL+"/live", nil)
	req.Header.Set("X-User", "ada")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 429 {
		t.Fatalf("third tab: %d", res.StatusCode)
	}
	post(t, srv, "ada", Op{Conn: a.conn, Op: "join", Record: "event:open"})
	if code := post(t, srv, "ada", Op{Conn: a.conn, Op: "typing", Record: "event:open", Field: "notes", Editing: true, Text: ptr("toolong")}); code != 413 {
		t.Fatalf("long draft: %d", code)
	}
	codes := []int{}
	for range 4 {
		codes = append(codes, post(t, srv, "ada", Op{Conn: a.conn, Op: "typing", Record: "event:open", Field: "notes", Editing: true}))
	}
	if codes[len(codes)-1] != 429 {
		t.Fatalf("burst: %v", codes)
	}
	// Shutdown ends open streams instead of waiting for the tabs to close.
	h.Close()
	for {
		select {
		case _, ok := <-a.events:
			if !ok {
				return
			}
		case <-time.After(2 * time.Second):
			t.Fatal("stream still open after Close")
		}
	}
}
