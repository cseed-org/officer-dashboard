package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// startedSync is a sync an owner started, with four officers and the owner in the group.
func startedSync(t *testing.T) *syncEnv {
	t.Helper()
	s := newSyncEnv(t)
	owner := s.as("user-leadership")
	s.mustOK(s.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"accessEmail": "owner@example.org"}, owner))
	for id, email := range map[string]string{"user-priya": "priya@example.org", "user-ava": "ava@example.org", "user-riley": "riley@example.org", "user-director": "director@example.org"} {
		s.mustOK(s.do("PATCH", "/api/admin/users/"+id, map[string]any{"accessEmail": email}, owner))
	}
	s.pass()
	st := s.mustOK(s.get("/api/admin/access-sync", owner))
	s.mustOK(s.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": st.str("held", "fingerprint")}, owner))
	s.pass()
	s.later(time.Hour)
	return s
}

// The owner take-over through the API: directors see the list, only an owner (in the browser)
// previews, takes over or releases; the take-over is audited with the owner and alerted with no
// email; the status shows it as taken over.
func TestAccessSyncTakeOverThroughTheAPI(t *testing.T) {
	s := startedSync(t)
	s.fake.HandAdd(`{"email":{"email":"stranger@example.org"}}`)
	s.pass()
	d, owner, officer := s.director(), s.as("user-leadership"), s.officer()

	st := s.mustOK(s.get("/api/admin/access-sync", d))
	if st.str("takeOver", "candidates", 0, "email") != "stranger@example.org" || st.str("takeOver", "candidates", 0, "match") != "nobody" ||
		st.str("takeOver", "candidates", 0, "outcome") != "removed" || st.at("takeOver", "allowed") != true || st.at("takeOver", "max") != float64(10) {
		t.Fatalf("status = %s", st.Raw)
	}
	fp := st.str("takeOver", "fingerprint")
	body := map[string]any{"emails": []string{"stranger@example.org"}, "fingerprint": fp}

	// Owners only: a director, a leadership account that isn't an owner, an officer and a service
	// token are refused, and nothing is recorded.
	for _, path := range []string{"take-over/preview", "take-over", "release"} {
		b := map[string]any{"emails": body["emails"], "fingerprint": fp, "previewFingerprint": "p", "confirm": "take over 1", "accessEmail": "stranger@example.org"}
		refused(t, "director "+path, s.post("/api/admin/access-sync/"+path, b, d), "Requires dashboard owner")
	}
	s.mustOK(s.do("PATCH", "/api/admin/users/user-director", map[string]any{"role": "leadership"}, owner))
	lead := s.as("user-director")
	tok := s.mustOK(s.post("/api/admin/tokens", map[string]any{"name": "t", "scopes": []string{"agent:jobs"}}, lead)).str("plaintext")
	for _, path := range []string{"take-over/preview", "take-over", "release"} {
		b := map[string]any{"emails": body["emails"], "fingerprint": fp, "previewFingerprint": "p", "confirm": "take over 1", "accessEmail": "stranger@example.org"}
		refused(t, "leadership "+path, s.post("/api/admin/access-sync/"+path, b, lead), "Requires dashboard owner")
		refused(t, "officer "+path, s.post("/api/admin/access-sync/"+path, b, officer), "director role")
		expectStatus(t, "token "+path, s.post("/api/admin/access-sync/"+path, b, bearer(tok)), 401)
		expectStatus(t, "anonymous "+path, s.post("/api/admin/access-sync/"+path, b, anon), 401)
	}
	p := s.mustOK(s.post("/api/admin/access-sync/take-over/preview", body, owner))
	if p.str("removed", 0, "email") != "stranger@example.org" || p.at("held") != true || p.str("confirmPhrase") != "take over 1" || p.str("holds", 0, "guard") != "G5" {
		t.Fatalf("preview = %s", p.Raw)
	}
	pfp := p.str("previewFingerprint")
	if r := s.post("/api/admin/access-sync/take-over", map[string]any{"emails": body["emails"], "fingerprint": fp, "confirm": "take over 1"}, owner); r.Status != 400 || !strings.Contains(string(r.Raw), "previewFingerprint") {
		t.Fatalf("no preview fingerprint: %d %s", r.Status, r.Raw)
	}
	if r := s.post("/api/admin/access-sync/take-over", map[string]any{"emails": body["emails"], "fingerprint": fp, "previewFingerprint": "not-the-preview", "confirm": "take over 1"}, owner); r.Status != 409 || r.str("error", "details", "reason") != "preview_changed" {
		t.Fatalf("a preview fingerprint the owner never saw: %d %s", r.Status, r.Raw)
	}
	if r := s.post("/api/admin/access-sync/take-over", map[string]any{"emails": body["emails"], "fingerprint": fp, "previewFingerprint": pfp, "confirm": "yes"}, owner); r.Status != 400 || r.str("error", "details", "reason") != "confirm" {
		t.Fatalf("wrong confirmation: %d %s", r.Status, r.Raw)
	}
	if r := s.post("/api/admin/access-sync/take-over", map[string]any{"emails": body["emails"], "fingerprint": "made-up", "previewFingerprint": pfp, "confirm": "take over 1"}, owner); r.Status != 409 || r.str("error", "details", "reason") != "list_changed" {
		t.Fatalf("stale fingerprint: %d %s", r.Status, r.Raw)
	}
	if n := s.scalar(`SELECT count(*) FROM access_sync_members WHERE email='stranger@example.org'`); n != int64(0) {
		t.Fatal("a refused take-over recorded the email")
	}
	before := len(s.alerts.all())
	s.fake.Reset()
	r := s.mustOK(s.post("/api/admin/access-sync/take-over", map[string]any{"emails": body["emails"], "fingerprint": fp, "previewFingerprint": pfp, "confirm": "take over 1"}, owner))
	if r.at("ok") != true || r.str("result", "removed", 0, "email") != "stranger@example.org" {
		t.Fatalf("take-over = %s", r.Raw)
	}
	if calls := s.fake.Calls(); len(calls) != 0 {
		t.Fatalf("the take-over called Cloudflare: %v", calls)
	}
	if a := s.scalar(`SELECT actor_user_id FROM audit_log WHERE action='access.taken_over'`); a != "user-leadership" {
		t.Fatalf("audit actor = %v", a)
	}
	alerted := ""
	for _, a := range s.alerts.all()[before:] {
		if c, _ := a["content"].(string); strings.Contains(c, "took over") {
			alerted = c
		}
	}
	if alerted == "" || strings.Contains(alerted, "@") {
		t.Fatalf("take-over alert = %q", alerted)
	}

	st = s.mustOK(s.get("/api/admin/access-sync", owner))
	if st.str("takeOver", "takenOver", 0, "email") != "stranger@example.org" || st.str("takeOver", "takenOver", 0, "by") != "Sam Rivera" ||
		st.at("takeOver", "takenOver", 0, "releasable") != true || len(st.at("takeOver", "candidates").([]any)) != 0 {
		t.Fatalf("status after the take-over = %s", st.Raw)
	}
	refused(t, "leadership releases", s.post("/api/admin/access-sync/release", map[string]any{"accessEmail": "stranger@example.org"}, lead), "Requires dashboard owner")
	s.mustOK(s.post("/api/admin/access-sync/release", map[string]any{"accessEmail": "stranger@example.org"}, owner))
	if r := s.post("/api/admin/access-sync/release", map[string]any{"accessEmail": "stranger@example.org"}, owner); r.Status != 409 || r.str("error", "details", "reason") != "not_taken_over" {
		t.Fatalf("release twice: %d %s", r.Status, r.Raw)
	}
	if a := s.scalar(`SELECT actor_user_id FROM audit_log WHERE action='access.released'`); a != "user-leadership" {
		t.Fatalf("release actor = %v", a)
	}
}

// Agents can't reach the take-over: no MCP tool names an admin route, and a request made as an
// agent (as an MCP tool call would make it) is refused even for an owner.
func TestAccessSyncTakeOverIsNotForAgents(t *testing.T) {
	for _, tool := range mcpTools {
		if strings.HasPrefix(tool.Path, "/api/admin/") {
			t.Fatalf("MCP tool %s reaches %s", tool.Name, tool.Path)
		}
	}
	s := startedSync(t)
	u, err := s.srv.db.Read().UserByID(context.Background(), "user-leadership")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"take-over/preview", "take-over", "release"} {
		ctx := context.WithValue(context.Background(), agentPrincipalKey{}, principal{user: u, agentID: "grant-1"})
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/admin/access-sync/"+path, strings.NewReader(`{"emails":["x@example.org"],"fingerprint":"f","previewFingerprint":"p","confirm":"take over 1","accessEmail":"x@example.org"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.srv.inner.ServeHTTP(rec, req)
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), "in the browser") {
			t.Errorf("%s as an agent: %d %s", path, rec.Code, rec.Body.String())
		}
	}
}

// With the sync off, the take-over answers 409 and the status has no take-over.
func TestAccessSyncTakeOverWithTheSyncOff(t *testing.T) {
	e := newEnv(t)
	owner := e.as("user-leadership")
	for _, path := range []string{"take-over/preview", "take-over", "release"} {
		r := e.post("/api/admin/access-sync/"+path, map[string]any{"emails": []string{"x@example.org"}, "fingerprint": "f", "previewFingerprint": "p", "confirm": "take over 1", "accessEmail": "x@example.org"}, owner)
		if r.Status != 409 || r.str("error", "code") != "not_configured" {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
	for _, path := range []string{"take-over/preview", "take-over", "release"} {
		refused(t, "director "+path+" with the sync off", e.post("/api/admin/access-sync/"+path, map[string]any{"emails": []string{"x@example.org"}, "fingerprint": "f", "previewFingerprint": "p", "confirm": "take over 1", "accessEmail": "x@example.org"}, e.director()), "Requires dashboard owner")
	}
	if st := e.mustOK(e.get("/api/admin/access-sync", owner)); st.at("takeOver") != nil {
		t.Fatalf("status = %s", st.Raw)
	}
}

// The owner check is repeated inside the write: an owner who stops being one between the request's
// first check and the write records nothing.
func TestAccessSyncTakeOverRechecksTheOwnerInsideTheWrite(t *testing.T) {
	s := startedSync(t)
	owner := s.as("user-leadership")
	s.mustOK(s.do("PATCH", "/api/admin/users/user-director", map[string]any{"role": "leadership"}, owner))
	s.mustOK(s.post("/api/admin/owners/user-director", nil, owner))
	second := s.as("user-director")
	s.fake.HandAdd(`{"email":{"email":"stranger@example.org"}}`)
	s.pass()
	fp := s.mustOK(s.get("/api/admin/access-sync", second)).str("takeOver", "fingerprint")
	pfp := s.mustOK(s.post("/api/admin/access-sync/take-over/preview", map[string]any{"emails": []string{"stranger@example.org"}, "fingerprint": fp}, second)).str("previewFingerprint")
	old := takeOverWriteHook
	t.Cleanup(func() { takeOverWriteHook = old })
	takeOverWriteHook = func() { s.exec(`UPDATE users SET is_owner=0 WHERE id='user-director'`) }
	refused(t, "demoted mid-request", s.post("/api/admin/access-sync/take-over", map[string]any{"emails": []string{"stranger@example.org"}, "fingerprint": fp, "previewFingerprint": pfp, "confirm": "take over 1"}, second), "Requires dashboard owner")
	if n := s.scalar(`SELECT count(*) FROM access_sync_members WHERE email='stranger@example.org'`); n != int64(0) {
		t.Fatal("a demoted owner's take-over was recorded")
	}
	// The same for a release of an email the remaining owner took over.
	takeOverWriteHook = old
	s.mustOK(s.post("/api/admin/access-sync/take-over", map[string]any{"emails": []string{"stranger@example.org"}, "fingerprint": fp, "previewFingerprint": pfp, "confirm": "take over 1"}, owner))
	s.exec(`UPDATE users SET is_owner=1 WHERE id='user-director'`)
	takeOverWriteHook = func() { s.exec(`UPDATE users SET is_owner=0 WHERE id='user-director'`) }
	refused(t, "demoted mid-release", s.post("/api/admin/access-sync/release", map[string]any{"accessEmail": "stranger@example.org"}, second), "Requires dashboard owner")
	if n := s.scalar(`SELECT count(*) FROM access_sync_members WHERE email='stranger@example.org'`); n != int64(1) {
		t.Fatal("a demoted owner's release went through")
	}
}
