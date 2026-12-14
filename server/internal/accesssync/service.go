package accesssync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// Alerter posts an operational alert at most once per key per hour (notify.Alerter).
// Messages carry no email and no token.
type Alerter interface {
	AlertFor(ctx context.Context, id, key, msg string) bool
}

// Service is the one background worker. Passes never overlap: a nudge during a pass makes
// the pass run once more after it, never alongside it.
type Service struct {
	cfg    Config
	Client *Client
	DB     *store.DB
	Log    *slog.Logger
	Alerts Alerter
	Now    func() time.Time
	// Debounce is how long a nudge waits so several edits in a row become one write.
	Debounce time.Duration
	// hook runs at each step of a pass; an error stops the pass there, as a crash would.
	hook func(step string) error

	runMu sync.Mutex // held for a whole pass
	kick  chan struct{}
	// unmanagedSeen are the unmanaged emails already reported (newUnmanaged).
	unmanagedSeen map[string]bool
	// aborts counts passes in a row that found the group changed just before the write (runMu).
	aborts int

	mu   sync.Mutex
	last *Plan
	// lastGroup is the group as that pass read it: what a take-over is checked against.
	lastGroup *Group
	lastAt    time.Time
	retryAt   time.Time
	token     *TokenInfo
	tokenErr  string
	tokenNext time.Time
	// tokenFailures counts failed token checks in a row, for their backoff.
	tokenFailures int
}

// New builds the worker for a complete configuration. Callers build it only when Config is
// complete (ConfigFromEnv); without one there is no Service and no Cloudflare code runs.
func New(cfg Config, db *store.DB, log *slog.Logger, alerts Alerter) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{cfg: cfg, Client: NewClient(cfg), DB: db, Log: log, Alerts: alerts, Now: time.Now, Debounce: 2 * time.Second, kick: make(chan struct{}, 1)}
}

// GroupID is the configured group.
func (s *Service) GroupID() string { return s.cfg.GroupID }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) step(name string) error {
	if s.hook != nil {
		return s.hook(name)
	}
	return nil
}

func (s *Service) alert(ctx context.Context, key, msg string) {
	s.alertFor(ctx, key, key, msg)
}

func (s *Service) alertFor(ctx context.Context, id, key, msg string) {
	if s.Alerts != nil {
		s.Alerts.AlertFor(ctx, id, key, msg)
	} else {
		s.Log.Warn("access sync alert", "key", key)
	}
}

// Kick asks for a pass soon (after Debounce). It never blocks.
func (s *Service) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Start runs the worker until ctx ends: a pass now, after each nudge, when the roster's
// generation moves (checked every 30 seconds), hourly (invites expire on their own), and
// when a backoff ends: the pass's, a queued revoke's or the token check's.
func (s *Service) Start(ctx context.Context) {
	go func() {
		hourly := time.NewTicker(time.Hour)
		poll := time.NewTicker(30 * time.Second)
		defer hourly.Stop()
		defer poll.Stop()
		var seen int64 = -1
		var began time.Time
		run := func() {
			began = time.Now()
			if g, err := s.DB.Read().AccessSyncGeneration(ctx); err == nil {
				seen = g
			}
			s.safeRun(ctx)
		}
		run()
		retry := time.NewTimer(time.Hour)
		defer retry.Stop()
		for {
			s.mu.Lock()
			ends := []time.Time{s.retryAt, s.tokenNext}
			s.mu.Unlock()
			if rs, err := s.DB.Read().AccessRevocations(ctx); err == nil {
				for _, r := range rs {
					ends = append(ends, time.UnixMilli(r.NextAttemptAt))
				}
			}
			wait := time.Hour
			for _, at := range ends {
				// One that ended while the last run was busy is due now; an older one, that run saw.
				if at.After(began) {
					wait = min(wait, time.Until(at))
				}
			}
			if !retry.Stop() {
				select {
				case <-retry.C:
				default:
				}
			}
			retry.Reset(wait)
			select {
			case <-ctx.Done():
				return
			case <-s.kick:
				select {
				case <-ctx.Done():
					return
				case <-time.After(s.Debounce):
				}
				run()
			case <-poll.C:
				if g, err := s.DB.Read().AccessSyncGeneration(ctx); err == nil && g != seen {
					run()
				}
			case <-hourly.C:
				run()
			case <-retry.C:
				run()
			}
		}
	}()
}

// safeRun is one scheduled run: a pass, then the token check. A panic anywhere in it pauses
// the sync (internal_error) and alerts instead of taking the whole dashboard down. Paused,
// the next start makes no Cloudflare call and doesn't plan, so the same input can't
// crash-loop the site (F-7). It never re-panics.
func (s *Service) safeRun(ctx context.Context) {
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		// The panic value may quote data; log its type and the stack only.
		s.Log.Error("access sync worker panicked; pausing the sync", "panic_type", fmt.Sprintf("%T", v), "stack", string(debug.Stack()))
		func() {
			defer func() { _ = recover() }()
			_ = s.pause(context.WithoutCancel(ctx), "internal_error", "The sync stopped on an internal error (see the server log) and paused itself.")
		}()
		s.alert(context.WithoutCancel(ctx), "access-sync-paused", "The Cloudflare access sync paused itself after an internal error. Check the server log; someone with Approve sign-in changes can resume it on the Officers page.")
	}()
	if err := s.RunPass(ctx); err != nil && ctx.Err() == nil {
		s.Log.Warn("access sync pass failed; will retry", "error", err)
	}
	s.checkToken(ctx)
}

// RunPass runs passes until the database stops changing under them (at most five).
func (s *Service) RunPass(ctx context.Context) error {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	for i := 0; i < 5; i++ {
		gen, again, err := s.pass(ctx)
		if err != nil {
			return err
		}
		cur, err := s.DB.Read().AccessSyncGeneration(ctx)
		if err != nil {
			return err
		}
		if cur == gen && !again {
			return nil
		}
	}
	return nil
}

// pausedCheck is G9's first level: a paused sync makes no Cloudflare call at all. It is a
// variable so the mutation test can replace it.
var pausedCheck = func(st store.AccessSyncState) bool { return st.Paused }

// Snapshot reads the database and turns it into the planner's input (without the group).
func (s *Service) snapshot(ctx context.Context) (*store.AccessSnapshot, error) {
	var snap *store.AccessSnapshot
	err := s.DB.ReadTx(ctx, func(r *store.Queries) error {
		var err error
		snap, err = r.AccessSnapshot(ctx, s.now().Add(-HoldWindow).UnixMilli())
		return err
	})
	return snap, err
}

// Preview plans from the database and one GET of the group, and changes nothing anywhere
// (dashboard access-sync plan). It works while paused, since it only reads.
func (s *Service) Preview(ctx context.Context) (*Plan, *store.AccessSnapshot, error) {
	snap, err := s.snapshot(ctx)
	if err != nil {
		return nil, nil, err
	}
	g, err := s.Client.GetGroup(ctx)
	if err != nil {
		return nil, nil, err
	}
	return Build(InputFrom(snap, s.cfg.GroupID, g, s.now().UnixMilli())), snap, nil
}

// pass is one plan, write, verify, revoke cycle. It returns the generation it planned from
// and whether to plan again at once (it wrote while part of the plan stayed held).
func (s *Service) pass(ctx context.Context) (int64, bool, error) {
	now := s.now()
	nowMs := now.UnixMilli()
	snap, err := s.snapshot(ctx)
	if err != nil {
		return 0, false, err
	}
	st := snap.State
	gen := st.Generation
	if pausedCheck(st) {
		return gen, false, nil
	}
	s.mu.Lock()
	backoff := now.Before(s.retryAt)
	s.mu.Unlock()
	if backoff {
		return gen, false, nil
	}
	if err := s.step("start"); err != nil {
		return gen, false, err
	}
	g, err := s.Client.GetGroup(ctx)
	if err != nil {
		return gen, false, s.failed(ctx, "read", err)
	}
	in := InputFrom(snap, s.cfg.GroupID, g, nowMs)
	plan := Build(in)
	s.mu.Lock()
	s.last, s.lastGroup, s.lastAt = plan, g, now
	s.mu.Unlock()
	approval := boundApproval(st)
	add, remove, held := plan.Decide(approval)
	lifted := approval != nil && *approval == plan.Fingerprint
	starting := plan.Preview && lifted

	// Bookkeeping that needs no Cloudflare write, plus the held plan.
	newMissing, quickRemovals := 0, 0
	newUnmanaged := s.newUnmanaged(plan)
	err = s.DB.Write(ctx, func(w *store.Queries) error {
		if err := s.step("bookkeeping"); err != nil { // inside the write transaction
			return err
		}
		if !plan.Preview || starting {
			if starting {
				if err := s.start(ctx, w, plan, nowMs); err != nil {
					return err
				}
			}
			if st.PendingFingerprint != nil && *st.PendingFingerprint == plan.GroupFingerprint {
				// An unconfirmed write landed after all.
				if err := w.PatchAccessSyncState(ctx, store.AccessStatePatch{GroupFingerprint: store.Set(plan.GroupFingerprint), PendingFingerprint: store.Clear[string]()}); err != nil {
					return err
				}
			}
			for _, email := range plan.Claims {
				prior := in.Members[email].State
				if err := w.SetAccessMember(ctx, email, StateAdded, &nowMs, nil, memberSource(in.Wanted[email]), nowMs); err != nil {
					return err
				}
				action, entry := "access.added", addedEntry(in.Wanted[email], email)
				if prior == StateMissing {
					action = "access.readded_by_hand"
				}
				entry["was"], entry["confirmedBy"] = prior, "group read"
				if err := s.audit(ctx, w, action, email, entry, nowMs); err != nil {
					return err
				}
			}
			for _, email := range plan.NewMissing {
				note := "removed in Cloudflare by hand"
				if err := w.SetAccessMember(ctx, email, StateMissing, nil, &note, nil, nowMs); err != nil {
					return err
				}
				if err := s.audit(ctx, w, "access.drift", email, map[string]any{"email": email, "what": "removed_by_hand"}, nowMs); err != nil {
					return err
				}
				newMissing++
			}
			for _, email := range plan.Finalize {
				if err := w.DeleteAccessMember(ctx, email); err != nil {
					return err
				}
				quick, err := s.removed(ctx, w, email, in.Members[email], FromAccount(in.Members[email]), nowMs, "group read")
				if err != nil {
					return err
				}
				quickRemovals += quick
			}
			for _, email := range plan.Forget {
				m := in.Members[email]
				if err := w.DeleteAccessMember(ctx, email); err != nil {
					return err
				}
				if m.State == StateAdding { // it never landed
					continue
				}
				// Taken out by hand: finish the removal, but don't count it toward G3.
				quick, err := s.removed(ctx, w, email, m, false, nowMs, "group read")
				if err != nil {
					return err
				}
				quickRemovals += quick
			}
			// An invite's email now held by an account (accepted, or carried over from an expired
			// invite) is an account's from here on (R-4).
			for email, m := range in.Members {
				if p, ok := in.Wanted[email]; ok && m.Source != nil && *m.Source == MemberFromInvite && p.Source != SourceInvite {
					if err := w.SetAccessMemberSource(ctx, email, MemberFromAccount); err != nil {
						return err
					}
				}
			}
			for _, email := range newUnmanaged {
				if err := s.audit(ctx, w, "access.unmanaged", email, map[string]any{"email": email, "what": "in the group, not recorded by the dashboard: remove by hand"}, nowMs); err != nil {
					return err
				}
			}
			if plan.Drift && st.DriftAt == nil && !lifted {
				if err := w.PatchAccessSyncState(ctx, store.AccessStatePatch{DriftAt: store.Set(nowMs)}); err != nil {
					return err
				}
				if err := s.audit(ctx, w, "access.drift", "group", map[string]any{"what": "group_changed"}, nowMs); err != nil {
					return err
				}
			}
		}
		return s.saveHeld(ctx, w, st, plan, held, nowMs)
	})
	if err != nil {
		return gen, false, err
	}
	if len(newUnmanaged) > 0 {
		s.alert(ctx, "access-sync-unmanaged", itoa(len(newUnmanaged))+" email(s) in the Cloudflare Access group aren't the dashboard's, so it won't remove them. Remove them in Cloudflare by hand if they no longer belong.")
	}
	s.alertQuick(ctx, quickRemovals)
	if newMissing > 0 {
		s.alertFor(ctx, "access-sync-removed", "access-sync-drift", "Someone removed people from the Cloudflare Access group by hand. They stay removed unless someone with Approve sign-in changes presses Restore access.")
	}
	if plan.Drift && st.DriftAt == nil && !lifted {
		s.alert(ctx, "access-sync-drift", "The Cloudflare Access group changed outside the dashboard. Removals now wait for someone with Approve sign-in changes.")
	}
	if len(held) > 0 {
		s.alert(ctx, "access-sync-held", "Cloudflare access changes are waiting for someone with Approve sign-in changes on the Officers page.")
	}

	if len(add)+len(remove) == 0 {
		if !plan.Preview || starting {
			if err := s.succeeded(ctx, st); err != nil {
				return gen, false, err
			}
			s.revokes(ctx, in.Wanted)
		}
		return gen, false, nil
	}

	// Write: intents first, committed, so a crash after the PUT can't lose who is ours.
	rules := g.Change(add, remove)
	expected := g.FingerprintWith(rules)
	err = s.DB.Write(ctx, func(w *store.Queries) error {
		for _, email := range add {
			if err := w.SetAccessMember(ctx, email, StateAdding, nil, nil, memberSource(in.Wanted[email]), nowMs); err != nil {
				return err
			}
		}
		for _, email := range remove {
			if err := w.SetAccessMember(ctx, email, StateRemoving, nil, nil, nil, nowMs); err != nil {
				return err
			}
		}
		// An approval next to a pending write is always that write's own: drop any other, such as
		// one given during this pass for the plan it replaced.
		patch := store.AccessStatePatch{PendingFingerprint: store.Set(expected), ApprovedFingerprint: store.Clear[string]()}
		if lifted {
			// Keep the approval for this exact plan until the write is verified. Once started, the
			// same plan is no longer a preview.
			same := *plan
			same.Preview = false
			patch.ApprovedFingerprint = store.Set(planFingerprint(&same))
		}
		return w.PatchAccessSyncState(ctx, patch)
	})
	if err != nil {
		return gen, false, err
	}
	if err := s.step("intents"); err != nil {
		return gen, false, err
	}
	// Read once more right before the write. If the group changed since planning (a hand edit),
	// write nothing and plan again from the new read, so the edit is seen, not overwritten.
	// What's left unguarded is the PUT itself: Cloudflare offers no ETag or If-Match (F-3).
	now2, err := s.Client.GetGroup(ctx)
	if err != nil {
		return gen, false, s.failed(ctx, "read", err)
	}
	if now2.Fingerprint() != g.Fingerprint() {
		s.forgetRead() // the planning read is known stale now (review R2-7)
		s.aborts++
		if s.aborts >= maxAborts {
			// Something keeps changing the group (a second server on it?): count it as a failure
			// so the banner, the chips and the alert show it, instead of "Adding…" forever (N-2).
			s.aborts = 0
			s.alert(ctx, "access-sync-group-changing", "The Cloudflare Access group kept changing during the sync, so nothing was written. Check that nothing else, such as a second server, edits it; the sync retries.")
			return gen, false, s.failed(ctx, "write", &APIError{Op: "group write", Reason: "the group kept changing between the read and the write"})
		}
		s.Log.Warn("access sync: the group changed while planning; nothing written, planning again", "aborts", s.aborts)
		return gen, true, nil
	}
	// Someone may have paused the sync during this pass: stop here, or finish the write below
	// with its read-back.
	if cur, err := s.DB.Read().AccessSyncState(ctx); err != nil || pausedCheck(cur) {
		return gen, false, err
	}
	// From here the group may differ from the planning read: forget it, so a take-over waits for
	// a read after this write (review F-2). A verified write puts the read-back in its place.
	s.forgetRead()
	if err := s.Client.PutGroup(ctx, g.WithInclude(rules)); err != nil {
		return gen, false, s.failed(ctx, "write", err)
	}
	if err := s.step("put"); err != nil {
		return gen, false, err
	}
	after, err := s.Client.GetGroup(ctx)
	if err != nil {
		return gen, false, s.failed(ctx, "verify read", err)
	}
	if err := verifyWrite(g, after, add, remove); err != nil {
		// G8: never write a second time to fix a result we don't understand.
		return gen, false, s.pause(ctx, "verify", err.Error())
	}
	if err := s.step("verify"); err != nil {
		return gen, false, err
	}
	err = s.DB.Write(ctx, func(w *store.Queries) error {
		for _, email := range add {
			if err := w.SetAccessMember(ctx, email, StateAdded, &nowMs, nil, memberSource(in.Wanted[email]), nowMs); err != nil {
				return err
			}
			if err := s.audit(ctx, w, "access.added", email, addedEntry(in.Wanted[email], email), nowMs); err != nil {
				return err
			}
		}
		quickRemovals = 0
		for _, email := range remove {
			if err := w.DeleteAccessMember(ctx, email); err != nil {
				return err
			}
			quick, err := s.removed(ctx, w, email, in.Members[email], FromAccount(in.Members[email]), nowMs, "")
			if err != nil {
				return err
			}
			quickRemovals += quick
		}
		patch := store.AccessStatePatch{GroupFingerprint: store.Set(after.Fingerprint()), PendingFingerprint: store.Clear[string](), GroupName: store.Set(after.Name)}
		if after.UpdatedAt != "" {
			patch.GroupUpdatedAt = store.Set(after.UpdatedAt)
		}
		if lifted {
			patch.ApprovedFingerprint = store.Clear[string]()
		}
		return w.PatchAccessSyncState(ctx, patch)
	})
	if err != nil {
		return gen, false, err
	}
	if err := s.step("recorded"); err != nil {
		return gen, false, err
	}
	// What was written is no longer next, and the group is the one just read back.
	next := *plan
	next.Adds = slices.DeleteFunc(slices.Clone(plan.Adds), func(it Item) bool { return slices.Contains(add, it.Email) })
	next.Removes = slices.DeleteFunc(slices.Clone(plan.Removes), func(it Item) bool { return slices.Contains(remove, it.Email) })
	next.GroupFingerprint = after.Fingerprint()
	s.mu.Lock()
	s.last, s.lastGroup, s.lastAt = &next, after, now
	s.mu.Unlock()
	s.alertQuick(ctx, quickRemovals)
	if err := s.succeeded(ctx, st); err != nil {
		return gen, false, err
	}
	s.revokes(ctx, in.Wanted)
	return gen, len(held) > 0, nil
}

// forgetRead drops the last read of the group that a take-over is checked against.
func (s *Service) forgetRead() {
	s.mu.Lock()
	s.lastGroup = nil
	s.mu.Unlock()
}

// addedEntry is the access.added audit detail, the same on the normal and the recovery path:
// an invite grant names the invite and who sent it (F-5, F-6).
func addedEntry(p Person, email string) map[string]any {
	entry := map[string]any{"email": email, "source": p.Source, "name": p.Name}
	if p.Source == SourceInvite {
		entry["inviteId"], entry["invitedBy"] = p.InviteID, p.InvitedBy
	}
	if p.UserID != "" {
		entry["userId"] = p.UserID
	}
	return entry
}

// QuickRemoval: an email removed this soon after the dashboard added it is alerted (F-21). Its
// session is still ended: an inbox granted by mistake must not keep an open session, which is
// worse than a forced sign-in for someone whose address was typed by mistake (review N-1).
const QuickRemoval = 10 * time.Minute

// maxAborts is how many passes in a row may find the group changed just before the write
// before it counts as a failure (N-2).
const maxAborts = 3

// removed audits a confirmed removal and queues its session ending. account marks the email of
// an account (counted by G3 over 24 hours). It reports 1 for a quick removal.
func (s *Service) removed(ctx context.Context, w *store.Queries, email string, m store.AccessMember, account bool, now int64, confirmedBy string) (int, error) {
	entry := map[string]any{"email": email}
	if confirmedBy != "" {
		entry["confirmedBy"] = confirmedBy
	}
	if account {
		entry["account"] = true
	}
	if m.TakenOverAt != nil {
		entry["takenOver"] = true
	}
	quick := m.AddedAt != nil && now-*m.AddedAt < QuickRemoval.Milliseconds()
	if quick {
		entry["quickRemoval"] = "removed less than 10 minutes after the dashboard added it"
	}
	if err := w.QueueAccessRevocation(ctx, email, now); err != nil {
		return 0, err
	}
	if err := s.audit(ctx, w, "access.removed", email, entry, now); err != nil {
		return 0, err
	}
	if quick {
		return 1, nil
	}
	return 0, nil
}

func (s *Service) alertQuick(ctx context.Context, n int) {
	if n > 0 {
		s.alert(ctx, "access-sync-quick-removal", itoa(n)+" email(s) were removed from the Cloudflare Access group within 10 minutes of being added. Check the audit log for who set them.")
	}
}

// newUnmanaged returns the emails in the group the dashboard doesn't manage that this
// process hasn't reported yet, once the sync is running (F-1). The set is remembered so each
// is alerted and audited once; a restart reports what is still there once more.
func (s *Service) newUnmanaged(plan *Plan) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if plan.Preview {
		return nil
	}
	cur := map[string]bool{}
	out := []string{}
	for _, e := range plan.Unrecorded {
		cur[e] = true
		if !s.unmanagedSeen[e] {
			out = append(out, e)
		}
	}
	s.unmanagedSeen = cur
	return out
}

// boundApproval is the approval only while it names the plan that is held now: an
// approval given for one held plan never lifts a later one, even with the same fingerprint (F-2).
// Once a pass acts on it nothing is held, and it stands while that write is unverified.
func boundApproval(st store.AccessSyncState) *string {
	writing := st.HeldPlan == nil && st.PendingFingerprint != nil
	if st.ApprovedFingerprint == nil || !writing && HeldFingerprint(st.HeldPlan) != *st.ApprovedFingerprint {
		return nil
	}
	return st.ApprovedFingerprint
}

// start applies the approval of the switch-on preview: this group is now the one the
// dashboard manages, and the group as the approver saw it is the baseline.
func (s *Service) start(ctx context.Context, w *store.Queries, plan *Plan, now int64) error {
	if err := w.ResetAccessMembers(ctx); err != nil { // rows from another group mean nothing here
		return err
	}
	return w.PatchAccessSyncState(ctx, store.AccessStatePatch{GroupID: store.Set(s.cfg.GroupID), GroupFingerprint: store.Set(plan.GroupFingerprint), DriftAt: store.Clear[int64]()})
}

// saveHeld records what someone with Approve sign-in changes must review, or clears it when nothing is held. An
// approval that was used (or went stale) is cleared too.
func (s *Service) saveHeld(ctx context.Context, w *store.Queries, st store.AccessSyncState, plan *Plan, held []Hold, now int64) error {
	approval := boundApproval(st)
	lifted := approval != nil && *approval == plan.Fingerprint
	patch := store.AccessStatePatch{}
	if lifted {
		patch.ApprovedFingerprint = store.Clear[string]()
		patch.DriftAt = store.Clear[int64]()
		patch.GroupFingerprint = store.Set(plan.GroupFingerprint)
	} else if st.ApprovedFingerprint != nil {
		// The plan changed since it was approved: the approval is spent (F-2). It was used, not
		// dropped, if the write it stood for landed after all.
		patch.ApprovedFingerprint = store.Clear[string]()
		if st.HeldPlan != nil || st.PendingFingerprint == nil || *st.PendingFingerprint != plan.GroupFingerprint {
			if err := s.audit(ctx, w, "access.approval_expired", "group", map[string]any{"approved": *st.ApprovedFingerprint, "plan": plan.Fingerprint}, now); err != nil {
				return err
			}
		}
	}
	if len(held) == 0 {
		if st.HeldPlan != nil {
			// With its approval, even one given during this pass: an older write may still be pending.
			patch.HeldPlan, patch.HeldReason, patch.HeldAt, patch.ApprovedFingerprint = store.Clear[string](), store.Clear[string](), store.Clear[int64](), store.Clear[string]()
		}
		return w.PatchAccessSyncState(ctx, patch)
	}
	view := HeldPlan{Plan: plan, Holds: held}
	raw, _ := json.Marshal(view)
	reason := held[0].Reason
	prior := HeldFingerprint(st.HeldPlan)
	patch.HeldPlan, patch.HeldReason = store.Set(string(raw)), store.Set(reason)
	if prior != plan.Fingerprint {
		patch.HeldAt = store.Set(now)
		guards := []string{}
		for _, h := range held {
			guards = append(guards, h.Guard)
		}
		if err := s.audit(ctx, w, "access.held", "group", map[string]any{"fingerprint": plan.Fingerprint, "guards": guards, "adds": len(plan.Adds), "removes": len(plan.Removes)}, now); err != nil {
			return err
		}
	}
	return w.PatchAccessSyncState(ctx, patch)
}

// HeldPlan is what access_sync_state.held_plan stores.
type HeldPlan struct {
	Plan  *Plan  `json:"plan"`
	Holds []Hold `json:"holds"`
}

// HeldFingerprint reads the fingerprint of a stored held plan ("" for none).
func HeldFingerprint(raw *string) string {
	if raw == nil {
		return ""
	}
	var h HeldPlan
	if json.Unmarshal([]byte(*raw), &h) != nil || h.Plan == nil {
		return ""
	}
	return h.Plan.Fingerprint
}

func (s *Service) audit(ctx context.Context, w *store.Queries, action, entity string, after any, now int64) error {
	raw, _ := json.Marshal(after)
	body := string(raw)
	return w.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), Action: action, EntityType: "access_sync", EntityID: &entity, AfterJSON: &body, CreatedAt: store.Ms(now)})
}

// backoffFor is 1 minute, 5, 15, then hourly (plan §6).
func backoffFor(failures int) time.Duration {
	switch {
	case failures <= 1:
		return time.Minute
	case failures == 2:
		return 5 * time.Minute
	case failures == 3:
		return 15 * time.Minute
	}
	return time.Hour
}

// failed handles an error from Cloudflare. A missing group, a write Cloudflare refused as
// malformed, and an answer that isn't what the reference describes pause the sync; anything
// else is retried with backoff. The dashboard change it follows is already committed.
func (s *Service) failed(ctx context.Context, op string, err error) error {
	status := statusOf(err)
	switch {
	case status == http.StatusNotFound && (op == "read" || op == "write"):
		s.alert(ctx, "access-group-missing", "The Cloudflare access sync is paused: its Access group no longer exists. Check the group ID, then resume it on the Officers page.")
		return s.pause(ctx, "group_missing", err.Error())
	case status == http.StatusBadRequest && op == "write":
		s.alertFor(ctx, "access-sync-write-refused", "access-sync-paused", "The Cloudflare access sync is paused: Cloudflare refused a write. Someone with Approve sign-in changes can resume it after checking the group.")
		return s.pause(ctx, "rejected_write", err.Error())
	case status >= 200 && status < 300:
		s.alertFor(ctx, "access-sync-invalid-response", "access-sync-paused", "The Cloudflare access sync is paused: Cloudflare sent an unexpected answer. Someone with Approve sign-in changes can resume it after checking the group.")
		return s.pause(ctx, "unexpected_answer", err.Error())
	}
	now := s.now()
	msg := err.Error()
	var failures int
	werr := s.DB.Write(ctx, func(w *store.Queries) error {
		st, rerr := w.AccessSyncState(ctx)
		if rerr != nil {
			return rerr
		}
		failures = st.Failures + 1
		patch := store.AccessStatePatch{Failures: &failures, LastError: store.Set(msg)}
		if st.FailingSince == nil {
			patch.FailingSince = store.Set(now.UnixMilli())
		}
		if failures == 3 {
			if aerr := s.audit(ctx, w, "access.failing", "group", map[string]any{"error": msg}, now.UnixMilli()); aerr != nil {
				return aerr
			}
		}
		return w.PatchAccessSyncState(ctx, patch)
	})
	if werr != nil {
		return werr
	}
	wait := backoffFor(failures)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		wait = time.Hour
		s.alert(ctx, "access-token-rejected", "Cloudflare rejected the access sync token. Replace the token file with one that has Access: Groups Write, then restart.")
	case status == http.StatusTooManyRequests:
		if ra := retryAfter(err); ra > 0 {
			wait = ra
		}
	}
	if failures >= 3 {
		s.alert(ctx, "access-sync-failing", "The Cloudflare access sync has failed "+itoa(failures)+" times in a row. Changes are saved and go through when it recovers.")
	}
	s.mu.Lock()
	s.retryAt = now.Add(wait)
	s.mu.Unlock()
	s.Log.Warn("access sync call failed", "op", op, "http_status", status, "failures", failures, "retry_in", wait.String())
	return err
}

// pause stops every Cloudflare call until someone with Approve sign-in changes resumes.
func (s *Service) pause(ctx context.Context, reason, detail string) error {
	now := s.now().UnixMilli()
	t := true
	werr := s.DB.Write(ctx, func(w *store.Queries) error {
		if err := w.PatchAccessSyncState(ctx, store.AccessStatePatch{Paused: &t, PausedReason: store.Set(reason), LastError: store.Set(detail)}); err != nil {
			return err
		}
		return s.audit(ctx, w, "access.paused", "group", map[string]any{"reason": reason, "detail": detail}, now)
	})
	s.Log.Warn("access sync paused", "reason", reason)
	if reason == "verify" {
		s.alertFor(ctx, "access-sync-readback", "access-sync-paused", "The Cloudflare access sync is paused: a write didn't read back as planned. Someone with Approve sign-in changes can resume it after checking the group.")
	}
	if werr != nil {
		return werr
	}
	return errors.New("access sync paused: " + reason)
}

func (s *Service) succeeded(ctx context.Context, st store.AccessSyncState) error {
	now := s.now().UnixMilli()
	zero := 0
	err := s.DB.Write(ctx, func(w *store.Queries) error {
		cur, err := w.AccessSyncState(ctx)
		if err != nil {
			return err
		}
		if cur.Failures >= 3 {
			if err := s.audit(ctx, w, "access.recovered", "group", map[string]any{"after": cur.Failures}, now); err != nil {
				return err
			}
		}
		return w.PatchAccessSyncState(ctx, store.AccessStatePatch{Failures: &zero, FailingSince: store.Clear[int64](), LastError: store.Clear[string](), LastSuccessAt: store.Set(now)})
	})
	s.mu.Lock()
	s.retryAt = time.Time{}
	s.mu.Unlock()
	s.aborts = 0
	return err
}

// revokes sends the queued session revokes. A revoke is queued only once the dashboard's
// own group no longer holds the email, so a revoked person can't ask for a new PIN.
func (s *Service) revokes(ctx context.Context, wanted map[string]Person) {
	list, err := s.DB.Read().AccessRevocations(ctx)
	if err != nil {
		return
	}
	for _, r := range list {
		now := s.now()
		if r.NextAttemptAt > now.UnixMilli() || ctx.Err() != nil {
			continue
		}
		if _, back := wanted[r.Email]; back {
			// Turned back on before the revoke went out: their access is wanted again.
			_ = s.DB.Write(ctx, func(w *store.Queries) error {
				if err := w.DeleteAccessRevocation(ctx, r.Email); err != nil {
					return err
				}
				return s.audit(ctx, w, "access.revoke_cancelled", r.Email, map[string]any{"email": r.Email}, now.UnixMilli())
			})
			continue
		}
		if st, err := s.DB.Read().AccessSyncState(ctx); err != nil || pausedCheck(st) {
			return
		}
		result, err := s.Client.RevokeUser(ctx, r.Email)
		if serr := s.step("revoke"); serr != nil {
			return
		}
		status := statusOf(err)
		switch {
		case err == nil:
			_ = s.DB.Write(ctx, func(w *store.Queries) error {
				if err := w.DeleteAccessRevocation(ctx, r.Email); err != nil {
					return err
				}
				return s.audit(ctx, w, "access.revoked", r.Email, map[string]any{"email": r.Email, "result": result}, now.UnixMilli())
			})
		case status == http.StatusForbidden:
			// Expected: the sync token has Access: Groups Edit only, so it may not end sessions.
			// Skip it, audit it, log it at info; never ask for more, and raise no notice or alert
			// (the group write already took the person out, which is what decides access).
			_ = s.DB.Write(ctx, func(w *store.Queries) error {
				if err := w.DeleteAccessRevocation(ctx, r.Email); err != nil {
					return err
				}
				return s.audit(ctx, w, "access.revoke_skipped", r.Email, map[string]any{"email": r.Email, "reason": "The sync token can't end sessions (HTTP 403 on revoke_user)"}, now.UnixMilli())
			})
			s.Log.Info("access sync: revoke_user refused (HTTP 403), as expected for a Groups Edit token; the session ends when it expires")
		default:
			attempts := r.Attempts + 1
			permanent := status >= 400 && status < 500 && status != http.StatusTooManyRequests && status != http.StatusUnauthorized
			if permanent && attempts >= 5 {
				_ = s.DB.Write(ctx, func(w *store.Queries) error {
					if err := w.DeleteAccessRevocation(ctx, r.Email); err != nil {
						return err
					}
					return s.audit(ctx, w, "access.revoke_failed", r.Email, map[string]any{"email": r.Email, "error": err.Error(), "attempts": attempts}, now.UnixMilli())
				})
				s.alert(ctx, "access-revoke-failed", "Cloudflare kept refusing to end a removed officer's session. They are out of the group; the audit log has the error.")
				continue
			}
			wait := backoffFor(attempts)
			if ra := retryAfter(err); ra > wait {
				wait = ra
			}
			_ = s.DB.Write(ctx, func(w *store.Queries) error {
				return w.AccessRevocationFailed(ctx, r.Email, now.Add(wait).UnixMilli(), err.Error())
			})
		}
	}
}

// checkToken verifies the token at start and daily, for the expiry warning; a failed check is
// retried with the usual backoff. It never pauses the sync and makes no call while paused.
func (s *Service) checkToken(ctx context.Context) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	now := s.now()
	s.mu.Lock()
	due := !now.Before(s.tokenNext)
	s.mu.Unlock()
	if !due {
		return
	}
	st, err := s.DB.Read().AccessSyncState(ctx)
	if err != nil || pausedCheck(st) {
		return
	}
	info, err := s.Client.VerifyToken(ctx)
	s.mu.Lock()
	if err != nil {
		s.tokenFailures++
		s.tokenErr, s.tokenNext = err.Error(), now.Add(backoffFor(s.tokenFailures))
	} else {
		s.token, s.tokenErr, s.tokenFailures, s.tokenNext = &info, "", 0, now.Add(24*time.Hour)
	}
	s.mu.Unlock()
	if err == nil && info.ExpiresOn != nil && info.ExpiresOn.Sub(now) < 30*24*time.Hour {
		s.alert(ctx, "access-token-expiring", "The Cloudflare access sync token expires within 30 days. Roll it in Cloudflare, replace the token file, then restart.")
	}
}
