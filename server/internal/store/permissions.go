package store

import (
	"context"
	"database/sql"

	"officerdashboard/internal/auth"
)

func readPermissions(q *Queries, ctx context.Context, query, id string) ([]auth.Permission, error) {
	out := []auth.Permission{}
	err := iter(q.query(ctx, query, id)).each(func(rows *sql.Rows) error {
		var permission auth.Permission
		err := rows.Scan(&permission)
		out = append(out, permission)
		return err
	})
	return out, err
}

func (q *Queries) UserPermissions(ctx context.Context, user *User) ([]auth.Permission, error) {
	if !user.Active {
		return []auth.Permission{}, nil
	}
	if user.IsOwner {
		return auth.Permissions(), nil
	}
	return readPermissions(q, ctx, `SELECT DISTINCT p.permission FROM team_permissions p
		JOIN officer_subteams m ON m.subteam_id=p.subteam_id WHERE m.user_id=? ORDER BY p.permission`, user.ID)
}

func (q *Queries) TeamPermissions(ctx context.Context, teamID string) ([]auth.Permission, error) {
	return readPermissions(q, ctx, `SELECT permission FROM team_permissions WHERE subteam_id=? ORDER BY permission`, teamID)
}

func (q *Queries) SetTeamPermission(ctx context.Context, teamID string, permission auth.Permission, grant bool) error {
	if grant {
		return q.Exec(ctx, `INSERT INTO team_permissions(subteam_id,permission) VALUES(?,?) ON CONFLICT DO NOTHING`, teamID, permission)
	}
	return q.Exec(ctx, `DELETE FROM team_permissions WHERE subteam_id=? AND permission=?`, teamID, permission)
}
