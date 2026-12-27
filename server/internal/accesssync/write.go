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
			if ref := p.group(); ref != nil || in.Members[email].Group != nil {
				if err := w.SetAccessMemberGroup(ctx, email, ref, ref != nil && lifted); err != nil {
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

// group is who they are in a group invite, nil for everybody else.
func (p Person) group() *store.GroupRef {
	if p.GroupID == "" {
		return nil
	}
	return &store.GroupRef{GroupID: p.GroupID, PersonID: p.PersonID}
}

// auditEmail audits something about one email. Someone in a group invite is deleted when they don't
// join, and the audit log can't be cleaned, so their entry has ids in place of the name and email.
func (s *Service) auditEmail(ctx context.Context, w *store.Queries, action, email string, ref *store.GroupRef, entry map[string]any, now int64) error {
	entity, after := EmailEntry(email, ref, entry)
	return s.audit(ctx, w, action, entity, after, now)
}

// EmailEntry is the entity and the detail of an audit entry about one email.
func EmailEntry(email string, ref *store.GroupRef, entry map[string]any) (string, map[string]any) {
	if ref == nil {
		entry["email"] = email
		return email, entry
	}
	for _, k := range []string{"name", "inviteId", "invitedBy", "takenOver"} { // takenOver would list them by email
		delete(entry, k)
	}
	entry["groupId"], entry["personId"] = ref.GroupID, ref.PersonID
	return ref.PersonID, entry
}

// ApprovedEntry adds what an approved plan changes to its audit entry: emails, and people of group
// invites by their ids.
func ApprovedEntry(ctx context.Context, w *store.Queries, p *Plan, entry map[string]any) (map[string]any, error) {
	refs, err := w.GroupRefs(ctx)
	if err != nil {
		return nil, err
	}
	for key, items := range map[string][]Item{"adds": p.Adds, "removes": p.Removes} {
		emails, people := []string{}, []store.GroupRef{}
		for _, it := range items {
			switch ref := refs[it.Email]; {
			case ref != nil && (key == "removes" || it.GroupID != ""):
				people = append(people, *ref)
			case it.GroupID != "": // gone since the plan was made
				people = append(people, store.GroupRef{GroupID: it.GroupID})
			default:
				emails = append(emails, it.Email)
			}
		}
		entry[key] = emails
		if len(people) > 0 {
			entry[map[string]string{"adds": "groupAdds", "removes": "groupRemoves"}[key]] = people
		}
	}
	return entry, nil
}

// keepSources records whom the emails the sync has stand for now.
func keepSources(ctx context.Context, w *store.Queries, in *Input) error {
	for email, m := range in.Members {
		p, ok := in.Wanted[email]
		if !ok {
			continue
		}
		// An invite's email now held by an account (accepted, or carried over from an expired
		// invite) is an account's from here on (R-4).
		if m.Source != nil && *m.Source == MemberFromInvite && p.Source != SourceInvite {
			if err := w.SetAccessMemberSource(ctx, email, MemberFromAccount); err != nil {
				return err
			}
		}
		// Joined, or moved between a group and an invite of their own. What is being added stays as
		// it was: recordLanded goes by it.
		ref := p.group()
		if m.State == StateAdding || ref == nil && m.Group == nil || ref != nil && m.Group != nil && *ref == *m.Group {
			continue
		}
		if err := w.SetAccessMemberGroup(ctx, email, ref, false); err != nil {
			return err
		}
	}
	return nil
}

// recordLanded records the wanted emails a pass finds in the group that weren't recorded as added:
// a write that landed after all, or an email someone put back by hand. What an unanswered write
// added for a group invite is told by its row, not by who is wanted now: the person may have joined
// since, or the group may be over, and then the pass removes them again.
func (s *Service) recordLanded(ctx context.Context, w *store.Queries, in *Input, plan *Plan, now int64) error {
	for _, email := range plan.Claims {
		m, p := in.Members[email], in.Wanted[email]
		ref, approved := p.group(), false
		if m.State == StateAdding && m.Group != nil {
			ref, approved = m.Group, m.GroupApproved
		}
		if err := w.SetAccessMember(ctx, email, StateAdded, &now, nil, memberSource(p), now); err != nil {
			return err
		}
		action, entry := "access.added", addedEntry(p, approved)
		if m.State == StateMissing {
			action = "access.readded_by_hand"
		}
		entry["was"], entry["confirmedBy"] = m.State, "group read"
		if err := s.auditEmail(ctx, w, action, email, ref, entry, now); err != nil {
			return err
		}
	}
	for _, it := range plan.Removes {
		m := in.Members[it.Email]
		if m.State != StateAdding || m.Group == nil {
			continue
		}
		if err := w.SetAccessMember(ctx, it.Email, StateAdded, &now, nil, nil, now); err != nil {
			return err
		}
		entry := addedEntry(Person{Source: SourceInvite}, m.GroupApproved)
		entry["was"], entry["confirmedBy"] = m.State, "group read"
		if err := s.auditEmail(ctx, w, "access.added", it.Email, m.Group, entry, now); err != nil {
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
			p := in.Wanted[email]
			if err := s.auditEmail(ctx, w, "access.added", email, p.group(), addedEntry(p, lifted && p.GroupID != ""), now); err != nil {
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
