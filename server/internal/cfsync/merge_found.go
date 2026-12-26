package cfsync

import (
	"context"
	"errors"
	"slices"
	"time"

	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// An unsettled merge or undo for the person who has to settle it: what D1 holds, what is in the way,
// and one more look on demand. Neither knows more than drive does, and nothing here sends D1 a
// statement that drive wouldn't.

// MergeFound is where an unsettled merge or undo stands now.
type MergeFound struct {
	// Answer is read, unreadable (however often it is asked), silent (this time) or not_connected. Only
	// with read is there anything else.
	Answer string
	// Wait is how long D1 may still run what was sent last; until then a look decides nothing.
	Wait time.Duration
	// Step is where in the plan D1 is, from 0 to End; -1 when it is nowhere for certain.
	Step, End int
	InTheWay  []store.MergeThing
}

func planOf(m store.MemberMerge) cloudflare.MergePlan {
	if m.Undo != nil {
		return *m.Undo
	}
	return m.Plan
}

// Found reads D1 and tries the dashboard's side, and changes nothing. The caller holds the lock.
func (s *Service) Found(ctx context.Context, m store.MemberMerge) (MergeFound, error) {
	out, plan := MergeFound{Answer: "not_connected"}, planOf(m)
	if !s.Client.D1Connected() {
		return out, nil
	}
	d1ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
	defer cancel()
	now, err := s.Client.ReadMerge(d1ctx, m.KeptID, m.ExtraID)
	if err != nil && !errors.Is(err, cloudflare.ErrUnreadable) {
		return MergeFound{Answer: "silent"}, nil
	}
	out.Answer, out.End = "read", len(plan.States)-1
	if m.ExpiresAt == nil { // never sent: drive drops it, whatever D1 holds
		return out, nil
	} else if err != nil {
		return MergeFound{Answer: "unreadable"}, nil
	}
	out.Wait = max(0, time.Duration(*m.ExpiresAt-now.Clock)*time.Second+mergeMargin)
	if out.Step, err = plan.At(now); err != nil {
		return MergeFound{Answer: "unreadable"}, nil
	}
	switch out.Step {
	case -1, 0: // a person has to compare the records, or both ends are as they were
	case out.End:
		out.InTheWay, err = s.localInTheWay(ctx, m, now)
	default:
		if out.InTheWay, err = s.d1InTheWay(d1ctx, plan, now, out.Step); err != nil {
			return MergeFound{Answer: "silent"}, nil
		}
		if len(out.InTheWay) == 0 && m.Problem != nil {
			out.InTheWay = []store.MergeThing{{Kind: "other", Key: *m.Problem}}
		}
	}
	return out, err
}

// localInTheWay tries what settle would do, and says what stops it.
func (s *Service) localInTheWay(ctx context.Context, m store.MemberMerge, now cloudflare.MergeView) ([]store.MergeThing, error) {
	err := s.DB.Write(ctx, func(q *store.Queries) error {
		return q.Trial(ctx, func() (err error) {
			if m.State == store.MergeUndoing {
				_, err = s.moveBackMade(ctx, q, m, now, nil)
			} else {
				_, err = moveLocal(ctx, q, m, now, s.nowMs())
			}
			return err
		})
	})
	if affects, ok := errors.AsType[*store.MergeAffects](err); ok {
		return affects.Things, nil
	}
	if errors.Is(err, store.ErrMergeEdited) {
		return []store.MergeThing{{Kind: "alum"}}, nil
	}
	if err != nil && m.Problem != nil {
		return []store.MergeThing{{Kind: "other", Key: *m.Problem}}, nil
	}
	return nil, err
}

// d1InTheWay is what stops a plan between two steps from going on and from going back: another
// structure, or somebody new with one of their UW addresses, when the way back gives one too. A row or
// a record that points at the extra member stops only one of the two.
func (s *Service) d1InTheWay(ctx context.Context, plan cloudflare.MergePlan, now cloudflare.MergeView, at int) ([]store.MergeThing, error) {
	if now.Structure != plan.Structure {
		return []store.MergeThing{{Kind: "structure"}}, nil
	}
	if !plan.BackGivesAddress(at) {
		return nil, nil
	}
	held, err := s.held(ctx, plan)
	out := []store.MergeThing{}
	for _, h := range held {
		i := slices.IndexFunc(plan.Held, func(o cloudflare.HeldAddress) bool { return o.Address == h.Address })
		for _, id := range h.By {
			if i < 0 || !slices.Contains(plan.Held[i].By, id) {
				out = append(out, store.MergeThing{Kind: "address", Key: h.Address, PersonID: id})
			}
		}
	}
	return out, err
}

// LookAgain does for one merge what the upkeep and the sync do for all, and logs who asked. agreed says
// whether they may, in the transaction that logs it and before D1 is asked. nil and *MergeNotMade mean
// that it is settled, at one end or the other. The caller holds the lock.
func (s *Service) LookAgain(ctx context.Context, m store.MemberMerge, by string, agreed func(q *store.Queries) error) error {
	if err := s.DB.Write(ctx, func(q *store.Queries) error {
		if err := agreed(q); err != nil {
			return err
		}
		return s.auditMerge(ctx, q, m, &by, "member.merge_looked_again", nil)
	}); err != nil {
		return err
	}
	d1ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
	defer cancel()
	return s.drive(ctx, d1ctx, m, &by, false)
}
