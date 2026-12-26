package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// The Cloudflare D1 half of Remove, Undo and Delete (member_admin.go has the rest).
//
// One rule: the saved copy is never dropped until D1 is shown to hold every row in it. "Shown"
// means D1 answered, and a read-back found each saved row by ID, with the saved values or ones the
// site wrote since (restoreToD1 says which rows may be newer). Whenever that is in doubt the copy
// stays and the officer is told the change is unconfirmed.

const (
	// With the read-back, the D1 calls of one action stay under the server's 60-second limit.
	memberD1Timeout       = 30 * time.Second
	memberReadBackTimeout = 10 * time.Second
	memberEmailsTimeout   = 5 * time.Second
)

var (
	// errD1Unread means D1 couldn't be read, so nothing was sent to it.
	errD1Unread = errors.New("D1 could not be read")
	// errD1Unconfirmed means nobody knows what D1 did, or will still do.
	errD1Unconfirmed = errors.New("D1 did not confirm the change")
	// errRegisteredAgain means D1 has a different record under a removed member's ID.
	errRegisteredAgain = errors.New("D1 has a different record under this ID")
)

// errInTheWay means D1 would refuse an Undo, so nothing was sent to it. It is the reason, for the
// officer; the log gets only Error(), because a reason can name another member.
type errInTheWay struct{ reason string }

func (e *errInTheWay) Error() string { return "another record is in the way of the Undo" }

// lockMembers checks D1 is connected and takes the lock the member sync and edits share. From here
// on the request outlives the officer's browser: a cancelled call can still run in D1 with nobody
// left to see its answer, and the local half (its permission checks too) has to follow D1's.
func (c *Ctx) lockMembers() (*cloudflare.Client, func(), error) {
	svc := c.S.cfg.Cloudflare
	if !svc.Client.D1Connected() {
		return nil, nil, fail(503, "internal", "Cloudflare D1 is not connected")
	}
	if !svc.Lock() {
		return nil, nil, conflict("A sync or member update is already running")
	}
	if err := c.mergeSettled(c.R.PathValue("id")); err != nil {
		svc.Unlock()
		return nil, nil, err
	}
	c.R = c.R.WithContext(context.WithoutCancel(c.R.Context()))
	return svc.Client, svc.Unlock, nil
}

// d1Reason is why Cloudflare refused, for the officer.
func d1Reason(err error) string {
	var re *cloudflare.RejectedError
	if errors.As(err, &re) && re.Detail != "" {
		return " Cloudflare said: " + re.Detail
	}
	return ""
}

// freshContext starts a new time limit, whatever is left of ctx's own.
func freshContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

// finishContext is the local half's own time, however long D1 took.
func finishContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return freshContext(ctx, 10*time.Second)
}

// deleteFromD1 deletes a member's rows, those in the linked tables too; live is what D1 held just
// before (nil: nothing). With no error D1 no longer has them, and the record returned is the saved
// one with anything newer that was deleted. An ErrRejected error means D1 refused and holds every
// live row as before; errD1Unconfirmed is everything else. answered is false when the delete may
// still run later, even though they are gone now: another one may have done that. A refusal is no
// answer either: Cloudflare could still run what it refused.
func deleteFromD1(ctx context.Context, d1 *cloudflare.Client, id string, linked []cloudflare.LinkedTable, saved cloudflare.MemberRecord, live *cloudflare.MemberRecord) (gone cloudflare.MemberRecord, answered bool, err error) {
	deleted, err := d1.DeleteMember(ctx, id, linked...)
	answered = err == nil
	if err == nil && (live == nil || len(deleted.Person) > 0) {
		// A row that arrived or changed since it was read was deleted too: keep that version.
		if merged, err := saved.With(deleted); err == nil {
			saved = merged
		}
		return saved, answered, nil
	}
	ctx, cancel := freshContext(ctx, memberReadBackTimeout)
	defer cancel()
	now, readErr := d1.ReadMember(ctx, id, linked...)
	switch {
	case readErr != nil:
		return saved, answered, errD1Unconfirmed
	case now == nil:
		return saved, answered, nil
	case !errors.Is(err, cloudflare.ErrRejected):
		// No answer: the delete may run after this read. Or D1 said yes and deleted nobody.
		return saved, answered, errD1Unconfirmed
	case live == nil:
		return saved, answered, err
	}
	// Refused, but the statements before the refused one may have run. Only what D1 held goes
	// back: the saved copy can have older rows that were removed on purpose.
	lacks, cmpErr := live.Compare(now)
	if cmpErr == nil && len(lacks.Missing) > 0 {
		if d1.InsertMember(ctx, *live, lacks) != nil {
			return saved, answered, errD1Unconfirmed
		}
		if now, readErr = d1.ReadMember(ctx, id, linked...); readErr != nil {
			return saved, answered, errD1Unconfirmed
		}
		lacks, cmpErr = live.Compare(now)
	}
	if cmpErr != nil || !lacks.Complete() {
		return saved, answered, errD1Unconfirmed
	}
	return saved, answered, err
}

// restoreToD1 writes back what D1 lacks of a saved record and returns what D1 then holds. With
// no error every saved row is there. A linked row is only looked up by its key: when D1 still has it
// under this member with other values, the site changed it since, and D1's version stays. The
// person and the submissions have the saved values too, except with keepNewer, when the rows D1 has
// a newer version of stay as D1 has them. Without it such a row is errRegisteredAgain, and nothing
// is written; nor when another record is in the way (errInTheWay). state is the removal's: see
// registeredSince.
func restoreToD1(ctx context.Context, d1 *cloudflare.Client, id, state string, saved cloudflare.MemberRecord, keepNewer bool) (*cloudflare.MemberRecord, error) {
	now, err := d1.ReadMember(ctx, id, saved.Tables()...)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errD1Unread, err)
	}
	lacks, err := saved.Compare(now)
	if err != nil {
		return now, err
	}
	if registeredSince(state, lacks) && !keepNewer {
		return now, errRegisteredAgain
	}
	if err := undoObstacle(ctx, d1, id, saved, lacks); err != nil {
		return now, err
	}
	writeErr := d1.InsertMember(ctx, saved, lacks)
	ctx, cancel := freshContext(ctx, memberReadBackTimeout)
	defer cancel()
	after, err := d1.ReadMember(ctx, id, saved.Tables()...)
	if err != nil {
		return nil, errD1Unconfirmed
	}
	if after != nil {
		after.Self = saved.Self
	}
	left, err := saved.Compare(after)
	if err != nil {
		return after, err
	}
	switch {
	case !left.PersonGone && len(left.Missing) == 0 && (keepNewer || !registeredSince(state, left)):
		return after, nil
	case errors.Is(writeErr, cloudflare.ErrRejected):
		return after, writeErr
	case writeErr == nil && registeredSince(state, left):
		return after, errRegisteredAgain
	}
	return after, errD1Unconfirmed
}

// undoObstacle looks, before anything is written, for what would make D1 refuse the rows it lacks:
// the record this one points at is gone, or one of its linked rows is another member's now. The
// column isn't emptied instead: then D1 wouldn't hold the saved record, and the copy would go.
func undoObstacle(ctx context.Context, d1 *cloudflare.Client, id string, saved cloudflare.MemberRecord, lacks cloudflare.Comparison) error {
	if lacks.PersonGone {
		column, target, err := d1.GoneParent(ctx, saved)
		if err != nil {
			return fmt.Errorf("%w: %w", errD1Unread, err)
		}
		if target != "" {
			what := "points at another one"
			if marksDuplicate(column) {
				what = "is marked as a duplicate of another one"
			}
			return &errInTheWay{"Undo can't put them back yet: their record " + what + " (ID " + target + "), which is no longer in the membership database. If that member was removed here, undo that first. If they were permanently deleted, this record can't come back."}
		}
	}
	claim, err := d1.Claimed(ctx, id, lacks.Missing)
	if err != nil {
		return fmt.Errorf("%w: %w", errD1Unread, err)
	}
	if claim == nil {
		return nil
	}
	if claim.Owner == nil {
		return &errInTheWay{"Undo can't put them back: something else has taken the place of one of their rows in the table “" + claim.Table + "”. Whoever runs the membership site has to take it out first."}
	}
	return &errInTheWay{"Undo can't put them back: a row they had in the table “" + claim.Table + "” belongs to " + named(*claim.Owner) + " now. They may have registered again. If so, keep that record; if not, whoever runs the membership site has to take that row out first."}
}

// marksDuplicate: a column that names another record says that this one is its duplicate.
func marksDuplicate(column string) bool {
	return strings.Contains(strings.ToLower(column), "duplicate")
}

// named tells a member apart from others with the same name.
func named(p cloudflare.Person) string {
	return memberName(p) + "’s member record (ID " + p.ID + ", joined " + firstN(p.JoinDate, 10) + ")"
}

// mirrorRecord builds a member's record from the local copy, for when D1 no longer has them.
func mirrorRecord(ctx context.Context, q *store.Queries, p cloudflare.Person) (cloudflare.MemberRecord, error) {
	rec := cloudflare.MemberRecord{Submissions: []json.RawMessage{}}
	var err error
	if rec.Person, err = json.Marshal(p); err != nil {
		return rec, err
	}
	submissions, err := q.MemberSubmissions(ctx, p.ID)
	if err != nil {
		return rec, err
	}
	for _, s := range submissions {
		raw, err := json.Marshal(s)
		if err != nil {
			return rec, err
		}
		rec.Submissions = append(rec.Submissions, raw)
	}
	return rec, nil
}

// registeredAgain records that D1 has a different record under a removed member's ID and says so:
// the officer has to choose what happens to it.
func (c *Ctx) registeredAgain(id string, now *cloudflare.MemberRecord) error {
	p, err := now.Member()
	if err != nil {
		return err
	}
	ctx, cancel := finishContext(c.Context())
	defer cancel()
	if err := c.S.db.Write(ctx, func(w *store.Queries) error { return w.SetMemberRegisteredAgain(ctx, id, &p.JoinDate) }); err != nil {
		return err
	}
	return conflict("Nothing was changed: they registered again since (joined " + firstN(p.JoinDate, 10) + "). Under Show removed, choose what happens to the new registration.")
}

func firstN(s string, n int) string { return s[:min(len(s), n)] }

func tablesUnread(err error) error {
	return fail(502, "internal", "The membership database's tables could not be checked, so nothing was changed."+d1Reason(err))
}

// removable reads how the membership database hangs together and adds the member's rows in the
// tables linked to them to live. It refuses a removal that could do more than the saved copy can
// undo. It only reads.
func removable(ctx context.Context, d1 *cloudflare.Client, live *cloudflare.MemberRecord, id string) ([]cloudflare.LinkedTable, error) {
	structure, err := d1.Structure(ctx)
	if err != nil {
		return nil, tablesUnread(err)
	}
	if structure.Blocked != "" {
		return nil, conflict("Nothing was changed. " + structure.Blocked)
	}
	column, others, err := d1.PointingAt(ctx, id, structure.Self)
	if err != nil {
		return nil, tablesUnread(err)
	}
	if len(others) > 0 {
		return nil, conflict("Nothing was changed: " + pointing(column, others))
	}
	if live.Linked, err = d1.ReadLinked(ctx, id, structure.Linked); err != nil {
		return nil, tablesUnread(err)
	}
	live.Self = structure.Self
	if _, err := live.Compare(nil); err != nil {
		return nil, conflict("Nothing was changed, because Undo would not work: " + err.Error() + ".")
	}
	return structure.Linked, nil
}

// pointing says which records name this member's and what to do about it.
func pointing(column string, others []cloudflare.Person) string {
	marked := marksDuplicate(column)
	what := fmt.Sprintf("%d other records are marked as duplicates of this member", len(others))
	first := "Remove those first, or ask whoever runs the membership site to take the marks off."
	if !marked {
		what = fmt.Sprintf("%d other records point at this member (“%s”)", len(others), column)
		first = "Remove those first, or ask whoever runs the membership site to change them."
	}
	if len(others) == 1 {
		what, first = "1 other record is marked as a duplicate of this member", "Remove that one first, or ask whoever runs the membership site to take the mark off."
		if !marked {
			what, first = "1 other record points at this member (“"+column+"”)", "Remove that one first, or ask whoever runs the membership site to change it."
		}
	}
	return what + " (" + firstFew(others) + "). " + first
}

// firstFew names up to three members, and counts the rest.
func firstFew(people []cloudflare.Person) string {
	const most = 3
	names := []string{}
	for _, p := range people[:min(len(people), most)] {
		names = append(names, memberName(p)+", ID "+p.ID)
	}
	if more := len(people) - most; more > 0 {
		names = append(names, fmt.Sprintf("%d more", more))
	}
	return strings.Join(names, "; ")
}

// neededForUndo refuses to delete a member whom another kept copy names: D1 would never take that
// copy back, so its Undo would be lost without a word. D1 can't say so, because that other record
// isn't there any more.
func (c *Ctx) neededForUndo(id string) error {
	statuses, err := c.S.db.Read().RemovedMembers(c.Context())
	if err != nil {
		return err
	}
	column, others := "", []cloudflare.Person{}
	for _, st := range statuses {
		if st.PersonID == id || !stillKept(st, c.S.nowMs()) {
			continue
		}
		rec, p, err := snapshotOf(st)
		if err != nil {
			return err
		}
		name, err := rec.PointsAt(id)
		if err != nil {
			return err
		}
		if name != "" {
			column, others = name, append(others, p)
		}
	}
	if len(others) == 0 {
		return c.neededForMerge(id)
	}
	what, each := "points at this one", "each point at this one"
	if marksDuplicate(column) {
		what, each = "is marked as a duplicate of this one", "are each marked as a duplicate of this one"
	}
	if len(others) == 1 {
		return conflict("Nothing was changed: the saved copy of another removed member " + what + " (" + firstFew(others) + "), and could never be put back without it. Undo that removal or delete them permanently first.")
	}
	return conflict(fmt.Sprintf("Nothing was changed: the saved copies of %d other removed members %s (%s), and could never be put back without it. Undo those removals or delete them permanently first.", len(others), each, firstFew(others)))
}

// undoPossible refuses a removal that Undo couldn't put back. It only reads.
func undoPossible(ctx context.Context, d1 *cloudflare.Client, rec cloudflare.MemberRecord, undo bool) error {
	if !undo {
		return nil
	}
	reason, err := d1.UndoBlocker(ctx, rec)
	if err != nil {
		return tablesUnread(err)
	}
	if reason != "" {
		return conflict("Nothing was changed, because Undo would not work: " + reason + ".")
	}
	return nil
}

// registeredSince: D1 has another record than the saved one, so the officer has to choose between
// them. After an Undo the member can edit their own details again, so then only another join date,
// or a changed form answer, counts. A linked row with other values never does: D1's is the newer.
func registeredSince(state string, lacks cloudflare.Comparison) bool {
	if state == store.MemberRestored {
		return lacks.JoinDiffers || lacks.Changed > 0
	}
	return lacks.PersonDiffers || lacks.Changed > 0
}

// taken is a member whose D1 rows are gone.
type taken struct {
	// status is the removal as it is on disk, with the full saved copy.
	status store.MemberStatus
	// people are every version of the person seen: as listed, as saved, and as D1 had them.
	people []cloudflare.Person
	// answered is false when D1 was only seen to have nothing left: a row that arrived just before
	// the delete could then be missing from the copy.
	answered bool
}

// logged adds to an audit entry that D1's answer was lost, so someone can look.
func (t taken) logged(entry map[string]any) map[string]any {
	if !t.answered {
		entry["d1"] = "answer lost"
	}
	return entry
}

// takeFromD1 is the part Remove and Delete share: save the member's full record, record the
// intent, and delete their D1 rows. On success the caller finishes in one transaction; on an
// error, that error is the answer to send. both says the officer chose to take a new
// registration too.
func (c *Ctx) takeFromD1(d1 *cloudflare.Client, t memberTarget, verb, operation string, both bool) (taken, error) {
	ctx := c.Context()
	id := t.person.ID
	out := taken{people: append([]cloudflare.Person{t.person}, t.merged.People...)}
	d1ctx, cancel := freshContext(ctx, memberD1Timeout)
	defer cancel()
	live, err := d1.ReadMember(d1ctx, id)
	if err != nil {
		return out, fail(502, "internal", "Cloudflare D1 could not be read, so nothing was changed."+d1Reason(err))
	}
	requested := func(w *store.Queries) error {
		return c.audit(ctx, w, "member."+verb+"_requested", "member", id, nil, map[string]any{"operation": operation})
	}
	if t.gone() {
		// Past the 30 days there is no copy to keep or restore, and D1 should have nothing.
		if live != nil {
			return out, conflict("Nothing was changed: they registered again since, so they are a current member. Run a sync to see them in the directory.")
		}
		out.status, out.answered = *t.past, true
		return out, c.S.db.Write(ctx, func(w *store.Queries) error {
			if err := c.canAdminMember(w, 0, 0); err != nil {
				return err
			}
			return requested(w)
		})
	}
	// before is the removal as it is now, with its copy: confirmed, unconfirmed or undone.
	before := t.status
	if before == nil {
		before = t.restored
	}
	// saved is the copy that must never be lost; rec is every row the delete can reach.
	var saved cloudflare.MemberRecord
	switch {
	case before != nil:
		saved, _, err = snapshotOf(*before)
	case live != nil:
		saved = *live
	default:
		saved, err = mirrorRecord(ctx, c.S.db.Read(), t.person)
	}
	if err != nil {
		return out, err
	}
	// keepPerson: the saved details are the ones Undo promises, so those of a different record
	// that is taken along don't replace them. Its submissions are added either way.
	rec, removed, keepPerson := saved, t.state() == store.MemberRemoved, before != nil && live == nil
	var linked []cloudflare.LinkedTable
	if live != nil {
		if linked, err = removable(d1ctx, d1, live, id); err != nil {
			return out, err
		}
		if before != nil {
			lacks, err := saved.Compare(live)
			if err != nil {
				return out, err
			}
			keepPerson = registeredSince(before.State, lacks)
			if keepPerson && !both {
				return out, c.registeredAgain(id, live)
			}
		}
		if rec, err = saved.With(*live); err != nil {
			return out, err
		}
		if err := undoPossible(d1ctx, d1, rec, verb == "remove"); err != nil {
			return out, err
		}
	}
	keep := func(rec cloudflare.MemberRecord) (string, error) {
		if keepPerson {
			var err error
			if rec, err = saved.With(cloudflare.MemberRecord{Submissions: rec.Submissions, Linked: rec.Linked}); err != nil {
				return "", err
			}
		}
		raw, err := json.Marshal(rec)
		return string(raw), err
	}
	now := c.S.nowMs()
	st := store.MemberStatus{PersonID: id, State: store.MemberRemoving, RemovedAt: now, RemovedBy: &c.User.ID, UndoUntil: now + memberUndoWindow.Milliseconds()}
	var unanswered *int64 // an earlier delete that may still run: this one doesn't change that
	switch {
	case removed:
		st = *before // deleting someone already removed keeps their removal
		unanswered = before.UnansweredAt
	case before != nil:
		st.Undo, unanswered = before.Undo, before.UnansweredAt
	case t.past != nil:
		// They came back after an earlier removal expired: what it knew of their attendance stays.
		past, err := undoOf(*t.past)
		if err != nil {
			return out, err
		}
		if st.Undo, err = undoText(memberUndo{Accounts: []memberUndoAccount{}, Attendance: past.Attendance, Expired: &past}); err != nil {
			return out, err
		}
	}
	// Written before the call, so it is there if the answer, or this server, is lost.
	st.UnansweredAt = &now
	if st.Snapshot, err = keep(rec); err != nil {
		return out, err
	}
	person, err := rec.Member()
	if err != nil {
		return out, err
	}
	// What an earlier try took counts too: it may have stopped before its accounts were off.
	undo, err := keepBuilders(ctx, c.S.db.Read(), &st)
	if err != nil {
		return out, err
	}
	out.people = append(append(out.people, person), undo.Versions...)
	if err := keepVersions(&st, out.people); err != nil {
		return out, err
	}
	// On disk before D1 is called: after that, this row may be the only copy of the record.
	err = c.S.db.WriteDurable(ctx, func(w *store.Queries) error {
		if _, err := c.revocableAccounts(ctx, w, id, out.people); err != nil {
			return err
		}
		if err := saveRemoval(ctx, w, st); err != nil {
			return err
		}
		return requested(w)
	})
	if err != nil {
		return out, err
	}
	gone, answered, remoteErr := deleteFromD1(d1ctx, d1, id, linked, rec, live)
	done, cancelDone := finishContext(ctx)
	defer cancelDone()
	if remoteErr == nil {
		if person, err = gone.Member(); err == nil {
			out.people = append(out.people, person)
		}
		onDisk, undoOnDisk := st.Snapshot, *st.Undo
		if st.Snapshot, err = keep(gone); err != nil {
			return out, c.unfinished(verb, err)
		}
		if err := keepVersions(&st, out.people); err != nil {
			return out, c.unfinished(verb, err)
		}
		if answered {
			st.UnansweredAt = unanswered
		}
		out.status, out.answered = st, answered
		if st.Snapshot != onDisk || *st.Undo != undoOnDisk {
			// D1 no longer has these rows, so they go to disk before anything else can fail.
			if err := c.S.db.WriteDurable(done, func(w *store.Queries) error { return saveRemoval(done, w, st) }); err != nil {
				return out, c.unfinished(verb, err)
			}
		}
		return out, nil
	}
	// Refused or unanswered, the delete may still run: the removal stays as it was saved, and a sync
	// settles it once it can't any more.
	refused := errors.Is(remoteErr, cloudflare.ErrRejected)
	err = c.S.db.Write(done, func(w *store.Queries) error {
		action := "member." + verb + "_unconfirmed"
		if refused {
			action = "member." + verb + "_failed"
		}
		out.answered = refused // the log has its answer
		return c.audit(done, w, action, "member", id, nil, out.logged(map[string]any{"operation": operation, "error": remoteErr.Error()}))
	})
	switch {
	case err != nil:
		return out, err
	case refused && removed:
		return out, fail(502, "internal", "Cloudflare D1 refused. Nothing is known to have changed. Their saved record stays under Show removed: try again in 20 minutes."+d1Reason(remoteErr))
	case refused:
		return out, fail(502, "internal", "Cloudflare D1 refused. Nothing is known to have changed, and their record is saved. The dashboard checks again by itself in about 20 minutes. If nothing changed, they are an ordinary member again. Until then they are also under Show removed. If they are still there after that, press Sync now."+d1Reason(remoteErr))
	}
	return out, fail(502, "internal", "Cloudflare D1 did not confirm the change, and may still make it. Their record is kept: find them under Show removed and try again in a few minutes.")
}

// unfinished answers when D1 made the change and the local half then failed.
func (c *Ctx) unfinished(action string, err error) error {
	c.S.cfg.Log.Error("member "+action+" not finished after D1", "error", err)
	account := "on"
	if action == "restore" {
		account = "off"
	}
	return fail(502, "internal", "Cloudflare D1 made the change, but the dashboard could not finish its part, so an officer account may still be "+account+". Find them under Show removed and try again.")
}

// inTheWay explains an Undo D1 refused because another record has taken their email since, nil
// when that isn't why.
func inTheWay(ctx context.Context, d1 *cloudflare.Client, id string, saved cloudflare.MemberRecord, refusal error) error {
	var re *cloudflare.RejectedError
	if !errors.As(refusal, &re) || !strings.Contains(re.Detail, "UNIQUE") {
		return nil
	}
	p, err := saved.Member()
	if err != nil {
		return nil
	}
	ctx, cancel := freshContext(ctx, memberEmailsTimeout)
	defer cancel()
	others, err := d1.PeopleWithEmails(ctx, id, p.Emails())
	if err != nil || len(others) == 0 {
		return nil
	}
	return conflict("Undo can't put them back: " + named(others[0]) + " has the same email now. They may have registered again. If so, keep that record; if not, change its email first.")
}
