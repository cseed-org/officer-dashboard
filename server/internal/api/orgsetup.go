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
	if u, err := q.UserByID(ctx, userID); err == nil && u.IsOwner {
		if required, err := orgSetupRequired(ctx, q); err == nil && required {
			return "/org-setup"
		}
	}
	if st, err := s.onboardingState(ctx, q, userID); err != nil {
		s.log.Error("read onboarding at sign-in failed", "error", err)
	} else if st != nil {
		return "/onboarding"
	}
	return next
}

// orgSetupComplete finishes organization setup. Repeating it after success changes nothing.
func (c *Ctx) orgSetupComplete() error {
	if _, err := c.can(auth.ManageConnections); err != nil {
		return err
	}
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.ManageConnections); err != nil {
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
		// school email, and so without a sign-in email. They have one by now from their
		// Cloudflare sign-in, or type it in step 1.
		if me, err := q.UserByID(ctx, c.User.ID); err != nil {
			return err
		} else if me.SchoolEmail == nil || me.AccessEmail == nil {
			missing = append(missing, "schoolEmail")
		}
		if len(missing) > 0 {
			e := fail(409, "org_setup_incomplete", "Name the organization, add at least one team and give your school email before finishing")
			e.Details = map[string]any{"missing": missing}
			return e
		}
		now := c.S.nowMs()
		if _, err := q.CompleteOrgSetup(ctx, now); err != nil {
			return err
		}
		// The wizard's last step, inviting the first officers, is next (see orgSetupProgress).
		if _, err := q.AdvanceOrgSetupStep(ctx, "invite"); err != nil {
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

// OrgSetupProgressDTO is where the organization setup wizard stands. Step is the furthest
// step reached (store.OrgSetupSteps); Completed says setup itself is finished, after which
// only "invite" and "done" remain.
type OrgSetupProgressDTO struct {
	Step      string `json:"step"`
	Completed bool   `json:"completed"`
	// CompletedAt is when setup was finished: the invite step lists the invitations sent since.
	CompletedAt *string `json:"completedAt"`
}

func orgSetupProgress(ctx context.Context, q *store.Queries) (OrgSetupProgressDTO, error) {
	step, err := q.OrgSetupStep(ctx)
	if err != nil {
		return OrgSetupProgressDTO{}, err
	}
	at, err := q.OrgSetupCompletedAt(ctx)
	out := OrgSetupProgressDTO{Step: step, Completed: at != nil}
	if at != nil {
		iso := isoMs(*at)
		out.CompletedAt = &iso
	}
	return out, err
}

// orgSetupProgressGet tells the wizard where to resume. The step is kept on the server so
// that signing out, closing the tab or changing device never loses the place.
func (c *Ctx) orgSetupProgressGet() error {
	if _, err := c.can(auth.ManageConnections); err != nil {
		return err
	}
	out, err := orgSetupProgress(c.Context(), c.S.db.Read())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, out)
	return nil
}

// orgSetupProgressPut records a step as reached. The stored step only moves forward, so
// going back in the wizard changes nothing; each forward move is audited as
// org_setup.step. "invite" is reached by finishing setup (orgSetupComplete), never from
// here, and "done" (the wizard was left) only after it, and only by an owner.
func (c *Ctx) orgSetupProgressPut() error {
	if _, err := c.can(auth.ManageConnections); err != nil {
		return err
	}
	var step string
	if err := c.jsonBody(func(r *validate.Reader) {
		step = r.Str("step", validate.S{Req: true, Enum: store.OrgSetupSteps}).V
	}); err != nil {
		return err
	}
	ctx := c.Context()
	var out OrgSetupProgressDTO
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		me, err := c.canIn(q, auth.ManageConnections)
		if err != nil {
			return err
		}
		required, err := orgSetupRequired(ctx, q)
		if err != nil {
			return err
		}
		after := store.OrgSetupStepIndex(step) >= store.OrgSetupStepIndex("invite")
		if required && after {
			return fail(409, "org_setup_required", "Finish organization setup before leaving it")
		}
		// Leaving the invite step for good ends it for everyone, so only an owner does that.
		if !required && step == "done" && !me.IsOwner {
			return forbidden("Only an owner closes organization setup")
		}
		// Once setup is finished, the earlier steps are only read: nothing to record.
		if required || step == "done" {
			before, err := q.OrgSetupStep(ctx)
			if err != nil {
				return err
			}
			now, err := q.AdvanceOrgSetupStep(ctx, step)
			if err != nil {
				return err
			}
			// Each forward move is audited; a step already passed changes nothing.
			if now != before {
				if err := c.audit(ctx, q, "org_setup.step", "club_settings", "1", map[string]any{"step": before}, map[string]any{"step": now}); err != nil {
					return err
				}
			}
		}
		out, err = orgSetupProgress(ctx, q)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, out)
	return nil
}

// SignInEmailDTO is the caller's own school email, for organization setup: it is their
// sign-in email unless an admin has switched them to their personal one (UsesPersonal).
// Verified says the server enforces Cloudflare Access assertions: the email then comes from
// the caller's own sign-in and is shown read-only; without it (verification off, or report
// mode, where a request may carry no assertion) the caller types it.
type SignInEmailDTO struct {
	Email        *string `json:"email"`
	Verified     bool    `json:"verified"`
	UsesPersonal bool    `json:"usesPersonal"`
}

func (c *Ctx) signInEmailDTO(u *store.User) SignInEmailDTO {
	return SignInEmailDTO{Email: u.SchoolEmail, Verified: c.S.cfg.Access.Enforcing(), UsesPersonal: u.AccessUsePersonal}
}

// orgSetupSignInEmail reads leadership's own school email.
func (c *Ctx) orgSetupSignInEmail() error {
	if _, err := c.can(auth.ManageConnections); err != nil {
		return err
	}
	me, err := c.S.db.Read().UserByID(c.Context(), c.User.ID)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, c.signInEmailDTO(me))
	return nil
}

// orgSetupSignInEmailPut sets an owner's own school email by hand during organization setup.
// It is for an install without Access verification, where the server cannot learn the
// address from the sign-in. Only an owner may set their own (nobody else changes their own
// sign-in address), and only while setup is not finished: afterwards an owner uses the
// Officers page (PATCH /api/admin/users/:id), which holds the same rules. With verification
// on, an email that was captured is not replaced here, and a new one must be the address the
// request was verified for (userEmailPatch).
func (c *Ctx) orgSetupSignInEmailPut() error {
	if _, err := c.ownerIn(c.S.db.Read()); err != nil {
		return err
	}
	var ch emailChange
	if err := c.jsonBody(func(r *validate.Reader) {
		ch = emailChangeFields(r)
		// Only the school email is set here.
		ch.Personal, ch.UsePersonal = validate.Field[string]{}, validate.Field[bool]{}
	}); err != nil {
		return err
	}
	email := emailPtr(ch.School)
	if email == nil {
		return fieldIssue("schoolEmail", "Required: you will receive a one-time code at this address each time you sign in")
	}
	ctx := c.Context()
	var out SignInEmailDTO
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		me, err := c.ownerIn(q)
		if err != nil {
			return err
		}
		if required, err := orgSetupRequired(ctx, q); err != nil {
			return err
		} else if !required {
			return conflict("Organization setup is finished. Change your school email on the Officers page.")
		}
		if sameEmail(email, me.SchoolEmail) {
			out = c.signInEmailDTO(me)
			return nil
		}
		if c.S.cfg.Access.Enforcing() && me.SchoolEmail != nil {
			return conflict("Your school email is the address you signed in to Cloudflare with. To change it, edit your own record on the Officers page.")
		}
		patch, _, err := c.userEmailPatch(ctx, q, me, ch, true)
		if err != nil {
			return err
		}
		if err := q.UpdateUser(ctx, me.ID, patch, c.S.nowMs()); err != nil {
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
