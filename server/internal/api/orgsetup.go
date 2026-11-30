package api

import (
	"context"
	"strings"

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

// orgSetupMissing lists what completion still needs: a name, and a team besides Design.
func orgSetupMissing(ctx context.Context, q *store.Queries) ([]string, error) {
	missing := []string{}
	s, err := q.ClubSettings(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(s.OrgName) == "" {
		missing = append(missing, "orgName")
	}
	teams, err := q.OtherTeams(ctx)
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
		if len(missing) > 0 {
			e := fail(409, "org_setup_incomplete", "Name the organization and add at least one team before finishing")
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
