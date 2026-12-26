package api

import (
	"context"
	"testing"
	"time"
)

// The database closes once WaitBackgroundFor returns, so it must cover the loops that write to it.
func TestShutdownWaitsForTheLoopsThatWrite(t *testing.T) {
	t.Parallel()
	for name, start := range map[string]func(*syncEnv, context.Context){
		"member upkeep": func(s *syncEnv, ctx context.Context) { s.srv.StartMemberUpkeep(ctx) },
		"access sync":   func(s *syncEnv, ctx context.Context) { s.srv.StartAccessSync(ctx) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSyncEnv(t)
			s.srv.WaitBackground()
			// Both loops ask for the time in the middle of their first run: hold them there.
			reached, release := make(chan struct{}, 100), make(chan struct{})
			now := s.clock
			clock := func() time.Time {
				reached <- struct{}{}
				<-release
				return now
			}
			s.srv.cfg.Now, s.svc.Now = clock, clock
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			start(s, ctx)
			<-reached
			stop()
			if s.srv.WaitBackgroundFor(100 * time.Millisecond) {
				t.Error("shutdown did not wait for the loop")
			}
			close(release)
			if !s.srv.WaitBackgroundFor(10 * time.Second) {
				t.Fatal("the loop did not stop")
			}
		})
	}
}
