package api

import (
	"context"
	"errors"
	"slices"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// TeamDTO is a team (a subteams row) with how many people are on it. A person on several
// teams counts on each.
type TeamDTO struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Members int    `json:"members"`
	// HandlesDesign: the team's members run the design desk.
	HandlesDesign bool              `json:"handlesDesign"`
	Permissions   []auth.Permission `json:"permissions"`
}

// maxTeamsPerPerson bounds a subteamIds list; no organization has this many teams.
const maxTeamsPerPerson = 50

// teamIDsField reads the teams of a person or invite: "subteamIds", an array of team ids.
// The single "subteamId" this replaced is still accepted for one release, as a list of
// one, when "subteamIds" is absent. set is false when neither key was sent. The list is
// returned without repeats, in the order sent.
func teamIDsField(r *validate.Reader, req bool) (ids []string, set bool) {
	switch {
	case r.Has("subteamIds"):
		ids = r.Strings("subteamIds", true, 1, maxTeamsPerPerson, nil, 64)
	case r.Has("subteamId"):
		if one := r.Str("subteamId", validate.S{Req: true, Min: 1, Max: 64}); one.Has() {
			ids = []string{one.V}
		}
	default:
		if req {
			r.Issues.Add("subteamIds", "Choose at least one team")
		}
		return nil, false
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, true
}

// teamsExist answers a validation error on subteamIds when any id is not a team.
func teamsExist(ctx context.Context, q *store.Queries, ids []string) error {
	for _, id := range ids {
		ok, err := q.SubteamExists(ctx, id)
		if err != nil {
			return err
		}
		if !ok {
			issues := &validate.Issues{}
			issues.Add("subteamIds", "Team not found")
			return validationError(issues)
		}
	}
	return nil
}

// setTeams stores a person's teams. Teams grant permissions and an agent never manages
// access, so a save through an agent may not change them.
func (c *Ctx) setTeams(q *store.Queries, userID string, teams []string) error {
	if c.Agent != "" {
		had, err := q.UserSubteams(c.Context(), userID)
		if err != nil {
			return err
		}
		if !sameTeams(had, teams) {
			return forbidden("Teams can only be changed in the dashboard, not through an agent")
		}
	}
	return q.SetUserSubteams(c.Context(), userID, teams)
}

// sameTeams reports whether two team lists hold the same teams, in any order.
func sameTeams(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, id := range a {
		if !slices.Contains(b, id) {
			return false
		}
	}
	return true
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
	case errors.Is(err, store.ErrLastTeam):
		return fail(409, "last_team", "Keep at least one team")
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
			permissions, err := q.TeamPermissions(c.Context(), t.ID)
			if err != nil {
				return err
			}
			out[i] = TeamDTO{ID: t.ID, Name: t.Name, Members: members[t.ID], HandlesDesign: t.HandlesDesign, Permissions: permissions}
		}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"subteams": out})
	return nil
}

// teamBody reads {name, handlesDesign}. Length and uniqueness of the name are the store's
// to judge, after trimming. A new team needs a name; a change needs at least one field.
func (c *Ctx) teamBody(create bool) (store.SubteamPatch, error) {
	var p store.SubteamPatch
	err := c.jsonBody(func(r *validate.Reader) {
		if name := r.Str("name", validate.S{Req: create, Trim: true, Min: 1, Max: store.TeamNameMax}); name.Set {
			p.Name = &name.V
		}
		if design := r.BoolField("handlesDesign"); design.Set {
			p.HandlesDesign = &design.V
		}
		if !create && p.Name == nil && p.HandlesDesign == nil {
			r.Issues.Add("name", "Send a name, handlesDesign, or both")
		}
	})
	return p, err
}

func (c *Ctx) subteamCreate() error {
	if _, err := c.can(auth.ManageTeams); err != nil {
		return err
	}
	body, err := c.teamBody(true)
	if err != nil {
		return err
	}
	ctx := c.Context()
	var team *store.Subteam
	var permissions []auth.Permission
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.ManageTeams); err != nil {
			return err
		}
		if body.HandlesDesign != nil && *body.HandlesDesign {
			if err := c.canGrantTeamPermission(q, auth.HandlesDesign); err != nil {
				return err
			}
		}
		if team, err = q.CreateSubteam(ctx, auth.UUID(), *body.Name, body.HandlesDesign != nil && *body.HandlesDesign); err != nil {
			return teamError(err, store.SubteamUse{})
		}
		permissions, err = q.TeamPermissions(ctx, team.ID)
		if err != nil {
			return err
		}
		return c.audit(ctx, q, "subteam.created", "subteam", team.ID, nil, team)
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 201, map[string]any{"subteam": TeamDTO{ID: team.ID, Name: team.Name, HandlesDesign: team.HandlesDesign, Permissions: permissions}})
	return nil
}

// subteamRename changes a team's name, its "handles design requests" switch, or both.
func (c *Ctx) subteamRename() error {
	if _, err := c.can(auth.ManageTeams); err != nil {
		return err
	}
	body, err := c.teamBody(false)
	if err != nil {
		return err
	}
	ctx := c.Context()
	id := c.R.PathValue("id")
	var out TeamDTO
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.ManageTeams); err != nil {
			return err
		}
		before, err := q.SubteamByID(ctx, id)
		if err != nil {
			return teamError(err, store.SubteamUse{})
		}
		if body.HandlesDesign != nil && *body.HandlesDesign != before.HandlesDesign {
			if err := c.canGrantTeamPermission(q, auth.HandlesDesign); err != nil {
				return err
			}
		}
		team, err := q.UpdateSubteam(ctx, id, body)
		if err != nil {
			return teamError(err, store.SubteamUse{})
		}
		use, err := q.SubteamUsage(ctx, id)
		if err != nil {
			return err
		}
		permissions, err := q.TeamPermissions(ctx, id)
		if err != nil {
			return err
		}
		out = TeamDTO{ID: team.ID, Name: team.Name, Members: use.Profiles, HandlesDesign: team.HandlesDesign, Permissions: permissions}
		action := "subteam.renamed"
		if before.Name == team.Name {
			action = "subteam.updated"
		}
		return c.audit(ctx, q, action, "subteam", id, before, team)
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"subteam": out})
	return nil
}

// subteamDelete removes a team. One still in use answers 409 team_in_use with the counts,
// unless ?reassignTo=<team id> says where its events go, and which team people and invites
// with no other team get.
func (c *Ctx) subteamDelete() error {
	if _, err := c.can(auth.ManageTeams); err != nil {
		return err
	}
	ctx := c.Context()
	id, to := c.R.PathValue("id"), c.R.URL.Query().Get("reassignTo")
	var messages []optionalDM
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		actor, err := c.canIn(q, auth.ManageTeams)
		if err != nil {
			return err
		}
		before, err := q.SubteamByID(ctx, id)
		if err != nil {
			return teamError(err, store.SubteamUse{})
		}
		if to != "" {
			if err := canAssignTeams(ctx, q, actor, nil, []string{to}); err != nil {
				return err
			}
		}
		messages = c.deletedTeamDMs(q, id, to)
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
	c.deliverDiscordDMs(messages)
	c.W.Header().Set("Cache-Control", "no-store")
	c.W.WriteHeader(204)
	return nil
}
