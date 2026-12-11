package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Importing guests as people: the CSV import's report, the name matches and possible
// duplicate events that wait for an officer (Members → Needs review), and their answers.
// The matching rules are in store/people.go.

// What became of an uploaded file.
const (
	importPreviewed       = "previewed"
	importImported        = "imported"
	importHeld            = "held"
	importAlreadyImported = "already_imported"
)

type csvImportResult struct {
	// EventID is nil while no event exists: a preview of a new event, or a held import.
	EventID        *string          `json:"eventId"`
	Kind           string           `json:"kind"`
	DryRun         bool             `json:"dryRun"`
	Status         string           `json:"status"`
	Rows           int              `json:"rows"`
	Created        int              `json:"created"`
	Updated        int              `json:"updated"`
	Skipped        int              `json:"skipped"`
	Errors         []rowError       `json:"errors"`
	Metrics        EventCounts      `json:"metrics"`
	People         *importPeople    `json:"people"`
	NameMatches    []matchReviewDTO `json:"nameMatches"`
	Hold           *eventHoldDTO    `json:"hold"`
	PreviousImport *previousImport  `json:"previousImport"`
}

// importPeople sorts every guest in a file into one group.
type importPeople struct {
	Members         int `json:"members"`
	Reviews         int `json:"reviews"`
	AttendeesNew    int `json:"attendeesNew"`
	AttendeesKnown  int `json:"attendeesKnown"`
	AlreadyImported int `json:"alreadyImported"`
}

type previousImport struct {
	At string  `json:"at"`
	By *string `json:"by"`
}

type matchReviewDTO struct {
	ID        *string        `json:"id"` // nil in a preview: nothing is saved to answer yet
	Email     string         `json:"email"`
	GuestName string         `json:"guestName"`
	Events    int            `json:"events"`
	Member    matchMemberDTO `json:"member"`
}

type matchMemberDTO struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Email    *string `json:"email"`
	JoinDate string  `json:"joinDate"`
}

type eventHoldDTO struct {
	ID        *string       `json:"id"` // nil in a preview
	FileName  string        `json:"fileName"`
	Rows      int           `json:"rows"`
	Name      string        `json:"name"`
	StartsAt  string        `json:"startsAt"`
	Candidate *holdEventDTO `json:"candidate"` // nil when that event was deleted since
	CreatedBy *string       `json:"createdBy"`
	CreatedAt string        `json:"createdAt"`
}

type holdEventDTO struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	StartsAt string `json:"startsAt"`
}

func matchReviews(rs []store.MatchReview) []matchReviewDTO {
	out := make([]matchReviewDTO, 0, len(rs))
	for _, r := range rs {
		out = append(out, matchReviewDTO{&r.ID, r.Email, r.GuestName, r.Events, matchMemberDTO{r.MemberID, r.MemberName, r.MemberEmail, r.MemberJoined}})
	}
	return out
}

func eventHold(h store.EventHold) eventHoldDTO {
	d := eventHoldDTO{ID: &h.ID, FileName: h.FileName, Rows: h.Rows, Name: h.Name, StartsAt: h.StartsAt, CreatedBy: h.CreatedByName, CreatedAt: isoMs(h.CreatedAt)}
	if h.CandidateID != nil {
		d.Candidate = &holdEventDTO{*h.CandidateID, deref(h.CandidateName), deref(h.CandidateStarts)}
	}
	return d
}

func previewHold(b store.ImportBatch, twin *store.Event, name, startsAt string) *eventHoldDTO {
	return &eventHoldDTO{FileName: b.FileName, Rows: b.Rows, Name: name, StartsAt: startsAt, Candidate: &holdEventDTO{twin.ID, twin.Name, twin.StartsAt}, CreatedBy: b.CreatedByName, CreatedAt: isoMs(b.CreatedAt)}
}

// newCSVBatch identifies an uploaded file by its bytes, so a second upload is recognised.
func newCSVBatch(text, name string, rows int, by *store.User, now int64) store.ImportBatch {
	sum := sha256.Sum256([]byte(text))
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	b := store.ImportBatch{ID: auth.UUID(), SHA256: hex.EncodeToString(sum[:]), FileName: name, Rows: rows, CreatedAt: now}
	if by != nil {
		b.CreatedBy, b.CreatedByName = &by.ID, &by.Name
	}
	return b
}

// csvGuests collapses duplicate emails to the last row, keeping first-seen order.
func csvGuests(rows []luma.Guest) []store.GuestIn {
	at := map[string]int{}
	out := []store.GuestIn{}
	for _, g := range rows {
		in := store.GuestIn{Email: g.Email, Name: g.Name, LumaGuestID: g.LumaGuestID, ApprovalStatus: g.ApprovalStatus, RegisteredAt: msOf(g.RegisteredAt), CheckedInAt: msOf(g.CheckedInAt)}
		if i, ok := at[g.Email]; ok {
			out[i] = in
			continue
		}
		at[g.Email] = len(out)
		out = append(out, in)
	}
	return out
}

// csvReflections collapses duplicate emails the same way.
func csvReflections(rows []luma.Reflection) []store.ReflectionIn {
	at := map[string]int{}
	out := []store.ReflectionIn{}
	for _, r := range rows {
		t, _ := luma.ParseInstant(r.SubmittedAt)
		in := store.ReflectionIn{Email: r.Email, SubmittedAt: t.UnixMilli()}
		if i, ok := at[r.Email]; ok {
			out[i] = in
			continue
		}
		at[r.Email] = len(out)
		out = append(out, in)
	}
	return out
}

func insertLumaEvent(ctx context.Context, w *store.Queries, lumaID, name, startsAt string, now int64) (string, error) {
	id := auth.UUID()
	return id, w.InsertEvent(ctx, store.Event{ID: id, LumaID: &lumaID, Name: name, StartsAt: startsAt, CreatedAt: store.Ms(now), UpdatedAt: store.Ms(now)})
}

// importGuests applies a guest file to an event, or nothing when the event has that file.
// b is a new upload, or a held one an officer just decided.
func (c *Ctx) importGuests(ctx context.Context, w *store.Queries, eventID string, b store.ImportBatch, guests []store.GuestIn, errs []rowError) (csvImportResult, error) {
	res := csvImportResult{EventID: &eventID, Kind: "luma_guests", Status: importImported, NameMatches: []matchReviewDTO{}}
	prev, err := w.AppliedBatch(ctx, eventID, b.SHA256)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return res, err
	}
	var duplicateOf *string
	wasHeld := b.Status == "held"
	b.EventID, b.Status = &eventID, "applied"
	if err == nil {
		duplicateOf, b.DuplicateOf, b.Status = &prev.ID, &prev.ID, "duplicate"
	}
	switch {
	case wasHeld:
		err = w.FinishImportBatch(ctx, b.ID, eventID, duplicateOf)
	case len(guests) > 0: // a file with no readable row is not an import to remember
		err = w.InsertImportBatch(ctx, b)
	default:
		err = nil
	}
	if err != nil {
		return res, err
	}
	if duplicateOf != nil {
		res.Status = importAlreadyImported
		res.PreviousImport = &previousImport{At: isoMs(prev.CreatedAt), By: prev.CreatedByName}
		res.People = &importPeople{AlreadyImported: len(guests)}
		res.Skipped = b.Rows - len(guests)
		return res, c.importMetrics(ctx, w, &res, errs, b.Rows)
	}
	got, err := w.AttachGuests(ctx, eventID, guests, store.GuestSource{Kind: store.SourceCSV, BatchID: &b.ID}, c.S.nowMs())
	if err != nil {
		return res, err
	}
	res.Created, res.Updated, res.Skipped = got.Created, got.Updated, b.Rows-got.Created-got.Updated
	res.People = &importPeople{got.Members, got.Reviews, got.AttendeesNew, got.AttendeesKnown, got.AlreadyImported}
	res.NameMatches = matchReviews(got.Matches)
	if len(guests) > 0 {
		if err := w.SetBatchCounts(ctx, b.ID, res.People); err != nil {
			return res, err
		}
		if err := c.publishOnLumaImport(ctx, w, eventID); err != nil {
			return res, err
		}
	}
	if err := c.audit(ctx, w, "event.imported", "event", eventID, nil, map[string]any{"kind": res.Kind, "created": res.Created, "updated": res.Updated, "errors": errs, "people": res.People}); err != nil {
		return res, err
	}
	return res, c.finishImport(ctx, w, &res, errs, b.Rows)
}

// finishImport adds the event's figures and puts a new event on the Events calendar.
func (c *Ctx) finishImport(ctx context.Context, w *store.Queries, res *csvImportResult, errs []rowError, rows int) error {
	if err := c.importMetrics(ctx, w, res, errs, rows); err != nil {
		return err
	}
	return c.S.projectOrgEvent(ctx, w, *res.EventID)
}

func (c *Ctx) importMetrics(ctx context.Context, w *store.Queries, res *csvImportResult, errs []rowError, rows int) error {
	counts, err := w.EventCounts(ctx, *res.EventID)
	res.Rows, res.Errors, res.Metrics = rows, errs, eventCounts(counts[*res.EventID])
	return err
}

// preview turns a rolled-back import into its dry-run report: what it named does not exist.
func (r *csvImportResult) preview(newEvent bool) {
	r.DryRun, r.Status = true, importPreviewed
	if newEvent {
		r.EventID = nil
	}
	for i := range r.NameMatches {
		r.NameMatches[i].ID = nil
	}
}

// holdImport keeps a file whose event may already exist; nothing else is written.
func (c *Ctx) holdImport(ctx context.Context, w *store.Queries, b store.ImportBatch, twin *store.Event, lumaID, name, startsAt string, errs []rowError) (csvImportResult, error) {
	h, err := w.HoldImport(ctx, b, twin.ID, lumaID, name, startsAt)
	if err != nil {
		return csvImportResult{}, err
	}
	dto := eventHold(*h)
	res := csvImportResult{Kind: "luma_guests", Status: importHeld, Rows: b.Rows, Skipped: b.Rows - len(b.Held), Errors: errs, Metrics: eventCounts(nil), NameMatches: []matchReviewDTO{}, Hold: &dto}
	return res, c.audit(ctx, w, "event.import_held", "event", twin.ID, nil, map[string]any{"hold": h.ID, "name": name, "startsAt": startsAt, "lumaId": lumaID, "rows": b.Rows})
}

// mergeAttendees moves guests who are members now into their member history. It runs in the
// same transaction as the member change.
func (c *Ctx) mergeAttendees(ctx context.Context, q *store.Queries) error {
	_, err := q.MergeAttendees(ctx, c.auditActor())
	return err
}

// peopleReviews lists what waits for an officer: name matches and possible duplicate events.
func (c *Ctx) peopleReviews() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	ctx := c.Context()
	matches, holds := []matchReviewDTO{}, []eventHoldDTO{}
	err := c.S.db.ReadTx(ctx, func(q *store.Queries) error {
		rs, err := q.PendingReviews(ctx)
		if err != nil {
			return err
		}
		matches = matchReviews(rs)
		hs, err := q.PendingHolds(ctx)
		for _, h := range hs {
			holds = append(holds, eventHold(h))
		}
		return err
	})
	if err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, map[string]any{"matches": matches, "holds": holds})
	return nil
}

func (c *Ctx) decision(yes, no string) (bool, error) {
	var d validate.Field[string]
	err := c.jsonBody(func(r *validate.Reader) {
		d = r.Str("decision", validate.S{Req: true, Enum: []string{yes, no}})
	})
	return d.V == yes, err
}

// matchReviewDecide answers "is this guest that member?".
func (c *Ctx) matchReviewDecide() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	confirm, err := c.decision("confirm", "reject")
	if err != nil {
		return err
	}
	ctx := c.Context()
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		return w.DecideReview(ctx, c.R.PathValue("id"), confirm, c.auditActor())
	})
	if errors.Is(err, store.ErrDecided) {
		return conflict("This match was already decided")
	}
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

// eventHoldResolve answers "is this the same event?" and runs the import that waited.
func (c *Ctx) eventHoldResolve() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	same, err := c.decision("same", "different")
	if err != nil {
		return err
	}
	ctx := c.Context()
	var result csvImportResult
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		h, err := w.EventHold(ctx, c.R.PathValue("id"))
		if err != nil {
			return err
		}
		if h.Status != "pending" {
			return conflict("This import was already decided")
		}
		b, err := w.HeldImport(ctx, h.BatchID)
		if err != nil {
			return err
		}
		// The Luma event may have arrived another way while the file waited.
		known, err := eventForLuma(ctx, w, h.LumaID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		now := c.S.nowMs()
		id := ""
		switch {
		case same && h.CandidateID == nil:
			return conflict("That event was deleted. Choose Different event to import into a new one.")
		case same && known != nil && known.ID != *h.CandidateID:
			return conflict("This Luma event is in the dashboard as its own event now. Choose Different event to import into it.")
		case same:
			id = *h.CandidateID
			e, err := w.EventByID(ctx, id)
			if err != nil {
				return err
			}
			if e.LumaID == nil {
				if err := w.UpdateEvent(ctx, id, store.EventPatch{LumaID: store.Opt[string]{Set: true, V: h.LumaID}}, now); err != nil {
					return err
				}
			}
		case known != nil:
			id = known.ID
		default:
			if id, err = insertLumaEvent(ctx, w, h.LumaID, h.Name, h.StartsAt, now); err != nil {
				return err
			}
		}
		if err := w.CloseHold(ctx, h.ID, same, c.auditActor().ActorUserID, now); err != nil {
			return err
		}
		if err := c.audit(ctx, w, "event.import_resolved", "event", id, nil, map[string]any{"hold": h.ID, "sameEvent": same, "candidate": h.CandidateID}); err != nil {
			return err
		}
		result, err = c.importGuests(ctx, w, id, *b, b.Held, []rowError{})
		return err
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, result)
	return nil
}
