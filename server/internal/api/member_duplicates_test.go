package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

const (
	duplicatesPath = "/api/people/duplicates"
	dismissPath    = duplicatesPath + "/dismiss"
)

func (e *testEnv) savePerson(p cloudflare.Person) {
	e.t.Helper()
	if err := e.db.Write(context.Background(), func(q *store.Queries) error { return q.SaveMember(context.Background(), p) }); err != nil {
		e.t.Fatal(err)
	}
}

// notSame is the answer for the pair at i in a list.
func notSame(r reply, i int) map[string]any {
	return map[string]any{
		"personIds":   []string{r.str("items", i, "people", 0, "id"), r.str("items", i, "people", 1, "id")},
		"fingerprint": r.str("items", i, "fingerprint"),
	}
}

func TestDuplicatesListShowsOnlyTheDirectory(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	secret := "private-demographics"
	e.savePerson(cloudflare.Person{ID: "m-2", FirstName: "Theo", LastName: "Fake", UWEmail: strp("theo@uw.example"), PersonalEmail: strp(" Theo@mail.example "), JoinDate: "2026-02-01", Demographics: &secret})
	e.savePerson(cloudflare.Person{ID: "m-1", FirstName: "Theodora", LastName: "Fake", PreferredName: strp("Theo"), UWEmail: strp("dora@uw.example"), PersonalEmail: strp("theo@mail.example"), JoinDate: "2026-03-01", Demographics: &secret})
	r := e.mustOK(e.get(duplicatesPath, e.officer()))
	if r.num("total") != 1 || r.str("items", 0, "reason") != "email" || r.str("items", 0, "field") != "personal" {
		t.Fatalf("list %s", r.Raw)
	}
	for i, want := range []string{`map[email:Theo@mail.example id:m-2 isOwner:false joinDate:2026-02-01 kind:member name:Theo Fake preferredName:<nil> title:<nil>]`, `map[email:theo@mail.example id:m-1 isOwner:false joinDate:2026-03-01 kind:member name:Theodora Fake preferredName:Theo title:<nil>]`} {
		if got := fmt.Sprint(r.at("items", 0, "people", i)); got != want {
			t.Errorf("person %d: %s, want %s", i, got, want)
		}
	}
	if strings.Contains(string(r.Raw), secret) || strings.Contains(string(r.Raw), "emographics") {
		t.Errorf("demographics in %s", r.Raw)
	}
	// The agents' list of questions stays as it was.
	if reviews := e.mustOK(e.get("/api/people/reviews", e.officer())); strings.Contains(string(reviews.Raw), "m-1") || len(reviews.list("matches"))+len(reviews.list("holds")) != 0 {
		t.Errorf("reviews %s", reviews.Raw)
	}

	// A record that is being removed isn't shown, to anyone.
	e.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('m-1','removing',1,2,'{}')`)
	for _, who := range []actor{e.officer(), e.owner()} {
		if r := e.mustOK(e.get(duplicatesPath, who)); r.num("total") != 0 || strings.Contains(string(r.Raw), "Theo") {
			t.Errorf("during a removal: %s", r.Raw)
		}
	}
}

func TestDuplicatesArePagedInOrder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i := range 12 {
		for _, half := range []string{"a", "b"} {
			e.member(fmt.Sprintf("m-%02d-%s", i, half), fmt.Sprintf("Name%c", 'A'+i), "Pair", fmt.Sprintf("%s%d@uw.example", half, i))
		}
	}
	seen := []string{}
	for offset := 0; offset < 15; offset += 5 {
		r := e.mustOK(e.get(fmt.Sprintf("%s?limit=5&offset=%d", duplicatesPath, offset), e.officer()))
		if r.num("total") != 12 || r.num("offset") != int64(offset) || r.num("limit") != 5 {
			t.Fatalf("page %d: %s", offset, r.Raw)
		}
		for i := range r.list("items") {
			seen = append(seen, r.str("items", i, "people", 0, "id"))
		}
	}
	for i, id := range seen {
		if id != fmt.Sprintf("m-%02d-a", i) {
			t.Fatalf("order %v", seen)
		}
	}
	if len(seen) != 12 || len(e.mustOK(e.get(duplicatesPath, e.officer())).list("items")) != 10 {
		t.Errorf("%d pairs over the pages", len(seen))
	}
	if r := e.mustOK(e.get(duplicatesPath+"?offset=500", e.officer())); len(r.list("items")) != 0 || r.num("total") != 12 {
		t.Errorf("past the end: %s", r.Raw)
	}
	expectStatus(t, "too many at once", e.get(duplicatesPath+"?limit=101", e.officer()), 400)
}

func TestDuplicatesWhoMaySeeAndAnswer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.member("m-1", "Imogen", "Testerly", "imogen@uw.example")
	e.member("m-2", "Imogen", "Testerly", "i.testerly@uw.example")
	answer := notSame(e.mustOK(e.get(duplicatesPath, e.officer())), 0)
	expectStatus(t, "anonymous list", e.get(duplicatesPath, anon), 401)
	expectStatus(t, "anonymous answer", e.post(dismissPath, answer, anon), 401)
	refused(t, "a plain officer", e.post(dismissPath, answer, e.officer()), "edit_officers")
	for label, body := range map[string]map[string]any{
		"one ID":         with(answer, "personIds", []string{"m-1"}),
		"three IDs":      with(answer, "personIds", []string{"m-1", "m-2", "m-3"}),
		"no fingerprint": {"personIds": []string{"m-1", "m-2"}},
	} {
		expectStatus(t, label, e.post(dismissPath, body, e.director()), 400)
	}

	// An agent gets neither, whatever its officer may do, and no tool leads here.
	for _, tool := range mcpTools {
		if strings.HasPrefix(tool.Path, duplicatesPath) {
			t.Errorf("MCP tool %s reaches %s", tool.Name, tool.Path)
		}
	}
	u, err := e.db.Read().UserByID(context.Background(), "user-leadership")
	if err != nil {
		t.Fatal(err)
	}
	for path, method := range map[string]string{duplicatesPath: http.MethodGet, dismissPath: http.MethodPost, duplicatesPath + "/undo": http.MethodPost} {
		ctx := context.WithValue(context.Background(), agentPrincipalKey{}, principal{user: u, agentID: "grant-1"})
		req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(`{"personIds":["m-1","m-2"],"fingerprint":"f","answerId":"a"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.srv.inner.ServeHTTP(rec, req)
		if rec.Code != 403 || strings.Contains(rec.Body.String(), "Imogen") {
			t.Errorf("%s as an agent: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if n := e.scalar(`SELECT count(*) FROM duplicate_dismissals`); n != int64(0) {
		t.Errorf("%v answers were saved", n)
	}
}

func TestDuplicateDismissChecksThePairAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.member("m-1", "Imogen", "Testerly", "imogen@uw.example")
	e.member("m-2", "Imogen", "Testerly", "i.testerly@uw.example")
	e.member("m-3", "Casey", "Other", "casey@uw.example")
	old := notSame(e.mustOK(e.get(duplicatesPath, e.director())), 0)
	stale := func(label string, body map[string]any) {
		t.Helper()
		expectStatus(t, label, e.post(dismissPath, body, e.director()), 409)
	}
	stale("not a pair", with(old, "personIds", []string{"m-1", "m-3"}))
	stale("one of them twice", with(old, "personIds", []string{"m-1", "m-1"}))
	stale("nobody", with(old, "personIds", []string{"m-1", "nobody"}))

	// The same two for the same reason, but one record says something else by now.
	e.member("m-2", "Imogen", "Testerly", "imogen.t@uw.example")
	stale("a changed address", old)
	// A stronger reason since.
	e.member("m-2", "Imogen", "Testerly", "IMOGEN@uw.example")
	stale("a stronger reason", old)
	// No reason any more, and then a removal.
	e.member("m-2", "Someone", "Else", "else@uw.example")
	stale("no reason", old)
	e.member("m-2", "Imogen", "Testerly", "i.testerly@uw.example")
	e.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('m-2','removing',1,2,'{}')`)
	stale("during a removal", old)
	e.exec(`DELETE FROM member_status`)
	if n := e.scalar(`SELECT count(*) FROM duplicate_dismissals`); n != int64(0) {
		t.Fatalf("%v answers were saved", n)
	}

	// As it was shown, with the IDs in either order.
	e.mustOK(e.post(dismissPath, with(old, "personIds", []string{"m-2", "m-1"}), e.director()))
	stale("answered already", old)
	if got := e.scalar(`SELECT pair||' '||a_id||' '||b_id||' '||reason||' '||decided_by FROM duplicate_dismissals`); got != "members m-1 m-2 name user-director" {
		t.Errorf("saved %v", got)
	}
	if got := e.scalar(`SELECT group_concat(entity_id||' '||coalesce(before_json,'')||after_json) FROM audit_log WHERE action='member.duplicate_dismissed'`); got != `m-1 {"otherId":"m-2","reason":"name"}` {
		t.Errorf("audit log: %v", got)
	}
	e.member("m-2", "Imogen", "Testerly", "imogen@uw.example")
	if r := e.mustOK(e.get(duplicatesPath, e.officer())); r.num("total") != 1 || r.str("items", 0, "reason") != "uw_email" {
		t.Errorf("a stronger reason lists them again: %s", r.Raw)
	}
}

// An answered pair is filed in the audit log under one of the two and names the other. Deleting
// either one leaves neither the answer nor what the entries say.
func TestDeleteErasesDuplicateAnswers(t *testing.T) {
	t.Parallel()
	for _, gone := range []string{"m-plain", "m-twin"} {
		t.Run(gone, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			d1 := connectD1(t, e, newFakeD1(t))
			if _, err := d1.db.Exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-twin','plain.two@uw.example','Plain','O''Member','2026-01-04',1),('m-third','plain.three@uw.example','Plain','O''Member','2026-01-05',1)`); err != nil {
				t.Fatal(err)
			}
			syncMembers(t, e)
			seen := e.preview(gone).str("fingerprint")
			for range 3 { // plain and twin, plain and third, twin and third
				e.mustOK(e.post(dismissPath, notSame(e.mustOK(e.get(duplicatesPath, e.owner())), 0), e.owner()))
			}
			body := map[string]any{"confirmName": "Plain O'Member"}
			expectStatus(t, "a list from before the answers", e.approve(gone, body, seen, e.owner()), 409)
			e.mustOK(e.deleteMember(gone, body, e.owner()))
			if n := e.scalar(`SELECT count(*) FROM duplicate_dismissals`); n != int64(1) {
				t.Errorf("%v answers are left, want the one about the other two", n)
			}
			log := e.mustOK(e.get("/api/admin/audit?limit=100", e.owner()))
			told, blank := 0, 0
			for i := range log.list("items") {
				if log.str("items", i, "action") != "member.duplicate_dismissed" {
					continue
				}
				after := fmt.Sprint(log.at("items", i, "after"))
				if strings.Contains(after, "otherId") {
					told++
				} else {
					blank++
				}
				if strings.Contains(after, gone) {
					t.Errorf("the log still pairs %s: %s", gone, after)
				}
			}
			if told != 1 || blank != 2 {
				t.Errorf("%d entries tell and %d are blank: %s", told, blank, log.Raw)
			}
		})
	}
}

// Eleven records share an address, and two of them a name. The name lists those two, for their
// strongest reason, and an answer holds when the group gets small enough to make pairs, or too big.
func TestDuplicateReasonIgnoresGroupSize(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i := range 10 {
		e.member(fmt.Sprintf("m-%02d", i), fmt.Sprintf("Name%c", 'A'+max(i, 1)), "Pair", "team@uw.example")
	}
	e.member("m-10", "Eleventh", "Pair", "team@uw.example")
	list := func(when string, total int64) reply {
		t.Helper()
		r := e.mustOK(e.get(duplicatesPath, e.director()))
		if r.num("total") != total {
			t.Fatalf("%s: %d pairs, want %d: %s", when, r.num("total"), total, r.Raw)
		}
		return r
	}
	r := list("eleven", 1)
	if r.str("items", 0, "reason") != "uw_email" || r.str("items", 0, "people", 0, "id") != "m-00" || r.str("items", 0, "people", 1, "id") != "m-01" || len(r.list("crowded")) != 1 {
		t.Fatalf("eleven: %s", r.Raw)
	}
	e.mustOK(e.post(dismissPath, notSame(r, 0), e.director()))
	list("answered", 0)
	e.member("m-10", "Eleventh", "Pair", "eleventh@uw.example")
	list("ten, without the answered pair", 44)
	e.member("m-10", "Eleventh", "Pair", "team@uw.example")
	list("eleven again", 0)
}

func TestUndoDuplicateAnswer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const undoPath = duplicatesPath + "/undo"
	e.member("m-1", "Imogen", "Testerly", "imogen@uw.example")
	e.member("m-2", "Imogen", "Testerly", "i.testerly@uw.example")
	e.member("m-3", "Imogen", "Testerly", "third@uw.example")
	total := func(when string, want int64) reply {
		t.Helper()
		r := e.mustOK(e.get(duplicatesPath, e.director()))
		if r.num("total") != want {
			t.Fatalf("%s: %s", when, r.Raw)
		}
		return r
	}
	answer := func(r reply) map[string]any {
		t.Helper()
		return map[string]any{"answerId": e.mustOK(e.post(dismissPath, notSame(r, 0), e.director())).str("answerId")}
	}
	first := answer(total("three pairs", 3))
	answer(total("one answered", 2))
	expectStatus(t, "anonymous", e.post(undoPath, first, anon), 401)
	refused(t, "a plain officer", e.post(undoPath, first, e.officer()), "edit_officers")
	expectStatus(t, "no answer", e.post(undoPath, map[string]any{}, e.director()), 400)
	expectStatus(t, "an unknown answer", e.post(undoPath, map[string]any{"answerId": "nope"}, e.director()), 409)
	total("two answered", 1)
	e.mustOK(e.post(undoPath, first, e.owner())) // another officer may
	r := total("only that one is back", 2)
	if r.str("items", 0, "people", 0, "id") != "m-1" || r.str("items", 0, "people", 1, "id") != "m-2" {
		t.Fatalf("another pair is back: %s", r.Raw)
	}
	expectStatus(t, "twice", e.post(undoPath, first, e.director()), 409)
	if got := e.scalar(`SELECT entity_id||' '||after_json||' '||actor_user_id FROM audit_log WHERE action='member.duplicate_dismissal_undone'`); got != `m-1 {"otherId":"m-2","reason":"name"} user-leadership` {
		t.Errorf("audit log: %v", got)
	}

	// Answered again: the old Undo is for an answer that is gone.
	again := answer(r)
	expectStatus(t, "an Undo from before", e.post(undoPath, first, e.director()), 409)
	// And again for a stronger reason: the one in between can't be taken out from under it.
	e.member("m-2", "Imogen", "Testerly", "IMOGEN@uw.example")
	strong := answer(total("a stronger reason", 2))
	expectStatus(t, "an Undo of the weaker answer", e.post(undoPath, again, e.director()), 409)
	e.mustOK(e.post(undoPath, strong, e.director()))
	total("the stronger reason asks again", 2)
	e.member("m-2", "Imogen", "Testerly", "i.testerly@uw.example")
	total("the weaker answer stands", 1)
}
