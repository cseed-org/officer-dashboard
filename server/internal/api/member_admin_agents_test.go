package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Removing, restoring and deleting a member are for a person, like the delete preview: an agent
// gets none of them, whatever its officer may do, and neither does a token.
func TestMemberAdminRefusesAgents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.member("m-1", "Imogen", "Testerly", "imogen@uw.example")
	u, err := e.db.Read().UserByID(context.Background(), "user-leadership")
	if err != nil {
		t.Fatal(err)
	}
	_, tokens := connectAgent(t, e, "user-leadership", "Member agent")
	service := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "test", "scopes": []string{"agent:jobs", "ingest:luma"}}, e.director())).str("plaintext")
	audits := e.scalar(`SELECT count(*) FROM audit_log`)
	for _, c := range []struct{ method, action string }{
		{"GET", "delete-preview"}, {"POST", "remove"}, {"POST", "restore"}, {"POST", "delete"},
	} {
		path := "/api/members/m-1/" + c.action
		for _, tool := range mcpTools {
			if strings.HasPrefix(tool.Path, "/api/members/") && strings.HasSuffix(tool.Path, "/"+c.action) {
				t.Errorf("MCP tool %s reaches %s", tool.Name, tool.Path)
			}
		}
		// What a tool call would run: the request inside the server, as the agent of an owner.
		inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			e.srv.inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), agentPrincipalKey{}, principal{user: u, agentID: "grant-1"})))
		}))
		status, body := send(t, c.method, inside.URL+path, "")
		inside.Close()
		if status != 403 || !strings.Contains(body, "Removed members are not shown to agents") {
			t.Errorf("%s as an agent: %d %s", c.action, status, body)
		}
		outside := httptest.NewServer(e.h)
		for label, token := range map[string]string{"an agent's token": tokens.str("access_token"), "a service token": service} {
			if status, body := send(t, c.method, outside.URL+path, token); status != 401 {
				t.Errorf("%s with %s: %d %s", c.action, label, status, body)
			}
		}
		outside.Close()
		// A person who may not edit officers is told that, as before.
		refused(t, c.action+" by a plain officer", e.do(c.method, path, nil, e.officer()), "edit_officers")
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log`); n != audits {
		t.Errorf("%v audit entries, want %v", n, audits)
	}
	if n := e.scalar(`SELECT count(*) FROM members_mirror WHERE person_id = 'm-1'`); n != int64(1) {
		t.Error("the member is gone")
	}
}

func send(t *testing.T, method, url, token string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(`{"confirmName":"Imogen Testerly","fingerprint":"f"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var b strings.Builder
	if _, err := io.Copy(&b, res.Body); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, b.String()
}
