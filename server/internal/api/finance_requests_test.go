package api

import (
	"bytes"
	"fmt"
	"io/fs"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"officerdashboard/internal/files"
)

func (e *testEnv) budgetVersion(year int, who actor) string {
	e.t.Helper()
	return e.mustOK(e.get(fmt.Sprintf("/api/finance/budgets?fiscalYear=%d", year), who)).str("version")
}

// 05-finance-002: with a fund chosen, an all-funds line keeps its own figures, outside the
// fund's totals, while the fund's spending still counts in full.
func TestSummaryKeepsAllFundsBudgetsOutsideAFundsTotals(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d := e.director()
	e.mustOK(e.do("PUT", "/api/finance/budgets", map[string]any{"fiscalYear": 2027, "version": e.budgetVersion(2027, d), "lines": []any{
		map[string]any{"accountId": "acct-5100", "fundId": nil, "amountCents": 50_000},
		map[string]any{"accountId": "acct-5200", "fundId": "fund-general", "amountCents": 7_000},
	}}, d))
	whole := e.mustOK(e.get("/api/finance/summary?fiscalYear=2027", d))
	if whole.num("totals", "budgetCents") != 57_000 || len(whole.list("allFunds")) != 0 {
		t.Errorf("no filter: budget %d, allFunds %v", whole.num("totals", "budgetCents"), whole.at("allFunds"))
	}
	general := e.mustOK(e.get("/api/finance/summary?fiscalYear=2027&fundId=fund-general", d))
	if got := general.num("totals", "budgetCents"); got != 7_000 {
		t.Errorf("General's budget = %d, want its own 7000", got)
	}
	if len(general.list("allFunds")) != 1 || general.str("allFunds", 0, "account", "id") != "acct-5100" || general.num("allFunds", 0, "budgetCents") != 50_000 {
		t.Errorf("allFunds %v", general.at("allFunds"))
	}
	var spent int64
	for _, f := range []string{"fund-general", "fund-buildspace", "fund-buildher"} {
		spent += e.mustOK(e.get("/api/finance/summary?fiscalYear=2027&fundId="+f, d)).num("totals", "spentCents")
	}
	if want := whole.num("totals", "spentCents"); spent != want {
		t.Errorf("the funds' spending adds up to %d, want %d", spent, want)
	}
}

// 05-finance-012: a save made from an older copy of the year's budget, or from none, is refused.
func TestBudgetSaveRefusesAnOlderCopy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, b := e.director(), e.owner()
	save := func(who actor, version string, cents int) reply {
		return e.do("PUT", "/api/finance/budgets", map[string]any{"fiscalYear": 2027, "version": version, "lines": []any{
			map[string]any{"accountId": "acct-5100", "fundId": nil, "amountCents": cents},
		}}, who)
	}
	opened := e.budgetVersion(2027, a)
	if opened == "" {
		t.Error("no version to save from")
	}
	if one := e.mustOK(e.get("/api/finance/budgets?fiscalYear=2027&fundId=fund-general", a)).str("version"); one != opened {
		t.Errorf("version %q with a fund filter, want the whole year's %q", one, opened)
	}
	first := e.mustOK(save(b, opened, 100))
	late := save(a, opened, 200)
	if late.Status != 409 || !strings.Contains(late.str("error", "message"), "budget changed") {
		t.Errorf("late save → %d %s", late.Status, late.Raw)
	}
	unseen := map[string]any{"fiscalYear": 2027, "lines": []any{}}
	blind := e.do("PUT", "/api/finance/budgets", unseen, a)
	if blind.Status != 400 || !strings.Contains(blind.str("error", "message"), "send its version") {
		t.Errorf("save without a version → %d %s", blind.Status, blind.Raw)
	}
	_, tokens := connectAgent(t, e, "user-director", "Budget agent")
	agent := tokens.str("access_token")
	if text, isErr := toolCall(e, agent, "set_budgets", map[string]any{"body": unseen}); !isErr || !strings.Contains(text, "send its version") {
		t.Errorf("agent save without a version → %v %s", isErr, text)
	}
	stale := map[string]any{"fiscalYear": 2027, "version": opened, "lines": []any{}}
	if text, isErr := toolCall(e, agent, "set_budgets", map[string]any{"body": stale}); !isErr || !strings.Contains(text, "budget changed") {
		t.Errorf("agent save of an older copy → %v %s", isErr, text)
	}
	if got := e.scalar(`SELECT group_concat(amount_cents) FROM budgets WHERE fiscal_year = 2027`); got != "100" {
		t.Errorf("stored lines %v, want the first save's", got)
	}
	// The answer to a save is the next copy to save from.
	e.mustOK(save(b, first.str("version"), 300))
	// An empty year has a version too.
	empty := e.budgetVersion(2030, a)
	if empty == "" || empty == opened {
		t.Errorf("empty year's version %q", empty)
	}
	next := map[string]any{"fiscalYear": 2030, "lines": []any{map[string]any{"accountId": "acct-5100", "fundId": nil, "amountCents": 400}}}
	expectStatus(t, "first budget of a year without a version", e.do("PUT", "/api/finance/budgets", next, a), 400)
	if n := e.scalar(`SELECT count(*) FROM budgets WHERE fiscal_year = 2030`); n != int64(0) {
		t.Errorf("%v lines stored without a version", n)
	}
	next["version"] = empty
	if made := e.mustOK(e.do("PUT", "/api/finance/budgets", next, a)); len(made.list("lines")) != 1 || made.num("lines", 0, "amountCents") != 400 {
		t.Errorf("first budget of a year: %s", made.Raw)
	}
}

// 05-finance-013: only a missing row is a 404; a failing database is a logged 500.
func TestDatabaseErrorsAreNotAnsweredAsMissingRecords(t *testing.T) {
	t.Parallel()
	const form = "%PDF-1.4\nTest"
	receipt := formBody{files: []formFile{{"file", "r.pdf", "application/pdf", form}}}
	setup := func(t *testing.T) (e *testEnv, id, job, file, token string) {
		e = newEnv(t)
		token = e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "agent", "scopes": []string{"agent:jobs"}}, e.director())).str("plaintext")
		id = e.mustOK(e.post("/api/requests", with(purchase, "submit", true), e.officer())).str("request", "id")
		file = e.mustOK(e.do("POST", "/api/requests/"+id+"/attachments", receipt, e.officer())).str("attachment", "id")
		e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, e.director()))
		job = findJob(e.get("/api/agent/jobs", bearer(token)), id)
		return
	}
	// A value the store cannot scan stands in for any failing read.
	const badRequest = `UPDATE purchase_requests SET created_at = 'broken'`
	const badJob = `UPDATE fulfillment_jobs SET created_at = 'broken'`
	for _, c := range []struct {
		name, breakIt string
		call          func(e *testEnv, id, job, file, token string) reply
	}{
		{"detail", badRequest, func(e *testEnv, id, _, _, _ string) reply { return e.get("/api/requests/"+id, e.officer()) }},
		{"update", badRequest, func(e *testEnv, id, _, _, _ string) reply {
			return e.do("PATCH", "/api/requests/"+id, map[string]any{"title": "x"}, e.officer())
		}},
		{"delete", badRequest, func(e *testEnv, id, _, _, _ string) reply {
			return e.do("DELETE", "/api/requests/"+id, nil, e.officer())
		}},
		{"attach", badRequest, func(e *testEnv, id, _, _, _ string) reply {
			return e.do("POST", "/api/requests/"+id+"/attachments", receipt, e.officer())
		}},
		{"transition", badRequest, func(e *testEnv, id, _, _, _ string) reply {
			return e.post("/api/requests/"+id+"/transition", map[string]any{"to": "fulfilling"}, e.director())
		}},
		{"download", `UPDATE attachments SET created_at = 'broken'`, func(e *testEnv, _, _, file, _ string) reply {
			return e.get("/api/attachments/"+file, e.officer())
		}},
		{"download, request", badRequest, func(e *testEnv, _, _, file, _ string) reply {
			return e.get("/api/attachments/"+file, e.as("user-marcus"))
		}},
		{"claim, job", badJob, func(e *testEnv, _, job, _, token string) reply {
			return e.post("/api/agent/jobs/"+job+"/claim", nil, bearer(token))
		}},
		{"claim, request", badRequest, func(e *testEnv, _, job, _, token string) reply {
			return e.post("/api/agent/jobs/"+job+"/claim", nil, bearer(token))
		}},
		{"complete, job", badJob, func(e *testEnv, _, job, _, token string) reply {
			return e.post("/api/agent/jobs/"+job+"/complete", map[string]any{"outcome": "failed", "error": "x"}, bearer(token))
		}},
		{"complete, request", badRequest, func(e *testEnv, _, job, _, token string) reply {
			return e.post("/api/agent/jobs/"+job+"/complete", map[string]any{"outcome": "failed", "error": "x"}, bearer(token))
		}},
		{"period", `UPDATE fiscal_periods SET closed_at = 'broken' WHERE id = 'period-2026-10'`, func(e *testEnv, _, _, _, _ string) reply {
			return e.post("/api/finance/periods/period-2026-10/close", map[string]any{"to": "closed"}, e.director())
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, id, job, file, token := setup(t)
			e.exec(c.breakIt)
			expectStatus(t, "broken row", c.call(e, id, job, file, token), 500)
		})
	}
	e, _, _, _, token := setup(t)
	expectStatus(t, "unknown request", e.get("/api/requests/nope", e.officer()), 404)
	expectStatus(t, "unknown job", e.post("/api/agent/jobs/nope/claim", nil, bearer(token)), 404)
	expectStatus(t, "unknown file", e.get("/api/attachments/nope", e.officer()), 404)
	expectStatus(t, "unknown event", e.post("/api/requests", with(purchase, "eventId", "nope"), e.officer()), 404)
	expectStatus(t, "unknown period", e.post("/api/finance/periods/nope/close", map[string]any{"to": "closed"}, e.director()), 404)
}

// 05-finance-015: a job stores no hand-built copy of its request.
func TestApprovalStoresNoInvalidJobPayload(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/requests", with(purchase, "submit", true, "vendor", "Caf\u007f & Co"), e.officer())).str("request", "id")
	e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, e.director()))
	if ok := e.scalar(`SELECT payload_json IS NULL OR json_valid(payload_json) FROM fulfillment_jobs WHERE request_id = ?`, id); ok != int64(1) {
		t.Errorf("payload is not JSON: %v", e.scalar(`SELECT payload_json FROM fulfillment_jobs WHERE request_id = ?`, id))
	}
}

// 05-finance-016: the before and after images of one audit entry use the same keys.
func TestFinanceAuditBeforeImagesUseTheAPIsKeys(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d := e.director()
	e.mustOK(e.do("PUT", "/api/finance/budgets", map[string]any{"fiscalYear": 2027, "version": e.budgetVersion(2027, d), "lines": []any{}}, d))
	if n := e.scalar(`SELECT json_array_length(before_json, '$.lines') FROM audit_log WHERE action = 'budget.replaced'`); n != int64(10) {
		t.Errorf("before lines %v, want the 10 seeded ones", n)
	}
	if v := e.scalar(`SELECT json_extract(before_json, '$.lines[0].accountId') FROM audit_log WHERE action = 'budget.replaced'`); v == nil || v == "" {
		t.Errorf("before line has no accountId: %v", e.scalar(`SELECT before_json FROM audit_log WHERE action = 'budget.replaced'`))
	}
	e.exec(`INSERT INTO fiscal_periods(id,fiscal_year,name,start_date,end_date,status) VALUES('p-old',2020,'January 2020','2020-01-01','2020-01-31','open')`)
	e.mustOK(e.post("/api/finance/periods/p-old/close", map[string]any{"to": "closed"}, d))
	if got := e.scalar(`SELECT coalesce(json_extract(before_json, '$.name'),'-') || '|' || coalesce(json_extract(before_json, '$.status'),'-') || '|' || coalesce(json_extract(before_json, '$.endDate'),'-') FROM audit_log WHERE action = 'fiscal_period.closed'`); got != "January 2020|open|2020-01-31" {
		t.Errorf("period before image %v", got)
	}
	closed := e.clock.UnixMilli()
	e.mustOK(e.post("/api/finance/periods/p-old/close", map[string]any{"to": "locked"}, d))
	if by, at := e.scalar(`SELECT json_extract(before_json, '$.closedBy') FROM audit_log WHERE action = 'fiscal_period.locked'`), e.scalar(`SELECT json_extract(before_json, '$.closedAt') FROM audit_log WHERE action = 'fiscal_period.locked'`); by != "user-director" || at != closed {
		t.Errorf("locked period was closed by %v at %v, want user-director at %d", by, at, closed)
	}
}

// 05-finance-018: the evening of June 30 in Washington is still last fiscal year, although
// it is July 1 in UTC.
func TestHomeAveragesStartTheFiscalYearInPacificTime(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "luma", "scopes": []string{"ingest:luma"}}, e.director())).str("plaintext")
	add := func(id, at string) {
		e.mustOK(e.post("/api/ingest/luma", map[string]any{
			"event":  map[string]any{"lumaId": id, "name": id, "startsAt": at},
			"guests": []any{map[string]any{"email": "guest@example.org", "checkedInAt": at}},
		}, bearer(token)))
	}
	rate := func() any { return e.mustOK(e.get("/api/overview", e.officer())).at("kpis", "avgCheckInRate") }
	before := rate()
	add("june-30-evening", "2026-07-01T02:00:00Z")
	if got := rate(); got != before {
		t.Errorf("June 30, 7 pm Pacific moved this year's average from %v to %v", before, got)
	}
	add("july-1", "2026-07-01T07:00:00Z")
	if got := rate(); got == before {
		t.Errorf("midnight on July 1 Pacific is not in this year's average (%v)", got)
	}
}

// 10-home-V002: best and low are the whole fiscal year's, as the average is, not the listed events'.
func TestHomeBestAndLowCoverTheFiscalYear(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "luma", "scopes": []string{"ingest:luma"}}, e.director())).str("plaintext")
	add := func(name, at string, registered int) { // one of them checked in
		guests := []any{map[string]any{"email": "g0@example.org", "checkedInAt": at}}
		for i := 1; i < registered; i++ {
			guests = append(guests, map[string]any{"email": fmt.Sprintf("g%d@example.org", i)})
		}
		e.mustOK(e.post("/api/ingest/luma", map[string]any{"event": map[string]any{"lumaId": name, "name": name, "startsAt": at}, "guests": guests}, bearer(token)))
	}
	add("last year", "2026-06-15T18:00:00Z", 40)
	add("best", "2026-07-02T18:00:00Z", 1)
	add("lowest", "2026-07-03T18:00:00Z", 30)
	for i := range 11 {
		add(fmt.Sprintf("later %d", i), fmt.Sprintf("2026-08-%02dT18:00:00Z", i+1), 2)
	}
	r := e.mustOK(e.get("/api/overview", e.officer()))
	for i := range r.list("recentEvents") {
		if name := r.str("recentEvents", i, "name"); name == "best" || name == "lowest" {
			t.Fatalf("%s is among the listed events", name)
		}
	}
	best, low, avg := r.at("kpis", "bestCheckIn", "rate").(float64), r.at("kpis", "lowCheckIn", "rate").(float64), r.at("kpis", "avgCheckInRate").(float64)
	if r.str("kpis", "bestCheckIn", "name") != "best" || best != 1 || r.str("kpis", "lowCheckIn", "name") != "lowest" || low != 1.0/30 || avg < low || avg > best {
		t.Error(string(r.Raw))
	}
	e.exec(`UPDATE event_guests SET checked_in_at = NULL`)
	r = e.mustOK(e.get("/api/overview", e.officer()))
	if b, l := r.at("kpis", "bestCheckIn"), r.at("kpis", "lowCheckIn"); b != nil || l != nil {
		t.Errorf("without check-ins: best %v, low %v", b, l)
	}
}

// 10-home-002: a long calendar neither hides the soonest events nor pushes out the past ones.
func TestHomeListsTheNextEventsAndThePastOnes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i := 1; i <= 11; i++ {
		status := "published"
		if i == 1 {
			status = "draft"
		}
		e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": fmt.Sprintf("Nov %d", i), "startsAt": fmt.Sprintf("2026-11-%02dT18:00:00-08:00", i), "status": status}, e.director()))
	}
	r := e.mustOK(e.get("/api/overview", e.officer()))
	var got []string
	for i := range r.list("recentEvents") {
		got = append(got, r.str("recentEvents", i, "name"))
	}
	want := "Nov 5, Nov 4, Nov 3, Nov 2, Founder Fireside, BuildHer: Intro to Web Apps, Buildspace + Launchpad Demo Night, Resume Workshop, Fall Kickoff"
	if strings.Join(got, ", ") != want {
		t.Errorf("recent events %q, want %q", strings.Join(got, ", "), want)
	}
}

// 03-events-024: Home counts a tentative event until its last day ends, as the Events page does.
func TestHomeCountsTentativeEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	count := func() int64 { return e.mustOK(e.get("/api/overview", e.officer())).num("kpis", "upcomingEvents") }
	base := count()
	for _, c := range []struct {
		to, status string
		want       int64
	}{{"2026-10-30", "published", 0}, {"2026-10-31", "published", 1}, {"2026-12-05", "published", 2}, {"2026-12-05", "draft", 2}, {"2026-12-05", "cancelled", 2}} {
		e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Tentative", "startsAt": nil, "tentativeFrom": "2026-10-29", "tentativeTo": c.to, "status": c.status}, e.director()))
		if got := count() - base; got != c.want {
			t.Errorf("after a %s event tentative until %s: %d more upcoming, want %d", c.status, c.to, got, c.want)
		}
	}
}

// 10-home-V001: an event that did not happen, or whose check-ins are unknown, is not a 0%.
func TestHomeAveragesLeaveOutUnknownRates(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	token := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "luma", "scopes": []string{"ingest:luma"}}, e.director())).str("plaintext")
	overview := func() reply { return e.mustOK(e.get("/api/overview", e.officer())) }
	before := overview()
	for i, name := range []string{"no check-ins", "draft", "cancelled"} {
		at := fmt.Sprintf("2026-10-%dT18:00:00Z", 25+i)
		guests := []any{map[string]any{"email": "a@example.org"}, map[string]any{"email": "b@example.org"}}
		if name != "no check-ins" {
			guests[0] = map[string]any{"email": "a@example.org", "checkedInAt": at}
		}
		e.mustOK(e.post("/api/ingest/luma", map[string]any{"event": map[string]any{"lumaId": name, "name": name, "startsAt": at}, "guests": guests}, bearer(token)))
	}
	e.exec(`UPDATE events SET status = name WHERE name IN ('draft', 'cancelled')`)
	after := overview()
	for _, kpi := range []string{"avgCheckInRate", "avgReflectionRate"} {
		if got, want := after.at("kpis", kpi), before.at("kpis", kpi); got != want {
			t.Errorf("%s moved from %v to %v", kpi, want, got)
		}
	}
	// The chart and the best and lowest event on Home are drawn from the listed rates.
	for i := range after.list("recentEvents") {
		name, rate := after.str("recentEvents", i, "name"), after.at("recentEvents", i, "metrics", "checkInRate")
		if (name == "no check-ins" || name == "draft" || name == "cancelled") && rate != nil {
			t.Errorf("%s is listed with a check-in rate of %v", name, rate)
		}
	}
}

// 17-security-006: an attachment is stored with the uploader's authority at commit.
func TestAttachmentUsesTheUploadersAuthorityAtCommit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		who    string
		change func(e *testEnv)
		want   int
	}{
		{"approver demoted", "user-director", demoteDirector, 403},
		{"approver, database error", "user-director", func(e *testEnv) { e.exec(`DROP TABLE team_permissions`) }, 500},
		{"approver deactivated", "user-director", func(e *testEnv) { e.exec(`UPDATE users SET active=0 WHERE id='user-director'`) }, 403},
		{"requester deactivated", "user-priya", func(e *testEnv) { e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`) }, 403},
		{"requester", "user-priya", func(*testEnv) {}, 200},
		{"approver", "user-director", func(*testEnv) {}, 200},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			e := newEnv(t, func(cfg *Config) { cfg.Files = files.Local{Root: root} })
			id := e.mustOK(e.post("/api/requests", with(purchase, "submit", true), e.officer())).str("request", "id")

			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			h := textproto.MIMEHeader{}
			h.Set("Content-Disposition", `form-data; name="file"; filename="r.pdf"`)
			h.Set("Content-Type", "application/pdf")
			p, _ := mw.CreatePart(h)
			fmt.Fprint(p, "%PDF-1.4\nTest")
			_ = mw.Close()
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			req := httptest.NewRequest("POST", "http://localhost:8090/api/requests/"+id+"/attachments", &gatedReadCloser{data: body.Bytes(), entered: entered, release: release})
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.AddCookie(e.login(c.who))
			rec := httptest.NewRecorder()
			go func() { defer close(done); e.h.ServeHTTP(rec, req) }()
			select {
			case <-entered:
			case <-time.After(10 * time.Second):
				t.Fatal("the upload was never read")
			}
			c.change(e) // while the file is on its way
			close(release)
			<-done

			if rec.Code != c.want {
				t.Errorf("status %d, want %d (%s)", rec.Code, c.want, rec.Body)
			}
			stored := 0
			_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					stored++
				}
				return nil
			})
			rows := e.scalar(`SELECT count(*) FROM attachments WHERE request_id = ?`, id)
			if ok := c.want == 200; (rows == int64(1)) != ok || (stored > 0) != ok {
				t.Errorf("%v rows and %d files after a %d", rows, stored, rec.Code)
			}
		})
	}
}

// 05-finance-V005: every receipt of a settled request is linked to its expense entry, also one
// left out of the settlement or added after it. Quotes are not.
func TestLateReceiptsLinkToTheSettlementEntry(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/requests", with(purchase, "submit", true), e.officer())).str("request", "id")
	e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, e.director()))
	var sent []string
	for i := 0; i < 22; i++ {
		kind, file := "receipt", fmt.Sprintf("file-%d", i)
		if i == 0 {
			kind = "quote"
		}
		if i > 1 { // the page sends the last 20 receipts
			sent = append(sent, file)
		}
		e.exec(fmt.Sprintf(`INSERT INTO attachments(id,request_id,kind,filename,mime_type,size_bytes,storage,storage_key,uploaded_by) VALUES('%s','%s','%s','f.pdf','application/pdf',9,'local','%s','user-priya')`, file, id, kind, file))
	}
	linked := func(kind string) any {
		return e.scalar(`SELECT count(*) FROM attachments WHERE request_id = ? AND kind = ? AND journal_entry_id = (SELECT id FROM journal_entries WHERE settlement_key = request_id)`, id, kind)
	}
	e.mustOK(e.post("/api/requests/"+id+"/transition", map[string]any{"to": "fulfilling"}, e.director()))
	e.mustOK(e.post("/api/requests/"+id+"/transition", map[string]any{"to": "fulfilled", "actualTotalCents": 9_500, "attachmentIds": sent}, e.director()))
	if n := linked("receipt"); n != int64(21) {
		t.Errorf("%v receipts linked at settlement, want all 21", n)
	}
	for _, kind := range []string{"receipt", "quote"} {
		e.mustOK(e.do("POST", "/api/requests/"+id+"/attachments", formBody{fields: map[string]string{"kind": kind}, files: []formFile{{"file", "late.pdf", "application/pdf", "%PDF-1.4\nTest"}}}, e.officer()))
	}
	if receipts, quotes := linked("receipt"), linked("quote"); receipts != int64(22) || quotes != int64(0) {
		t.Errorf("after a late receipt and quote: %v receipts and %v quotes linked, want 22 and 0", receipts, quotes)
	}
}

// 05-finance-021: a draft you can't open answers as a missing request does, whatever you try.
func TestADraftYouCannotOpenAnswersLikeAMissingRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/requests", purchase, e.officer())).str("request", "id")
	other, director := e.as("user-ava"), e.director()
	file := formBody{files: []formFile{{"file", "r.pdf", "application/pdf", "%PDF-1.4\nTest"}}}
	for _, c := range []struct {
		method, path string
		body         any
		director     int // may read the draft, but only add files to it
	}{
		{"GET", "", nil, 200},
		{"PATCH", "", map[string]any{"title": "x"}, 403},
		{"DELETE", "", nil, 403},
		{"POST", "/submit", nil, 403},
		{"POST", "/attachments", file, 200},
	} {
		what := c.method + " " + c.path
		hidden, missing := e.do(c.method, "/api/requests/"+id+c.path, c.body, other), e.do(c.method, "/api/requests/nope"+c.path, c.body, other)
		if hidden.Status != 404 || string(hidden.Raw) != string(missing.Raw) {
			t.Errorf("%s: %d %s, want the 404 of a missing request: %s", what, hidden.Status, hidden.Raw, missing.Raw)
		}
		expectStatus(t, what+" as an approver", e.do(c.method, "/api/requests/"+id+c.path, c.body, director), c.director)
	}
	link := "/api/attachments/" + e.mustOK(e.do("POST", "/api/requests/"+id+"/attachments", file, e.officer())).str("attachment", "id")
	hidden, missing := e.get(link, other), e.get("/api/attachments/nope", other)
	if hidden.Status != 404 || string(hidden.Raw) != string(missing.Raw) {
		t.Errorf("a draft's file: %d %s, want the 404 of a missing one: %s", hidden.Status, hidden.Raw, missing.Raw)
	}
	expectStatus(t, "the requester opens a draft's file", e.get(link, e.officer()), 200)
	expectStatus(t, "an approver opens a draft's file", e.get(link, director), 200)
	e.mustOK(e.post("/api/requests/"+id+"/submit", nil, e.officer()))
	expectStatus(t, "another officer opens a submitted request's file", e.get(link, other), 403)
	expectStatus(t, "another officer edits a submitted request", e.do("PATCH", "/api/requests/"+id, map[string]any{"title": "x"}, other), 403)
}

// 05-finance-020: an edit answers with the time it stored.
func TestAnEditReturnsTheTimeItStored(t *testing.T) {
	t.Parallel()
	var ticks atomic.Int64
	e := newEnv(t, func(cfg *Config) {
		now := cfg.Now
		cfg.Now = func() time.Time { return now().Add(time.Duration(ticks.Add(1)) * time.Millisecond) }
	})
	id := e.mustOK(e.post("/api/requests", purchase, e.officer())).str("request", "id")
	got := e.mustOK(e.do("PATCH", "/api/requests/"+id, map[string]any{"title": "Edited"}, e.officer())).str("request", "updatedAt")
	if stored := isoMs(e.scalar(`SELECT updated_at FROM purchase_requests WHERE id = ?`, id).(int64)); got != stored {
		t.Errorf("answered %s, stored %s", got, stored)
	}
}

// 05-finance-026: the engine's own refusal reaches the caller as a 409, when settling and when paying out.
func TestPostingOutsideAnOpenPeriodIsAConflict(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/requests", with(purchase, "submit", true, "type", "reimbursement"), e.officer())).str("request", "id")
	e.mustOK(e.post("/api/requests/"+id+"/approve", map[string]any{}, e.director()))
	open := e.clock
	for _, to := range []string{"reimbursed", "closed"} {
		body := map[string]any{"to": to}
		if to == "reimbursed" {
			body["actualTotalCents"] = 9_500
		}
		e.clock = open.AddDate(20, 0, 0)
		refused := e.post("/api/requests/"+id+"/transition", body, e.director())
		if refused.Status != 409 || refused.str("error", "message") != "entry requires an open period" {
			t.Errorf("%s with no open period: %d %s", to, refused.Status, refused.Raw)
		}
		e.clock = open
		e.mustOK(e.post("/api/requests/"+id+"/transition", body, e.director()))
	}
}

// 05-finance-040: one line per account and fund, and an all-funds line stands alone, in any order.
func TestBudgetRefusesOverlappingLines(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d := e.director()
	line := func(account string, fund any) any {
		return map[string]any{"accountId": account, "fundId": fund, "amountCents": 100}
	}
	general, buildher, all := line("acct-5100", "fund-general"), line("acct-5100", "fund-buildher"), line("acct-5100", nil)
	for _, c := range []struct {
		name  string
		lines []any
		want  int
	}{
		{"same fund twice", []any{general, buildher, general}, 400},
		{"all funds twice", []any{all, all}, 400},
		{"all funds, then a fund", []any{all, general}, 400},
		{"a fund, then all funds", []any{general, all}, 400},
		{"two funds, and all funds of another account", []any{general, buildher, line("acct-5200", nil)}, 200},
	} {
		expectStatus(t, c.name, e.do("PUT", "/api/finance/budgets", map[string]any{"fiscalYear": 2027, "version": e.budgetVersion(2027, d), "lines": c.lines}, d), c.want)
	}
}
