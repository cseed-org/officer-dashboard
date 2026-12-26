package api

import (
	"context"
	"officerdashboard/internal/store"
	"slices"
)

// memberRead is one reading of store.MemberIDsByEmail that others may be waiting for.
type memberRead struct {
	done   chan struct{}     // closed when it is over
	emails map[string]string // nil when it failed; set before done is closed
}

// cachedMemberEmails is store.MemberIDsByEmail, kept until a member changes. A map is kept under the
// generation of the snapshot it was read in, so whoever asks gets what their own snapshot says. Maps
// are shared and never changed.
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
	if q.Writing() {
		// A write that is rolled back gives its generation to the next one, with another list. So it reads
		// its own, keeps nothing, and never waits for a page.
		return q.MemberIDsByEmail(ctx)
	}
	if q.InTx() {
		return s.sharedMemberEmails(ctx, q, generation)
	}
	var emails map[string]string
	err = s.db.ReadTx(ctx, func(q *store.Queries) error {
		generation, err := q.MemberGeneration(ctx)
		if err != nil {
			return err
		}
		emails, err = s.sharedMemberEmails(ctx, q, generation)
		return err
	})
	return emails, err
}

// sharedMemberEmails lets one request read the map of a generation while the others wait for it. q must
// be in a read transaction that has read the generation: whoever reads the map then has its connection
// already, so it always finishes, however many wait with the other connections. When it fails or its
// request is cancelled, one of those who wait reads instead.
func (s *Server) sharedMemberEmails(ctx context.Context, q *store.Queries, generation int64) (map[string]string, error) {
	for {
		s.memberMu.Lock()
		if s.memberEmails != nil && s.memberGeneration == generation {
			defer s.memberMu.Unlock()
			return s.memberEmails, nil
		}
		read := s.memberReads[generation]
		if read == nil {
			read = &memberRead{done: make(chan struct{})}
			if s.memberReads == nil {
				s.memberReads = map[int64]*memberRead{}
			}
			s.memberReads[generation] = read
			s.memberMu.Unlock()
			return s.readMemberEmails(ctx, q, generation, read)
		}
		s.memberMu.Unlock()
		select {
		case <-read.done:
			if read.emails != nil {
				return read.emails, nil
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s *Server) readMemberEmails(ctx context.Context, q *store.Queries, generation int64, read *memberRead) (map[string]string, error) {
	defer func() { // also after a panic, or everybody would wait forever
		s.memberMu.Lock()
		defer s.memberMu.Unlock()
		// A slow transaction must not replace the map of a newer list.
		if read.emails != nil && (s.memberEmails == nil || generation > s.memberGeneration) {
			s.memberEmails, s.memberGeneration = read.emails, generation
		}
		delete(s.memberReads, generation)
		close(read.done)
	}()
	emails, err := q.MemberIDsByEmail(ctx)
	if err != nil {
		return nil, err
	}
	read.emails = emails
	return emails, nil
}

// formerOfficers is store.FormerOfficers with the addresses of the members the server may have already.
// Those and the confirmed addresses are read from one moment of the database.
func (s *Server) formerOfficers(ctx context.Context, q *store.Queries, users []store.User) (former map[string]bool, err error) {
	read := func(q *store.Queries) error {
		var err error
		former, err = q.FormerOfficersBy(ctx, users, func() (map[string]string, error) { return s.cachedMemberEmails(ctx, q) })
		return err
	}
	if q.InTx() || !slices.ContainsFunc(users, func(u store.User) bool { return !u.Active }) {
		err = read(q)
		return former, err
	}
	err = s.db.ReadTx(ctx, read)
	return former, err
}
