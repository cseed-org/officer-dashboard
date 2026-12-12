package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRejectCloudflareErrors(t *testing.T) {
	for _, body := range []string{`{"success":false,"result":[]}`, `{"success":true,"result":[{"success":false}]}`, `{"success":true,"result":[]}`, `not json`} {
		t.Run(body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
			defer srv.Close()
			c := New(Config{Token: "secret", AccountID: "a", DatabaseID: "d"})
			c.BaseURL = srv.URL
			if _, err := c.Query(context.Background(), "SELECT 1"); err == nil {
				t.Fatal("accepted failed response")
			}
		})
	}
}
func TestGraphQLErrorsAtHTTP200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"viewer":{}},"errors":[{"message":"permission"}]}`))
	}))
	defer srv.Close()
	c := New(Config{Token: "secret", AccountID: "a", ZoneID: "z"})
	c.BaseURL = srv.URL
	if _, err := c.GraphQL(context.Background(), "query{}", nil); err == nil {
		t.Fatal("accepted partial error response")
	}
}

func TestPullFetchesParentOfConcurrentSignup(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct {
			SQL string `json:"sql"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		var rows any = []any{}
		if strings.Contains(body.SQL, "Membership_submissions") {
			rows = []Submission{{ID: "s1", PersonID: "new-person", Payload: "{}", ReceivedAt: "2026-11-01"}}
		}
		if strings.Contains(body.SQL, "WHERE person_id=?") {
			rows = []Person{{ID: "new-person", FirstName: "New", LastName: "Signup", JoinDate: "2026-11-01"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []any{map[string]any{"success": true, "results": rows}}})
	}))
	defer srv.Close()
	c := New(Config{Token: "secret", AccountID: "a", DatabaseID: "d"})
	c.BaseURL = srv.URL
	people, submissions, err := c.Pull(context.Background())
	if err != nil || len(people) != 1 || len(submissions) != 1 || calls != 3 {
		t.Fatalf("concurrent signup: %d %d %d %v", len(people), len(submissions), calls, err)
	}
}

// A rejection keeps Cloudflare's own reason, and is never mistaken for a lost answer.
func TestRejectionCarriesCloudflaresReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"success":false,"result":null,"errors":[{"code":7500,"message":"D1 is read-only"}]}`))
	}))
	defer srv.Close()
	c := New(Config{Token: "secret", AccountID: "a", DatabaseID: "d"})
	c.BaseURL = srv.URL
	err := c.DeleteMember(context.Background(), "m1")
	var rejected *RejectedError
	if !errors.Is(err, ErrRejected) || !errors.As(err, &rejected) || rejected.Detail != "D1 is read-only" {
		t.Fatalf("refused delete: %v", err)
	}
	srv.Close()
	if err := c.DeleteMember(context.Background(), "m1"); err == nil || errors.Is(err, ErrRejected) {
		t.Fatalf("unreachable D1: %v", err)
	}
}

// A kept row goes back column for column; only text is bound, and nothing but a plain column
// name or a JSON number ever reaches the statement itself.
func TestInsertStatementFromAKeptRow(t *testing.T) {
	st, err := insertStatement("INSERT INTO People", json.RawMessage(`{"person_id":"m'1","major":null,"agreed":1,"score":2.5}`))
	if err != nil || st.SQL != "INSERT INTO People(agreed,major,person_id,score) VALUES(1,NULL,?,2.5)" || len(st.Params) != 1 || st.Params[0] != "m'1" {
		t.Fatalf("%+v %v", st, err)
	}
	for _, row := range []string{`{}`, `{"a) VALUES(1);--":"x"}`, `{"a":{"b":1}}`, `{"a":[1]}`, `{"a":true}`, `[]`} {
		if st, err := insertStatement("INSERT INTO People", json.RawMessage(row)); err == nil {
			t.Errorf("accepted %s as %s", row, st.SQL)
		}
	}
}
