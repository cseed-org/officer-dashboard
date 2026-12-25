package cfsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// Merging two member records in D1, and undoing it. Nothing calls Merge or UndoMerge yet.
//
// cloudflare.MergePlan has the statements and why they can't run at the wrong moment. The rules here:
//   - The plan is on disk before D1 is called, and every attempt is, before it is sent.
//   - Only reading D1 back decides. A count of changed rows, or an OK, never does.
//   - While an attempt has no answer, nothing more is sent for store.RemovalSettles, whatever D1
//     shows. Until the merge is settled neither member can be changed here (api.mergeSettled).
//   - The private copy goes only when D1 holds both records again.

const (
	mergeUndoWindow = 30 * 24 * time.Hour
	// mergeTimeout bounds one merge's calls to D1, under the server's 60-second limit.
	mergeTimeout = 40 * time.Second
	// mergeDeadline is how long D1 may still run a statement after its clock was read. It is well
	// under store.RemovalSettles, after which the opposite may be sent.
	mergeDeadline = 5 * time.Minute
)

var (
	// ErrMergeUnconfirmed means nobody knows yet what D1 did. The upkeep finds out.
	ErrMergeUnconfirmed = errors.New("D1 did not confirm the merge")
	// ErrMergeStuck means D1 holds something no plan expects, so a person has to look.
	ErrMergeStuck = errors.New("a member merge stopped half way")
)

// MergeRefused means nothing was sent to D1.
type MergeRefused struct {
	// Reason is for the officer. It may hold a member's ID, so it isn't in Error().
	Reason string
	// Columns are what the merge changed and somebody has edited since, when that is why.
	Columns []string
}

func (e *MergeRefused) Error() string { return "the merge can't be made" }

func refusef(format string, args ...any) error {
	return &MergeRefused{Reason: fmt.Sprintf(format, args...)}
}

// MergeNotMade means D1 holds what it held before. Refusal is what D1 said, nil when it only
// found that something had changed.
type MergeNotMade struct{ Refusal error }

func (e *MergeNotMade) Error() string { return "D1 did not make the merge" }
func (e *MergeNotMade) Unwrap() error { return e.Refusal }

// MergeRequest is a merge an officer asked for. The caller has checked that they may, and whose the
// chosen addresses are.
type MergeRequest struct {
	KeptID, ExtraID string
	// Changes are the chosen values of the kept record, by D1 column: text, or nil for none.
	Changes map[string]any
	By      string
	// Local is what the merge will change in the dashboard; its version is filled in.
	Local store.MergeLocal
}

// mergeColumns can be chosen in a merge; true means it can't be empty.
var mergeColumns = map[string]bool{
	"first_name": true, "last_name": true, "join_date": true, "preferred_name": false, "uw_email": false, "cs_email": false,
	"personal_email": false, "major": false, "grad_year": false, "campus": false, "pronouns": false,
}

func (r MergeRequest) check() error {
	if r.KeptID == "" || r.ExtraID == "" || r.KeptID == r.ExtraID {
		return refusef("Choose two different records.")
	}
	for name, value := range r.Changes {
		required, ok := mergeColumns[name]
		if !ok {
			return refusef("“%s” can't be chosen in a merge.", name)
		}
		text, isText := value.(string)
		if value != nil && !isText || required && strings.TrimSpace(text) == "" {
			return refusef("“%s” needs a value.", name)
		}
	}
	return nil
}

func (s *Service) nowMs() int64 {
	if s.Now == nil {
		return time.Now().UnixMilli()
	}
	return s.Now().UnixMilli()
}

// Merge makes one record of two in D1. The caller holds the lock and doesn't cancel ctx when the
// officer leaves. The errors are *MergeRefused, *MergeNotMade, ErrMergeUnconfirmed, ErrMergeStuck,
// or one of the dashboard's own database.
func (s *Service) Merge(ctx context.Context, r MergeRequest) (id string, err error) {
	if err := r.check(); err != nil {
		return "", err
	}
	d1ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
	defer cancel()
	if err := s.mergeable(ctx, "", r.KeptID, r.ExtraID); err != nil {
		return "", err
	}
	plan, err := s.planMerge(d1ctx, r)
	if err != nil {
		return "", err
	}
	now := s.nowMs()
	r.Local.Version = store.MergeLocalVersion
	m := store.MemberMerge{
		ID: auth.UUID(), KeptID: r.KeptID, ExtraID: r.ExtraID, State: store.MergeMerging, StartedAt: now, StartedBy: &r.By,
		UndoUntil: now + mergeUndoWindow.Milliseconds(), Plan: plan, Local: r.Local, SentAt: &now,
	}
	if err := s.DB.WriteDurable(ctx, func(q *store.Queries) error {
		if err := q.InsertMemberMerge(ctx, m); err != nil {
			return err
		}
		return s.auditMerge(ctx, q, m, &r.By, "member.merge_requested", nil)
	}); err != nil {
		return "", err
	}
	return m.ID, s.drive(ctx, d1ctx, m, &r.By, true)
}

// UndoMerge puts both records back as they were, except for what changed since. The caller and the
// errors are those of Merge.
func (s *Service) UndoMerge(ctx context.Context, id, by string) error {
	all, err := s.DB.Read().MemberMerges(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(m store.MemberMerge) bool { return m.ID == id })
	if i < 0 {
		return store.ErrNotFound
	}
	m := all[i]
	switch {
	case !m.Settled():
		return refusef("The merge or its undo isn't finished yet.")
	case m.UndoUntil <= s.nowMs():
		return refusef("The 30 days to undo this merge are over.")
	}
	if err := s.mergeable(ctx, m.ID, m.KeptID, m.ExtraID); err != nil {
		return err
	}
	d1ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
	defer cancel()
	undo, err := s.planUndo(d1ctx, m)
	if err != nil {
		return err
	}
	now := s.nowMs()
	m.State, m.Undo, m.SentAt = store.MergeUndoing, &undo, &now
	if err := s.DB.WriteDurable(ctx, func(q *store.Queries) error {
		if err := q.UpdateMemberMerge(ctx, m); err != nil {
			return err
		}
		return s.auditMerge(ctx, q, m, &by, "member.merge_undo_requested", nil)
	}); err != nil {
		return err
	}
	return s.drive(ctx, d1ctx, m, &by, true)
}

// mergeable refuses while something else about either member is unsettled, or a private copy would
// need the extra record to come back. except is the merge that is being undone.
func (s *Service) mergeable(ctx context.Context, except, keptID, extraID string) error {
	q := s.DB.Read()
	merges, err := q.MemberMerges(ctx)
	if err != nil {
		return err
	}
	copies := []cloudflare.MemberRecord{}
	for _, m := range merges {
		if m.ID == except {
			continue
		}
		if m.Names(keptID) || m.Names(extraID) {
			return refusef("One of these records is part of another merge that can still be undone or isn't finished.")
		}
		copies = append(copies, cloudflare.MemberRecord{Person: m.Plan.First().Extra, Self: m.Plan.Self})
	}
	statuses, err := q.RemovedMembers(ctx)
	if err != nil {
		return err
	}
	for _, st := range statuses {
		if st.State == store.MemberExpired {
			continue
		}
		if st.PersonID == keptID || st.PersonID == extraID {
			return refusef("One of these members is removed, or their removal or its undo isn't settled yet.")
		}
		var rec cloudflare.MemberRecord
		if err := json.Unmarshal([]byte(st.Snapshot), &rec); err != nil {
			return err
		}
		copies = append(copies, rec)
	}
	if except == "" {
		for _, rec := range copies {
			if column, err := rec.PointsAt(extraID); err != nil {
				return err
			} else if column != "" {
				return refusef("The saved copy of another member points at the record that would go (“%s”), and could never be put back without it.", column)
			}
		}
	}
	for _, id := range []string{keptID, extraID} {
		lost, err := q.LostUndo(ctx, id, s.nowMs()-store.RemovalSettles.Milliseconds())
		if err != nil {
			return err
		}
		if lost != nil {
			return refusef("Cloudflare never answered a recent Undo of one of these members and could still make it. Try again in 15 minutes.")
		}
	}
	return nil
}

func unread(err error) error {
	reason := "The membership database could not be read, so nothing was changed."
	var re *cloudflare.RejectedError
	if errors.As(err, &re) && re.Detail != "" {
		reason += " Cloudflare said: " + re.Detail
	}
	return &MergeRefused{Reason: reason}
}

// planMerge reads D1 and plans the merge, or refuses what it couldn't undo. It writes nothing.
func (s *Service) planMerge(ctx context.Context, r MergeRequest) (cloudflare.MergePlan, error) {
	var none cloudflare.MergePlan
	structure, err := s.Client.MergeStructure(ctx)
	if err != nil {
		return none, unread(err)
	}
	if structure.Blocked != "" {
		return none, refusef("Nothing was changed. %s", structure.Blocked)
	}
	now, err := s.Client.ReadMerge(ctx, r.KeptID, r.ExtraID)
	if err != nil {
		return none, unread(err)
	}
	if now.Kept == nil || now.Extra == nil {
		return none, refusef("The membership database no longer has one of these records. Run a sync.")
	}
	linked, err := s.Client.ReadLinked(ctx, r.ExtraID, structure.Linked)
	if err != nil {
		return none, unread(err)
	}
	if len(linked) > 0 {
		return none, refusef("The record that would go has rows in the table “%s”, which a merge can't move.", linked[0].Table)
	}
	for _, column := range structure.Self {
		_, others, err := s.Client.PointingAt(ctx, r.ExtraID, []string{column})
		if err != nil {
			return none, unread(err)
		}
		// The kept record may name the extra one: that is what the merge settles.
		others = slices.DeleteFunc(others, func(p cloudflare.Person) bool { return p.ID == r.KeptID })
		if len(others) > 0 {
			return none, refusef("Another record (ID %s) points at the one that would go (“%s”). Merge or change that one first.", others[0].ID, column)
		}
	}
	plan, err := cloudflare.PlanMerge(r.KeptID, r.ExtraID, now, structure, r.Changes)
	if err != nil {
		return none, refusef("These records can't be merged: %s.", err)
	}
	blocker, err := s.Client.MergeBlocker(ctx, plan)
	if err != nil {
		return none, unread(err)
	}
	if blocker != "" {
		return none, refusef("These records can't be merged, because Undo would not work: %s.", blocker)
	}
	plan.Sharers, err = s.sharers(ctx, plan)
	return plan, err
}

// planUndo reads D1 and plans the undo, or refuses what would overwrite something newer.
func (s *Service) planUndo(ctx context.Context, m store.MemberMerge) (cloudflare.MergePlan, error) {
	var none cloudflare.MergePlan
	structure, err := s.Client.MergeStructure(ctx)
	if err != nil {
		return none, unread(err)
	}
	if structure.Blocked != "" {
		return none, refusef("Nothing was changed. %s", structure.Blocked)
	}
	now, err := s.Client.ReadMerge(ctx, m.KeptID, m.ExtraID)
	if err != nil {
		return none, unread(err)
	}
	if now.Kept == nil {
		return none, refusef("The membership database no longer has the kept record.")
	}
	if now.Extra != nil {
		return none, refusef("Someone has registered under the other record's ID since. Undo never overwrites that.")
	}
	undo, conflicts, err := m.Plan.PlanUndo(now, structure)
	if err != nil {
		return none, err
	}
	if len(conflicts) > 0 {
		return none, &MergeRefused{Reason: "Details that the merge changed were edited since. Undo never overwrites that.", Columns: conflicts}
	}
	column, gone, err := s.Client.GoneParent(ctx, cloudflare.MemberRecord{Person: m.Plan.First().Extra, Self: m.Plan.Self})
	if err != nil {
		return none, unread(err)
	}
	if gone != "" {
		return none, refusef("The other record points at one that is no longer there (“%s”, ID %s), so it can't come back.", column, gone)
	}
	holders, err := s.sharers(ctx, undo)
	if err != nil {
		return none, err
	}
	for _, id := range holders {
		if !slices.Contains(undo.Sharers, id) {
			return none, refusef("Another record (ID %s) has one of their UW addresses now.", id)
		}
	}
	return undo, nil
}

// sharers are the other members with one of the plan's UW addresses.
func (s *Service) sharers(ctx context.Context, plan cloudflare.MergePlan) ([]string, error) {
	addresses, err := plan.UWAddresses()
	if err != nil {
		return nil, err
	}
	people, err := s.Client.PeopleWithEmails(ctx, plan.KeptID, addresses)
	if err != nil {
		return nil, unread(err)
	}
	out := []string{}
	for _, p := range people {
		if p.ID != plan.ExtraID && p.UWEmail != nil && slices.Contains(addresses, strings.ToLower(strings.TrimSpace(*p.UWEmail))) {
			out = append(out, p.ID)
		}
	}
	return out, nil
}

// drive brings D1 to one end of the merge's plan, or its undo's, and settles it. begin says that
// nothing was ever sent: then D1 has to be where the plan starts, and the first attempt is made.
// Otherwise it finishes what D1 has begun, or takes it back when D1 won't have the rest.
func (s *Service) drive(ctx, d1ctx context.Context, m store.MemberMerge, actor *string, begin bool) error {
	plan := m.Plan
	if m.Undo != nil {
		plan = *m.Undo
	}
	end := len(plan.States) - 1
	towards := []int{end, 0}
	if begin {
		towards = []int{end, end, 0}
	}
	var refusal error
	for try := 0; ; try++ {
		now, err := s.Client.ReadMerge(d1ctx, m.KeptID, m.ExtraID)
		if err != nil {
			return s.unconfirmed(ctx, m, actor, begin)
		}
		at, err := plan.At(now)
		if err != nil {
			return err
		}
		starting := begin && try == 0
		switch {
		case starting && at != 0, !starting && at == 0:
			return s.settle(ctx, m, actor, false, refusal)
		case at == end:
			return s.settle(ctx, m, actor, true, nil)
		case at < 0:
			return s.stuck(ctx, m, actor, "D1 holds something that no step of it leaves behind")
		case try == len(towards):
			return s.stuck(ctx, m, actor, fmt.Sprintf("D1 won't go on from step %d of %d, or back", at, end))
		}
		statements, err := plan.Statements(at, towards[try], now.Clock+int64(mergeDeadline/time.Second))
		if err != nil {
			return err
		}
		sent := s.nowMs()
		m.SentAt = &sent
		if err := s.DB.WriteDurable(ctx, func(q *store.Queries) error { return q.UpdateMemberMerge(ctx, m) }); err != nil {
			return err
		}
		if _, err := s.Client.Batch(d1ctx, statements); errors.Is(err, cloudflare.ErrRejected) {
			refusal = err
		} else if err != nil {
			return s.unconfirmed(ctx, m, actor, begin)
		}
	}
}

// settle records that D1 holds the end of the plan (done) or its start.
func (s *Service) settle(ctx context.Context, m store.MemberMerge, actor *string, done bool, refusal error) error {
	undo := m.State == store.MergeUndoing
	action := "member.merged"
	switch {
	case undo && done:
		action = "member.merge_undone"
	case undo:
		action = "member.merge_undo_failed"
	case !done:
		action = "member.merge_failed"
	}
	plan := m.Plan
	if undo {
		plan = *m.Undo
	}
	about := map[string]any{}
	if done {
		about["submissionsMoved"] = max(len(plan.First().ExtraOwns), len(plan.Last().ExtraOwns))
	}
	m.Undo, m.SentAt, m.Problem = nil, nil, nil
	err := s.finish(ctx, func(ctx context.Context, q *store.Queries) error {
		var err error
		if done == undo { // both records are there again, or still
			err = q.DeleteMemberMerge(ctx, m.ID)
		} else {
			m.State = store.MergeMerged
			err = q.UpdateMemberMerge(ctx, m)
		}
		if err != nil {
			return err
		}
		return s.auditMerge(ctx, q, m, actor, action, about)
	})
	if err == nil && !done {
		return &MergeNotMade{Refusal: refusal}
	}
	return err
}

// unconfirmed leaves it for later. The log says so for the officer's own try, not for each look after.
func (s *Service) unconfirmed(ctx context.Context, m store.MemberMerge, actor *string, begin bool) error {
	if !begin {
		return ErrMergeUnconfirmed
	}
	action := "member.merge_unconfirmed"
	if m.State == store.MergeUndoing {
		action = "member.merge_undo_unconfirmed"
	}
	err := s.finish(ctx, func(ctx context.Context, q *store.Queries) error {
		return s.auditMerge(ctx, q, m, actor, action, nil)
	})
	return errors.Join(ErrMergeUnconfirmed, err)
}

// stuck keeps everything and says why a person has to look; the log says so once.
func (s *Service) stuck(ctx context.Context, m store.MemberMerge, actor *string, problem string) error {
	first := m.Problem == nil
	m.Problem = &problem
	err := s.finish(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.UpdateMemberMerge(ctx, m); err != nil || !first {
			return err
		}
		return s.auditMerge(ctx, q, m, actor, "member.merge_unfinished", nil)
	})
	return errors.Join(ErrMergeStuck, err)
}

// finish is a local write with its own time, however long D1 took.
func (s *Service) finish(ctx context.Context, fn func(ctx context.Context, q *store.Queries) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return s.DB.Write(ctx, func(q *store.Queries) error { return fn(ctx, q) })
}

// auditMerge logs IDs, counts and the outcome, never a value of either record.
func (s *Service) auditMerge(ctx context.Context, q *store.Queries, m store.MemberMerge, actor *string, action string, about map[string]any) error {
	after := map[string]any{"operation": m.ID, "kept": m.KeptID, "extra": m.ExtraID}
	for k, v := range about {
		after[k] = v
	}
	return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), ActorUserID: actor, Action: action, EntityType: "member", EntityID: &m.KeptID, AfterJSON: jsonText(after), CreatedAt: store.Ms(s.nowMs())})
}

// SettleMerges finishes the merges and undos whose last attempt can't run any more. Call it every
// few minutes: it does nothing while there is nothing to settle. One that is stuck is left to the
// daily sync, which looks again.
func (s *Service) SettleMerges(ctx context.Context) error {
	if !s.Client.D1Connected() {
		return nil
	}
	merges, err := s.DB.Read().UnsettledMerges(ctx)
	if err != nil {
		return err
	}
	now := s.nowMs()
	if !slices.ContainsFunc(merges, func(m store.MemberMerge) bool { return m.Problem == nil && !m.Waiting(now) }) {
		return nil
	}
	if !s.Lock() {
		return ErrBusy
	}
	defer s.Unlock()
	return s.settleMerges(ctx)
}

// settleMerges looks at every unsettled merge that nothing sent can still change. The caller holds
// the lock.
func (s *Service) settleMerges(ctx context.Context) error {
	merges, err := s.DB.Read().UnsettledMerges(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, m := range merges {
		if m.Waiting(s.nowMs()) {
			continue
		}
		d1ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
		err := s.drive(ctx, d1ctx, m, nil, false)
		cancel()
		var not *MergeNotMade
		if err != nil && !errors.As(err, &not) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
