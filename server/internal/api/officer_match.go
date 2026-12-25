package api

import (
	"context"
	"slices"

	"officerdashboard/internal/store"
)

// officerMatches says which member each of these accounts is, by the rule in store/officer_match.go.
func (c *Ctx) officerMatches(ctx context.Context, q *store.Queries, users []store.User) (map[string]store.OfficerMatch, error) {
	member, err := c.memberOfEmail(ctx, q, users)
	if err != nil {
		return nil, err
	}
	links, err := q.LinkClaims(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]store.OfficerMatch, len(users))
	for _, u := range users {
		out[u.ID] = store.MatchOfficer(u, member, links[u.ID])
	}
	return out, nil
}

// memberOfEmail says whose an address of these accounts is, or "".
func (c *Ctx) memberOfEmail(ctx context.Context, q *store.Queries, users []store.User) (func(email string) string, error) {
	onRecord, err := c.cachedMemberEmails(ctx, q)
	if err != nil {
		return nil, err
	}
	emails := []string{}
	for _, u := range users {
		emails = append(emails, store.OfficerEmails(u)...)
	}
	confirmed, err := q.ConfirmedMembers(ctx, emails)
	if err != nil {
		return nil, err
	}
	return store.MemberOf(onRecord, confirmed), nil
}

// memberOfficerAccounts are the accounts of a member, on or off. For a removed member those are the
// accounts that are no current member's and that no other removed member could claim.
func (c *Ctx) memberOfficerAccounts(ctx context.Context, q *store.Queries, id string, removed bool) ([]store.User, error) {
	var claims map[string][]string
	if removed {
		var err error
		if claims, err = c.removedClaims(ctx, q); err != nil {
			return nil, err
		}
	}
	return c.accountsWhere(ctx, q, func(u store.User, m store.OfficerMatch) bool {
		if !removed || !m.None() {
			return m.MemberID == id
		}
		who := []string{}
		for _, e := range store.OfficerEmails(u) {
			who = append(who, claims[e]...)
		}
		return slices.Contains(who, id) && !slices.ContainsFunc(who, func(p string) bool { return p != id })
	})
}

// guestOfficerAccounts are the accounts with an attendee's address that are no member's.
func (c *Ctx) guestOfficerAccounts(ctx context.Context, q *store.Queries, email string) ([]store.User, error) {
	return c.accountsWhere(ctx, q, func(u store.User, m store.OfficerMatch) bool {
		return m.None() && slices.Contains(store.OfficerEmails(u), store.MatchKeyEmail(email))
	})
}

func (c *Ctx) accountsWhere(ctx context.Context, q *store.Queries, theirs func(store.User, store.OfficerMatch) bool) ([]store.User, error) {
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	matches, err := c.officerMatches(ctx, q, users)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(users, func(u store.User) bool { return !theirs(u, matches[u.ID]) }), nil
}

// removedClaims are the removed members who had each address: on the record that is kept for the
// Undo, or confirmed.
func (c *Ctx) removedClaims(ctx context.Context, q *store.Queries) (map[string][]string, error) {
	confirmed, err := q.RemovedClaims(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for e, id := range confirmed {
		out[e] = append(out[e], id)
	}
	removals, err := q.RemovedMembers(ctx)
	if err != nil {
		return nil, err
	}
	for _, st := range removals {
		if !stillKept(st, c.S.nowMs()) {
			continue
		}
		_, p, err := snapshotOf(st)
		if err != nil {
			return nil, err
		}
		for _, raw := range []*string{p.UWEmail, p.CSEmail, p.PersonalEmail} {
			if e := store.MatchKeyEmail(deref(raw)); e != "" {
				out[e] = append(out[e], st.PersonID)
			}
		}
	}
	return out, nil
}

func activeOfficers(accounts []store.User) []PersonOfficerDTO {
	out := []PersonOfficerDTO{}
	for _, u := range accounts {
		if u.Active {
			out = append(out, PersonOfficerDTO{ID: u.ID, Name: u.Name, Title: u.Title, IsOwner: u.IsOwner})
		}
	}
	return out
}
