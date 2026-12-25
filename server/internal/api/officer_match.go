package api

import (
	"context"
	"slices"

	"officerdashboard/internal/store"
)

// officerMatches says which member each of these accounts is, by the rule in store/officer_match.go.
func (c *Ctx) officerMatches(ctx context.Context, q *store.Queries, users []store.User) (map[string]store.OfficerMatch, error) {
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
	out := make(map[string]store.OfficerMatch, len(users))
	for _, u := range users {
		out[u.ID] = store.MatchOfficer(u, func(e string) string {
			if id, ok := onRecord[e]; ok {
				return id
			}
			return confirmed[e]
		})
	}
	return out, nil
}

// personOfficers are the active accounts of the person on a profile. A member has those the rule
// gives them. Somebody who is no member, an attendee or a removed member, has the accounts with one
// of these emails that aren't any member's.
func (c *Ctx) personOfficers(ctx context.Context, q *store.Queries, member string, emails []string) ([]PersonOfficerDTO, error) {
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	matches, err := c.officerMatches(ctx, q, users)
	if err != nil {
		return nil, err
	}
	out := []PersonOfficerDTO{}
	for _, u := range users {
		m := matches[u.ID]
		theirs := member != "" && m.MemberID == member ||
			m.None() && slices.ContainsFunc(store.OfficerEmails(u), func(e string) bool { return slices.Contains(emails, e) })
		if u.Active && theirs {
			out = append(out, PersonOfficerDTO{u.ID, u.Name, u.Title})
		}
	}
	return out, nil
}
