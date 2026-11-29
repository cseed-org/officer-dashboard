package api

import (
	"context"
	"encoding/json"
	"time"

	"officerdashboard/internal/accesssync"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// The Cloudflare Access sync's endpoints (docs/api.md). Directors read the status; only an
// owner approves held changes, pauses or resumes. With the sync not configured
// (Config.AccessSync nil) nothing here calls Cloudflare: GET says so and the owner actions
// answer 409.

// kickAccessSync nudges the worker after a roster change. It does nothing when the sync is off.
func (s *Server) kickAccessSync() {
	if s.cfg.AccessSync != nil {
		s.cfg.AccessSync.Kick()
	}
}

// AccessSyncDTO is GET /api/admin/access-sync.
type AccessSyncDTO struct {
	Configured      bool                   `json:"configured"`
	GroupID         *string                `json:"groupId"`
	GroupName       *string                `json:"groupName"`
	Started         bool                   `json:"started"`
	Paused          bool                   `json:"paused"`
	PausedReason    *string                `json:"pausedReason"`
	LastSuccessAt   *string                `json:"lastSuccessAt"`
	LastError       *string                `json:"lastError"`
	Failures        int                    `json:"failures"`
	FailingSince    *string                `json:"failingSince"`
	Failing         bool                   `json:"failing"` // failing for 15 minutes or more
	Drift           bool                   `json:"drift"`
	Plan            *accesssync.Plan       `json:"plan"`
	PlannedAt       *string                `json:"plannedAt"`
	Held            *AccessHeldDTO         `json:"held"`
	Revocations     []AccessRevocationDTO  `json:"revocations"`
	RevokeRefusedAt *string                `json:"revokeRefusedAt"`
	Token           *AccessTokenDTO        `json:"token"`
	NoAccessEmail   int                    `json:"noAccessEmail"`
	Invites         []AccessInviteGrantDTO `json:"inviteGrants"`
	CanManage       bool                   `json:"canManage"` // the viewer is an owner
}

// AccessInviteGrantDTO is a pending invite whose email is in the dashboard's group: access
// granted before anyone signed in with the invited Discord account (PR 1 review F-5).
type AccessInviteGrantDTO struct {
	Email       string  `json:"email"`
	Name        string  `json:"name"`
	InviteID    string  `json:"inviteId"`
	InvitedBy   *string `json:"invitedBy"`
	FirstSentAt string  `json:"firstSentAt"`
	ExpiresAt   *string `json:"expiresAt"`
	Reissues    int     `json:"reissues"`
	// LongLived: first sent more than 14 days ago, so it has been reissued to stay in.
	LongLived bool `json:"longLived"`
}

// inviteGrantLongLived is when an invite kept alive by reissues is flagged.
const inviteGrantLongLived = 14 * 24 * time.Hour

type AccessHeldDTO struct {
	Plan        *accesssync.Plan  `json:"plan"`
	Holds       []accesssync.Hold `json:"holds"`
	Fingerprint string            `json:"fingerprint"`
	Approvable  bool              `json:"approvable"`
	HeldAt      *string           `json:"heldAt"`
}

type AccessRevocationDTO struct {
	Email     string  `json:"email"`
	Attempts  int     `json:"attempts"`
	LastError *string `json:"lastError"`
}

type AccessTokenDTO struct {
	Status       string  `json:"status"`
	ExpiresOn    *string `json:"expiresOn"`
	ExpiringSoon bool    `json:"expiringSoon"`
	Error        *string `json:"error"`
}

func (c *Ctx) accessSyncStatus() error {
	me, err := c.director()
	if err != nil {
		return err
	}
	ctx := c.Context()
	q := c.S.db.Read()
	users, err := q.Users(ctx)
	if err != nil {
		return err
	}
	out := AccessSyncDTO{Revocations: []AccessRevocationDTO{}, Invites: []AccessInviteGrantDTO{}}
	for _, u := range users {
		if u.Active && u.AccessEmail == nil {
			out.NoAccessEmail++
		}
	}
	svc := c.S.cfg.AccessSync
	if svc == nil {
		writeJSON(c.W, 200, out)
		return nil
	}
	fresh, err := q.UserByID(ctx, me.ID)
	if err != nil {
		return err
	}
	out.CanManage = fresh.Active && fresh.IsOwner
	out.Configured = true
	gid := svc.GroupID()
	out.GroupID = &gid
	st, err := q.AccessSyncState(ctx)
	if err != nil {
		return err
	}
	out.GroupName, out.Paused, out.PausedReason, out.LastError, out.Failures = st.GroupName, st.Paused, st.PausedReason, st.LastError, st.Failures
	out.Started = st.GroupID != nil && *st.GroupID == gid
	out.LastSuccessAt, out.FailingSince, out.RevokeRefusedAt = isoPtr(st.LastSuccessAt), isoPtr(st.FailingSince), isoPtr(st.RevokeRefusedAt)
	out.Failing = st.FailingSince != nil && c.S.nowMs()-*st.FailingSince >= 15*60*1000
	out.Drift = st.DriftAt != nil
	if p, at := svc.LastPlan(); p != nil {
		out.Plan = p
		iso := isoMs(at.UnixMilli())
		out.PlannedAt = &iso
		out.Drift = out.Drift || p.Drift
	}
	grants, err := q.AccessInviteGrants(ctx)
	if err != nil {
		return err
	}
	for _, g := range grants {
		out.Invites = append(out.Invites, AccessInviteGrantDTO{Email: g.Email, Name: g.Name, InviteID: g.InviteID, InvitedBy: g.InvitedByName,
			FirstSentAt: isoMs(g.FirstSentAt), ExpiresAt: isoPtr(g.ExpiresAt), Reissues: g.Reissues,
			LongLived: c.S.nowMs()-g.FirstSentAt > inviteGrantLongLived.Milliseconds()})
	}
	if st.HeldPlan != nil {
		var h accesssync.HeldPlan
		if json.Unmarshal([]byte(*st.HeldPlan), &h) == nil && h.Plan != nil {
			d := &AccessHeldDTO{Plan: h.Plan, Holds: h.Holds, Fingerprint: h.Plan.Fingerprint, Approvable: true, HeldAt: isoPtr(st.HeldAt)}
			for _, x := range h.Holds {
				if !x.Approvable {
					d.Approvable = false
				}
			}
			out.Held = d
		}
	}
	revs, err := q.AccessRevocations(ctx)
	if err != nil {
		return err
	}
	for _, r := range revs {
		out.Revocations = append(out.Revocations, AccessRevocationDTO{Email: r.Email, Attempts: r.Attempts, LastError: r.LastError})
	}
	if info, terr := svc.Token(); info != nil || terr != "" {
		t := &AccessTokenDTO{}
		if info != nil {
			t.Status = info.Status
			if info.ExpiresOn != nil {
				s := info.ExpiresOn.UTC().Format("2006-01-02T15:04:05Z")
				t.ExpiresOn = &s
				t.ExpiringSoon = info.ExpiresOn.Sub(c.S.now()).Hours() < 30*24
			}
		}
		if terr != "" {
			t.Error = &terr
		}
		out.Token = t
	}
	writeJSON(c.W, 200, out)
	return nil
}

func (c *Ctx) accessSyncConfigured() (*accesssync.Service, error) {
	if c.S.cfg.AccessSync == nil {
		return nil, fail(409, "not_configured", "The Cloudflare Access sync isn't configured on this server.")
	}
	return c.S.cfg.AccessSync, nil
}

// accessSyncApprove lets an owner approve the held plan they reviewed, by its fingerprint.
// The next pass writes it only if it still plans exactly that.
func (c *Ctx) accessSyncApprove() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var fingerprint string
	if err := c.jsonBody(func(r *validate.Reader) {
		fingerprint = r.Str("fingerprint", validate.S{Req: true, Min: 1, Max: 128}).V
	}); err != nil {
		return err
	}
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := c.ownerIn(w); err != nil {
			return err
		}
		if _, err := c.accessSyncConfigured(); err != nil {
			return err
		}
		st, err := w.AccessSyncState(ctx)
		if err != nil {
			return err
		}
		if st.HeldPlan == nil {
			return conflict("Nothing is waiting for approval.")
		}
		var h accesssync.HeldPlan
		if json.Unmarshal([]byte(*st.HeldPlan), &h) != nil || h.Plan == nil || h.Plan.Fingerprint != fingerprint {
			return conflict("The held changes are different from the ones you reviewed. Look at them again before approving.")
		}
		for _, x := range h.Holds {
			if !x.Approvable {
				return conflict(x.Reason)
			}
		}
		if err := w.PatchAccessSyncState(ctx, store.AccessStatePatch{ApprovedFingerprint: store.Set(fingerprint)}); err != nil {
			return err
		}
		adds, removes := []string{}, []string{}
		for _, it := range h.Plan.Adds {
			adds = append(adds, it.Email)
		}
		for _, it := range h.Plan.Removes {
			removes = append(removes, it.Email)
		}
		return c.audit(ctx, w, "access.approved", "access_sync", "group", nil, map[string]any{"fingerprint": fingerprint, "preview": h.Plan.Preview, "adds": adds, "removes": removes})
	})
	if err != nil {
		return err
	}
	c.S.cfg.AccessSync.ClearBackoff()
	c.S.kickAccessSync()
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

func (c *Ctx) accessSyncPause() error  { return c.accessSyncSetPaused(true) }
func (c *Ctx) accessSyncResume() error { return c.accessSyncSetPaused(false) }

// accessSyncSetPaused is the kill switch: paused, the worker makes no Cloudflare call at all,
// and it stays paused across restarts.
func (c *Ctx) accessSyncSetPaused(paused bool) error {
	if _, err := c.officer(); err != nil {
		return err
	}
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := c.ownerIn(w); err != nil {
			return err
		}
		if _, err := c.accessSyncConfigured(); err != nil {
			return err
		}
		before, err := w.AccessSyncState(ctx)
		if err != nil {
			return err
		}
		patch := store.AccessStatePatch{Paused: &paused}
		action := "access.resumed"
		if paused {
			patch.PausedReason = store.Set("owner")
			action = "access.paused"
		} else {
			patch.PausedReason = store.Clear[string]()
		}
		if err := w.PatchAccessSyncState(ctx, patch); err != nil {
			return err
		}
		return c.audit(ctx, w, action, "access_sync", "group", map[string]any{"paused": before.Paused, "reason": before.PausedReason}, map[string]any{"paused": paused, "reason": "owner"})
	})
	if err != nil {
		return err
	}
	if !paused {
		c.S.cfg.AccessSync.ClearBackoff()
		c.S.kickAccessSync()
	}
	writeJSON(c.W, 200, map[string]any{"ok": true, "paused": paused})
	return nil
}

// accessSyncRestore is "Restore access": an email someone removed in Cloudflare by hand may
// go back in, because a director who may set that person's access email asks.
func (c *Ctx) accessSyncRestore() error {
	if _, err := c.director(); err != nil {
		return err
	}
	var email string
	if err := c.jsonBody(func(r *validate.Reader) {
		email = accessEmailField(r).V
	}); err != nil {
		return err
	}
	if email == "" {
		issues := &validate.Issues{}
		issues.Add("accessEmail", "Required")
		return validationError(issues)
	}
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := c.directorIn(w); err != nil {
			return err
		}
		if _, err := c.accessSyncConfigured(); err != nil {
			return err
		}
		if holder, err := accessHolder(ctx, w, email); err != nil {
			return err
		} else if holder != nil {
			if err := c.canSetAccessEmail(w, holder); err != nil {
				return err
			}
		}
		ok, err := w.DeleteMissingAccessMember(ctx, email)
		if err != nil {
			return err
		}
		if !ok {
			return conflict("That email isn't marked as removed in Cloudflare by hand.")
		}
		return c.audit(ctx, w, "access.restore_requested", "access_sync", email, nil, map[string]any{"email": email})
	})
	if err != nil {
		return err
	}
	// Someone removed this address in Cloudflare on purpose: owners hear that it is going back (F-4).
	// Each restore gets its own alert key, so a second one within the hour isn't swallowed by
	// the alerter's hourly limit (N-5). The key carries no email.
	c.S.cfg.Alerts.Alert(context.WithoutCancel(c.Context()), "access-sync-restored-"+auth.UUID(), "A director pressed Restore access on the Officers page: an email someone had removed from the dashboard's Cloudflare Access group by hand is going back in. See the audit log for who and which.")
	c.S.kickAccessSync()
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

// accessHolder is the account holding an access email (nil for an invite or nobody).
func accessHolder(ctx context.Context, q *store.Queries, email string) (*store.User, error) {
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	for i := range users {
		if users[i].AccessEmail != nil && *users[i].AccessEmail == email {
			return &users[i], nil
		}
	}
	return nil, nil
}

// AccessStateDTO is a person's Cloudflare access as directors see it.
type AccessStateDTO struct {
	Email  *string `json:"email"`
	State  string  `json:"state"`
	Detail string  `json:"detail,omitempty"`
}

// accessIndex reads the state chips for a page of people.
func (c *Ctx) accessIndex(ctx context.Context, q *store.Queries) (*accesssync.StateIndex, error) {
	return accesssync.Index(ctx, q, c.S.cfg.AccessSync, c.S.now())
}

func accessState(x *accesssync.StateIndex, email *string, wanted bool) *AccessStateDTO {
	st := x.For(email, wanted)
	return &AccessStateDTO{Email: email, State: st.State, Detail: st.Detail}
}

// inviteWanted reports whether an invite's email belongs in the group: not accepted, and live
// by the same rule the worker uses (an invite with no expiry lapses 7 days after creation).
func inviteWanted(i *store.Invite, now int64) bool {
	return i.AcceptedAt == nil && accesssync.InviteLive(i.ExpiresAt, i.CreatedAt, now)
}

// SetAccessSync attaches the worker (main builds it only when the sync is configured).
func (s *Server) SetAccessSync(a *accesssync.Service) { s.cfg.AccessSync = a }

// StartAccessSync starts the worker; without one it does nothing.
func (s *Server) StartAccessSync(ctx context.Context) {
	if s.cfg.AccessSync != nil {
		s.cfg.AccessSync.Start(ctx)
	}
}
