package api

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"time"

	"officerdashboard/internal/accesssync"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// What removing a member does to the things they can sign in to. revokeMemberAccess is the one
// place a removal revokes access, restoreMemberAccess puts it back, and memberAccess says where
// Cloudflare stands.
//
// Today only officers (and invited officers) have Cloudflare Access, so these work on the linked
// officer accounts. When members get pages of their own: revoke the member's sign-in in
// revokeMemberAccess, record it in memberUndo, and add it to the other two.

// memberUndo is member_status.undo_json: what a removal changed besides the member's record.
type memberUndo struct {
	Accounts []memberUndoAccount `json:"accounts"`
	// Attendance is filled once the removal expires: the rows Delete still has to anonymise.
	Attendance []store.AttendanceRow `json:"attendance,omitempty"`
	// Versions are the names and emails of the person in other records this removal took, such as
	// a newer registration. The saved copy has only one of them, and an officer account or a past
	// event can have any. Erased with the copy.
	Versions []cloudflare.Person `json:"versions,omitempty"`
	// Builders are the Launchpad builders linked to the member. Erased with the copy.
	Builders []string `json:"builders,omitempty"`
	// Joined is their join date, once the removal expires and if a record had been merged into theirs.
	Joined string `json:"joined,omitempty"`
	// Expired is the expired removal whose place an unconfirmed one took, for store.DropRemoval. Its
	// accounts aren't among Accounts, or Undo would turn them back on.
	Expired *memberUndo `json:"expired,omitempty"`
}

// contactOf is the part of a person's record that finds their accounts and attendance.
func contactOf(p cloudflare.Person) cloudflare.Person {
	return cloudflare.Person{ID: p.ID, FirstName: p.FirstName, LastName: p.LastName, PreferredName: p.PreferredName, UWEmail: p.UWEmail, CSEmail: p.CSEmail, PersonalEmail: p.PersonalEmail}
}

// keepVersions records in a removal every version of the person that its saved copy doesn't have.
func keepVersions(st *store.MemberStatus, people []cloudflare.Person) error {
	_, saved, err := snapshotOf(*st)
	if err != nil {
		return err
	}
	undo, err := undoOf(*st)
	if err != nil {
		return err
	}
	if undo.Accounts == nil {
		undo.Accounts = []memberUndoAccount{}
	}
	undo.Versions = nil
	for _, p := range people {
		c := contactOf(p)
		if !slices.ContainsFunc(append(undo.Versions, contactOf(saved)), func(v cloudflare.Person) bool { return reflect.DeepEqual(v, c) }) {
			undo.Versions = append(undo.Versions, c)
		}
	}
	st.Undo, err = undoText(undo)
	return err
}

// keepBuilders adds the builders linked to the member now to those the removal has.
func keepBuilders(ctx context.Context, q *store.Queries, st *store.MemberStatus) (memberUndo, error) {
	undo, err := undoOf(*st)
	if err != nil {
		return undo, err
	}
	linked, err := q.MemberBuilders(ctx, st.PersonID)
	if err != nil {
		return undo, err
	}
	for _, id := range linked {
		if !slices.Contains(undo.Builders, id) {
			undo.Builders = append(undo.Builders, id)
		}
	}
	st.Undo, err = undoText(undo)
	return undo, err
}

type memberUndoAccount struct {
	UserID   string `json:"userId"`
	WasOwner bool   `json:"wasOwner"`
	// LeftOff: they were made a former officer since, so Undo neither turns the account on nor
	// gives ownership back (store.EndAccountUndo).
	LeftOff bool `json:"leftOff,omitempty"`
}

// leavesOff reports whether Undo leaves the account off: they are a former officer, or were made
// one after this removal.
func (a memberUndoAccount) leavesOff(ctx context.Context, q *store.Queries) (bool, error) {
	if a.LeftOff {
		return true, nil
	}
	return q.IsFormerOfficer(ctx, a.UserID)
}

// saveRemoval saves a removal that was read before Cloudflare was asked. Somebody can have been made
// a former officer since, so what store.EndAccountUndo marked in the row stays marked.
func saveRemoval(ctx context.Context, w *store.Queries, st store.MemberStatus) error {
	row, err := w.MemberStatus(ctx, st.PersonID)
	if errors.Is(err, store.ErrNotFound) {
		return w.SaveMemberStatus(ctx, st)
	}
	if err != nil {
		return err
	}
	now, err := undoOf(row)
	if err != nil {
		return err
	}
	undo, err := undoOf(st)
	if err != nil {
		return err
	}
	for i := range undo.Accounts {
		a := &undo.Accounts[i]
		if slices.ContainsFunc(now.Accounts, func(n memberUndoAccount) bool { return n.UserID == a.UserID && n.LeftOff }) {
			a.LeftOff = true
			if st.Undo, err = undoText(undo); err != nil {
				return err
			}
		}
	}
	return w.SaveMemberStatus(ctx, st)
}

func undoOf(st store.MemberStatus) (memberUndo, error) {
	var undo memberUndo
	if st.Undo == nil {
		return undo, nil
	}
	err := json.Unmarshal([]byte(*st.Undo), &undo)
	return undo, err
}

func undoText(undo memberUndo) (*string, error) {
	raw, err := json.Marshal(undo)
	text := string(raw)
	return &text, err
}

// MemberAccessDTO says where revoking Cloudflare Access stands: none, removed, queued, held,
// by_hand, or kept (their account stays on). Message is the sentence the officer reads.
type MemberAccessDTO struct {
	State   string `json:"state"`
	Message string `json:"message"`
}

// MemberAccountDTO is an officer account with one of a member's emails, named so the officer can
// see whose it is before and after. State: "on" is turned off by Remove and Delete; "shared"
// stays on, because another member record has the same email; "off" was turned off by this
// removal, and "left_off" too but its Undo leaves it off (a former officer's; "off" for a caller
// without Edit officers). Access: it has Cloudflare access, which the Access sync ends once the
// account is off.
type MemberAccountDTO struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	State  string `json:"state"`
	Access bool   `json:"access"`
}

const (
	accountOn     = "on"
	accountShared = "shared"
	accountOff    = "off"
	accountLeft   = "left_off"
)

// accountEmails are an officer account's emails, folded.
func accountEmails(u store.User) []string {
	return foldEmails(deref(u.SchoolEmail), deref(u.PersonalEmail), deref(u.Email))
}

// linkedAccount is an active officer account that shares an email with a member.
type linkedAccount struct {
	store.User
	// shared: another member record has one of its emails too, so removing this one (which may be
	// a duplicate of the same person) leaves the account alone.
	shared bool
}

// linkedAccounts are the active officer accounts with any of a member's emails.
func linkedAccounts(ctx context.Context, q *store.Queries, id string, emails []string) ([]linkedAccount, error) {
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	out, addresses := []linkedAccount{}, []string{}
	for _, u := range users {
		theirs := accountEmails(u)
		if u.Active && slices.ContainsFunc(theirs, func(e string) bool { return slices.Contains(emails, e) }) {
			out = append(out, linkedAccount{User: u})
			addresses = append(addresses, theirs...)
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	others, err := q.EmailsOfOthers(ctx, id, addresses)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].shared = slices.ContainsFunc(accountEmails(out[i].User), func(e string) bool { return others[e] })
	}
	return out, nil
}

// memberAccounts lists the officer accounts an action on a member touches, or left alone.
func (c *Ctx) memberAccounts(ctx context.Context, q *store.Queries, id string, emails []string, undo memberUndo) ([]MemberAccountDTO, error) {
	out := []MemberAccountDTO{}
	add := func(u store.User, state string) {
		email := deref(u.SchoolEmail)
		for _, e := range []*string{u.AccessEmail, u.Email, u.PersonalEmail} {
			if email == "" {
				email = deref(e)
			}
		}
		out = append(out, MemberAccountDTO{ID: u.ID, Name: u.Name, Email: email, State: state, Access: u.AccessEmail != nil && c.S.cfg.AccessSync != nil})
	}
	linked, err := linkedAccounts(ctx, q, id, emails)
	if err != nil {
		return nil, err
	}
	for _, a := range linked {
		state := accountOn
		if a.shared {
			state = accountShared
		}
		add(a.User, state)
	}
	for _, a := range undo.Accounts {
		u, err := q.UserByID(ctx, a.UserID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if u.Active {
			continue
		}
		left, err := a.leavesOff(ctx, q)
		if err != nil {
			return nil, err
		}
		// Who is a former officer is for Edit officers to know.
		if left && c.has(auth.EditOfficers) {
			add(*u, accountLeft)
		} else {
			add(*u, accountOff)
		}
	}
	return out, nil
}

// canAdminMember is the authority for Remove, Undo and Delete, read again on this transaction:
// Edit officers; Deactivate accounts too when an officer account changes with it; an owner when
// that account is (or was) an owner's.
func (c *Ctx) canAdminMember(q *store.Queries, accounts, owners int) error {
	if _, err := c.canIn(q, auth.EditOfficers); err != nil {
		return err
	}
	if accounts > 0 {
		if _, err := c.canIn(q, auth.DeactivateAccounts); err != nil {
			return err
		}
	}
	if owners > 0 {
		if _, err := c.ownerIn(q); err != nil {
			return err
		}
	}
	return nil
}

// revocableAccounts are the accounts a removal turns off, after checking that the caller may and
// that an owner would be left and that it isn't their own.
func (c *Ctx) revocableAccounts(ctx context.Context, q *store.Queries, id string, people []cloudflare.Person) ([]store.User, error) {
	linked, err := linkedAccounts(ctx, q, id, personEmails(people...))
	if err != nil {
		return nil, err
	}
	accounts, owners, own := []store.User{}, 0, false
	for _, a := range linked {
		if a.shared {
			continue
		}
		accounts = append(accounts, a.User)
		own = own || a.ID == c.User.ID
		if a.IsOwner {
			owners++
		}
	}
	if err := c.canAdminMember(q, len(accounts), owners); err != nil {
		return nil, err
	}
	if owners > 0 {
		all, err := q.Owners(ctx)
		if err != nil {
			return nil, err
		}
		if len(all) <= owners {
			return nil, conflict("Cannot remove the last owner")
		}
	}
	if own {
		// They would be signed out at once, with nobody left to undo it.
		return nil, conflict("You can't remove your own member record. Ask another officer to do it.")
	}
	return accounts, nil
}

// revokeMemberAccess ends everything a member can sign in to, in the transaction that removes
// them, and returns what Undo has to put back. Turning an account off bumps the Access sync's
// generation (migration 0040), so the change is queued once this commits; kickMemberAccess wakes
// the sync at once.
func (c *Ctx) revokeMemberAccess(ctx context.Context, w *store.Queries, id string, people []cloudflare.Person) (memberUndo, error) {
	undo := memberUndo{Accounts: []memberUndoAccount{}}
	accounts, err := c.revocableAccounts(ctx, w, id, people)
	if err != nil {
		return undo, err
	}
	for i := range accounts {
		undo.Accounts = append(undo.Accounts, memberUndoAccount{UserID: accounts[i].ID, WasOwner: accounts[i].IsOwner})
		if err := c.deactivateAccount(ctx, w, &accounts[i]); err != nil {
			return undo, err
		}
	}
	return undo, nil
}

// restorable is an account Undo turns back on.
type restorable struct {
	user     store.User
	wasOwner bool
}

// restorableAccounts are the accounts Undo turns back on (those still off), after checking that
// the caller may and that nobody else has taken their sign-in email since. One whose person was
// made a former officer since isn't among them.
func (c *Ctx) restorableAccounts(ctx context.Context, q *store.Queries, undo memberUndo) ([]restorable, error) {
	out, owners := []restorable{}, 0
	for _, a := range undo.Accounts {
		u, err := q.UserByID(ctx, a.UserID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		left, err := a.leavesOff(ctx, q)
		if err != nil {
			return nil, err
		}
		if u.Active || left {
			continue
		}
		if a.WasOwner {
			owners++
		}
		out = append(out, restorable{*u, a.WasOwner})
	}
	if err := c.canAdminMember(q, len(out), owners); err != nil {
		return nil, err
	}
	for _, r := range out {
		if err := checkAccessEmailFree(ctx, q, r.user.AccessEmail, r.user.DiscordID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// restoreMemberAccess undoes revokeMemberAccess. Sessions, agents and tokens stay ended: the
// person signs in again. It returns the names of the accounts left off. What the removal may give
// back is read again here: somebody can become a former officer while D1 answers.
func (c *Ctx) restoreMemberAccess(ctx context.Context, w *store.Queries, personID string) ([]string, error) {
	leftOff := []string{}
	st, err := w.MemberStatus(ctx, personID)
	if err != nil {
		return nil, err
	}
	undo, err := undoOf(st)
	if err != nil {
		return nil, err
	}
	accounts, err := c.restorableAccounts(ctx, w, undo)
	if err != nil {
		return nil, err
	}
	for _, r := range accounts {
		if err := w.UpdateUser(ctx, r.user.ID, store.UserPatch{Active: store.Set(true)}, c.S.nowMs()); err != nil {
			return nil, err
		}
		if r.wasOwner {
			if err := w.SetOwner(ctx, r.user.ID, true, c.S.nowMs()); err != nil {
				return nil, err
			}
		}
		after, err := w.UserByID(ctx, r.user.ID)
		if err != nil {
			return nil, err
		}
		if err := c.audit(ctx, w, "user.updated", "user", after.ID, userSnapshot(&r.user), userSnapshot(after)); err != nil {
			return nil, err
		}
	}
	for _, a := range undo.Accounts {
		left, err := a.leavesOff(ctx, w)
		if err != nil {
			return nil, err
		}
		if !left {
			continue
		}
		u, err := w.UserByID(ctx, a.UserID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if err == nil && !u.Active {
			leftOff = append(leftOff, u.Name)
		}
	}
	return leftOff, nil
}

// kickMemberAccess wakes the workers that act on a changed officer account.
func (c *Ctx) kickMemberAccess() {
	c.S.kickAccessSync()
	c.S.kickOrgCalendar()
}

var (
	accessNone    = MemberAccessDTO{"none", "No Cloudflare access to revoke."}
	accessRemoved = MemberAccessDTO{"removed", "Cloudflare: removed."}
	accessQueued  = MemberAccessDTO{"queued", "Cloudflare: queued. The Access sync removes them on its next run."}
	accessPaused  = MemberAccessDTO{"queued", "Cloudflare: queued. The Access sync is paused, so they are removed once it is resumed."}
	accessHeld    = MemberAccessDTO{"held", "Cloudflare: held for approval in " + accesssync.Where + "."}
	accessInvited = MemberAccessDTO{"by_hand", "Cloudflare: a pending officer invite still lets them in. Revoke it on the Officers page."}
	accessGrouped = MemberAccessDTO{"by_hand", "Cloudflare: a group invite still lets them in. Remove them from it on the Officers page."}
	accessNoSync  = MemberAccessDTO{"by_hand", "Cloudflare: the Access sync isn't set up on this server, so remove their email in Cloudflare by hand."}
	accessForeign = MemberAccessDTO{"by_hand", "Cloudflare: their email wasn't added by the dashboard, so remove it in Cloudflare by hand."}
)

// memberAccess says where a removed member's Cloudflare Access stands. With fresh it plans from
// the group as it is now (one read of Cloudflare, no write), so a removal that will be held is
// reported as held at once; otherwise, when that read fails, or while the sync is paused or
// failing, it goes by the sync's records.
// An account that stays on is always said too: nothing about it is revoked.
func (c *Ctx) memberAccess(ctx context.Context, q *store.Queries, emails []string, accounts []MemberAccountDTO, undo memberUndo, fresh bool) (MemberAccessDTO, error) {
	out, err := c.revokedAccess(ctx, q, emails, undo, fresh)
	if err != nil {
		return out, err
	}
	for _, a := range accounts {
		if a.State != accountShared {
			continue
		}
		kept := a.Name + "’s officer account stays on: another member record uses the same email."
		if out.State == accessNone.State {
			out = MemberAccessDTO{"kept", kept}
		} else {
			out.Message += " " + kept
		}
	}
	return out, nil
}

// undoLeavesOff says which accounts Undo leaves off.
func undoLeavesOff(accounts []MemberAccountDTO) string {
	said := ""
	for _, a := range accounts {
		if a.State == accountLeft {
			said += " Undo leaves " + a.Name + "’s officer account off, because they were made a former officer since. The Officers page can turn it on."
		}
	}
	return said
}

func (c *Ctx) revokedAccess(ctx context.Context, q *store.Queries, memberEmails []string, undo memberUndo, fresh bool) (MemberAccessDTO, error) {
	for _, e := range memberEmails {
		kind, _, err := q.AccessEmailHolder(ctx, e, "")
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return MemberAccessDTO{}, err
		}
		if err == nil && kind == "invite" {
			return accessInvited, nil
		}
		if err == nil && kind == "group" {
			return accessGrouped, nil
		}
	}
	emails := []string{}
	for _, a := range undo.Accounts {
		u, err := q.UserByID(ctx, a.UserID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return MemberAccessDTO{}, err
		}
		if !u.Active && u.AccessEmail != nil {
			emails = append(emails, *u.AccessEmail)
		}
	}
	if len(emails) == 0 {
		return accessNone, nil
	}
	svc := c.S.cfg.AccessSync
	if svc == nil {
		return accessNoSync, nil
	}
	st, err := q.AccessSyncState(ctx)
	if err != nil {
		return MemberAccessDTO{}, err
	}
	// Paused or backing off, the sync calls nothing, so neither does this.
	if fresh && !st.Paused && st.Failures == 0 {
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if plan, snap, err := svc.Preview(readCtx); err == nil {
			return plannedAccess(plan, emails, snap.State.Paused), nil
		}
	}
	return recordedAccess(ctx, q, emails)
}

// plannedAccess reads the outcome off a fresh plan.
func plannedAccess(plan *accesssync.Plan, emails []string, paused bool) MemberAccessDTO {
	_, remove, _ := plan.Decide(nil)
	out := accessRemoved
	for _, e := range emails {
		planned := slices.ContainsFunc(plan.Removes, func(it accesssync.Item) bool { return it.Email == e })
		switch {
		case slices.Contains(plan.Unrecorded, e):
			return accessForeign
		case planned && !slices.Contains(remove, e):
			return accessHeld
		case planned:
			out = accessQueued
		}
	}
	if out == accessQueued && paused {
		return accessPaused
	}
	return out
}

// recordedAccess reads the outcome off the sync's own tables, with no Cloudflare call.
func recordedAccess(ctx context.Context, q *store.Queries, emails []string) (MemberAccessDTO, error) {
	members, err := q.AccessMembers(ctx)
	if err != nil {
		return MemberAccessDTO{}, err
	}
	if !slices.ContainsFunc(members, func(m store.AccessMember) bool {
		return m.State != accesssync.StateMissing && slices.Contains(emails, m.Email)
	}) {
		return accessRemoved, nil
	}
	st, err := q.AccessSyncState(ctx)
	if err != nil {
		return MemberAccessDTO{}, err
	}
	if h := accesssync.ParseHeld(st.HeldPlan); h != nil && slices.ContainsFunc(h.Plan.Removes, func(it accesssync.Item) bool { return slices.Contains(emails, it.Email) }) {
		return accessHeld, nil
	}
	if st.Paused {
		return accessPaused, nil
	}
	return accessQueued, nil
}
