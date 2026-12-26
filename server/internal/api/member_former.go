package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// The former officer mark on a member, and the list of former officers. The mark is a column of the
// member's record in D1. It is about the past: it turns no account on or off.

const formerColumn = "has_been_cseed_officer"

func (c *Ctx) memberFormerMark() error  { return c.memberFormerChange(1) }
func (c *Ctx) memberFormerClear() error { return c.memberFormerChange(0) }

// memberFormerChange sets the mark in D1, from the value the directory shows, and reads the record
// back before the directory changes: that has what D1 has, whatever became of the write.
func (c *Ctx) memberFormerChange(want int) error {
	if err := c.canAskFormer(); err != nil {
		return err
	}
	d1, unlock, err := c.lockMembers()
	if err != nil {
		return err
	}
	defer unlock()
	ctx, id, operation := c.Context(), c.R.PathValue("id"), auth.UUID()
	log := map[string]any{"operation": operation, "changes": map[string]any{formerColumn: want}}
	var before cloudflare.Person
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := c.canIn(w, auth.EditOfficers); err != nil {
			return err
		}
		if before, err = c.markableMember(ctx, w, id, want); err != nil {
			return err
		}
		return c.audit(ctx, w, "member.update_requested", "member", id, nil, log)
	})
	if err != nil {
		return err
	}
	d1ctx, cancelD1 := freshContext(ctx, memberD1Timeout)
	defer cancelD1()
	after, remoteErr := writeFormerMark(d1ctx, d1, before, want)
	action, answer := "member.former_marked", error(nil)
	if want == 0 {
		action = "member.former_cleared"
	}
	switch {
	case errors.Is(remoteErr, cloudflare.ErrRejected):
		action, answer = "member.update_failed", fail(502, "internal", "Cloudflare D1 refused, so nothing was changed."+d1Reason(remoteErr))
	case remoteErr != nil:
		action, answer = "member.update_unconfirmed", fail(502, "internal", "Cloudflare D1 did not confirm the change. Run a sync, then look at the member again.")
	case after == nil:
		action, answer = "member.update_failed", conflict("Nothing was changed: Cloudflare no longer has this registration. Run a sync, then look at the member again.")
	case after.HasBeenOfficer != want:
		action, answer = "member.update_failed", conflict("Cloudflare D1 has something else than was asked. The directory shows what it has now: look at the member again.")
	}
	done, cancel := finishContext(ctx)
	defer cancel()
	err = c.S.db.Write(done, func(w *store.Queries) error {
		if after != nil {
			if err := w.SaveMember(done, *after); err != nil {
				return err
			}
			if _, err := c.memberChanged(done, w, before, *after); err != nil {
				return err
			}
		}
		return c.audit(done, w, action, "member", id, nil, log)
	})
	if err != nil {
		return fail(502, "internal", "Cloudflare D1 may have saved the change. Run a sync, then look at the member again.")
	}
	if answer != nil {
		return answer
	}
	after.Demographics = nil
	writeJSON(c.W, 200, map[string]any{"member": after})
	return nil
}

// markableMember is a member of the directory whose mark can change to want now.
func (c *Ctx) markableMember(ctx context.Context, q *store.Queries, id string, want int) (cloudflare.Person, error) {
	t, err := c.S.loadMemberTarget(ctx, q, id)
	if err != nil {
		return t.person, err
	}
	if t.state() == store.MemberRemoved {
		return t.person, conflict("That member is removed. Undo the removal first.")
	}
	if t.status != nil || t.restored != nil {
		return t.person, conflict("Nothing was changed: Cloudflare hasn't confirmed this member's removal, or its undo, yet. Finish that first.")
	}
	if err := c.mergeSettledIn(q, id); err != nil {
		return t.person, err
	}
	users, err := q.Users(ctx)
	if err != nil {
		return t.person, err
	}
	matches, err := c.officerMatches(ctx, q, users)
	if err != nil {
		return t.person, err
	}
	current, err := c.currentOfficerMembers(ctx, q, users, matches)
	if err != nil {
		return t.person, err
	}
	if current[id] {
		return t.person, conflict("Their officer account is on, so they are a current officer.")
	}
	if t.person.HasBeenOfficer == want {
		return t.person, conflict("Somebody changed this already. Look at the member again.")
	}
	return t.person, nil
}

// currentOfficerMembers are the members with an officer account that is on. The directory gives an
// account to one member or none. Here it counts for everyone it could be: each member with one of its
// addresses, on their record or confirmed, and the one it is linked to.
func (c *Ctx) currentOfficerMembers(ctx context.Context, q *store.Queries, users []store.User, matches map[string]store.OfficerMatch) (map[string]bool, error) {
	unclear, emails := []store.User{}, []string{}
	for _, u := range users {
		if u.Active {
			emails = append(emails, store.OfficerEmails(u)...)
		}
	}
	out, err := q.MembersWithEmails(ctx, emails)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		switch m := matches[u.ID]; {
		case !u.Active:
		case m.Conflict:
			unclear = append(unclear, u)
		case m.MemberID != "":
			out[m.MemberID] = true
		}
	}
	if len(unclear) == 0 {
		return out, nil
	}
	onRecord, err := c.cachedMemberEmails(ctx, q)
	if err != nil {
		return nil, err
	}
	confirmed, err := q.ConfirmedMembers(ctx, emails)
	if err != nil {
		return nil, err
	}
	links, err := q.LinkClaims(ctx)
	if err != nil {
		return nil, err
	}
	member := store.MemberOf(onRecord, confirmed)
	for _, u := range unclear {
		for _, e := range store.OfficerEmails(u) {
			out[member(e)] = true
		}
		out[links[u.ID].MemberID] = true
	}
	delete(out, "") // an address or a link of nobody
	return out, nil
}

// writeFormerMark changes the mark of the registration that was seen, if it is still what was seen,
// and returns what D1 has of that registration afterwards: nil when it has none. An error means that
// D1 refused (ErrRejected), or that nobody knows yet. ctx is the write's: the reading has time of its
// own, as the write may have used all of it.
func writeFormerMark(ctx context.Context, d1 *cloudflare.Client, seen cloudflare.Person, want int) (*cloudflare.Person, error) {
	// Written out, because D1 takes parameters as text.
	set, was := "1", "0"
	if want == 0 {
		set, was = "0", "1"
	}
	_, wrote := d1.Query(ctx, "UPDATE People SET "+formerColumn+"="+set+" WHERE person_id=? AND join_date=? AND "+formerColumn+"="+was, seen.ID, seen.JoinDate)
	if errors.Is(wrote, cloudflare.ErrRejected) {
		return nil, wrote
	}
	ctx, cancel := freshContext(ctx, memberReadBackTimeout)
	defer cancel()
	res, err := d1.Query(ctx, "SELECT * FROM People WHERE person_id=? AND join_date=?", seen.ID, seen.JoinDate)
	if err != nil {
		// Only the reading was refused: the write may be there.
		return nil, errors.New("D1 could not be read back: " + err.Error())
	}
	if len(res[0].Results) == 0 {
		return nil, nil
	}
	var after cloudflare.Person
	if err := json.Unmarshal(res[0].Results[0], &after); err != nil {
		return nil, err
	}
	if wrote != nil && after.HasBeenOfficer != want {
		return nil, wrote // it can still run
	}
	return &after, nil
}

// FormerPersonDTO is a line under Former officers. Reason: "former" was made a former officer,
// "account_off" has an account that is only off, "marked" is a marked member with no account known
// to be theirs.
type FormerPersonDTO struct {
	// Accounts are their officer accounts, the one that says the most first.
	Accounts []string `json:"accounts"`
	MemberID *string  `json:"memberId"`
	Name     string   `json:"name"`
	// PreferredName is a marked member's, for the search.
	PreferredName *string `json:"preferredName"`
	Email         *string `json:"email"`
	Reason        string  `json:"reason"`
}

// formerPeople are the accounts that are off and the marked members, one line for each person by the
// rule in store/officer_match.go. Someone with an account that is on is a current officer.
func (c *Ctx) formerPeople(ctx context.Context, q *store.Queries, users []store.User, former map[string]*store.FormerRecord) ([]FormerPersonDTO, error) {
	matches, err := c.officerMatches(ctx, q, users)
	if err != nil {
		return nil, err
	}
	marked, err := q.MarkedFormerMembers(ctx)
	if err != nil {
		return nil, err
	}
	current, err := c.currentOfficerMembers(ctx, q, users, matches)
	if err != nil {
		return nil, err
	}
	out, line := []FormerPersonDTO{}, map[string]int{}
	add := func(u store.User, reason string) {
		m := matches[u.ID].MemberID
		if m == "" {
			out = append(out, FormerPersonDTO{Accounts: []string{u.ID}, Name: u.Name, Email: u.SchoolEmail, Reason: reason})
			return
		}
		if i, ok := line[m]; ok {
			out[i].Accounts = append(out[i].Accounts, u.ID)
			return
		}
		line[m] = len(out)
		out = append(out, FormerPersonDTO{Accounts: []string{u.ID}, MemberID: &m, Name: u.Name, Email: u.SchoolEmail, Reason: reason})
	}
	off := slices.DeleteFunc(slices.Clone(users), func(u store.User) bool { return u.Active || current[matches[u.ID].MemberID] })
	for _, u := range off {
		if former[u.ID] != nil {
			add(u, "former")
		}
	}
	for _, u := range off {
		if former[u.ID] == nil {
			add(u, "account_off")
		}
	}
	for _, p := range marked {
		if _, listed := line[p.ID]; !listed && !current[p.ID] {
			out = append(out, FormerPersonDTO{Accounts: []string{}, MemberID: &p.ID, Name: p.FirstName + " " + p.LastName, PreferredName: p.PreferredName, Email: cmp.Or(p.UWEmail, p.CSEmail, p.PersonalEmail), Reason: "marked"})
		}
	}
	return out, nil
}
