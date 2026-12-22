package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"officerdashboard/internal/accounting"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/fiscal"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

var financeReports = []string{"trial-balance", "statement-of-activities", "statement-of-financial-position", "statement-of-functional-expenses", "budget-vs-actual", "fund-balances", "form-990"}
var officerReports = map[string]bool{"budget-vs-actual": true, "fund-balances": true}

// reportData loads every report input inside one read transaction on the reader pool, so
// the ledger and the requests come from the same snapshot: a settlement committing halfway
// through can neither drop a commitment before its expense appears nor count both.
func (s *Server) reportData(ctx context.Context, asOf string) (*accounting.ReportData, error) {
	var data *accounting.ReportData
	err := s.db.ReadTx(ctx, func(q *store.Queries) error {
		var err error
		data, err = s.loadReportData(ctx, q, asOf)
		return err
	})
	return data, err
}

// afterReportLines, when set by a test, runs between the ledger and request reads.
var afterReportLines func()

// loadReportData gathers books, budgets and commitments. A past asOf reconstructs which
// requests were committed then by undoing later changes with the audit log's before-images.
func (s *Server) loadReportData(ctx context.Context, q *store.Queries, asOf string) (*accounting.ReportData, error) {
	accounts, err := q.Accounts(ctx)
	if err != nil {
		return nil, err
	}
	funds, err := q.Funds(ctx)
	if err != nil {
		return nil, err
	}
	lines, err := q.ReportLines(ctx)
	if err != nil {
		return nil, err
	}
	if afterReportLines != nil {
		afterReportLines()
	}
	budgetRows, err := q.Budgets(ctx, 0)
	if err != nil {
		return nil, err
	}
	requests, err := q.AllRequests(ctx)
	if err != nil {
		return nil, err
	}
	settled, err := q.SettlementDates(ctx)
	if err != nil {
		return nil, err
	}
	data := &accounting.ReportData{Accounts: accounts, Funds: funds, Lines: lines}
	for _, b := range budgetRows {
		data.Budgets = append(data.Budgets, accounting.Budget{AccountID: b.AccountID, FundID: b.FundID, FiscalYear: b.FiscalYear, AmountCents: b.AmountCents})
	}
	today := fiscal.PacificDate(s.now())
	// The end of the asOf day in the organisation's calendar, not in UTC.
	day, _ := time.ParseInLocation("2006-01-02", asOf, fiscal.Pacific)
	cutoff := day.AddDate(0, 0, 1).Add(-time.Millisecond)
	var history []store.AuditEntry
	if asOf < today {
		if history, err = q.AuditAfter(ctx, cutoff.UnixMilli()); err != nil {
			return nil, err
		}
	}
	thisYear, _ := fiscal.YearFor(today, fiscal.DefaultStartMonth)
	_, thisYearEnd := fiscal.YearRange(thisYear, fiscal.DefaultStartMonth)
	byRequest := commitmentHistory(history)
	for i := range requests {
		r := &requests[i]
		if asOf > thisYearEnd || !committedAt(r, byRequest[r.ID], settled[r.ID], asOf, cutoff) {
			continue
		}
		at := int64(r.CreatedAt)
		if r.SubmittedAt != nil {
			at = *r.SubmittedAt
		}
		data.Commitments = append(data.Commitments, accounting.Commitment{
			ExpenseAccountID: r.ExpenseAccountID, FundID: r.FundID, TotalCents: r.TotalCents, SubmittedDate: fiscal.PacificDate(time.UnixMilli(at)),
		})
	}
	return data, nil
}

// statusBefore is a single decoded undo step, in newest-first audit order.
type statusBefore struct {
	status string
	known  bool
}

func commitmentHistory(history []store.AuditEntry) map[string][]statusBefore {
	out := make(map[string][]statusBefore)
	for _, a := range history {
		if a.EntityType != "purchase_request" && a.EntityType != "fulfillment_job" {
			continue
		}
		var before struct {
			Status    *string `json:"status"`
			RequestID string  `json:"requestId"`
		}
		if a.BeforeJSON != nil {
			_ = json.Unmarshal([]byte(*a.BeforeJSON), &before)
		}
		var id string
		step := statusBefore{}
		if a.EntityType == "purchase_request" {
			if a.EntityID == nil {
				continue
			}
			id = *a.EntityID
			if before.Status != nil {
				step.status, step.known = *before.Status, true
			}
		} else {
			id = before.RequestID
			if id == "" {
				continue
			}
			step.status, step.known = "fulfilling", true
			if a.Action == "job.claimed" {
				step.status = "approved"
			}
		}
		out[id] = append(out[id], step)
	}
	return out
}

func committedAt(r *store.Request, history []statusBefore, settlementDate, asOf string, cutoff time.Time) bool {
	status, known := r.Status, true
	for _, step := range history {
		status, known = step.status, step.known
	}
	at := int64(r.CreatedAt)
	if r.SubmittedAt != nil {
		at = *r.SubmittedAt
	}
	if at > cutoff.UnixMilli() {
		return false
	}
	if len(history) == 0 && r.DecidedAt != nil && *r.DecidedAt > cutoff.UnixMilli() {
		return false
	}
	if settlementDate != "" && settlementDate > asOf && known && (status == "fulfilled" || status == "reimbursed" || status == "closed") {
		status = "approved"
	}
	return known && (status == "approved" || status == "fulfilling")
}

// financeParams is the resolved (fiscalYear, asOf, fundId) of a finance request.
type financeParams struct {
	FiscalYear int
	AsOf       string
	FundID     string
}

func (s *Server) resolveFinance(fiscalYear *int, asOf, fundID string) (financeParams, error) {
	today := fiscal.PacificDate(s.now())
	a := asOf
	if a == "" {
		a = today
	}
	fy := 0
	if fiscalYear != nil {
		fy = *fiscalYear
	} else {
		var err error
		if fy, err = fiscal.YearFor(a, fiscal.DefaultStartMonth); err != nil {
			return financeParams{}, badRequest(err.Error())
		}
	}
	start, end := fiscal.YearRange(fy, fiscal.DefaultStartMonth)
	// An asOf outside the fiscal year (implicit today, or an explicit one from an agent) is
	// clamped into it, so a report never mixes two years under one FY label.
	out := a
	if a < start {
		out = start
	} else if a > end {
		out = end
	}
	return financeParams{FiscalYear: fy, AsOf: out, FundID: fundID}, nil
}

// readFinanceQuery parses FinanceQuery (fiscalYear, asOf, fundId).
func (c *Ctx) readFinanceQuery(extra func(r *validate.Reader)) (financeParams, error) {
	rd := validate.FromValues(c.R.URL.Query())
	fy := rd.Int("fiscalYear", validate.I{Min: validate.Lo(2000), Max: validate.Lo(2100)})
	asOf := rd.Str("asOf", validate.S{Format: "date"})
	fund := rd.Str("fundId", validate.S{Min: 1, Max: 64})
	if extra != nil {
		extra(rd)
	}
	if rd.Issues.Any() {
		return financeParams{}, validationError(rd.Issues)
	}
	var fyp *int
	if fy.Set {
		v := int(fy.V)
		fyp = &v
	}
	return c.S.resolveFinance(fyp, asOf.V, fund.V)
}

type summaryTotals struct {
	BudgetCents    int64 `json:"budgetCents"`
	SpentCents     int64 `json:"spentCents"`
	CommittedCents int64 `json:"committedCents"`
	RemainingCents int64 `json:"remainingCents"`
}

type summaryCategory struct {
	Account        AccountBrief `json:"account"`
	BudgetCents    int64        `json:"budgetCents"`
	SpentCents     int64        `json:"spentCents"`
	CommittedCents int64        `json:"committedCents"`
	RemainingCents int64        `json:"remainingCents"`
}

type summaryFund struct {
	accounting.FundOption
	BalanceCents int64   `json:"balanceCents"`
	AwardedCents *int64  `json:"awardedCents"`
	EndDate      *string `json:"endDate"`
}

type financeSummary struct {
	FiscalYear int               `json:"fiscalYear"`
	AsOf       string            `json:"asOf"`
	Totals     summaryTotals     `json:"totals"`
	ByCategory []summaryCategory `json:"byCategory"`
	// AllFunds holds the all-funds budget lines when a fund is chosen: every fund's figures,
	// outside Totals and ByCategory. Without a fund they are part of both.
	AllFunds []summaryCategory `json:"allFunds"`
	Funds    []summaryFund     `json:"funds"`
}

func makeSummary(data *accounting.ReportData, p financeParams) (*financeSummary, error) {
	query := accounting.Query{FiscalYear: p.FiscalYear, AsOf: p.AsOf, FundID: p.FundID}
	bva, err := accounting.Make("budget-vs-actual", data, query)
	if err != nil {
		return nil, err
	}
	fb, err := accounting.Make("fund-balances", data, query)
	if err != nil {
		return nil, err
	}
	report, balances := bva.(*accounting.BudgetVsActual), fb.(*accounting.FundBalances)
	sum := &financeSummary{FiscalYear: p.FiscalYear, AsOf: p.AsOf, ByCategory: []summaryCategory{}, AllFunds: []summaryCategory{}, Funds: []summaryFund{}}
	sum.Totals = summaryTotals{BudgetCents: report.Totals.BudgetCents, SpentCents: report.Totals.ActualCents, CommittedCents: report.Totals.CommittedCents, RemainingCents: report.Totals.VarianceCents}
	groups := map[string]*summaryCategory{}
	var order []string
	for _, r := range report.Rows {
		if p.FundID != "" && r.Fund == nil {
			sum.AllFunds = append(sum.AllFunds, summaryCategory{
				Account:     AccountBrief{ID: r.Account.ID, Code: r.Account.Code, Name: r.Account.Name},
				BudgetCents: r.BudgetCents, SpentCents: r.ActualCents, CommittedCents: r.CommittedCents, RemainingCents: r.VarianceCents,
			})
			continue
		}
		g := groups[r.Account.ID]
		if g == nil {
			g = &summaryCategory{Account: AccountBrief{ID: r.Account.ID, Code: r.Account.Code, Name: r.Account.Name}}
			groups[r.Account.ID] = g
			order = append(order, r.Account.ID)
		}
		g.BudgetCents += r.BudgetCents
		g.SpentCents += r.ActualCents
		g.CommittedCents += r.CommittedCents
		g.RemainingCents += r.VarianceCents
	}
	for _, id := range order {
		sum.ByCategory = append(sum.ByCategory, *groups[id])
	}
	byID := map[string]accounting.Fund{}
	for _, f := range data.Funds {
		byID[f.ID] = f
	}
	for _, r := range balances.Rows {
		f := byID[r.Fund.ID]
		sum.Funds = append(sum.Funds, summaryFund{FundOption: r.Fund, BalanceCents: r.EndingCents, AwardedCents: f.AmountAwardedCents, EndDate: f.EndDate})
	}
	return sum, nil
}

func (c *Ctx) financeSummary() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	p, err := c.readFinanceQuery(nil)
	if err != nil {
		return err
	}
	data, err := c.S.reportData(c.Context(), p.AsOf)
	if err != nil {
		return err
	}
	sum, err := makeSummary(data, p)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, sum)
	return nil
}

func (c *Ctx) financeReport() error {
	_, err := c.officer()
	if err != nil {
		return err
	}
	var format validate.Field[string]
	p, err := c.readFinanceQuery(func(r *validate.Reader) {
		format = r.Str("format", validate.S{Enum: []string{"json", "csv"}, HasDef: true, Default: "json"})
	})
	if err != nil {
		return err
	}
	name := c.R.PathValue("report")
	known := false
	for _, n := range financeReports {
		known = known || n == name
	}
	if !known {
		iss := &validate.Issues{}
		iss.AddForm("Invalid option: expected one of " + strings.Join(financeReports, "|"))
		return validationError(iss)
	}
	if !c.has(auth.ApprovePurchases) && !officerReports[name] {
		return forbidden("This report requires permission to approve purchases")
	}
	data, err := c.S.reportData(c.Context(), p.AsOf)
	if err != nil {
		return err
	}
	report, err := accounting.Make(name, data, accounting.Query{FiscalYear: p.FiscalYear, AsOf: p.AsOf, FundID: p.FundID})
	if err != nil {
		return err
	}
	if format.V == "csv" {
		c.W.Header().Set("Content-Type", "text/csv; charset=utf-8")
		c.W.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%d.csv"`, name, p.FiscalYear))
		c.W.Header().Set("Cache-Control", "no-store")
		c.W.WriteHeader(http.StatusOK)
		_, _ = c.W.Write([]byte(accounting.CSV(report)))
		return nil
	}
	writeJSON(c.W, 200, report)
	return nil
}

type budgetLine struct {
	ID          string       `json:"id"`
	FiscalYear  int          `json:"fiscalYear"`
	Account     AccountBrief `json:"account"`
	Fund        *FundBrief   `json:"fund"`
	AmountCents int64        `json:"amountCents"`
	Notes       *string      `json:"notes"`
}

type budgetsResponse struct {
	FiscalYear int `json:"fiscalYear"`
	// Version names the year's stored lines (all of them, whatever the fund filter).
	Version string       `json:"version"`
	Lines   []budgetLine `json:"lines"`
}

// budgetVersion changes when any line of a year's budget does: a save that names the version
// it started from cannot overwrite lines its author never saw.
func budgetVersion(rows []store.BudgetRow) string {
	raw, _ := json.Marshal(lines2json(rows))
	return auth.SHA256Hex(string(raw))
}

func (c *Ctx) budgetsView(ctx context.Context, q *store.Queries, p financeParams) (*budgetsResponse, error) {
	cat, err := loadCatalog(ctx, q, false)
	if err != nil {
		return nil, err
	}
	rows, err := q.Budgets(ctx, p.FiscalYear)
	if err != nil {
		return nil, err
	}
	out := &budgetsResponse{FiscalYear: p.FiscalYear, Version: budgetVersion(rows), Lines: []budgetLine{}}
	for _, b := range rows {
		if p.FundID != "" && b.FundID != nil && *b.FundID != p.FundID {
			continue
		}
		line := budgetLine{ID: b.ID, FiscalYear: b.FiscalYear, AmountCents: b.AmountCents, Notes: b.Notes}
		if a := cat.acctByID[b.AccountID]; a != nil {
			line.Account = a.Brief()
		}
		if b.FundID != nil {
			if f := cat.fundByID[*b.FundID]; f != nil {
				br := f.Brief()
				line.Fund = &br
			}
		}
		out.Lines = append(out.Lines, line)
	}
	return out, nil
}

func (c *Ctx) budgetsGet() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	p, err := c.readFinanceQuery(nil)
	if err != nil {
		return err
	}
	v, err := c.budgetsView(c.Context(), c.S.db.Read(), p)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, v)
	return nil
}

func (c *Ctx) budgetsPut() error {
	if _, err := c.can(auth.ApprovePurchases); err != nil {
		return err
	}
	type line struct {
		AccountID string
		FundID    *string
		Amount    int64
		Notes     *string
	}
	var fy int
	var version validate.Field[string]
	var lines []line
	err := c.jsonBody(func(r *validate.Reader) {
		fy = int(r.Int("fiscalYear", validate.I{Req: true, Min: validate.Lo(2000), Max: validate.Lo(2100)}).V)
		version = r.Str("version", validate.S{Min: 1, Max: 64})
		r.Objects("lines", true, 500, func(_ int, sub *validate.Reader) {
			a := sub.Str("accountId", validate.S{Req: true, Min: 1, Max: 64})
			f := sub.Str("fundId", validate.S{Req: true, Null: true, Min: 1, Max: 64})
			amt := sub.Int("amountCents", validate.I{Req: true, Min: validate.Lo(0)})
			n := sub.Str("notes", validate.S{Null: true, Max: 500})
			l := line{AccountID: a.V, Amount: amt.V}
			if f.Has() {
				v := f.V
				l.FundID = &v
			}
			if n.Has() {
				v := n.V
				l.Notes = &v
			}
			lines = append(lines, l)
		})
	})
	if err != nil {
		return err
	}
	if !version.Has() {
		return badRequest(fmt.Sprintf("Read the FY%d budget first and send its version, so this save can't overwrite lines you haven't seen", fy))
	}
	// Reject duplicate or overlapping lines: one row per account+fund, and an all-funds
	// line may not coexist with a fund-specific one for the same account.
	funds := map[string]map[string]bool{} // by account; "" is every fund
	for _, l := range lines {
		fund, seen := deref(l.FundID), funds[l.AccountID]
		if seen[""] || seen[fund] || (fund == "" && len(seen) > 0) {
			return badRequest("Duplicate or overlapping budget lines")
		}
		if seen == nil {
			funds[l.AccountID] = map[string]bool{}
		}
		funds[l.AccountID][fund] = true
	}
	p, err := c.S.resolveFinance(&fy, "", "")
	if err != nil {
		return err
	}
	ctx := c.Context()
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := c.canIn(w, auth.ApprovePurchases); err != nil {
			return err
		}
		cat, err := loadCatalog(ctx, w, false)
		if err != nil {
			return err
		}
		for _, l := range lines {
			a := cat.acctByID[l.AccountID]
			if a == nil || !a.Active || a.Type != "expense" || !a.Budgetable {
				return badRequest("Invalid budget account/fund")
			}
			if l.FundID != nil {
				if f := cat.fundByID[*l.FundID]; f == nil || !f.Active {
					return badRequest("Invalid budget account/fund")
				}
			}
		}
		before, err := w.Budgets(ctx, fy)
		if err != nil {
			return err
		}
		if version.V != budgetVersion(before) {
			return conflict(fmt.Sprintf("The FY%d budget changed after you opened it. Open it again to see the new lines, then make your changes.", fy))
		}
		rows := make([]store.BudgetRow, len(lines))
		for i, l := range lines {
			rows[i] = store.BudgetRow{ID: auth.UUID(), FiscalYear: fy, AccountID: l.AccountID, FundID: l.FundID, AmountCents: l.Amount, Notes: l.Notes}
		}
		if err := w.ReplaceBudgets(ctx, fy, rows, c.S.nowMs()); err != nil {
			return err
		}
		return c.audit(ctx, w, "budget.replaced", "budget", fmt.Sprint(fy), map[string]any{"fiscalYear": fy, "lines": lines2json(before)}, map[string]any{"fiscalYear": fy, "lines": lines2json(rows)})
	})
	if err != nil {
		return err
	}
	v, err := c.budgetsView(ctx, c.S.db.Read(), p)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, v)
	return nil
}

func lines2json(r []store.BudgetRow) []map[string]any {
	out := make([]map[string]any, len(r))
	for i, b := range r {
		out[i] = map[string]any{"accountId": b.AccountID, "fundId": b.FundID, "amountCents": b.AmountCents, "notes": b.Notes}
	}
	return out
}

type periodDTO struct {
	ID         string `json:"id"`
	FiscalYear int    `json:"fiscalYear"`
	Name       string `json:"name"`
	StartDate  string `json:"startDate"`
	EndDate    string `json:"endDate"`
	Status     string `json:"status"`
}

func (c *Ctx) periodsView(ctx context.Context, q *store.Queries) (map[string]any, error) {
	ps, err := q.FiscalPeriods(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]periodDTO, len(ps))
	for i, p := range ps {
		out[i] = periodDTO{ID: p.ID, FiscalYear: p.FiscalYear, Name: p.Name, StartDate: p.StartDate, EndDate: p.EndDate, Status: p.Status}
	}
	return map[string]any{"periods": out}, nil
}

func (c *Ctx) periods() error {
	if _, err := c.can(auth.ApprovePurchases); err != nil {
		return err
	}
	v, err := c.periodsView(c.Context(), c.S.db.Read())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, v)
	return nil
}

func (c *Ctx) periodsCreate() error {
	if _, err := c.can(auth.ApprovePurchases); err != nil {
		return err
	}
	var fy int
	if err := c.jsonBody(func(r *validate.Reader) {
		fy = int(r.Int("fiscalYear", validate.I{Req: true, Min: validate.Lo(2000), Max: validate.Lo(2100)}).V)
	}); err != nil {
		return err
	}
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := c.canIn(w, auth.ApprovePurchases); err != nil {
			return err
		}
		n, err := w.CountPeriodsForYear(ctx, fy)
		if err != nil {
			return err
		}
		if n > 0 {
			return conflict(fmt.Sprintf("FY%d already has fiscal periods", fy))
		}
		var created []periodDTO
		for _, p := range fiscal.MonthlyPeriods(fy, fiscal.DefaultStartMonth) {
			fp := store.FiscalPeriod{ID: "period-" + p.StartDate[:7], FiscalYear: fy, Name: p.Name, StartDate: p.StartDate, EndDate: p.EndDate}
			if err := w.InsertPeriod(ctx, fp, c.S.nowMs()); err != nil {
				return err
			}
			created = append(created, periodDTO{ID: fp.ID, FiscalYear: fy, Name: p.Name, StartDate: p.StartDate, EndDate: p.EndDate, Status: "open"})
		}
		return c.audit(ctx, w, "fiscal_year.periods_created", "fiscal_period", fmt.Sprintf("FY%d", fy), nil, created)
	})
	if err != nil {
		return err
	}
	v, err := c.periodsView(ctx, c.S.db.Read())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, v)
	return nil
}

func (c *Ctx) periodClose() error {
	if _, err := c.can(auth.ApprovePurchases); err != nil {
		return err
	}
	var to string
	if err := c.jsonBody(func(r *validate.Reader) {
		to = r.Str("to", validate.S{Req: true, Enum: []string{"closed", "locked"}}).V
	}); err != nil {
		return err
	}
	ctx := c.Context()
	id := c.R.PathValue("id")
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		user, err := c.canIn(w, auth.ApprovePurchases)
		if err != nil {
			return err
		}
		p, err := w.FiscalPeriodByID(ctx, id)
		if err != nil {
			return err
		}
		// Closing never reopens, so a period still in progress (Pacific date) would block
		// every settlement and payout dated today until the month ends.
		if p.EndDate >= fiscal.PacificDate(c.S.now()) {
			return conflict(fmt.Sprintf("%s hasn't ended yet; close it after %s", p.Name, p.EndDate))
		}
		next, cerr := accounting.ClosePeriod(accounting.Period{ID: p.ID, StartDate: p.StartDate, EndDate: p.EndDate, Status: p.Status}, to)
		if cerr != nil {
			return conflict(fmt.Sprintf("A %s period cannot become %s", p.Status, to))
		}
		if err := w.SetPeriodStatus(ctx, p.ID, next.Status, c.S.nowMs(), user.ID); err != nil {
			return err
		}
		return c.audit(ctx, w, "fiscal_period."+next.Status, "fiscal_period", p.ID, p, map[string]any{"status": next.Status})
	})
	if err != nil {
		return err
	}
	v, err := c.periodsView(ctx, c.S.db.Read())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, v)
	return nil
}

func (c *Ctx) accounts() error {
	if _, err := c.can(auth.ApprovePurchases); err != nil {
		return err
	}
	list, err := c.S.db.Read().Accounts(c.Context())
	if err != nil {
		return err
	}
	type row struct {
		accounting.AccountRef
		Form990Part  *string `json:"form990Part"`
		Form990Label *string `json:"form990Label"`
		Restriction  *string `json:"restriction"`
		Budgetable   bool    `json:"budgetable"`
		Active       bool    `json:"active"`
	}
	out := make([]row, len(list))
	for i, a := range list {
		out[i] = row{AccountRef: a.Ref(), Form990Part: a.Form990Part, Form990Label: a.Form990Lbl, Restriction: a.Restriction, Budgetable: a.Budgetable, Active: a.Active}
	}
	writeJSON(c.W, 200, map[string]any{"accounts": out})
	return nil
}

func (c *Ctx) lookups() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	ctx := c.Context()
	cat, err := loadCatalog(ctx, c.S.db.Read(), true)
	if err != nil {
		return err
	}
	expense := []accounting.AccountRef{}
	for _, a := range cat.accounts {
		if a.Active && a.Budgetable && a.Type == "expense" {
			expense = append(expense, a.Ref())
		}
	}
	funds := []accounting.FundOption{}
	for _, f := range cat.funds {
		if f.Active {
			funds = append(funds, f.Option())
		}
	}
	// Tentative events stay selectable: startsAt is "" and the inclusive range is set.
	type ev struct {
		ID            string  `json:"id"`
		Name          string  `json:"name"`
		StartsAt      string  `json:"startsAt"`
		TentativeFrom *string `json:"tentativeFrom"`
		TentativeTo   *string `json:"tentativeTo"`
	}
	events := make([]ev, len(cat.events))
	for i, e := range cat.events {
		events[i] = ev{e.ID, e.Name, e.StartsAt, e.TentativeFrom, e.TentativeTo}
	}
	teams := make([]SubteamBrief, len(cat.subteams))
	for i, t := range cat.subteams {
		teams[i] = SubteamBrief{ID: t.ID, Name: t.Name}
	}
	// Each host carries their team ids, so the event editor can filter officers by host team.
	type host struct {
		UserSummary
		TeamIDs []string `json:"teamIds"`
	}
	officerTeams, err := c.S.db.Read().OfficerTeams(ctx)
	if err != nil {
		return err
	}
	hosts := []host{}
	for _, u := range cat.users {
		if u.Active {
			hosts = append(hosts, host{userSummary(u), append([]string{}, officerTeams[u.ID]...)})
		}
	}
	sort.Slice(hosts, func(i, j int) bool { return hosts[i].Name < hosts[j].Name })
	fy, _ := fiscal.YearFor(fiscal.PacificDate(c.S.now()), fiscal.DefaultStartMonth)
	plan, err := c.S.luma.Plan(ctx)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"expenseAccounts": expense, "funds": funds, "events": events, "subteams": teams, "hosts": hosts, "currentFiscalYear": fy, "lumaPlan": plan})
	return nil
}

func avg(rates []*float64) *float64 {
	var sum float64
	n := 0
	for _, r := range rates {
		if r != nil {
			sum += *r
			n++
		}
	}
	if n == 0 {
		return nil
	}
	v := sum / float64(n)
	return &v
}

func (c *Ctx) overview() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	ctx := c.Context()
	p, err := c.S.resolveFinance(nil, "", "")
	if err != nil {
		return err
	}
	q := c.S.db.Read()
	data, err := c.S.reportData(ctx, p.AsOf)
	if err != nil {
		return err
	}
	sum, err := makeSummary(data, p)
	if err != nil {
		return err
	}
	cat, err := loadCatalog(ctx, q, true)
	if err != nil {
		return err
	}
	items, err := c.S.eventItems(ctx, q, cat, cat.events, "")
	if err != nil {
		return err
	}
	now := c.S.now()
	fyStart, _ := fiscal.YearRange(p.FiscalYear, fiscal.DefaultStartMonth)
	start := func(it EventListItem) time.Time { t, _ := luma.ParseInstant(it.StartsAt); return t }
	sort.SliceStable(items, func(i, j int) bool { return start(items[i]).After(start(items[j])) })
	next, past, tentative := []EventListItem{}, []EventListItem{}, 0
	var checkIn, reflect []*float64
	for _, it := range items {
		// Drafts and cancelled events are not on the calendar (as on the Events page).
		live, at := it.Status != "draft" && it.Status != "cancelled", start(it)
		switch {
		case at.IsZero(): // tentative: on the calendar until its last day ends
			if live && it.TentativeTo != nil && *it.TentativeTo >= p.AsOf {
				tentative++
			}
		case !at.Before(now):
			if live {
				next = append(next, it)
			}
		default:
			if !live || it.Metrics.CheckedIn == 0 { // without check-ins the rate is not known, not 0% (as in Analytics)
				it.Metrics.CheckInRate, it.Metrics.ReflectionRate = nil, nil
			}
			past = append(past, it)
			if fiscal.PacificDate(at) >= fyStart {
				checkIn = append(checkIn, it.Metrics.CheckInRate)
				reflect = append(reflect, it.Metrics.ReflectionRate)
			}
		}
	}
	best, low := bestAndLow(past[:len(checkIn)]) // newest first, so the fiscal year's
	recent := append(next[max(0, len(next)-4):], past...)
	reqs, err := q.Requests(ctx, store.RequestFilter{Status: "submitted"})
	if err != nil {
		return err
	}
	var pendingCents int64
	for _, r := range reqs {
		pendingCents += r.TotalCents
	}
	writeJSON(c.W, 200, map[string]any{
		"fiscalYear": p.FiscalYear,
		"kpis": map[string]any{
			"upcomingEvents": len(next) + tentative, "avgCheckInRate": avg(checkIn), "avgReflectionRate": avg(reflect), "bestCheckIn": best, "lowCheckIn": low,
			"budgetCents": sum.Totals.BudgetCents, "spentCents": sum.Totals.SpentCents, "committedCents": sum.Totals.CommittedCents, "remainingCents": sum.Totals.RemainingCents,
			"pendingRequests": len(reqs), "pendingRequestsCents": pendingCents,
		},
		"recentEvents": recent[:min(len(recent), 10)],
	})
	return nil
}
