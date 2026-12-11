package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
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
}

type memberUndoAccount struct {
	UserID   string `json:"userId"`
	WasOwner bool   `json:"wasOwner"`
}

func undoOf(st store.MemberStatus) (memberUndo, error) {
	var undo memberUndo
	if st.Undo == nil {
		return undo, nil
	}
	err := json.Unmarshal([]byte(*st.Undo), &undo)
	return undo, err
}

// MemberAccessDTO says where revoking Cloudflare Access stands: none, removed, queued, held or
// by_hand. Message is the sentence the officer reads.
type MemberAccessDTO struct {
	State   string `json:"state"`
	Message string `json:"message"`
}

// linkedAccounts are the active officer accounts that belong to a member: they share an email
// with this record and with no other member's, so removing a duplicate record of someone never
// locks them out.
func linkedAccounts(ctx context.Context, q *store.Queries, p cloudflare.Person) ([]store.User, error) {
	mine := personEmails(p)
	others, err := q.OtherMemberEmails(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	out := []store.User{}
	for _, u := range users {
		match, shared := false, false
		for _, e := range []*string{u.SchoolEmail, u.PersonalEmail, u.Email} {
			if v := store.Fold(strings.TrimSpace(deref(e))); v != "" {
				match = match || slices.Contains(mine, v)
				shared = shared || others[v]
			}
		}
		if u.Active && match && !shared {
			out = append(out, u)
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
// that an owner would be left.
func (c *Ctx) revocableAccounts(ctx context.Context, q *store.Queries, p cloudflare.Person) ([]store.User, error) {
	accounts, err := linkedAccounts(ctx, q, p)
	if err != nil {
		return nil, err
	}
	owners := 0
	for _, u := range accounts {
		if u.IsOwner {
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
	return accounts, nil
}

// revokeMemberAccess ends everything a member can sign in to, in the transaction that removes
// them, and returns what Undo has to put back. Turning an account off bumps the Access sync's
// generation (migration 0040), so the change is queued once this commits; kickMemberAccess wakes
// the sync at once.
func (c *Ctx) revokeMemberAccess(ctx context.Context, w *store.Queries, p cloudflare.Person) (memberUndo, error) {
	undo := memberUndo{Accounts: []memberUndoAccount{}}
	accounts, err := c.revocableAccounts(ctx, w, p)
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
// the caller may and that nobody else has taken their sign-in email since.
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
		if u.Active {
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
// person signs in again.
func (c *Ctx) restoreMemberAccess(ctx context.Context, w *store.Queries, undo memberUndo) error {
	accounts, err := c.restorableAccounts(ctx, w, undo)
	if err != nil {
		return err
	}
	for _, r := range accounts {
		if err := w.UpdateUser(ctx, r.user.ID, store.UserPatch{Active: store.Set(true)}, c.S.nowMs()); err != nil {
			return err
		}
		if r.wasOwner {
			if err := w.SetOwner(ctx, r.user.ID, true, c.S.nowMs()); err != nil {
				return err
			}
		}
		after, err := w.UserByID(ctx, r.user.ID)
		if err != nil {
			return err
		}
		if err := c.audit(ctx, w, "user.updated", "user", after.ID, userSnapshot(&r.user), userSnapshot(after)); err != nil {
			return err
		}
	}
	return nil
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
	accessHeld    = MemberAccessDTO{"held", "Cloudflare: held for approval on the Officers page."}
	accessInvited = MemberAccessDTO{"by_hand", "Cloudflare: a pending officer invite still lets them in. Revoke it on the Officers page."}
	accessNoSync  = MemberAccessDTO{"by_hand", "Cloudflare: the Access sync isn't set up on this server, so remove their email in Cloudflare by hand."}
	accessForeign = MemberAccessDTO{"by_hand", "Cloudflare: their email wasn't added by the dashboard, so remove it in Cloudflare by hand."}
)

// memberAccess says where a removed member's Cloudflare Access stands. With fresh it plans from
// the group as it is now (one read of Cloudflare, no write), so a removal that will be held is
// reported as held at once; otherwise, or when that read fails, it goes by the sync's records.
func (c *Ctx) memberAccess(ctx context.Context, q *store.Queries, p cloudflare.Person, undo memberUndo, fresh bool) (MemberAccessDTO, error) {
	for _, e := range personEmails(p) {
		kind, _, err := q.AccessEmailHolder(ctx, e, "")
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return MemberAccessDTO{}, err
		}
		if err == nil && kind == "invite" {
			return accessInvited, nil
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
	if fresh {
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
	if st.HeldPlan != nil {
		var h accesssync.HeldPlan
		if json.Unmarshal([]byte(*st.HeldPlan), &h) == nil && h.Plan != nil {
			if slices.ContainsFunc(h.Plan.Removes, func(it accesssync.Item) bool { return slices.Contains(emails, it.Email) }) {
				return accessHeld, nil
			}
		}
	}
	if st.Paused {
		return accessPaused, nil
	}
	return accessQueued, nil
}
