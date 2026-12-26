package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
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
	missing := func(t LinkedTable, rows ...json.RawMessage) []SavedRow {
		out := []SavedRow{}
		for _, r := range rows {
			out = append(out, SavedRow{t, r})
		}
		return out
	}
	for name, tc := range map[string]struct {
		now      *MemberRecord
		complete bool
		want     Comparison
	}{
		"gone":              {nil, false, Comparison{PersonGone: true, Missing: missing(submissionsTable, saved.Submissions...)}},
		"same, and more":    {&MemberRecord{Person: raw(`{"big":9007199254740993,"major":"Design","person_id":"p","new":"x"}`)[0], Submissions: raw(`{"n":2,"submission_id":"s2"}`, `{"submission_id":"s1","n":1}`, `{"submission_id":"s3","n":3}`)}, true, Comparison{}},
		"as many, not same": {&MemberRecord{Person: saved.Person, Submissions: raw(`{"submission_id":"n1","n":1}`, `{"submission_id":"s2","n":2}`)}, false, Comparison{Missing: missing(submissionsTable, saved.Submissions[0])}},
		"another value":     {&MemberRecord{Person: saved.Person, Submissions: raw(`{"submission_id":"s1","n":9}`, `{"submission_id":"s2","n":2}`)}, false, Comparison{Changed: 1}},
		"another person":    {&MemberRecord{Person: raw(`{"person_id":"p","major":"Math","big":9007199254740993}`)[0], Submissions: saved.Submissions}, false, Comparison{PersonDiffers: true}},
		"a close number":    {&MemberRecord{Person: raw(`{"person_id":"p","major":"Design","big":9007199254740992}`)[0], Submissions: saved.Submissions}, false, Comparison{PersonDiffers: true}},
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

	// Rows in a linked table go by that table's own key, here of two columns.
	badges := LinkedTable{Table: "Badges", Column: "owner", Key: []string{"year", "no"}}
	b1, b2, b3 := `{"year":2026,"no":1,"owner":"p","note":"a"}`, `{"year":2026,"no":2,"owner":"p","note":"b"}`, `{"year":2027,"no":1,"owner":"p","note":"c"}`
	saved.Linked = []LinkedRows{{badges, raw(b1, b2)}}
	now := MemberRecord{Person: saved.Person, Submissions: saved.Submissions, Linked: []LinkedRows{{LinkedTable{Table: "badges"}, raw(strings.Replace(b1, `"a"`, `"z"`, 1), b3)}}}
	got, err := saved.Compare(&now)
	if err != nil || got.Complete() || got.SameMember() || !reflect.DeepEqual(got, Comparison{Missing: missing(badges, raw(b2)...), LinkedChanged: 1}) {
		t.Errorf("linked rows: %+v %v", got, err)
	}
	if got, err := saved.Compare(nil); err != nil || len(got.Missing) != 4 {
		t.Errorf("gone, with linked rows: %+v %v", got, err)
	}
	now.Linked[0].LinkedTable = badges
	if merged, err = saved.With(now); err != nil || len(merged.Linked) != 1 || !reflect.DeepEqual(merged.Linked[0].Rows, raw(string(now.Linked[0].Rows[0]), b3, b2)) {
		t.Errorf("merged linked rows: %s %v", merged.Linked, err)
	}
	if merged, err = saved.With(MemberRecord{}); err != nil || !reflect.DeepEqual(merged.Linked, saved.Linked) {
		t.Errorf("linked rows lost: %s %v", merged.Linked, err)
	}
	saved.Linked[0].Rows = raw(`{"year":2026,"no":null,"owner":"p"}`)
	if _, err := saved.Compare(nil); err == nil {
		t.Error("a row without a key can't be told apart")
	}
}

func TestMajors(t *testing.T) {
	for text, want := range map[string][]string{
		"":            nil,
		" , ,":        nil,
		"Informatics": {"Informatics"},
		"a ,b,, a":    {"a", "b"},
		"Mathematics, Art, mathematics,ART ,Design":                           {"Mathematics", "Art", "Design"},
		"HCDE / Design, Health Informatics and Health Information Management": {"HCDE / Design", "Health Informatics and Health Information Management"},
	} {
		if got := Majors(text); !slices.Equal(got, want) {
			t.Errorf("Majors(%q) = %q, want %q", text, got, want)
		}
	}
}

// What a trigger that only counts may look like. Everything else is refused, and anything odd.
func TestCountsOnly(t *testing.T) {
	for _, tc := range []struct {
		text string
		want string // the tables, "" when refused
	}{
		{` ON People BEGIN UPDATE Counter SET n = n + 1 WHERE one = 1; END`, "Counter"},
		{` ON People BEGIN UPDATE Counter SET n=n+1; END`, "Counter"},
		{" on \"People\" for each row begin\r\n\tupdate [my counter] set `n`=\"n\"+1, stale='yes' where one=1 and kind='people'; UPDATE B SET n = n - 2; end", "my counter,B"},
		{` ON People BEGIN UPDATE Counter SET at = CURRENT_TIMESTAMP; END`, "Counter"},
		{` ON People BEGIN UPDATE Counter SET last = OLD.person_id; END`, ""},
		{` ON People BEGIN UPDATE Counter SET last = "OLD"."person_id"; END`, ""},
		{` ON People BEGIN UPDATE Counter SET n = n + 1 WHERE id = new.person_id; END`, ""},
		{` ON People WHEN OLD.major IS NOT NULL BEGIN UPDATE Counter SET n = n + 1; END`, ""},
		{` ON People WHEN 1 BEGIN UPDATE Counter SET n = n + 1; END`, ""},
		{` ON People BEGIN UPDATE Counter SET last = (SELECT uw_email FROM People); END`, ""},
		{` ON People BEGIN UPDATE Counter SET last = p.uw_email FROM People p; END`, ""},
		{` ON People BEGIN UPDATE Counter SET (a, b) = (1, 2); END`, ""},
		{` ON People BEGIN UPDATE OR REPLACE Counter SET n = n + 1; END`, ""},
		{` ON People BEGIN UPDATE main.Counter SET n = n + 1; END`, ""},
		{` ON People BEGIN UPDATE Counter SET n = max(n, 1); END`, ""},
		{` ON People BEGIN UPDATE Counter SET n = CASE WHEN n THEN 1 END; END`, ""},
		{` ON People BEGIN UPDATE Counter SET n = 1e5; END`, ""},
		{` ON People BEGIN UPDATE Counter SET n = x'00'; END`, ""},
		{` ON People BEGIN UPDATE Counter SET n = n + 1 -- WHERE one = 1
; END`, ""},
		{` ON People BEGIN UPDATE Counter SET n = n + 1 /* x */; END`, ""},
		{` ON People BEGIN UPDATE Counter SET n = n + 1; DELETE FROM Other; END`, ""},
		{` ON People BEGIN UPDATE Counter SET n = n + 1; SELECT RAISE(IGNORE); END`, ""},
		{` ON People BEGIN INSERT INTO Counter VALUES(1); END`, ""},
		{` ON People BEGIN UPDATE Counter SET n = 1; END; `, ""},
		{` ON People BEGIN UPDATE Counter SET n = 1`, ""},
		{` ON People BEGIN UPDATE Counter SET n = 'a`, ""},
		{` ON People BEGIN UPDATE Counter SET n =`, ""},
		{` ON People BEGIN END`, ""},
		{``, ""},
	} {
		tables, ok := countsOnly(tc.text)
		if got := strings.Join(tables, ","); ok != (tc.want != "") || ok && got != tc.want {
			t.Errorf("%q: %q %v, want %q", tc.text, got, ok, tc.want)
		}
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

// An answer may have 16 MiB. One that isn't complete by then can't be read, which asking again
// wouldn't change; one that is broken before that isn't the same.
func TestAnswerSizeLimit(t *testing.T) {
	const limit = 16 << 20
	const start, end = `{"success":true,"result":[{"success":true,"results":["`, `"]}]}`
	body := func(n int) string { return start + strings.Repeat("x", n-len(start)-len(end)) + end }
	for name, c := range map[string]struct {
		body             string
		read, unreadable bool
	}{
		"exactly the limit":               {body(limit), true, false},
		"the limit and a new line":        {body(limit) + "\n", true, false},
		"one byte more":                   {body(limit + 1), false, true},
		"broken off, exactly the limit":   {body(limit + 1)[:limit], false, true},
		"broken off, under the limit":     {body(limit)[:limit-1], false, false},
		"broken from the start, and long": {"?" + body(limit+1), false, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(c.body)) }))
		client := New(Config{Token: "t", AccountID: "a", DatabaseID: "d"})
		client.BaseURL = srv.URL
		_, err := client.Query(context.Background(), "SELECT 1")
		srv.Close()
		if (err == nil) != c.read || errors.Is(err, ErrUnreadable) != c.unreadable {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Nothing is read past the limit, so a connection that stalls there holds nobody up.
func TestAnswerStallsAfterTheLimit(t *testing.T) {
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"x":"` + strings.Repeat("x", 16<<20-21)))
		w.(http.Flusher).Flush()
		<-done
	}))
	defer srv.Close()
	defer close(done)
	client := New(Config{Token: "t", AccountID: "a", DatabaseID: "d"})
	client.BaseURL = srv.URL
	answer := make(chan error, 1)
	go func() {
		_, err := client.Query(context.Background(), "SELECT 1")
		answer <- err
	}()
	select {
	case err := <-answer:
		if !errors.Is(err, ErrUnreadable) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second): // the client itself gives up after 30
		t.Fatal("it waits for more")
	}
}
