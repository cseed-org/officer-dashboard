package api

import (
	"context"
	"officerdashboard/internal/store"
)

// cachedMemberEmails is store.MemberIDsByEmail, kept for as long as no member changes. The generation
// is read first, so outside a transaction a change in between can only leave newer addresses under a
// generation that is over. Cached maps are immutable. A newer/older snapshot simply replaces the
// cache; neither can cause another transaction to use a mismatched generation.
func (c *Ctx) cachedMemberEmails(ctx context.Context, q *store.Queries) (map[string]string, error) {
	return c.S.cachedMemberEmails(ctx, q)
}

func (s *Server) cachedMemberEmails(ctx context.Context, q *store.Queries) (map[string]string, error) {
	generation, err := q.MemberGeneration(ctx)
	if err != nil {
		return nil, err
	}
	s.memberMu.Lock()
	kept, of := s.memberEmails, s.memberGeneration
	s.memberMu.Unlock()
	if kept != nil && of == generation {
		return kept, nil
	}
	// Not under the lock: the read may wait for a connection that another page holds while it waits
	// for the lock.
	emails, err := q.MemberIDsByEmail(ctx)
	if err != nil || q.Writing() { // a write rolled back gives its generation to the next one, with another list
		return emails, err
	}
	s.memberMu.Lock()
	defer s.memberMu.Unlock()
	s.memberEmails, s.memberGeneration = emails, generation
	return emails, nil
}
