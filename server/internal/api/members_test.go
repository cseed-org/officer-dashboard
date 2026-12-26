package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"officerdashboard/internal/accounting"
	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMembersRolesValidationAndAudit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := newFakeD1(t)
	d1.exec(`INSERT INTO People(person_id,first_name,last_name,join_date,agreed_to_membership_agreement,has_been_cseed_officer) VALUES('p1','Ada','Lovelace','2026-01-01',1,1)`)
	connectD1(t, e, d1)
	synced := len(d1.seen)
	ctx := context.Background()
	officer, director := e.officer(), e.director()
	expectStatus(t, "anonymous", e.do("GET", "/api/members", nil, anon), 401)
	expectStatus(t, "list", e.do("GET", "/api/members?q=ada&officer=yes", nil, officer), 200)
	for _, path := range []string{"/api/members?limit=201", "/api/members?offset=-1", "/api/members?officer=maybe"} {
		expectStatus(t, path, e.do("GET", path, nil, officer), 400)
	}
	expectStatus(t, "officer write", e.do("PATCH", "/api/members/p1", map[string]any{"major": "CS", "auditNote": "Correction"}, officer), 403)
	expectStatus(t, "officer sync", e.do("POST", "/api/cloudflare/sync", nil, officer), 403)
	expectStatus(t, "officer export", e.do("GET", "/api/members/export", nil, officer), 403)
	for _, b := range []map[string]any{{"major": "CS"}, {"auditNote": "why", "uw_email": "a@example.com"}, {"auditNote": "why", "cs_email": "a@uw.example"}, {"auditNote": "why", "join_date": "2026-02-01"}, {"auditNote": "why", "has_been_cseed_officer": 0}} {
		expectStatus(t, "validation", e.do("PATCH", "/api/members/p1", b, director), 400)
	}
	if len(d1.seen) != synced {
		t.Fatal("invalid/unauthorized writes reached D1")
	}
	expectStatus(t, "director write", e.do("PATCH", "/api/members/p1", map[string]any{"major": "CS", "auditNote": "Correct major"}, director), 200)
	after, err := e.db.Read().Member(ctx, "p1")
	if err != nil || after.Major == nil || *after.Major != "CS" || after.JoinDate != "2026-01-01" || after.HasBeenOfficer != 1 {
		t.Fatalf("mirror update: %+v %v", after, err)
	}
	var n int
	_ = e.db.R.QueryRow("SELECT count(*) FROM audit_log WHERE action IN ('member.update_requested','member.updated')").Scan(&n)
	if n != 2 {
		t.Fatalf("audit rows %d", n)
	}
	if err = e.db.Write(ctx, func(q *store.Queries) error {
		return q.Exec(ctx, "UPDATE users SET role='leadership' WHERE id='user-director'")
	}); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, "leadership write", e.do("PATCH", "/api/members/p1", map[string]any{"major": "Math", "auditNote": "Correction"}, director), 200)
	expectStatus(t, "export", e.do("GET", "/api/members/export?q=Ada", nil, director), 200)
	expectStatus(t, "clear nullable", e.do("PATCH", "/api/members/p1", map[string]any{"major": nil, "auditNote": "Clear incorrect major"}, director), 200)
	cleared, err := e.db.Read().Member(ctx, "p1")
	if err != nil || cleared.Major != nil {
		t.Fatal("nullable field not cleared")
	}
	set, null := "UPDATE People SET major=? WHERE person_id=? RETURNING *", "UPDATE People SET major=NULL WHERE person_id=? RETURNING *"
	if got := d1.seen[synced:]; !slices.Equal(got, []string{set, set, null}) {
		t.Errorf("sent to D1: %q", got)
	}
}

// Only an edit of the major tidies it, and only that member's: anything else keeps what D1 has.
func TestMemberWithSeveralMajors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := newFakeD1(t)
	const stored = "Mathematics ,Art,, art"
	d1.exec(`UPDATE People SET major='` + stored + `'`)
	connectD1(t, e, d1)
	director := e.director()
	expect := func(what, id, want string) {
		t.Helper()
		if d1.count(`SELECT count(*) FROM People WHERE person_id=? AND major IS ?`, id, orNull(want)) != 1 {
			t.Errorf("%s: D1 doesn't have %q", what, want)
		}
		if got := e.mustOK(e.get("/api/members/"+id, director)).str("member", "major"); got != want {
			t.Errorf("%s: the directory has %q, want %q", what, got, want)
		}
	}
	edit := func(fields map[string]any) reply {
		fields["auditNote"] = "asked"
		return e.do("PATCH", "/api/members/m-priya", fields, director)
	}
	expect("synced", "m-priya", stored)
	e.mustOK(edit(map[string]any{"grad_year": "2028"}))
	expect("another field edited", "m-priya", stored)
	e.mustOK(edit(map[string]any{"major": stored, "campus": "Bothell"}))
	expect("sent back as it was", "m-priya", stored)

	e.mustOK(edit(map[string]any{"major": "HCDE / Design ,Informatics,, hcde / design"}))
	expect("edited", "m-priya", "HCDE / Design, Informatics")
	expect("nobody else", "m-plain", stored)
	syncMembers(t, e)
	expect("synced again", "m-priya", "HCDE / Design, Informatics")
	expect("nobody else, synced again", "m-plain", stored)

	r := e.mustOK(e.get("/api/members/export", director))
	rows, err := csv.NewReader(bytes.NewReader(r.Raw)).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("export: %v %q", err, rows)
	}
	column := slices.Index(rows[0], "Major")
	got := map[string]string{rows[1][0]: rows[1][column], rows[2][0]: rows[2][column]}
	if want := map[string]string{"m-priya": "HCDE / Design, Informatics", "m-plain": stored}; !maps.Equal(got, want) {
		t.Errorf("the CSV's Major column: %q", got)
	}

	// 251 characters as typed, 313 with the spaces.
	long := make([]string, 63)
	for i := range long {
		long[i] = fmt.Sprintf("m%02d", i)
	}
	expectStatus(t, "too long once tidied", edit(map[string]any{"major": strings.Join(long, ",")}), 400)
	expect("refused", "m-priya", "HCDE / Design, Informatics")
	e.mustOK(edit(map[string]any{"major": " , "}))
	expect("emptied", "m-priya", "")
}

func TestMembersNotConnectedAndCSV(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	o, d := e.officer(), e.director()
	r := e.do("GET", "/api/cloudflare/widgets", nil, o)
	expectStatus(t, "widgets", r, 200)
	if r.at("widgets", 0, "connected") != false || r.at("widgets", 0, "data") != nil {
		t.Fatal("disconnected widget fabricated data")
	}
	expectStatus(t, "skip sync", e.do("POST", "/api/cloudflare/sync", nil, d), 200)
	expectStatus(t, "write disconnected", e.do("PATCH", "/api/members/p1", map[string]any{"major": "CS", "auditNote": "Correction"}, d), 503)
	for _, s := range []string{"=1+1", " +1", "-1", "@x", "\tvalue", "\rvalue"} {
		if !strings.HasPrefix(accounting.CSVCell(s), "'") {
			t.Errorf("unsafe CSV %q", s)
		}
	}
}

func TestMembersListIncludesActiveOfficersDedupedByEmail(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.db.W.ExecContext(ctx, `UPDATE users SET email='priya@uw.example' WHERE id='user-priya'`); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Write(ctx, func(q *store.Queries) error {
		return q.SaveMember(ctx, cloudflare.Person{ID: "m-priya", FirstName: "Priya", LastName: "Member", JoinDate: "2026-01-01", UWEmail: strp("PRIYA@uw.example")})
	}); err != nil {
		t.Fatal(err)
	}
	r := e.mustOK(e.get("/api/members", e.officer()))
	var body struct {
		Officers []struct {
			ID       string  `json:"id"`
			Name     string  `json:"name"`
			MemberID *string `json:"memberId"`
		} `json:"officers"`
	}
	if err := json.Unmarshal(r.Raw, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Officers) < 2 {
		t.Fatalf("expected the active team: %s", r.Raw)
	}
	var matched, unmatched int
	for _, o := range body.Officers {
		if o.ID == "user-priya" {
			if o.MemberID == nil || *o.MemberID != "m-priya" {
				t.Fatalf("priya should dedupe against the member row: %+v", o)
			}
			matched++
		} else if o.MemberID == nil {
			unmatched++
		}
	}
	if matched != 1 || unmatched == 0 {
		t.Fatalf("matched=%d unmatched=%d %s", matched, unmatched, r.Raw)
	}
	if _, err := e.db.W.ExecContext(ctx, `UPDATE users SET active=0 WHERE id='user-priya'`); err != nil {
		t.Fatal(err)
	}
	r = e.mustOK(e.get("/api/members", e.director()))
	if strings.Contains(string(r.Raw), `"id":"user-priya"`) {
		t.Fatalf("deactivated officers must not be listed: %s", r.Raw)
	}
}

func strp(s string) *string { return &s }

func TestMembersOfficerFilterAndPagingCountOfficerRows(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.db.W.ExecContext(ctx, `UPDATE users SET email='priya@uw.example' WHERE id='user-priya'`); err != nil {
		t.Fatal(err)
	}
	var active int
	if err := e.db.R.QueryRow(`SELECT count(*) FROM users WHERE active=1`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	// Priya's member row has a stale mirror flag (has_been_officer=0); 3 other members are plain.
	if err := e.db.Write(ctx, func(q *store.Queries) error {
		for i, id := range []string{"m-priya", "m-a", "m-b", "m-c"} {
			p := cloudflare.Person{ID: id, FirstName: id, LastName: "X", JoinDate: "2026-01-0" + string(rune('1'+i))}
			if id == "m-priya" {
				p.UWEmail = strp("priya@uw.example")
			}
			if err := q.SaveMember(ctx, p); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	get := func(path string) (items []any, total int, rows []any) {
		r := e.mustOK(e.get(path, e.officer()))
		return r.at("items").([]any), int(r.at("total").(float64)), r.at("officerRows").([]any)
	}
	only := active - 1 // everyone but Priya has no member row
	items, total, rows := get("/api/members?officer=yes")
	if total != 1+only || len(rows) != only || len(items) != 1 {
		t.Fatalf("yes: total=%d rows=%d items=%d", total, len(rows), len(items))
	}
	if items[0].(map[string]any)["person_id"] != "m-priya" {
		t.Fatalf("matched current officer must count as officer: %v", items)
	}
	_, total, rows = get("/api/members?officer=no")
	if total != 3 || len(rows) != 0 {
		t.Fatalf("no: total=%d rows=%d", total, len(rows))
	}
	// Combined paging: total is stable on every page and pages tile the directory exactly once.
	seen, grand := 0, 0
	for off := 0; off < 100; off += 3 {
		items, total, rows := get("/api/members?limit=3&offset=" + string(rune('0'+off/10)) + string(rune('0'+off%10)))
		if grand == 0 {
			grand = total
		}
		if total != grand {
			t.Fatalf("total changed across pages: %d vs %d", total, grand)
		}
		seen += len(items) + len(rows)
	}
	if seen != grand || grand != 4+only {
		t.Fatalf("seen=%d grand=%d want %d", seen, grand, 4+only)
	}
}

// M-076: the CSV export applies the directory's officer filter, including an active
// officer's mirrored member row whose has_been_officer flag is still 0, and holds only
// real member rows.
func TestMembersExportUsesTheDirectoryOfficerFilter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.db.W.ExecContext(ctx, `UPDATE users SET email='priya@uw.example' WHERE id='user-priya'`); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Write(ctx, func(q *store.Queries) error {
		for _, id := range []string{"m-priya", "m-plain"} {
			p := cloudflare.Person{ID: id, FirstName: id, LastName: "X", JoinDate: "2026-01-01"}
			if id == "m-priya" {
				p.UWEmail = strp("priya@uw.example")
			}
			if err := q.SaveMember(ctx, p); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	export := func(officer string) string {
		r := e.do("GET", "/api/members/export?officer="+officer, nil, e.director())
		if r.Status != 200 {
			t.Fatalf("export %d %s", r.Status, r.Raw)
		}
		return string(r.Raw)
	}
	yes, no := export("yes"), export("no")
	if !strings.Contains(yes, "m-priya") || strings.Contains(yes, "m-plain") {
		t.Errorf("officer=yes export:\n%s", yes)
	}
	if strings.Contains(no, "m-priya") || !strings.Contains(no, "m-plain") {
		t.Errorf("officer=no export:\n%s", no)
	}
	if strings.Contains(yes, "user-") {
		t.Errorf("officer-only rows leaked into the member CSV:\n%s", yes)
	}
}

// Pages of an export join up to the whole list, for an agent whose answer was cut.
func TestMembersExportPages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	if err := e.db.Write(ctx, func(q *store.Queries) error {
		for i := range 60 {
			if err := q.SaveMember(ctx, cloudflare.Person{ID: fmt.Sprintf("m-%02d", i), FirstName: "Ada", LastName: "X", JoinDate: "2026-01-01"}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, tok := connectAgent(t, e, "user-director", "Claude Code")
	export := func(args map[string]any) []string {
		t.Helper()
		text, isErr := toolCall(e, tok.str("access_token"), "export_members_csv", args)
		if isErr {
			t.Fatalf("export %v: %s", args, text)
		}
		return strings.Split(strings.TrimSuffix(text, "\r\n"), "\r\n")
	}
	var schema struct{ Properties map[string]map[string]any }
	if err := json.Unmarshal(mcpToolByName["export_members_csv"].InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	// A client may fill in a default, and would then get one page instead of every match.
	if limit := schema.Properties["limit"]; limit["maximum"] != float64(200) || limit["default"] != nil {
		t.Errorf("limit in the tool's schema: %v, want a maximum and no default", limit)
	}
	whole := export(nil)
	if len(whole) != 61 {
		t.Fatalf("whole export: %d lines, want a header and 60 members", len(whole))
	}
	first, second := export(map[string]any{"limit": 40}), export(map[string]any{"limit": 40, "offset": 40})
	if !slices.Equal(slices.Concat(first, second[1:]), whole) {
		t.Errorf("pages of %d and %d lines do not join up to the whole export", len(first), len(second))
	}
	if rest := export(map[string]any{"offset": 58}); !slices.Equal(rest[1:], whole[59:]) {
		t.Errorf("offset alone: %d lines, want a header and 2 members", len(rest))
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='members.exported' AND json_extract(after_json,'$.count') IN (60,40,20,2)`); n != int64(4) {
		t.Errorf("audited exports with their row counts: %v, want 4", n)
	}
}

// The days of "Joined today" are the club's: this sync ran at 7 pm on Nov 9 in Seattle, already Nov 10 in UTC.
func TestMemberSignupsCountClubDays(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(cfg *Config) {
		cfg.Cloudflare = &cfsync.Service{Client: cloudflare.New(cloudflare.Config{Token: "secret", AccountID: "a", DatabaseID: "d"}), DB: cfg.DB}
	})
	ctx := context.Background()
	synced := time.Date(2026, 11, 10, 3, 0, 0, 0, time.UTC).UnixMilli()
	if err := e.db.Write(ctx, func(q *store.Queries) error {
		for i, joined := range []string{
			"2026-11-09", "2026-11-10T02:00:00Z", // today
			"2026-11-09T05:00:00Z", "2026-11-03", // the evening before, and the first of 7 days
			"2026-11-03 05:00:00", "2026-10-11", // the day before that, and the first of 30 days
			"2026-10-11T05:00:00Z", "2026-11-10T04:00:00Z", "unknown", // too early, after the sync, unreadable
		} {
			if err := q.SaveMember(ctx, cloudflare.Person{ID: fmt.Sprint("m-", i), FirstName: "M", LastName: "X", JoinDate: joined}); err != nil {
				return err
			}
		}
		return q.SyncState(ctx, "members", &synced, "")
	}); err != nil {
		t.Fatal(err)
	}
	r := e.mustOK(e.get("/api/cloudflare/widgets", e.officer()))
	for key, want := range map[string]int64{"today": 2, "last7Days": 4, "last30Days": 6, "members": 9} {
		if got := r.num("widgets", 4, "data", key); got != want {
			t.Errorf("%s = %d; want %d", key, got, want)
		}
	}
}

func TestMembersMatchAnOfficerWithoutAProfile(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	if err := e.db.Write(ctx, func(q *store.Queries) error {
		if err := q.Exec(ctx, `DELETE FROM officer_profiles WHERE user_id='user-marcus'`); err != nil {
			return err
		}
		if err := q.Exec(ctx, `UPDATE users SET school_email='marcus.new@uw.example' WHERE id='user-marcus'`); err != nil {
			return err
		}
		return q.SaveMember(ctx, cloudflare.Person{ID: "m-marcus", FirstName: "Marcus", LastName: "Member", JoinDate: "2026-01-01", UWEmail: strp("Marcus.New@uw.example")})
	}); err != nil {
		t.Fatal(err)
	}
	r := e.mustOK(e.get("/api/members?officer=yes", e.officer()))
	if listed(r) != "m-marcus" || strings.Contains(fmt.Sprint(r.at("officerRows")), "user-marcus") {
		t.Errorf("listed %q beside %v", listed(r), r.at("officerRows"))
	}
	if strings.Contains(fmt.Sprint(r.at("officers")), "marcus.new@uw.example") {
		t.Errorf("shows the email before there is a profile: %v", r.at("officers"))
	}
}

// crashingWriter panics once, after the first bytes of the body are sent.
type crashingWriter struct {
	*httptest.ResponseRecorder
	crashed bool
}

func (w *crashingWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(b)
	if !w.crashed {
		w.crashed = true
		panic("boom")
	}
	return n, err
}

// A crash after the first bytes are sent adds no error JSON to the CSV.
func TestMembersExportCrashAddsNoJSON(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	req := httptest.NewRequest(http.MethodGet, "http://localhost:8090/api/members/export", nil)
	req.AddCookie(e.director().cookie)
	w := &crashingWriter{ResponseRecorder: httptest.NewRecorder()}
	e.h.ServeHTTP(w, req)
	if body := w.Body.String(); !w.crashed || w.Code != 200 || !strings.HasPrefix(body, "Person ID,") || strings.Contains(body, "Operation failed") {
		t.Fatalf("crashed %v, %d: %s", w.crashed, w.Code, body)
	}
}
