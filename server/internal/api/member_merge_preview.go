package api

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"

	"officerdashboard/internal/auth"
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

// mergeMovesDTO counts what the extra member has.
type mergeMovesDTO struct {
	Forms        int `json:"forms"`
	Events       int `json:"events"`
	EventsJoined int `json:"eventsJoined"`
	Guests       int `json:"guests"`
	Builders     int `json:"builders"`
	OfficerLinks int `json:"officerLinks"`
	Questions    int `json:"questions"`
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
	out := mergePreviewDTO{Kept: ask.kept, Extra: ask.extra, Addresses: []string{}, UndoEndsWith: []string{"name", "join_date"}}
	if out.Result, err = (cloudflare.MemberRecord{Person: plan.Last().Kept}).Member(); err != nil {
		return err
	}
	out.Kept.Demographics, out.Extra.Demographics, out.Result.Demographics = nil, nil, nil
	chosen, err := mergeChanged(ask.kept, out.Result)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(chosen, func(column string) bool {
		return !slices.Contains([]string{"first_name", "last_name", "join_date"}, column)
	}) {
		out.UndoEndsWith = append(out.UndoEndsWith, "chosen")
	}
	if out.Moves, err = mergeMoves(plan, local); err != nil {
		return err
	}
	for _, email := range slices.Sorted(maps.Keys(local.Sections["confirmed"].Original)) {
		if string(local.Sections["confirmed"].Original[email]) == "null" {
			out.Addresses = append(out.Addresses, email)
		}
	}
	if err := c.S.db.ReadTx(ctx, func(q *store.Queries) error {
		accounts, err := c.mergeAccounts(ctx, q, ask.kept.ID, nil, ask.kept, ask.extra)
		if err != nil {
			return err
		}
		if out.Shared, err = q.EmailsOfOthers(ctx, []string{ask.kept.ID, ask.extra.ID}, personEmails(out.Result)); err != nil {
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
	if out.Alum != nil {
		out.UndoEndsWith = append(out.UndoEndsWith, "alum_mark")
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, out)
	return nil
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

// mergeMoves counts what goes from the extra member to the kept one, or on an undo came from them.
func mergeMoves(plan cloudflare.MergePlan, local store.MergeLocal) (out mergeMovesDTO, err error) {
	out.Forms = len(plan.First().ExtraOwns)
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
	guests, _, err := local.Section("attendees")
	for id, was := range guests.Original {
		if string(was) != "null" && string(guests.Intended[id]) == "null" {
			out.Guests++
		}
	}
	return out, err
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

// mergeInvites are the open invites with one of these emails, nil for an officer who may not see them.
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
	var mark struct{ Note *string }
	err = json.Unmarshal(local.Sections["alum"].Intended[ask.kept.ID], &mark)
	out.Note = mark.Note
	return out, err
}

type mergeUndoPreviewDTO struct {
	Kept      cloudflare.Person `json:"kept"`
	Extra     cloudflare.Person `json:"extra"`
	UndoUntil string            `json:"undoUntil"`
	// Back counts what the merge moved.
	Back        mergeMovesDTO  `json:"back"`
	Stays       []mergeStayDTO `json:"stays"`
	Needs       *string        `json:"needs"`
	Fingerprint string         `json:"fingerprint"`
}

// mergeStayDTO is something the undo can't put back as it was. Kind is a section of store.MergeLocal.
type mergeStayDTO struct {
	Kind    string  `json:"kind"`
	Name    string  `json:"name"`
	Event   *string `json:"event"`
	Goes    string  `json:"goes"` // kept | extra
	Unclear bool    `json:"unclear"`
}

func (c *Ctx) memberMergeUndoPreview() error {
	if err := c.mergingAllowed(); err != nil {
		return err
	}
	_, unlock, err := c.lockMembers()
	if err != nil {
		return err
	}
	defer unlock()
	u, err := c.lookAtUndo()
	if err != nil {
		return err
	}
	out := mergeUndoPreviewDTO{Kept: u.kept, Extra: u.extra, UndoUntil: isoMs(u.merge.UndoUntil), Stays: []mergeStayDTO{}, Needs: c.mergeNeeds(u.accounts), Fingerprint: u.fingerprint}
	out.Kept.Demographics, out.Extra.Demographics = nil, nil
	if out.Back, err = mergeMoves(u.merge.Plan, *u.merge.Moved); err != nil {
		return err
	}
	for _, s := range u.stays {
		d := mergeStayDTO{Kind: s.Section, Goes: "kept", Unclear: s.Unclear}
		if s.ToExtra {
			d.Goes = "extra"
		}
		var event string
		if d.Name, event, err = c.S.db.Read().MergeStayName(c.Context(), s.Section, s.Key); err != nil {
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

// mergeUndo is an undo as it would be now.
type mergeUndo struct {
	merge       store.MemberMerge
	kept, extra cloudflare.Person
	stays       []store.MergeStay
	accounts    []store.User
	fingerprint string
	was, live   cloudflare.Person // the kept member before the merge and now
}

// accountsIn are the officer accounts that the undo is about: from when it was merged and from now.
func (u *mergeUndo) accountsIn(c *Ctx, q *store.Queries) ([]store.User, error) {
	saved := slices.Sorted(maps.Keys(u.merge.Moved.Sections["accounts"].Original))
	return c.mergeAccounts(c.Context(), q, u.merge.KeptID, saved, u.live, u.was, u.extra)
}

// lookAtUndo works out the undo of this member's merge. The caller has the lock.
func (c *Ctx) lookAtUndo() (u mergeUndo, err error) {
	ctx, q := c.Context(), c.S.db.Read()
	if u.merge, err = c.mergeOf(ctx, q, c.R.PathValue("id")); err != nil {
		return u, err
	}
	if u.stays, err = c.S.cfg.Cloudflare.UndoLeaves(ctx, u.merge.ID); err != nil {
		return u, c.mergeAnswer(err, true)
	}
	if u.live, err = q.Member(ctx, u.merge.KeptID); err != nil {
		return u, err
	}
	record := func(raw json.RawMessage) (p cloudflare.Person) {
		if err == nil {
			p, err = cloudflare.MemberRecord{Person: raw}.Member()
		}
		return p
	}
	merged := record(u.merge.Plan.Last().Kept)
	u.was = record(u.merge.Plan.First().Kept)
	if u.extra = record(u.merge.Plan.First().Extra); err != nil {
		return u, err
	}
	if u.kept, err = asBefore(u.live, u.was, merged); err != nil {
		return u, err
	}
	if u.accounts, err = u.accountsIn(c, q); err != nil {
		return u, err
	}
	u.fingerprint, err = keyedHash(u.merge.ID, u.merge.Revision, u.kept, u.stays, accountIDs(u.accounts))
	return u, err
}

// asBefore is the kept member with what the merge changed as it was. The undo refuses when somebody
// has edited one of those since.
func asBefore(live, was, merged cloudflare.Person) (out cloudflare.Person, err error) {
	changed, err := mergeChanged(was, merged)
	if err != nil {
		return out, err
	}
	now, err := personColumns(live)
	if err != nil {
		return out, err
	}
	before, err := personColumns(was)
	if err != nil {
		return out, err
	}
	for _, column := range append(changed, "has_been_cseed_officer") {
		now[column] = before[column]
	}
	raw, err := json.Marshal(now)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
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
}

// memberMergeState is the merge that this member is in now. A member is in one at a time.
func (c *Ctx) memberMergeState(ctx context.Context, q *store.Queries, id string) (*memberMergeDTO, error) {
	all, err := q.MemberMerges(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(m store.MemberMerge) bool {
		return m.KeptID == id || m.ExtraID == id && m.State != store.MergeMerged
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
	out.By, err = userName(ctx, q, m.StartedBy)
	return out, err
}
