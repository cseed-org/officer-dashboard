package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cfsync"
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
	// Mismatch: "back", D1 has a removed member again as they were; "gone", D1 lacks rows of one
	// whose removal was undone.
	Mismatch *string `json:"mismatch"`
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
	person   cloudflare.Person
	status   *store.MemberStatus // a removal that can still be undone or finished
	restored *store.MemberStatus // undone: an ordinary member, whose copy is kept a little longer
	past     *store.MemberStatus // a removal whose 30 days are over
	listed   bool                // in the local directory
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

// stillKept: a removal that can be undone, or that D1 never confirmed, or whose Undo isn't sure to
// last. The last two don't run out: their copy may be the only one there is.
func stillKept(st store.MemberStatus, now int64) bool {
	return st.State == store.MemberRemoving || st.State == store.MemberRestored || st.State == store.MemberRemoved && st.UndoUntil > now
}

// loadMemberTarget finds a current or removed member; ErrNotFound once a removal's 30 days are
// over, whether or not the upkeep has run yet.
func (s *Server) loadMemberTarget(ctx context.Context, q *store.Queries, id string) (memberTarget, error) {
	var t memberTarget
	st, err := q.MemberStatus(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return t, err
	}
	if err == nil && stillKept(st, s.nowMs()) {
		back, err := q.RestoredIsBack(ctx, st)
		if err != nil {
			return t, err
		}
		if !back {
			t.status = &st
			_, t.person, err = snapshotOf(st)
			return t, err
		}
		t.restored = &st
	} else if err == nil {
		t.past = &st
	}
	t.person, err = q.Member(ctx, id)
	t.listed = err == nil
	return t, err
}

func (c *Ctx) memberRemovalDTO(ctx context.Context, q *store.Queries, p cloudflare.Person, st store.MemberStatus, fresh bool) (MemberRemovalDTO, error) {
	d := MemberRemovalDTO{PersonID: st.PersonID, State: st.State, RemovedAt: isoMs(st.RemovedAt), UndoUntil: isoMs(st.UndoUntil), RegisteredAgainOn: st.RegisteredAgain, Mismatch: st.Mismatch}
	var err error
	if d.RemovedBy, err = userName(ctx, q, st.RemovedBy); err != nil {
		return d, err
	}
	undo, err := undoOf(st)
	if err != nil {
		return d, err
	}
	emails := personEmails(append([]cloudflare.Person{p}, undo.Versions...)...)
	if d.Accounts, err = memberAccounts(ctx, q, p.ID, emails, undo); err != nil {
		return d, err
	}
	d.Access, err = c.memberAccess(ctx, q, emails, d.Accounts, undo, fresh)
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
	// The officer knows an unconfirmed removal's member registered again, and removes that too.
	var both bool
	if err := c.jsonBody(func(r *validate.Reader) { both = r.Bool("registeredAgain", false) }); err != nil {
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
	got, err := c.takeFromD1(d1, t, "remove", operation, both)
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
		undo.Attendance, undo.Versions = before.Attendance, before.Versions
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
		return c.audit(ctx, w, "member.removed", "member", st.PersonID, nil, got.logged(map[string]any{"operation": operation, "undoUntil": isoMs(st.UndoUntil), "accounts": undo.Accounts}))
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
	if t.status == nil {
		return conflict("That member isn't removed")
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
	live, remoteErr := restoreToD1(d1ctx, d1, id, t.state(), saved, keepNewer)
	ctx, cancel := finishContext(ctx)
	defer cancel()
	if remoteErr != nil {
		refused, again, unread := errors.Is(remoteErr, cloudflare.ErrRejected), errors.Is(remoteErr, errRegisteredAgain), errors.Is(remoteErr, errD1Unread)
		action := "member.restore_unconfirmed"
		if refused || again || unread {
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
		case unread:
			return fail(502, "internal", "Cloudflare D1 could not be read, so the Undo was not sent. They are still removed here: try Undo again."+d1Reason(remoteErr))
		case refused && live != nil:
			return fail(502, "internal", "Cloudflare D1 refused, and already has part of their record. They are still removed here: try Undo again."+d1Reason(remoteErr))
		case refused:
			if err := inTheWay(ctx, d1, id, saved, remoteErr); err != nil {
				return err
			}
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
			if err := c.endRemoval(ctx, w, *t.status, undo, *live); err != nil {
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

// endRemoval forgets a removal that was undone. While a delete D1 never answered can still run,
// the copy stays instead, as what D1 holds now, until a sync finds it all there (cfsync).
func (c *Ctx) endRemoval(ctx context.Context, w *store.Queries, st store.MemberStatus, undo memberUndo, live cloudflare.MemberRecord) error {
	if st.Settled(c.S.nowMs()) {
		return w.DeleteMemberStatus(ctx, st.PersonID)
	}
	raw, err := json.Marshal(live)
	if err != nil {
		return err
	}
	if st.UnansweredAt == nil {
		st.UnansweredAt = &st.RemovedAt
	}
	st.State, st.Snapshot, st.RegisteredAgain, st.Mismatch = store.MemberRestored, string(raw), nil, nil
	// Their accounts are back on, so a second Undo has none to turn on.
	if st.Undo, err = undoText(memberUndo{Accounts: []memberUndoAccount{}, Attendance: undo.Attendance}); err != nil {
		return err
	}
	return w.SaveMemberStatus(ctx, st)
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
	// An Undo D1 never answered can still run, and would put them back after this.
	lost, err := c.S.db.Read().LostUndo(c.Context(), id, c.S.nowMs()-store.RemovalSettles.Milliseconds())
	if err != nil {
		return err
	}
	if lost != nil {
		at := time.UnixMilli(*lost).Add(store.RemovalSettles + time.Minute - time.Millisecond)
		if zone, err := time.LoadLocation("America/Los_Angeles"); err == nil {
			at = at.In(zone)
		}
		return conflict("Nothing was changed. Cloudflare never answered a recent Undo and could still make it, which would put them back after you delete them. Try again at " + at.Format("3:04 PM MST") + ".")
	}
	// Accounts an earlier Remove turned off still count, here and in the log.
	var undo memberUndo
	for _, st := range []*store.MemberStatus{t.status, t.restored, t.past} {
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
	history := got.history
	if slices.ContainsFunc(personEmails(got.people...), func(e string) bool { return !slices.Contains(history.own, e) }) {
		// Their email changed between the question and the delete: ask about the new one too.
		if history, err = c.attendanceOf(d1, id, got.people, undo); err != nil {
			return c.unfinished("deletion", err)
		}
	}
	ctx, cancel := finishContext(c.Context())
	defer cancel()
	left := []AttendanceKeptDTO{}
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
		var guests int
		if guests, left, err = history.erase(ctx, w, id, undo); err != nil {
			return err
		}
		rowsLeft := 0
		for _, l := range left {
			rowsLeft += l.Rows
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
		if err := c.audit(ctx, w, "member.deleted", "member", id, nil, got.logged(map[string]any{"operation": operation, "eventGuestsAnonymized": guests, "attendanceRowsKept": rowsLeft, "accounts": append([]memberUndoAccount{}, undo.Accounts...)})); err != nil {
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
	writeJSON(c.W, 200, map[string]any{"ok": true, "access": access, "accounts": accounts, "attendanceKept": left})
	return nil
}

// AttendanceKeptDTO is an email of a deleted member whose rows on past events were left alone.
// Reason: "in_use", another person has that email; "earlier_removal", another removed member has
// it, who can be this same person under an older ID; "other_name", the record had it once and the
// rows carry someone else's name.
type AttendanceKeptDTO struct {
	Email  string `json:"email"`
	Rows   int    `json:"rows"`
	Reason string `json:"reason"`
}

// attendance is what Delete looks for on past events. Erasing a name there is for good, so only
// rows that are surely the member's go.
type attendance struct {
	own    []string        // the emails on their record, and on the rows known to be theirs
	former []string        // the emails their record had before, from the audit log
	names  []string        // every full name their record had
	others map[string]bool // the emails of other people in D1 now
}

// attendanceOf collects that before anything is deleted. It asks D1 who else has these emails:
// the directory can be a day old. Without an answer there is no Delete.
func (c *Ctx) attendanceOf(d1 *cloudflare.Client, id string, people []cloudflare.Person, undo memberUndo) (attendance, error) {
	var a attendance
	ctx, q := c.Context(), c.S.db.Read()
	attended, err := q.AttendanceEmails(ctx, undo.Attendance)
	if err != nil {
		return a, err
	}
	a.own = foldEmails(append(personEmails(people...), attended...)...)
	former, err := q.MemberAuditEmails(ctx, id)
	if err != nil {
		return a, err
	}
	a.former = slices.DeleteFunc(foldEmails(former...), func(e string) bool { return slices.Contains(a.own, e) })
	names, err := q.MemberAuditNames(ctx, id)
	if err != nil {
		return a, err
	}
	for _, p := range people {
		names = append(names, memberName(p), deref(p.PreferredName)+" "+p.LastName)
	}
	for _, n := range names {
		a.names = append(a.names, foldName(n))
	}
	d1ctx, cancel := freshContext(ctx, memberEmailsTimeout)
	defer cancel()
	others, err := d1.PeopleWithEmails(d1ctx, id, slices.Concat(a.own, a.former))
	if err != nil {
		return a, fail(502, "internal", "Cloudflare D1 could not say who else has their emails, so nothing was changed."+d1Reason(err))
	}
	a.others = map[string]bool{}
	for _, e := range personEmails(others...) {
		a.others[e] = true
	}
	return a, nil
}

// foldName folds a name for comparing: case, accents and runs of spaces don't count.
func foldName(s string) string { return store.Fold(strings.Join(strings.Fields(s), " ")) }

// erase anonymises the member's rows on past events and returns how many guest rows changed, and
// what it left. An email that another person uses is that person's: in the directory, removed, in
// D1, or on an officer account that isn't this member's. Under a former email, which the record
// can have had by mistake, only rows with the member's name go; rows without any name go too,
// unless somebody else's name turns up under that email.
func (a attendance) erase(ctx context.Context, w *store.Queries, id string, undo memberUndo) (int, []AttendanceKeptDTO, error) {
	total, left := 0, []AttendanceKeptDTO{}
	others, err := w.OtherMemberEmails(ctx, id)
	if err != nil {
		return 0, nil, err
	}
	removed, err := w.OtherRemovedEmails(ctx, id)
	if err != nil {
		return 0, nil, err
	}
	earlier := foldEmails(removed...)
	users, err := w.Users(ctx)
	if err != nil {
		return 0, nil, err
	}
	for _, u := range users {
		emails := accountEmails(u)
		theirs := slices.ContainsFunc(undo.Accounts, func(b memberUndoAccount) bool { return b.UserID == u.ID }) ||
			slices.ContainsFunc(emails, func(e string) bool { return slices.Contains(a.own, e) })
		if !theirs {
			for _, e := range emails {
				others[e] = true
			}
		}
	}
	foreign := func(name string) bool { return !slices.Contains(a.names, foldName(name)) }
	for i, email := range slices.Concat(a.own, a.former) {
		events, err := w.AttendanceByEvent(ctx, email)
		if err != nil {
			return 0, nil, err
		}
		former := i >= len(a.own)
		stranger := former && slices.ContainsFunc(events, func(e store.EventAttendance) bool { return slices.ContainsFunc(e.Names, foreign) })
		kept := AttendanceKeptDTO{Email: email, Reason: "other_name"}
		switch {
		case others[email] || a.others[email]:
			kept.Reason = "in_use"
		case slices.Contains(earlier, email):
			kept.Reason = "earlier_removal"
		}
		for _, e := range events {
			if kept.Reason != "other_name" || stranger && (len(e.Names) == 0 || slices.ContainsFunc(e.Names, foreign)) {
				kept.Rows += e.Rows
				continue
			}
			n, err := w.AnonymizeAttendance(ctx, email, e.EventID)
			if err != nil {
				return 0, nil, err
			}
			total += n
		}
		if kept.Rows > 0 {
			left = append(left, kept)
		}
	}
	return total, left, nil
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
		if back, err := q.RestoredIsBack(ctx, st); err != nil {
			return nil, nil, 0, err
		} else if back {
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

// unfinishedRemovals counts the removals and undos that won't finish by themselves, for the
// people who can finish them.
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

// ─── upkeep ───

func (s *Server) expireRemovedMembers(ctx context.Context) error {
	return s.db.Write(ctx, func(w *store.Queries) error {
		n, err := w.ExpireRemovedMembers(ctx, s.nowMs())
		if err == nil && n > 0 {
			s.log.Info("erased removed members' saved copies", "count", n)
		}
		return err
	})
}

// StartMemberUpkeep runs MemberUpkeep now and every five minutes.
func (s *Server) StartMemberUpkeep(ctx context.Context) {
	go func() {
		t := time.NewTicker(5 * time.Minute)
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

// MemberUpkeep erases the saved copies whose 30 days are over, settles an undo that kept its copy,
// and reminds the admins once a day while a removal or an undo is unfinished.
func (s *Server) MemberUpkeep(ctx context.Context) {
	if err := s.expireRemovedMembers(ctx); err != nil {
		s.log.Error("removed member upkeep failed", "error", err)
	}
	if svc := s.cfg.Cloudflare; svc != nil {
		if err := svc.SettleRestored(ctx); err != nil && !errors.Is(err, cfsync.ErrBusy) {
			s.log.Error("settling an undone removal failed", "error", err)
		}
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
	s.cfg.Alerts.Alert(ctx, "member-removal-unfinished", "A member removal or its undo isn't finished: Cloudflare and the dashboard disagree, and an officer account may be on or off when it shouldn't be. Open Members, turn on Show removed, and finish it there.")
}
