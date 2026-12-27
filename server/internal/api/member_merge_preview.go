package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// What an officer sees before they confirm a merge or its undo. It is worked out by the merge's own
// code, and only from what they may see: marks of potential alums are for Admin, and an answer
// doesn't say that something is left out.

type mergePreviewDTO struct {
	Kept   cloudflare.Person `json:"kept"`
	Extra  cloudflare.Person `json:"extra"`
	Result cloudflare.Person `json:"result"`
	Moves  mergeMovesDTO     `json:"moves"`
	// Addresses are those that will be confirmed for the kept member and weren't.
	Addresses []string `json:"addresses"`
	// Dropped are addresses of either record that will be neither on the merged one nor confirmed.
	Dropped []string `json:"dropped"`
	// Shared are emails of the merged record that somebody else's record has too.
	Shared   []store.SharedEmail `json:"shared"`
	Accounts []mergeAccountDTO   `json:"accounts"`
	// Invites is null for somebody who may not see invites.
	Invites []mergeAccountDTO `json:"invites"`
	Needs   *string           `json:"needs"`
	Alum    *mergeAlumDTO     `json:"alum"`
	// UndoEndsWith is what makes the undo impossible when somebody edits it later.
	UndoEndsWith []string `json:"undoEndsWith"`
	Fingerprint  string   `json:"fingerprint"`
}

// mergeMovesDTO counts what moves. Guests are visits of guests with an email of theirs. FormsDeleted
// are the forms that a merge deletes, because a member can have only one.
type mergeMovesDTO struct {
	Forms        int `json:"forms"`
	FormsDeleted int `json:"formsDeleted"`
	// Linked are the rows in other tables of the membership database.
	Linked       []mergeLinkedDTO `json:"linked"`
	Events       int              `json:"events"`
	EventsJoined int              `json:"eventsJoined"`
	Guests       int              `json:"guests"`
	Builders     int              `json:"builders"`
	OfficerLinks int              `json:"officerLinks"`
	Questions    int              `json:"questions"`
}

type mergeLinkedDTO struct {
	Table string `json:"table"`
	Rows  int    `json:"rows"`
}

func mergeLinked(rows []cloudflare.LinkedRows) []mergeLinkedDTO {
	out := []mergeLinkedDTO{}
	for _, l := range rows {
		out = append(out, mergeLinkedDTO{l.Table, len(l.Rows)})
	}
	return out
}

type mergeAccountDTO struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type mergeAlumDTO struct {
	Kept  *MemberAlumDTO `json:"kept"`
	Extra *MemberAlumDTO `json:"extra"`
	// Note is what the merged member's mark will say.
	Note *string `json:"note"`
}

func (c *Ctx) memberMergePreview() error {
	if err := c.mergingAllowed(); err != nil {
		return err
	}
	ask, unlock, err := c.readMergeAsk(false)
	if err != nil {
		return err
	}
	defer unlock()
	ctx := c.Context()
	plan, local, err := c.S.cfg.Cloudflare.PreviewMerge(ctx, ask.request)
	if err != nil {
		return c.mergeAnswer(err, false)
	}
	out := mergePreviewDTO{Kept: ask.kept, Extra: ask.extra}
	if out.Result, err = (cloudflare.MemberRecord{Person: plan.Last().Kept}).Member(); err != nil {
		return err
	}
	out.Kept.Demographics, out.Extra.Demographics, out.Result.Demographics = nil, nil, nil
	if out.UndoEndsWith, err = mergeUndoEnds(plan, ask.kept, out.Result); err != nil {
		return err
	}
	if out.Moves, err = mergeMoves(plan, local); err != nil {
		return err
	}
	if err := c.S.db.ReadTx(ctx, func(q *store.Queries) error {
		accounts, err := c.mergeAccounts(ctx, q, ask.kept.ID, nil, ask.kept, ask.extra)
		if err != nil {
			return err
		}
		if err := out.addresses(ctx, q, local); err != nil {
			return err
		}
		out.Accounts, out.Needs = mergeAccountDTOs(accounts), c.mergeNeeds(accounts)
		if out.Invites, err = c.mergeInvites(ctx, q, personEmails(ask.kept, ask.extra)); err != nil {
			return err
		}
		if out.Alum, err = c.mergeAlum(ctx, q, ask, local); err != nil {
			return err
		}
		out.Fingerprint, err = mergeFingerprint(plan, local, accounts)
		return err
	}); err != nil {
		return err
	}
	// Only a mark that the merge changes.
	if out.Alum != nil && local.Sections["alum"].Intended[ask.kept.ID] != nil {
		out.UndoEndsWith = append(out.UndoEndsWith, "alum_mark")
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, out)
	return nil
}

// mergeUndoEnds are the details of the kept record that can't be edited without losing the undo.
func mergeUndoEnds(plan cloudflare.MergePlan, kept, result cloudflare.Person) ([]string, error) {
	// Without a form of their own only the whole record shows that it is still theirs.
	if len(plan.Own) == 0 {
		return []string{"any_detail"}, nil
	}
	out := []string{"name", "join_date"}
	chosen, err := mergeChanged(kept, result)
	if slices.ContainsFunc(chosen, func(column string) bool {
		return !slices.Contains([]string{"first_name", "last_name", "join_date"}, column)
	}) {
		out = append(out, "chosen")
	}
	return out, err
}

// addresses says what becomes of the emails of the two.
func (d *mergePreviewDTO) addresses(ctx context.Context, q *store.Queries, local store.MergeLocal) (err error) {
	member := func(raw json.RawMessage) string {
		var row struct{ Member string }
		if err == nil && raw != nil {
			err = json.Unmarshal(raw, &row)
		}
		return row.Member
	}
	d.Addresses, d.Dropped = []string{}, []string{}
	moved := local.Sections["confirmed"]
	for _, email := range slices.Sorted(maps.Keys(moved.Intended)) {
		if member(moved.Intended[email]) == d.Kept.ID && member(moved.Original[email]) != d.Kept.ID {
			d.Addresses = append(d.Addresses, email)
		}
	}
	if err != nil {
		return err
	}
	theirs := slices.Concat(d.Addresses, personEmails(d.Result))
	known, err := q.MemberOtherEmails(ctx, d.Kept.ID, theirs)
	if err != nil {
		return err
	}
	for _, e := range known {
		if e.ConfirmedAt != nil {
			theirs = append(theirs, e.Email)
		}
	}
	for _, email := range personEmails(d.Kept, d.Extra) {
		if !slices.Contains(theirs, email) {
			d.Dropped = append(d.Dropped, email)
		}
	}
	d.Shared, err = q.EmailsAlsoOn(ctx, []string{d.Kept.ID, d.Extra.ID}, personEmails(d.Result))
	return err
}

// mergeChanged are the columns of a member that a merge changes.
func mergeChanged(was, is cloudflare.Person) ([]string, error) {
	a, err := personColumns(was)
	if err != nil {
		return nil, err
	}
	b, err := personColumns(is)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, m := range mergeColumns {
		if !reflect.DeepEqual(a[m.column], b[m.column]) {
			out = append(out, m.column)
		}
	}
	return out, nil
}

// mergeMoves counts what goes from the extra member to the kept one.
func mergeMoves(plan cloudflare.MergePlan, local store.MergeLocal) (out mergeMovesDTO, err error) {
	out.FormsDeleted, out.Linked = len(plan.Last().Gone), mergeLinked(plan.Rows)
	out.Forms = len(plan.First().ExtraOwns) - out.FormsDeleted
	type row struct {
		Member   *string `json:"member"`
		MemberID *string `json:"memberId"`
		EventID  string  `json:"eventId"`
	}
	theirs := func(section string) (rows []row, own []row, err error) {
		s, _, err := local.Section(section)
		if err != nil {
			return nil, nil, err
		}
		for _, raw := range s.Original {
			var r row
			if err := json.Unmarshal(raw, &r); err != nil {
				return nil, nil, err
			}
			member := r.Member
			if section == "guests" {
				member = r.MemberID
			}
			switch deref(member) {
			case plan.ExtraID:
				rows = append(rows, r)
			case plan.KeptID:
				own = append(own, r)
			}
		}
		return rows, own, nil
	}
	visits, own, err := theirs("guests")
	if err != nil {
		return out, err
	}
	out.Events = len(visits)
	for _, v := range visits {
		if slices.ContainsFunc(own, func(o row) bool { return o.EventID == v.EventID }) {
			out.EventsJoined++
		}
	}
	for section, n := range map[string]*int{"builders": &out.Builders, "links": &out.OfficerLinks, "reviews": &out.Questions} {
		rows, _, err := theirs(section)
		if err != nil {
			return out, err
		}
		*n = len(rows)
	}
	rows, _, err := local.Section("guests")
	if err != nil {
		return out, err
	}
	for id, raw := range rows.Original {
		var was, is struct{ AttendeeID *string }
		if err := errors.Join(json.Unmarshal(raw, &was), json.Unmarshal(rows.Intended[id], &is)); err != nil {
			return out, err
		}
		if was.AttendeeID != nil && is.AttendeeID == nil {
			out.Guests++
		}
	}
	return out, nil
}

func mergeAccountDTOs(accounts []store.User) []mergeAccountDTO {
	out := []mergeAccountDTO{}
	for _, u := range accounts {
		out = append(out, mergeAccountDTO{u.ID, u.Name, firstEmail(u.SchoolEmail, u.AccessEmail, u.Email, u.PersonalEmail)})
	}
	return out
}

func firstEmail(emails ...*string) string {
	for _, e := range emails {
		if deref(e) != "" {
			return *e
		}
	}
	return ""
}

// mergeNeeds is what this officer lacks to confirm it, as canMergeAccounts will say.
func (c *Ctx) mergeNeeds(accounts []store.User) *string {
	var out string
	switch {
	case ownersAmong(accounts) > 0 && !c.User.IsOwner:
		out = "owner"
	case len(accounts) > 0 && !c.has(auth.DeactivateAccounts):
		out = string(auth.DeactivateAccounts)
	default:
		return nil
	}
	return &out
}

// mergeInvites are the open invites with one of these emails, group invites included, nil for an officer who may not see them.
func (c *Ctx) mergeInvites(ctx context.Context, q *store.Queries, emails []string) ([]mergeAccountDTO, error) {
	if !c.has(auth.InviteOfficers) {
		return nil, nil
	}
	all, err := q.Invites(ctx, -1)
	if err != nil {
		return nil, err
	}
	out := []mergeAccountDTO{}
	for _, i := range all {
		open := i.AcceptedAt == nil && (i.ExpiresAt == nil || *i.ExpiresAt > c.S.nowMs())
		if open && slices.ContainsFunc(foldEmails(deref(i.SchoolEmail), deref(i.PersonalEmail)), func(e string) bool { return slices.Contains(emails, e) }) {
			out = append(out, mergeAccountDTO{i.ID, i.Name, firstEmail(i.SchoolEmail, i.PersonalEmail)})
		}
	}
	groups, err := q.InviteGroups(ctx, c.S.nowMs())
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		for _, p := range g.Waiting() {
			if g.Live(c.S.nowMs()) && slices.ContainsFunc(foldEmails(deref(p.Email)), func(e string) bool { return slices.Contains(emails, e) }) {
				out = append(out, mergeAccountDTO{p.ID, p.Name, deref(p.Email)})
			}
		}
	}
	return out, nil
}

// mergeAlum is the marks of the two, for Admin, and nil when there is none.
func (c *Ctx) mergeAlum(ctx context.Context, q *store.Queries, ask mergeAsk, local store.MergeLocal) (*mergeAlumDTO, error) {
	if !c.has(auth.Admin) {
		return nil, nil
	}
	flags, err := q.MemberFlags(ctx)
	if err != nil {
		return nil, err
	}
	out := &mergeAlumDTO{}
	if out.Kept, err = alumDTO(ctx, q, flags[ask.kept.ID]); err != nil {
		return nil, err
	}
	if out.Extra, err = alumDTO(ctx, q, flags[ask.extra.ID]); err != nil {
		return nil, err
	}
	switch {
	case out.Kept == nil && out.Extra == nil:
		return nil, nil
	case out.Extra == nil: // the merge doesn't touch the kept member's own
		out.Note = out.Kept.Note
		return out, nil
	}
	made := local.Sections["alum"].Intended[ask.kept.ID]
	if made == nil { // the extra one's says nothing new
		out.Note = out.Kept.Note
		return out, nil
	}
	var mark struct{ Note *string }
	err = json.Unmarshal(made, &mark)
	out.Note = mark.Note
	return out, err
}

type mergeUndoPreviewDTO struct {
	Kept      cloudflare.Person `json:"kept"`
	Extra     cloudflare.Person `json:"extra"`
	UndoUntil string            `json:"undoUntil"`
	// Back counts what the extra member will have again.
	Back mergeMovesDTO `json:"back"`
	// Addresses are those that will be confirmed for the extra member.
	Addresses []string       `json:"addresses"`
	Stays     []mergeStayDTO `json:"stays"`
	Needs     *string        `json:"needs"`
	// Alum is the marks after it, for Admin, and nil when there is none.
	Alum        *mergeUndoAlumDTO `json:"alum"`
	Fingerprint string            `json:"fingerprint"`
}

type mergeUndoAlumDTO struct {
	Kept  *MemberAlumDTO `json:"kept"`
	Extra *MemberAlumDTO `json:"extra"`
}

// mergeStayDTO is something the undo can't put back as it was. Kind is a section of store.MergeLocal.
type mergeStayDTO struct {
	Kind  string  `json:"kind"`
	Name  string  `json:"name"`
	Event *string `json:"event"`
	// Goes says who has an unclear visit then: kept or extra. Nil: it stays as it is now, which
	// can be with somebody else, or gone.
	Goes    *string `json:"goes"`
	Unclear bool    `json:"unclear"`
}

func (c *Ctx) memberMergeUndoPreview() error {
	if err := c.canChangeMembers(); err != nil {
		return err
	}
	_, unlock, err := c.lockMembers()
	if err != nil {
		return err
	}
	defer unlock()
	u, err := c.undoOf()
	if err != nil {
		return err
	}
	ctx := c.Context()
	now, err := c.S.cfg.Cloudflare.PreviewUndo(ctx, u.merge.ID)
	if err != nil {
		return c.mergeAnswer(err, true)
	}
	b := now.Back
	out := mergeUndoPreviewDTO{Kept: now.Kept, Extra: now.Extra, UndoUntil: isoMs(u.merge.UndoUntil), Addresses: b.Addresses, Stays: []mergeStayDTO{}, Needs: c.mergeNeeds(u.accounts),
		Back: mergeMovesDTO{Forms: b.Forms, Linked: mergeLinked(now.Rows), Events: b.Events, EventsJoined: b.EventsJoined, Guests: b.GuestVisits, Builders: b.Builders, OfficerLinks: b.OfficerLinks, Questions: b.Questions}}
	out.Kept.Demographics, out.Extra.Demographics = nil, nil
	if out.Fingerprint, err = u.fingerprint(now, u.accounts); err != nil {
		return err
	}
	if out.Alum, err = c.mergeUndoAlum(ctx, b); err != nil {
		return err
	}
	for _, s := range now.Stays {
		d := mergeStayDTO{Kind: s.Section, Unclear: s.Unclear}
		if s.Unclear {
			goes := map[bool]string{true: "extra", false: "kept"}[s.ToExtra]
			d.Goes = &goes
		}
		var event string
		if d.Name, event, err = c.S.db.Read().MergeStayName(ctx, s.Section, s.Key); err != nil {
			return err
		}
		if event != "" {
			d.Event = &event
		}
		out.Stays = append(out.Stays, d)
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, out)
	return nil
}

func (c *Ctx) mergeUndoAlum(ctx context.Context, b store.MergeReturn) (*mergeUndoAlumDTO, error) {
	if !c.has(auth.Admin) || b.KeptMark.PotentialAlumAt == nil && b.ExtraMark.PotentialAlumAt == nil {
		return nil, nil
	}
	var out mergeUndoAlumDTO
	var err error
	if out.Kept, err = alumDTO(ctx, c.S.db.Read(), b.KeptMark); err != nil {
		return nil, err
	}
	out.Extra, err = alumDTO(ctx, c.S.db.Read(), b.ExtraMark)
	return &out, err
}

// mergeUndo is an undo that an officer looks at or confirms.
type mergeUndo struct {
	merge    store.MemberMerge
	accounts []store.User
	// records are the two before the merge and the kept member now.
	records []cloudflare.Person
}

// accountsIn are the officer accounts that the undo is about: from when it was merged and from now.
func (u *mergeUndo) accountsIn(c *Ctx, q *store.Queries) ([]store.User, error) {
	saved := slices.Sorted(maps.Keys(u.merge.Moved.Sections["accounts"].Original))
	return c.mergeAccounts(c.Context(), q, u.merge.KeptID, saved, u.records...)
}

// fingerprint stands for everything the undo would do.
func (u *mergeUndo) fingerprint(now cfsync.UndoOutcome, accounts []store.User) (string, error) {
	return keyedHash(u.merge.ID, u.merge.Revision, now, accountIDs(accounts))
}

// undoOf finds this member's merge and its accounts, without asking Cloudflare.
func (c *Ctx) undoOf() (u mergeUndo, err error) {
	ctx, q := c.Context(), c.S.db.Read()
	if u.merge, err = c.mergeOf(ctx, q, c.R.PathValue("id")); err != nil {
		return u, err
	}
	if u.merge.Moved == nil {
		return u, conflict("The merge or its undo isn't finished yet.")
	}
	live, err := q.Member(ctx, u.merge.KeptID)
	if err != nil {
		return u, err
	}
	u.records = append(u.records, live)
	for _, raw := range []json.RawMessage{u.merge.Plan.First().Kept, u.merge.Plan.First().Extra} {
		p, err := cloudflare.MemberRecord{Person: raw}.Member()
		if err != nil {
			return u, err
		}
		u.records = append(u.records, p)
	}
	u.accounts, err = u.accountsIn(c, q)
	return u, err
}

// memberMergeDTO is a merge on a member's profile.
type memberMergeDTO struct {
	State string `json:"state"` // merging | merged | undoing
	// Stuck: it waits for a person, not for Cloudflare.
	Stuck     bool    `json:"stuck"`
	OtherID   string  `json:"otherId"`
	OtherName string  `json:"otherName"`
	By        *string `json:"by"`
	At        string  `json:"at"`
	UndoUntil string  `json:"undoUntil"`
	// AlumMark: marking or clearing the member as a potential alum now ends the undo. Only for Admin.
	AlumMark bool `json:"alumMark"`
}

// memberMergeState is the merge that this member is in now. A member is in one at a time.
func (c *Ctx) memberMergeState(ctx context.Context, q *store.Queries, id string, marked bool) (*memberMergeDTO, error) {
	all, err := q.MemberMerges(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(m store.MemberMerge) bool {
		return m.KeptID == id || m.ExtraID == id && !m.Settled()
	})
	if i < 0 {
		return nil, nil
	}
	m := all[i]
	other, raw := m.ExtraID, m.Plan.First().Extra
	if id == m.ExtraID {
		other, raw = m.KeptID, m.Plan.First().Kept
	}
	record, err := cloudflare.MemberRecord{Person: raw}.Member()
	if err != nil {
		return nil, err
	}
	out := &memberMergeDTO{State: m.State, Stuck: m.Problem != nil, OtherID: other, OtherName: memberName(record), At: isoMs(m.StartedAt), UndoUntil: isoMs(m.UndoUntil)}
	if m.Moved != nil && c.has(auth.Admin) {
		// The way back to what was there before the merge leaves the undo possible.
		alum := m.Moved.Sections["alum"]
		was, changed := alum.Original[m.KeptID]
		out.AlumMark = changed && marked == (string(was) != "null")
	}
	out.By, err = userName(ctx, q, m.StartedBy)
	return out, err
}
