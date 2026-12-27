package accesssync

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"officerdashboard/internal/store"
)

// What adding people to a group invite (docs/api.md, "Group invites") means for the Access group.
const (
	GroupAdding     = "adding"      // the next pass adds them
	GroupApproved   = "approved"    // more than the additions limit, and the caller approved exactly these
	GroupHeld       = "held"        // waits for someone with Approve sign-in changes
	GroupPaused     = "paused"      // the sync is paused
	GroupNotStarted = "not_started" // the sync hasn't started for this group
	GroupUnknown    = "unknown"     // Cloudflare or a running pass didn't answer in time
)

// groupInviteWait bounds AddGroupInvite, which a person waits for.
const groupInviteWait = 10 * time.Second

// ErrNotApprover is what authorize answers when the caller may not approve sign-in changes.
var ErrNotApprover = errors.New("not allowed to approve sign-in changes")

// AddGroupInvite says what the next pass does with the people just added to a group invite, and
// approves it for a caller who may (authorize, run inside the write), but only when the size of
// this pass is all that holds it and it changes nothing except adding people of this one group.
// Any other plan stays held for a person to read. It reads the Access group once and writes
// nothing to Cloudflare: the pass does, if it still plans exactly the same.
func (s *Service) AddGroupInvite(ctx context.Context, groupID string, authorize func(w *store.Queries) (actorID string, err error)) string {
	ctx, cancel := context.WithTimeout(ctx, groupInviteWait)
	defer cancel()
	defer s.Kick()
	for !s.runMu.TryLock() {
		select {
		case <-ctx.Done():
			return GroupUnknown
		case <-time.After(50 * time.Millisecond):
		}
	}
	defer s.runMu.Unlock()
	for range 3 {
		state, again, err := s.groupInvitePlan(ctx, groupID, authorize)
		if err != nil {
			s.Log.Warn("access sync: could not check a group invite", "error", err)
			return GroupUnknown
		}
		if !again {
			return state
		}
	}
	return GroupUnknown
}

// groupInvitePlan is one try; again means the database changed since it was read.
func (s *Service) groupInvitePlan(ctx context.Context, groupID string, authorize func(w *store.Queries) (string, error)) (state string, again bool, err error) {
	st, err := s.DB.Read().AccessSyncState(ctx)
	if err != nil {
		return "", false, err
	}
	if pausedCheck(st) {
		return GroupPaused, false, nil
	}
	plan, snap, err := s.Preview(ctx)
	if err != nil {
		return "", false, err
	}
	if plan.Preview {
		return GroupNotStarted, false, nil
	}
	add, _, held := plan.Decide(nil)
	if len(plan.Adds) == len(add) {
		return GroupAdding, false, nil
	}
	if !onlyThisGroup(plan, held, groupID) || snap.State.PendingFingerprint != nil {
		return GroupHeld, false, nil
	}
	state = GroupApproved
	now := s.now().UnixMilli()
	err = s.DB.Write(ctx, func(w *store.Queries) error {
		actor, err := authorize(w)
		if errors.Is(err, ErrNotApprover) {
			state = GroupHeld
			return nil
		}
		if err != nil {
			return err
		}
		cur, err := w.AccessSyncState(ctx)
		if err != nil {
			return err
		}
		if cur.Generation != snap.State.Generation || cur.Paused {
			again = true
			return nil
		}
		raw, err := json.Marshal(HeldPlan{Plan: plan, Holds: held})
		if err != nil {
			return err
		}
		// The pass acts on an approval only while it names the stored held plan (boundApproval).
		if err := w.PatchAccessSyncState(ctx, store.AccessStatePatch{HeldPlan: store.Set(string(raw)), HeldReason: store.Set(held[0].Reason),
			HeldAt: store.Set(now), ApprovedFingerprint: store.Set(plan.Fingerprint)}); err != nil {
			return err
		}
		return s.auditBy(ctx, w, &actor, "access.approved", "group", map[string]any{"fingerprint": plan.Fingerprint, "preview": false,
			"adds": itemEmails(plan.Adds), "removes": []string{}, "inviteGroupId": groupID}, now)
	})
	return state, again, err
}

// onlyThisGroup reports whether a held plan does nothing but add people waiting in one group
// invite, and waits only because they are many.
func onlyThisGroup(p *Plan, held []Hold, groupID string) bool {
	return len(held) == 1 && held[0].Guard == "G3" && held[0].Scope == "all" && held[0].Approvable &&
		!p.Drift && len(p.Removes) == 0 && len(p.Adds) > 0 &&
		!slices.ContainsFunc(p.Adds, func(it Item) bool { return it.GroupID != groupID })
}

func itemEmails(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Email
	}
	return out
}
