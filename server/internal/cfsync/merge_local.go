package cfsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// The dashboard's own side of a merge (store.MoveMerged): tried before D1 is asked, and done once D1
// is shown to have the merge.

func personOf(raw json.RawMessage) (cloudflare.Person, error) {
	return cloudflare.MemberRecord{Person: raw}.Member()
}

// mergeMove is the merge with these rows of the kept member.
func mergeMove(m store.MemberMerge, kept json.RawMessage, submissions []json.RawMessage, at int64) (store.MergeMove, error) {
	out := store.MergeMove{ID: m.ID, By: m.StartedBy, Now: at}
	var errs [3]error
	out.WasKept, errs[0] = personOf(m.Plan.First().Kept)
	out.WasExtra, errs[1] = personOf(m.Plan.First().Extra)
	out.Kept, errs[2] = personOf(kept)
	var err error
	if out.Submissions, err = formsOf(submissions); err != nil {
		return out, err
	}
	for i := range out.Submissions {
		out.Submissions[i].PersonID = m.KeptID // a plan has them as they were
	}
	return out, errors.Join(errs[:]...)
}

// tryMove is what the merge will change here. It refuses when the directory isn't what D1 has, or
// when somebody else would gain or lose something, and changes nothing.
func tryMove(ctx context.Context, q *store.Queries, m store.MemberMerge) (store.MergeLocal, error) {
	var out store.MergeLocal
	move, err := mergeMove(m, m.Plan.Last().Kept, m.Plan.FormsAfter(), m.StartedAt)
	if err != nil {
		return out, unplanned(err)
	}
	for _, p := range []cloudflare.Person{move.WasKept, move.WasExtra} {
		listed, err := q.Member(ctx, p.ID)
		if errors.Is(err, store.ErrNotFound) || err == nil && !reflect.DeepEqual(listed, p) {
			return out, refuse("One of these records has changed in Cloudflare since the last sync. Run a sync, then look at them again.")
		}
		if err != nil {
			return out, err
		}
	}
	err = q.Trial(ctx, func() (err error) {
		out, err = q.MoveMerged(ctx, move)
		return err
	})
	if errors.Is(err, store.ErrMergeAffects) {
		return out, refuse("The merge would change whose an email address, an event visit or an officer account is for somebody other than these two. Nothing was changed.")
	}
	return out, err
}

func moveLocal(ctx context.Context, q *store.Queries, m store.MemberMerge, now cloudflare.MergeView, at int64) (*store.MergeLocal, error) {
	move, err := mergeMove(m, now.Kept, now.Submissions, at)
	if err != nil {
		return nil, err
	}
	move.Made = true
	out, err := q.MoveMerged(ctx, move)
	return &out, err
}

// movedCounts is how many rows changed, by section, for the audit log.
func movedCounts(l *store.MergeLocal) map[string]int {
	out := map[string]int{}
	for name, s := range l.Sections {
		for key, was := range s.Original {
			if string(was) != string(s.Intended[key]) {
				out[name]++
			}
		}
	}
	return out
}

// moveBack is the dashboard's side of the undo, with these two rows of D1 and the rest of back.
func moveBack(ctx context.Context, q *store.Queries, m store.MemberMerge, kept, extra json.RawMessage, back store.MergeBack) ([]store.MergeStay, error) {
	if m.Moved == nil {
		return nil, errors.New("the merge has no record of what it moved in the dashboard")
	}
	back.Moved = *m.Moved
	var errs [4]error
	back.Merged, errs[0] = personOf(m.Plan.Last().Kept)
	back.Kept, errs[1] = personOf(kept)
	back.Extra, errs[2] = personOf(extra)
	back.Discord, errs[3] = cloudflare.MemberRecord{Linked: m.Plan.Rows}.Discord()
	if err := errors.Join(errs[:]...); err != nil {
		return nil, err
	}
	return q.MoveBack(ctx, back)
}

// moveBackMade is that once D1 has the undo.
func (s *Service) moveBackMade(ctx context.Context, q *store.Queries, m store.MemberMerge, now cloudflare.MergeView, actor *string) ([]store.MergeStay, error) {
	forms, err := formsOf(now.Submissions)
	if err != nil {
		return nil, err
	}
	return moveBack(ctx, q, m, now.Kept, now.Extra, store.MergeBack{Submissions: forms, By: actor, Now: s.nowMs(), Made: true})
}

// tryBack is what the undo that is planned would do. It refuses as tryMove, and changes nothing.
func tryBack(ctx context.Context, q *store.Queries, m store.MemberMerge, undo cloudflare.MergePlan) (out UndoOutcome, err error) {
	forms, err := formsOf(undo.Submissions)
	if err != nil {
		return out, unplanned(err)
	}
	for i := range forms {
		forms[i].PersonID = m.KeptID
		if slices.Contains(undo.Last().ExtraOwns, forms[i].ID) {
			forms[i].PersonID = m.ExtraID
		}
	}
	var errs [2]error
	out.Kept, errs[0] = personOf(undo.Last().Kept)
	out.Extra, errs[1] = personOf(undo.Last().Extra)
	if err := errors.Join(errs[:]...); err != nil {
		return out, unplanned(err)
	}
	out.Rows = undo.Rows
	guests, err := q.GuestVisits(ctx)
	if err != nil {
		return out, err
	}
	err = q.Trial(ctx, func() (err error) {
		if out.Stays, err = moveBack(ctx, q, m, undo.Last().Kept, undo.Last().Extra, store.MergeBack{Submissions: forms, Now: m.StartedAt}); err != nil {
			return err
		}
		out.Back, err = q.MergeReturned(ctx, m.KeptID, m.ExtraID)
		return err
	})
	out.Back.GuestVisits -= guests
	switch {
	case errors.Is(err, store.ErrMergeEdited):
		return out, &MergeRefused{Reason: "The potential alum mark was changed since the merge. Undo never overwrites that, so this merge can't be undone any more.", AlumMark: true}
	case errors.Is(err, store.ErrMergeAffects):
		return out, refuse("The undo would change whose an email address, an event visit or an officer account is for somebody else, or put an officer's link in doubt. Nothing was changed.")
	}
	return out, err
}

func formsOf(rows []json.RawMessage) ([]cloudflare.Submission, error) {
	out := make([]cloudflare.Submission, len(rows))
	for i, raw := range rows {
		if err := json.Unmarshal(raw, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// notMoved is for a merge or undo that D1 has and the dashboard couldn't follow. The next looks try again; a
// person is asked at once when somebody else would lose or gain something, or else after mergeTries.
func (s *Service) notMoved(ctx context.Context, m store.MemberMerge, actor *string, why error) error {
	s.logger().Error("the dashboard's side of a member merge failed", "merge", m.ID, "error", why)
	if errors.Is(why, store.ErrMergeAffects) || errors.Is(why, store.ErrMergeEdited) {
		return s.stuck(ctx, m, actor, "Cloudflare has finished, but the dashboard would have to change something of another member, or a later edit")
	}
	return s.waits(ctx, m, actor, false, fmt.Sprintf("Cloudflare has finished, but the dashboard couldn't save its own part %d times in a row", mergeTries))
}
