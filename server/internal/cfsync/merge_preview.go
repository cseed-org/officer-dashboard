package cfsync

import (
	"context"

	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// PreviewMerge plans a merge as Merge does and tries the dashboard's side of it, for the officer to
// see before they confirm it. It changes nothing, and refuses what Merge refuses. Both results hold
// private data. The caller holds the lock.
func (s *Service) PreviewMerge(ctx context.Context, r MergeRequest) (plan cloudflare.MergePlan, local store.MergeLocal, err error) {
	if err := r.check(); err != nil {
		return plan, local, err
	}
	if err := s.mergeable(ctx, s.DB.Read(), "", r.KeptID, r.ExtraID); err != nil {
		return plan, local, err
	}
	d1ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
	defer cancel()
	if plan, err = s.planMerge(d1ctx, r); err != nil {
		return plan, local, err
	}
	m := store.MemberMerge{KeptID: r.KeptID, ExtraID: r.ExtraID, StartedAt: s.nowMs(), StartedBy: &r.By, Plan: plan}
	return plan, local, s.DB.Write(ctx, func(q *store.Queries) error {
		local, err = tryMove(ctx, q, m)
		return err
	})
}
