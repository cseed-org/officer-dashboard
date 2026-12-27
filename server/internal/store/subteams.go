package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"officerdashboard/internal/auth"
)

// Teams live in subteams. Their permissions live in team_permissions, including
// Handles design requests. People can belong to several teams through officer_subteams.

// TeamNameMax is the longest team name, in characters.
const TeamNameMax = 60

var (
	// ErrTeamName: the name is empty or longer than TeamNameMax once trimmed.
	ErrTeamName = errors.New("team name must be 1 to 60 characters")
	// ErrTeamNameTaken: another team already has the name, ignoring letter case.
	ErrTeamNameTaken = errors.New("team name taken")
	// ErrLastTeam: the only team cannot be removed once organization setup is complete.
	ErrLastTeam = errors.New("last team")
	// ErrTeamInUse: the team still has people, invites or events, and no team to move them to.
	ErrTeamInUse = errors.New("team in use")
	// ErrTeamReassign: the team to move everything to is missing or is the one being removed.
	ErrTeamReassign = errors.New("reassign target not found")
)

// SubteamUse counts what still points at a team.
type SubteamUse struct {
	Profiles         int `json:"profiles"`
	Invites          int `json:"invites"`
	Events           int `json:"events"`
	CalendarInvitees int `json:"calendarInvitees"`
}

// Total is everything that would be left pointing at a removed team.
func (u SubteamUse) Total() int { return u.Profiles + u.Invites + u.Events + u.CalendarInvitees }

// SubteamByID returns ErrNotFound for an unknown id.
func (q *Queries) SubteamByID(ctx context.Context, id string) (*Subteam, error) {
	var t Subteam
	if err := q.q.QueryRowContext(ctx, `SELECT id,name,EXISTS(SELECT 1 FROM team_permissions WHERE subteam_id=subteams.id AND permission=?) FROM subteams WHERE id=?`, auth.HandlesDesign, id).Scan(&t.ID, &t.Name, &t.HandlesDesign); err != nil {
		return nil, notFound(err)
	}
	return &t, nil
}

// teamName trims and checks a name. No name is reserved.
func (q *Queries) teamName(ctx context.Context, name, exceptID string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > TeamNameMax {
		return "", ErrTeamName
	}
	// NOCASE folds ASCII letters only.
	taken, err := q.exists(ctx, `subteams WHERE name = ? COLLATE NOCASE AND id <> ?`, name, exceptID)
	if err != nil {
		return "", err
	}
	if taken {
		return "", ErrTeamNameTaken
	}
	return name, nil
}

// CreateSubteam adds a team. The name is trimmed, 1 to 60 characters, and unique ignoring case.
func (q *Queries) CreateSubteam(ctx context.Context, id, name string, handlesDesign bool) (*Subteam, error) {
	name, err := q.teamName(ctx, name, "")
	if err != nil {
		return nil, err
	}
	if err := q.Exec(ctx, `INSERT INTO subteams(id,name) VALUES(?,?)`, id, name); err != nil {
		return nil, err
	}
	if handlesDesign {
		if err := q.SetTeamPermission(ctx, id, auth.HandlesDesign, true); err != nil {
			return nil, err
		}
	}
	return &Subteam{ID: id, Name: name, HandlesDesign: handlesDesign}, nil
}

// SubteamPatch carries a team name change or an update to its design permission.
type SubteamPatch struct {
	Name          *string
	HandlesDesign *bool
}

// UpdateSubteam renames a team (under the same rules as CreateSubteam; changing only the
// letter case of its own name is allowed) and sets its design switch.
func (q *Queries) UpdateSubteam(ctx context.Context, id string, p SubteamPatch) (*Subteam, error) {
	cur, err := q.SubteamByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.Name != nil {
		if cur.Name, err = q.teamName(ctx, *p.Name, id); err != nil {
			return nil, err
		}
	}
	if p.HandlesDesign != nil {
		if err := q.SetTeamPermission(ctx, id, auth.HandlesDesign, *p.HandlesDesign); err != nil {
			return nil, err
		}
		cur.HandlesDesign = *p.HandlesDesign
	}
	if err := q.Exec(ctx, `UPDATE subteams SET name=? WHERE id=?`, cur.Name, id); err != nil {
		return nil, err
	}
	return cur, nil
}

// SubteamUsage counts the people, invites (open group invites too), events and calendar invitees on a team.
func (q *Queries) SubteamUsage(ctx context.Context, id string) (SubteamUse, error) {
	var u SubteamUse
	err := q.q.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM officer_subteams WHERE subteam_id=?1),
 (SELECT count(*) FROM invite_subteams WHERE subteam_id=?1)
  + (SELECT count(*) FROM invite_group_subteams m JOIN invite_groups g ON g.id=m.group_id WHERE m.subteam_id=?1 AND g.ended_at IS NULL),
 (SELECT count(*) FROM events WHERE host_subteam_id=?1 OR id IN (SELECT event_id FROM event_host_teams WHERE subteam_id=?1)),
 (SELECT count(*) FROM org_cal_invitees WHERE kind='subteam' AND ref=?1)`, id).Scan(&u.Profiles, &u.Invites, &u.Events, &u.CalendarInvitees)
	return u, err
}

// SubteamMembers counts the people on each team, by team id. A person on several teams
// counts on each.
func (q *Queries) SubteamMembers(ctx context.Context) (map[string]int, error) {
	out := map[string]int{}
	err := iter(q.q.QueryContext(ctx, `SELECT subteam_id,count(*) FROM officer_subteams GROUP BY subteam_id`)).each(func(rows *sql.Rows) error {
		var id string
		var n int
		err := rows.Scan(&id, &n)
		out[id] = n
		return err
	})
	return out, err
}

// TeamCount counts the teams.
func (q *Queries) TeamCount(ctx context.Context) (int, error) {
	var n int
	err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM subteams`).Scan(&n)
	return n, err
}

// DeleteSubteam removes a team. The last remaining team stays once organization setup is
// complete. A team still in use needs reassignTo: people and invites that would be left
// with no team get that team, the others just lose this one, and its events and calendar
// invitees move there. Call it inside a write transaction, so the move and the delete land
// together. The usage it found is returned, also with ErrTeamInUse.
func (q *Queries) DeleteSubteam(ctx context.Context, id, reassignTo string) (SubteamUse, error) {
	var use SubteamUse
	if _, err := q.SubteamByID(ctx, id); err != nil {
		return use, err
	}
	teams, err := q.TeamCount(ctx)
	if err != nil {
		return use, err
	}
	if teams <= 1 {
		done, err := q.OrgSetupCompletedAt(ctx)
		if err != nil {
			return use, err
		}
		if done != nil {
			return use, ErrLastTeam
		}
	}
	if use, err = q.SubteamUsage(ctx, id); err != nil {
		return use, err
	}
	if reassignTo != "" {
		if reassignTo == id {
			return use, ErrTeamReassign
		}
		if _, err := q.SubteamByID(ctx, reassignTo); err != nil {
			if errors.Is(err, ErrNotFound) {
				return use, ErrTeamReassign
			}
			return use, err
		}
		for _, stmt := range []string{
			// Only someone whose one team this is moves; anyone with another team keeps those.
			`INSERT OR IGNORE INTO officer_subteams(user_id,subteam_id) SELECT a.user_id,?2 FROM officer_subteams a WHERE a.subteam_id=?1
 AND NOT EXISTS(SELECT 1 FROM officer_subteams b WHERE b.user_id=a.user_id AND b.subteam_id<>?1)`,
			`INSERT OR IGNORE INTO invite_subteams(invite_id,subteam_id) SELECT a.invite_id,?2 FROM invite_subteams a WHERE a.subteam_id=?1
 AND NOT EXISTS(SELECT 1 FROM invite_subteams b WHERE b.invite_id=a.invite_id AND b.subteam_id<>?1)`,
			`INSERT OR IGNORE INTO invite_group_subteams(group_id,subteam_id) SELECT a.group_id,?2 FROM invite_group_subteams a WHERE a.subteam_id=?1
 AND NOT EXISTS(SELECT 1 FROM invite_group_subteams b WHERE b.group_id=a.group_id AND b.subteam_id<>?1)`,
			`UPDATE events SET host_subteam_id=?2 WHERE host_subteam_id=?1`,
			`INSERT OR IGNORE INTO event_host_teams(event_id,subteam_id,position) SELECT event_id,?2,position FROM event_host_teams WHERE subteam_id=?1`,
			// ref has no foreign key and (event_id,kind,ref) is the primary key: an event that
			// already invites the target team keeps that one row.
			`INSERT OR IGNORE INTO org_cal_invitees(event_id,kind,ref) SELECT event_id,'subteam',?2 FROM org_cal_invitees WHERE kind='subteam' AND ref=?1`,
		} {
			if err := q.Exec(ctx, stmt, id, reassignTo); err != nil {
				return use, err
			}
		}
	} else if use.Total() > 0 {
		return use, ErrTeamInUse
	}
	for _, stmt := range []string{
		`DELETE FROM officer_subteams WHERE subteam_id=?`,
		`DELETE FROM invite_subteams WHERE subteam_id=?`,
		`DELETE FROM invite_group_subteams WHERE subteam_id=?`,
		`DELETE FROM org_cal_invitees WHERE kind='subteam' AND ref=?`,
		`DELETE FROM event_host_teams WHERE subteam_id=?`,
		`DELETE FROM subteams WHERE id=?`,
	} {
		if err := q.Exec(ctx, stmt, id); err != nil {
			return use, err
		}
	}
	return use, nil
}
