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

// The Cloudflare Access sync's endpoints (docs/api.md). Someone with Approve sign-in changes
// reads the status, approves held changes, pauses, resumes or restores; only an owner takes
// over or releases emails. With the sync not configured
// (Config.AccessSync nil) nothing here calls Cloudflare: GET says so and the actions
// answer 409.

// kickAccessSync nudges the worker after a roster change. It does nothing when the sync is off.
func (s *Server) kickAccessSync() {
	if s.cfg.AccessSync != nil {
		s.cfg.AccessSync.Kick()
	}
}

// AccessSyncDTO is GET /api/admin/access-sync.
type AccessSyncDTO struct {
	Configured    bool                   `json:"configured"`
	GroupID       *string                `json:"groupId"`
	GroupName     *string                `json:"groupName"`
	Started       bool                   `json:"started"`
	Paused        bool                   `json:"paused"`
	PausedReason  *string                `json:"pausedReason"`
	LastSuccessAt *string                `json:"lastSuccessAt"`
	LastError     *string                `json:"lastError"`
	Failures      int                    `json:"failures"`
	FailingSince  *string                `json:"failingSince"`
	Failing       bool                   `json:"failing"` // failing for 15 minutes or more
	Drift         bool                   `json:"drift"`
	Plan          *accesssync.Plan       `json:"plan"`
	PlannedAt     *string                `json:"plannedAt"`
	Held          *AccessHeldDTO         `json:"held"`
	Revocations   []AccessRevocationDTO  `json:"revocations"`
	Token         *AccessTokenDTO        `json:"token"`
	NoAccessEmail int                    `json:"noAccessEmail"`
	Invites       []AccessInviteGrantDTO `json:"inviteGrants"`
	CanManage     bool                   `json:"canManage"` // the viewer can approve sign-in changes
	// TakeOver is the owner take-over of emails in the group the dashboard has no record of.
	TakeOver *AccessTakeOverDTO `json:"takeOver"`
}

// AccessTakeOverDTO lists what an owner may take over, whether they may now (and why not), and
// what was taken over.
type AccessTakeOverDTO struct {
	Allowed     bool                           `json:"allowed"`
	Refused     *string                        `json:"refused"`
	Reason      *string                        `json:"reason"`
	ReadAt      *string                        `json:"readAt"`
	Fingerprint string                         `json:"fingerprint"`
	Max         int                            `json:"max"`
	Candidates  []accesssync.TakeOverCandidate `json:"candidates"`
	TakenOver   []AccessTakenOverDTO           `json:"takenOver"`
	Removed     []AccessTakeOverRemovedDTO     `json:"removed"`
}

// AccessTakenOverDTO is an email an owner took over that the dashboard still records.
type AccessTakenOverDTO struct {
	Email      string  `json:"email"`
	By         *string `json:"by"` // the owner's name
	At         string  `json:"at"`
	State      string  `json:"state"`
	Outcome    string  `json:"outcome"`
	Match      string  `json:"match"`
	Held       bool    `json:"held"`
	AddedSince bool    `json:"addedSince"`
	Releasable bool    `json:"releasable"`
}

// AccessTakeOverRemovedDTO is a taken-over email the sync removed in the last week.
type AccessTakeOverRemovedDTO struct {
	Email     string `json:"email"`
	RemovedAt string `json:"removedAt"`
}

// AccessTakeOverPreviewDTO is what a take-over will lead to, and the phrase to type.
type AccessTakeOverPreviewDTO struct {
	Stays         []accesssync.TakeOverCandidate `json:"stays"`
	Removed       []accesssync.TakeOverCandidate `json:"removed"`
	Kept          []accesssync.TakeOverCandidate `json:"kept"`
	Held          bool                           `json:"held"`
	Holds         []accesssync.Hold              `json:"holds"`
	ConfirmPhrase string                         `json:"confirmPhrase"`
	// PreviewFingerprint names what this preview said; the take-over must quote it.
	PreviewFingerprint string `json:"previewFingerprint"`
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
	me, err := c.can(auth.ApproveSignInChanges)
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
	out.CanManage = hasPermission(ctx, q, fresh, auth.ApproveSignInChanges)
	out.Configured = true
	gid := svc.GroupID()
	out.GroupID = &gid
	st, err := q.AccessSyncState(ctx)
	if err != nil {
		return err
	}
	out.GroupName, out.Paused, out.PausedReason, out.LastError, out.Failures = st.GroupName, st.Paused, st.PausedReason, st.LastError, st.Failures
	out.Started = st.GroupID != nil && *st.GroupID == gid
	out.LastSuccessAt, out.FailingSince = isoPtr(st.LastSuccessAt), isoPtr(st.FailingSince)
	out.Failing = st.FailingSince != nil && c.S.nowMs()-*st.FailingSince >= 15*60*1000
	out.Drift = st.DriftAt != nil
	if p, at := svc.LastPlan(); p != nil {
		out.Plan = p
		iso := isoMs(at.UnixMilli())
		out.PlannedAt = &iso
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
	if out.TakeOver, err = takeOverDTO(ctx, svc, users); err != nil {
		return err
	}
	writeJSON(c.W, 200, out)
	return nil
}

func takeOverDTO(ctx context.Context, svc *accesssync.Service, users []store.User) (*AccessTakeOverDTO, error) {
	l, err := svc.TakeOverList(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, u := range users {
		names[u.ID] = u.Name
	}
	d := &AccessTakeOverDTO{Allowed: l.Allowed, Fingerprint: l.Fingerprint, Max: l.Max, Candidates: l.Candidates, TakenOver: []AccessTakenOverDTO{}, Removed: []AccessTakeOverRemovedDTO{}}
	if l.Refused != "" {
		d.Refused, d.Reason = &l.Refused, &l.Reason
	}
	if !l.ReadAt.IsZero() {
		iso := isoMs(l.ReadAt.UnixMilli())
		d.ReadAt = &iso
	}
	for _, t := range l.TakenOver {
		x := AccessTakenOverDTO{Email: t.Email, At: isoMs(t.At), State: t.State, Outcome: t.Outcome, Match: t.Match, Held: t.Held, AddedSince: t.AddedSince, Releasable: t.Releasable}
		if n, ok := names[t.By]; ok {
			x.By = &n
		}
		d.TakenOver = append(d.TakenOver, x)
	}
	for _, r := range l.Removed {
		d.Removed = append(d.Removed, AccessTakeOverRemovedDTO{Email: r.Email, RemovedAt: isoMs(r.RemovedAt)})
	}
	return d, nil
}

// accessSyncTakeOverCaller is the browser-only gate in front of the take-over: a signed-in
// person (never a service token), not acting through an agent. Whether they are an owner is
// checked again inside the write.
func (c *Ctx) accessSyncTakeOverCaller() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	if c.Agent != "" {
		return forbidden("Only an owner, in the browser, can take over or release Cloudflare access emails.")
	}
	_, err := c.ownerIn(c.S.db.Read())
	return err
}

// takeOverErr answers a refused take-over or release with a code from the published ApiError
// list (bad_request or conflict) and the specific reason in details.reason (AccessTakeOverRefusal
// in the contracts). A non-owner's 403 comes from ownerIn, not from here, and has no reason.
func takeOverErr(err error) error {
	te, ok := err.(*accesssync.TakeOverError)
	if !ok {
		return err
	}
	code := "conflict"
	if te.Status == 400 {
		code = "bad_request"
	}
	return &APIError{Status: te.Status, Code: code, Message: te.Message, Details: map[string]string{"reason": te.Code}}
}

func previewDTO(p *accesssync.TakeOverPreview) AccessTakeOverPreviewDTO {
	return AccessTakeOverPreviewDTO{Stays: p.Stays, Removed: p.Removed, Kept: p.Kept, Held: p.Held, Holds: p.Holds, ConfirmPhrase: p.ConfirmPhrase, PreviewFingerprint: p.PreviewFingerprint}
}

func takeOverBody(r *validate.Reader) (emails []string, fingerprint string) {
	emails = r.Strings("emails", true, 1, 50, nil, 254)
	fingerprint = r.Str("fingerprint", validate.S{Req: true, Min: 1, Max: 128}).V
	return emails, fingerprint
}

// accessSyncTakeOverPreview says what taking over these emails would lead to, after every check
// the take-over itself makes. It writes nothing.
func (c *Ctx) accessSyncTakeOverPreview() error {
	if err := c.accessSyncTakeOverCaller(); err != nil {
		return err
	}
	var emails []string
	var fingerprint string
	if err := c.jsonBody(func(r *validate.Reader) { emails, fingerprint = takeOverBody(r) }); err != nil {
		return err
	}
	if _, err := c.ownerIn(c.S.db.Read()); err != nil {
		return err
	}
	svc, err := c.accessSyncConfigured()
	if err != nil {
		return err
	}
	p, err := svc.PreviewTakeOver(c.Context(), emails, fingerprint)
	if err != nil {
		return takeOverErr(err)
	}
	writeJSON(c.W, 200, previewDTO(p))
	return nil
}

// accessSyncTakeOver records the named emails as the dashboard's own (owners only, typed
// confirmation). Nothing is written to Cloudflare: the sync's next pass acts on them.
func (c *Ctx) accessSyncTakeOver() error {
	if err := c.accessSyncTakeOverCaller(); err != nil {
		return err
	}
	var emails []string
	var fingerprint, previewFingerprint, confirm string
	if err := c.jsonBody(func(r *validate.Reader) {
		emails, fingerprint = takeOverBody(r)
		previewFingerprint = r.Str("previewFingerprint", validate.S{Req: true, Min: 1, Max: 128}).V
		confirm = r.Str("confirm", validate.S{Req: true, Max: 64}).V
	}); err != nil {
		return err
	}
	// Refuse a non-owner before anything else; the write checks again.
	if _, err := c.ownerIn(c.S.db.Read()); err != nil {
		return err
	}
	takeOverWriteHook()
	svc, err := c.accessSyncConfigured()
	if err != nil {
		return err
	}
	p, err := svc.TakeOver(c.Context(), accesssync.TakeOverRequest{Emails: emails, Fingerprint: fingerprint, PreviewFingerprint: previewFingerprint, Confirm: confirm}, c.takeOverOwner)
	if err != nil {
		return takeOverErr(err)
	}
	writeJSON(c.W, 200, map[string]any{"ok": true, "result": previewDTO(p)})
	return nil
}

// accessSyncRelease puts a taken-over email back to "not recorded", before the pass that would
// remove it (owners only).
func (c *Ctx) accessSyncRelease() error {
	if err := c.accessSyncTakeOverCaller(); err != nil {
		return err
	}
	var email string
	if err := c.jsonBody(func(r *validate.Reader) { email = emailField(r, "accessEmail").V }); err != nil {
		return err
	}
	if email == "" {
		issues := &validate.Issues{}
		issues.Add("accessEmail", "Required")
		return validationError(issues)
	}
	// Refuse a non-owner before anything else; the write checks again.
	if _, err := c.ownerIn(c.S.db.Read()); err != nil {
		return err
	}
	takeOverWriteHook()
	svc, err := c.accessSyncConfigured()
	if err != nil {
		return err
	}
	if err := svc.ReleaseTakeOver(c.Context(), email, c.takeOverOwner); err != nil {
		return takeOverErr(err)
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

// takeOverWriteHook lets a test change the caller's authority after the early owner check and
// before the write re-checks it.
var takeOverWriteHook = func() {}

// takeOverOwner is the owner check run inside the take-over's write transaction.
func (c *Ctx) takeOverOwner(w *store.Queries) (string, error) {
	u, err := c.ownerIn(w)
	if err != nil {
		return "", err
	}
	return u.ID, nil
}

func (c *Ctx) accessSyncConfigured() (*accesssync.Service, error) {
	if c.S.cfg.AccessSync == nil {
		return nil, fail(409, "not_configured", "The Cloudflare Access sync isn't configured on this server.")
	}
	return c.S.cfg.AccessSync, nil
}

// accessSyncApprove lets someone with Approve sign-in changes approve the held plan they reviewed, by its fingerprint.
// The next pass writes it only if it still plans exactly that.
func (c *Ctx) accessSyncApprove() error {
	if _, err := c.can(auth.ApproveSignInChanges); err != nil {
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
		if _, err := c.canIn(w, auth.ApproveSignInChanges); err != nil {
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

// accessSyncDriftChecked is "I have checked it" on a group changed in Cloudflare by hand. It names
// the group that person saw; 409 if it has changed since.
func (c *Ctx) accessSyncDriftChecked() error {
	if _, err := c.can(auth.ApproveSignInChanges); err != nil {
		return err
	}
	var fingerprint string
	if err := c.jsonBody(func(r *validate.Reader) {
		fingerprint = r.Str("fingerprint", validate.S{Req: true, Min: 1, Max: 128}).V
	}); err != nil {
		return err
	}
	svc, err := c.accessSyncConfigured()
	if err != nil {
		return err
	}
	if err := svc.DriftChecked(c.Context(), fingerprint, func(w *store.Queries) (string, error) {
		u, err := c.canIn(w, auth.ApproveSignInChanges)
		if err != nil {
			return "", err
		}
		return u.ID, nil
	}); err != nil {
		return takeOverErr(err)
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

func (c *Ctx) accessSyncPause() error  { return c.accessSyncSetPaused(true) }
func (c *Ctx) accessSyncResume() error { return c.accessSyncSetPaused(false) }

// accessSyncSetPaused is the kill switch: paused, the worker makes no Cloudflare call at all,
// and it stays paused across restarts.
func (c *Ctx) accessSyncSetPaused(paused bool) error {
	if _, err := c.can(auth.ApproveSignInChanges); err != nil {
		return err
	}
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := c.canIn(w, auth.ApproveSignInChanges); err != nil {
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
	if _, err := c.can(auth.ApproveSignInChanges); err != nil {
		return err
	}
	var email string
	if err := c.jsonBody(func(r *validate.Reader) {
		email = emailField(r, "accessEmail").V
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
		if _, err := c.canIn(w, auth.ApproveSignInChanges); err != nil {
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
	c.S.cfg.Alerts.AlertFor(context.WithoutCancel(c.Context()), "access-sync-restored", "access-sync-restored-"+auth.UUID(), "Someone with Approve sign-in changes pressed Restore access for an email removed from the Cloudflare Access group by hand. The audit log says who and which.")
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
