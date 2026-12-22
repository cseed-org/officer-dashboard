package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cloudflare"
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
	importDiscarded       = "discarded" // a held file an officer threw away
	importSeparate        = "separate"  // two events an officer said are different; nothing was imported
)

// csvMaxRows is the ingest API's limit. Everyone else's changes wait while a file is imported.
const csvMaxRows = 5000

type csvImportResult struct {
	// EventID is nil while no event exists: a preview of a new event, or a held import.
	EventID        *string          `json:"eventId"`
	Event          *holdEventDTO    `json:"event"`  // the event EventID is
	Chosen         *chosenDTO       `json:"chosen"` // why the file goes there, when an officer said so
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
	SharedNames    []sharedNameDTO  `json:"sharedNames"`
	SimilarEvent   *similarEventDTO `json:"similarEvent"` // previews of a new event only
	Hold           *eventHoldDTO    `json:"hold"`
	PreviousImport *previousImport  `json:"previousImport"`
	Waiting        *waitingFiles    `json:"waiting,omitempty"`
}

// waitingFiles is what came in besides this file: those that waited for the same answer.
type waitingFiles struct {
	Files  int `json:"files"`
	Guests int `json:"guests"` // new ones
}

// arrived counts a file that waited.
func (w *waitingFiles) arrived(r csvImportResult) *waitingFiles {
	if w == nil {
		w = &waitingFiles{}
	}
	w.Files++
	if r.Kind == store.KindGuests {
		w.Guests += r.Created
	}
	return w
}

// importPeople sorts every guest in a file into one group.
type importPeople struct {
	Members         int `json:"members"`
	Reviews         int `json:"reviews"`
	AttendeesNew    int `json:"attendeesNew"`
	AttendeesKnown  int `json:"attendeesKnown"`
	AlreadyImported int `json:"alreadyImported"`
	// Erased were left out: members deleted for good, known by their Luma guest id.
	Erased int `json:"erased,omitempty"`
}

type previousImport struct {
	At string  `json:"at"`
	By *string `json:"by"`
}

// chosenDTO is an officer's answer that a Luma event is one the dashboard has.
type chosenDTO struct {
	ID string  `json:"id"` // the hold that keeps the answer
	At string  `json:"at"`
	By *string `json:"by"`
}

type matchReviewDTO struct {
	ID        *string        `json:"id"` // nil in a preview: nothing is saved to answer yet
	Email     string         `json:"email"`
	GuestName string         `json:"guestName"`
	Events    int            `json:"events"`
	Member    matchMemberDTO `json:"member"`
	// AttendeeID opens the guest's own page; nil in a preview.
	AttendeeID *string `json:"attendeeId"`
}

type matchMemberDTO struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Email    *string `json:"email"`
	JoinDate string  `json:"joinDate"`
}

// sharedNameDTO is a guest kept as an attendee because several members have their name.
type sharedNameDTO struct {
	GuestName string `json:"guestName"`
	Email     string `json:"email"`
	Members   int    `json:"members"`
}

// similarEventDTO is an event that day with at least half of a file's people.
type similarEventDTO struct {
	holdEventDTO
	Shared int `json:"shared"`
	People int `json:"people"`
}

type eventHoldDTO struct {
	ID       *string `json:"id"` // nil in a preview
	Kind     string  `json:"kind"`
	FileName string  `json:"fileName"`
	Rows     int     `json:"rows"`
	Name     string  `json:"name"`
	StartsAt string  `json:"startsAt"`
	// EventID is the event the ingest API made without waiting. Nil when a file waits.
	EventID    *string        `json:"eventId"`
	Candidates []holdEventDTO `json:"candidates"` // without events deleted or cancelled since
	CreatedBy  *string        `json:"createdBy"`
	CreatedAt  string         `json:"createdAt"`
}

type holdEventDTO struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	StartsAt string `json:"startsAt"`
}

func matchReviews(rs []store.MatchReview) []matchReviewDTO {
	out := make([]matchReviewDTO, 0, len(rs))
	for _, r := range rs {
		out = append(out, matchReviewDTO{&r.ID, r.Email, r.GuestName, r.Events, matchMemberDTO{r.MemberID, r.MemberName, r.MemberEmail, r.MemberJoined}, r.AttendeeID})
	}
	return out
}

func holdEvents(es []store.EventRef) []holdEventDTO {
	out := make([]holdEventDTO, 0, len(es))
	for _, e := range es {
		out = append(out, holdEventDTO(e))
	}
	return out
}

func eventHold(h store.EventHold) eventHoldDTO {
	return eventHoldDTO{&h.ID, h.Kind, h.FileName, h.Rows, h.Name, h.StartsAt, h.Made, holdEvents(h.Candidates), h.CreatedByName, isoMs(h.CreatedAt)}
}

func previewHold(b store.ImportBatch, like []store.EventRef, name, startsAt string) *eventHoldDTO {
	return &eventHoldDTO{Kind: b.Kind, FileName: b.FileName, Rows: b.Rows, Name: name, StartsAt: startsAt, Candidates: holdEvents(like), CreatedBy: b.CreatedByName, CreatedAt: isoMs(b.CreatedAt)}
}

// csvText refuses a file whose names would be stored garbled: Excel's plain "CSV" is in the
// computer's own encoding, and "Unicode Text" is UTF-16.
func csvText(text string) error {
	if !strings.HasPrefix(http.DetectContentType([]byte(text[:min(len(text), 512)])), "text/") {
		return fail(422, "import_failed", "This isn't a readable CSV file. Download the guest list from Luma as CSV, or save a spreadsheet as “CSV UTF-8 (Comma delimited)”.")
	}
	if utf8.ValidString(text) && !strings.ContainsRune(text, 0) {
		return nil
	}
	return fail(422, "import_failed", "This file isn't saved as UTF-8, so names with accents would be stored wrong. Upload the CSV as Luma gave it. From Excel, use Save As and pick “CSV UTF-8 (Comma delimited)”.")
}

// newCSVBatch identifies an uploaded file by its bytes, what it is imported as and the time
// zone its times are read in, so a second upload is recognised and one after a time zone fix
// is not mistaken for it.
func newCSVBatch(kind, zone, text, name string, rows int, by *store.User, now int64) store.ImportBatch {
	sum := sha256.Sum256([]byte(kind + "\x00" + zone + "\x00" + text))
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	b := store.ImportBatch{ID: auth.UUID(), Kind: kind, SHA256: hex.EncodeToString(sum[:]), FileName: name, Rows: rows, CreatedAt: now}
	if by != nil {
		b.CreatedBy, b.CreatedByName = &by.ID, &by.Name
	}
	return b
}

// csvGuests collapses duplicate emails to the last row, keeping first-seen order. Someone
// checked in on any of their rows has come.
func csvGuests(rows []luma.Guest) []store.GuestIn {
	at := map[string]int{}
	out := []store.GuestIn{}
	for _, g := range rows {
		in := store.GuestIn{Email: g.Email, Name: g.Name, LumaGuestID: g.LumaGuestID, ApprovalStatus: g.ApprovalStatus, RegisteredAt: msOf(g.RegisteredAt), CheckedInAt: msOf(g.CheckedInAt)}
		if i, ok := at[g.Email]; ok {
			if in.CheckedInAt == nil {
				in.CheckedInAt = out[i].CheckedInAt
			}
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

// importFile applies an uploaded file to an event, or nothing when the event has that file.
// b is a new upload, or a held one an officer just decided.
func (c *Ctx) importFile(ctx context.Context, w *store.Queries, eventID string, b store.ImportBatch, errs []rowError) (csvImportResult, error) {
	res := csvImportResult{EventID: &eventID, Kind: b.Kind, Status: importImported, NameMatches: []matchReviewDTO{}, SharedNames: []sharedNameDTO{}}
	read := len(b.Guests) + len(b.Survey)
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
	case read > 0: // a file with no readable row is not an import to remember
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
		if b.Kind == store.KindGuests {
			res.People = &importPeople{AlreadyImported: read}
		}
		res.Skipped = b.Rows - read
		return res, c.importMetrics(ctx, w, &res, errs, b.Rows)
	}
	audit := map[string]any{"kind": res.Kind, "errors": errs}
	if b.Kind == store.KindGuests {
		got, err := w.AttachGuests(ctx, eventID, b.Guests, store.GuestSource{Kind: store.SourceCSV, BatchID: &b.ID, Who: c.auditActor()}, c.S.nowMs())
		if err != nil {
			return res, err
		}
		res.Created, res.Updated = got.Created, got.Updated
		res.People = &importPeople{got.Members, got.Reviews, got.AttendeesNew, got.AttendeesKnown, got.AlreadyImported, got.Erased}
		res.NameMatches = matchReviews(got.Matches)
		for _, s := range got.Shared {
			res.SharedNames = append(res.SharedNames, sharedNameDTO(s))
		}
		audit["people"] = res.People
		if read > 0 {
			if err := w.SetBatchCounts(ctx, b.ID, res.People); err != nil {
				return res, err
			}
			if err := c.publishOnLumaImport(ctx, w, eventID); err != nil {
				return res, err
			}
		}
	} else if res.Created, res.Updated, err = c.applyReflections(ctx, w, eventID, b.Survey); err != nil {
		return res, err
	}
	res.Skipped = b.Rows - res.Created - res.Updated
	audit["created"], audit["updated"] = res.Created, res.Updated
	if err := c.audit(ctx, w, "event.imported", "event", eventID, nil, audit); err != nil {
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
	if err != nil {
		return err
	}
	e, err := w.EventByID(ctx, *res.EventID)
	if err != nil {
		return err
	}
	res.Event = &holdEventDTO{e.ID, e.Name, e.StartsAt}
	res.Rows, res.Errors, res.Metrics = rows, errs, eventCounts(counts[*res.EventID])
	return nil
}

// preview turns a rolled-back import into its dry-run report: what it named does not exist.
func (r *csvImportResult) preview(newEvent bool) {
	r.DryRun, r.Status = true, importPreviewed
	if newEvent {
		r.EventID, r.Event = nil, nil
	}
	for i := range r.NameMatches {
		r.NameMatches[i].ID, r.NameMatches[i].AttendeeID = nil, nil
	}
}

// holdImport keeps a file whose event may already exist; nothing else is written.
func (c *Ctx) holdImport(ctx context.Context, w *store.Queries, b store.ImportBatch, like []store.EventRef, lumaID, name, startsAt string, errs []rowError) (csvImportResult, error) {
	h, err := w.HoldImport(ctx, b, lumaID, name, startsAt, like)
	if err != nil {
		return csvImportResult{}, err
	}
	dto := eventHold(*h)
	res := csvImportResult{Kind: b.Kind, Status: importHeld, Rows: b.Rows, Skipped: b.Rows - len(b.Guests) - len(b.Survey), Errors: errs, Metrics: eventCounts(nil), NameMatches: []matchReviewDTO{}, SharedNames: []sharedNameDTO{}, Hold: &dto}
	return res, c.audit(ctx, w, "event.import_held", "event", like[0].ID, nil, map[string]any{"hold": h.ID, "kind": b.Kind, "name": name, "startsAt": startsAt, "lumaId": lumaID, "rows": b.Rows})
}

// memberChange says what an edit of a member did to attendance.
type memberChange struct {
	moved, kept int                 // kept: events recorded under an address the edit took out
	shared      []store.SharedEmail // addresses the edit added that another member has too
}

// memberChanged moves attendance along with a member's addresses, in the same transaction as
// the edit.
func (c *Ctx) memberChanged(ctx context.Context, q *store.Queries, before, after cloudflare.Person) (ch memberChange, err error) {
	if ch.moved, err = q.MergeAttendees(ctx, c.auditActor()); err != nil {
		return ch, err
	}
	emails := func(p cloudflare.Person) (out []string) {
		for _, e := range []*string{p.UWEmail, p.CSEmail, p.PersonalEmail} {
			if e != nil && strings.TrimSpace(*e) != "" {
				out = append(out, strings.ToLower(strings.TrimSpace(*e)))
			}
		}
		return out
	}
	without := func(a, b []string) []string {
		return slices.DeleteFunc(a, func(e string) bool { return slices.Contains(b, e) })
	}
	if ch.kept, err = q.EventsLeftUnder(ctx, after.ID, without(emails(before), emails(after))); err != nil {
		return ch, err
	}
	ch.shared, err = q.EmailsAlsoOn(ctx, after.ID, without(emails(after), emails(before)))
	return ch, err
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

func (c *Ctx) decision(allowed ...string) (decision, eventID string, err error) {
	var d, e validate.Field[string]
	err = c.jsonBody(func(r *validate.Reader) {
		d = r.Str("decision", validate.S{Req: true, Enum: allowed})
		e = r.Str("eventId", validate.S{Min: 1, Max: 64})
	})
	return d.V, e.V, err
}

// matchReviewDecide answers "is this guest that member?". A yes gives the member another
// address, which takes the permission that editing a member does.
func (c *Ctx) matchReviewDecide() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	decision, _, err := c.decision("confirm", "reject")
	if err != nil {
		return err
	}
	confirm := decision == "confirm"
	ctx := c.Context()
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		if err := c.officerIn(w); err != nil {
			return err
		}
		if confirm {
			if _, err := c.canIn(w, auth.EditOfficers); err != nil {
				return err
			}
		}
		return w.DecideReview(ctx, c.R.PathValue("id"), confirm, c.auditActor())
	})
	switch {
	case errors.Is(err, store.ErrDecided):
		return conflict("This match was already decided")
	case errors.Is(err, store.ErrOutdated):
		return conflict("This question is out of date: the guest's name is no longer exactly one member's. Reload to see what still needs an answer.")
	case err != nil:
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

// eventHoldResolve answers "is this the same event?" and runs the import that waited, or
// throws the file away. "forget" takes a "same event" answer back.
func (c *Ctx) eventHoldResolve() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	decision, eventID, err := c.decision("same", "different", "discard", "forget")
	if err != nil {
		return err
	}
	if decision == "same" && eventID == "" {
		return badRequest("Say which event it is the same as (eventId)")
	}
	ctx := c.Context()
	var result csvImportResult
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		if err := c.officerIn(w); err != nil {
			return err
		}
		h, err := w.EventHold(ctx, c.R.PathValue("id"))
		if err != nil {
			return err
		}
		if decision == "forget" {
			result, err = c.forgetSame(ctx, w, h)
			return err
		}
		if h.Status != "pending" {
			return conflict("This import was already decided")
		}
		nothing := csvImportResult{EventID: h.Made, Kind: h.Kind, Rows: h.Rows, Skipped: h.Rows, Errors: []rowError{}, Metrics: eventCounts(nil), NameMatches: []matchReviewDTO{}, SharedNames: []sharedNameDTO{}}
		if h.Made != nil { // the ingest API imported it already
			if decision != "different" {
				return conflict("This event was imported automatically, so nothing waits. If it is the same event, delete or cancel one of the two.")
			}
			if err := w.CloseHold(ctx, h.ID, nil, c.auditActor().ActorUserID, c.S.nowMs()); err != nil {
				return err
			}
			result = nothing
			result.Status = importSeparate
			counts, err := w.EventCounts(ctx, *h.Made)
			if err != nil {
				return err
			}
			result.Metrics = eventCounts(counts[*h.Made])
			return c.audit(ctx, w, "event.import_resolved", "event", *h.Made, nil, map[string]any{"hold": h.ID, "sameEvent": false})
		}
		if decision == "discard" {
			if err := w.DiscardHeld(ctx, *h.BatchID); err != nil {
				return err
			}
			result = nothing
			result.Status = importDiscarded
			about := ""
			if len(h.Candidates) > 0 {
				about = h.Candidates[0].ID
			}
			return c.audit(ctx, w, "event.import_discarded", "event", about, map[string]any{"hold": h.ID, "kind": h.Kind, "name": h.Name, "startsAt": h.StartsAt, "lumaId": h.LumaID, "fileName": h.FileName, "rows": h.Rows}, nil)
		}
		id, err := c.heldEvent(ctx, w, h, decision == "same", eventID)
		if err != nil {
			return err
		}
		// The answer is about the event, so it settles every file that waits for it.
		all, err := w.HoldsFor(ctx, h.LumaID)
		if err != nil {
			return err
		}
		var waiting *waitingFiles
		for _, other := range all {
			res, err := c.importHeld(ctx, w, &other, id, decision == "same")
			if err != nil {
				return err
			}
			if other.ID == h.ID {
				result = res
			} else {
				waiting = waiting.arrived(res)
			}
		}
		result.Waiting = waiting
		if decision == "same" {
			result.Chosen, err = savedChoice(ctx, w, h.LumaID)
		}
		return err
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, result)
	return nil
}

// forgetSame takes back "this Luma event is that one", so later imports no longer go there.
func (c *Ctx) forgetSame(ctx context.Context, w *store.Queries, h *store.EventHold) (csvImportResult, error) {
	res := csvImportResult{Kind: h.Kind, Status: importSeparate, Errors: []rowError{}, Metrics: eventCounts(nil), NameMatches: []matchReviewDTO{}, SharedNames: []sharedNameDTO{}}
	if h.Status != "merged" || h.SameAs == nil {
		return res, conflict("This choice was already changed. Check the file again.")
	}
	if err := w.ForgetSame(ctx, h.LumaID, c.auditActor().ActorUserID, c.S.nowMs()); err != nil {
		return res, err
	}
	// Linked to it, by Luma Plus or by a pasted page, the event gets the imports without any answer.
	if e, _, err := eventForLuma(ctx, w, h.LumaID); err == nil && e.ID == *h.SameAs {
		return res, c.stillLinked(ctx, w, e, h.LumaID)
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return res, err
	}
	return res, c.audit(ctx, w, "event.import_answer_closed", "event", *h.SameAs, map[string]any{"lumaId": h.LumaID, "sameEvent": true}, map[string]any{"hold": h.ID, "lumaId": h.LumaID, "sameEvent": false})
}

// stillLinked refuses to take back a choice that the event's own link makes as well, with what
// undoes that link: No Luma stops Luma Plus, but a pasted page counts until it is taken out. The
// handoff kit can do that on every plan; the event form has the link only on Luma Free. Where
// Unlink alone would publish a new Luma event, No Luma comes first.
func (c *Ctx) stillLinked(ctx context.Context, w *store.Queries, e *store.Event, lumaID string) error {
	is := func(found *store.Event, err error) (bool, error) {
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return err == nil && found.ID == e.ID, err
	}
	plus, err := is(w.EventByLumaLink(ctx, lumaID))
	if err != nil {
		return err
	}
	pasted, err := is(w.EventByLumaURL(ctx, lumaPage(lumaID)))
	if err != nil {
		return err
	}
	publishes, err := c.S.luma.UnlinkPublishes(ctx, w, e)
	if err != nil {
		return err
	}
	todo := ""
	switch {
	case pasted && publishes:
		todo = " First edit the event, choose No Luma and save. Then open its handoff kit and choose Unlink."
	case plus && pasted:
		todo = " First open its handoff kit and choose Unlink, then edit the event and choose No Luma."
	case plus:
		todo = " First edit the event and choose No Luma."
	case pasted:
		todo = " First open its handoff kit and choose Unlink."
	}
	return conflict(fmt.Sprintf("“%s” is linked to this event on Luma, so its imports still go there.%s", e.Name, todo))
}

// heldEvent is the event a held file goes into: the one the officer named, or a new one.
func (c *Ctx) heldEvent(ctx context.Context, w *store.Queries, h *store.EventHold, same bool, eventID string) (string, error) {
	// The Luma event may have arrived another way while the file waited.
	known, _, err := eventForLuma(ctx, w, h.LumaID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	now := c.S.nowMs()
	switch {
	case same && !slices.ContainsFunc(h.Candidates, func(e store.EventRef) bool { return e.ID == eventID }):
		return "", conflict("That event was deleted, cancelled or is not one of the choices. Reload and choose again.")
	case same && known != nil && known.ID != eventID:
		return "", conflict("This Luma event is in the dashboard as its own event now. Choose Different event to import into it.")
	case same:
		e, err := w.EventByID(ctx, eventID)
		if err != nil {
			return "", err
		}
		return eventID, w.KeepLumaID(ctx, e, h.LumaID, now)
	case known != nil:
		return known.ID, nil
	}
	return insertLumaEvent(ctx, w, h.LumaID, h.Name, h.StartsAt, now)
}

func (c *Ctx) importHeld(ctx context.Context, w *store.Queries, h *store.EventHold, id string, same bool) (csvImportResult, error) {
	b, err := w.HeldImport(ctx, *h.BatchID)
	if err != nil {
		return csvImportResult{}, err
	}
	var sameAs *string
	if same {
		sameAs = &id
	}
	if err := w.CloseHold(ctx, h.ID, sameAs, c.auditActor().ActorUserID, c.S.nowMs()); err != nil {
		return csvImportResult{}, err
	}
	if err := c.audit(ctx, w, "event.import_resolved", "event", id, nil, map[string]any{"hold": h.ID, "sameEvent": same}); err != nil {
		return csvImportResult{}, err
	}
	return c.importFile(ctx, w, id, *b, []rowError{})
}
