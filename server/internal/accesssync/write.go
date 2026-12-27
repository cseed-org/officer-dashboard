package accesssync

import (
	"context"

	"officerdashboard/internal/store"
)

// writeIntents commits what the coming PUT changes, and the approval that stands for it.
func (s *Service) writeIntents(ctx context.Context, in *Input, plan *Plan, add, remove []string, expected string, lifted bool, now int64) error {
	return s.DB.Write(ctx, func(w *store.Queries) error {
		for _, email := range add {
			if err := w.SetAccessMember(ctx, email, StateAdding, nil, nil, memberSource(in.Wanted[email]), now); err != nil {
				return err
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

// landedApproved reports whether the unconfirmed write this pass finds in the group was an approved
// one: writeIntents keeps an approval next to a pending write only for that write.
func landedApproved(st store.AccessSyncState, plan *Plan) bool {
	return st.HeldPlan == nil && st.ApprovedFingerprint != nil && st.PendingFingerprint != nil && *st.PendingFingerprint == plan.GroupFingerprint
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
