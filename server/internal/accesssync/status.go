package accesssync

import (
	"context"
	"encoding/json"
	"time"

	"officerdashboard/internal/store"
)

// Per-person states, shown to directors as a chip on the Officers page.
const (
	PersonSyncOff       = "sync_off"           // the sync isn't configured on this server
	PersonNoEmail       = "no_email"           // Cloudflare is managed by hand for this person
	PersonPaused        = "paused"             // someone with Approve sign-in changes (or a surprise) paused the sync
	PersonNotStarted    = "not_started"        // waiting for someone with Approve sign-in changes to start syncing
	PersonHasAccess     = "has_access"         // in the dashboard's group
	PersonAdding        = "adding"             // on the way in
	PersonRemoving      = "removing"           // on the way out (or their session is being ended)
	PersonWaiting       = "waiting"            // Cloudflare is failing; the change is saved and waits
	PersonHeld          = "held"               // part of a plan waiting for approval
	PersonRemovedByHand = "removed_by_hand"    // someone removed it in Cloudflare; Restore access puts it back
	PersonByHand        = "by_hand"            // wanted and in the group, but not recorded by the dashboard (for example after a restore)
	PersonUnmanaged     = "unmanaged_in_group" // not wanted, yet still in the group: the dashboard can't remove it (F-1)
	PersonNone          = "none"               // turned off, and not in the dashboard's group
	PersonNotChecked    = "not_checked"        // no read of the group yet since the server started (R-2)
)

// PersonState is one person's chip.
type PersonState struct {
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// StateIndex answers PersonState for many people from one read.
type StateIndex struct {
	configured, paused, started, failing bool
	planned                              bool // a pass has read the group since the server started
	lastError                            string
	members                              map[string]string
	revoking                             map[string]bool
	heldAdd, heldRemove, byHand          map[string]bool
	unrecorded                           map[string]bool
}

// Index reads what the chips need. svc is nil when the sync isn't configured; then every
// state is sync_off (or no_email), and nothing touches Cloudflare either way.
func Index(ctx context.Context, q *store.Queries, svc *Service, now time.Time) (*StateIndex, error) {
	x := &StateIndex{members: map[string]string{}, revoking: map[string]bool{}, heldAdd: map[string]bool{}, heldRemove: map[string]bool{}, byHand: map[string]bool{}, unrecorded: map[string]bool{}}
	if svc == nil {
		return x, nil
	}
	x.configured = true
	st, err := q.AccessSyncState(ctx)
	if err != nil {
		return nil, err
	}
	x.paused = st.Paused
	x.started = st.GroupID != nil && *st.GroupID == svc.GroupID()
	x.failing = st.Failures > 0
	if st.LastError != nil {
		x.lastError = *st.LastError
	}
	ms, err := q.AccessMembers(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		x.members[m.Email] = m.State
	}
	rs, err := q.AccessRevocations(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		x.revoking[r.Email] = true
	}
	if st.HeldPlan != nil {
		var h HeldPlan
		if json.Unmarshal([]byte(*st.HeldPlan), &h) == nil && h.Plan != nil {
			removalsOnly := true
			for _, hold := range h.Holds {
				if hold.Scope != "removals" {
					removalsOnly = false
				}
			}
			if !removalsOnly {
				for _, it := range h.Plan.Adds {
					x.heldAdd[it.Email] = true
				}
			}
			for _, it := range h.Plan.Removes {
				x.heldRemove[it.Email] = true
			}
		}
	}
	if p, _ := svc.LastPlan(); p != nil {
		x.planned = true
		for _, e := range p.ByHand {
			x.byHand[e] = true
		}
		for _, e := range p.Unrecorded {
			x.unrecorded[e] = true
		}
	}
	return x, nil
}

// For is the state of an access email (nil: none) whose owner should (wanted) or shouldn't
// be in the group.
func (x *StateIndex) For(email *string, wanted bool) PersonState {
	switch {
	case !x.configured:
		return PersonState{State: PersonSyncOff}
	case email == nil:
		return PersonState{State: PersonNoEmail, Detail: "No access email: Cloudflare is managed by hand for this person."}
	case x.paused:
		return PersonState{State: PersonPaused}
	}
	e := *email
	m := x.members[e]
	if wanted {
		switch {
		case m == StateMissing:
			return PersonState{State: PersonRemovedByHand, Detail: "Someone removed this email from the dashboard's Access group in Cloudflare. It stays removed until someone with Approve sign-in changes presses Restore access."}
		case m == StateAdded:
			return PersonState{State: PersonHasAccess}
		case x.byHand[e]:
			return PersonState{State: PersonByHand, Detail: "In the dashboard's Access group, but not recorded by the dashboard (for example after a restore): it won't remove this email when they're turned off. Remove it in Cloudflare by hand then."}
		case !x.started:
			return PersonState{State: PersonNotStarted}
		case x.heldAdd[e]:
			return PersonState{State: PersonHeld}
		case x.failing:
			return PersonState{State: PersonWaiting, Detail: x.lastError}
		}
		return PersonState{State: PersonAdding}
	}
	switch {
	case m == StateAdded || m == StateAdding || m == StateRemoving:
		if x.heldRemove[e] {
			return PersonState{State: PersonHeld}
		}
		if x.failing {
			return PersonState{State: PersonWaiting, Detail: x.lastError}
		}
		return PersonState{State: PersonRemoving}
	case x.unrecorded[e] || x.byHand[e]:
		return PersonState{State: PersonUnmanaged, Detail: "Still in the dashboard's Cloudflare Access group, which the dashboard doesn't manage for this email (for example after a restore). Remove it in Cloudflare by hand."}
	case x.revoking[e]:
		return PersonState{State: PersonRemoving, Detail: "Out of the group; ending their Cloudflare session."}
	// Never "No access" without a read of the group to vouch for it (review R-2).
	case !x.planned:
		return PersonState{State: PersonNotChecked, Detail: "The sync hasn't read the Cloudflare group since the server started."}
	case x.failing:
		return PersonState{State: PersonWaiting, Detail: x.lastError}
	}
	return PersonState{State: PersonNone}
}

// LastPlan is the plan of the most recent pass (nil before the first) and when it ran.
func (s *Service) LastPlan() (*Plan, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last, s.lastAt
}

// Token is the last token check (nil before the first) and its error text.
func (s *Service) Token() (*TokenInfo, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token, s.tokenErr
}

// ClearBackoff lets the next nudge run at once (someone with Approve sign-in changes resumed the sync).
func (s *Service) ClearBackoff() {
	s.mu.Lock()
	s.retryAt = time.Time{}
	s.mu.Unlock()
}
