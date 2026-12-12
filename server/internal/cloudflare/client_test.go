package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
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
	_, err := c.DeleteMember(context.Background(), "m1")
	var rejected *RejectedError
	if !errors.Is(err, ErrRejected) || !errors.As(err, &rejected) || rejected.Detail != "D1 is read-only" {
		t.Fatalf("refused delete: %v", err)
	}
	srv.Close()
	if _, err := c.DeleteMember(context.Background(), "m1"); err == nil || errors.Is(err, ErrRejected) {
		t.Fatalf("unreachable D1: %v", err)
	}
}

// A kept row goes back column for column; only text is bound, and nothing but a quoted column
// name or a JSON number ever reaches the statement itself.
func TestInsertStatementFromAKeptRow(t *testing.T) {
	st, err := insertStatement("People", json.RawMessage(`{"person_id":"m'1","major":null,"agreed":1,"score":2.5}`))
	if err != nil || st.SQL != `INSERT INTO People("agreed","major","person_id","score") VALUES(1,NULL,?,2.5)` || len(st.Params) != 1 || st.Params[0] != "m'1" {
		t.Fatalf("%+v %v", st, err)
	}
	if st, err := insertStatement("People", json.RawMessage(`{"a\") VALUES(1);--":"x"}`)); err != nil || st.SQL != `INSERT INTO People("a"") VALUES(1);--") VALUES(?)` {
		t.Fatalf("an odd column name: %+v %v", st, err)
	}
	for _, row := range []string{`{}`, `{"a":{"b":1}}`, `{"a":[1]}`, `{"a":true}`, `[]`} {
		if st, err := insertStatement("People", json.RawMessage(row)); err == nil {
			t.Errorf("accepted %s as %s", row, st.SQL)
		}
	}
}

// The saved copy may go only when D1 holds every saved row, value for value.
func TestMemberRecordCompareAndWith(t *testing.T) {
	raw := func(rows ...string) []json.RawMessage {
		out := []json.RawMessage{}
		for _, r := range rows {
			out = append(out, json.RawMessage(r))
		}
		return out
	}
	saved := MemberRecord{Person: raw(`{"person_id":"p","major":"Design","big":9007199254740993}`)[0], Submissions: raw(`{"submission_id":"s1","n":1}`, `{"submission_id":"s2","n":2}`)}
	for name, tc := range map[string]struct {
		now      *MemberRecord
		complete bool
		want     Comparison
	}{
		"gone":              {nil, false, Comparison{PersonGone: true, Missing: saved.Submissions}},
		"same, and more":    {&MemberRecord{raw(`{"big":9007199254740993,"major":"Design","person_id":"p","new":"x"}`)[0], raw(`{"n":2,"submission_id":"s2"}`, `{"submission_id":"s1","n":1}`, `{"submission_id":"s3","n":3}`)}, true, Comparison{}},
		"as many, not same": {&MemberRecord{saved.Person, raw(`{"submission_id":"n1","n":1}`, `{"submission_id":"s2","n":2}`)}, false, Comparison{Missing: saved.Submissions[:1]}},
		"another value":     {&MemberRecord{saved.Person, raw(`{"submission_id":"s1","n":9}`, `{"submission_id":"s2","n":2}`)}, false, Comparison{Changed: 1}},
		"another person":    {&MemberRecord{raw(`{"person_id":"p","major":"Math","big":9007199254740993}`)[0], saved.Submissions}, false, Comparison{PersonDiffers: true}},
		"a close number":    {&MemberRecord{raw(`{"person_id":"p","major":"Design","big":9007199254740992}`)[0], saved.Submissions}, false, Comparison{PersonDiffers: true}},
	} {
		got, err := saved.Compare(tc.now)
		if err != nil || got.Complete() != tc.complete || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	merged, err := saved.With(MemberRecord{Submissions: raw(`{"submission_id":"s1","n":9}`, `{"submission_id":"s3","n":3}`)})
	if err != nil || string(merged.Person) != string(saved.Person) || !reflect.DeepEqual(merged.Submissions, raw(`{"submission_id":"s1","n":9}`, `{"submission_id":"s3","n":3}`, `{"submission_id":"s2","n":2}`)) {
		t.Errorf("merged: %s %v", merged.Submissions, err)
	}
}

// 408 says the answer is late, not that nothing ran.
func TestRequestTimeoutIsNotARejection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(408) }))
	defer srv.Close()
	c := New(Config{Token: "secret", AccountID: "a", DatabaseID: "d"})
	c.BaseURL = srv.URL
	if _, err := c.DeleteMember(context.Background(), "m1"); err == nil || errors.Is(err, ErrRejected) {
		t.Fatalf("408: %v", err)
	}
}
