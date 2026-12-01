package api

import (
	"context"
	"strings"

	"officerdashboard/internal/validate"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// Organization setup is the one-time setup of a new install: leadership names the
// organization and creates its teams before anyone else is added. An install already in
// use when the feature shipped was marked complete by migration 0043.

// orgSetupRequired reports whether the install still needs organization setup.
func orgSetupRequired(ctx context.Context, q *store.Queries) (bool, error) {
	at, err := q.OrgSetupCompletedAt(ctx)
	return at == nil, err
}

// requireOrgSetup refuses adding people until setup is finished. Call it inside the write
// transaction that adds them.
func requireOrgSetup(ctx context.Context, q *store.Queries) error {
	required, err := orgSetupRequired(ctx, q)
	if err != nil {
		return err
	}
	if required {
		return fail(409, "org_setup_required", "Finish organization setup before adding people")
	}
	return nil
}

// orgSetupMissing lists what completion still needs: a name, and at least one team.
func orgSetupMissing(ctx context.Context, q *store.Queries) ([]string, error) {
	missing := []string{}
	s, err := q.ClubSettings(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(s.OrgName) == "" {
		missing = append(missing, "orgName")
	}
	teams, err := q.TeamCount(ctx)
	if err != nil {
		return nil, err
	}
	if teams == 0 {
		missing = append(missing, "teams")
	}
	return missing, nil
}

// landing is where a sign-in goes: leadership to organization setup while the install
// needs it, then anyone with the intro and intake ahead to onboarding, else next.
func (s *Server) landing(ctx context.Context, userID, next string) string {
	q := s.db.Read()
	if u, err := q.UserByID(ctx, userID); err == nil && auth.HasRole(u.Role, auth.RoleLeadership) {
		if required, err := orgSetupRequired(ctx, q); err == nil && required {
			return "/org-setup"
		}
	}
	if st, err := s.onboardingState(ctx, q, userID); err == nil && st != nil {
		return "/onboarding"
	}
	return next
}

// orgSetupComplete finishes organization setup. Repeating it after success changes nothing.
func (c *Ctx) orgSetupComplete() error {
	if _, err := c.requireLeadership(); err != nil {
		return err
	}
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.requireLeadershipIn(q); err != nil {
			return err
		}
		if required, err := orgSetupRequired(ctx, q); err != nil || !required {
			return err
		}
		missing, err := orgSetupMissing(ctx, q)
		if err != nil {
			return err
		}
		// The person finishing setup is usually the bootstrap owner, who was created without a
		// sign-in email. They have one by now from their Cloudflare sign-in, or type it in step 1.
		if me, err := q.UserByID(ctx, c.User.ID); err != nil {
			return err
		} else if me.AccessEmail == nil {
			missing = append(missing, "signInEmail")
		}
		if len(missing) > 0 {
			e := fail(409, "org_setup_incomplete", "Name the organization, add at least one team and give your sign-in email before finishing")
			e.Details = map[string]any{"missing": missing}
			return e
		}
		now := c.S.nowMs()
		if _, err := q.CompleteOrgSetup(ctx, now); err != nil {
			return err
		}
		s, err := q.ClubSettings(ctx)
		if err != nil {
			return err
		}
		return c.audit(ctx, q, "org_setup.completed", "club_settings", "1", nil, map[string]any{"orgName": s.OrgName, "completedAt": isoMs(now)})
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"orgSetupRequired": false})
	return nil
}

// SignInEmailDTO is the caller's own sign-in email, for organization setup. Verified says
// the server checks Cloudflare Access assertions: the email then comes from the caller's
// own sign-in and is shown read-only; without it the caller types it.
type SignInEmailDTO struct {
	Email    *string `json:"email"`
	Verified bool    `json:"verified"`
}

func (c *Ctx) signInEmailDTO(u *store.User) SignInEmailDTO {
	return SignInEmailDTO{Email: u.AccessEmail, Verified: c.S.cfg.Access != nil}
}

// orgSetupSignInEmail reads leadership's own sign-in email.
func (c *Ctx) orgSetupSignInEmail() error {
	if _, err := c.requireLeadership(); err != nil {
		return err
	}
	me, err := c.S.db.Read().UserByID(c.Context(), c.User.ID)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, c.signInEmailDTO(me))
	return nil
}

// orgSetupSignInEmailPut sets leadership's own sign-in email by hand. It is for an install
// without Access verification, where the server cannot learn the address from the sign-in.
// With verification on, an email that was captured is not replaced here: changing it is the
// Officers page's job (PATCH /api/admin/users/:id), which holds the owner rule.
func (c *Ctx) orgSetupSignInEmailPut() error {
	if _, err := c.requireLeadership(); err != nil {
		return err
	}
	var accessEmail validate.Field[string]
	if err := c.jsonBody(func(r *validate.Reader) { accessEmail = accessEmailField(r) }); err != nil {
		return err
	}
	email := accessEmailPtr(accessEmail)
	if email == nil {
		return accessEmailIssue("Required: you will receive a one-time code at this address each time you sign in")
	}
	ctx := c.Context()
	var out SignInEmailDTO
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		me, err := c.requireLeadershipIn(q)
		if err != nil {
			return err
		}
		if sameEmail(email, me.AccessEmail) {
			out = c.signInEmailDTO(me)
			return nil
		}
		if c.S.cfg.Access != nil && me.AccessEmail != nil {
			return conflict("Your sign-in email is the address you signed in to Cloudflare with. To change it, edit your own record on the Officers page.")
		}
		if err := c.canSetAccessEmail(q, me); err != nil {
			return err
		}
		if err := checkAccessEmailFree(ctx, q, email, me.DiscordID); err != nil {
			return err
		}
		if err := q.UpdateUser(ctx, me.ID, store.UserPatch{AccessEmail: optOf(accessEmail)}, c.S.nowMs()); err != nil {
			return err
		}
		got, err := q.UserByID(ctx, me.ID)
		if err != nil {
			return err
		}
		if err := c.audit(ctx, q, "user.updated", "user", me.ID, userSnapshot(me), userSnapshot(got)); err != nil {
			return err
		}
		out = c.signInEmailDTO(got)
		return nil
	})
	if err != nil {
		return err
	}
	c.S.kickAccessSync()
	writeJSON(c.W, 200, out)
	return nil
}
