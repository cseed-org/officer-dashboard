package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"officerdashboard/internal/store"
)

func designBody() map[string]any {
	return map[string]any{"title": "Venture night poster", "type": "poster", "formats": "A3 PDF", "dueDate": "2026-11-06", "urgency": "high",
		"brief": "Lead with the date.", "references": "Fall template", "eventId": "event-hack-night"}
}

func stringsOf(l []any) []string {
	out := []string{}
	for _, v := range l {
		s, _ := v.(string)
		out = append(out, s)
	}
	return out
}

func (e *testEnv) auditCount(action, id string) int64 {
	n, _ := e.scalar(`SELECT count(*) FROM audit_log WHERE action=? AND entity_id=?`, action, id).(int64)
	return n
}

// The board flow: an officer requests, a designer self-assigns by moving, the requester
// approves in review, and only that approval delivers.
func TestDesignRequestLifecycle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	priya, riley, director, ava := e.officer(), e.as("user-riley"), e.as("user-leadership"), e.as("user-ava")

	created := e.mustOK(e.post("/api/design-requests", designBody(), priya))
	id := created.str("request", "id")
	if created.str("request", "stage") != "new" || created.str("request", "requester", "id") != "user-priya" || created.str("request", "event", "name") != "Hack Night" {
		t.Fatalf("created %s", created.Raw)
	}
	if e.auditCount("design_request.created", id) != 1 {
		t.Fatal("create not audited")
	}

	// Everyone sees the same board, with the design team listed.
	board := e.mustOK(e.get("/api/design-requests", ava))
	if len(board.list("items")) != 4 || board.at("viewer", "isDesigner") != false || len(board.list("designers")) != 1 {
		t.Fatalf("board %s", board.Raw)
	}
	if e.mustOK(e.get("/api/design-requests", riley)).at("viewer", "isDesigner") != true {
		t.Fatal("riley is on the Design subteam")
	}

	// Without Handles design requests nobody can move or assign.
	expectStatus(t, "officer moves", e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "accepted"}, ava), 403)
	expectStatus(t, "officer assigns", e.post("/api/design-requests/"+id+"/assign", map[string]any{"assigneeId": "user-ava"}, ava), 403)
	expectStatus(t, "assignee off the team", e.post("/api/design-requests/"+id+"/assign", map[string]any{"assigneeId": "user-ava"}, director), 400)
	// An owner can move unassigned work without being made its designer.
	e.mustOK(e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "accepted"}, director))
	e.mustOK(e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "new"}, director))

	// A designer moving an unassigned card takes it.
	moved := e.mustOK(e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "accepted"}, riley))
	if moved.str("request", "assignee", "id") != "user-riley" || moved.str("request", "stage") != "accepted" {
		t.Fatalf("moved %s", moved.Raw)
	}
	expectStatus(t, "unassign past new", e.post("/api/design-requests/"+id+"/assign", map[string]any{"assigneeId": nil}, riley), 409)
	expectStatus(t, "designer delivers", e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "delivered"}, riley), 409)
	e.mustOK(e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "in-review"}, riley))
	// A no-op move is still permission-checked, and a permitted one writes nothing.
	expectStatus(t, "bystander no-op move", e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "in-review"}, ava), 403)
	moves := e.auditCount("design_request.moved", id)
	e.mustOK(e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "in-review"}, riley))
	if e.auditCount("design_request.moved", id) != moves {
		t.Fatal("no-op move was audited")
	}

	// Only the requester approves; ownership grants no shortcut.
	expectStatus(t, "designer approves", e.post("/api/design-requests/"+id+"/approve", nil, riley), 403)
	expectStatus(t, "director approves", e.post("/api/design-requests/"+id+"/approve", nil, director), 403)
	expectStatus(t, "leadership approves", e.post("/api/design-requests/"+id+"/approve", nil, e.as("user-leadership")), 403)
	view := e.mustOK(e.get("/api/design-requests/"+id, priya))
	if view.at("request", "permissions", "canApprove") != true || !slices.Equal(stringsOf(view.list("request", "permissions", "moveTo")), []string{"in-progress"}) {
		t.Fatalf("requester permissions %s", view.Raw)
	}
	// Requesting changes sends it back to In progress.
	e.mustOK(e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "in-progress"}, priya))
	expectStatus(t, "approve outside review", e.post("/api/design-requests/"+id+"/approve", nil, priya), 409)
	e.mustOK(e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "in-review"}, riley))
	done := e.mustOK(e.post("/api/design-requests/"+id+"/approve", nil, priya))
	if done.str("request", "stage") != "delivered" || done.str("request", "approvedBy", "id") != "user-priya" || done.str("request", "approvedAt") == "" {
		t.Fatalf("approved %s", done.Raw)
	}
	if kinds := stringsOf(e.mustOK(e.get("/api/design-requests/"+id, riley)).list("request", "permissions", "uploadKinds")); !slices.Equal(kinds, []string{"delivered"}) {
		t.Fatalf("upload kinds after delivery %v", kinds)
	}
	expectStatus(t, "edit delivered", e.do("PATCH", "/api/design-requests/"+id, map[string]any{"title": "x"}, priya), 409)

	// Undo: the requester who approved may put it back in review (approval cleared);
	// another officer may not, and the approver gets no other move.
	approved := e.mustOK(e.get("/api/design-requests/"+id, priya))
	if !slices.Equal(stringsOf(approved.list("request", "permissions", "moveTo")), []string{"in-review"}) {
		t.Fatalf("approver permissions after delivery %s", approved.Raw)
	}
	if moveTo := stringsOf(e.mustOK(e.get("/api/design-requests/"+id, ava)).list("request", "permissions", "moveTo")); len(moveTo) != 0 {
		t.Fatalf("bystander may move a delivered request: %v", moveTo)
	}
	expectStatus(t, "bystander undoes delivery", e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "in-review"}, ava), 403)
	expectStatus(t, "approver reopens to progress", e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "in-progress"}, priya), 403)
	undone := e.mustOK(e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "in-review"}, priya))
	if undone.str("request", "stage") != "in-review" || undone.at("request", "approvedAt") != nil || undone.at("request", "approvedBy") != nil {
		t.Fatalf("undo approval %s", undone.Raw)
	}
	e.mustOK(e.post("/api/design-requests/"+id+"/approve", nil, priya))
	// The design team may reopen a delivered card into any earlier stage (Undo restores where it came from).
	if moveTo := stringsOf(e.mustOK(e.get("/api/design-requests/"+id, riley)).list("request", "permissions", "moveTo")); !slices.Equal(moveTo, []string{"new", "accepted", "in-progress", "in-review"}) {
		t.Fatalf("designer moves from delivered %v", moveTo)
	}

	// Reopening clears the approval.
	reopened := e.mustOK(e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "in-progress"}, riley))
	if reopened.at("request", "approvedAt") != nil {
		t.Fatalf("reopen kept approval %s", reopened.Raw)
	}
	for _, a := range []string{"design_request.moved", "design_request.approved"} {
		if e.auditCount(a, id) == 0 {
			t.Errorf("%s not audited", a)
		}
	}
}

func TestDesignRequestEditCommentsFilesAndDelete(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	priya, riley, ava := e.officer(), e.as("user-riley"), e.as("user-ava")
	id := e.mustOK(e.post("/api/design-requests", designBody(), priya)).str("request", "id")

	expectStatus(t, "missing brief", e.post("/api/design-requests", map[string]any{"title": "x", "type": "poster"}, priya), 400)
	expectStatus(t, "bad type", e.post("/api/design-requests", with(designBody(), "type", "banner"), priya), 400)
	expectStatus(t, "bad event", e.post("/api/design-requests", with(designBody(), "eventId", "nope"), priya), 400)
	expectStatus(t, "other officer edits", e.do("PATCH", "/api/design-requests/"+id, map[string]any{"title": "Mine now"}, ava), 403)
	edited := e.mustOK(e.do("PATCH", "/api/design-requests/"+id, map[string]any{"title": "Hack Night poster v2", "eventId": nil, "program": "Officer program", "dueDate": nil}, priya))
	if edited.str("request", "title") != "Hack Night poster v2" || edited.at("request", "event") != nil || edited.str("request", "program") != "Officer program" || edited.at("request", "dueDate") != nil {
		t.Fatalf("edited %s", edited.Raw)
	}

	// Anyone comments.
	commented := e.mustOK(e.post("/api/design-requests/"+id+"/comments", map[string]any{"body": "Could the date be larger?"}, ava))
	if len(commented.list("request", "comments")) != 1 || commented.str("request", "comments", 0, "author", "id") != "user-ava" {
		t.Fatalf("comment %s", commented.Raw)
	}
	expectStatus(t, "empty comment", e.post("/api/design-requests/"+id+"/comments", map[string]any{"body": "  "}, ava), 400)

	png := formFile{"file", "ref.png", "image/png", "\x89PNG\r\n\x1a\nrest"}
	up := func(kind string, who actor) reply {
		return e.post("/api/design-requests/"+id+"/files", formBody{fields: map[string]string{"kind": kind}, files: []formFile{png}}, who)
	}
	expectStatus(t, "bystander reference", up("reference", ava), 403)
	expectStatus(t, "requester review file", up("review", priya), 403)
	ref := e.mustOK(up("reference", priya))
	e.mustOK(up("review", riley))
	files := ref.list("request", "files")
	if len(files) != 1 {
		t.Fatalf("files %s", ref.Raw)
	}
	url := ref.str("request", "files", 0, "url")
	dl := e.get(url, ava)
	if dl.Status != 200 || !strings.HasPrefix(string(dl.Raw), "\x89PNG") {
		t.Fatalf("download %d", dl.Status)
	}
	expectStatus(t, "fake png", e.post("/api/design-requests/"+id+"/files", formBody{fields: map[string]string{"kind": "reference"}, files: []formFile{{"file", "x.png", "image/png", "<html>"}}}, priya), 400)

	// Withdraw: requester while New only; an owner any time.
	e.mustOK(e.post("/api/design-requests/"+id+"/assign", map[string]any{"assigneeId": "user-riley"}, riley))
	e.mustOK(e.post("/api/design-requests/"+id+"/move", map[string]any{"stage": "accepted"}, riley))
	expectStatus(t, "requester deletes accepted", e.do("DELETE", "/api/design-requests/"+id, nil, priya), 403)
	e.mustOK(e.do("DELETE", "/api/design-requests/"+id, nil, e.as("user-leadership")))
	expectStatus(t, "gone", e.get("/api/design-requests/"+id, priya), 404)
	if n, _ := e.scalar(`SELECT count(*) FROM design_request_files WHERE request_id=?`, id).(int64); n != 0 {
		t.Fatal("files left behind")
	}
	expectStatus(t, "anonymous", e.get("/api/design-requests", anon), 401)
}

func TestDesignRequestFromEvent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	draft := e.mustOK(e.get("/api/events/event-hack-night/design-request-draft", e.officer()))
	// Hack Night starts Nov 13 (Pacific); the draft is due a week earlier.
	if draft.str("draft", "dueDate") != "2026-11-06" || draft.str("draft", "eventId") != "event-hack-night" || !strings.Contains(draft.str("draft", "brief"), "Engineering Atrium") {
		t.Fatalf("draft %s", draft.Raw)
	}
	past := e.mustOK(e.get("/api/events/event-kickoff/design-request-draft", e.officer()))
	if past.at("draft", "dueDate") != nil {
		t.Fatalf("past event draft %s", past.Raw)
	}
	expectStatus(t, "unknown event", e.get("/api/events/nope/design-request-draft", e.officer()), 404)

	// A linked Luma page is the RSVP link the brief asks for.
	e.mustOK(e.do("PATCH", "/api/events/event-hack-night", map[string]any{"lumaUrl": "https://lu.ma/hack-night-rsvp"}, e.officer()))
	linked := e.mustOK(e.get("/api/events/event-hack-night/design-request-draft", e.officer()))
	if !strings.Contains(linked.str("draft", "brief"), "RSVP: https://lu.ma/hack-night-rsvp") {
		t.Fatalf("linked draft brief %s", linked.Raw)
	}

	plain := e.mustOK(e.post("/api/events/event-hack-night/design-requests", nil, e.officer()))
	if plain.str("request", "title") != "Hack Night promo" || plain.str("request", "event", "id") != "event-hack-night" || plain.str("request", "dueDate") != "2026-11-06" {
		t.Fatalf("plain %s", plain.Raw)
	}
	custom := e.mustOK(e.post("/api/events/event-hack-night/design-requests", map[string]any{"title": "Hack Night shirts", "type": "merch", "eventId": "event-kickoff"}, e.officer()))
	if custom.str("request", "type") != "merch" || custom.str("request", "event", "id") != "event-hack-night" {
		t.Fatalf("custom %s", custom.Raw)
	}
	// Long names are cut by character, never producing invalid UTF-8 or a constraint error.
	if _, err := e.db.W.Exec(`UPDATE events SET name=?, location=? WHERE id='event-hack-night'`, strings.Repeat("é", 300), strings.Repeat("x", 5000)); err != nil {
		t.Fatal(err)
	}
	long := e.mustOK(e.post("/api/events/event-hack-night/design-requests", nil, e.officer()))
	if n := len([]rune(long.str("request", "title"))); n != 200 || len([]rune(long.str("request", "brief"))) > 4000 {
		t.Fatalf("long event: title %d runes", n)
	}
	expectStatus(t, "bad override", e.post("/api/events/event-hack-night/design-requests", map[string]any{"type": "banner"}, e.officer()), 400)
}

// An owner who loses that role while their comment waits gets an officer's actions back.
func TestDesignCommentAnswersWithTheCallersCurrentRole(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	director := e.director()
	e.exec(`UPDATE users SET role='leadership', is_owner=1 WHERE id='user-director'`)
	path := "/api/design-requests/" + e.mustOK(e.post("/api/design-requests", designBody(), e.officer())).str("request", "id")
	if d := e.mustOK(e.get(path, director)); d.at("request", "permissions", "canDelete") != true {
		t.Fatalf("an owner may delete: %s", d.Raw)
	}
	r := e.mustOK(changedAtCommit(t, e, `UPDATE users SET is_owner=0 WHERE id='user-director'`, func() reply {
		return e.post(path+"/comments", map[string]any{"body": "Late"}, director)
	}))
	if len(r.list("request", "comments")) != 1 || r.at("request", "permissions", "canDelete") != false {
		t.Fatalf("answered with the old role: %s", r.Raw)
	}
}

func TestDesignCallerReadFailureIsNotAnInactiveAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &Ctx{S: e.srv, R: httptest.NewRequestWithContext(ctx, "POST", "/", nil), User: &store.User{ID: "user-priya"}}
	if _, err := c.designCtxNow(e.db.Read()); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want the failed read", err)
	}
}

func TestLeadershipDesignOverride(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	lead, director := e.as("user-leadership"), e.director()
	id := e.mustOK(e.post("/api/design-requests", designBody(), e.officer())).str("request", "id")
	path := "/api/design-requests/" + id
	moved := e.mustOK(e.post(path+"/move", map[string]any{"stage": "in-review"}, lead))
	if moved.at("request", "assignee") != nil {
		t.Fatal("leadership must not become the designer")
	}
	expectStatus(t, "override needs confirmation", e.post(path+"/move", map[string]any{"stage": "delivered"}, lead), 409)
	expectStatus(t, "director cannot override", e.post(path+"/move", map[string]any{"stage": "delivered", "confirmDeliveryOverride": true}, director), 409)
	out := e.mustOK(e.post(path+"/move", map[string]any{"stage": "delivered", "confirmDeliveryOverride": true}, lead))
	if out.str("request", "stage") != "delivered" || out.at("request", "approvedBy") != nil {
		t.Fatal("override must not impersonate requester approval")
	}
	if e.auditCount("design_request.moved", id) != 1 || e.auditCount("design_request.delivery_overridden", id) != 1 {
		t.Fatal("moves must be audited")
	}
	e.mustOK(e.post(path+"/assign", map[string]any{"assigneeId": "user-riley"}, lead))
	e.mustOK(e.post(path+"/assign", map[string]any{"assigneeId": nil}, lead))
	if e.auditCount("design_request.assigned", id) != 2 {
		t.Fatal("staff assignment changes must be audited")
	}
	e.mustOK(e.post(path+"/move", map[string]any{"stage": "in-progress"}, lead))

	// A direct delivery from To do (New or Accepted) can be undone to exactly that stage.
	for _, from := range []string{"accepted", "new"} {
		e.mustOK(e.post(path+"/move", map[string]any{"stage": from}, lead))
		e.mustOK(e.post(path+"/move", map[string]any{"stage": "delivered", "confirmDeliveryOverride": true}, lead))
		back := e.mustOK(e.post(path+"/move", map[string]any{"stage": from}, lead))
		if back.str("request", "stage") != from {
			t.Fatalf("undo %s -> delivered: %s", from, back.Raw)
		}
	}
	// Officers outside the design team still cannot reopen delivered work.
	e.mustOK(e.post(path+"/move", map[string]any{"stage": "delivered", "confirmDeliveryOverride": true}, lead))
	expectStatus(t, "bystander reopens", e.post(path+"/move", map[string]any{"stage": "accepted"}, e.as("user-ava")), 403)
}

func TestDesignFileNameLimitCountsCharacters(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	priya := e.officer()
	id := e.mustOK(e.post("/api/design-requests", designBody(), priya)).str("request", "id")
	for n, want := range map[int]int{251: 200, 252: 400} { // plus ".png"
		r := e.post("/api/design-requests/"+id+"/files", formBody{files: []formFile{{"file", strings.Repeat("活", n) + ".png", "image/png", "\x89PNG\r\n\x1a\nrest"}}}, priya)
		expectStatus(t, strconv.Itoa(n+4)+" characters", r, want)
	}
}

// uploads are the two places that take files: design requests and receipts.
var uploads = []struct {
	create, files string
	body          map[string]any
	url           []any // of the stored file, in the upload's answer
}{
	{"/api/design-requests", "/files", designBody(), []any{"request", "files", 0, "url"}},
	{"/api/requests", "/attachments", with(purchase, "submit", true), []any{"attachment", "url"}},
}

func TestALargeUploadLeavesNoTempFile(t *testing.T) {
	for _, u := range uploads {
		t.Run(u.create, func(t *testing.T) {
			e := newEnv(t)
			priya := e.officer()
			id := e.mustOK(e.post(u.create, u.body, priya)).str("request", "id")
			// A real server: net/http removes the temp files of its own request when the handler returns.
			srv := httptest.NewServer(e.h)
			defer srv.Close()
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			p, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="big.png"`}, "Content-Type": {"image/png"}})
			if _, err := p.Write(append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 9<<20)...)); err != nil {
				t.Fatal(err)
			}
			mw.Close()
			for query, want := range map[string]int{"": 200, "?a=%zz": 400} {
				req, _ := http.NewRequest("POST", srv.URL+u.create+"/"+id+u.files+query, bytes.NewReader(body.Bytes()))
				req.Host = "localhost:8090"
				req.Header.Set("Origin", "http://localhost:8090")
				req.Header.Set("Content-Type", mw.FormDataContentType())
				req.AddCookie(priya.cookie)
				res, err := srv.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				raw, _ := io.ReadAll(res.Body) // the handler has returned
				res.Body.Close()
				if res.StatusCode != want {
					t.Fatalf("upload%s: %d %s", query, res.StatusCode, raw)
				}
				if left, _ := os.ReadDir(tmp); len(left) != 0 {
					t.Errorf("upload%s: %d temp files left behind", query, len(left))
				}
			}
		})
	}
}
