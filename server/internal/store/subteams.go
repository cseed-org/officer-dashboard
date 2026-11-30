package store

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

// Teams are the subteams table. Leadership creates, renames and removes them; the Design
// team is fixed, because design-desk powers follow the team named "Design" (design.go).

// DesignTeamName is the team whose members run the design desk. Matched ignoring case.
const DesignTeamName = "Design"

// TeamNameMax is the longest team name, in characters.
const TeamNameMax = 60

var (
	// ErrTeamName: the name is empty or longer than TeamNameMax once trimmed.
	ErrTeamName = errors.New("team name must be 1 to 60 characters")
	// ErrTeamNameTaken: another team already has the name, ignoring letter case.
	ErrTeamNameTaken = errors.New("team name taken")
	// ErrDesignTeamProtected: the Design team cannot be renamed or removed, and no other
	// team may take its name.
	ErrDesignTeamProtected = errors.New("the Design team is protected")
	// ErrLastTeam: the only team besides Design cannot be removed.
	ErrLastTeam = errors.New("last team")
	// ErrTeamInUse: the team still has people, invites or events, and no team to move them to.
	ErrTeamInUse = errors.New("team in use")
	// ErrTeamReassign: the team to move everything to is missing or is the one being removed.
	ErrTeamReassign = errors.New("reassign target not found")
)

// IsDesignTeam reports whether name is the Design team's, in any letter case.
func IsDesignTeam(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), DesignTeamName)
}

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
	if err := q.q.QueryRowContext(ctx, `SELECT id,name FROM subteams WHERE id=?`, id).Scan(&t.ID, &t.Name); err != nil {
		return nil, notFound(err)
	}
	return &t, nil
}

// teamName trims and checks a name, and refuses the Design team's.
func (q *Queries) teamName(ctx context.Context, name, exceptID string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > TeamNameMax {
		return "", ErrTeamName
	}
	if IsDesignTeam(name) {
		return "", ErrDesignTeamProtected
	}
	var taken int
	// NOCASE folds ASCII letters, the same rule the design desk matches its team name by.
	if err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM subteams WHERE name = ? COLLATE NOCASE AND id <> ?`, name, exceptID).Scan(&taken); err != nil {
		return "", err
	}
	if taken > 0 {
		return "", ErrTeamNameTaken
	}
	return name, nil
}

// CreateSubteam adds a team. The name is trimmed, 1 to 60 characters, and unique ignoring case.
func (q *Queries) CreateSubteam(ctx context.Context, id, name string) (*Subteam, error) {
	name, err := q.teamName(ctx, name, "")
	if err != nil {
		return nil, err
	}
	if err := q.Exec(ctx, `INSERT INTO subteams(id,name) VALUES(?,?)`, id, name); err != nil {
		return nil, err
	}
	return &Subteam{ID: id, Name: name}, nil
}

// RenameSubteam renames a team under the same rules as CreateSubteam. Changing only the
// letter case of a team's own name is allowed.
func (q *Queries) RenameSubteam(ctx context.Context, id, name string) (*Subteam, error) {
	cur, err := q.SubteamByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if IsDesignTeam(cur.Name) {
		return nil, ErrDesignTeamProtected
	}
	if name, err = q.teamName(ctx, name, id); err != nil {
		return nil, err
	}
	if err := q.Exec(ctx, `UPDATE subteams SET name=? WHERE id=?`, name, id); err != nil {
		return nil, err
	}
	return &Subteam{ID: id, Name: name}, nil
}

// SubteamUsage counts the profiles, invites, events and calendar invitees on a team.
func (q *Queries) SubteamUsage(ctx context.Context, id string) (SubteamUse, error) {
	var u SubteamUse
	err := q.q.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM officer_profiles WHERE subteam_id=?1),
 (SELECT count(*) FROM invites WHERE subteam_id=?1),
 (SELECT count(*) FROM events WHERE host_subteam_id=?1),
 (SELECT count(*) FROM org_cal_invitees WHERE kind='subteam' AND ref=?1)`, id).Scan(&u.Profiles, &u.Invites, &u.Events, &u.CalendarInvitees)
	return u, err
}

// SubteamMembers counts the officer profiles on each team, by team id.
func (q *Queries) SubteamMembers(ctx context.Context) (map[string]int, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT subteam_id,count(*) FROM officer_profiles GROUP BY subteam_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// OtherTeams counts the teams besides Design.
func (q *Queries) OtherTeams(ctx context.Context) (int, error) {
	var n int
	err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM subteams WHERE name <> ? COLLATE NOCASE`, DesignTeamName).Scan(&n)
	return n, err
}

// DeleteSubteam removes a team. Design, and the only team besides Design, stay. A team
// still in use needs reassignTo: its profiles, invites, events and calendar invitees move
// there first. Call it inside a write transaction, so the move and the delete land together.
// The usage it found is returned, also with ErrTeamInUse.
func (q *Queries) DeleteSubteam(ctx context.Context, id, reassignTo string) (SubteamUse, error) {
	var use SubteamUse
	cur, err := q.SubteamByID(ctx, id)
	if err != nil {
		return use, err
	}
	if IsDesignTeam(cur.Name) {
		return use, ErrDesignTeamProtected
	}
	others, err := q.OtherTeams(ctx)
	if err != nil {
		return use, err
	}
	if others <= 1 {
		return use, ErrLastTeam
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
			`UPDATE officer_profiles SET subteam_id=?2 WHERE subteam_id=?1`,
			`UPDATE invites SET subteam_id=?2 WHERE subteam_id=?1`,
			`UPDATE events SET host_subteam_id=?2 WHERE host_subteam_id=?1`,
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
	if err := q.Exec(ctx, `DELETE FROM org_cal_invitees WHERE kind='subteam' AND ref=?`, id); err != nil {
		return use, err
	}
	return use, q.Exec(ctx, `DELETE FROM subteams WHERE id=?`, id)
}
