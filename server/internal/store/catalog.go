package store

import (
	"context"
	"database/sql"

	"officerdashboard/internal/accounting"
)

// Accounts lists the chart of accounts in insertion order.
func (q *Queries) Accounts(ctx context.Context) ([]accounting.Account, error) {
	var out []accounting.Account
	err := iter(q.query(ctx, `SELECT id, code, name, type, form990_part, form990_line, form990_label, restriction, budgetable, active FROM accounts ORDER BY rowid`)).each(func(rows *sql.Rows) error {
		var a accounting.Account
		err := rows.Scan(&a.ID, &a.Code, &a.Name, &a.Type, &a.Form990Part, &a.Form990Line, &a.Form990Lbl, &a.Restriction, &a.Budgetable, &a.Active)
		out = append(out, a)
		return err
	})
	return out, err
}

// Funds lists funds in insertion order.
func (q *Queries) Funds(ctx context.Context) ([]accounting.Fund, error) {
	var out []accounting.Fund
	err := iter(q.query(ctx, `SELECT id, code, name, kind, restriction, active, start_date, end_date, amount_awarded_cents FROM funds ORDER BY rowid`)).each(func(rows *sql.Rows) error {
		var f accounting.Fund
		err := rows.Scan(&f.ID, &f.Code, &f.Name, &f.Kind, &f.Restriction, &f.Active, &f.StartDate, &f.EndDate, &f.AmountAwardedCents)
		out = append(out, f)
		return err
	})
	return out, err
}

// FiscalPeriod is a fiscal_periods row.
type FiscalPeriod struct {
	ID         string  `json:"id"`
	FiscalYear int     `json:"fiscalYear"`
	Name       string  `json:"name"`
	StartDate  string  `json:"startDate"`
	EndDate    string  `json:"endDate"`
	Status     string  `json:"status"`
	ClosedAt   *int64  `json:"closedAt"`
	ClosedBy   *string `json:"closedBy"`
}

// FiscalPeriods lists periods by start date.
func (q *Queries) FiscalPeriods(ctx context.Context) ([]FiscalPeriod, error) {
	var out []FiscalPeriod
	err := iter(q.query(ctx, `SELECT id, fiscal_year, name, start_date, end_date, status, closed_at, closed_by FROM fiscal_periods ORDER BY start_date`)).each(func(rows *sql.Rows) error {
		var p FiscalPeriod
		err := rows.Scan(&p.ID, &p.FiscalYear, &p.Name, &p.StartDate, &p.EndDate, &p.Status, &p.ClosedAt, &p.ClosedBy)
		out = append(out, p)
		return err
	})
	return out, err
}

// FiscalPeriodByID returns ErrNotFound for an unknown id.
func (q *Queries) FiscalPeriodByID(ctx context.Context, id string) (*FiscalPeriod, error) {
	var p FiscalPeriod
	err := q.q.QueryRowContext(ctx, `SELECT id, fiscal_year, name, start_date, end_date, status, closed_at, closed_by FROM fiscal_periods WHERE id = ?`, id).
		Scan(&p.ID, &p.FiscalYear, &p.Name, &p.StartDate, &p.EndDate, &p.Status, &p.ClosedAt, &p.ClosedBy)
	if err != nil {
		return nil, notFound(err)
	}
	return &p, nil
}

// CountPeriodsForYear says how many periods a fiscal year already has.
func (q *Queries) CountPeriodsForYear(ctx context.Context, fy int) (int, error) {
	var n int
	err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM fiscal_periods WHERE fiscal_year = ?`, fy).Scan(&n)
	return n, err
}

// InsertPeriod adds one open period.
func (q *Queries) InsertPeriod(ctx context.Context, p FiscalPeriod, now int64) error {
	return q.Exec(ctx, `INSERT INTO fiscal_periods (id, fiscal_year, name, start_date, end_date, status, created_at) VALUES (?,?,?,?,?, 'open', ?)`,
		p.ID, p.FiscalYear, p.Name, p.StartDate, p.EndDate, now)
}

// SetPeriodStatus closes or locks a period, keeping the first closer.
func (q *Queries) SetPeriodStatus(ctx context.Context, id, status string, closedAt int64, closedBy string) error {
	return q.Exec(ctx, `UPDATE fiscal_periods SET status = ?, closed_at = coalesce(closed_at, ?), closed_by = coalesce(closed_by, ?) WHERE id = ?`, status, closedAt, closedBy, id)
}

// BudgetRow is a budgets row.
type BudgetRow struct {
	ID          string
	FiscalYear  int
	AccountID   string
	FundID      *string
	AmountCents int64
	Notes       *string
}

// Budgets lists the budget lines of a fiscal year (all years when fy is 0).
func (q *Queries) Budgets(ctx context.Context, fy int) ([]BudgetRow, error) {
	query := `SELECT id, fiscal_year, account_id, fund_id, amount_cents, notes FROM budgets`
	var args []any
	if fy != 0 {
		query += ` WHERE fiscal_year = ?`
		args = append(args, fy)
	}
	var out []BudgetRow
	err := iter(q.query(ctx, query+` ORDER BY rowid`, args...)).each(func(rows *sql.Rows) error {
		var b BudgetRow
		err := rows.Scan(&b.ID, &b.FiscalYear, &b.AccountID, &b.FundID, &b.AmountCents, &b.Notes)
		out = append(out, b)
		return err
	})
	return out, err
}

// ReplaceBudgets swaps the whole fiscal year's budget for the given lines.
func (q *Queries) ReplaceBudgets(ctx context.Context, fy int, lines []BudgetRow, now int64) error {
	if _, err := q.q.ExecContext(ctx, `DELETE FROM budgets WHERE fiscal_year = ?`, fy); err != nil {
		return err
	}
	for _, l := range lines {
		if _, err := q.q.ExecContext(ctx, `INSERT INTO budgets (id, fiscal_year, account_id, fund_id, amount_cents, notes, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?)`,
			l.ID, fy, l.AccountID, l.FundID, l.AmountCents, l.Notes, now, now); err != nil {
			return err
		}
	}
	return nil
}

// ReportLines loads every posted journal line with the entry facts reports need,
// in a stable order (entry date, entry id, line number).
func (q *Queries) ReportLines(ctx context.Context) ([]accounting.ReportLine, error) {
	var out []accounting.ReportLine
	err := iter(q.query(ctx, `SELECT l.account_id, l.fund_id, e.entry_date, e.source, coalesce(r.source, ''), l.debit_cents, l.credit_cents, coalesce(l.functional_class, ''),
		EXISTS (SELECT 1 FROM contributions c WHERE c.kind IN ('in_kind', 'stock') AND c.journal_entry_id IN (e.id, e.reverses_entry_id))
		FROM journal_lines l
		JOIN journal_entries e ON e.id = l.entry_id
		LEFT JOIN journal_entries r ON r.id = e.reverses_entry_id
		WHERE e.status = 'posted'
		ORDER BY e.entry_date, e.id, l.line_no`)).each(func(rows *sql.Rows) error {
		var l accounting.ReportLine
		err := rows.Scan(&l.AccountID, &l.FundID, &l.EntryDate, &l.Source, &l.ReversesSource, &l.DebitCents, &l.CreditCents, &l.FunctionalClass, &l.Noncash)
		out = append(out, l)
		return err
	})
	return out, err
}

// SettlementDates maps a purchase request to the date of its earliest posted expense line.
func (q *Queries) SettlementDates(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	err := iter(q.query(ctx, `SELECT e.purchase_request_id, min(e.entry_date) FROM journal_entries e
		JOIN journal_lines l ON l.entry_id = e.id JOIN accounts a ON a.id = l.account_id AND a.type = 'expense'
		WHERE e.status = 'posted' AND e.purchase_request_id IS NOT NULL GROUP BY e.purchase_request_id`)).each(func(rows *sql.Rows) error {
		var id, date string
		err := rows.Scan(&id, &date)
		out[id] = date
		return err
	})
	return out, err
}

// AvailableRestricted is the donor-restricted money still available in a fund: revenue
// (except program-service revenue) plus restricted net assets, credit minus debit, counting
// only entries dated on or before asOf (YYYY-MM-DD): a gift posted with next month's date
// is not money a purchase settled today can spend.
func (q *Queries) AvailableRestricted(ctx context.Context, fundID, asOf string) (int64, error) {
	var n int64
	err := q.q.QueryRowContext(ctx, `SELECT coalesce(sum(l.credit_cents - l.debit_cents), 0) FROM journal_lines l
		JOIN journal_entries e ON e.id = l.entry_id JOIN accounts a ON a.id = l.account_id
		WHERE e.status = 'posted' AND l.fund_id = ? AND e.entry_date <= ?
		AND ((a.type = 'revenue' AND NOT (coalesce(a.form990_part, '') = 'VIII' AND coalesce(a.form990_line, '') LIKE '2%'))
		  OR (a.type = 'net_asset' AND a.restriction = 'with_donor'))`, fundID, asOf).Scan(&n)
	return n, err
}
