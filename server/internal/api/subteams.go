package api

import (
	"errors"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// TeamDTO is a team (a subteams row) with how many officer profiles are on it.
type TeamDTO struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Members int    `json:"members"`
}

// teamError turns the store's team rules into the API's errors.
func teamError(err error, use store.SubteamUse) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return notFoundErr("Team not found")
	case errors.Is(err, store.ErrTeamName):
		issues := &validate.Issues{}
		issues.Add("name", "Use 1 to 60 characters")
		return validationError(issues)
	case errors.Is(err, store.ErrTeamNameTaken):
		return fail(409, "team_name_taken", "Another team already has that name")
	case errors.Is(err, store.ErrDesignTeamProtected):
		return fail(409, "design_team_protected", "The Design team runs the design desk: it can't be renamed or removed, and no other team can take its name")
	case errors.Is(err, store.ErrLastTeam):
		return fail(409, "last_team", "Keep at least one team besides Design")
	case errors.Is(err, store.ErrTeamInUse):
		e := fail(409, "team_in_use", "This team still has people, invites or events. Choose a team to move them to.")
		e.Details = use
		return e
	case errors.Is(err, store.ErrTeamReassign):
		issues := &validate.Issues{}
		issues.Add("reassignTo", "Choose another team to move everything to")
		return validationError(issues)
	}
	return err
}

func (c *Ctx) subteamsList() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var out []TeamDTO
	err := c.S.db.ReadTx(c.Context(), func(q *store.Queries) error {
		teams, err := q.Subteams(c.Context())
		if err != nil {
			return err
		}
		members, err := q.SubteamMembers(c.Context())
		if err != nil {
			return err
		}
		out = make([]TeamDTO, len(teams))
		for i, t := range teams {
			out[i] = TeamDTO{ID: t.ID, Name: t.Name, Members: members[t.ID]}
		}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"subteams": out})
	return nil
}

// teamName reads {name}. Length and uniqueness are the store's to judge, after trimming.
func (c *Ctx) teamName() (string, error) {
	var name string
	err := c.jsonBody(func(r *validate.Reader) {
		name = r.Str("name", validate.S{Req: true, Trim: true, Min: 1, Max: store.TeamNameMax}).V
	})
	return name, err
}

func (c *Ctx) subteamCreate() error {
	if _, err := c.requireLeadership(); err != nil {
		return err
	}
	name, err := c.teamName()
	if err != nil {
		return err
	}
	ctx := c.Context()
	var team *store.Subteam
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.requireLeadershipIn(q); err != nil {
			return err
		}
		if team, err = q.CreateSubteam(ctx, auth.UUID(), name); err != nil {
			return teamError(err, store.SubteamUse{})
		}
		return c.audit(ctx, q, "subteam.created", "subteam", team.ID, nil, team)
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 201, map[string]any{"subteam": TeamDTO{ID: team.ID, Name: team.Name}})
	return nil
}

func (c *Ctx) subteamRename() error {
	if _, err := c.requireLeadership(); err != nil {
		return err
	}
	name, err := c.teamName()
	if err != nil {
		return err
	}
	ctx := c.Context()
	id := c.R.PathValue("id")
	var out TeamDTO
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.requireLeadershipIn(q); err != nil {
			return err
		}
		before, err := q.SubteamByID(ctx, id)
		if err != nil {
			return teamError(err, store.SubteamUse{})
		}
		team, err := q.RenameSubteam(ctx, id, name)
		if err != nil {
			return teamError(err, store.SubteamUse{})
		}
		use, err := q.SubteamUsage(ctx, id)
		if err != nil {
			return err
		}
		out = TeamDTO{ID: team.ID, Name: team.Name, Members: use.Profiles}
		return c.audit(ctx, q, "subteam.renamed", "subteam", id, before, team)
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"subteam": out})
	return nil
}

// subteamDelete removes a team. One still in use answers 409 team_in_use with the counts,
// unless ?reassignTo=<team id> says where its people, invites and events go.
func (c *Ctx) subteamDelete() error {
	if _, err := c.requireLeadership(); err != nil {
		return err
	}
	ctx := c.Context()
	id, to := c.R.PathValue("id"), c.R.URL.Query().Get("reassignTo")
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.requireLeadershipIn(q); err != nil {
			return err
		}
		before, err := q.SubteamByID(ctx, id)
		if err != nil {
			return teamError(err, store.SubteamUse{})
		}
		use, err := q.DeleteSubteam(ctx, id, to)
		if err != nil {
			return teamError(err, use)
		}
		var after any
		if to != "" {
			after = map[string]any{"reassignedTo": to, "moved": use}
		}
		return c.audit(ctx, q, "subteam.deleted", "subteam", id, before, after)
	})
	if err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	c.W.WriteHeader(204)
	return nil
}
