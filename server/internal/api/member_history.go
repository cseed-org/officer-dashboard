package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// What Delete erases of a member on past events, and the list of it an officer sees first. The
// rules are in store/member_erase.go; here is where the names and emails it goes by come from.

// AttendanceKeptDTO is an email whose rows on past events Delete leaves alone. Reason: "in_use",
// another person has that email; "earlier_removal", another removed member has it, who can be this
// same person under an older ID; "other_name", the rows carry someone else's name; "unanswered", a
// guest with the member's name and nobody said whether it is them; "same_name", their name under an
// email that isn't known to be theirs; "audit_log", their name in entries about somebody else.
// Names are those on the rows.
type AttendanceKeptDTO struct {
	Email  string   `json:"email"`
	Names  []string `json:"names"`
	Rows   int      `json:"rows"`
	Reason string   `json:"reason"`
}

// erasedVisitDTO is one line of what Delete erases.
type erasedVisitDTO struct {
	EventID   *string  `json:"eventId"`
	EventName string   `json:"eventName"`
	StartsAt  string   `json:"startsAt"`
	Kind      string   `json:"kind"`
	Names     []string `json:"names"`
	Emails    []string `json:"emails"`
	OtherName bool     `json:"otherName"`
}

// attendance is what Delete goes by on past events. Erasing a name there is for good, so only rows
// that are surely the member's go.
type attendance struct {
	trace store.MemberTrace // with the other people D1 has under these emails
	asked []string          // the emails D1 was asked about
}

// attendanceOf collects that before anything is deleted. It asks D1 who else has these emails:
// the directory can be a day old. Without an answer, or without a plan, there is no Delete.
// now is their record as it is, people every version of it. settled means their removal's 30 days
// are over (store.SettleAttendance).
func (c *Ctx) attendanceOf(d1 *cloudflare.Client, m memberTarget, now, people []cloudflare.Person, undo memberUndo) (attendance, error) {
	id := m.person.ID
	a := attendance{trace: store.MemberTrace{PersonID: id, Record: personEmails(now...), Settled: m.gone(), Merged: m.merged}}
	t := &a.trace
	ctx, q := c.Context(), c.S.db.Read()
	attended, err := q.AttendanceEmails(ctx, undo.Attendance)
	if err != nil {
		return a, err
	}
	t.Own = foldEmails(append(personEmails(people...), attended...)...)
	if t.Names, t.Former, err = q.AuditTraces(ctx, id, m.merged); err != nil {
		return a, err
	}
	for _, p := range people {
		t.Names = append(t.Names, personNames(p)...)
	}
	flags, err := q.MemberFlags(ctx)
	if err != nil {
		return a, err
	}
	t.Names = append(t.Names, deref(flags[id].Name))
	onEvents, err := q.MemberEventEmails(ctx, id)
	if err != nil {
		return a, err
	}
	d1ctx, cancel := freshContext(ctx, memberEmailsTimeout)
	defer cancel()
	// A row to erase can have one more address, so plan until D1 was asked about them all.
	for ask := foldEmails(slices.Concat(t.Own, t.Former, onEvents)...); ; {
		others, err := d1.PeopleWithEmails(d1ctx, id, ask)
		if err != nil {
			return a, fail(502, "internal", "Cloudflare D1 could not say who else has their emails, so nothing was changed."+d1Reason(err))
		}
		for _, p := range others {
			for _, e := range p.Emails() {
				for _, n := range personNames(p) {
					t.Others = append(t.Others, store.EmailHolder{Email: e, Name: n})
				}
			}
		}
		a.asked = append(a.asked, ask...)
		plan, err := a.plan(ctx, q, undo)
		if err != nil {
			return a, err
		}
		if ask = a.unasked(plan); len(ask) == 0 {
			return a, nil
		}
	}
}

// unasked are the emails in a plan that D1 wasn't asked about.
func (a attendance) unasked(plan *store.ErasePlan) []string {
	return slices.DeleteFunc(slices.Clone(plan.Emails), func(e string) bool { return slices.Contains(a.asked, e) })
}

// personNames are a member's full names, with the first and with the preferred name.
func personNames(p cloudflare.Person) []string {
	out := []string{memberName(p)}
	if n := deref(p.PreferredName); n != "" {
		out = append(out, n+" "+p.LastName)
	}
	return out
}

// plan decides what to erase, as the dashboard is now. An email another person uses is that
// person's: in D1, in the directory, removed, or on an officer account that isn't this member's.
func (a attendance) plan(ctx context.Context, q *store.Queries, undo memberUndo) (*store.ErasePlan, error) {
	t := a.trace
	others, err := q.OtherEmailHolders(ctx, t.PersonID)
	if err != nil {
		return nil, err
	}
	t.Others = slices.Concat(t.Others, others)
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		emails := accountEmails(u)
		theirs := slices.ContainsFunc(undo.Accounts, func(b memberUndoAccount) bool { return b.UserID == u.ID }) ||
			slices.ContainsFunc(emails, func(e string) bool { return slices.Contains(t.Own, e) })
		if !theirs {
			for _, e := range emails {
				t.Others = append(t.Others, store.EmailHolder{Email: e, Name: u.Name})
			}
		}
	}
	plan, err := q.PlanErase(ctx, t)
	if err != nil {
		return nil, err
	}
	return plan, q.PlanDuplicateAnswers(ctx, plan)
}

// deleteList is a plan as the officer sees it. The fingerprint stands for the list they approved:
// Delete erases that and nothing else. It is never stored.
type deleteList struct {
	Merged      []mergedRecordDTO   `json:"merged"`
	Erased      []erasedVisitDTO    `json:"erased"`
	Kept        []AttendanceKeptDTO `json:"kept"`
	Fingerprint string              `json:"fingerprint"`
}

func keptOf(k store.KeptVisits) AttendanceKeptDTO {
	return AttendanceKeptDTO{k.Email, append([]string{}, k.Names...), k.Rows, k.Reason}
}

// mergedRecordDTO is another record that Delete covers, because it was merged into the member's. Name
// is null once it is erased, and for one merged into an earlier registration of the same ID.
type mergedRecordDTO struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

func listOf(plan *store.ErasePlan, merged store.MergedRecords) (deleteList, error) {
	l := deleteList{Merged: []mergedRecordDTO{}, Erased: []erasedVisitDTO{}, Kept: []AttendanceKeptDTO{}}
	for _, id := range merged.Erased() {
		d := mergedRecordDTO{ID: id}
		if i := slices.IndexFunc(merged.People, func(p cloudflare.Person) bool { return p.ID == id }); i >= 0 {
			name := memberName(merged.People[i])
			d.Name = &name
		}
		l.Merged = append(l.Merged, d)
	}
	for _, v := range plan.Visits {
		l.Erased = append(l.Erased, erasedVisitDTO{v.EventID, v.EventName, v.StartsAt, v.Kind, append([]string{}, v.Names...), append([]string{}, v.Emails...), v.OtherName})
	}
	for _, k := range plan.Kept {
		l.Kept = append(l.Kept, keptOf(k))
	}
	// The list doesn't show these answers, but they go too, so one given since makes it a new list.
	raw, err := json.Marshal(struct {
		deleteList
		Answers []string `json:"answers,omitempty"`
	}{l, plan.DuplicateAnswers()})
	if err != nil {
		return l, err
	}
	sum := sha256.Sum256(raw)
	l.Fingerprint = hex.EncodeToString(sum[:16])
	return l, nil
}

// errListChanged: Delete would erase something else than the officer approved.
var errListChanged = errors.New("the list of what Delete erases has changed")

// approved is the plan, once it is shown to be the list with this fingerprint.
func (a attendance) approved(ctx context.Context, q *store.Queries, undo memberUndo, fingerprint string) (*store.ErasePlan, error) {
	plan, err := a.plan(ctx, q, undo)
	if err != nil {
		return nil, err
	}
	l, err := listOf(plan, a.trace.Merged)
	if err == nil && l.Fingerprint != fingerprint {
		err = errListChanged
	}
	return plan, err
}

// removalUndo is what the member's removals changed and know, the accounts an earlier one turned
// off included.
func (t memberTarget) removalUndo() (undo memberUndo, err error) {
	for _, st := range []*store.MemberStatus{t.status, t.restored, t.past} {
		if st != nil {
			if undo, err = undoOf(*st); err != nil {
				return undo, err
			}
		}
	}
	undo.Versions = append(undo.Versions, t.merged.People...)
	return undo, nil
}

// historyOf collects what Delete goes by, for the list and for Delete alike. unread starts the
// message for when D1 can't be read.
func (c *Ctx) historyOf(d1 *cloudflare.Client, t memberTarget, undo memberUndo, unread string) (attendance, error) {
	now, people := []cloudflare.Person{t.person}, append([]cloudflare.Person{t.person}, undo.Versions...)
	if !t.gone() {
		// Delete goes by what D1 has now, which can be newer than the directory.
		d1ctx, cancel := freshContext(c.Context(), memberEmailsTimeout)
		defer cancel()
		live, err := d1.ReadMember(d1ctx, t.person.ID)
		if err != nil {
			return attendance{}, fail(502, "internal", unread+d1Reason(err))
		}
		if live != nil {
			p, err := live.Member()
			if err != nil {
				return attendance{}, err
			}
			if t.status == nil {
				now = nil // what the directory has can be a day old
			}
			now, people = append(now, p), append(people, p)
		}
	}
	return c.attendanceOf(d1, t, now, people, undo)
}

// knows says that a version of the person has nothing this wasn't worked out with.
func (a attendance) knows(p cloudflare.Person) bool {
	return !slices.ContainsFunc(personEmails(p), func(e string) bool { return !slices.Contains(a.asked, e) }) &&
		!slices.ContainsFunc(personNames(p), func(n string) bool { return !slices.Contains(a.trace.Names, n) })
}

// memberDeletePreview lists what Delete would erase on past events, with the names and emails on
// each, and what it would leave. A row can be filed under the wrong member, and Delete can't be
// undone, so an officer sees them first, and Delete takes only the list they saw.
func (c *Ctx) memberDeletePreview() error {
	if _, err := c.can(auth.EditOfficers); err != nil {
		return err
	}
	if err := c.canSeeRemoved(); err != nil {
		return err
	}
	svc := c.S.cfg.Cloudflare
	if !svc.Client.D1Connected() {
		return fail(503, "internal", "Cloudflare D1 is not connected")
	}
	ctx, q, id := c.Context(), c.S.db.Read(), c.R.PathValue("id")
	t, err := c.S.loadMemberTarget(ctx, q, id)
	if errors.Is(err, store.ErrNotFound) && t.gone() {
		t.person.ID, err = id, nil
	}
	if err != nil {
		return err
	}
	if err := c.readMerged(svc.Client, &t, false); err != nil {
		return err
	}
	undo, err := t.removalUndo()
	if err != nil {
		return err
	}
	history, err := c.historyOf(svc.Client, t, undo, "Cloudflare D1 could not be read, so the list of past events can't be made.")
	if err != nil {
		return err
	}
	var list deleteList
	if err := c.S.db.ReadTx(ctx, func(q *store.Queries) error {
		plan, err := history.plan(ctx, q, undo)
		if err == nil {
			list, err = listOf(plan, t.merged)
		}
		return err
	}); err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, list)
	return nil
}
