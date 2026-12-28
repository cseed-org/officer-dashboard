// Package cfsync runs bounded, serialized daily Cloudflare pulls.
package cfsync

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

var ErrBusy = errors.New("a Cloudflare operation is already running")

type Service struct {
	Client *cloudflare.Client
	DB     *store.DB
	Log    *slog.Logger
	// Now is the clock removals are stamped with; nil is time.Now.
	Now func() time.Time
	mu  sync.Mutex
	// settleTried is when SettleRemovals last pulled the members.
	settleTried atomic.Int64
	// settleTurn is the merge that settleMerges looked at last. The lock guards it.
	settleTurn string
}

func (s *Service) logger() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

func (s *Service) Lock() bool { return s.mu.TryLock() }
func (s *Service) Unlock()    { s.mu.Unlock() }
func (s *Service) Run(ctx context.Context, actor *string) error {
	if !s.Lock() {
		return ErrBusy
	}
	defer s.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	log := s.logger()
	now := time.Now().UTC()
	var failures []error
	if !s.Client.D1Connected() {
		log.Info("Cloudflare members sync skipped: Not connected")
	} else if err := s.syncMembers(ctx, actor, now); err != nil {
		failures = append(failures, err)
	}
	for _, kind := range []string{"web-analytics", "traffic-security", "performance", "workers-d1"} {
		if !s.Client.AnalyticsConnectedFor(kind) {
			log.Info("Cloudflare analytics sync skipped: Not connected", "widget", kind)
			continue
		}
		variables := map[string]any{"start": now.Add(-24 * time.Hour).Format(time.RFC3339), "end": now.Format(time.RFC3339)}
		if kind == "traffic-security" {
			variables["zone"] = s.Client.Config.ZoneID
		} else {
			variables["account"] = s.Client.Config.AccountID
		}
		if kind == "web-analytics" {
			variables["start"] = now.Add(-7 * 24 * time.Hour).Format(time.RFC3339)
		}
		if kind == "workers-d1" {
			variables["day"] = now.Add(-24 * time.Hour).Format("2006-01-02")
		}
		data, err := s.Client.GraphQL(ctx, analyticsQuery(kind), variables)
		if err == nil && kind == "traffic-security" {
			data, err = s.withSecurityEvents(ctx, data, variables)
		}
		if err == nil {
			err = s.DB.Write(ctx, func(q *store.Queries) error {
				if e := q.SaveSnapshot(ctx, kind, now.Format("2006-01-02"), data, now.UnixMilli()); e != nil {
					return e
				}
				return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), ActorUserID: actor, Action: "cloudflare.synced", EntityType: "analytics", EntityID: &kind, CreatedAt: store.Ms(now.UnixMilli())})
			})
		}
		if err != nil {
			failures = append(failures, err)
			s.recordError(ctx, kind, err)
		}
	}
	return errors.Join(failures...)
}

// syncMembers settles merges, replaces the local directory with what D1 has, and settles removals. The caller
// holds the lock.
func (s *Service) syncMembers(ctx context.Context, actor *string, now time.Time) error {
	// First, so the directory gets the result. One that isn't settled doesn't stop the sync:
	// ReplaceMembers leaves its two members alone.
	if err := s.settleMerges(ctx); err != nil {
		s.logger().Warn("a member merge isn't settled", "error", err)
	}
	people, submissions, err := s.Client.Pull(ctx)
	var discord []cloudflare.DiscordAccount
	if err == nil {
		// Without a complete list the copy stays as it is, and the members are copied all the same.
		var unread error
		if discord, unread = s.Client.PullDiscord(ctx); unread != nil {
			s.logger().Warn("the members' Discord accounts could not be read; the last copy stays", "error", unread)
		}
		err = s.DB.Write(ctx, func(q *store.Queries) error {
			if e := q.ReplaceMembers(ctx, people, submissions, now.UnixMilli()); e != nil {
				return e
			}
			if discord != nil {
				if e := q.ReplaceMemberDiscord(ctx, discord); e != nil {
					return e
				}
			}
			// Guests who joined since the last sync take their event history with them.
			if _, e := q.MergeAttendees(ctx, store.AuditEntry{ActorUserID: actor, CreatedAt: store.Ms(now.UnixMilli())}); e != nil {
				return e
			}
			return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), ActorUserID: actor, Action: "members.synced", EntityType: "members", AfterJSON: jsonText(map[string]int{"people": len(people), "submissions": len(submissions)}), CreatedAt: store.Ms(now.UnixMilli())})
		})
	}
	if err == nil {
		err = s.settleRemovals(ctx, actor)
	}
	if err != nil {
		s.recordError(ctx, "members", err)
	}
	return err
}

// SettleRemovals syncs the members once when a delete that D1 refused or never answered can't run
// any more: a removal that didn't happen is over then, and one that ran late after an Undo is noticed.
// Call it every few minutes: it does nothing while there is nothing to settle, and after one try the
// daily sync takes over.
func (s *Service) SettleRemovals(ctx context.Context) error {
	if !s.Client.D1Connected() {
		return nil
	}
	clock := s.Now
	if clock == nil {
		clock = time.Now
	}
	statuses, err := s.DB.Read().RemovedMembers(ctx)
	if err != nil {
		return err
	}
	now := clock().UnixMilli()
	if !slices.ContainsFunc(statuses, func(st store.MemberStatus) bool {
		waits := st.State == store.MemberRemoving || st.State == store.MemberRestored && st.Mismatch == nil && st.RegisteredAgain == nil
		return waits && st.UnansweredAt != nil &&
			st.Settled(now) && *st.UnansweredAt+store.RemovalSettles.Milliseconds() > s.settleTried.Load()
	}) {
		return nil
	}
	if !s.Lock() {
		return ErrBusy
	}
	defer s.Unlock()
	s.settleTried.Store(now)
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	return s.syncMembers(ctx, nil, time.Now().UTC())
}

// settleRemovals drops the saved copy of a removal D1 never confirmed, or of one that was undone,
// once D1 is shown to hold every row in it and no unanswered delete can still run. The person's own
// details, and what is in a linked row, may be newer. Any other copy stays and waits for an officer;
// an undone removal whose rows D1 lacks is flagged at once.
func (s *Service) settleRemovals(ctx context.Context, actor *string) error {
	clock := s.Now
	if clock == nil {
		clock = time.Now
	}
	statuses, err := s.DB.Read().RemovedMembers(ctx)
	if err != nil {
		return err
	}
	for _, st := range statuses {
		restored, settled := st.State == store.MemberRestored, st.Settled(clock().UnixMilli())
		if !restored && (st.State != store.MemberRemoving || !settled) {
			continue
		}
		var saved cloudflare.MemberRecord
		if err := json.Unmarshal([]byte(st.Snapshot), &saved); err != nil {
			return err
		}
		now, err := s.Client.ReadMember(ctx, st.PersonID, saved.Tables()...)
		if err != nil {
			return err
		}
		lacks, err := saved.Compare(now)
		if err != nil {
			return err
		}
		if !settled || !lacks.SameMember() {
			if !restored {
				continue
			}
			var mismatch *string
			if gone := store.MismatchGone; lacks.PersonGone || len(lacks.Missing) > 0 || lacks.Changed > 0 {
				mismatch = &gone
			}
			if err := s.DB.Write(ctx, func(q *store.Queries) error {
				if st.Mismatch != nil && mismatch == nil && lacks.SameMember() {
					// Back after the pull: the next sync clears the flag, with them in the directory.
					if _, err := q.Member(ctx, st.PersonID); errors.Is(err, store.ErrNotFound) {
						return nil
					} else if err != nil {
						return err
					}
					if err := q.RelinkBuilders(ctx, st.PersonID); err != nil {
						return err
					}
				}
				return q.SetMemberMismatch(ctx, st.PersonID, mismatch)
			}); err != nil {
				return err
			}
			continue
		}
		action := "member.remove_settled"
		if restored {
			action = "member.restore_settled"
		}
		if err := s.DB.Write(ctx, func(q *store.Queries) error {
			// D1 got them back after the pull: the next sync settles it, with them in the directory.
			if _, err := q.Member(ctx, st.PersonID); errors.Is(err, store.ErrNotFound) {
				return nil
			} else if err != nil {
				return err
			}
			// After an Undo that worked, a builder without a member was unlinked by an officer.
			if !restored || st.Mismatch != nil {
				if err := q.RelinkBuilders(ctx, st.PersonID); err != nil {
					return err
				}
			}
			end := q.DropRemoval
			if restored {
				end = q.DeleteMemberStatus
			}
			if err := end(ctx, st.PersonID); err != nil {
				return err
			}
			return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), ActorUserID: actor, Action: action, EntityType: "member", EntityID: &st.PersonID, CreatedAt: store.Ms(clock().UnixMilli())})
		}); err != nil {
			return err
		}
	}
	return nil
}

func jsonText(v any) *string { b, _ := json.Marshal(v); s := string(b); return &s }
func (s *Service) recordError(ctx context.Context, kind string, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if s.Log != nil {
		s.Log.Warn("Cloudflare sync failed", "kind", kind, "error", err)
	}
	_ = s.DB.Write(ctx, func(q *store.Queries) error {
		if e := q.SyncState(ctx, kind, nil, err.Error()); e != nil {
			return e
		}
		return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), Action: "cloudflare.sync_failed", EntityType: "cloudflare", EntityID: &kind, AfterJSON: jsonText(map[string]string{"error": err.Error()}), CreatedAt: store.Ms(time.Now().UnixMilli())})
	})
}

// failureBackoff is how long Daily waits after consecutive failed runs (a boot before the
// network is up, a Cloudflare 5xx or 429) before trying again; past the end it stays at the
// last value until a run succeeds, then the 24 h cadence resumes.
var failureBackoff = []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, 6 * time.Hour}

// nextDelay is the wait after a run that returned err, given how many runs in a row had
// failed before it; it returns the updated failure count.
func nextDelay(err error, failures int) (time.Duration, int) {
	switch {
	case err == nil:
		return 24 * time.Hour, 0
	case errors.Is(err, ErrBusy):
		return time.Minute, failures
	}
	i := min(failures, len(failureBackoff)-1)
	return failureBackoff[i], failures + 1
}

// Daily also catches up at startup, and retries a failed run with backoff instead of
// waiting a full day; cancellation stops timers and in-flight requests.
func (s *Service) Daily(ctx context.Context) {
	s.daily(ctx, func(ctx context.Context) error { return s.Run(ctx, nil) }, func(ctx context.Context, d time.Duration) bool {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		}
	})
}

func (s *Service) daily(ctx context.Context, run func(context.Context) error, wait func(context.Context, time.Duration) bool) {
	failures := 0
	for {
		err := run(ctx)
		var delay time.Duration
		delay, failures = nextDelay(err, failures)
		if s.Log != nil {
			if errors.Is(err, ErrBusy) {
				s.Log.Info("Cloudflare daily sync busy; retrying in one minute")
			} else if err != nil {
				s.Log.Info("Cloudflare daily sync failed; retrying", "in", delay.String())
			}
		}
		if !wait(ctx, delay) {
			return
		}
	}
}

// Separate queries isolate plan/permission failures to their widget.
func analyticsQuery(kind string) string {
	switch kind {
	case "web-analytics":
		return `query($account: string!, $start: Time!, $end: Time!) { viewer { accounts(filter: {accountTag: $account}) { rumPageloadEventsAdaptiveGroups(limit: 1, filter: {datetime_geq: $start, datetime_lt: $end}) { count sum { visits } }
topPages: rumPageloadEventsAdaptiveGroups(limit: 3, orderBy: [count_DESC], filter: {datetime_geq: $start, datetime_lt: $end}) { count dimensions { requestPath } }
referrers: rumPageloadEventsAdaptiveGroups(limit: 3, orderBy: [count_DESC], filter: {datetime_geq: $start, datetime_lt: $end}) { count dimensions { refererHost } }
countries: rumPageloadEventsAdaptiveGroups(limit: 3, orderBy: [count_DESC], filter: {datetime_geq: $start, datetime_lt: $end}) { count dimensions { countryName } } } } }`
	case "performance":
		return `query($account: string!, $start: Time!, $end: Time!) { viewer { accounts(filter: {accountTag: $account}) { rumWebVitalsEventsAdaptiveGroups(limit: 1, filter: {datetime_geq: $start, datetime_lt: $end}) { count quantiles { largestContentfulPaintP75 interactionToNextPaintP75 cumulativeLayoutShiftP75 } } } } }`
	case "traffic-security":
		return `query($zone: string!, $start: Time!, $end: Time!) { viewer { zones(filter: {zoneTag: $zone}) { httpRequestsAdaptiveGroups(limit: 1, filter: {datetime_geq: $start, datetime_lt: $end}) { count sum { edgeResponseBytes } } cached: httpRequestsAdaptiveGroups(limit:1,filter:{datetime_geq:$start,datetime_lt:$end,cacheStatus:"hit"}){count} } } }`
	default:
		return `query($account: string!, $start: Time!, $end: Time!, $day: Date!) { viewer { accounts(filter: {accountTag: $account}) { workersInvocationsAdaptive(limit: 1, filter: {datetime_geq: $start, datetime_lt: $end}) { sum { requests errors } quantiles {cpuTimeP50} } d1AnalyticsAdaptiveGroups(limit: 1, filter: {date_geq: $day, date_leq: $day}) { sum { readQueries writeQueries rowsRead rowsWritten } } d1StorageAdaptiveGroups(limit:1,filter:{date_geq:$day,date_leq:$day}) {max {databaseSizeBytes}} } } }`
	}
}
