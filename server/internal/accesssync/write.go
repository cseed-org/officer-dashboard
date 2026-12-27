package accesssync

import (
	"context"

	"officerdashboard/internal/store"
)

// writeIntents commits what the coming PUT changes, and the approval that stands for it.
func (s *Service) writeIntents(ctx context.Context, in *Input, plan *Plan, add, remove []string, expected string, lifted bool, now int64) error {
	return s.DB.Write(ctx, func(w *store.Queries) error {
		for _, email := range add {
			p := in.Wanted[email]
			if err := w.SetAccessMember(ctx, email, StateAdding, nil, nil, memberSource(p), now); err != nil {
				return err
			}
			// Kept with the row: when the answer is lost, the next read has only that to go by.
			if p.GroupID != "" || in.Members[email].InviteGroupID != nil {
				if err := w.SetAccessMemberGroup(ctx, email, groupID(p), p.GroupID != "" && lifted); err != nil {
					return err
				}
			}
		}
		for _, email := range remove {
			if err := w.SetAccessMember(ctx, email, StateRemoving, nil, nil, nil, now); err != nil {
				return err
			}
		}
		// An approval next to a pending write is always that write's own: drop any other, such as
		// one given during this pass for the plan it replaced.
		patch := store.AccessStatePatch{PendingFingerprint: store.Set(expected), ApprovedFingerprint: store.Clear[string]()}
		if lifted {
			// Keep the approval for this exact plan until the write is verified. Once started, the
			// same plan is no longer a preview.
			same := *plan
			same.Preview = false
			patch.ApprovedFingerprint = store.Set(planFingerprint(&same))
		}
		return w.PatchAccessSyncState(ctx, patch)
	})
}

func groupID(p Person) *string {
	if p.GroupID == "" {
		return nil
	}
	return &p.GroupID
}

// recordLanded records the wanted emails a pass finds in the group that weren't recorded as added:
// a write that landed after all, or an email someone put back by hand. What an unanswered write
// added for a group invite is told by its row, not by who is wanted now: the person may have joined
// since, or the group may be over, and then the pass removes them again.
func (s *Service) recordLanded(ctx context.Context, w *store.Queries, in *Input, plan *Plan, now int64) error {
	for _, email := range plan.Claims {
		m, p, approved := in.Members[email], in.Wanted[email], false
		if m.State == StateAdding && m.InviteGroupID != nil {
			p.GroupID, approved = *m.InviteGroupID, m.GroupApproved
		}
		if err := w.SetAccessMember(ctx, email, StateAdded, &now, nil, memberSource(p), now); err != nil {
			return err
		}
		action, entry := "access.added", addedEntry(p, email, approved)
		if m.State == StateMissing {
			action = "access.readded_by_hand"
		}
		entry["was"], entry["confirmedBy"] = m.State, "group read"
		if err := s.audit(ctx, w, action, email, entry, now); err != nil {
			return err
		}
	}
	for _, it := range plan.Removes {
		m := in.Members[it.Email]
		if m.State != StateAdding || m.InviteGroupID == nil {
			continue
		}
		if err := w.SetAccessMember(ctx, it.Email, StateAdded, &now, nil, nil, now); err != nil {
			return err
		}
		entry := map[string]any{"email": it.Email, "source": SourceInvite, "groupId": *m.InviteGroupID, "was": m.State, "confirmedBy": "group read"}
		if m.GroupApproved {
			entry["approved"] = true
		}
		if err := s.audit(ctx, w, "access.added", it.Email, entry, now); err != nil {
			return err
		}
	}
	return nil
}

// recordWrite records a verified write. It returns how many removals were quick ones.
func (s *Service) recordWrite(ctx context.Context, in *Input, add, remove []string, after *Group, lifted bool, now int64) (quick int, err error) {
	err = s.DB.Write(ctx, func(w *store.Queries) error {
		for _, email := range add {
			if err := w.SetAccessMember(ctx, email, StateAdded, &now, nil, memberSource(in.Wanted[email]), now); err != nil {
				return err
			}
			if err := s.audit(ctx, w, "access.added", email, addedEntry(in.Wanted[email], email, lifted), now); err != nil {
				return err
			}
		}
		quick = 0
		for _, email := range remove {
			if err := w.DeleteAccessMember(ctx, email); err != nil {
				return err
			}
			n, err := s.removed(ctx, w, email, in.Members[email], FromAccount(in.Members[email]), now, "")
			if err != nil {
				return err
			}
			quick += n
		}
		patch := store.AccessStatePatch{GroupFingerprint: store.Set(after.Fingerprint()), PendingFingerprint: store.Clear[string](), GroupName: store.Set(after.Name)}
		if lifted {
			patch.ApprovedFingerprint = store.Clear[string]()
		}
		return w.PatchAccessSyncState(ctx, patch)
	})
	return quick, err
}
