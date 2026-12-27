package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"officerdashboard/internal/accounting"
)

// Request is a purchase_requests row.
type Request struct {
	ID               string
	Number           string
	RequesterID      string
	Type             string
	Title            string
	Vendor           string
	ItemURL          *string
	Quantity         int64
	UnitCostCents    int64
	TaxShipCents     int64
	TotalCents       int64
	ActualTotalCents *int64
	ExpenseAccountID string
	FundID           string
	EventID          *string
	FunctionalClass  string
	Justification    string
	NeededBy         *string
	Status           string
	SubmittedAt      *int64
	DecidedAt        *int64
	CreatedAt        Ms
	UpdatedAt        Ms
	// TokenCreators are the officers whose service tokens created or submitted it.
	TokenCreators []string
}

const requestCols = `id, number, requester_id, type, title, vendor, item_url, quantity, unit_cost_cents, tax_ship_cents, total_cents, actual_total_cents,
	expense_account_id, fund_id, event_id, functional_class, justification, needed_by, status, submitted_at, decided_at, created_at, updated_at,
	(SELECT json_group_array(user_id) FROM purchase_request_token_creators WHERE request_id = purchase_requests.id)`

func scanRequest(s interface{ Scan(...any) error }) (*Request, error) {
	var r Request
	var sub, dec *Ms
	var creators string
	err := s.Scan(&r.ID, &r.Number, &r.RequesterID, &r.Type, &r.Title, &r.Vendor, &r.ItemURL, &r.Quantity, &r.UnitCostCents, &r.TaxShipCents, &r.TotalCents, &r.ActualTotalCents,
		&r.ExpenseAccountID, &r.FundID, &r.EventID, &r.FunctionalClass, &r.Justification, &r.NeededBy, &r.Status, &sub, &dec, &r.CreatedAt, &r.UpdatedAt, &creators)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(creators), &r.TokenCreators); err != nil {
		return nil, err
	}
	r.SubmittedAt, r.DecidedAt = msPtr(sub), msPtr(dec)
	return &r, nil
}

// RequestFilter selects purchase requests for a list.
type RequestFilter struct {
	RequesterID string // "" = everyone
	// DraftsOf, when set, hides drafts except this user's own: drafts are private to their
	// requester and people with Approve purchases (for them it stays empty).
	DraftsOf string
	EventID  string
	Q        string // case-insensitive substring of title, vendor or number
	Status   string // "" = any
	Limit    int    // 0 = no limit
	// ByDeadline lists only requests with a needed-by date, soonest first
	// (needed_by, id); its cursor uses CursorDate and CursorID.
	ByDeadline bool
	CursorDate string
	// Cursor continues after this (created_at, id), newest first.
	CursorCreatedAt int64
	CursorID        string
	HasCursor       bool
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (f RequestFilter) where(withStatus bool) (string, []any) {
	var conds []string
	var args []any
	if f.RequesterID != "" {
		conds = append(conds, "requester_id = ?")
		args = append(args, f.RequesterID)
	}
	if f.DraftsOf != "" {
		conds = append(conds, "(status <> 'draft' OR requester_id = ?)")
		args = append(args, f.DraftsOf)
	}
	if f.EventID != "" {
		conds = append(conds, "event_id = ?")
		args = append(args, f.EventID)
	}
	if f.Q != "" {
		conds = append(conds, `fold(title || ' ' || vendor || ' ' || number) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+likeEscape(Fold(f.Q))+"%")
	}
	if withStatus && f.Status != "" {
		conds = append(conds, "status = ?")
		args = append(args, f.Status)
	}
	if withStatus && f.ByDeadline {
		conds = append(conds, "needed_by IS NOT NULL")
	}
	if withStatus && f.HasCursor && f.ByDeadline {
		conds = append(conds, "(needed_by, id) > (?, ?)")
		args = append(args, f.CursorDate, f.CursorID)
	} else if withStatus && f.HasCursor {
		conds = append(conds, "(created_at, id) < (?, ?)")
		args = append(args, f.CursorCreatedAt, f.CursorID)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// RequestCounts counts requests per status over the filter, ignoring status, order and cursor.
func (q *Queries) RequestCounts(ctx context.Context, f RequestFilter) (map[string]int, error) {
	where, args := f.where(false)
	out := map[string]int{}
	err := iter(q.q.QueryContext(ctx, `SELECT status, count(*) FROM purchase_requests`+where+` GROUP BY status`, args...)).each(func(rows *sql.Rows) error {
		var s string
		var n int
		err := rows.Scan(&s, &n)
		out[s] = n
		return err
	})
	return out, err
}

// Requests lists requests newest first, or soonest deadline first with ByDeadline.
func (q *Queries) Requests(ctx context.Context, f RequestFilter) ([]Request, error) {
	where, args := f.where(true)
	order := ` ORDER BY created_at DESC, id DESC`
	if f.ByDeadline {
		order = ` ORDER BY needed_by, id`
	}
	query := `SELECT ` + requestCols + ` FROM purchase_requests` + where + order
	if f.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", f.Limit)
	}
	return q.requests(ctx, query, args...)
}

// AllRequests loads every request (finance reports need them all).
func (q *Queries) AllRequests(ctx context.Context) ([]Request, error) {
	return q.requests(ctx, `SELECT `+requestCols+` FROM purchase_requests ORDER BY rowid`)
}

// EventExpense is what a request linked to an event adds to its expenses.
type EventExpense struct {
	Status           string
	TotalCents       int64
	ActualTotalCents *int64
}

// EventExpenses lists the expenses of every event by its ID, in one read.
func (q *Queries) EventExpenses(ctx context.Context) (map[string][]EventExpense, error) {
	out := map[string][]EventExpense{}
	err := iter(q.q.QueryContext(ctx, `SELECT event_id, status, total_cents, actual_total_cents FROM purchase_requests WHERE event_id IS NOT NULL`)).each(func(rows *sql.Rows) error {
		var id string
		var e EventExpense
		err := rows.Scan(&id, &e.Status, &e.TotalCents, &e.ActualTotalCents)
		out[id] = append(out[id], e)
		return err
	})
	return out, err
}

func (q *Queries) requests(ctx context.Context, query string, args ...any) ([]Request, error) {
	var out []Request
	err := iter(q.q.QueryContext(ctx, query, args...)).each(func(rows *sql.Rows) error {
		r, err := scanRequest(rows)
		if err != nil {
			return err
		}
		out = append(out, *r)
		return nil
	})
	return out, err
}

// RequestByID returns ErrNotFound for an unknown id.
func (q *Queries) RequestByID(ctx context.Context, id string) (*Request, error) {
	r, err := scanRequest(q.q.QueryRowContext(ctx, `SELECT `+requestCols+` FROM purchase_requests WHERE id = ?`, id))
	return r, notFound(err)
}

// InsertRequest adds a request and allocates its number: `<FY>-<NNNN>`, sequential within
// the fiscal year. The number comes from request_counters (never decremented, so deleting a
// draft cannot free a number) or one past the largest existing numeric number, whichever is
// higher, which also covers rows inserted outside this code (the seed). The write
// transaction serialises allocation. Legacy non-numeric suffixes (e.g. 2026-C2552D9F) are
// ignored. The stored number is returned.
func (q *Queries) InsertRequest(ctx context.Context, r Request, fiscalYear int) (string, error) {
	var counter, existing int64
	if err := q.q.QueryRowContext(ctx, `SELECT coalesce((SELECT last FROM request_counters WHERE fiscal_year = ?), 0)`, fiscalYear).Scan(&counter); err != nil {
		return "", err
	}
	if err := q.q.QueryRowContext(ctx, `SELECT coalesce(max(CAST(substr(number, 6) AS INTEGER)), 0) FROM purchase_requests WHERE number GLOB ? AND substr(number, 6) NOT GLOB '*[^0-9]*'`,
		fmt.Sprintf("%d-[0-9]*", fiscalYear)).Scan(&existing); err != nil {
		return "", err
	}
	next := counter
	if existing > next {
		next = existing
	}
	next++
	if _, err := q.q.ExecContext(ctx, `INSERT INTO request_counters (fiscal_year, last) VALUES (?, ?) ON CONFLICT (fiscal_year) DO UPDATE SET last = excluded.last`, fiscalYear, next); err != nil {
		return "", err
	}
	number := fmt.Sprintf("%d-%04d", fiscalYear, next)
	_, err := q.q.ExecContext(ctx, `INSERT INTO purchase_requests (id, number, requester_id, type, title, vendor, item_url, quantity, unit_cost_cents, tax_ship_cents, total_cents,
		expense_account_id, fund_id, event_id, functional_class, justification, needed_by, status, submitted_at, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, number, r.RequesterID, r.Type, r.Title, r.Vendor, r.ItemURL, r.Quantity, r.UnitCostCents, r.TaxShipCents, r.TotalCents,
		r.ExpenseAccountID, r.FundID, r.EventID, r.FunctionalClass, r.Justification, r.NeededBy, r.Status, r.SubmittedAt, int64(r.CreatedAt), int64(r.UpdatedAt))
	return number, err
}

// UpdateDraftFields rewrites the editable fields of a request (drafts only; the caller checks).
func (q *Queries) UpdateDraftFields(ctx context.Context, r Request) error {
	return q.Exec(ctx, `UPDATE purchase_requests SET type=?, title=?, vendor=?, item_url=?, quantity=?, unit_cost_cents=?, tax_ship_cents=?, total_cents=?,
		expense_account_id=?, fund_id=?, event_id=?, functional_class=?, justification=?, needed_by=?, updated_at=? WHERE id = ?`,
		r.Type, r.Title, r.Vendor, r.ItemURL, r.Quantity, r.UnitCostCents, r.TaxShipCents, r.TotalCents,
		r.ExpenseAccountID, r.FundID, r.EventID, r.FunctionalClass, r.Justification, r.NeededBy, int64(r.UpdatedAt), r.ID)
}

// DeleteRequestWithAttachments removes a draft and its attachment rows.
func (q *Queries) DeleteRequestWithAttachments(ctx context.Context, id string) error {
	if _, err := q.q.ExecContext(ctx, `DELETE FROM attachments WHERE request_id = ?`, id); err != nil {
		return err
	}
	_, err := q.q.ExecContext(ctx, `DELETE FROM purchase_requests WHERE id = ?`, id)
	return err
}

// RequestFiledByToken records that a service token of this officer created or submitted a request.
func (q *Queries) RequestFiledByToken(ctx context.Context, requestID, creatorID string) error {
	return q.Exec(ctx, `INSERT INTO purchase_request_token_creators(request_id, user_id) VALUES(?, ?) ON CONFLICT DO NOTHING`, requestID, creatorID)
}

// StatusChange is the set of columns a lifecycle move writes.
type StatusChange struct {
	Status           string
	UpdatedAt        int64
	SubmittedAt      *int64
	DecidedAt        *int64
	ActualTotalCents *int64
}

// SetRequestStatus applies a lifecycle move.
func (q *Queries) SetRequestStatus(ctx context.Context, id string, c StatusChange) error {
	return q.Exec(ctx, `UPDATE purchase_requests SET status = ?, updated_at = ?,
		submitted_at = coalesce(?, submitted_at), decided_at = coalesce(?, decided_at), actual_total_cents = coalesce(?, actual_total_cents) WHERE id = ?`,
		c.Status, c.UpdatedAt, c.SubmittedAt, c.DecidedAt, c.ActualTotalCents, id)
}

// Approval is an approvals row.
type Approval struct {
	ID         string
	RequestID  string
	DirectorID string
	Decision   string
	Comment    *string
	CreatedAt  Ms
}

// InsertApproval records a decision.
func (q *Queries) InsertApproval(ctx context.Context, a Approval) error {
	return q.Exec(ctx, `INSERT INTO approvals (id, request_id, director_id, decision, comment, created_at) VALUES (?,?,?,?,?,?)`,
		a.ID, a.RequestID, a.DirectorID, a.Decision, a.Comment, int64(a.CreatedAt))
}

// Attachment is an attachments row.
type Attachment struct {
	ID           string
	RequestID    *string
	JournalEntry *string
	Kind         string
	Filename     string
	MimeType     string
	SizeBytes    int64
	Storage      string
	StorageKey   string
	UploadedBy   string
	CreatedAt    Ms
}

const attachmentCols = `id, request_id, journal_entry_id, kind, filename, mime_type, size_bytes, storage, storage_key, uploaded_by, created_at`

func scanAttachment(s interface{ Scan(...any) error }) (*Attachment, error) {
	var a Attachment
	if err := s.Scan(&a.ID, &a.RequestID, &a.JournalEntry, &a.Kind, &a.Filename, &a.MimeType, &a.SizeBytes, &a.Storage, &a.StorageKey, &a.UploadedBy, &a.CreatedAt); err != nil {
		return nil, err
	}
	return &a, nil
}

// InsertAttachment records an uploaded file.
func (q *Queries) InsertAttachment(ctx context.Context, a Attachment) error {
	return q.Exec(ctx, `INSERT INTO attachments (`+attachmentCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.RequestID, a.JournalEntry, a.Kind, a.Filename, a.MimeType, a.SizeBytes, a.Storage, a.StorageKey, a.UploadedBy, int64(a.CreatedAt))
}

// AttachmentByID returns ErrNotFound for an unknown id.
func (q *Queries) AttachmentByID(ctx context.Context, id string) (*Attachment, error) {
	a, err := scanAttachment(q.q.QueryRowContext(ctx, `SELECT `+attachmentCols+` FROM attachments WHERE id = ?`, id))
	return a, notFound(err)
}

// RequestAttachments lists a request's attachments, oldest first.
func (q *Queries) RequestAttachments(ctx context.Context, requestID string) ([]Attachment, error) {
	return q.attachments(ctx, `SELECT `+attachmentCols+` FROM attachments WHERE request_id = ? ORDER BY created_at, rowid`, requestID)
}

// AttachmentsByIDs fetches several attachments.
func (q *Queries) AttachmentsByIDs(ctx context.Context, ids []string) ([]Attachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return q.attachments(ctx, `SELECT `+attachmentCols+` FROM attachments WHERE id IN (SELECT value FROM json_each(?))`, jsonList(ids))
}

func (q *Queries) attachments(ctx context.Context, query string, args ...any) ([]Attachment, error) {
	var out []Attachment
	err := iter(q.q.QueryContext(ctx, query, args...)).each(func(rows *sql.Rows) error {
		a, err := scanAttachment(rows)
		if err != nil {
			return err
		}
		out = append(out, *a)
		return nil
	})
	return out, err
}

// LinkAttachments ties receipts to the journal entry that posted them.
func (q *Queries) LinkAttachments(ctx context.Context, ids []string, entryID string) error {
	for _, id := range ids {
		if _, err := q.q.ExecContext(ctx, `UPDATE attachments SET journal_entry_id = ? WHERE id = ?`, entryID, id); err != nil {
			return err
		}
	}
	return nil
}

// LinkReceipts ties a settled request's remaining receipts to its expense entry. Only the
// attachment rows change; before settlement there is no entry and nothing to do.
func (q *Queries) LinkReceipts(ctx context.Context, requestID string) error {
	return q.Exec(ctx, `UPDATE attachments SET journal_entry_id = (SELECT id FROM journal_entries WHERE settlement_key = request_id)
		WHERE request_id = ? AND kind = 'receipt' AND journal_entry_id IS NULL`, requestID)
}

// EntryLinks tie a posted entry to what produced it.
type EntryLinks struct {
	PurchaseRequestID string
	SettlementKey     string
	CreatedBy         string
	PostedBy          string
}

func nz(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// InsertPostedEntry writes an engine-validated entry through the real draft → lines → post
// path, so the integrity triggers re-check balance and the fiscal period.
func (q *Queries) InsertPostedEntry(ctx context.Context, e accounting.Entry, links EntryLinks, now int64, newLineID func() string) error {
	if _, err := q.q.ExecContext(ctx, `INSERT INTO journal_entries (id, entry_date, memo, status, source, purchase_request_id, reverses_entry_id, settlement_key, created_by, created_at)
		VALUES (?,?,?, 'draft', ?,?,?,?,?,?)`,
		e.ID, e.EntryDate, e.Memo, e.Source, nz(links.PurchaseRequestID), nz(e.ReversesEntryID), nz(links.SettlementKey), nz(links.CreatedBy), now); err != nil {
		return err
	}
	for i, l := range e.Lines {
		if _, err := q.q.ExecContext(ctx, `INSERT INTO journal_lines (id, entry_id, line_no, account_id, fund_id, functional_class, debit_cents, credit_cents, memo) VALUES (?,?,?,?,?,?,?,?,?)`,
			newLineID(), e.ID, i+1, l.AccountID, l.FundID, nz(l.FunctionalClass), l.DebitCents, l.CreditCents, nz(l.Memo)); err != nil {
			return err
		}
	}
	_, err := q.q.ExecContext(ctx, `UPDATE journal_entries SET status = 'posted', posted_at = ?, posted_by = ? WHERE id = ?`, now, nz(links.PostedBy), e.ID)
	return err
}

// Job is a fulfillment_jobs row.
type Job struct {
	ID               string
	RequestID        string
	Status           string
	ClaimedByTokenID *string
	ClaimedAt        *int64
	Attempts         int
	LastError        *string
	ResultJSON       *string
	CreatedAt        Ms
	UpdatedAt        Ms
}

const jobCols = `id, request_id, status, claimed_by_token_id, claimed_at, attempts, last_error, result_json, created_at, updated_at`

func scanJob(s interface{ Scan(...any) error }) (*Job, error) {
	var j Job
	var claimed *Ms
	err := s.Scan(&j.ID, &j.RequestID, &j.Status, &j.ClaimedByTokenID, &claimed, &j.Attempts, &j.LastError, &j.ResultJSON, &j.CreatedAt, &j.UpdatedAt)
	if err != nil {
		return nil, err
	}
	j.ClaimedAt = msPtr(claimed)
	return &j, nil
}

// InsertJob queues a purchasing job.
func (q *Queries) InsertJob(ctx context.Context, j Job) error {
	return q.Exec(ctx, `INSERT INTO fulfillment_jobs (`+jobCols+`) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		j.ID, j.RequestID, j.Status, j.ClaimedByTokenID, j.ClaimedAt, j.Attempts, j.LastError, j.ResultJSON, int64(j.CreatedAt), int64(j.UpdatedAt))
}

// JobsByStatus lists jobs in a status, oldest first, without those for requests that this officer
// made, or that a service token they created filed.
func (q *Queries) JobsByStatus(ctx context.Context, status, exclude string) ([]Job, error) {
	// A queued job is only claimable while its request is approved (a person may have moved
	// it to "buying" by hand), so the agent's queue leaves the rest out.
	where := ` WHERE status = ?1 AND request_id IN (SELECT id FROM purchase_requests WHERE requester_id <> ?2)
		AND NOT EXISTS (SELECT 1 FROM purchase_request_token_creators t WHERE t.request_id = fulfillment_jobs.request_id AND t.user_id = ?2)`
	if status == "queued" {
		where += ` AND request_id IN (SELECT id FROM purchase_requests WHERE status = 'approved')`
	}
	var out []Job
	err := iter(q.q.QueryContext(ctx, `SELECT `+jobCols+` FROM fulfillment_jobs`+where+` ORDER BY created_at, rowid`, status, exclude)).each(func(rows *sql.Rows) error {
		j, err := scanJob(rows)
		if err != nil {
			return err
		}
		out = append(out, *j)
		return nil
	})
	return out, err
}

// JobByID returns ErrNotFound for an unknown id.
func (q *Queries) JobByID(ctx context.Context, id string) (*Job, error) {
	j, err := scanJob(q.q.QueryRowContext(ctx, `SELECT `+jobCols+` FROM fulfillment_jobs WHERE id = ?`, id))
	return j, notFound(err)
}

// SaveJob rewrites a job's mutable columns.
func (q *Queries) SaveJob(ctx context.Context, j Job) error {
	return q.Exec(ctx, `UPDATE fulfillment_jobs SET status=?, claimed_by_token_id=?, claimed_at=?, attempts=?, last_error=?, result_json=?, updated_at=? WHERE id = ?`,
		j.Status, j.ClaimedByTokenID, j.ClaimedAt, j.Attempts, j.LastError, j.ResultJSON, int64(j.UpdatedAt), j.ID)
}

// MoveJobs changes the status of a request's jobs that are currently in one of `from`.
func (q *Queries) MoveJobs(ctx context.Context, requestID string, from []string, to string, now int64) error {
	return q.Exec(ctx, `UPDATE fulfillment_jobs SET status = ?, updated_at = ? WHERE request_id = ? AND status IN (SELECT value FROM json_each(?))`, to, now, requestID, jsonList(from))
}
