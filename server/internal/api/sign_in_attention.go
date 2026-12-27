package api

import (
	"context"

	"officerdashboard/internal/store"
)

// SignInAttentionDTO is one active person whose sign-in email needs a look. Kind "missing":
// they have none yet. Kind "unconfirmed": they have no sign-in address, and Email is the
// address on record (typed by themself) that an admin confirms or a verified sign-in proves. Kind "conflict": Email could not become their sign-in email, or they
// signed in to Cloudflare with Email although their sign-in email is another address. Source
// says where Email came from: "cloudflare_access" (they signed in to Cloudflare with it) or
// "migration" (it is their school email). HeldByName (an account, an open invite when
// HeldBy is "invite", or someone in a group invite when it is "group") already has it; HeldBy is empty when they signed in with an address
// that is neither their school nor their personal email.
type SignInAttentionDTO struct {
	UserID     string  `json:"userId"`
	Name       string  `json:"name"`
	Kind       string  `json:"kind"`
	Email      *string `json:"email"`
	HeldBy     *string `json:"heldBy"`
	HeldByName *string `json:"heldByName"`
	Source     *string `json:"source"`
}

func signInAttention(ctx context.Context, q *store.Queries, users []store.User) ([]SignInAttentionDTO, error) {
	conflicts, err := q.AccessEmailConflicts(ctx)
	if err != nil {
		return nil, err
	}
	byUser := map[string]store.AccessEmailConflict{}
	for _, c := range conflicts {
		byUser[c.UserID] = c
	}
	out := []SignInAttentionDTO{}
	for i := range users {
		u := &users[i]
		// Everyone active with no sign-in email, and anyone with an open conflict: an
		// address they signed in with that is not their sign-in email.
		if _, conflict := byUser[u.ID]; !u.Active || (u.AccessEmail != nil && !conflict) {
			continue
		}
		a := SignInAttentionDTO{UserID: u.ID, Name: u.Name, Kind: "missing"}
		// A school email on record that nobody confirmed (the person typed it themself, before
		// this release): an admin confirms it, or a verified Cloudflare sign-in with it does.
		if eff := userEmails(u).effective(); u.AccessEmail == nil && eff != nil {
			a.Kind, a.Email = "unconfirmed", eff
		}
		if c, ok := byUser[u.ID]; ok {
			c := c
			a.Kind, a.Email, a.HeldBy, a.HeldByName, a.Source = "conflict", &c.Email, &c.HeldBy, &c.HeldByName, &c.Source
		}
		out = append(out, a)
	}
	return out, nil
}
