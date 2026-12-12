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
// intent and the member's full record here, write D1 (member_d1.go), then finish here in one
// transaction. When D1 refuses, the intent is dropped and nothing has changed. When D1's answer
// is lost, the intent stays ('removing'), so the record is never lost and the action can be
// repeated.

const memberUndoWindow = 30 * 24 * time.Hour

// MemberRemovalDTO is a removed member's status. State is "removing" while D1 hasn't confirmed.
type MemberRemovalDTO struct {
	PersonID  string          `json:"personId"`
	State     string          `json:"state"`
	RemovedAt string          `json:"removedAt"`
	RemovedBy *string         `json:"removedBy"`
	UndoUntil string          `json:"undoUntil"`
	Access    MemberAccessDTO `json:"access"`
	// Accounts are the officer accounts with this member's email.
	Accounts []MemberAccountDTO `json:"accounts"`
	// RegisteredAgainOn is the join date of a different record D1 has under this ID since.
	RegisteredAgainOn *string `json:"registeredAgainOn"`
}

// PastRemovalDTO is a removal past its 30 days: only Delete is left.
type PastRemovalDTO struct {
	PersonID string `json:"personId"`
	// Name is kept only for a potential alum, and shown only to Admin.
	Name          *string `json:"name"`
	RemovedAt     string  `json:"removedAt"`
	UndoEndedAt   string  `json:"undoEndedAt"`
	PotentialAlum bool    `json:"potentialAlum"`
}

// MemberAlumDTO is a potential alum mark.
type MemberAlumDTO struct {
	MarkedAt string  `json:"markedAt"`
	MarkedBy *string `json:"markedBy"`
	Note     *string `json:"note"`
}

// memberTarget is a member the admin actions can act on: current, removed and still kept, or
// removed so long ago that only their ID is left.
type memberTarget struct {
	person cloudflare.Person
	status *store.MemberStatus // a removal that can still be undone or finished
	past   *store.MemberStatus // a removal whose 30 days are over
	listed bool                // in the local directory
}

func (t memberTarget) state() string {
	if t.status == nil {
		return ""
	}
	return t.status.State
}

// gone: nothing but the ID is left of them here.
func (t memberTarget) gone() bool { return t.past != nil && !t.listed }

// foldEmails folds emails as the directory compares them, without blanks or repeats.
func foldEmails(emails ...string) []string {
	out := []string{}
	for _, e := range emails {
		if v := store.Fold(strings.TrimSpace(e)); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// personEmails are a member's emails, folded, without repeats.
func personEmails(people ...cloudflare.Person) []string {
	all := []string{}
	for _, p := range people {
		all = append(all, p.Emails()...)
	}
	return foldEmails(all...)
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

// stillKept: a removal that can be undone, or that D1 never confirmed. The second doesn't run
// out: its copy may be the only one there is.
func stillKept(st store.MemberStatus, now int64) bool {
	return st.State == store.MemberRemoving || st.State == store.MemberRemoved && st.UndoUntil > now
}

// loadMemberTarget finds a current or removed member; ErrNotFound once a removal's 30 days are
// over, whether or not the hourly upkeep has run yet.
func (s *Server) loadMemberTarget(ctx context.Context, q *store.Queries, id string) (memberTarget, error) {
	var t memberTarget
	st, err := q.MemberStatus(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return t, err
	}
	if err == nil && stillKept(st, s.nowMs()) {
		t.status = &st
		_, t.person, err = snapshotOf(st)
		return t, err
	}
	if err == nil {
		t.past = &st
	}
	t.person, err = q.Member(ctx, id)
	t.listed = err == nil
	return t, err
}

func (c *Ctx) memberRemovalDTO(ctx context.Context, q *store.Queries, p cloudflare.Person, st store.MemberStatus, fresh bool) (MemberRemovalDTO, error) {
	d := MemberRemovalDTO{PersonID: st.PersonID, State: st.State, RemovedAt: isoMs(st.RemovedAt), UndoUntil: isoMs(st.UndoUntil), RegisteredAgainOn: st.RegisteredAgain}
	var err error
	if d.RemovedBy, err = userName(ctx, q, st.RemovedBy); err != nil {
		return d, err
	}
	undo, err := undoOf(st)
	if err != nil {
		return d, err
	}
	if d.Accounts, err = memberAccounts(ctx, q, p.ID, personEmails(p), undo); err != nil {
		return d, err
	}
	d.Access, err = c.memberAccess(ctx, q, personEmails(p), d.Accounts, undo, fresh)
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
	got, err := c.takeFromD1(d1, t, "remove", operation, false)
	if err != nil {
		return err
	}
	st := got.status
	ctx, cancel := finishContext(c.Context())
	defer cancel()
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		undo, err := c.revokeMemberAccess(ctx, w, st.PersonID, got.people)
		if err != nil {
			return err
		}
		before, err := undoOf(st)
		if err != nil {
			return err
		}
		undo.Attendance = before.Attendance
		st.State = store.MemberRemoved
		if st.Undo, err = undoText(undo); err != nil {
			return err
		}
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
	_, person, err := snapshotOf(st)
	if err != nil {
		return err
	}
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
	// The officer knows they registered again, and keeps the newer details.
	var keepNewer bool
	if err := c.jsonBody(func(r *validate.Reader) { keepNewer = r.Bool("registeredAgain", false) }); err != nil {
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
		return conflict("Cloudflare never confirmed that removal. Remove them again to finish it, then undo it. If Cloudflare still has them, a sync also clears it after 15 minutes.")
	}
	undo, err := undoOf(*t.status)
	if err != nil {
		return err
	}
	saved, _, err := snapshotOf(*t.status)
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
	d1ctx, cancelD1 := freshContext(ctx, memberD1Timeout)
	defer cancelD1()
	live, remoteErr := restoreToD1(d1ctx, d1, id, saved, keepNewer)
	ctx, cancel := finishContext(ctx)
	defer cancel()
	if remoteErr != nil {
		refused, again := errors.Is(remoteErr, cloudflare.ErrRejected), errors.Is(remoteErr, errRegisteredAgain)
		action := "member.restore_unconfirmed"
		if refused || again {
			action = "member.restore_failed"
		}
		if err := c.S.db.Write(ctx, func(w *store.Queries) error {
			return c.audit(ctx, w, action, "member", id, nil, map[string]any{"operation": operation, "error": remoteErr.Error()})
		}); err != nil {
			return err
		}
		switch {
		case again:
			return c.registeredAgain(id, live)
		case refused:
			return fail(502, "internal", "Cloudflare D1 refused, so they are still removed."+d1Reason(remoteErr))
		}
		return fail(502, "internal", "Cloudflare D1 did not confirm the change. They are still removed here; try Undo again.")
	}
	// The directory shows what D1 has now, which can be newer than the saved copy.
	person, err := live.Member()
	if err == nil {
		err = c.S.db.Write(ctx, func(w *store.Queries) error {
			if err := w.SaveMember(ctx, person); err != nil {
				return err
			}
			for _, raw := range live.Submissions {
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
			return c.audit(ctx, w, "member.restored", "member", id, nil, map[string]any{"operation": operation, "accounts": undo.Accounts, "keptNewer": keepNewer})
		})
	}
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
	var both bool
	if err := c.jsonBody(func(r *validate.Reader) {
		confirm = r.Str("confirmName", validate.S{Req: true, Trim: true, Min: 1, Max: 600}).V
		both = r.Bool("registeredAgain", false)
	}); err != nil {
		return err
	}
	d1, unlock, err := c.lockMembers()
	if err != nil {
		return err
	}
	defer unlock()
	id := c.R.PathValue("id")
	if err := c.S.expireRemovedMembers(c.Context()); err != nil {
		return err
	}
	t, err := c.S.loadMemberTarget(c.Context(), c.S.db.Read(), id)
	names := []string{memberName(t.person)}
	if errors.Is(err, store.ErrNotFound) && t.gone() {
		// Their name was erased with the saved copy, unless a potential alum mark kept it.
		t.person.ID, names = id, []string{id}
		flags, flagErr := c.S.db.Read().MemberFlags(c.Context())
		if err = flagErr; flags[id].Name != nil {
			names = append(names, *flags[id].Name)
		}
	}
	if err != nil {
		return err
	}
	// Runs of spaces don't count: the page can't show them.
	squash := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if !slices.ContainsFunc(names, func(n string) bool { return squash(n) == squash(confirm) }) {
		return fieldIssue("confirmName", "Type it exactly as it is shown")
	}
	// Accounts an earlier Remove turned off still count, here and in the log.
	var undo memberUndo
	for _, st := range []*store.MemberStatus{t.status, t.past} {
		if st != nil {
			if undo, err = undoOf(*st); err != nil {
				return err
			}
		}
	}
	operation := auth.UUID()
	got, err := c.takeFromD1(d1, t, "delete", operation, both)
	if err != nil {
		return err
	}
	ctx, cancel := finishContext(c.Context())
	defer cancel()
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		revoked, err := c.revokeMemberAccess(ctx, w, id, got.people)
		if err != nil {
			return err
		}
		for _, a := range revoked.Accounts {
			if !slices.ContainsFunc(undo.Accounts, func(b memberUndoAccount) bool { return b.UserID == a.UserID }) {
				undo.Accounts = append(undo.Accounts, a)
			}
		}
		emails, err := eraseEmails(ctx, w, id, got.people, undo)
		if err != nil {
			return err
		}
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
		// This entry first: the schema lets the older ones be blanked only once it is there. It is
		// never blanked itself, so it carries the accounts of an earlier Remove too.
		if err := c.audit(ctx, w, "member.deleted", "member", id, nil, map[string]any{"operation": operation, "eventGuestsAnonymized": guests, "accounts": append([]memberUndoAccount{}, undo.Accounts...)}); err != nil {
			return err
		}
		_, err = w.ScrubMemberAudit(ctx, id)
		return err
	})
	if err != nil {
		return c.unfinished("deletion", err)
	}
	c.kickMemberAccess()
	accounts, err := memberAccounts(ctx, c.S.db.Read(), id, personEmails(got.people...), undo)
	if err != nil {
		return err
	}
	access, err := c.memberAccess(ctx, c.S.db.Read(), personEmails(got.people...), accounts, undo, true)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true, "access": access, "accounts": accounts})
	return nil
}

// eraseEmails are the emails whose attendance Delete anonymises: the member's own, and the ones
// their record had before (from the audit log). An email another member's record still uses is
// that record's. A former email that is now only on someone else's officer account is theirs: a
// record can have listed it by mistake.
func eraseEmails(ctx context.Context, q *store.Queries, id string, people []cloudflare.Person, undo memberUndo) ([]string, error) {
	attended, err := q.AttendanceEmails(ctx, undo.Attendance)
	if err != nil {
		return nil, err
	}
	own := foldEmails(append(personEmails(people...), attended...)...)
	former, err := q.MemberAuditEmails(ctx, id)
	if err != nil {
		return nil, err
	}
	others, err := q.OtherMemberEmails(ctx, id)
	if err != nil {
		return nil, err
	}
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		emails := accountEmails(u)
		theirs := slices.ContainsFunc(undo.Accounts, func(a memberUndoAccount) bool { return a.UserID == u.ID }) ||
			slices.ContainsFunc(emails, func(e string) bool { return slices.Contains(own, e) })
		if !theirs {
			for _, e := range emails {
				others[e] = true
			}
		}
	}
	return slices.DeleteFunc(foldEmails(append(own, former...)...), func(e string) bool { return others[e] }), nil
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
// it (Edit officers to undo or delete, Admin to mark a potential alum) may open it, and an agent
// acting for one of them may not.
func (c *Ctx) canSeeRemoved() error {
	if c.Agent != "" {
		return forbidden("Removed members are not shown to agents")
	}
	if c.has(auth.EditOfficers) || c.has(auth.Admin) {
		return nil
	}
	return forbidden("Requires permission: " + string(auth.EditOfficers))
}

// removedMembersPage is the "Show removed" list: the members whose removal can still be undone or
// finished, with the directory's search and filters.
func (c *Ctx) removedMembersPage(ctx context.Context, q *store.Queries, f store.MemberFilter) ([]cloudflare.Person, []MemberRemovalDTO, int, error) {
	items, removals, total := []cloudflare.Person{}, []MemberRemovalDTO{}, 0
	statuses, err := q.RemovedMembers(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	for _, st := range statuses {
		if !stillKept(st, c.S.nowMs()) {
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

// pastRemovals lists the removals whose 30 days are over, under the first page of Show removed.
// Only an ID (and a potential alum's name) is left, so of the filters only the search applies.
func (c *Ctx) pastRemovals(ctx context.Context, q *store.Queries, f store.MemberFilter) ([]PastRemovalDTO, error) {
	out := []PastRemovalDTO{}
	if f.Offset > 0 || f.Campus != "" || f.GradYear != "" || f.Officer != "" {
		return out, nil
	}
	statuses, err := q.RemovedMembers(ctx)
	if err != nil {
		return nil, err
	}
	flags := map[string]store.MemberFlag{}
	if c.has(auth.Admin) {
		if flags, err = q.MemberFlags(ctx); err != nil {
			return nil, err
		}
	}
	for _, st := range statuses {
		if stillKept(st, c.S.nowMs()) {
			continue
		}
		if _, err := q.Member(ctx, st.PersonID); err == nil {
			continue // in the directory again
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		flag := flags[st.PersonID]
		if !strings.Contains(store.Fold(st.PersonID+" "+deref(flag.Name)), store.Fold(f.Search)) {
			continue
		}
		out = append(out, PastRemovalDTO{PersonID: st.PersonID, Name: flag.Name, RemovedAt: isoMs(st.RemovedAt), UndoEndedAt: isoMs(st.UndoUntil), PotentialAlum: flag.PotentialAlumAt != nil})
	}
	return out, nil
}

// unfinishedRemovals counts the removals D1 never confirmed, for the people who can finish them.
func (c *Ctx) unfinishedRemovals(ctx context.Context, q *store.Queries) (int, error) {
	if c.canSeeRemoved() != nil {
		return 0, nil
	}
	return q.UnfinishedRemovals(ctx, c.S.nowMs())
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

// memberAdminDetail is what the member drawer and the dialogs add to the record: the removal, if
// any, (for Admin) the potential alum mark, and the officer accounts an action would touch.
func (c *Ctx) memberAdminDetail(ctx context.Context, q *store.Queries, t memberTarget) (*MemberRemovalDTO, *MemberAlumDTO, []MemberAccountDTO, error) {
	accounts := []MemberAccountDTO{}
	if c.canSeeRemoved() != nil {
		return nil, nil, accounts, nil
	}
	var removal *MemberRemovalDTO
	var err error
	if t.status != nil {
		d, err := c.memberRemovalDTO(ctx, q, t.person, *t.status, false)
		if err != nil {
			return nil, nil, nil, err
		}
		removal, accounts = &d, d.Accounts
	} else if accounts, err = memberAccounts(ctx, q, t.person.ID, personEmails(t.person), memberUndo{}); err != nil {
		return nil, nil, nil, err
	}
	if !c.has(auth.Admin) {
		return removal, nil, accounts, nil
	}
	flags, err := q.MemberFlags(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	alum, err := alumDTO(ctx, q, flags[t.person.ID])
	return removal, alum, accounts, err
}

// ─── hourly upkeep ───

func (s *Server) expireRemovedMembers(ctx context.Context) error {
	return s.db.Write(ctx, func(w *store.Queries) error {
		n, err := w.ExpireRemovedMembers(ctx, s.nowMs())
		if err == nil && n > 0 {
			s.log.Info("erased removed members' saved copies", "count", n)
		}
		return err
	})
}

// StartMemberUpkeep runs MemberUpkeep now and every hour.
func (s *Server) StartMemberUpkeep(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			s.MemberUpkeep(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// MemberUpkeep erases the saved copies whose 30 days are over, and reminds the admins once a day
// while a removal is unfinished: until it is, an officer account may still be on.
func (s *Server) MemberUpkeep(ctx context.Context) {
	if err := s.expireRemovedMembers(ctx); err != nil {
		s.log.Error("removed member upkeep failed", "error", err)
	}
	n, err := s.db.Read().UnfinishedRemovals(ctx, s.nowMs())
	if err != nil {
		s.log.Error("unfinished removal check failed", "error", err)
		return
	}
	now := s.now()
	if n == 0 || now.Sub(s.removalReminder) < 24*time.Hour {
		return
	}
	s.removalReminder = now
	s.cfg.Alerts.Alert(ctx, "member-removal-unfinished", "A member removal was never confirmed by Cloudflare, so an officer account may still be on. Open Members, turn on Show removed, and remove them again to finish it.")
}
