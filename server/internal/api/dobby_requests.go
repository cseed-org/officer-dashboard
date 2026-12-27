package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"

	"officerdashboard/internal/accounting"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/files"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// What dobby:requests gives: the named officer's own purchase and design requests. Another
// officer's is a 404 here, whatever the named one may see in the dashboard. Nothing here approves,
// denies or settles.

// dobbyRequestsMax is how many of an officer's requests a list has, newest first.
const dobbyRequestsMax = 50

// dobbyMake is dobbyChange for a new record, answered by show.
func (c *Ctx) dobbyMake(d dobbyWrite, fields map[string]json.RawMessage, run func(as *Ctx) error, show func(id string) error) error {
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	d.id = auth.UUID()
	id, err := c.dobbyChange(d, body, body, run)
	if err != nil {
		return err
	}
	return show(id)
}

func jsonUnmarshal(raw []byte, to any) error {
	if json.Unmarshal(raw, to) != nil {
		return badRequest("Invalid field type")
	}
	return nil
}

func unmarshalField(fields map[string]json.RawMessage, name string, to any) error {
	if raw := fields[name]; raw != nil {
		return jsonUnmarshal(raw, to)
	}
	return nil
}

// requestable: a purchase request may be for this account.
func requestable(a *accounting.Account) bool {
	return a.Active && a.Budgetable && a.Type == "expense"
}

// dobbyRequestOptions are the choices of a purchase request, by ID and name only: no balances,
// budgets or restrictions.
func (c *Ctx) dobbyRequestOptions() error {
	if err := c.dobbyRead("dobby:requests", true); err != nil {
		return err
	}
	cat, err := loadCatalog(c.Context(), c.S.db.Read(), false)
	if err != nil {
		return err
	}
	accounts, funds := []dobbyRef{}, []dobbyRef{}
	for _, a := range cat.accounts {
		if requestable(&a) {
			accounts = append(accounts, dobbyRef{a.ID, a.Name})
		}
	}
	for _, f := range cat.funds {
		if f.Active {
			funds = append(funds, dobbyRef{f.ID, f.Name})
		}
	}
	writeJSON(c.W, 200, map[string]any{"expenseAccounts": accounts, "funds": funds})
	return nil
}

type dobbyPurchase struct {
	ID          string  `json:"id"`
	Number      string  `json:"number"`
	Type        string  `json:"type"`
	Title       string  `json:"title"`
	Vendor      string  `json:"vendor"`
	Status      string  `json:"status"`
	TotalCents  int64   `json:"totalCents"`
	EventID     *string `json:"eventId"`
	NeededBy    *string `json:"neededBy"`
	SubmittedAt *string `json:"submittedAt"`
	DecidedAt   *string `json:"decidedAt"`
	// Comment is what the approver wrote with the decision.
	Comment     *string `json:"comment"`
	Attachments int     `json:"attachments"`
	UpdatedAt   string  `json:"updatedAt"`
}

func (c *Ctx) dobbyPurchaseViews(q *store.Queries, list []store.Request) ([]dobbyPurchase, error) {
	ids := make([]string, len(list))
	for i := range list {
		ids[i] = list[i].ID
	}
	more, err := q.RequestDetails(c.Context(), ids)
	if err != nil {
		return nil, err
	}
	out := make([]dobbyPurchase, len(list))
	for i := range list {
		r := &list[i]
		out[i] = dobbyPurchase{ID: r.ID, Number: r.Number, Type: r.Type, Title: r.Title, Vendor: r.Vendor, Status: r.Status, TotalCents: r.TotalCents,
			EventID: r.EventID, NeededBy: r.NeededBy, SubmittedAt: isoPtr(r.SubmittedAt), DecidedAt: isoPtr(r.DecidedAt),
			Attachments: len(more.Attachments[r.ID]), UpdatedAt: isoMs(int64(r.UpdatedAt))}
		if a := more.Approvals[r.ID]; len(a) > 0 {
			out[i].Comment = a[len(a)-1].Comment
		}
	}
	return out, nil
}

func (c *Ctx) dobbyPurchases() error {
	if err := c.dobbyRead("dobby:requests", true); err != nil {
		return err
	}
	q := c.S.db.Read()
	list, err := q.Requests(c.Context(), store.RequestFilter{RequesterID: c.User.ID, Limit: dobbyRequestsMax})
	if err != nil {
		return err
	}
	out, err := c.dobbyPurchaseViews(q, list)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"requests": out})
	return nil
}

// ownPurchase is the named officer's own request.
func (c *Ctx) ownPurchase(ctx context.Context, q *store.Queries, id string) (*store.Request, error) {
	r, err := q.RequestByID(ctx, id)
	if err == nil && r.RequesterID != c.User.ID {
		return nil, store.ErrNotFound
	}
	return r, err
}

func (c *Ctx) dobbyPurchase() error {
	if err := c.dobbyRead("dobby:requests", true); err != nil {
		return err
	}
	return c.writeDobbyPurchase(c.R.PathValue("id"))
}

func (c *Ctx) writeDobbyPurchase(id string) error {
	q := c.S.db.Read()
	r, err := c.ownPurchase(c.Context(), q, id)
	if err != nil {
		return err
	}
	out, err := c.dobbyPurchaseViews(q, []store.Request{*r})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"request": out[0]})
	return nil
}

func (c *Ctx) dobbyPurchaseCreate() error {
	if err := c.dobbyRead("dobby:requests", true); err != nil {
		return err
	}
	fields, err := c.dobbyBody("type", "title", "vendor", "itemUrl", "quantity", "unitCostCents", "taxShipCents", "expenseAccountId", "fundId", "eventId", "justification", "neededBy", "submit")
	if err != nil {
		return err
	}
	return c.dobbyMake(dobbyWrite{scope: "dobby:requests", files: true}, fields, (*Ctx).requestCreate, c.writeDobbyPurchase)
}

func (c *Ctx) dobbyPurchaseSubmit() error {
	if err := c.dobbyRead("dobby:requests", true); err != nil {
		return err
	}
	id := c.R.PathValue("id")
	id, err := c.dobbyChange(dobbyWrite{scope: "dobby:requests", id: id, check: c.ownPurchaseCheck(id), files: true}, nil, nil, func(as *Ctx) error { return as.lifecycle("submit") })
	if err != nil {
		return err
	}
	return c.writeDobbyPurchase(id)
}

func (c *Ctx) ownPurchaseCheck(id string) func(w *store.Queries) error {
	return func(w *store.Queries) error {
		_, err := c.ownPurchase(c.Context(), w, id)
		return err
	}
}

// dobbyPurchaseAttach takes one file. The form is read here first, since a repeated upload must be
// known by its content before the file is stored again.
func (c *Ctx) dobbyPurchaseAttach() error {
	if err := c.dobbyRead("dobby:requests", true); err != nil {
		return err
	}
	id := c.R.PathValue("id")
	if _, err := c.ownPurchase(c.Context(), c.S.db.Read(), id); err != nil {
		return err
	}
	c.R.Body = http.MaxBytesReader(c.W, c.R.Body, files.MaxBytes+1<<20)
	if err := c.R.ParseMultipartForm(files.MaxBytes + 2<<20); err != nil {
		return badRequest("Expected multipart/form-data with a file")
	}
	defer func() { _ = c.R.MultipartForm.RemoveAll() }()
	name, mime, body, err := c.uploadedFile()
	if err != nil {
		return err
	}
	kind := validate.FromValues(c.R.MultipartForm.Value).Str("kind", validate.S{HasDef: true, Default: "receipt"}).V
	sum := sha256.Sum256(body)
	content, err := json.Marshal([]any{kind, name, mime, sum})
	if err != nil {
		return err
	}
	made, err := c.dobbyChange(dobbyWrite{scope: "dobby:requests", id: auth.UUID(), check: c.ownPurchaseCheck(id)}, content, nil, (*Ctx).requestAttach)
	if err != nil {
		return err
	}
	a, err := c.S.db.Read().AttachmentByID(c.Context(), made)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"attachment": map[string]any{"id": a.ID, "requestId": id, "kind": a.Kind, "filename": a.Filename, "sizeBytes": a.SizeBytes}})
	return nil
}

type dobbyDesignRequest struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Type      string    `json:"type"`
	Stage     string    `json:"stage"`
	Urgency   string    `json:"urgency"`
	DueDate   *string   `json:"dueDate"`
	EventID   *string   `json:"eventId"`
	Assignee  *dobbyRef `json:"assignee"`
	UpdatedAt string    `json:"updatedAt"`
}

func (c *Ctx) dobbyDesignViews(q *store.Queries, list []store.DesignRequest) ([]dobbyDesignRequest, error) {
	people, err := loadPeople(c.Context(), q)
	if err != nil {
		return nil, err
	}
	out := make([]dobbyDesignRequest, len(list))
	for i, d := range list {
		out[i] = dobbyDesignRequest{d.ID, d.Title, d.Type, d.Stage, d.Urgency, d.DueDate, d.EventID, nil, isoMs(d.UpdatedAt)}
		if d.AssigneeID != nil {
			if u := people.users[*d.AssigneeID]; u != nil && u.Active {
				out[i].Assignee = &dobbyRef{u.ID, u.Name}
			}
		}
	}
	return out, nil
}

func (c *Ctx) dobbyDesigns() error {
	if err := c.dobbyRead("dobby:requests", true); err != nil {
		return err
	}
	q := c.S.db.Read()
	list, err := q.DesignRequestsBy(c.Context(), c.User.ID, dobbyRequestsMax)
	if err != nil {
		return err
	}
	out, err := c.dobbyDesignViews(q, list)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"requests": out})
	return nil
}

func (c *Ctx) dobbyDesign() error {
	if err := c.dobbyRead("dobby:requests", true); err != nil {
		return err
	}
	return c.writeDobbyDesign(c.R.PathValue("id"))
}

func (c *Ctx) writeDobbyDesign(id string) error {
	q := c.S.db.Read()
	d, err := q.DesignRequestByID(c.Context(), id)
	if err != nil {
		return err
	}
	if d.RequesterID != c.User.ID {
		return store.ErrNotFound
	}
	out, err := c.dobbyDesignViews(q, []store.DesignRequest{*d})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"request": out[0]})
	return nil
}

func (c *Ctx) dobbyDesignCreate() error {
	if err := c.dobbyRead("dobby:requests", true); err != nil {
		return err
	}
	fields, err := c.dobbyBody("title", "type", "formats", "dueDate", "urgency", "brief", "references", "eventId")
	if err != nil {
		return err
	}
	return c.dobbyMake(dobbyWrite{scope: "dobby:requests"}, fields, (*Ctx).designCreate, c.writeDobbyDesign)
}
