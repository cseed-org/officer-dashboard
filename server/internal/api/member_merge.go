package api

import (
	"context"
	"errors"
	"slices"
	"time"

	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// mergeSettled refuses to change a member while a merge of theirs, or its undo, isn't finished:
// D1 may be half way, and statements it never answered may still run. The caller holds the lock.
func (c *Ctx) mergeSettled(personID string) error {
	return c.mergeSettledIn(c.S.db.Read(), personID)
}

// answerSettledIn is that for everybody an answer about a guest is about.
func (c *Ctx) answerSettledIn(q *store.Queries, id string) error {
	members, err := q.AnswerMembers(c.Context(), id)
	if err != nil {
		return err
	}
	for _, m := range members {
		if err := c.mergeSettledIn(q, m); err != nil {
			return err
		}
	}
	return nil
}

func (c *Ctx) mergeSettledIn(q *store.Queries, personID string) error {
	unsettled, stuck, err := q.MemberMergeUnsettled(c.Context(), personID)
	switch {
	case err != nil:
		return err
	case stuck:
		return conflict("Nothing was changed: a merge of this member's records, or its undo, stopped half way because Cloudflare had something unexpected. Someone who looks after the dashboard has to settle it first.")
	case unsettled:
		return conflict("Nothing was changed: Cloudflare hasn't confirmed a merge of this member's records, or its undo, yet. The dashboard checks it by itself; try again in 20 minutes.")
	}
	return nil
}

// readMerged finds what was merged into a member for Remove and Delete, and refuses what a merge is
// in the way of. Delete covers both records, so it is refused when either ID is somebody else now.
func (c *Ctx) readMerged(d1 *cloudflare.Client, t *memberTarget, remove bool) error {
	ctx, q, id := c.Context(), c.S.db.Read(), t.person.ID
	if err := c.mergeSettledIn(q, id); err != nil {
		return err
	}
	if t.gone() {
		undo, err := undoOf(*t.past)
		if err != nil {
			return err
		}
		t.person.JoinDate = undo.Joined // the rest of them was erased
	}
	var err error
	if t.merged, err = q.MergedRecords(ctx, id, t.person.JoinDate); err != nil {
		return err
	}
	merges, err := q.MemberMerges(ctx)
	if err != nil {
		return err
	}
	for _, m := range merges {
		if !m.Names(id) || m.UndoUntil <= c.S.nowMs() {
			continue
		}
		until := time.UnixMilli(m.UndoUntil).In(c.S.clubLocation(ctx, q)).Format("January 2, 3:04 PM")
		switch {
		case m.KeptID != id || !slices.Contains(slices.Concat(t.merged.IDs, t.merged.Reused), m.ExtraID):
			return conflict("Nothing was changed: another member had this ID before, and a merge of their records can still be undone until " + until + ". Try again after that.")
		case remove:
			return conflict("Nothing was changed: two records were merged into this member, and that can still be undone until " + until + ". Undo the merge first, or remove them after that.")
		}
	}
	if len(t.merged.IDs)+len(t.merged.Reused) == 0 {
		return nil
	}
	return c.sameMerged(d1, *t, remove)
}

// sameMerged asks D1 whether the IDs of a merged member are still theirs.
func (c *Ctx) sameMerged(d1 *cloudflare.Client, t memberTarget, remove bool) error {
	ctx, cancel := freshContext(c.Context(), memberEmailsTimeout)
	defer cancel()
	const unread = "Cloudflare D1 could not be read, so nothing was changed."
	if !t.gone() {
		live, err := d1.ReadMember(ctx, t.person.ID)
		if err != nil {
			return fail(502, "internal", unread+d1Reason(err))
		}
		if live != nil {
			if p, err := live.Member(); err != nil {
				return err
			} else if p.JoinDate != t.person.JoinDate {
				return conflict("Nothing was changed: another record was merged into this member, and someone registered again under their ID since. The dashboard can't tell what is whose.")
			}
		}
	}
	if remove {
		return nil
	}
	reused := len(t.merged.Reused) > 0
	for _, old := range t.merged.IDs {
		if old == t.person.ID || reused {
			continue
		}
		live, err := d1.ReadMember(ctx, old)
		if err != nil {
			return fail(502, "internal", unread+d1Reason(err))
		}
		reused = live != nil
	}
	if reused {
		return conflict("Nothing was changed: someone registered again under the ID of a record that was merged into this member, so what is about whom isn't clear. Delete that member first.")
	}
	return nil
}

// neededForMerge refuses to delete a member that the saved copy of somebody else's merge points at:
// the merge could never be undone without them.
func (c *Ctx) neededForMerge(id string) error {
	merges, err := c.S.db.Read().MemberMerges(c.Context())
	if err != nil {
		return err
	}
	for _, m := range merges {
		if m.Names(id) || m.Settled() && m.UndoUntil <= c.S.nowMs() {
			continue
		}
		was := m.Plan.First()
		a, err1 := (cloudflare.MemberRecord{Person: was.Kept, Self: m.Plan.Self}).PointsAt(id)
		b, err2 := (cloudflare.MemberRecord{Person: was.Extra, Self: m.Plan.Self}).PointsAt(id)
		if err := errors.Join(err1, err2); err != nil {
			return err
		}
		if a+b != "" {
			return conflict("Nothing was changed: the saved copy of two other members' merge points at this one, and that merge could never be undone without them. Undo that merge first, or try again when its 30 days are over.")
		}
	}
	return nil
}

// deleteMerged is the part of Delete about the records merged into the member: each old ID gets its
// own entry, which lets the ones filed under it be blanked, and nothing is kept of the merges.
func (c *Ctx) deleteMerged(ctx context.Context, w *store.Queries, t memberTarget, operation string) error {
	for _, old := range t.merged.IDs {
		if old == t.person.ID {
			continue
		}
		if err := c.audit(ctx, w, "member.deleted", "member", old, nil, map[string]any{"operation": operation, "mergedInto": t.person.ID}); err != nil {
			return err
		}
		if _, err := w.ScrubMemberAudit(ctx, old, 0); err != nil {
			return err
		}
	}
	return w.ForgetMerged(ctx, t.person.ID, t.person.JoinDate)
}

// undoMayRun refuses to delete a member while an Undo of their removal that D1 never answered can
// still run: it would put them back after this.
func (c *Ctx) undoMayRun(id string) error {
	lost, err := c.S.db.Read().LostUndo(c.Context(), id, c.S.nowMs()-store.RemovalSettles.Milliseconds())
	if err != nil || lost == nil {
		return err
	}
	at := time.UnixMilli(*lost).Add(store.RemovalSettles + time.Minute - time.Millisecond).In(c.S.clubLocation(c.Context(), c.S.db.Read()))
	return conflict("Nothing was changed. Cloudflare never answered a recent Undo and could still make it, which would put them back after you delete them. Try again at " + at.Format("3:04 PM MST") + ".")
}
