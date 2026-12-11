package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Member admin: Remove (undoable for 30 days), Undo, Delete and the potential alum mark.
//
// The members database is Cloudflare D1, so Remove, Undo and Delete share one order: record the
// intent and the member's full record here, write D1, then finish here in one transaction. When
// D1 refuses, the intent is dropped and nothing has changed. When D1's answer is lost, the
// intent stays ('removing'), so the record is never lost and the action can be repeated.

const (
	memberUndoWindow = 30 * 24 * time.Hour
	// With the read-back, the D1 calls of one action stay under the server's 60-second limit.
	memberD1Timeout       = 30 * time.Second
	memberReadBackTimeout = 10 * time.Second
)

// MemberRemovalDTO is a removed member's status. State is "removing" while D1 hasn't confirmed.
type MemberRemovalDTO struct {
	PersonID  string          `json:"personId"`
	State     string          `json:"state"`
	RemovedAt string          `json:"removedAt"`
	RemovedBy *string         `json:"removedBy"`
	UndoUntil string          `json:"undoUntil"`
	Access    MemberAccessDTO `json:"access"`
}

// MemberAlumDTO is a potential alum mark.
type MemberAlumDTO struct {
	MarkedAt string  `json:"markedAt"`
	MarkedBy *string `json:"markedBy"`
	Note     *string `json:"note"`
}

// memberTarget is a member the admin actions can act on: current, or removed and still kept.
type memberTarget struct {
	person cloudflare.Person
	status *store.MemberStatus // nil for a current member
}

func (t memberTarget) state() string {
	if t.status == nil {
		return ""
	}
	return t.status.State
}

// personEmails are a member's emails, folded, without repeats.
func personEmails(people ...cloudflare.Person) []string {
	out := []string{}
	for _, p := range people {
		for _, e := range []*string{p.UWEmail, p.CSEmail, p.PersonalEmail} {
			if v := store.Fold(strings.TrimSpace(deref(e))); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

func memberName(p cloudflare.Person) string { return strings.TrimSpace(p.FirstName + " " + p.LastName) }

// snapshotOf decodes a removal's kept record.
func snapshotOf(st store.MemberStatus) (cloudflare.MemberRecord, cloudflare.Person, error) {
	var rec cloudflare.MemberRecord
	if err := json.Unmarshal([]byte(st.Snapshot), &rec); err != nil {
		return rec, cloudflare.Person{}, err
	}
	p, err := rec.Member()
	return rec, p, err
}

// loadMemberTarget finds a current or removed member; ErrNotFound once a removal's 30 days are
// over, whether or not the hourly purge has run yet.
func (s *Server) loadMemberTarget(ctx context.Context, q *store.Queries, id string) (memberTarget, error) {
	var t memberTarget
	st, err := q.MemberStatus(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return t, err
	}
	if err == nil && st.UndoUntil > s.nowMs() {
		t.status = &st
		_, t.person, err = snapshotOf(st)
		return t, err
	}
	t.person, err = q.Member(ctx, id)
	return t, err
}

func (c *Ctx) memberRemovalDTO(ctx context.Context, q *store.Queries, p cloudflare.Person, st store.MemberStatus, fresh bool) (MemberRemovalDTO, error) {
	d := MemberRemovalDTO{PersonID: st.PersonID, State: st.State, RemovedAt: isoMs(st.RemovedAt), UndoUntil: isoMs(st.UndoUntil)}
	var err error
	if d.RemovedBy, err = userName(ctx, q, st.RemovedBy); err != nil {
		return d, err
	}
	undo, err := undoOf(st)
	if err != nil {
		return d, err
	}
	d.Access, err = c.memberAccess(ctx, q, p, undo, fresh)
	return d, err
}

func userName(ctx context.Context, q *store.Queries, id *string) (*string, error) {
	if id == nil {
		return nil, nil
	}
	u, err := q.UserByID(ctx, *id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u.Name, nil
}

// ─── the D1 half ───

// lockMembers checks D1 is connected and takes the lock the member sync and edits share.
func (c *Ctx) lockMembers() (*cloudflare.Client, func(), error) {
	svc := c.S.cfg.Cloudflare
	if !svc.Client.D1Connected() {
		return nil, nil, fail(503, "internal", "Cloudflare D1 is not connected")
	}
	if !svc.Lock() {
		return nil, nil, conflict("A sync or member update is already running")
	}
	return svc.Client, svc.Unlock, nil
}

// d1Reason is why Cloudflare refused, for the officer.
func d1Reason(err error) string {
	var re *cloudflare.RejectedError
	if errors.As(err, &re) && re.Detail != "" {
		return " Cloudflare said: " + re.Detail
	}
	return ""
}

// errD1Unconfirmed means D1's answer was lost and the rows couldn't be read back either.
var errD1Unconfirmed = errors.New("D1 did not confirm the change")

// deleteFromD1 deletes a member's rows and returns nil only when D1 confirmed they are gone. Any
// other error but errD1Unconfirmed means the member is still there, with their submissions.
func deleteFromD1(ctx context.Context, d1 *cloudflare.Client, id string, rec cloudflare.MemberRecord) error {
	err := d1.DeleteMember(ctx, id)
	if err == nil {
		return nil
	}
	// A refused or unanswered batch may still have run, in part or in full: look.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), memberReadBackTimeout)
	defer cancel()
	left, readErr := d1.ReadMember(ctx, id)
	switch {
	case readErr != nil && errors.Is(err, cloudflare.ErrRejected) && errors.Is(readErr, cloudflare.ErrRejected):
		return err // the token or the database itself is refused: nothing ran
	case readErr != nil:
		return errD1Unconfirmed
	case left == nil:
		return nil
	case len(left.Submissions) < len(rec.Submissions):
		if d1.InsertSubmissions(ctx, rec.Submissions) != nil {
			return errD1Unconfirmed
		}
	}
	return err
}

// restoreToD1 writes a member's rows back and returns nil only when D1 has them all.
func restoreToD1(ctx context.Context, d1 *cloudflare.Client, id string, rec cloudflare.MemberRecord) error {
	now, err := d1.ReadMember(ctx, id)
	if err != nil {
		return err
	}
	if now == nil {
		if err = d1.InsertMember(ctx, rec); err == nil {
			return nil
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), memberReadBackTimeout)
		defer cancel()
		var readErr error
		if now, readErr = d1.ReadMember(ctx, id); readErr != nil && !errors.Is(err, cloudflare.ErrRejected) {
			return errD1Unconfirmed
		}
		if now == nil {
			return err
		}
	}
	// Already back (an earlier Undo whose answer was lost): only fill in what is missing.
	if len(now.Submissions) < len(rec.Submissions) && d1.InsertSubmissions(ctx, rec.Submissions) != nil {
		return errD1Unconfirmed
	}
	return nil
}

// mirrorRecord builds a member's record from the local copy, for when D1 no longer has them.
func mirrorRecord(ctx context.Context, q *store.Queries, p cloudflare.Person) (cloudflare.MemberRecord, error) {
	rec := cloudflare.MemberRecord{Submissions: []json.RawMessage{}}
	var err error
	if rec.Person, err = json.Marshal(p); err != nil {
		return rec, err
	}
	submissions, err := q.MemberSubmissions(ctx, p.ID)
	if err != nil {
		return rec, err
	}
	for _, s := range submissions {
		raw, err := json.Marshal(s)
		if err != nil {
			return rec, err
		}
		rec.Submissions = append(rec.Submissions, raw)
	}
	return rec, nil
}

// finishContext lets the local half finish after D1 committed, even if the caller hung up.
func finishContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

// takeFromD1 is the part Remove and Delete share: snapshot the member, record the intent, and
// delete their D1 rows. On success the caller finishes in one transaction with the returned
// status and record; on an error, that error is the answer to send.
func (c *Ctx) takeFromD1(d1 *cloudflare.Client, t memberTarget, verb, operation string) (store.MemberStatus, cloudflare.Person, error) {
	ctx := c.Context()
	id := t.person.ID
	var st store.MemberStatus
	d1ctx, cancel := context.WithTimeout(ctx, memberD1Timeout)
	defer cancel()
	live, err := d1.ReadMember(d1ctx, id)
	if err != nil {
		return st, t.person, fail(502, "internal", "Cloudflare D1 could not be read, so nothing was changed."+d1Reason(err))
	}
	var rec cloudflare.MemberRecord
	switch {
	case live != nil:
		rec = *live
	case t.status != nil:
		rec, _, err = snapshotOf(*t.status)
	default:
		rec, err = mirrorRecord(ctx, c.S.db.Read(), t.person)
	}
	if err != nil {
		return st, t.person, err
	}
	person, err := rec.Member()
	if err != nil {
		return st, t.person, err
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return st, person, err
	}
	now := c.S.nowMs()
	st = store.MemberStatus{PersonID: id, State: store.MemberRemoving, RemovedAt: now, RemovedBy: &c.User.ID, UndoUntil: now + memberUndoWindow.Milliseconds(), Snapshot: string(raw)}
	// Deleting someone already removed keeps their removal as it is until D1 answers.
	keep := t.state() == store.MemberRemoved
	if keep {
		st = *t.status
	}
	// On disk before D1 is called: after that, this row may be the only copy of the record.
	err = c.S.db.WriteDurable(ctx, func(w *store.Queries) error {
		if _, err := c.revocableAccounts(ctx, w, person); err != nil {
			return err
		}
		if !keep {
			if err := w.SaveMemberStatus(ctx, st); err != nil {
				return err
			}
		}
		return c.audit(ctx, w, "member."+verb+"_requested", "member", id, nil, map[string]any{"operation": operation})
	})
	if err != nil {
		return st, person, err
	}
	remoteErr := deleteFromD1(d1ctx, d1, id, rec)
	if remoteErr == nil {
		return st, person, nil
	}
	unconfirmed := errors.Is(remoteErr, errD1Unconfirmed)
	done, cancelDone := finishContext(ctx)
	defer cancelDone()
	err = c.S.db.Write(done, func(w *store.Queries) error {
		action := "member." + verb + "_failed"
		if unconfirmed {
			action = "member." + verb + "_unconfirmed"
		} else if !keep {
			if err := w.DeleteMemberStatus(done, id); err != nil {
				return err
			}
		}
		return c.audit(done, w, action, "member", id, nil, map[string]any{"operation": operation, "error": remoteErr.Error()})
	})
	if err != nil {
		return st, person, err
	}
	if unconfirmed {
		return st, person, fail(502, "internal", "Cloudflare D1 did not confirm the change. Their record is kept: find them under Show removed and try again, or run a sync.")
	}
	return st, person, fail(502, "internal", "Cloudflare D1 refused, so nothing was changed."+d1Reason(remoteErr))
}

// unfinished answers when D1 made the change and the local transaction then failed.
func (c *Ctx) unfinished(action string, err error) error {
	c.S.cfg.Log.Error("member "+action+" not finished after D1", "error", err)
	return fail(502, "internal", "Cloudflare D1 made the change, but the dashboard could not finish its part. Find them under Show removed and try again.")
}

// ─── Remove, Undo, Delete ───

func (c *Ctx) memberRemove() error {
	if _, err := c.can(auth.EditOfficers); err != nil {
		return err
	}
	d1, unlock, err := c.lockMembers()
	if err != nil {
		return err
	}
	defer unlock()
	t, err := c.S.loadMemberTarget(c.Context(), c.S.db.Read(), c.R.PathValue("id"))
	if err != nil {
		return err
	}
	if t.state() == store.MemberRemoved {
		return conflict("That member is already removed")
	}
	operation := auth.UUID()
	st, person, err := c.takeFromD1(d1, t, "remove", operation)
	if err != nil {
		return err
	}
	ctx, cancel := finishContext(c.Context())
	defer cancel()
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		undo, err := c.revokeMemberAccess(ctx, w, person)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(undo)
		if err != nil {
			return err
		}
		text := string(raw)
		st.State, st.Undo = store.MemberRemoved, &text
		if err := w.SaveMemberStatus(ctx, st); err != nil {
			return err
		}
		if err := w.DeleteMember(ctx, st.PersonID); err != nil {
			return err
		}
		return c.audit(ctx, w, "member.removed", "member", st.PersonID, nil, map[string]any{"operation": operation, "undoUntil": isoMs(st.UndoUntil), "accounts": undo.Accounts})
	})
	if err != nil {
		return c.unfinished("removal", err)
	}
	c.kickMemberAccess()
	out, err := c.memberRemovalDTO(ctx, c.S.db.Read(), person, st, true)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"removal": out})
	return nil
}

func (c *Ctx) memberRestore() error {
	if _, err := c.can(auth.EditOfficers); err != nil {
		return err
	}
	d1, unlock, err := c.lockMembers()
	if err != nil {
		return err
	}
	defer unlock()
	ctx := c.Context()
	id := c.R.PathValue("id")
	t, err := c.S.loadMemberTarget(ctx, c.S.db.Read(), id)
	if err != nil {
		return err
	}
	switch t.state() {
	case "":
		return conflict("That member isn't removed")
	case store.MemberRemoving:
		return conflict("That removal was never confirmed. Run a sync: it brings them back if Cloudflare still has them. Otherwise remove them again, then undo.")
	}
	undo, err := undoOf(*t.status)
	if err != nil {
		return err
	}
	rec, person, err := snapshotOf(*t.status)
	if err != nil {
		return err
	}
	operation := auth.UUID()
	if err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := c.restorableAccounts(ctx, w, undo); err != nil {
			return err
		}
		return c.audit(ctx, w, "member.restore_requested", "member", id, nil, map[string]any{"operation": operation})
	}); err != nil {
		return err
	}
	d1ctx, cancelD1 := context.WithTimeout(ctx, memberD1Timeout)
	defer cancelD1()
	remoteErr := restoreToD1(d1ctx, d1, id, rec)
	ctx, cancel := finishContext(ctx)
	defer cancel()
	if remoteErr != nil {
		refused := errors.Is(remoteErr, cloudflare.ErrRejected)
		action := "member.restore_unconfirmed"
		if refused {
			action = "member.restore_failed"
		}
		if err := c.S.db.Write(ctx, func(w *store.Queries) error {
			return c.audit(ctx, w, action, "member", id, nil, map[string]any{"operation": operation, "error": remoteErr.Error()})
		}); err != nil {
			return err
		}
		if refused {
			return fail(502, "internal", "Cloudflare D1 refused, so they are still removed."+d1Reason(remoteErr))
		}
		return fail(502, "internal", "Cloudflare D1 did not confirm the change. They are still removed here; try Undo again.")
	}
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		if err := w.SaveMember(ctx, person); err != nil {
			return err
		}
		for _, raw := range rec.Submissions {
			var s cloudflare.Submission
			if err := json.Unmarshal(raw, &s); err != nil {
				return err
			}
			if err := w.SaveMemberSubmission(ctx, s); err != nil {
				return err
			}
		}
		if err := c.restoreMemberAccess(ctx, w, undo); err != nil {
			return err
		}
		if err := w.DeleteMemberStatus(ctx, id); err != nil {
			return err
		}
		return c.audit(ctx, w, "member.restored", "member", id, nil, map[string]any{"operation": operation, "accounts": undo.Accounts})
	})
	if err != nil {
		return c.unfinished("restore", err)
	}
	c.kickMemberAccess()
	person.Demographics = nil
	writeJSON(c.W, 200, map[string]any{"member": person})
	return nil
}

func (c *Ctx) memberDelete() error {
	if _, err := c.can(auth.EditOfficers); err != nil {
		return err
	}
	var confirm string
	if err := c.jsonBody(func(r *validate.Reader) {
		confirm = r.Str("confirmName", validate.S{Req: true, Trim: true, Min: 1, Max: 600}).V
	}); err != nil {
		return err
	}
	d1, unlock, err := c.lockMembers()
	if err != nil {
		return err
	}
	defer unlock()
	t, err := c.S.loadMemberTarget(c.Context(), c.S.db.Read(), c.R.PathValue("id"))
	if err != nil {
		return err
	}
	// Runs of spaces don't count: the page can't show them.
	if strings.Join(strings.Fields(confirm), " ") != strings.Join(strings.Fields(memberName(t.person)), " ") {
		return fieldIssue("confirmName", "Type their name exactly as it is shown")
	}
	// Accounts an earlier Remove turned off still count for what is said about Cloudflare.
	var undo memberUndo
	if t.status != nil {
		if undo, err = undoOf(*t.status); err != nil {
			return err
		}
	}
	id, operation := t.person.ID, auth.UUID()
	_, person, err := c.takeFromD1(d1, t, "delete", operation)
	if err != nil {
		return err
	}
	ctx, cancel := finishContext(c.Context())
	defer cancel()
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		revoked, err := c.revokeMemberAccess(ctx, w, person)
		if err != nil {
			return err
		}
		undo.Accounts = append(undo.Accounts, revoked.Accounts...)
		// An email another member's record still uses is that record's, not this one's.
		others, err := w.OtherMemberEmails(ctx, id)
		if err != nil {
			return err
		}
		emails := slices.DeleteFunc(personEmails(t.person, person), func(e string) bool { return others[e] })
		guests, err := w.AnonymizeMemberEventGuests(ctx, emails)
		if err != nil {
			return err
		}
		if err := w.DeleteMember(ctx, id); err != nil {
			return err
		}
		if err := w.DeleteMemberStatus(ctx, id); err != nil {
			return err
		}
		if err := w.DeleteMemberFlag(ctx, id); err != nil {
			return err
		}
		// This entry first: the schema lets the older ones be blanked only once it is there.
		if err := c.audit(ctx, w, "member.deleted", "member", id, nil, map[string]any{"operation": operation, "eventGuestsAnonymized": guests, "accounts": revoked.Accounts}); err != nil {
			return err
		}
		_, err = w.ScrubMemberAudit(ctx, id)
		return err
	})
	if err != nil {
		return c.unfinished("deletion", err)
	}
	c.kickMemberAccess()
	access, err := c.memberAccess(ctx, c.S.db.Read(), person, undo, true)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true, "access": access})
	return nil
}

// ─── potential alum ───

func (c *Ctx) memberAlumMark() error  { return c.memberAlumChange(true) }
func (c *Ctx) memberAlumClear() error { return c.memberAlumChange(false) }

// memberAlumChange marks or clears a potential alum: Admin only, direct, for current and removed
// members alike.
func (c *Ctx) memberAlumChange(mark bool) error {
	if _, err := c.can(auth.Admin); err != nil {
		return err
	}
	var note validate.Field[string]
	if mark {
		if err := c.jsonBody(func(r *validate.Reader) {
			note = r.Str("note", validate.S{Null: true, Trim: true, Max: 500})
		}); err != nil {
			return err
		}
	}
	ctx := c.Context()
	id := c.R.PathValue("id")
	var out *MemberAlumDTO
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		caller, err := c.canIn(w, auth.Admin)
		if err != nil {
			return err
		}
		flags, err := w.MemberFlags(ctx)
		if err != nil {
			return err
		}
		flag, marked := flags[id]
		if !mark {
			if !marked {
				return nil
			}
			if err := w.DeleteMemberFlag(ctx, id); err != nil {
				return err
			}
			return c.audit(ctx, w, "member.potential_alum_cleared", "member", id, nil, nil)
		}
		if _, err := c.S.loadMemberTarget(ctx, w, id); err != nil {
			return err
		}
		if !marked || note.Set {
			now := c.S.nowMs()
			flag = store.MemberFlag{PersonID: id, PotentialAlumAt: &now, PotentialAlumBy: &caller.ID, Note: ptrIf(note)}
			if err := w.SaveMemberFlag(ctx, flag); err != nil {
				return err
			}
			if err := c.audit(ctx, w, "member.potential_alum_marked", "member", id, nil, map[string]any{"note": flag.Note}); err != nil {
				return err
			}
		}
		out, err = alumDTO(ctx, w, flag)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"potentialAlum": out})
	return nil
}

func alumDTO(ctx context.Context, q *store.Queries, f store.MemberFlag) (*MemberAlumDTO, error) {
	if f.PotentialAlumAt == nil {
		return nil, nil
	}
	by, err := userName(ctx, q, f.PotentialAlumBy)
	return &MemberAlumDTO{MarkedAt: isoMs(*f.PotentialAlumAt), MarkedBy: by, Note: f.Note}, err
}

// ─── what the directory and the drawer add ───

// canSeeRemoved: a removed member's record is a private copy, so only the people who can act on
// it (Edit officers to undo or delete, Admin to mark a potential alum) may open it.
func (c *Ctx) canSeeRemoved() error {
	if c.has(auth.EditOfficers) || c.has(auth.Admin) {
		return nil
	}
	return forbidden("Requires permission: " + string(auth.EditOfficers))
}

// removedMembersPage is the "Show removed" list: the members removed in the last 30 days, with
// the directory's search and filters.
func (c *Ctx) removedMembersPage(ctx context.Context, q *store.Queries, f store.MemberFilter) ([]cloudflare.Person, []MemberRemovalDTO, int, error) {
	items, removals, total := []cloudflare.Person{}, []MemberRemovalDTO{}, 0
	statuses, err := q.RemovedMembers(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	for _, st := range statuses {
		if st.UndoUntil <= c.S.nowMs() {
			continue
		}
		_, p, err := snapshotOf(st)
		if err != nil {
			return nil, nil, 0, err
		}
		text := strings.Join(append([]string{memberName(p), deref(p.PreferredName)}, personEmails(p)...), " ")
		if !strings.Contains(store.Fold(text), store.Fold(f.Search)) ||
			(f.Campus != "" && deref(p.Campus) != f.Campus) ||
			(f.GradYear != "" && deref(p.GradYear) != f.GradYear) ||
			(f.Officer != "" && (f.Officer == "yes") != (p.HasBeenOfficer == 1)) {
			continue
		}
		total++
		if total <= f.Offset || len(items) >= f.Limit {
			continue
		}
		d, err := c.memberRemovalDTO(ctx, q, p, st, false)
		if err != nil {
			return nil, nil, 0, err
		}
		items, removals = append(items, p), append(removals, d)
	}
	return items, removals, total, nil
}

// potentialAlums are the marked members' ids, for the people who may mark them; empty for others.
func (c *Ctx) potentialAlums(ctx context.Context, q *store.Queries) ([]string, error) {
	out := []string{}
	if !c.has(auth.Admin) {
		return out, nil
	}
	flags, err := q.MemberFlags(ctx)
	if err != nil {
		return nil, err
	}
	for id, f := range flags {
		if f.PotentialAlumAt != nil {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out, nil
}

// memberAdminDetail is what the member drawer adds to the record: the removal, if any, and (for
// Admin) the potential alum mark.
func (c *Ctx) memberAdminDetail(ctx context.Context, q *store.Queries, t memberTarget) (*MemberRemovalDTO, *MemberAlumDTO, error) {
	var removal *MemberRemovalDTO
	if t.status != nil {
		d, err := c.memberRemovalDTO(ctx, q, t.person, *t.status, false)
		if err != nil {
			return nil, nil, err
		}
		removal = &d
	}
	if !c.has(auth.Admin) {
		return removal, nil, nil
	}
	flags, err := q.MemberFlags(ctx)
	if err != nil {
		return nil, nil, err
	}
	alum, err := alumDTO(ctx, q, flags[t.person.ID])
	return removal, alum, err
}
