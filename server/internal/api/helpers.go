package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/accounting"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/meetingnotes"
	"officerdashboard/internal/purchases"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// catalog is the small reference data (people, chart of accounts, funds, optionally events)
// that list and detail views join against in memory.
type catalog struct {
	users     map[string]*store.User
	accounts  []accounting.Account
	acctByID  map[string]*accounting.Account
	funds     []accounting.Fund
	fundByID  map[string]*accounting.Fund
	events    []store.Event
	eventByID map[string]*store.Event
	subteams  []store.Subteam
	teamByID  map[string]*store.Subteam
	former    map[string]bool // see loadFormer
}

// loadFormer finds the hosts an event must not name (store.FormerOfficers). Call it before
// eventItem or hostProfiles.
func (c *catalog) loadFormer(ctx context.Context, s *Server, q *store.Queries) error {
	if c.former != nil {
		return nil
	}
	users := make([]store.User, 0, len(c.users))
	for _, u := range c.users {
		users = append(users, *u)
	}
	var err error
	c.former, err = s.formerOfficers(ctx, q, users)
	return err
}

// host is an event's host as the event shows them. The id stays, so that saving the event keeps them.
func (c *catalog) host(u *store.User) UserSummary {
	if c.former[u.ID] {
		return UserSummary{ID: u.ID, Name: store.FormerOfficer}
	}
	return userSummary(u)
}

func loadCatalog(ctx context.Context, q *store.Queries, withEvents bool) (*catalog, error) {
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	c := &catalog{users: map[string]*store.User{}, acctByID: map[string]*accounting.Account{}, fundByID: map[string]*accounting.Fund{}, eventByID: map[string]*store.Event{}}
	for i := range users {
		c.users[users[i].ID] = &users[i]
	}
	if c.subteams, err = q.Subteams(ctx); err != nil {
		return nil, err
	}
	c.teamByID = map[string]*store.Subteam{}
	for i := range c.subteams {
		c.teamByID[c.subteams[i].ID] = &c.subteams[i]
	}
	if c.accounts, err = q.Accounts(ctx); err != nil {
		return nil, err
	}
	for i := range c.accounts {
		c.acctByID[c.accounts[i].ID] = &c.accounts[i]
	}
	if c.funds, err = q.Funds(ctx); err != nil {
		return nil, err
	}
	for i := range c.funds {
		c.fundByID[c.funds[i].ID] = &c.funds[i]
	}
	if withEvents {
		if c.events, err = q.Events(ctx); err != nil {
			return nil, err
		}
		for i := range c.events {
			c.eventByID[c.events[i].ID] = &c.events[i]
		}
	}
	return c, nil
}

func (c *catalog) user(id string) (*store.User, error) {
	u := c.users[id]
	if u == nil {
		return nil, notFoundErr("Record not found")
	}
	return u, nil
}

// audit appends an audit row attributing the change to the signed-in user or service token.
func (c *Ctx) audit(ctx context.Context, q *store.Queries, action, entityType, entityID string, before, after any) error {
	a := c.auditActor()
	a.ID, a.Action, a.EntityType, a.BeforeJSON, a.AfterJSON = auth.UUID(), action, entityType, snapshot(before), snapshot(after)
	if entityID != "" {
		a.EntityID = &entityID
	}
	return q.InsertAudit(ctx, a)
}

// auditActor is an audit entry with only who is acting and when, for store methods that
// write their own entries.
func (c *Ctx) auditActor() store.AuditEntry {
	a := store.AuditEntry{CreatedAt: store.Ms(c.S.nowMs())}
	if c.User != nil {
		a.ActorUserID = &c.User.ID
	}
	if c.Token != nil {
		a.ActorToken = &c.Token.ID
	}
	if c.Agent != "" {
		a.ActorAgent = &c.Agent
	}
	return a
}

// parseCursor splits "<iso>|<id>" into (ms, id).
func parseCursor(cursor string) (int64, string, error) {
	i := strings.IndexByte(cursor, '|')
	if i < 0 {
		return 0, "", badRequest("Invalid cursor")
	}
	t, err := luma.ParseInstant(cursor[:i])
	if err != nil {
		return 0, "", badRequest("Invalid cursor")
	}
	return t.UnixMilli(), cursor[i+1:], nil
}

func cursorKey(ms int64, id string) string { return isoMs(ms) + "|" + id }

// pageQuery reads ?cursor=&limit= (limit 1–200, default 50).
func pageQuery(r *validate.Reader) (cursor string, limit int) {
	cur := r.Str("cursor", validate.S{})
	lim := r.Int("limit", validate.I{Min: validate.Lo(1), Max: validate.Lo(200), HasDef: true, Def: 50})
	return cur.V, int(lim.V)
}

func (c *Ctx) query(fn func(r *validate.Reader)) error {
	r := validate.FromValues(c.R.URL.Query())
	fn(r)
	if r.Issues.Any() {
		return validationError(r.Issues)
	}
	return nil
}

// jsonBody reads and parses a JSON object body (up to 1 MB), then lets fn pull fields.
func (c *Ctx) jsonBody(fn func(r *validate.Reader)) error {
	raw, err := readBody(c, 1<<20)
	if err != nil {
		return err
	}
	return c.jsonBodyFrom(raw, fn)
}

func readBody(c *Ctx, max int64) ([]byte, error) {
	b, err := io.ReadAll(http.MaxBytesReader(c.W, c.R.Body, max))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, fail(http.StatusRequestEntityTooLarge, "too_large", "Request body too large")
	}
	if err != nil {
		return nil, badRequest("Could not read the request")
	}
	return b, nil
}

// eventKey sorts events by start instant, then ID; the events list pages by it, newest first.
func eventKey(e store.Event) string {
	if e.StartsAt == "" && e.TentativeFrom != nil {
		t, err := time.ParseInLocation("2006-01-02", *e.TentativeFrom, orgTZ())
		if err == nil {
			return isoMs(t.UnixMilli()) + "|" + e.ID
		}
	}
	t, err := luma.ParseInstant(e.StartsAt)
	if err != nil {
		return e.StartsAt + "|" + e.ID
	}
	return isoMs(t.UnixMilli()) + "|" + e.ID
}

func (s *Server) eventItems(ctx context.Context, q *store.Queries, cat *catalog, events []store.Event, eventID string) ([]EventListItem, error) {
	counts, err := q.EventCounts(ctx, eventID)
	if err != nil {
		return nil, err
	}
	hosts, err := eventHosts(ctx, q, events)
	if err != nil {
		return nil, err
	}
	if err := cat.loadFormer(ctx, s, q); err != nil {
		return nil, err
	}
	out := make([]EventListItem, 0, len(events))
	for _, e := range events {
		out = append(out, eventItem(cat, e, counts[e.ID], hosts[e.ID]))
	}
	return out, nil
}

// savedEvent is an event write's answer: the event as it now is.
func (s *Server) savedEvent(ctx context.Context, w *store.Queries, cat *catalog, id string) (EventListItem, error) {
	e, err := w.EventByID(ctx, id)
	if err != nil {
		return EventListItem{}, err
	}
	items, err := s.eventItems(ctx, w, cat, []store.Event{*e}, id)
	if err != nil {
		return EventListItem{}, err
	}
	return items[0], nil
}

// importZone is the club's time zone. Unlike clubZone it fails on a wrong one, which would move an
// import's times.
func importZone(ctx context.Context, q *store.Queries) (*time.Location, error) {
	settings, err := q.ClubSettings(ctx)
	if err != nil {
		return nil, err
	}
	return time.LoadLocation(cmp.Or(settings.ClubTimezone, store.DefaultTimezone))
}

func eventHosts(ctx context.Context, q *store.Queries, events []store.Event) (map[string]*store.EventHosts, error) {
	ids := make([]string, len(events))
	for i := range events {
		ids[i] = events[i].ID
	}
	return q.EventHostsFor(ctx, ids)
}

// eventItem builds the list DTO. hosts may be nil (no host teams or officers loaded).
func eventItem(cat *catalog, e store.Event, counts *store.Counts, hosts *store.EventHosts) EventListItem {
	item := EventListItem{TentativeFrom: e.TentativeFrom, TentativeTo: e.TentativeTo, ID: e.ID, LumaID: e.LumaID, Name: e.Name, StartsAt: e.StartsAt, EndsAt: e.EndsAt, Location: e.Location, Status: e.Status,
		Capacity: e.Capacity, LumaURL: e.LumaURL, Metrics: eventCounts(counts), DesignNeed: e.DesignNeed, HostTeams: []SubteamBrief{}, HostOfficers: []UserSummary{}}
	if hosts != nil {
		for _, id := range hosts.Teams {
			if t := cat.teamByID[id]; t != nil {
				item.HostTeams = append(item.HostTeams, SubteamBrief{ID: t.ID, Name: t.Name})
			}
		}
		for _, id := range leadFirst(hosts.Officers, e.HostUserID) {
			if u := cat.users[id]; u != nil {
				item.HostOfficers = append(item.HostOfficers, cat.host(u))
			}
		}
	}
	if e.HostUserID != nil {
		if u := cat.users[*e.HostUserID]; u != nil {
			s := cat.host(u)
			item.Host = &s
		}
	}
	if e.HostSubteamID != nil {
		if t := cat.teamByID[*e.HostSubteamID]; t != nil {
			item.HostSubteam = &SubteamBrief{ID: t.ID, Name: t.Name}
		}
	}
	if e.CoverUpdatedAt != nil {
		u := fmt.Sprintf("/api/events/%s/cover?v=%d", url.PathEscape(e.ID), *e.CoverUpdatedAt)
		item.CoverURL = &u
	}
	return item
}

func requestItem(r *store.Request, cat *catalog) (RequestListItem, error) {
	req, err := cat.user(r.RequesterID)
	if err != nil {
		return RequestListItem{}, err
	}
	acct, fund := cat.acctByID[r.ExpenseAccountID], cat.fundByID[r.FundID]
	if acct == nil || fund == nil {
		return RequestListItem{}, notFoundErr("Record not found")
	}
	return RequestListItem{
		ID: r.ID, Number: r.Number, Title: r.Title, Vendor: r.Vendor, Type: r.Type, Status: r.Status, TotalCents: r.TotalCents,
		Requester: userSummary(req), ExpenseAccount: acct.Brief(), Fund: fund.Brief(),
		EventID: r.EventID, SubmittedAt: isoPtr(r.SubmittedAt), UpdatedAt: isoMs(int64(r.UpdatedAt)), NeededBy: r.NeededBy,
	}, nil
}

// requestCore builds the viewer-independent request detail.
func requestCore(ctx context.Context, q *store.Queries, cat *catalog, r *store.Request) (RequestCore, error) {
	details, err := q.RequestDetails(ctx, []string{r.ID})
	if err != nil {
		return RequestCore{}, err
	}
	return makeRequestCore(cat, r, details.Approvals[r.ID], details.Attachments[r.ID], details.Entries[r.ID], details.Held[r.ID])
}

func makeRequestCore(cat *catalog, r *store.Request, approvals []store.Approval, attachments []store.Attachment, entries []string, held *store.Job) (RequestCore, error) {
	item, err := requestItem(r, cat)
	if err != nil {
		return RequestCore{}, err
	}
	if entries == nil {
		entries = []string{}
	}
	core := RequestCore{
		RequestListItem: item, ItemURL: r.ItemURL, Quantity: r.Quantity, UnitCostCents: r.UnitCostCents, TaxShipCents: r.TaxShipCents,
		ActualTotalCents: r.ActualTotalCents, FunctionalClass: r.FunctionalClass, Justification: r.Justification,
		DecidedAt: isoPtr(r.DecidedAt), CreatedAt: isoMs(int64(r.CreatedAt)),
		Approvals: []ApprovalDTO{}, Attachments: []AttachmentDTO{}, JournalEntryIDs: entries,
	}
	if r.EventID != nil {
		if e := cat.eventByID[*r.EventID]; e != nil {
			core.Event = &EventRef{ID: e.ID, Name: e.Name}
		}
	}
	for _, a := range approvals {
		d, err := cat.user(a.DirectorID)
		if err != nil {
			return RequestCore{}, err
		}
		core.Approvals = append(core.Approvals, ApprovalDTO{ID: a.ID, Director: userSummary(d), Decision: a.Decision, Comment: a.Comment, CreatedAt: isoMs(int64(a.CreatedAt))})
	}
	for i := range attachments {
		dto, err := attachmentDTO(&attachments[i], cat)
		if err != nil {
			return RequestCore{}, err
		}
		core.Attachments = append(core.Attachments, dto)
	}
	if held != nil {
		var res struct {
			Actual int64 `json:"actualTotalCents"`
		}
		if held.ResultJSON != nil {
			_ = json.Unmarshal([]byte(*held.ResultJSON), &res)
		}
		reason := "Held for review by someone who can approve purchases"
		if held.LastError != nil {
			reason = *held.LastError
		}
		core.SettlementHold = &SettlementHold{AttemptedCents: res.Actual, ApprovedCents: r.TotalCents, Reason: reason, HeldAt: isoMs(int64(held.UpdatedAt))}
	}
	return core, nil
}

func attachmentDTO(a *store.Attachment, cat *catalog) (AttachmentDTO, error) {
	up, err := cat.user(a.UploadedBy)
	if err != nil {
		return AttachmentDTO{}, err
	}
	// Always the dashboard's own authorized download, never a Drive link.
	url := "/api/attachments/" + a.ID
	return AttachmentDTO{ID: a.ID, Kind: a.Kind, Filename: a.Filename, MimeType: a.MimeType, SizeBytes: a.SizeBytes, Storage: a.Storage, URL: &url, UploadedBy: userSummary(up), CreatedAt: isoMs(int64(a.CreatedAt))}, nil
}

// requestDetail is what GET /api/requests/:id and every action endpoint return.
func requestDetail(ctx context.Context, q *store.Queries, cat *catalog, r *store.Request, viewer *store.User, tol purchases.Tolerance) (RequestDetail, error) {
	core, err := requestCore(ctx, q, cat, r)
	if err != nil {
		return RequestDetail{}, err
	}
	approver := false
	if viewer != nil {
		permissions, err := q.UserPermissions(ctx, viewer)
		if err != nil {
			return RequestDetail{}, err
		}
		approver = slices.Contains(permissions, auth.ApprovePurchases)
	}
	d := RequestDetail{RequestCore: core, AllowedTransitions: []string{}}
	// Every officer may read the request, but only those allowed to open its receipts get
	// their links.
	for i := range d.Attachments {
		if !canOpenReceipt(viewer, approver, d.Attachments[i].UploadedBy.ID, r.RequesterID) {
			d.Attachments[i].URL = nil
		}
	}
	d.CanEdit = viewer != nil && viewer.ID == r.RequesterID && r.Status == "draft"
	if viewer == nil {
		return d, nil
	}
	for _, to := range purchases.NextStatuses(r.Type, r.Status) {
		move := decideMove(r, viewer, approver, to, tol)
		if move.Refusal != purchases.Allowed {
			d.OtherApproverNeeded = d.OtherApproverNeeded || move.Refusal == purchases.TokenFiled
			continue
		}
		d.AllowedTransitions = append(d.AllowedTransitions, to)
		if move.MaxCents != nil {
			d.MaxSettlementCents = move.MaxCents
		}
	}
	return d, nil
}

// savedRequest is a purchase write's answer: the request, with the moves its officer has now. They
// may have lost some since they sent it.
func (c *Ctx) savedRequest(w *store.Queries, r *store.Request) (RequestDetail, error) {
	cat, err := loadCatalog(c.Context(), w, true)
	if err != nil {
		return RequestDetail{}, err
	}
	u, err := cat.user(c.User.ID)
	if err != nil {
		return RequestDetail{}, err
	}
	return requestDetail(c.Context(), w, cat, r, u, c.S.cfg.Tolerance)
}

func decideMove(r *store.Request, u *store.User, approver bool, to string, tol purchases.Tolerance) purchases.Decision {
	return purchases.Decide(purchases.Request{Type: r.Type, Status: r.Status, RequesterID: r.RequesterID, TotalCents: r.TotalCents},
		purchases.Officer{ID: u.ID, Approver: approver, Owner: u.IsOwner, FiledByToken: slices.Contains(r.TokenCreators, u.ID)}, to, tol)
}

// moveRefused is the answer to a move that purchases.Decide refuses.
func moveRefused(why purchases.Refusal, owner bool, action, from, to string) error {
	switch why {
	case purchases.Allowed:
		return nil
	case purchases.NotRequester:
		return forbidden("Only requester may submit")
	case purchases.NotApprover:
		return forbidden("Requires permission: " + string(auth.ApprovePurchases))
	case purchases.OwnApproval:
		if action == "transition" {
			return forbidden("Another purchase approver must send your request back")
		}
		return forbidden("You cannot approve your own request")
	case purchases.OwnPayout:
		return forbidden("Another purchase approver must settle or close your request")
	case purchases.TokenFiled:
		say := "A service token you created filed this request, so another purchase approver must approve, settle or close it. "
		if owner {
			say += "An amount over the approved estimate needs another owner. "
		}
		return forbidden(say + "If nobody else can, give another officer Approve purchases in Settings, under Teams.")
	}
	return fail(409, "invalid_transition", fmt.Sprintf("Cannot move %s to %s", from, to))
}

// requestSnapshot is the audit image of a request (camelCase, like the v1 rows), and what
// historical finance reports read back to reconstruct past statuses.
func requestSnapshot(r *store.Request) map[string]any {
	return map[string]any{
		"id": r.ID, "number": r.Number, "requesterId": r.RequesterID, "type": r.Type, "title": r.Title, "vendor": r.Vendor,
		"itemUrl": r.ItemURL, "quantity": r.Quantity, "unitCostCents": r.UnitCostCents, "taxShipCents": r.TaxShipCents,
		"totalCents": r.TotalCents, "actualTotalCents": r.ActualTotalCents, "expenseAccountId": r.ExpenseAccountID, "fundId": r.FundID,
		"eventId": r.EventID, "functionalClass": r.FunctionalClass, "justification": r.Justification, "neededBy": r.NeededBy,
		"status": r.Status, "submittedAt": isoPtr(r.SubmittedAt), "decidedAt": isoPtr(r.DecidedAt),
		"createdAt": isoMs(int64(r.CreatedAt)), "updatedAt": isoMs(int64(r.UpdatedAt)),
	}
}

func jobSnapshot(j *store.Job) map[string]any {
	return map[string]any{
		"id": j.ID, "requestId": j.RequestID, "status": j.Status, "claimedByTokenId": j.ClaimedByTokenID, "claimedAt": isoPtr(j.ClaimedAt),
		"attempts": j.Attempts, "lastError": j.LastError, "createdAt": isoMs(int64(j.CreatedAt)), "updatedAt": isoMs(int64(j.UpdatedAt)),
	}
}

// eventSnapshot leaves out what meeting notes added: the audit log would keep it after they turn
// private or are deleted.
func eventSnapshot(e *store.Event) map[string]any {
	return map[string]any{
		"id": e.ID, "lumaId": e.LumaID, "name": e.Name, "startsAt": e.StartsAt, "endsAt": e.EndsAt, "location": e.Location, "url": e.URL,
		"hostUserId": e.HostUserID, "status": e.Status, "description": meetingnotes.Hidden(e.Description), "lumaDescription": e.LumaDescription, "capacity": e.Capacity, "hostSubteamId": e.HostSubteamID,
		"lumaUrl": e.LumaURL, "notionUrl": e.NotionURL, "designNeed": e.DesignNeed, "hasCover": e.CoverUpdatedAt != nil,
		"tentativeFrom": e.TentativeFrom, "tentativeTo": e.TentativeTo,
		"createdAt": isoMs(int64(e.CreatedAt)), "updatedAt": isoMs(int64(e.UpdatedAt)),
	}
}

func userSnapshot(u *store.User) map[string]any {
	return map[string]any{
		"id": u.ID, "discordId": u.DiscordID, "name": u.Name, "email": u.Email, "schoolEmail": u.SchoolEmail, "personalEmail": u.PersonalEmail, "usePersonalEmail": u.AccessUsePersonal, "accessEmail": u.AccessEmail, "avatarUrl": u.AvatarURL, "role": u.Role, "isOwner": u.IsOwner, "active": u.Active, "title": u.Title,
		"lastLoginAt": isoPtr(u.LastLoginAt), "createdAt": isoMs(int64(u.CreatedAt)), "updatedAt": isoMs(int64(u.UpdatedAt)),
	}
}

func optOf[T any](f validate.Field[T]) store.Opt[T] {
	return store.Opt[T]{V: f.V, Set: f.Set, Null: f.Null}
}

// canOpenReceipt: receipts carry card digits and addresses, so the uploader, the request's
// requester and anyone with Approve purchases may open them; other officers see only the file's metadata.
func canOpenReceipt(viewer *store.User, approver bool, uploadedBy, requesterID string) bool {
	if viewer == nil {
		return false
	}
	return approver || viewer.ID == uploadedBy || viewer.ID == requesterID
}
