package cfsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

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
	for _, raw := range submissions {
		var s cloudflare.Submission
		if err := json.Unmarshal(raw, &s); err != nil {
			return out, err
		}
		out.Submissions = append(out.Submissions, s)
	}
	return out, errors.Join(errs[:]...)
}

// tryMove is what the merge will change here. It refuses when the directory isn't what D1 has, or
// when somebody else would gain or lose something, and changes nothing.
func tryMove(ctx context.Context, q *store.Queries, m store.MemberMerge) (store.MergeLocal, error) {
	var out store.MergeLocal
	move, err := mergeMove(m, m.Plan.Last().Kept, m.Plan.Submissions, m.StartedAt)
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

// notMoved is for a merge that D1 has and the dashboard couldn't follow. The next looks try again; a
// person is asked at once when somebody else would lose or gain something, or else after mergeTries.
func (s *Service) notMoved(ctx context.Context, m store.MemberMerge, actor *string, why error) error {
	s.logger().Error("the dashboard's side of a member merge failed", "merge", m.ID, "error", why)
	if errors.Is(why, store.ErrMergeAffects) {
		return s.stuck(ctx, m, actor, "D1 has the merge, and moving the dashboard's own records would change something of another member")
	}
	return s.waits(ctx, m, actor, false, fmt.Sprintf("D1 has the merge, and the dashboard's own records could not be moved, %d looks in a row", mergeTries))
}
