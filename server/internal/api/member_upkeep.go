package api

import (
	"context"
	"errors"
	"time"

	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/store"
)

// expireRemovedMembers erases the private copies of removals and of merges whose 30 days are over.
func (s *Server) expireRemovedMembers(ctx context.Context) error {
	return s.db.Write(ctx, func(w *store.Queries) error {
		n, err := w.ExpireRemovedMembers(ctx, s.nowMs())
		if err == nil && n > 0 {
			s.log.Info("erased removed members' saved copies", "count", n)
		}
		if err != nil {
			return err
		}
		if n, err = w.ExpireMemberMerges(ctx, s.nowMs()); err == nil && n > 0 {
			s.log.Info("erased the saved copies of member merges", "count", n)
		}
		if err != nil {
			return err
		}
		return w.ForgetTraces(ctx)
	})
}

// StartMemberUpkeep runs MemberUpkeep now and every five minutes until ctx ends.
// WaitBackgroundFor waits for it.
func (s *Server) StartMemberUpkeep(ctx context.Context) {
	s.bg.Go(func() {
		t := time.NewTicker(5 * time.Minute)
		defer t.Stop()
		for {
			s.MemberUpkeep(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})
}

// MemberUpkeep erases the saved copies whose 30 days are over, settles merges, and a removal or undo
// that kept its copy, and reminds the admins once a day while something is unfinished.
func (s *Server) MemberUpkeep(ctx context.Context) {
	if err := s.expireRemovedMembers(ctx); err != nil {
		s.log.Error("removed member upkeep failed", "error", err)
	}
	if svc := s.cfg.Cloudflare; svc != nil {
		if err := svc.SettleMerges(ctx); err != nil && !errors.Is(err, cfsync.ErrBusy) {
			s.log.Error("settling a member merge failed", "error", err)
		}
		if err := svc.SettleRemovals(ctx); err != nil && !errors.Is(err, cfsync.ErrBusy) {
			s.log.Error("settling a removal or its undo failed", "error", err)
		}
	}
	s.remindOfMerges(ctx)
	n, err := s.db.Read().UnfinishedRemovals(ctx, s.nowMs())
	if err != nil {
		s.log.Error("unfinished removal check failed", "error", err)
		return
	}
	now := s.now()
	if n == 0 || now.Sub(s.removalReminder) < 24*time.Hour {
		return
	}
	s.removalReminder = now
	s.cfg.Alerts.Alert(ctx, "member-removal-unfinished", "A member removal or its undo isn't finished: Cloudflare and the dashboard disagree, and an officer account may be on or off when it shouldn't be. Open Members, turn on Show removed, and finish it there.")
}

func (s *Server) remindOfMerges(ctx context.Context) {
	stuck, err := s.db.Read().StuckMerges(ctx, s.d1Connected())
	if err != nil {
		s.log.Error("unfinished merge check failed", "error", err)
		return
	}
	now := s.now()
	if len(stuck) == 0 || now.Sub(s.mergeReminder) < 24*time.Hour {
		return
	}
	s.mergeReminder = now
	s.cfg.Alerts.Alert(ctx, "member-merge-unfinished", "A merge of two member records, or its undo, isn't finished: Cloudflare has something the dashboard didn't expect, doesn't answer, or isn't connected any more. Both original records are kept, and neither member can be changed here until an admin has settled it. Open Members to see which.")
}
