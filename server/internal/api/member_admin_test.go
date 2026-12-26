package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mattn/go-sqlite3"

	"officerdashboard/internal/accesssync/accessfake"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// fakeD1 plays the D1 query endpoint over a real SQLite database with the membership site's
// tables, so the statements the dashboard sends are run, not matched.
type fakeD1 struct {
	*httptest.Server
	t  *testing.T
	db *sql.DB
	// mu is held while a request is served. A test needs it to change a field after a request that
	// nothing answered; an answer already orders the two.
	mu sync.Mutex
	// refuse answers a statement containing this text with HTTP 400 and reason, as D1 does.
	refuse, reason string
	// refused counts those.
	refused int
	// lose runs a request containing this text and then drops the connection without an answer.
	lose string
	// atomic undoes a batch that fails half way, as D1 says it does. Without it what ran before the
	// failed statement stays: the API doesn't promise it, so most tests take the harsher case.
	atomic bool
	// deaf drops every request unanswered and unrun.
	deaf bool
	// clock is what D1 thinks the time is.
	clock func() time.Time
	// seen is every statement that arrived.
	seen []string
	// tally is a table that only counts, so no undo puts it back; dump leaves it out.
	tally string
}

func newFakeD1(t *testing.T) *fakeD1 {
	t.Helper()
	f := emptyD1(t)
	for _, stmt := range []string{
		`CREATE TABLE People(person_id TEXT PRIMARY KEY, uw_email TEXT UNIQUE, first_name TEXT NOT NULL, last_name TEXT NOT NULL, preferred_name TEXT, major TEXT, grad_year TEXT, pronouns TEXT, demographics TEXT, cs_email TEXT, join_date TEXT NOT NULL, campus TEXT, personal_email TEXT, agreed_to_membership_agreement INTEGER NOT NULL, has_been_cseed_officer INTEGER NOT NULL DEFAULT 0, site_only TEXT)`,
		`CREATE TABLE Membership_submissions(submission_id TEXT PRIMARY KEY, person_id TEXT NOT NULL REFERENCES People(person_id), payload_json TEXT NOT NULL, received_at TEXT NOT NULL)`,
		`INSERT INTO People VALUES
 ('m-priya','priya@uw.example','Priya','Member','Pri','Design','2027',NULL,'private','priya@cs.example','2026-01-02','Seattle','priya@home.example',1,0,'kept'),
 ('m-plain','plain@uw.example','Plain','O''Member',NULL,NULL,NULL,NULL,NULL,NULL,'2026-01-03',NULL,NULL,1,0,NULL)`,
		`INSERT INTO Membership_submissions VALUES('s1','m-priya','{"q":"why?"}','2026-01-02'),('s2','m-priya','{}','2026-02-02'),('s3','m-plain','{}','2026-01-03')`,
	} {
		f.exec(stmt)
	}
	return f
}

// emptyD1 has no tables yet.
func emptyD1(t *testing.T) *fakeD1 {
	t.Helper()
	f := &fakeD1{t: t, clock: time.Now}
	f.db = sql.OpenDB(d1Connector{f, "file:" + t.TempDir() + "/d1.db?_foreign_keys=on"})
	t.Cleanup(func() { f.db.Close() })
	f.db.SetMaxOpenConns(1)
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeD1) serve(w http.ResponseWriter, r *http.Request) {
	var body struct {
		cloudflare.Statement
		Batch []cloudflare.Statement `json:"batch"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	statements := body.Batch
	if statements == nil {
		statements = []cloudflare.Statement{body.Statement}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	lose := f.deaf
	atomic := f.atomic && len(statements) > 1 && !f.deaf
	if atomic {
		f.exec("BEGIN")
	}
	results := []any{}
	for _, s := range statements {
		f.seen = append(f.seen, s.SQL)
		if f.deaf {
			break
		}
		for _, p := range s.Params {
			if _, ok := p.(string); !ok {
				f.t.Errorf("D1 params are strings, got %T in %s", p, s.SQL)
			}
		}
		lose = lose || f.lose != "" && strings.Contains(s.SQL, f.lose)
		rows, err := f.run(s)
		if f.refuse != "" && strings.Contains(s.SQL, f.refuse) {
			f.refused++
			err = errString(f.reason)
		}
		if err != nil {
			if atomic {
				f.exec("ROLLBACK")
			}
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "result": nil, "errors": []any{map[string]any{"code": 7500, "message": d1Message(err)}}})
			return
		}
		results = append(results, map[string]any{"success": true, "results": rows})
	}
	if atomic {
		f.exec("COMMIT")
	}
	if lose {
		panic(http.ErrAbortHandler)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": results, "errors": []any{}})
}

// d1Message is how D1 words an error: it says when a rule or a trigger's RAISE stopped a statement.
func d1Message(err error) string {
	if e, ok := errors.AsType[sqlite3.Error](err); ok && e.Code == sqlite3.ErrConstraint {
		return err.Error() + ": SQLITE_CONSTRAINT"
	}
	return err.Error()
}

type errString string

func (e errString) Error() string { return string(e) }

// run executes one statement. The database enforces foreign keys and runs triggers, as D1 does.
func (f *fakeD1) run(s cloudflare.Statement) ([]any, error) {
	if f.refuse != "" && strings.Contains(s.SQL, f.refuse) {
		f.refused++
		return nil, nil
	}
	rows, err := f.db.Query(s.SQL, s.Params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []any{}
	for rows.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := map[string]any{}
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				vals[i] = string(b)
			}
			row[c] = vals[i]
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (f *fakeD1) count(q string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(q, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *fakeD1) person(id string) int {
	return f.count(`SELECT count(*) FROM People WHERE person_id=?`, id)
}
func (f *fakeD1) submissions(id string) int {
	return f.count(`SELECT count(*) FROM Membership_submissions WHERE person_id=?`, id)
}

// withD1 connects an environment to a fake D1 and runs the member sync once.
func withD1(t *testing.T, e *testEnv) *fakeD1 {
	t.Helper()
	return connectD1(t, e, newFakeD1(t))
}

func connectD1(t *testing.T, e *testEnv, f *fakeD1) *fakeD1 {
	t.Helper()
	client := cloudflare.New(cloudflare.Config{Token: "secret", AccountID: "a", DatabaseID: "d"})
	client.BaseURL = f.URL
	e.srv.cfg.Cloudflare = &cfsync.Service{Client: client, DB: e.db, Now: func() time.Time { return e.clock }}
	syncMembers(t, e)
	return f
}

// syncMembers is the nightly sync's member half (the fake has no analytics, so Run reports those).
func syncMembers(t *testing.T, e *testEnv) {
	t.Helper()
	synced := `SELECT count(*) FROM audit_log WHERE action='members.synced'`
	before := e.scalar(synced).(int64)
	runErr := e.srv.cfg.Cloudflare.Run(context.Background(), nil)
	if _, msg, err := e.db.Read().SyncStatus(context.Background(), "members"); err != nil || msg != "" || e.scalar(synced) != before+1 {
		t.Fatalf("member sync: %q %v; %v", msg, err, runErr)
	}
}

func listed(r reply) string {
	ids := []string{}
	for i := range r.list("items") {
		ids = append(ids, r.str("items", i, "person_id"))
	}
	return strings.Join(ids, ",")
}

// grant gives user-marcus's team a permission for one test.
func grant(t *testing.T, e *testEnv, permissions ...auth.Permission) actor {
	t.Helper()
	ctx := context.Background()
	if err := e.db.Write(ctx, func(q *store.Queries) error {
		for _, p := range permissions {
			if err := q.SetTeamPermission(ctx, "team-operations", p, true); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return e.as("user-marcus")
}

// Remove, in one request: the D1 rows are gone, the linked officer account is off and the Access
// change is queued. Undo puts all of it back, and the sync never resurrects them in between.
func TestMemberRemoveAndUndoWithAccessSync(t *testing.T) {
	t.Parallel()
	s := newSyncEnv(t)
	owner := s.owner()
	d1 := withD1(t, s.testEnv)
	s.mustOK(s.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "owner@example.org"}, owner))
	for id, email := range map[string]string{"user-priya": "priya@uw.example", "user-ava": "ava@example.org", "user-riley": "riley@example.org", "user-marcus": "marcus@example.org"} {
		s.mustOK(s.do("PATCH", "/api/admin/users/"+id, map[string]any{"schoolEmail": email}, owner))
	}
	s.pass()
	s.mustOK(s.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": s.mustOK(s.get("/api/admin/access-sync", owner)).str("held", "fingerprint")}, owner))
	s.pass()
	if !strings.Contains(strings.Join(s.fake.Emails(), ","), "priya@uw.example") {
		t.Fatalf("setup: group = %v", s.fake.Emails())
	}
	priya := s.officer()
	before := s.scalar(`SELECT generation FROM access_sync_state`).(int64)

	r := s.mustOK(s.post("/api/members/m-priya/remove", map[string]any{}, owner))
	if r.str("removal", "state") != "removed" || r.str("removal", "access", "state") != "queued" {
		t.Fatalf("remove: %s", r.Raw)
	}
	if got := r.str("removal", "undoUntil"); got != isoMs(s.clock.Add(30*24*time.Hour).UnixMilli()) {
		t.Errorf("undoUntil = %s", got)
	}
	if strings.Contains(string(r.Raw), "private") {
		t.Error("demographics leaked")
	}
	if d1.person("m-priya") != 0 || d1.submissions("m-priya") != 0 {
		t.Fatal("D1 still has the member")
	}
	if d1.person("m-plain") != 1 || d1.submissions("m-plain") != 1 {
		t.Fatal("another member was deleted from D1")
	}
	if s.scalar(`SELECT generation FROM access_sync_state`).(int64) == before {
		t.Fatal("no Access change is queued")
	}
	expectStatus(t, "their session", s.get("/api/me", priya), 401)
	if s.scalar(`SELECT count(*) FROM members_mirror WHERE person_id='m-priya'`) != int64(0) || s.scalar(`SELECT count(*) FROM members_submissions_mirror WHERE person_id='m-priya'`) != int64(0) {
		t.Fatal("still in the local directory")
	}

	s.pass()
	if strings.Contains(strings.Join(s.fake.Emails(), ","), "priya@uw.example") {
		t.Fatalf("still in the Access group: %v", s.fake.Emails())
	}
	detail := s.mustOK(s.get("/api/members/m-priya", owner))
	if detail.str("removal", "access", "state") != "removed" || detail.str("removal", "removedBy") == "" || detail.str("member", "first_name") != "Priya" {
		t.Fatalf("removed member's detail: %s", detail.Raw)
	}

	// Someone adds the same record to D1 again: the nightly sync leaves it out.
	if _, err := d1.db.Exec(`INSERT INTO People(person_id,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-priya','Priya','Member','2026-01-02',1)`); err != nil {
		t.Fatal(err)
	}
	syncMembers(t, s.testEnv)
	if got := listed(s.mustOK(s.get("/api/members?officer=no", owner))); got != "m-plain" {
		t.Fatalf("after the sync the directory lists %q", got)
	}
	if _, err := d1.db.Exec(`DELETE FROM People WHERE person_id='m-priya'`); err != nil {
		t.Fatal(err)
	}

	r = s.mustOK(s.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if r.str("member", "preferred_name") != "Pri" || strings.Contains(string(r.Raw), "private") {
		t.Fatalf("restore: %s", r.Raw)
	}
	// Column for column, including one the dashboard doesn't know and the private one.
	if d1.count(`SELECT count(*) FROM People WHERE person_id='m-priya' AND site_only='kept' AND demographics='private' AND pronouns IS NULL AND agreed_to_membership_agreement=1 AND uw_email='priya@uw.example'`) != 1 {
		t.Fatal("the D1 row was not restored as it was")
	}
	if d1.count(`SELECT count(*) FROM Membership_submissions WHERE person_id='m-priya' AND payload_json IN ('{"q":"why?"}','{}')`) != 2 {
		t.Fatal("the submissions were not restored")
	}
	if s.scalar(`SELECT active FROM users WHERE id='user-priya'`) != int64(1) {
		t.Fatal("the officer account is still off")
	}
	if s.scalar(`SELECT count(*) FROM members_submissions_mirror WHERE person_id='m-priya'`) != int64(2) || s.scalar(`SELECT count(*) FROM member_status`) != int64(0) {
		t.Fatal("local state not restored")
	}
	s.pass()
	if !strings.Contains(strings.Join(s.fake.Emails(), ","), "priya@uw.example") {
		t.Fatalf("Access not given back: %v", s.fake.Emails())
	}
	syncMembers(t, s.testEnv)
	if got := listed(s.mustOK(s.get("/api/members", owner))); got != "m-plain,m-priya" {
		t.Fatalf("directory after Undo and a sync: %q", got)
	}
	for _, action := range []string{"member.remove_requested", "member.removed", "member.restore_requested", "member.restored"} {
		if s.scalar(`SELECT count(*) FROM audit_log WHERE entity_id='m-priya' AND actor_user_id='user-leadership' AND action=?`, action) != int64(1) {
			t.Errorf("%s not audited", action)
		}
	}
	if s.scalar(`SELECT count(*) FROM audit_log WHERE entity_id='m-priya' AND action LIKE 'member.re%' AND coalesce(after_json,'') LIKE '%uw.example%'`) != int64(0) {
		t.Error("the private snapshot was copied into the audit log")
	}
}

// A removal the Access sync's guards will hold says so at once, and the drawer keeps saying it.
func TestMemberRemoveHeldForApproval(t *testing.T) {
	t.Parallel()
	s := newSyncEnv(t)
	owner := s.owner()
	withD1(t, s.testEnv)
	s.mustOK(s.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "owner@example.org"}, owner))
	for id, email := range map[string]string{"user-priya": "priya@uw.example", "user-ava": "ava@example.org", "user-riley": "riley@example.org", "user-marcus": "marcus@example.org"} {
		s.mustOK(s.do("PATCH", "/api/admin/users/"+id, map[string]any{"schoolEmail": email}, owner))
	}
	s.pass()
	s.mustOK(s.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": s.mustOK(s.get("/api/admin/access-sync", owner)).str("held", "fingerprint")}, owner))
	s.pass()
	// Someone edits the group by hand: every removal now waits for approval.
	s.fake.SetGroup(strings.Replace(string(s.fake.Group()), `"name":"`, `"name":"Edited `, 1))
	r := s.mustOK(s.post("/api/members/m-priya/remove", map[string]any{}, owner))
	if r.str("removal", "access", "state") != "held" {
		t.Fatalf("remove: %s", r.Raw)
	}
	s.pass()
	if got := s.mustOK(s.get("/api/members/m-priya", owner)).str("removal", "access", "state"); got != "held" {
		t.Fatalf("after the pass: %s", got)
	}
}

func TestMemberRemovePermissionsAndLinkedAccounts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	e.exec(`UPDATE users SET school_email='priya@uw.example' WHERE id='user-priya'`)
	routes := []struct{ method, path string }{{"POST", "/api/members/m-plain/remove"}, {"POST", "/api/members/m-plain/restore"}, {"POST", "/api/members/m-plain/delete"}}
	body := map[string]any{"confirmName": "Plain O'Member"}
	for _, r := range routes {
		expectStatus(t, "anonymous "+r.path, e.do(r.method, r.path, body, anon), 401)
		refused(t, "officer "+r.path, e.do(r.method, r.path, body, e.officer()), "edit_officers")
	}
	editor := grant(t, e, auth.EditOfficers)
	// A linked officer account needs Deactivate accounts too, checked before D1 is written.
	refused(t, "linked account", e.post("/api/members/m-priya/remove", map[string]any{}, editor), "deactivate_accounts")
	refused(t, "linked account, delete", e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, editor), "deactivate_accounts")
	if d1.person("m-priya") != 1 || e.scalar(`SELECT count(*) FROM member_status`) != int64(0) {
		t.Fatal("a refused removal changed something")
	}
	r := e.mustOK(e.post("/api/members/m-plain/remove", map[string]any{}, editor))
	if r.str("removal", "access", "state") != "none" || r.str("removal", "access", "message") != "No Cloudflare access to revoke." {
		t.Fatalf("a member with no account: %s", r.Raw)
	}
	expectStatus(t, "removed twice", e.post("/api/members/m-plain/remove", map[string]any{}, editor), 409)
	e.mustOK(e.post("/api/members/m-plain/restore", map[string]any{}, editor))
	expectStatus(t, "restored twice", e.post("/api/members/m-plain/restore", map[string]any{}, editor), 409)
	expectStatus(t, "unknown", e.post("/api/members/nobody/remove", map[string]any{}, editor), 404)

	// An owner's account needs an owner, even with both permissions, and the last owner stays.
	e.exec(`UPDATE users SET school_email='owner@uw.example' WHERE id='user-leadership'`)
	if _, err := d1.db.Exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-owner','owner@uw.example','The','Owner','2026-01-04',1)`); err != nil {
		t.Fatal(err)
	}
	syncMembers(t, e)
	both := grant(t, e, auth.DeactivateAccounts)
	refused(t, "owner's account", e.post("/api/members/m-owner/remove", map[string]any{}, both), "owner")
	if r := e.post("/api/members/m-owner/remove", map[string]any{}, e.owner()); r.Status != 409 || !strings.Contains(r.str("error", "message"), "last owner") {
		t.Fatalf("last owner: %d %s", r.Status, r.Raw)
	}
	if d1.person("m-owner") != 1 {
		t.Fatal("the last owner was deleted from D1")
	}
	// With a second owner it works, and Undo (an owner's to do) gives the ownership back.
	e.exec(`UPDATE users SET is_owner=1, role='leadership' WHERE id='user-ava'`)
	e.mustOK(e.post("/api/members/m-owner/remove", map[string]any{}, e.as("user-ava")))
	if e.scalar(`SELECT active+is_owner FROM users WHERE id='user-leadership'`) != int64(0) {
		t.Fatal("the owner's account is still on")
	}
	refused(t, "undo an owner", e.post("/api/members/m-owner/restore", map[string]any{}, both), "owner")
	e.mustOK(e.post("/api/members/m-owner/restore", map[string]any{}, e.as("user-ava")))
	if e.scalar(`SELECT active+is_owner FROM users WHERE id='user-leadership'`) != int64(2) {
		t.Fatal("ownership not restored")
	}
}

// Removing a duplicate record of someone keeps their account: their other record still has the email.
func TestMemberRemoveDuplicateKeepsTheAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	e.exec(`UPDATE users SET school_email='priya@uw.example' WHERE id='user-priya'`)
	if _, err := d1.db.Exec(`INSERT INTO People(person_id,personal_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-priya-2','Priya@UW.example','Priya','Again','2026-03-01',1)`); err != nil {
		t.Fatal(err)
	}
	syncMembers(t, e)
	e.exec(`INSERT INTO event_guests(id,event_id,email,name) SELECT 'g-dup',id,'priya@uw.example','Priya' FROM events LIMIT 1`)
	e.mustOK(e.deleteMember("m-priya-2", map[string]any{"confirmName": "Priya Again"}, e.owner()))
	if e.scalar(`SELECT active FROM users WHERE id='user-priya'`) != int64(1) {
		t.Fatal("removing a duplicate record turned the account off")
	}
	if e.scalar(`SELECT email FROM event_guests WHERE id='g-dup'`) != "priya@uw.example" {
		t.Fatal("the other record's attendance was anonymised")
	}
}

// D1 decides: refused means nothing is known to have changed, and the officer reads why; an answer that was lost is
// settled by reading the rows back.
func TestMemberRemoveWhenD1Fails(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	owner := e.owner()
	e.exec(`UPDATE users SET school_email='priya@uw.example' WHERE id='user-priya'`)
	unchanged := func(label string) {
		t.Helper()
		if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 2 {
			t.Fatalf("%s: D1 changed (%d, %d)", label, d1.person("m-priya"), d1.submissions("m-priya"))
		}
		if e.scalar(`SELECT count(*) FROM member_status`) != int64(0) || e.scalar(`SELECT active FROM users WHERE id='user-priya'`) != int64(1) || e.scalar(`SELECT count(*) FROM members_mirror WHERE person_id='m-priya'`) != int64(1) {
			t.Fatalf("%s: local state changed: %s; account %v, listed %v", label, savedCopies(e), e.scalar(`SELECT active FROM users WHERE id='user-priya'`), e.scalar(`SELECT count(*) FROM members_mirror WHERE person_id='m-priya'`))
		}
	}
	// Refused after the submissions were already deleted: they are put back.
	d1.refuse, d1.reason = "DELETE FROM People", "D1 is read-only"
	for _, action := range []string{"remove", "delete"} {
		r := e.act("m-priya", action, map[string]any{"confirmName": "Priya Member"}, owner)
		if r.Status != 502 || !strings.Contains(r.str("error", "message"), "Nothing is known to have changed") || !strings.Contains(r.str("error", "message"), "D1 is read-only") {
			t.Fatalf("%s refused: %d %s", action, r.Status, r.Raw)
		}
		if e.scalar(`SELECT state FROM member_status WHERE person_id='m-priya'`) != "removing" {
			t.Fatalf("%s: %s", action, savedCopies(e))
		}
		e.clock = e.clock.Add(16 * time.Minute)
		e.srv.MemberUpkeep(t.Context())
		unchanged(action)
		if e.scalar(`SELECT count(*) FROM audit_log WHERE entity_id='m-priya' AND action=?`, "member."+action+"_failed") != int64(1) {
			t.Errorf("%s failure not audited", action)
		}
	}
	d1.refuse = ""
	// D1 can't be reached at all.
	d1.deaf = true
	expectStatus(t, "unreachable", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
	d1.mu.Lock()
	d1.deaf = false
	d1.mu.Unlock()
	unchanged("unreachable")

	// The delete ran but its answer was lost: the read-back confirms it.
	d1.lose = "DELETE FROM People"
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	d1.lose = ""
	if d1.person("m-priya") != 0 || e.scalar(`SELECT active FROM users WHERE id='user-priya'`) != int64(0) {
		t.Fatal("a confirmed removal was not finished")
	}

	// Undo refused: someone signed up with the same email since.
	if _, err := d1.db.Exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-new','priya@uw.example','New','Person','2026-10-01',1)`); err != nil {
		t.Fatal(err)
	}
	r := e.post("/api/members/m-priya/restore", map[string]any{}, owner)
	if r.Status != 409 || !strings.Contains(r.str("error", "message"), "New Person") {
		t.Fatalf("undo refused: %d %s", r.Status, r.Raw)
	}
	if e.scalar(`SELECT state FROM member_status WHERE person_id='m-priya'`) != "removed" || e.scalar(`SELECT active FROM users WHERE id='user-priya'`) != int64(0) {
		t.Fatal("a refused Undo changed local state")
	}
	if _, err := d1.db.Exec(`DELETE FROM People WHERE person_id='m-new'`); err != nil {
		t.Fatal(err)
	}
	// Undo ran but its answer was lost.
	d1.lose = "INSERT INTO People"
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	d1.lose = ""
	// The removal's answer was lost too, so the copy stays until nothing can run late.
	if e.scalar(`SELECT state FROM member_status WHERE person_id='m-priya'`) != "restored" {
		t.Fatal("the copy was dropped")
	}
	e.clock = e.clock.Add(16 * time.Minute)
	syncMembers(t, e)
	unchanged("restored")
}

// With no answer and no read-back, the record is kept as unconfirmed, and removing again or
// undoing it settles it.
func TestMemberRemoveUnconfirmedCanBeFinished(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	owner := e.owner()
	// What a crash right after D1 committed leaves behind.
	rec, err := e.srv.cfg.Cloudflare.Client.ReadMember(context.Background(), "m-priya")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(rec)
	e.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('m-priya','removing',?,?,?)`, e.clock.UnixMilli(), e.clock.Add(time.Hour).UnixMilli(), string(raw))
	if _, err := e.srv.cfg.Cloudflare.Client.DeleteMember(context.Background(), "m-priya"); err != nil {
		t.Fatal(err)
	}
	syncMembers(t, e)
	r := e.mustOK(e.get("/api/members?removed=yes", owner))
	if listed(r) != "m-priya" || r.str("removals", 0, "state") != "removing" {
		t.Fatalf("unconfirmed removal: %s", r.Raw)
	}
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 2 {
		t.Fatal("undone, but the record didn't come back")
	}
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.person("m-priya") != 1 || d1.submissions("m-priya") != 2 {
		t.Fatal("the record was lost")
	}
}

func TestRemovedMembersList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	owner, officer := e.owner(), e.officer()
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	if got := listed(e.mustOK(e.get("/api/members", officer))); got != "m-plain" {
		t.Fatalf("directory: %q", got)
	}
	// The kept copy is private: no list, no record and no export for everyone else.
	refused(t, "officer lists removed", e.get("/api/members?removed=yes", officer), "edit_officers")
	expectStatus(t, "officer opens removed", e.get("/api/members/m-priya", officer), 404)
	expectStatus(t, "export", e.get("/api/members/export?removed=yes", owner), 400)
	r := e.mustOK(e.get("/api/members?removed=yes", owner))
	if listed(r) != "m-priya" || r.num("total") != 1 || len(r.list("officerRows")) != 0 || r.str("removals", 0, "personId") != "m-priya" || strings.Contains(string(r.Raw), "private") {
		t.Fatalf("removed list: %s", r.Raw)
	}
	for q, want := range map[string]string{"q=PRI": "m-priya", "q=home.example": "m-priya", "q=plain": "", "campus=Seattle": "m-priya", "campus=Bothell": "", "gradYear=2027": "m-priya", "officer=yes": "", "offset=1": ""} {
		if got := listed(e.mustOK(e.get("/api/members?removed=yes&"+q, owner))); got != want {
			t.Errorf("removed, %s: %q want %q", q, got, want)
		}
	}
	// After 30 days it can't be undone or seen, whether or not the purge has run.
	e.clock = e.clock.Add(30 * 24 * time.Hour)
	owner = e.owner()
	if got := listed(e.mustOK(e.get("/api/members?removed=yes", owner))); got != "" {
		t.Errorf("still listed after 30 days: %q", got)
	}
	expectStatus(t, "opened after 30 days", e.get("/api/members/m-priya", owner), 404)
	expectStatus(t, "undone after 30 days", e.post("/api/members/m-priya/restore", map[string]any{}, owner), 404)
}

func TestMemberDeleteErases(t *testing.T) {
	t.Parallel()
	for _, removedFirst := range []bool{false, true} {
		e := newEnv(t)
		d1 := withD1(t, e)
		owner := e.owner()
		e.exec(`UPDATE users SET school_email='priya@uw.example',access_email='priya@uw.example' WHERE id='user-priya'`)
		event := e.scalar(`SELECT id FROM events LIMIT 1`).(string)
		e.exec(`INSERT INTO event_guests(id,event_id,email,name,luma_guest_id,approval_status,checked_in_at) VALUES('g-p',?,'priya@cs.example','Priya Member','gst-1','approved',1)`, event)
		e.exec(`INSERT INTO reflections(id,event_id,email,submitted_at,rating) VALUES('r-p',?,'priya@cs.example',1,5)`, event)
		e.exec(`INSERT INTO luma_guests(event_id,guest_id,email,name,status,member_id,updated_at) VALUES(?,'gst-1','Priya@CS.example','Priya Member','approved','m-priya',1)`, event)
		metrics := string(e.mustOK(e.get("/api/events/"+event+"/metrics", owner)).Raw)
		e.mustOK(e.do("PATCH", "/api/members/m-priya", map[string]any{"major": "Math", "auditNote": "Priya asked"}, owner))
		e.mustOK(e.do("PUT", "/api/members/m-priya/potential-alum", map[string]any{"note": "keep in touch"}, owner))
		if removedFirst {
			e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		}

		for _, name := range []string{"", "priya member", "Priya"} {
			expectStatus(t, "wrong name "+name, e.deleteMember("m-priya", map[string]any{"confirmName": name}, owner), 400)
		}
		r := e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": " Priya  Member "}, owner))
		if r.str("access", "state") != "by_hand" { // an officer account, and no Access sync here
			t.Errorf("access: %s", r.Raw)
		}
		if d1.person("m-priya") != 0 || d1.submissions("m-priya") != 0 {
			t.Fatal("D1 rows left")
		}
		if e.scalar(`SELECT active FROM users WHERE id='user-priya'`) != int64(0) {
			t.Error("officer account still on")
		}
		for _, table := range []string{"members_mirror", "members_submissions_mirror", "member_status", "member_flags"} {
			if e.scalar(`SELECT count(*) FROM `+table+` WHERE person_id='m-priya'`) != int64(0) {
				t.Errorf("%s still has them", table)
			}
		}
		// Anonymised, not dropped: the event's figures don't move.
		if got := string(e.mustOK(e.get("/api/events/"+event+"/metrics", owner)).Raw); got != metrics {
			t.Errorf("event totals moved:\n%s\n%s", metrics, got)
		}
		guest := e.scalar(`SELECT email||'|'||coalesce(name,'')||'|'||coalesce(luma_guest_id,'') FROM event_guests WHERE id='g-p'`).(string)
		if !strings.HasPrefix(guest, "removed-") || !strings.HasSuffix(guest, "@removed.invalid||") {
			t.Errorf("guest row: %s", guest)
		}
		if e.scalar(`SELECT count(*) FROM reflections r JOIN event_guests g ON g.event_id=r.event_id AND g.email=r.email JOIN luma_guests l ON l.event_id=g.event_id AND l.email=g.email WHERE r.id='r-p' AND g.id='g-p' AND l.name IS NULL AND l.member_id IS NULL`) != int64(1) {
			t.Error("the survey and Luma rows were not anonymised with the guest row")
		}
		// The audit log keeps that it happened, not who they were.
		log := e.scalar(`SELECT group_concat(action||coalesce(before_json,'')||coalesce(after_json,'')) FROM audit_log WHERE entity_type='member' AND entity_id='m-priya'`).(string)
		for _, leak := range []string{"Priya", "uw.example", "Math", "keep in touch"} {
			if strings.Contains(log, leak) {
				t.Errorf("the audit log still says %q: %s", leak, log)
			}
		}
		for _, action := range []string{"member.update_requested", "member.updated", "member.potential_alum_marked", "member.delete_requested", `member.deleted{`} {
			if !strings.Contains(log, action) {
				t.Errorf("audit entry %s is gone", action)
			}
		}
		expectStatus(t, "gone", e.get("/api/members/m-priya", owner), 404)
		expectStatus(t, "deleted twice", e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner), 404)
		syncMembers(t, e)
		if got := listed(e.mustOK(e.get("/api/members", owner))); got != "m-plain" {
			t.Errorf("directory after a sync: %q", got)
		}
	}
}

func TestMemberPotentialAlum(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	path := "/api/members/m-plain/potential-alum"
	editor := grant(t, e, auth.EditOfficers)
	for _, method := range []string{"PUT", "DELETE"} {
		refused(t, "officer "+method, e.do(method, path, map[string]any{}, e.officer()), "admin")
		refused(t, "editor "+method, e.do(method, path, map[string]any{}, editor), "admin")
	}
	owner := e.owner()
	e.mustOK(e.post("/api/members/m-plain/remove", map[string]any{}, owner))
	// Admin alone is enough, and a removed member can be marked.
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		return q.SetTeamPermission(context.Background(), "team-operations", auth.EditOfficers, false)
	}); err != nil {
		t.Fatal(err)
	}
	admin := grant(t, e, auth.Admin)
	r := e.mustOK(e.do("PUT", path, map[string]any{"note": "mentor?"}, admin))
	if r.str("potentialAlum", "note") != "mentor?" || r.str("potentialAlum", "markedBy") == "" || r.str("potentialAlum", "markedAt") == "" {
		t.Fatalf("mark: %s", r.Raw)
	}
	// Marking again without a note changes nothing.
	if again := e.mustOK(e.do("PUT", path, map[string]any{}, owner)); string(again.Raw) != string(r.Raw) {
		t.Fatalf("second mark: %s", again.Raw)
	}
	list := e.mustOK(e.get("/api/members?removed=yes", admin))
	if list.str("potentialAlums", 0) != "m-plain" || listed(list) != "m-plain" {
		t.Fatalf("list: %s", list.Raw)
	}
	e.mustOK(e.post("/api/members/m-plain/restore", map[string]any{}, owner))
	syncMembers(t, e)
	if e.mustOK(e.get("/api/members/m-plain", admin)).at("potentialAlum") == nil {
		t.Fatal("the mark didn't survive Undo and a sync")
	}
	// Only admins see the mark.
	if e.mustOK(e.get("/api/members/m-plain", e.officer())).at("potentialAlum") != nil || len(e.mustOK(e.get("/api/members", e.officer())).list("potentialAlums")) != 0 {
		t.Fatal("the mark is shown to other officers")
	}
	if r := e.mustOK(e.do("DELETE", path, nil, admin)); r.at("potentialAlum") != nil {
		t.Fatalf("clear: %s", r.Raw)
	}
	e.mustOK(e.do("DELETE", path, nil, admin))
	expectStatus(t, "unknown member", e.do("PUT", "/api/members/nobody/potential-alum", map[string]any{}, admin), 404)
	for action, want := range map[string]int64{"member.potential_alum_marked": 1, "member.potential_alum_cleared": 1} {
		if got := e.scalar(`SELECT count(*) FROM audit_log WHERE entity_id='m-plain' AND action=?`, action); got != want {
			t.Errorf("%s audited %v times", action, got)
		}
	}
}

// A pending officer invite also lets its email through Cloudflare, so a removal says so.
func TestMemberRemoveNamesAPendingInvite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	owner := e.owner()
	e.mustOK(e.post("/api/invites", map[string]any{"name": "Priya Member", "discordId": "100000000000000777", "subteamIds": []string{"team-events"}, "schoolEmail": "priya@uw.example"}, owner))
	r := e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	if r.str("removal", "access", "state") != "by_hand" || !strings.Contains(r.str("removal", "access", "message"), "invite") {
		t.Fatalf("remove: %s", r.Raw)
	}
}

// While the sync is paused or backing off, a removal reads nothing from Cloudflare either.
func TestMemberRemoveMakesNoCloudflareCallWhileTheSyncMakesNone(t *testing.T) {
	t.Parallel()
	for name, quiet := range map[string]func(s *syncEnv, owner actor){
		"paused": func(s *syncEnv, owner actor) { s.mustOK(s.post("/api/admin/access-sync/pause", nil, owner)) },
		"backing off": func(s *syncEnv, _ actor) {
			s.fake.Fail(accessfake.Failure{Op: "get", Status: 503})
			s.pass()
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSyncEnv(t)
			owner := s.owner()
			withD1(t, s.testEnv)
			s.mustOK(s.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "owner@example.org"}, owner))
			s.mustOK(s.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya@uw.example"}, owner))
			s.pass()
			s.mustOK(s.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": s.mustOK(s.get("/api/admin/access-sync", owner)).str("held", "fingerprint")}, owner))
			s.pass()
			quiet(s, owner)
			s.fake.Reset()
			r := s.mustOK(s.post("/api/members/m-priya/remove", map[string]any{}, owner))
			if got := r.str("removal", "access", "message"); r.str("removal", "access", "state") != "queued" || strings.Contains(got, "paused") != (name == "paused") {
				t.Errorf("remove: %s", r.Raw)
			}
			if n := len(s.fake.Calls()); n != 0 {
				t.Errorf("%d calls to Cloudflare", n)
			}
		})
	}
}
