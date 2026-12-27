package store

import (
	"context"
	"database/sql"
	"errors"
)

// Group invites (migration 0071): one link for a list of people. Whoever has the link joins as the
// person whose email Cloudflare Access verified for them. The rules are in internal/api
// (invite_groups.go, invite_group_join.go).

// InviteGroup is one link. It is open until EndedAt; past ExpiresAt it lets nobody in, also
// before EndInviteGroup has run.
type InviteGroup struct {
	ID, CreatedBy string
	SubteamIDs    []string
	ExpiresAt     int64
	CreatedAt     int64
	EndedAt       *int64
	EndReason     *string // expired | turned_off
	// NeverJoined is how many people still waited when it ended.
	NeverJoined int
	People      []GroupPerson
}

// GroupPerson is waiting (Name and Email) or has joined (JoinedAt and UserID, with the account's
// Name and no Email).
type GroupPerson struct {
	ID        string
	Name      string
	Email     *string
	CreatedAt int64
	JoinedAt  *int64
	UserID    *string
}

// Live reports whether the group still lets people in at now.
func (g *InviteGroup) Live(now int64) bool { return g.EndedAt == nil && g.ExpiresAt > now }

// Waiting are the people who haven't joined.
func (g *InviteGroup) Waiting() []GroupPerson {
	out := []GroupPerson{}
	for _, p := range g.People {
		if p.JoinedAt == nil {
			out = append(out, p)
		}
	}
	return out
}

const inviteGroupCols = `id,created_by,expires_at,created_at,ended_at,end_reason,never_joined`

func (q *Queries) inviteGroups(ctx context.Context, where string, args ...any) ([]InviteGroup, error) {
	out := []InviteGroup{}
	if err := iter(q.q.QueryContext(ctx, `SELECT `+inviteGroupCols+` FROM invite_groups WHERE `+where, args...)).each(func(rows *sql.Rows) error {
		g := InviteGroup{SubteamIDs: []string{}, People: []GroupPerson{}}
		err := rows.Scan(&g.ID, &g.CreatedBy, &g.ExpiresAt, &g.CreatedAt, &g.EndedAt, &g.EndReason, &g.NeverJoined)
		out = append(out, g)
		return err
	}); err != nil {
		return nil, err
	}
	for i := range out {
		g := &out[i]
		teams, err := q.teamSets(ctx, `SELECT m.group_id, m.subteam_id FROM invite_group_subteams m JOIN subteams t ON t.id = m.subteam_id WHERE m.group_id = ?`+teamsOrder, g.ID)
		if err != nil {
			return nil, err
		}
		if ids := teams[g.ID]; ids != nil {
			g.SubteamIDs = ids
		}
		if err := iter(q.q.QueryContext(ctx, `SELECT p.id, coalesce(p.name,u.name,''), p.email, p.created_at, p.joined_at, p.user_id
 FROM invite_group_people p LEFT JOIN users u ON u.id=p.user_id WHERE p.group_id=? ORDER BY p.rowid`, g.ID)).each(func(rows *sql.Rows) error {
			var p GroupPerson
			err := rows.Scan(&p.ID, &p.Name, &p.Email, &p.CreatedAt, &p.JoinedAt, &p.UserID)
			g.People = append(g.People, p)
			return err
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// InviteGroups lists the open groups and those that ended after endedSince, newest first.
func (q *Queries) InviteGroups(ctx context.Context, endedSince int64) ([]InviteGroup, error) {
	return q.inviteGroups(ctx, `ended_at IS NULL OR ended_at > ? ORDER BY ended_at IS NOT NULL, created_at DESC, id`, endedSince)
}

func (q *Queries) oneInviteGroup(ctx context.Context, where string, arg any) (*InviteGroup, error) {
	found, err := q.inviteGroups(ctx, where, arg)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, ErrNotFound
	}
	return &found[0], nil
}

// InviteGroupByID returns ErrNotFound for an unknown id.
func (q *Queries) InviteGroupByID(ctx context.Context, id string) (*InviteGroup, error) {
	return q.oneInviteGroup(ctx, `id=?`, id)
}

// InviteGroupByToken finds a group by the SHA-256 of its link's token.
func (q *Queries) InviteGroupByToken(ctx context.Context, tokenHash string) (*InviteGroup, error) {
	return q.oneInviteGroup(ctx, `token_hash=?`, tokenHash)
}

// OverdueInviteGroups are the open groups whose time is over at now.
func (q *Queries) OverdueInviteGroups(ctx context.Context, now int64) ([]InviteGroup, error) {
	return q.inviteGroups(ctx, `ended_at IS NULL AND expires_at <= ? ORDER BY expires_at, id`, now)
}

// SealedGroupToken is the encrypted token of an open group's link; ErrNotFound once it has ended.
func (q *Queries) SealedGroupToken(ctx context.Context, id string) (string, error) {
	var sealed string
	err := q.q.QueryRowContext(ctx, `SELECT sealed_token FROM invite_groups WHERE id=? AND ended_at IS NULL`, id).Scan(&sealed)
	return sealed, notFound(err)
}

// InsertInviteGroup stores a group with its teams; AddGroupPerson adds its people.
func (q *Queries) InsertInviteGroup(ctx context.Context, g InviteGroup, tokenHash, sealedToken string) error {
	if err := q.Exec(ctx, `INSERT INTO invite_groups(id,created_by,token_hash,sealed_token,expires_at,created_at) VALUES(?,?,?,?,?,?)`,
		g.ID, g.CreatedBy, tokenHash, sealedToken, g.ExpiresAt, g.CreatedAt); err != nil {
		return err
	}
	return q.replaceTeams(ctx, "invite_group_subteams", "group_id", g.ID, g.SubteamIDs)
}

// AddGroupPerson adds someone who waits.
func (q *Queries) AddGroupPerson(ctx context.Context, groupID string, p GroupPerson) error {
	return q.Exec(ctx, `INSERT INTO invite_group_people(id,group_id,name,email,created_at) VALUES(?,?,?,?,?)`, p.ID, groupID, p.Name, p.Email, p.CreatedAt)
}

// UpdateGroupPerson changes someone who waits; ErrNotFound when they joined or are gone.
func (q *Queries) UpdateGroupPerson(ctx context.Context, groupID, id, name, email string) error {
	res, err := q.q.ExecContext(ctx, `UPDATE invite_group_people SET name=?, email=? WHERE id=? AND group_id=? AND joined_at IS NULL`, name, email, id, groupID)
	return oneRow(res, err)
}

// RemoveGroupPerson removes someone who waits; ErrNotFound when they joined or are gone.
func (q *Queries) RemoveGroupPerson(ctx context.Context, groupID, id string) error {
	res, err := q.q.ExecContext(ctx, `DELETE FROM invite_group_people WHERE id=? AND group_id=? AND joined_at IS NULL`, id, groupID)
	return oneRow(res, err)
}

// SetGroupExpiry moves the end of an open group.
func (q *Queries) SetGroupExpiry(ctx context.Context, id string, expiresAt int64) error {
	res, err := q.q.ExecContext(ctx, `UPDATE invite_groups SET expires_at=? WHERE id=? AND ended_at IS NULL`, expiresAt, id)
	return oneRow(res, err)
}

// EndInviteGroup ends an open group: it deletes whoever still waits and erases the link. The
// officers who joined aren't touched. ErrNotFound when it had ended.
func (q *Queries) EndInviteGroup(ctx context.Context, id, reason string, now int64) error {
	res, err := q.q.ExecContext(ctx, `UPDATE invite_groups SET ended_at=?1, end_reason=?2, sealed_token=NULL,
 never_joined=(SELECT count(*) FROM invite_group_people WHERE group_id=?3 AND joined_at IS NULL) WHERE id=?3 AND ended_at IS NULL`, now, reason, id)
	if err := oneRow(res, err); err != nil {
		return err
	}
	return q.Exec(ctx, `DELETE FROM invite_group_people WHERE group_id=? AND joined_at IS NULL`, id)
}

// ClaimGroupPerson marks someone as joined, once: ErrNotFound when they had. It frees their email
// for the account, which SetGroupPersonUser then names, all in one transaction.
func (q *Queries) ClaimGroupPerson(ctx context.Context, id string, now int64) error {
	res, err := q.q.ExecContext(ctx, `UPDATE invite_group_people SET joined_at=?, name=NULL, email=NULL WHERE id=? AND joined_at IS NULL`, now, id)
	return oneRow(res, err)
}

// SetGroupPersonUser records the account a claimed person got.
func (q *Queries) SetGroupPersonUser(ctx context.Context, id, userID string) error {
	res, err := q.q.ExecContext(ctx, `UPDATE invite_group_people SET user_id=? WHERE id=? AND joined_at IS NOT NULL AND user_id IS NULL`, userID, id)
	return oneRow(res, err)
}

// Why an email can't be added to a group (EmailTaken.Kind).
const (
	TakenByOfficer    = "officer"     // an account that is on
	TakenByAccountOff = "account_off" // an account that is off, a former officer's included
	TakenByInvite     = "invited"     // an invite nobody accepted, also an expired one
	TakenByGroup      = "in_group"    // someone waiting in a group
)

// EmailTaken is who an email already stands for.
type EmailTaken struct {
	Kind    string
	UserID  string // of an account
	GroupID string // of someone waiting in a group
}

// GroupEmailTaken looks an email up among accounts, open invites and the people waiting in a group,
// except the person exceptID. An account's old contact email counts too, as it was typed (trimmed and
// in any case). Unlike AccessEmailHolder it also finds an account or invite by an
// email it doesn't sign in with: the same person needs no second account. nil when nobody has it.
func (q *Queries) GroupEmailTaken(ctx context.Context, email, exceptID string) (*EmailTaken, error) {
	var t EmailTaken
	err := q.q.QueryRowContext(ctx, `SELECT kind, user_id, group_id FROM (
 SELECT CASE active WHEN 1 THEN 'officer' ELSE 'account_off' END AS kind, id AS user_id, '' AS group_id, CASE active WHEN 1 THEN 0 ELSE 1 END AS n FROM users WHERE ?1 IN (access_email,school_email,personal_email,lower(trim(email,char(9,10,13,32))))
 UNION ALL SELECT 'invited', '', '', 2 FROM invites WHERE accepted_at IS NULL AND ?1 IN (access_email,school_email,personal_email)
 UNION ALL SELECT 'in_group', '', group_id, 3 FROM invite_group_people WHERE email=?1 AND id<>?2) ORDER BY n LIMIT 1`, email, exceptID).Scan(&t.Kind, &t.UserID, &t.GroupID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &t, err
}

// accessGroupPeople are the waiting people of the open groups, as the Access sync reads invites.
func (q *Queries) accessGroupPeople(ctx context.Context) ([]AccessInvite, error) {
	out := []AccessInvite{}
	err := iter(q.q.QueryContext(ctx, `SELECT g.id, p.id, p.name, p.email, g.created_by, u.name, g.expires_at, p.created_at
 FROM invite_group_people p JOIN invite_groups g ON g.id=p.group_id LEFT JOIN users u ON u.id=g.created_by
 WHERE p.joined_at IS NULL AND g.ended_at IS NULL ORDER BY p.created_at, p.id`)).each(func(rows *sql.Rows) error {
		var i AccessInvite
		err := rows.Scan(&i.GroupID, &i.PersonID, &i.Name, &i.Email, &i.InvitedBy, &i.InvitedByName, &i.ExpiresAt, &i.CreatedAt)
		out = append(out, i)
		return err
	})
	return out, err
}

// ResealGroupLinks passes the token of every open group through reseal, as ResealGoogleTokens
// does for Google tokens. One that can't be opened stays: its link still works, it only can't be shown.
func (q *Queries) ResealGroupLinks(ctx context.Context, reseal func(sealed string) (out string, changed, ok bool)) error {
	sealed, err := q.texts(ctx, `SELECT sealed_token FROM invite_groups WHERE sealed_token IS NOT NULL`)
	if err != nil {
		return err
	}
	for _, old := range sealed {
		if next, changed, ok := reseal(old); ok && changed {
			if err := q.Exec(ctx, `UPDATE invite_groups SET sealed_token=? WHERE sealed_token=?`, next, old); err != nil {
				return err
			}
		}
	}
	return nil
}
