package api

import (
	"context"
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
// guest with the member's name (Name) and nobody said whether it is them.
type AttendanceKeptDTO struct {
	Email  string `json:"email"`
	Name   string `json:"name"`
	Rows   int    `json:"rows"`
	Reason string `json:"reason"`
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
// settled means their removal's 30 days are over (store.SettleAttendance).
func (c *Ctx) attendanceOf(d1 *cloudflare.Client, id string, people []cloudflare.Person, undo memberUndo, settled bool) (attendance, error) {
	a := attendance{trace: store.MemberTrace{PersonID: id, Settled: settled}}
	t := &a.trace
	ctx, q := c.Context(), c.S.db.Read()
	attended, err := q.AttendanceEmails(ctx, undo.Attendance)
	if err != nil {
		return a, err
	}
	t.Own = foldEmails(append(personEmails(people...), attended...)...)
	if t.Former, err = q.MemberAuditEmails(ctx, id); err != nil {
		return a, err
	}
	if t.Names, err = q.MemberAuditNames(ctx, id); err != nil {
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
	return q.PlanErase(ctx, t)
}

// memberDeletePreview lists what Delete would erase on past events, with the names and emails on
// each, and what it would leave. A row can be filed under the wrong member, and Delete can't be
// undone, so an officer sees them first.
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
	people := []cloudflare.Person{t.person}
	var undo memberUndo
	for _, st := range []*store.MemberStatus{t.status, t.restored, t.past} {
		if st != nil {
			if undo, err = undoOf(*st); err != nil {
				return err
			}
		}
	}
	people = append(people, undo.Versions...)
	if !t.gone() {
		// Delete goes by what D1 has now, which can be newer than the directory.
		d1ctx, cancel := freshContext(ctx, memberReadBackTimeout)
		defer cancel()
		live, err := svc.Client.ReadMember(d1ctx, id)
		if err != nil {
			return fail(502, "internal", "Cloudflare D1 could not be read, so the list of past events can't be made."+d1Reason(err))
		}
		if live != nil {
			p, err := live.Member()
			if err != nil {
				return err
			}
			people = append(people, p)
		}
	}
	history, err := c.attendanceOf(svc.Client, id, people, undo, t.gone())
	if err != nil {
		return err
	}
	var plan *store.ErasePlan
	if err := c.S.db.ReadTx(ctx, func(q *store.Queries) (err error) {
		plan, err = history.plan(ctx, q, undo)
		return err
	}); err != nil {
		return err
	}
	erased, kept := []erasedVisitDTO{}, []AttendanceKeptDTO{}
	for _, v := range plan.Visits {
		erased = append(erased, erasedVisitDTO{v.EventID, v.EventName, v.StartsAt, v.Kind, append([]string{}, v.Names...), append([]string{}, v.Emails...), v.OtherName})
	}
	for _, k := range plan.Kept {
		kept = append(kept, AttendanceKeptDTO(k))
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, map[string]any{"erased": erased, "kept": kept})
	return nil
}
