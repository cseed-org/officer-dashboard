package api

import (
	"testing"
)

func TestAdminChangesSayADatabaseFaultIsNotAMissingRecord(t *testing.T) {
	e := newEnv(t)
	director := e.director()
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "unreadable", "scopes": []string{"ingest:luma"}}, director)).str("token", "id")
	// Text where a time belongs: the row is there, and reading it fails.
	e.exec(`UPDATE service_tokens SET created_at='unreadable' WHERE id=?`, token)
	expectStatus(t, "unreadable token", e.do("DELETE", "/api/admin/tokens/"+token, nil, director), 500)
	expectStatus(t, "unknown token", e.do("DELETE", "/api/admin/tokens/none", nil, director), 404)
	e.exec(`UPDATE users SET created_at='unreadable' WHERE id='user-priya'`)
	expectStatus(t, "unreadable account", e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"name": "Priya"}, director), 500)
	expectStatus(t, "unknown account", e.do("PATCH", "/api/admin/users/none", map[string]any{"name": "Nobody"}, director), 404)
}
