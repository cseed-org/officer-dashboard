package api

import (
	"context"
	"slices"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

func (c *Ctx) can(permission auth.Permission) (*store.User, error) {
	u, err := c.officer()
	if err != nil {
		return nil, err
	}
	return checkPermission(c.Context(), c.S.db.Read(), u, permission)
}

// canIn reloads both the account and its effective permissions on the writer.
func (c *Ctx) canIn(q *store.Queries, permission auth.Permission) (*store.User, error) {
	u, err := c.officer()
	if err != nil {
		return nil, err
	}
	u, err = q.UserByID(c.Context(), u.ID)
	if err != nil {
		return nil, err
	}
	return checkPermission(c.Context(), q, u, permission)
}

// officerIn reads the caller's account again on the writer and refuses an inactive one.
func (c *Ctx) officerIn(q *store.Queries) error {
	u, err := q.UserByID(c.Context(), c.User.ID)
	if err == nil && !u.Active {
		return forbidden("Account inactive")
	}
	return err
}

// officerWrite is db.Write for an officer who is still active then (officerIn). A service token's
// caller checks the token and its creator with serviceTokenIn, and write checks Dobby.
func (c *Ctx) officerWrite(fn func(w *store.Queries) error) error {
	return c.write(func(w *store.Queries) error {
		if c.Token == nil {
			if err := c.officerIn(w); err != nil {
				return err
			}
		}
		return fn(w)
	})
}

func checkPermission(ctx context.Context, q *store.Queries, u *store.User, permission auth.Permission) (*store.User, error) {
	if !permission.Valid() {
		return nil, forbidden("Unknown permission")
	}
	permissions, err := q.UserPermissions(ctx, u)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(permissions, permission) {
		return nil, forbidden("Requires permission: " + string(permission))
	}
	return u, nil
}

func (c *Ctx) has(permission auth.Permission) bool {
	_, err := c.can(permission)
	return err == nil
}

func (c *Ctx) hasIn(q *store.Queries, permission auth.Permission) bool {
	_, err := c.canIn(q, permission)
	return err == nil
}

func hasPermission(ctx context.Context, q *store.Queries, user *store.User, permission auth.Permission) bool {
	if user == nil {
		return false
	}
	_, err := checkPermission(ctx, q, user, permission)
	return err == nil
}

func (c *Ctx) canManageConnections(q *store.Queries) (*store.User, error) {
	if c.Agent != "" || c.Token != nil {
		return nil, forbidden("Connections require a browser session")
	}
	return c.canIn(q, auth.ManageConnections)
}

func (c *Ctx) canGrantTeamPermission(q *store.Queries, permission auth.Permission) error {
	user, err := c.canIn(q, auth.Admin)
	if err != nil {
		return err
	}
	_, err = checkPermission(c.Context(), q, user, permission)
	return err
}

func (c *Ctx) teamPermissionGrant() error  { return c.teamPermissionChange(true) }
func (c *Ctx) teamPermissionRevoke() error { return c.teamPermissionChange(false) }

func (c *Ctx) teamPermissionChange(grant bool) error {
	if _, err := c.can(auth.Admin); err != nil {
		return err
	}
	id := c.R.PathValue("id")
	permission := auth.Permission(c.R.PathValue("permission"))
	if !permission.Valid() {
		return badRequest("Unknown team permission")
	}
	ctx := c.Context()
	var permissions []auth.Permission
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if err := c.canGrantTeamPermission(q, permission); err != nil {
			return err
		}
		team, err := q.SubteamByID(ctx, id)
		if err != nil {
			return teamError(err, store.SubteamUse{})
		}
		before, err := q.TeamPermissions(ctx, id)
		if err != nil {
			return err
		}
		permissions = before
		if slices.Contains(before, permission) == grant {
			return nil
		}
		if err := q.SetTeamPermission(ctx, id, permission, grant); err != nil {
			return err
		}
		permissions, err = q.TeamPermissions(ctx, id)
		if err != nil {
			return err
		}
		return c.audit(ctx, q, "subteam.permissions_updated", "subteam", id,
			map[string]any{"name": team.Name, "permissions": before}, map[string]any{"name": team.Name, "permissions": permissions})
	})
	if err != nil {
		return err
	}
	if grant {
		writeJSON(c.W, 200, map[string]any{"permissions": permissions})
	} else {
		c.W.WriteHeader(204)
	}
	return nil
}

func canAssignTeams(ctx context.Context, q *store.Queries, actor *store.User, had, want []string) error {
	if actor.IsOwner {
		return nil
	}
	held, err := q.UserPermissions(ctx, actor)
	if err != nil {
		return err
	}
	for _, team := range want {
		if slices.Contains(had, team) {
			continue
		}
		powers, err := q.TeamPermissions(ctx, team)
		if err != nil {
			return err
		}
		for _, power := range powers {
			if !slices.Contains(held, power) {
				return forbidden("Cannot assign a team with a permission you do not hold")
			}
		}
	}
	return nil
}
