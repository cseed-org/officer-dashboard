package accesssync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// Take-over: the one exception to "the dashboard manages only emails it added". After a
// database restore (the updater's own rollback included) the dashboard can lose its record of
// emails it put in its group; they stay there, and it would never remove them. An owner may
// pick such emails by name, one by one, and take them over: each is recorded as the
// dashboard's own (an account email, so its removal counts toward the hold). The take-over
// itself makes no Cloudflare call. From then on the existing machinery applies, unchanged: an
// email an active officer or a live invite holds simply stays; one that matches a turned-off
// person or nobody is planned for removal by the next pass, through every guard (G2 never
// removes an owner's email, G3's per-pass and 24-hour holds, G4, G5, verify after write).

const (
	// TakeOverFreshFor is how old the last successful read of the group may be. The list an owner
	// confirms must be what Cloudflare holds now, not what it held an hour ago: a pass reads the
	// group after every roster change and at least hourly, so an older read means the worker
	// hasn't looked lately. Fifteen minutes is enough to review the list and type the
	// confirmation. A request refused as stale asks the worker to read the group again at once.
	TakeOverFreshFor = 15 * time.Minute
	// TakeOverMax is how many emails one take-over may name: what the additions hold lets one
	// pass add on its own.
	TakeOverMax = HoldAdditions
	// takeOverRemovedFor is how long a taken-over email the sync removed stays listed on the page.
	takeOverRemovedFor = 7 * 24 * time.Hour
)

// Who an email in the group belongs to, by the dashboard's records now.
const (
	MatchActive    = "active"     // an active account's access email
	MatchInvite    = "invite"     // a pending, unexpired invite's
	MatchTurnedOff = "turned_off" // a turned-off account's
	MatchNobody    = "nobody"     // no account or live invite
)

// What the next pass does with a taken-over email.
const (
	OutcomeStays   = "stays"   // still wanted: it is simply managed from now on
	OutcomeRemoved = "removed" // planned for removal, through every guard
	OutcomeKept    = "kept"    // an owner's email: G2 never removes it
)

// Why a take-over is refused before looking at what it names.
const (
	RefusedPaused     = "paused"
	RefusedNotStarted = "not_started"
	RefusedNoRead     = "no_read"
	RefusedReadFailed = "read_failed"
	RefusedStale      = "stale"
)

// TakeOverError is a refused take-over or release; Status is the HTTP status the API answers.
type TakeOverError struct {
	Status        int
	Code, Message string
}

func (e *TakeOverError) Error() string { return e.Message }

func refuse(status int, code, msg string) *TakeOverError {
	return &TakeOverError{Status: status, Code: code, Message: msg}
}

// TakeOverCandidate is one email in the group the dashboard has no record of.
type TakeOverCandidate struct {
	Email   string `json:"email"`
	Name    string `json:"name,omitempty"`
	Match   string `json:"match"`
	Owner   bool   `json:"owner,omitempty"`
	Outcome string `json:"outcome"`
}

// TakenOver is an email an owner took over that the dashboard still records.
type TakenOver struct {
	Email   string
	By      string // user id
	At      int64
	State   string // the member state: added, removing, missing
	Outcome string
	// Match: who holds the email now (active, invite, turned_off, nobody). Releasing an email
	// someone holds (active or invite) reads the group first, so it waits while the sync is paused.
	Match string
	// Held: its removal is part of the plan waiting for approval.
	Held bool
	// AddedSince: the dashboard has since added this email itself (it removed it, then the
	// person was turned back on): it is the dashboard's own now, and can't be released.
	AddedSince bool
	// Releasable: an owner can still put it back to "not recorded": only recorded, no pass has
	// started removing it, and the dashboard hasn't added it itself since.
	Releasable bool
}

// TakeOverList is what the panel shows: the candidates as of the last read, whether a take-over
// is allowed now (and why not), and what was taken over.
type TakeOverList struct {
	Allowed     bool
	Refused     string
	Reason      string
	ReadAt      time.Time // zero before the first read
	Fingerprint string
	Max         int
	Candidates  []TakeOverCandidate
	TakenOver   []TakenOver
	// Removed are taken-over emails the sync removed in the last week: the way back is the
	// person's access email or an invite.
	Removed []store.AccessTakeOverRemoval
}

// TakeOverPreview spells out what taking over these emails will lead to.
type TakeOverPreview struct {
	Stays, Removed, Kept []TakeOverCandidate
	// Held: the next pass will hold these removals for someone with Approve sign-in changes (more than the sync removes on its
	// own, or the group changed behind its back); Holds says which guards and why.
	Held  bool
	Holds []Hold
	// ConfirmPhrase is what the owner must type.
	ConfirmPhrase string
	// PreviewFingerprint names exactly what this preview told the owner (who stays, is removed or
	// kept, whether it is held and by which guards). The take-over must quote it: if the preview
	// would now say something else, it is refused (review F-3).
	PreviewFingerprint string
}

// TakeOverRequest names the emails explicitly, the fingerprint of the list the owner saw, and the
// typed confirmation.
type TakeOverRequest struct {
	Emails             []string
	Fingerprint        string
	PreviewFingerprint string
	Confirm            string
}

// Authorize runs inside the take-over's or release's write transaction and returns the acting
// owner's user id, or an error that refuses it.
type Authorize func(w *store.Queries) (string, error)

// lastRead is the last successful read of the group: its plan, the group as read, and when.
func (s *Service) lastRead() (*Plan, *Group, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last, s.lastGroup, s.lastAt
}

// takeOverRefusal decides whether a take-over may be looked at at all. It is a variable so the
// mutation script can replace each check.
var takeOverRefusal = func(st store.AccessSyncState, groupID string, plan *Plan, g *Group, at, now time.Time) (string, string) {
	switch {
	case st.Paused:
		return RefusedPaused, "The sync is paused. Resume it first: a take-over is acted on by the sync's next pass."
	case st.GroupID == nil || *st.GroupID != groupID:
		return RefusedNotStarted, "The sync hasn't been started for this group yet. Start syncing first."
	case plan == nil || g == nil:
		return RefusedNoRead, "The sync has no current read of the group (none since the server started, or its last write didn't finish). Look again after its next pass."
	case plan.Preview:
		return RefusedNotStarted, "The last read of the group was the switch-on preview. Look again after the sync's next pass."
	case st.Failures > 0:
		return RefusedReadFailed, "The sync couldn't reach Cloudflare, so this list may be out of date. Look again once it succeeds."
	case now.Sub(at) > TakeOverFreshFor:
		return RefusedStale, "This list is over 15 minutes old. Look again in a minute, once the dashboard has read the group again."
	}
	return "", ""
}

// takeOverView is everything a take-over is checked against, from one database read.
type takeOverView struct {
	refused, reason string
	readAt          time.Time
	in              *Input
	group           *Group
	candidates      []TakeOverCandidate
	byEmail         map[string]TakeOverCandidate
	fingerprint     string
	turnedOff       map[string]string
}

func (s *Service) view(ctx context.Context, q *store.Queries) (*takeOverView, error) {
	now := s.now()
	snap, err := q.AccessSnapshot(ctx, now.Add(-HoldWindow).UnixMilli())
	if err != nil {
		return nil, err
	}
	plan, g, at := s.lastRead()
	v := &takeOverView{readAt: at, group: g, byEmail: map[string]TakeOverCandidate{}, turnedOff: map[string]string{}, candidates: []TakeOverCandidate{}}
	v.refused, v.reason = takeOverRefusal(snap.State, s.cfg.GroupID, plan, g, at, now)
	if g == nil {
		g = &Group{}
	}
	v.in = InputFrom(snap, s.cfg.GroupID, g, now.UnixMilli())
	for _, p := range snap.People {
		if !p.Active {
			v.turnedOff[p.Email] = p.Name
		}
	}
	for _, email := range sortedSet(g.Emails()) {
		m, recorded := v.in.Members[email]
		// The setup placeholder is no one's and the sync never removes it (Build skips it), so
		// it is nothing to take over.
		if g1Ours(m, recorded) || email == SetupPlaceholderEmail {
			continue
		}
		c := v.classify(email)
		v.candidates = append(v.candidates, c)
		v.byEmail[email] = c
	}
	raw, _ := json.Marshal(v.candidates)
	sum := sha256.Sum256(raw)
	v.fingerprint = hex.EncodeToString(sum[:16])
	return v, nil
}

// classify says who an email belongs to now and what the next pass would do once it is taken over.
func (v *takeOverView) classify(email string) TakeOverCandidate {
	c := TakeOverCandidate{Email: email, Owner: v.in.OwnerEmails[email]}
	if w, ok := v.in.Wanted[email]; ok {
		c.Name, c.Match, c.Outcome = w.Name, MatchActive, OutcomeStays
		if w.Source == SourceInvite {
			c.Match = MatchInvite
		}
	} else {
		c.Match, c.Outcome = MatchNobody, OutcomeRemoved
		if name, ok := v.turnedOff[email]; ok {
			c.Name, c.Match = name, MatchTurnedOff
		}
	}
	// An owner's email, active or not, is never removed by the sync (G2): kept (review F-4).
	if c.Owner {
		c.Outcome = OutcomeKept
	}
	return c
}

// plainEmailInGroup: the email is a plain email rule in the last read of the configured group
// (never a rule of another kind).
var plainEmailInGroup = func(g *Group, email string) bool {
	if g == nil {
		return false
	}
	for _, r := range g.Include {
		if r.Email != "" && r.Email == email {
			return true
		}
	}
	return false
}

// check applies every limit to a request: the refusals above, the size cap, that each email is a
// plain email rule in the last read and not recorded as the dashboard's, and that the list is the
// one the owner saw.
func (v *takeOverView) check(emails []string, fingerprint string) error {
	if v.refused != "" {
		return refuse(409, v.refused, v.reason)
	}
	if len(emails) == 0 {
		return refuse(400, "no_emails", "Pick the emails to take over, one by one.")
	}
	if len(emails) > TakeOverMax {
		return refuse(400, "too_many", "Take over at most "+strconv.Itoa(TakeOverMax)+" emails at a time: as many as the sync adds in one pass on its own.")
	}
	seen := map[string]bool{}
	for _, e := range emails {
		if seen[e] {
			return refuse(400, "duplicate", "An email is named twice.")
		}
		seen[e] = true
		if e == SetupPlaceholderEmail {
			return refuse(409, "placeholder", "That is the placeholder setup created the group with. It lets nobody in and the sync leaves it where it is: there is nothing to take over.")
		}
		if !plainEmailInGroup(v.group, e) {
			return refuse(409, "not_in_group", "One of these isn't a plain email in the group any more. Look at the list again.")
		}
		if _, ok := v.byEmail[e]; !ok {
			return refuse(409, "already_recorded", "One of these is already recorded as the dashboard's. Look at the list again.")
		}
	}
	if fingerprint != v.fingerprint {
		return refuse(409, "list_changed", "The list changed since you looked at it. Look at it again before taking anything over.")
	}
	return nil
}

// preview is what the next pass would do with these emails taken over: the planner itself, run on
// the last read with them recorded, so the holds are the real ones.
func (v *takeOverView) preview(emails []string) *TakeOverPreview {
	p := &TakeOverPreview{Stays: []TakeOverCandidate{}, Removed: []TakeOverCandidate{}, Kept: []TakeOverCandidate{}, Holds: []Hold{}}
	in := *v.in
	in.Members = map[string]store.AccessMember{}
	for k, m := range v.in.Members {
		in.Members[k] = m
	}
	src, at := MemberFromAccount, int64(1)
	for _, e := range sorted(emails) {
		in.Members[e] = store.AccessMember{Email: e, State: StateAdded, Source: &src, TakenOverAt: &at}
		switch c := v.byEmail[e]; c.Outcome {
		case OutcomeStays:
			p.Stays = append(p.Stays, c)
		case OutcomeKept:
			p.Kept = append(p.Kept, c)
		default:
			p.Removed = append(p.Removed, c)
		}
	}
	plan := Build(&in)
	_, remove, held := plan.Decide(nil)
	going := map[string]bool{}
	for _, e := range remove {
		going[e] = true
	}
	for _, c := range p.Removed {
		if !going[c.Email] {
			p.Held = true
		}
	}
	if p.Held {
		p.Holds = append(p.Holds, held...) // stays a list, never null, even with no guard to name
	}
	p.ConfirmPhrase = "take over " + strconv.Itoa(len(emails))
	guards := []string{}
	for _, h := range p.Holds {
		guards = append(guards, h.Guard)
	}
	raw, _ := json.Marshal(map[string]any{"stays": p.Stays, "removed": p.Removed, "kept": p.Kept, "held": p.Held, "guards": guards, "confirm": p.ConfirmPhrase})
	sum := sha256.Sum256(raw)
	p.PreviewFingerprint = hex.EncodeToString(sum[:16])
	return p
}

func sorted(list []string) []string {
	out := append([]string(nil), list...)
	sort.Strings(out)
	return out
}

// TakeOverList is the panel's view. It reads only the database and the last read in memory.
func (s *Service) TakeOverList(ctx context.Context) (*TakeOverList, error) {
	var v *takeOverView
	var removed []store.AccessTakeOverRemoval
	var heldRemove map[string]bool
	err := s.DB.ReadTx(ctx, func(r *store.Queries) error {
		var err error
		if v, err = s.view(ctx, r); err != nil {
			return err
		}
		if removed, err = r.AccessTakenOverRemovals(ctx, s.now().Add(-takeOverRemovedFor).UnixMilli()); err != nil {
			return err
		}
		heldRemove = heldRemovals(v.in.State.HeldPlan)
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := &TakeOverList{Allowed: v.refused == "", Refused: v.refused, Reason: v.reason, ReadAt: v.readAt, Fingerprint: v.fingerprint, Max: TakeOverMax,
		Candidates: v.candidates, TakenOver: []TakenOver{}, Removed: removed}
	for _, email := range sortedMembers(v.in.Members) {
		m := v.in.Members[email]
		if m.TakenOverAt == nil {
			continue
		}
		c := v.classify(email)
		t := TakenOver{Email: email, At: *m.TakenOverAt, State: m.State, Outcome: c.Outcome, Match: c.Match, Held: heldRemove[email],
			AddedSince: m.AddedAt != nil, Releasable: m.State == StateAdded && m.AddedAt == nil}
		if m.TakenOverBy != nil {
			t.By = *m.TakenOverBy
		}
		out.TakenOver = append(out.TakenOver, t)
	}
	return out, nil
}

func heldRemovals(raw *string) map[string]bool {
	out := map[string]bool{}
	if raw == nil {
		return out
	}
	var h HeldPlan
	if json.Unmarshal([]byte(*raw), &h) == nil && h.Plan != nil {
		for _, it := range h.Plan.Removes {
			out[it.Email] = true
		}
	}
	return out
}

// PreviewTakeOver checks a request against every limit and says what it would lead to. It writes
// nothing. Refused as stale, it asks the worker to read the group again.
func (s *Service) PreviewTakeOver(ctx context.Context, emails []string, fingerprint string) (*TakeOverPreview, error) {
	var p *TakeOverPreview
	err := s.DB.ReadTx(ctx, func(r *store.Queries) error {
		v, err := s.view(ctx, r)
		if err != nil {
			return err
		}
		if err := v.check(emails, fingerprint); err != nil {
			return err
		}
		p = v.preview(emails)
		return nil
	})
	s.kickIfStale(err)
	return p, err
}

func (s *Service) kickIfStale(err error) {
	if te, ok := err.(*TakeOverError); ok && te.Code == RefusedStale {
		s.Kick()
	}
}

// TakeOver records the named emails as the dashboard's own, after the same checks as the preview
// and the typed confirmation. It runs while no pass does, and makes no Cloudflare call. Audited
// with the owner, each email and what it will lead to; owners are alerted with no email in it.
func (s *Service) TakeOver(ctx context.Context, req TakeOverRequest, authorize Authorize) (*TakeOverPreview, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	now := s.now().UnixMilli()
	var p *TakeOverPreview
	err := s.DB.Write(ctx, func(w *store.Queries) error {
		actor, err := authorize(w)
		if err != nil {
			return err
		}
		v, err := s.view(ctx, w)
		if err != nil {
			return err
		}
		if err := v.check(req.Emails, req.Fingerprint); err != nil {
			return err
		}
		p = v.preview(req.Emails)
		if req.PreviewFingerprint != p.PreviewFingerprint {
			return refuse(409, "preview_changed", "What this take-over would do has changed since you reviewed it. Look at it again before confirming.")
		}
		if req.Confirm != p.ConfirmPhrase {
			return refuse(400, "confirm", "Type \""+p.ConfirmPhrase+"\" to confirm.")
		}
		for _, e := range sorted(req.Emails) {
			ok, err := w.TakeOverAccessMember(ctx, e, actor, now)
			if err != nil {
				return err
			}
			if !ok {
				return refuse(409, "already_recorded", "One of these is already recorded as the dashboard's. Look at the list again.")
			}
		}
		each := []map[string]any{}
		for _, list := range [][]TakeOverCandidate{p.Stays, p.Removed, p.Kept} {
			for _, c := range list {
				each = append(each, map[string]any{"email": c.Email, "name": c.Name, "match": c.Match, "owner": c.Owner, "outcome": c.Outcome})
			}
		}
		guards := []string{}
		for _, h := range p.Holds {
			guards = append(guards, h.Guard)
		}
		return s.auditBy(ctx, w, actor, "access.taken_over", "group", map[string]any{"source": "taken_over", "emails": each, "fingerprint": req.Fingerprint,
			"stays": len(p.Stays), "removed": len(p.Removed), "kept": len(p.Kept), "held": p.Held, "guards": guards}, now)
	})
	s.kickIfStale(err)
	if err != nil {
		return nil, err
	}
	msg := "An owner took over " + strconv.Itoa(len(req.Emails)) + " email(s) in the Cloudflare Access group: " +
		strconv.Itoa(len(p.Stays)) + " stay, " + strconv.Itoa(len(p.Kept)) + " are owners' (kept), and " + strconv.Itoa(len(p.Removed)) + " will be removed at the next pass"
	if p.Held {
		msg += ", held for now: until someone with Approve sign-in changes approves or the hold lapses (within 24 hours for the removal limit)"
	}
	s.alertFor(context.WithoutCancel(ctx), "access-sync-taken-over", "access-sync-taken-over-"+auth.UUID(), msg+". Details are in the audit log.")
	if p.Held {
		// The held plan should show for approval soon; nothing is removed until it is approved.
		s.Kick()
	}
	return p, nil
}

// ReleaseTakeOver puts a taken-over email back to "not recorded by the dashboard", while no pass
// has started removing it. After the removal the way back is the person's access email or an
// invite, which the refusal says.
//
// An email someone still holds (wanted) would be added again by the next pass once it has no
// record, so for one of those the release first reads the group (a GET, under the pass lock): if
// someone removed it in Cloudflare by hand since, or the read fails, it is refused, and the next
// pass marks it removed by hand and leaves it out (review F-1). While the sync is paused it makes
// no Cloudflare call, so such a release waits for a resume. An email nobody holds is released
// from the database alone: with no record and no one wanting it, nothing would put it back.
func (s *Service) ReleaseTakeOver(ctx context.Context, email string, authorize Authorize) error {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	now := s.now()
	if _, err := authorize(s.DB.Read()); err != nil {
		return err
	}
	// The row first: every refusal that depends only on it is made with no Cloudflare call (R2-4).
	if _, err := s.releasableRow(ctx, s.DB.Read(), email); err != nil {
		return err
	}
	wanted, paused, err := s.wantedNow(ctx, s.DB.Read(), email)
	if err != nil {
		return err
	}
	checked := false
	if wanted {
		if paused {
			return refuse(409, RefusedPaused, "The sync is paused. Resume it, then release this email.")
		}
		s.mu.Lock()
		retryAt := s.retryAt
		s.mu.Unlock()
		if now.Before(retryAt) {
			// The sync is backing off (Cloudflare asked it to wait, or refused its token): a release
			// makes no call then either.
			return refuse(409, RefusedReadFailed, "The sync is waiting to call Cloudflare again. Try again after "+retryAt.UTC().Format("15:04")+" UTC.")
		}
		g, err := s.Client.GetGroup(ctx)
		if err != nil {
			return refuse(409, RefusedReadFailed, "Couldn't read the group in Cloudflare, so nothing was released. Try again in a minute.")
		}
		if !plainEmailInGroup(g, email) {
			// Let the next pass mark it removed by hand soon, not at the next hourly pass (R2-5).
			s.Kick()
			return refuse(409, "removed_by_hand", "This email is no longer in the group, so there is nothing to release.")
		}
		checked = true
	}
	return s.DB.Write(ctx, func(w *store.Queries) error {
		actor, err := authorize(w)
		if err != nil {
			return err
		}
		if nowWanted, _, err := s.wantedNow(ctx, w, email); err != nil {
			return err
		} else if nowWanted && !checked {
			return refuse(409, "list_changed", "Someone now holds this email, which changed while you released it. Look at it again.")
		}
		m, err := s.releasableRow(ctx, w, email)
		if err != nil {
			return err
		}
		ok, err := w.ReleaseAccessMember(ctx, email)
		if err != nil {
			return err
		}
		if !ok {
			return refuse(409, "not_taken_over", "That email isn't one an owner took over.")
		}
		return s.auditBy(ctx, w, actor, "access.released", email, map[string]any{"email": email, "takenOverBy": m.TakenOverBy, "takenOverAt": *m.TakenOverAt}, now.UnixMilli())
	})
}

// DriftChecked takes the group as a person saw it (its fingerprint) for the dashboard's own last
// state, so a hand edit they checked stops needing attention. It calls nothing: the next read
// still finds a later edit. While changes are held, approving them settles the edit instead.
func (s *Service) DriftChecked(ctx context.Context, fingerprint string, authorize Authorize) error {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	plan, _ := s.LastPlan()
	err := s.DB.Write(ctx, func(w *store.Queries) error {
		actor, err := authorize(w)
		if err != nil {
			return err
		}
		st, err := w.AccessSyncState(ctx)
		if err != nil {
			return err
		}
		if st.DriftAt == nil || st.HeldPlan != nil || plan == nil || plan.GroupFingerprint != fingerprint {
			return refuse(409, "list_changed", "The group, or what waits for approval, has changed since you looked. Look again.")
		}
		if err := w.PatchAccessSyncState(ctx, store.AccessStatePatch{DriftAt: store.Clear[int64](), GroupFingerprint: store.Set(fingerprint)}); err != nil {
			return err
		}
		return s.auditBy(ctx, w, actor, "access.drift_checked", "group", map[string]any{"group": fingerprint}, s.now().UnixMilli())
	})
	if err == nil {
		s.Kick()
	}
	return err
}

// releasableRow is the taken-over row a release may forget, or the refusal its state calls for.
func (s *Service) releasableRow(ctx context.Context, q *store.Queries, email string) (*store.AccessMember, error) {
	members, err := q.AccessMembers(ctx)
	if err != nil {
		return nil, err
	}
	var m *store.AccessMember
	for i := range members {
		if members[i].Email == email {
			m = &members[i]
		}
	}
	switch {
	case m == nil || m.TakenOverAt == nil:
		removed, err := q.AccessTakenOverRemovals(ctx, 0)
		if err != nil {
			return nil, err
		}
		for _, r := range removed {
			if r.Email == email && m == nil {
				return nil, refuse(409, "removed", "The sync already removed this email. To give access back, set it as their sign-in email (turning them back on if needed), or invite it.")
			}
		}
		return nil, refuse(409, "not_taken_over", "That email isn't one an owner took over.")
	case m.State == StateRemoving:
		return nil, refuse(409, "removing", "The sync is removing this email, so it can't be released. Afterwards, set it as their sign-in email (turning them back on if needed), or invite it.")
	case m.State != StateAdded:
		return nil, refuse(409, "not_in_group", "This email was removed from the group by hand, so there is nothing to release.")
	case m.AddedAt != nil:
		return nil, refuse(409, "added_since", "The dashboard has since added or confirmed it in the group, so there is nothing to release. To take access away, turn the person off or clear their sign-in email.")
	}
	return m, nil
}

// wantedNow reports whether someone holds this email now (an active account or a live invite),
// and whether the sync is paused.
func (s *Service) wantedNow(ctx context.Context, q *store.Queries, email string) (bool, bool, error) {
	snap, err := q.AccessSnapshot(ctx, s.now().Add(-HoldWindow).UnixMilli())
	if err != nil {
		return false, false, err
	}
	in := InputFrom(snap, s.cfg.GroupID, &Group{}, s.now().UnixMilli())
	_, wanted := in.Wanted[email]
	return wanted, snap.State.Paused, nil
}

func (s *Service) auditBy(ctx context.Context, w *store.Queries, actor, action, entity string, after any, now int64) error {
	raw, _ := json.Marshal(after)
	body := string(raw)
	return w.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), ActorUserID: &actor, Action: action, EntityType: "access_sync", EntityID: &entity, AfterJSON: &body, CreatedAt: store.Ms(now)})
}
