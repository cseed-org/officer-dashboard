package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/money"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/purchases"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

var bearerRE = regexp.MustCompile(`(?i)^Bearer ([^\s]+)$`)

// authenticateToken checks the Bearer service token and its scope. Reads leave token
// state unchanged, except a bot's (tokenUsed); mutations stamp last_used_at inside their own transaction.
func (c *Ctx) authenticateToken(scope string) (*store.ServiceToken, error) {
	t, err := c.serviceTokenIn(c.S.db.Read(), scope)
	if err == nil {
		c.Token, c.User = t, nil
	}
	return t, err
}

// serviceTokenIn also runs inside mutation transactions: a slow body cannot
// outlive revocation, expiry, a scope change or its creator's authority.
func (c *Ctx) serviceTokenIn(q *store.Queries, scope string) (*store.ServiceToken, error) {
	t, creator, err := c.liveTokenIn(q)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(t.Scopes, scope) {
		return nil, forbidden("Service token lacks required scope")
	}
	if permission := serviceScopePermission(scope); permission != "" && !hasPermission(c.Context(), q, creator, permission) {
		return nil, forbidden("Service token creator lacks the permission for this scope")
	}
	return t, nil
}

// botTokenIn accepts any token that belongs to one bot, and says which.
func (c *Ctx) botTokenIn(q *store.Queries) (*store.ServiceToken, string, error) {
	t, _, err := c.liveTokenIn(q)
	if err != nil {
		return nil, "", err
	}
	bot := botOf(t.Scopes)
	if bot == "" {
		return nil, "", forbidden("This service token doesn't belong to one bot")
	}
	return t, bot, nil
}

// liveTokenIn is the request's token, whatever its scopes, and who created it.
func (c *Ctx) liveTokenIn(q *store.Queries) (*store.ServiceToken, *store.User, error) {
	m := bearerRE.FindStringSubmatch(c.R.Header.Get("Authorization"))
	if m == nil {
		return nil, nil, fail(401, "unauthenticated", "Service token required")
	}
	t, err := q.TokenByHash(c.Context(), auth.SHA256Hex(m[1]))
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, fail(401, "unauthenticated", "Invalid or expired service token")
	}
	if err != nil {
		return nil, nil, err
	}
	if t.RevokedAt != nil || (t.ExpiresAt != nil && *t.ExpiresAt <= c.S.nowMs()) {
		return nil, nil, fail(401, "unauthenticated", "Invalid or expired service token")
	}
	// A token acts with its creator's authority: it is refused while the creator
	// lacks that authority, even if the revocation on deactivation was somehow missed.
	creator, err := q.UserByID(c.Context(), t.CreatedBy)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, nil, err
	}
	if creator == nil || !hasPermission(c.Context(), q, creator, auth.AuditLogAndTokens) {
		return nil, nil, fail(401, "unauthenticated", "Invalid or expired service token")
	}
	return t, creator, nil
}

func serviceScopePermission(scope string) auth.Permission {
	switch scope {
	case "agent:jobs":
		return auth.ApprovePurchases
	case "ingest:buildspace", "bot:launchpad-roles":
		return auth.ManageLaunchpad
	case "bot:settings":
		return auth.ManageConnections
	case "dobby:write", "dobby:requests":
		return auth.Admin // the token acts as any officer Dobby names
	default:
		return ""
	}
}

var jobStatuses = []string{"queued", "claimed", "held", "done", "failed", "cancelled"}

func (c *Ctx) jobView(cat *catalog, q *store.Queries, j *store.Job) (FulfillmentJob, error) {
	views, err := c.jobViews(cat, q, []store.Job{*j})
	if err != nil {
		return FulfillmentJob{}, err
	}
	return views[0], nil
}

func (c *Ctx) agentJobs() error {
	tok, err := c.authenticateToken("agent:jobs")
	if err != nil {
		return err
	}
	var status string
	if err := c.query(func(r *validate.Reader) {
		status = r.Str("status", validate.S{Enum: jobStatuses, HasDef: true, Default: "queued"}).V
	}); err != nil {
		return err
	}
	ctx := c.Context()
	q := c.S.db.Read()
	jobs, err := q.JobsByStatus(ctx, status, tok.CreatedBy)
	if err != nil {
		return err
	}
	cat, err := loadCatalog(ctx, q, true)
	if err != nil {
		return err
	}
	out, err := c.jobViews(cat, q, jobs)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"jobs": out})
	return nil
}

func (c *Ctx) jobViews(cat *catalog, q *store.Queries, jobs []store.Job) ([]FulfillmentJob, error) {
	ids := make([]string, 0, len(jobs))
	for _, j := range jobs {
		ids = append(ids, j.RequestID)
	}
	details, err := q.RequestDetails(c.Context(), ids)
	if err != nil {
		return nil, err
	}
	out := []FulfillmentJob{}
	for _, j := range jobs {
		r := details.Requests[j.RequestID]
		if r == nil {
			return nil, notFoundErr("Record not found")
		}
		core, err := makeRequestCore(cat, r, details.Approvals[r.ID], details.Attachments[r.ID], details.Entries[r.ID], details.Held[r.ID])
		if err != nil {
			return nil, err
		}
		out = append(out, FulfillmentJob{ID: j.ID, Status: j.Status, Attempts: j.Attempts, Request: core, CreatedAt: isoMs(int64(j.CreatedAt)), ClaimedAt: isoPtr(j.ClaimedAt)})
	}
	return out, nil
}

type completeInput struct {
	Outcome string
	Done    settlement
	Notes   string
	Error   string
	Raw     map[string]any // stored as the job's result_json
}

func readComplete(r *validate.Reader) completeInput {
	out := completeInput{Outcome: r.Str("outcome", validate.S{Req: true, Enum: []string{"done", "failed"}}).V}
	switch out.Outcome {
	case "done":
		out.Done.ActualCents = r.Int("actualTotalCents", validate.I{Req: true, Min: validate.Lo(0)}).V
		out.Done.Attachments = r.Strings("attachmentIds", false, 0, 20, nil, 64)
		out.Done.OrderRef = r.Str("orderReference", validate.S{Max: 200}).V
		out.Notes = r.Str("notes", validate.S{Max: 2000}).V
		out.Done.Comment = out.Notes
		ids := out.Done.Attachments
		if ids == nil {
			ids = []string{}
		}
		out.Raw = map[string]any{"outcome": "done", "actualTotalCents": out.Done.ActualCents, "attachmentIds": ids}
		if out.Done.OrderRef != "" {
			out.Raw["orderReference"] = out.Done.OrderRef
		}
		if out.Notes != "" {
			out.Raw["notes"] = out.Notes
		}
	case "failed":
		out.Error = r.Str("error", validate.S{Req: true, Min: 1, Max: 2000}).V
		out.Raw = map[string]any{"outcome": "failed", "error": out.Error}
	}
	return out
}

func (c *Ctx) agentJobClaim() error {
	tok, err := c.authenticateToken("agent:jobs")
	if err != nil {
		return err
	}
	ctx := c.Context()
	var view FulfillmentJob
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		tok, err = c.serviceTokenIn(w, "agent:jobs")
		if err != nil {
			return err
		}
		j, err := w.JobByID(ctx, c.R.PathValue("id"))
		if err != nil {
			return err
		}
		r, err := w.RequestByID(ctx, j.RequestID)
		if err != nil {
			return err
		}
		if j.Status != "queued" || r.Status != "approved" {
			return conflict("Job is not available to claim")
		}
		if j.Attempts >= 3 {
			return conflict("Job reached three attempts; someone who can approve purchases must resolve the request manually")
		}
		if r.RequesterID == tok.CreatedBy {
			return conflict("This token's creator requested the purchase; a token made by someone else must buy it")
		}
		if slices.Contains(r.TokenCreators, tok.CreatedBy) {
			return conflict("This token's creator also created the token that filed this purchase; a token made by someone else must buy it")
		}
		now := c.S.nowMs()
		before := jobSnapshot(j)
		j.Status, j.ClaimedByTokenID, j.ClaimedAt, j.Attempts, j.UpdatedAt = "claimed", &tok.ID, &now, j.Attempts+1, store.Ms(now)
		if err := w.SetRequestStatus(ctx, r.ID, store.StatusChange{Status: "fulfilling", UpdatedAt: now}); err != nil {
			return err
		}
		if err := w.SaveJob(ctx, *j); err != nil {
			return err
		}
		if err := w.TouchToken(ctx, tok.ID, now); err != nil {
			return err
		}
		if err := c.audit(ctx, w, "job.claimed", "fulfillment_job", j.ID, before, jobSnapshot(j)); err != nil {
			return err
		}
		cat, err := loadCatalog(ctx, w, true)
		if err != nil {
			return err
		}
		view, err = c.jobView(cat, w, j)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"job": view})
	return nil
}

func (c *Ctx) agentJobComplete() error {
	tok, err := c.authenticateToken("agent:jobs")
	if err != nil {
		return err
	}
	var in completeInput
	if err := c.jsonBody(func(r *validate.Reader) { in = readComplete(r) }); err != nil {
		return err
	}
	ctx := c.Context()
	var view FulfillmentJob
	var heldMsg string
	var heldNote *notify.Event
	var doneReq *store.Request
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		tok, err = c.serviceTokenIn(w, "agent:jobs")
		if err != nil {
			return err
		}
		j, err := w.JobByID(ctx, c.R.PathValue("id"))
		if err != nil {
			return err
		}
		r, err := w.RequestByID(ctx, j.RequestID)
		if err != nil {
			return err
		}
		if j.Status != "claimed" || j.ClaimedByTokenID == nil || *j.ClaimedByTokenID != tok.ID || r.Status != "fulfilling" {
			return conflict("Only the token holding this active claim may complete it")
		}
		now := c.S.nowMs()
		// A held completion commits too, so the token is stamped before the hold below.
		if err := w.TouchToken(ctx, tok.ID, now); err != nil {
			return err
		}
		before := jobSnapshot(j)
		raw, _ := json.Marshal(in.Raw)
		result := string(raw)
		ceiling := purchases.MaxAgentSettlementCents(r.TotalCents, c.S.cfg.Tolerance)
		switch {
		// Automation may not book more than the approved estimate plus tolerance. The
		// attempt is recorded and the request stays `fulfilling` for an owner to settle:
		// approvers share this ceiling (purchases.Decide).
		case in.Outcome == "done" && in.Done.ActualCents > ceiling:
			heldMsg = fmt.Sprintf("Actual %s is over the approved %s plus tolerance (max %s). Held for an owner to settle.",
				money.Format(in.Done.ActualCents), money.Format(r.TotalCents), money.Format(ceiling))
		// The requester never settles their own request (M1), including through a token they
		// created. Claims refuse this; one made before that rule is held for someone else to settle.
		case r.RequesterID == tok.CreatedBy:
			heldMsg = "This token's creator requested the purchase; held for someone else who can approve purchases to settle"
		case slices.Contains(r.TokenCreators, tok.CreatedBy):
			heldMsg = "This token's creator also created the token that filed this purchase; held for someone else who can approve purchases to settle"
		}
		if heldMsg != "" {
			// Terminal for the agent: the claim is cleared and the job is out of `queued`,
			// so neither a later complete/failed nor a claim can re-queue it and trigger a
			// second purchase.
			j.Status, j.ClaimedByTokenID, j.ClaimedAt, j.LastError, j.ResultJSON, j.UpdatedAt = "held", nil, nil, &heldMsg, &result, store.Ms(now)
			if err := w.SaveJob(ctx, *j); err != nil {
				return err
			}
			if err := c.audit(ctx, w, "job.held_for_review", "fulfillment_job", j.ID, before, jobSnapshot(j)); err != nil {
				return err
			}
			heldNote = &notify.Event{Type: "request.held", RequestID: r.ID, Number: r.Number, Title: r.Title,
				AttemptedCents: notify.Cents(in.Done.ActualCents), ApprovedCents: notify.Cents(r.TotalCents), Reason: heldMsg}
			return nil // commit the hold, then answer 409 below
		}
		j.ResultJSON, j.UpdatedAt = &result, store.Ms(now)
		var reqChange store.StatusChange
		if in.Outcome == "failed" {
			j.Status = "failed"
			if j.Attempts < 3 {
				j.Status = "queued"
			}
			j.ClaimedByTokenID, j.ClaimedAt = nil, nil
			j.LastError = &in.Error
			reqChange = store.StatusChange{Status: "approved", UpdatedAt: now}
		} else {
			j.Status, j.LastError = "done", nil
			if err := c.settleWrites(ctx, w, r, in.Done); err != nil {
				return err
			}
			a := in.Done.ActualCents
			reqChange = store.StatusChange{Status: "fulfilled", UpdatedAt: now, ActualTotalCents: &a}
		}
		if err := w.SetRequestStatus(ctx, r.ID, reqChange); err != nil {
			return err
		}
		if err := w.SaveJob(ctx, *j); err != nil {
			return err
		}
		if err := c.audit(ctx, w, "job."+j.Status, "fulfillment_job", j.ID, before, jobSnapshot(j)); err != nil {
			return err
		}
		if j.Status == "done" {
			doneReq, err = w.RequestByID(ctx, r.ID)
			if err != nil {
				return err
			}
		}
		cat, err := loadCatalog(ctx, w, true)
		if err != nil {
			return err
		}
		view, err = c.jobView(cat, w, j)
		return err
	})
	if err != nil {
		return err
	}
	if heldNote != nil {
		c.S.sendPurchaseNotice(ctx, heldNote.Type, *heldNote, c.S.link(requestPage(heldNote.RequestID), c.R))
		return conflict(heldMsg)
	}
	if doneReq != nil {
		c.notify(doneReq, "status", "")
	}
	writeJSON(c.W, 200, map[string]any{"job": view})
	return nil
}
