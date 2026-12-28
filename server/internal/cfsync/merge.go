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

// Merging two member records in D1, and undoing it. api/member_merging.go calls both.
//
// cloudflare.MergePlan has the statements and why they can't run at the wrong moment. The rules here:
//   - The plan is on disk before D1 is called, and every attempt is, before it is sent.
//   - Only reading D1 back decides. A count of changed rows, or an OK, never does.
//   - While an attempt has no answer, nothing more is sent and nothing is decided until D1's own
//     clock is past its deadline. The dashboard's clock says nothing about that. Until the merge is
//     settled neither member can be changed here (api.mergeSettled).
//   - A refusal isn't final: Cloudflare could still run what it refused. It may go on or be taken
//     back at once, as a statement only fits the state it was made for. But the start, which an old
//     statement fits, is only believed after the deadline. So is the end of a merge after a refusal:
//     an undo would make it that start again.
//   - The private copy goes only when D1 is shown to hold both original records and their forms.
//   - One server is the supported setup. Should two run, the row's revision lets only one go on.
//   - What Cloudflare or a failed statement says can hold a member's data. It stays in here: the
//     errors and reasons that leave are fixed texts.

const (
	mergeUndoWindow = 30 * 24 * time.Hour
	// mergeTimeout bounds one merge's calls to D1, under the server's 60-second limit.
	mergeTimeout = 40 * time.Second
	// mergeDeadline is how long D1 may still run a statement after its clock was read. mergeMargin
	// is added before the dashboard goes on. This assumes that D1's clock never goes back by more
	// than that, say when D1 moves to another machine: after a larger jump, an old statement could
	// match again.
	mergeDeadline = 5 * time.Minute
	mergeMargin   = time.Minute
	// mergeTries is how many recovery looks in a row may stay without a decision before a person is
	// asked. It counts looks, not time: the officer's own try isn't one, the upkeep makes one every
	// five minutes, and each sync makes one too. The looks go on after that.
	mergeTries = 12
	// settleShare is how long one look at the unsettled merges may take, or a third of the time that
	// is left, so that a sync still gets to the members. The next look goes on from there.
	settleShare = 90 * time.Second
)

var (
	// ErrMergeUnconfirmed means nobody knows yet what D1 did. The upkeep finds out.
	ErrMergeUnconfirmed = errors.New("D1 did not confirm the merge")
	// ErrMergeRefusedByD1 is an ErrMergeUnconfirmed too: D1 refused and has what it had, but a refusal
	// isn't final.
	ErrMergeRefusedByD1 = errors.New("D1 refused the merge")
	// ErrMergeCheckedByD1 is an ErrMergeRefusedByD1 because of a rule or a check in D1 itself.
	ErrMergeCheckedByD1 = errors.New("a check in D1 refused the merge")
	// ErrMergeStuck means D1 holds something no plan expects, so a person has to look.
	ErrMergeStuck = errors.New("a member merge stopped half way")
)

// MergeRefused means nothing was sent to D1.
type MergeRefused struct {
	// Reason is for the officer: a fixed text.
	Reason string
	// Columns are what the merge changed and somebody has edited since, when that is why.
	Columns []string
	// Was is the kept record as the merge left it, when putting Columns back would make the undo
	// possible. It holds private data.
	Was json.RawMessage
	// PersonID is another record that is in the way, for an officer who may see it.
	PersonID string
	// AlumMark: the reason tells that there is a potential alum mark, which only an admin may learn.
	AlumMark bool
}

func (e *MergeRefused) Error() string { return "the merge can't be made" }

func refuse(reason string) error { return &MergeRefused{Reason: reason} }

// MergeNotMade means D1 holds what it held before, and nothing that was sent can still run.
type MergeNotMade struct{}

func (e *MergeNotMade) Error() string { return "D1 did not make the merge" }

// MergeRequest is a merge an officer asked for. The caller has checked that they may, and whose the
// chosen addresses are.
type MergeRequest struct {
	KeptID, ExtraID string
	// Changes are the chosen values of the kept record, by D1 column: text, or nil for none.
	Changes map[string]any
	By      string
	// Agreed looks at what exactly will be done, in the transaction that saves the merge and before
	// it is saved. Its error ends the merge, and Merge returns it as it is. nil agrees to anything.
	Agreed func(q *store.Queries, plan cloudflare.MergePlan, local store.MergeLocal) error
}

// UndoRequest is an undo that an officer confirmed.
type UndoRequest struct {
	ID, By string
	// Agreed is as in MergeRequest.
	Agreed func(q *store.Queries, now UndoOutcome) error
}

// UndoOutcome is what an undo makes of the two members. It holds private data.
type UndoOutcome struct {
	Kept, Extra cloudflare.Person
	Back        store.MergeReturn
	// Rows are the extra member's in linked tables.
	Rows []cloudflare.LinkedRows
	// Stays is what it can't put back as it was.
	Stays []store.MergeStay
}

// mergeColumns can be chosen in a merge; true means it can't be empty.
var mergeColumns = map[string]bool{
	"first_name": true, "last_name": true, "join_date": true, "preferred_name": false, "uw_email": false, "cs_email": false,
	"personal_email": false, "major": false, "grad_year": false, "campus": false, "pronouns": false,
}

func (r MergeRequest) check() error {
	if r.KeptID == "" || r.ExtraID == "" || r.KeptID == r.ExtraID {
		return refuse("Choose two different records.")
	}
	for name, value := range r.Changes {
		required, ok := mergeColumns[name]
		if !ok {
			return &MergeRefused{Reason: "One of these details can't be chosen in a merge.", Columns: []string{name}}
		}
		text, isText := value.(string)
		if value != nil && !isText || required && strings.TrimSpace(text) == "" {
			return &MergeRefused{Reason: "A detail that every record needs has no value.", Columns: []string{name}}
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
// that of Agreed, or one of the dashboard's own database.
func (s *Service) Merge(ctx context.Context, r MergeRequest) (id string, err error) {
	if err := r.check(); err != nil {
		return "", err
	}
	d1ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
	defer cancel()
	if err := s.mergeable(ctx, s.DB.Read(), "", r.KeptID, r.ExtraID); err != nil {
		return "", err
	}
	plan, err := s.planMerge(d1ctx, r)
	if err != nil {
		return "", err
	}
	now := s.nowMs()
	m := store.MemberMerge{
		ID: auth.UUID(), KeptID: r.KeptID, ExtraID: r.ExtraID, State: store.MergeMerging, StartedAt: now, StartedBy: &r.By,
		UndoUntil: now + mergeUndoWindow.Milliseconds(), Plan: plan,
	}
	if err := s.DB.WriteDurable(ctx, func(q *store.Queries) error {
		// Again: another process may have begun one since.
		if err := s.mergeable(ctx, q, "", r.KeptID, r.ExtraID); err != nil {
			return err
		}
		if m.Local, err = tryMove(ctx, q, m); err != nil {
			return err
		}
		if r.Agreed != nil {
			if err := r.Agreed(q, m.Plan, m.Local); err != nil {
				return err
			}
		}
		if err := q.InsertMemberMerge(ctx, m); err != nil {
			return err
		}
		return s.auditMerge(ctx, q, m, &r.By, "member.merge_requested", nil)
	}); err != nil {
		return "", err
	}
	return m.ID, s.drive(ctx, d1ctx, m, &r.By, true)
}

// PreviewUndo is what an undo would do now, for the officer to see before they confirm it. It
// changes nothing, and refuses what UndoMerge refuses. The caller holds the lock.
func (s *Service) PreviewUndo(ctx context.Context, id string) (out UndoOutcome, err error) {
	d1ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
	defer cancel()
	m, undo, err := s.undoable(ctx, d1ctx, id)
	if err != nil {
		return out, err
	}
	err = s.DB.Write(ctx, func(q *store.Queries) (err error) {
		out, err = tryBack(ctx, q, m, undo)
		return err
	})
	return out, err
}

// undoable finds a merge that can be undone, and plans that.
func (s *Service) undoable(ctx, d1ctx context.Context, id string) (m store.MemberMerge, undo cloudflare.MergePlan, err error) {
	all, err := s.DB.Read().MemberMerges(ctx)
	if err != nil {
		return m, undo, err
	}
	i := slices.IndexFunc(all, func(m store.MemberMerge) bool { return m.ID == id })
	if i < 0 {
		return m, undo, store.ErrNotFound
	}
	m = all[i]
	switch {
	case !m.Settled():
		return m, undo, refuse("The merge or its undo isn't finished yet.")
	case m.UndoUntil <= s.nowMs():
		return m, undo, refuse("The 30 days to undo this merge are over.")
	}
	if err := s.mergeable(ctx, s.DB.Read(), m.ID, m.KeptID, m.ExtraID); err != nil {
		return m, undo, err
	}
	undo, err = s.planUndo(d1ctx, m)
	return m, undo, err
}

// UndoMerge puts both records back as they were, except for what changed since. The caller and the
// errors are those of Merge.
func (s *Service) UndoMerge(ctx context.Context, r UndoRequest) error {
	d1ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
	defer cancel()
	m, undo, err := s.undoable(ctx, d1ctx, r.ID)
	if err != nil {
		return err
	}
	m.State, m.Undo = store.MergeUndoing, &undo
	err = s.DB.WriteDurable(ctx, func(q *store.Queries) error {
		if err := s.mergeable(ctx, q, m.ID, m.KeptID, m.ExtraID); err != nil {
			return err
		}
		now, err := tryBack(ctx, q, m, undo)
		if err != nil {
			return err
		}
		if r.Agreed != nil {
			if err := r.Agreed(q, now); err != nil {
				return err
			}
		}
		if err := q.UpdateMemberMerge(ctx, &m); err != nil {
			return err
		}
		return s.auditMerge(ctx, q, m, &r.By, "member.merge_undo_requested", nil)
	})
	if errors.Is(err, store.ErrMergeTaken) {
		return refuse("The merge has just been changed by somebody else. Look at it again.")
	}
	if err != nil {
		return err
	}
	return s.drive(ctx, d1ctx, m, &r.By, true)
}

// mergeable refuses while something else about either member is unsettled, or a private copy would
// need the extra record to come back. except is the merge that is being undone.
func (s *Service) mergeable(ctx context.Context, q *store.Queries, except, keptID, extraID string) error {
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
			return refuse("One of these records is part of another merge that can still be undone or isn't finished. The next merge of the same member has to wait until those 30 days are over.")
		}
		copies = append(copies, cloudflare.MemberRecord{Person: m.Plan.First().Extra, Self: m.Plan.Self})
	}
	statuses, err := q.RemovedMembers(ctx)
	if err != nil {
		return err
	}
	for _, st := range statuses {
		if st.State == store.MemberExpired {
			if except == "" && (st.PersonID == keptID || st.PersonID == extraID) {
				return refuse("One of these records has a history that a merge can't take along yet, so they can't be merged.")
			}
			continue
		}
		if st.PersonID == keptID || st.PersonID == extraID {
			return refuse("One of these members is removed, or their removal or its undo isn't settled yet.")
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
				return &MergeRefused{Reason: "The saved copy of another member points at the record that would go, and could never be put back without it.", Columns: []string{column}}
			}
		}
	}
	for _, id := range []string{keptID, extraID} {
		lost, err := q.LostUndo(ctx, id, s.nowMs()-store.RemovalSettles.Milliseconds())
		if err != nil {
			return err
		}
		if lost != nil {
			return refuse("Cloudflare never answered a recent Undo of one of these members and could still make it. Try again in 15 minutes.")
		}
	}
	return nil
}

const mergeUnread = "The membership database could not be read, so nothing was changed."

// mergeStructure reads D1's structure, or refuses one that merging can't follow. What is in the way
// names only tables and triggers, so the officer reads it too.
func (s *Service) mergeStructure(ctx context.Context) (cloudflare.Structure, error) {
	structure, err := s.Client.MergeStructure(ctx)
	if err != nil {
		return structure, refuse(mergeUnread)
	}
	if structure.Blocked != "" {
		s.logger().Warn("the membership database's structure stands in the way of a merge", "why", structure.Blocked)
		return structure, refuse("These two can't be merged or separated now, and nothing was changed. " + structure.Blocked)
	}
	return structure, nil
}

// movable refuses when the rows that a merge moves are in a table that doesn't let them.
func movable(plan cloudflare.MergePlan, structure cloudflare.Structure) error {
	for _, l := range plan.Rows {
		if why := structure.Fixed[l.Table]; why != "" {
			return refuse("The record that goes has rows in the table “" + l.Table + "” of the membership database, " + why + ". Nothing was changed. Whoever runs the membership site has to change that first.")
		}
	}
	return nil
}

// discordChanged: a Discord account that a merge moved is no longer the kept member's as it was.
func discordChanged(plan cloudflare.MergePlan, now cloudflare.MergeView) bool {
	moved, err1 := cloudflare.MemberRecord{Linked: plan.Rows}.Discord()
	live, err2 := cloudflare.MemberRecord{Linked: now.Linked}.Discord()
	return err1 == nil && err2 == nil && slices.ContainsFunc(moved, func(a cloudflare.DiscordAccount) bool {
		a.PersonID = plan.KeptID
		return !slices.Contains(live, a)
	})
}

// unplanned says why there is no plan, without the error's own words.
func unplanned(err error) error {
	var edited *cloudflare.EditedError
	switch {
	case errors.As(err, &edited):
		return &MergeRefused{Reason: "The kept record was edited since the merge, so the dashboard can't be sure that it is still the same person.", Columns: edited.Columns}
	case errors.Is(err, cloudflare.ErrStructureChanged):
		return refuse("The membership database's structure has changed. Nothing was changed.")
	case errors.Is(err, cloudflare.ErrNotTheOriginal):
		return refuse("The kept record's name or join date was changed since the merge (without a sign-up form of its own, any other detail counts too), or a form or a linked row that has to go back is gone, changed or used for somebody else. The dashboard can't be sure these are still the same, so it changes nothing.")
	}
	return refuse("These records hold something that merging can't write back.")
}

// planMerge reads D1 and plans the merge, or refuses what it couldn't undo. It writes nothing.
func (s *Service) planMerge(ctx context.Context, r MergeRequest) (cloudflare.MergePlan, error) {
	var none cloudflare.MergePlan
	structure, err := s.mergeStructure(ctx)
	if err != nil {
		return none, err
	}
	now, err := s.Client.ReadMerge(ctx, r.KeptID, r.ExtraID, structure.Linked...)
	if err != nil {
		return none, refuse(mergeUnread)
	}
	if now.Kept == nil || now.Extra == nil {
		return none, refuse("The membership database no longer has one of these records. Run a sync.")
	}
	for _, column := range structure.Self {
		_, others, err := s.Client.PointingAt(ctx, r.ExtraID, []string{column})
		if err != nil {
			return none, refuse(mergeUnread)
		}
		// The kept record may name the extra one: that is what the merge settles.
		others = slices.DeleteFunc(others, func(p cloudflare.Person) bool { return p.ID == r.KeptID })
		if len(others) > 0 {
			return none, &MergeRefused{Reason: "Another record points at the one that would go. Merge or change that one first. After a merge, the next one of the same member has to wait until its 30 days are over.", Columns: []string{column}, PersonID: others[0].ID}
		}
	}
	plan, err := cloudflare.PlanMerge(r.KeptID, r.ExtraID, now, structure, r.Changes)
	if err != nil {
		return none, unplanned(err)
	}
	if err := movable(plan, structure); err != nil {
		return none, err
	}
	if plan.Held, err = s.held(ctx, plan); err != nil {
		return none, err
	}
	if !plan.FormsFit() {
		return none, refuse("The sign-up forms of these two are so large together that a few more could make the undo impossible, so the dashboard doesn't merge them.")
	}
	return plan, s.feasible(ctx, plan)
}

// planUndo reads D1 and plans the undo, or refuses what would overwrite something newer.
func (s *Service) planUndo(ctx context.Context, m store.MemberMerge) (cloudflare.MergePlan, error) {
	var none cloudflare.MergePlan
	structure, err := s.mergeStructure(ctx)
	if err != nil {
		return none, err
	}
	if err := movable(m.Plan, structure); err != nil {
		return none, err
	}
	now, err := s.Client.ReadMerge(ctx, m.KeptID, m.ExtraID, structure.Linked...)
	if err != nil {
		return none, refuse(mergeUnread)
	}
	if now.Kept == nil {
		return none, refuse("The membership database no longer has the kept record.")
	}
	// Another join date is another registration, unless the merge changed it: PlanUndo compares that.
	live, err1 := personOf(now.Kept)
	merged, err2 := personOf(m.Plan.Last().Kept)
	was, err3 := personOf(m.Plan.First().Kept)
	if err := errors.Join(err1, err2, err3); err != nil {
		return none, unplanned(err)
	}
	if live.JoinDate != merged.JoinDate && merged.JoinDate == was.JoinDate {
		return none, refuse("Someone has registered under the kept record's ID since. Undo never overwrites that.")
	}
	if now.Extra != nil {
		return none, refuse("Someone has registered under the other record's ID since. Undo never overwrites that.")
	}
	undo, conflicts, err := m.Plan.PlanUndo(now, structure)
	if err == nil {
		used, unread := s.Client.FormIDsUsed(ctx, m.Plan)
		if unread != nil {
			return none, refuse(mergeUnread)
		} else if used {
			err = cloudflare.ErrNotTheOriginal
		}
	}
	if errors.Is(err, cloudflare.ErrNotTheOriginal) && discordChanged(m.Plan, now) {
		return none, refuse("The Discord account that came with the other record was replaced, renamed or taken off in the membership database since the merge, usually by the Discord bot. Undo gives back only what is still as it was, so these two can't be separated while that is so. Nothing was changed.")
	}
	if err != nil {
		err = unplanned(err)
	} else if len(conflicts) > 0 {
		err = &MergeRefused{Reason: "Details that the merge changed were edited since. Undo never overwrites that.", Columns: conflicts}
	}
	if err != nil {
		if r, ok := errors.AsType[*MergeRefused](err); ok && len(r.Columns) > 0 && !slices.Contains(r.Columns, "join_date") {
			r.Was = m.Plan.Last().Kept
		}
		return none, err
	}
	column, gone, err := s.Client.GoneParent(ctx, cloudflare.MemberRecord{Person: m.Plan.First().Extra, Self: m.Plan.Self})
	if err != nil {
		return none, refuse(mergeUnread)
	}
	if gone != "" {
		return none, &MergeRefused{Reason: "The other record points at one that is no longer there, so it can't come back.", Columns: []string{column}, PersonID: gone}
	}
	// Only those who had one of the merge's addresses then may have it now. An address that the
	// kept member got since isn't touched, whoever shares it.
	if undo.Held, err = s.held(ctx, undo); err != nil {
		return none, err
	}
	before, err := m.Plan.UWAddresses()
	if err != nil {
		return none, unplanned(err)
	}
	for _, h := range undo.Held {
		if !slices.Contains(before, h.Address) {
			continue
		}
		i := slices.IndexFunc(m.Plan.Held, func(o cloudflare.HeldAddress) bool { return o.Address == h.Address })
		for _, id := range h.By {
			if i < 0 || !slices.Contains(m.Plan.Held[i].By, id) {
				return none, &MergeRefused{Reason: "Another record has one of their UW addresses now.", PersonID: id}
			}
		}
	}
	return undo, s.feasible(ctx, undo)
}

// feasible refuses a plan that D1 would never take, there or back.
func (s *Service) feasible(ctx context.Context, plan cloudflare.MergePlan) error {
	why, err := s.Client.Feasible(ctx, plan)
	if err != nil {
		return refuse(mergeUnread)
	}
	if why != "" {
		s.logger().Warn("two records stand in the way of their merge or its undo", "why", why)
		return refuse("These records are too large for Cloudflare to change in one go, or hold something that couldn't be written back. The dashboard's log says what.")
	}
	return nil
}

// held are the plan's UW addresses that other members have now.
func (s *Service) held(ctx context.Context, plan cloudflare.MergePlan) ([]cloudflare.HeldAddress, error) {
	addresses, err := plan.UWAddresses()
	if err != nil {
		return nil, unplanned(err)
	}
	people, err := s.Client.PeopleWithEmails(ctx, plan.KeptID, addresses)
	if err != nil {
		return nil, refuse(mergeUnread)
	}
	out := []cloudflare.HeldAddress{}
	for _, address := range addresses {
		h := cloudflare.HeldAddress{Address: address}
		for _, p := range people {
			if p.ID != plan.ExtraID && p.UWEmail != nil && strings.ToLower(strings.TrimSpace(*p.UWEmail)) == address {
				h.By = append(h.By, p.ID)
			}
		}
		if len(h.By) > 0 {
			out = append(out, h)
		}
	}
	return out, nil
}

// drive brings D1 to one end of the merge's plan, or its undo's, and settles it. begin makes the
// first attempt, when D1 is where the plan starts. Otherwise it finishes what D1 has begun, or takes
// it back when D1 won't have the rest. One that was never sent is dropped, whatever D1 holds.
func (s *Service) drive(ctx, d1ctx context.Context, m store.MemberMerge, actor *string, begin bool) error {
	plan := planOf(m)
	end := len(plan.States) - 1
	towards := []int{end, 0}
	if begin {
		towards = []int{end, end, 0}
	}
	refused, why := false, ErrMergeRefusedByD1
	for try := 0; ; try++ {
		unsent := m.ExpiresAt == nil
		now, err := s.Client.ReadPlan(d1ctx, plan)
		switch {
		case err == nil:
		case !errors.Is(err, cloudflare.ErrUnreadable):
			return s.unconfirmed(ctx, m, actor, begin)
		case unsent:
			return s.settle(ctx, m, now, actor, false)
		default:
			return s.stuck(ctx, m, actor, "Cloudflare holds more about these two than the dashboard can read, or something that isn't a member")
		}
		// An attempt from before, which nobody answered, may still run.
		if !begin && try == 0 && m.ExpiresAt != nil && now.Clock < *m.ExpiresAt+int64(mergeMargin/time.Second) {
			return s.unconfirmed(ctx, m, actor, false)
		}
		at, err := plan.At(now)
		if err != nil && !unsent {
			return s.stuck(ctx, m, actor, "Cloudflare holds rows that the dashboard can't read")
		}
		startable := begin && err == nil && at == 0 && now.Structure == plan.Structure
		switch {
		case !unsent && at == 0 && refused:
			return errors.Join(why, s.unconfirmed(ctx, m, actor, begin))
		case unsent && !startable, !unsent && at == 0:
			return s.settle(ctx, m, now, actor, false)
		case at == end && refused && m.State == store.MergeMerging:
			// Settled now, it could be undone now, and then what was refused could still run.
			return s.unconfirmed(ctx, m, actor, begin)
		case at == end:
			return s.settle(ctx, m, now, actor, true)
		case at < 0:
			return s.stuck(ctx, m, actor, "a record or a form was changed in Cloudflare or is gone, or it can't be told whose it is")
		case now.Structure != plan.Structure:
			return s.stuck(ctx, m, actor, "the structure of the membership database was changed")
		case try == len(towards):
			return s.stuck(ctx, m, actor, "Cloudflare took neither the next step nor the way back")
		}
		expires := now.Clock + int64(mergeDeadline/time.Second)
		statements, err := plan.Statements(at, towards[try], expires)
		if err != nil {
			return s.stuck(ctx, m, actor, "the dashboard couldn't write the next step")
		}
		m.ExpiresAt = &expires
		if err := s.DB.WriteDurable(ctx, func(q *store.Queries) error { return q.UpdateMemberMerge(ctx, &m) }); err != nil {
			return taken(err)
		}
		if _, err := s.Client.Batch(d1ctx, statements); errors.Is(err, cloudflare.ErrRejected) {
			refused = true
			if cloudflare.ByCheck(err) {
				why = errors.Join(ErrMergeCheckedByD1, ErrMergeRefusedByD1)
			}
		} else if err != nil {
			return s.unconfirmed(ctx, m, actor, begin)
		}
	}
}

// taken: when another process has gone on with a merge, this one doesn't know how it ends.
func taken(err error) error {
	if errors.Is(err, store.ErrMergeTaken) {
		return ErrMergeUnconfirmed
	}
	return err
}

// settle records that D1 holds the end of the plan (done) or its start. now is what D1 has. When a
// merge or undo is done, the dashboard's own rows move in the same transaction; when that fails
// nothing of it is kept, and it waits as it was.
func (s *Service) settle(ctx context.Context, m store.MemberMerge, now cloudflare.MergeView, actor *string, done bool) error {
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
		first, last := plan.First(), plan.Last()
		gone := max(len(first.Gone), len(last.Gone)) // or came back
		about["submissionsMoved"] = max(len(first.ExtraOwns), len(last.ExtraOwns)) - gone
		if gone > 0 {
			about[map[bool]string{false: "submissionsDeleted", true: "submissionsRestored"}[undo]] = gone
		}
		if n := plan.LinkedCount(); n > 0 {
			about["linkedMoved"] = n
		}
	}
	was := m
	m.Undo, m.ExpiresAt, m.Tries, m.Problem = nil, nil, 0, nil
	err := s.finish(ctx, func(ctx context.Context, q *store.Queries) error {
		var err error
		if done == undo { // both records are there again, or still
			if undo {
				stays, err := s.moveBackMade(ctx, q, m, now, actor)
				if err != nil {
					return err
				}
				about["stayed"] = len(stays)
			}
			err = q.DeleteMemberMerge(ctx, m)
		} else {
			m.State = store.MergeMerged
			if !undo {
				if m.Moved, err = moveLocal(ctx, q, m, now, s.nowMs()); err != nil {
					return err
				}
				about["changed"] = movedCounts(m.Moved)
			}
			err = q.UpdateMemberMerge(ctx, &m)
		}
		if err != nil {
			return err
		}
		return s.auditMerge(ctx, q, m, actor, action, about)
	})
	if err == nil && !done {
		return &MergeNotMade{}
	}
	if err != nil && done && !errors.Is(err, store.ErrMergeTaken) {
		return errors.Join(err, s.notMoved(ctx, was, actor, err))
	}
	return taken(err)
}

// unconfirmed leaves it for later, and asks for a person when that has been so for long. The log
// says it for the officer's own try and when a person is asked, not for each look.
func (s *Service) unconfirmed(ctx context.Context, m store.MemberMerge, actor *string, begin bool) error {
	return s.waits(ctx, m, actor, begin, fmt.Sprintf("Cloudflare gave no clear answer %d times in a row", mergeTries))
}

func (s *Service) waits(ctx context.Context, m store.MemberMerge, actor *string, begin bool, problem string) error {
	if !begin {
		m.Tries++
	}
	ask := m.Tries >= mergeTries && m.Problem == nil
	if ask {
		m.Problem = &problem
	}
	action := "member.merge_unfinished"
	switch {
	case begin && m.State == store.MergeUndoing:
		action = "member.merge_undo_unconfirmed"
	case begin:
		action = "member.merge_unconfirmed"
	}
	err := s.finish(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.UpdateMemberMerge(ctx, &m); err != nil || !begin && !ask {
			return err
		}
		return s.auditMerge(ctx, q, m, actor, action, nil)
	})
	if errors.Is(err, store.ErrMergeTaken) {
		err = nil
	}
	return errors.Join(ErrMergeUnconfirmed, err)
}

// stuck keeps everything and says why a person has to look; the log says so once.
func (s *Service) stuck(ctx context.Context, m store.MemberMerge, actor *string, problem string) error {
	first := m.Problem == nil
	m.Problem, m.Tries = &problem, 0
	err := s.finish(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.UpdateMemberMerge(ctx, &m); err != nil || !first {
			return err
		}
		return s.auditMerge(ctx, q, m, actor, "member.merge_unfinished", nil)
	})
	if errors.Is(err, store.ErrMergeTaken) {
		return ErrMergeUnconfirmed
	}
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

// SettleMerges finishes the merges and undos whose last attempt can't run any more, which only D1's
// clock says. Call it every few minutes: it does nothing while there is nothing to settle. One where
// D1 holds something unexpected is left to the daily sync, which looks again.
func (s *Service) SettleMerges(ctx context.Context) error {
	if !s.Client.D1Connected() {
		return nil
	}
	merges, err := s.DB.Read().UnsettledMerges(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(merges, func(m store.MemberMerge) bool { return m.Problem == nil || m.Tries > 0 }) {
		return nil
	}
	if !s.Lock() {
		return ErrBusy
	}
	defer s.Unlock()
	return s.settleMerges(ctx)
}

// settleMerges looks at the unsettled merges in turn, as many as fit. The caller holds the lock.
func (s *Service) settleMerges(ctx context.Context) error {
	merges, err := s.DB.Read().UnsettledMerges(ctx)
	if err != nil {
		return err
	}
	last := slices.IndexFunc(merges, func(m store.MemberMerge) bool { return m.ID == s.settleTurn })
	merges = slices.Concat(merges[last+1:], merges[:last+1])
	var failures []error
	share := settleShare
	if end, ok := ctx.Deadline(); ok {
		share = min(share, time.Until(end)/3)
	}
	shareCtx, cancel := context.WithTimeout(ctx, share)
	defer cancel()
	began := s.nowMs()
	for _, m := range merges {
		if shareCtx.Err() != nil || s.nowMs()-began >= share.Milliseconds() {
			break
		}
		s.settleTurn = m.ID
		d1ctx, cancel := context.WithTimeout(shareCtx, mergeTimeout)
		err := s.drive(ctx, d1ctx, m, nil, false)
		cancel()
		var not *MergeNotMade
		if err != nil && !errors.As(err, &not) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
