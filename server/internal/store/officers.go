package store

import (
	"context"
	"strings"
)

// Profile is an officer_profiles row with the person's teams. Optional text fields are nil
// when unset.
type Profile struct {
	UserID string
	// SubteamIDs are the person's teams (officer_subteams), ordered by team name. Read with
	// the row; written by SetUserSubteams, not SaveProfile.
	SubteamIDs    []string
	Phone         string
	Birthday      string
	PreferredName *string
	Pronouns      *string
	GradDate      *string
	Title         *string
	StartTerm     *string
	Team          *string
	LinkedIn      *string
	DeliveryMode  string
}

const profileCols = `user_id,phone,birthday,preferred_name,pronouns,grad_date,title,start_term,linkedin,calendar_delivery_mode,team`

func scanProfile(s interface{ Scan(...any) error }) (*Profile, error) {
	var p Profile
	err := s.Scan(&p.UserID, &p.Phone, &p.Birthday, &p.PreferredName, &p.Pronouns, &p.GradDate, &p.Title, &p.StartTerm, &p.LinkedIn, &p.DeliveryMode, &p.Team)
	return &p, err
}

func (q *Queries) ProfileByUser(ctx context.Context, userID string) (*Profile, error) {
	p, err := scanProfile(q.q.QueryRowContext(ctx, `SELECT `+profileCols+` FROM officer_profiles WHERE user_id=?`, userID))
	if err != nil {
		return nil, notFound(err)
	}
	if p.SubteamIDs, err = q.UserSubteams(ctx, userID); err != nil {
		return nil, err
	}
	return p, nil
}

// Profiles maps user ID to profile for everyone who has one.
func (q *Queries) Profiles(ctx context.Context) (map[string]Profile, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT `+profileCols+` FROM officer_profiles`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Profile{}
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		p.SubteamIDs = []string{}
		out[p.UserID] = *p
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	teams, err := q.teamSets(ctx, `SELECT m.user_id, m.subteam_id FROM officer_subteams m JOIN subteams t ON t.id = m.subteam_id ORDER BY t.name COLLATE NOCASE, t.id`)
	if err != nil {
		return nil, err
	}
	for id, ids := range teams {
		if p, ok := out[id]; ok {
			p.SubteamIDs = ids
			out[id] = p
		}
	}
	return out, nil
}

// teamSets runs a two-column (owner id, team id) query and groups the team ids by owner,
// in row order.
func (q *Queries) teamSets(ctx context.Context, query string, args ...any) (map[string][]string, error) {
	rows, err := q.q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var owner, team string
		if err := rows.Scan(&owner, &team); err != nil {
			return nil, err
		}
		out[owner] = append(out[owner], team)
	}
	return out, rows.Err()
}

// UserSubteams lists a person's team ids, ordered by team name. Empty for none.
func (q *Queries) UserSubteams(ctx context.Context, userID string) ([]string, error) {
	sets, err := q.teamSets(ctx, `SELECT m.user_id, m.subteam_id FROM officer_subteams m JOIN subteams t ON t.id = m.subteam_id WHERE m.user_id = ? ORDER BY t.name COLLATE NOCASE, t.id`, userID)
	if err != nil {
		return nil, err
	}
	if ids := sets[userID]; ids != nil {
		return ids, nil
	}
	return []string{}, nil
}

// SetUserSubteams replaces a person's teams with ids. Call it inside a write transaction.
func (q *Queries) SetUserSubteams(ctx context.Context, userID string, ids []string) error {
	if err := q.Exec(ctx, `DELETE FROM officer_subteams WHERE user_id=?`, userID); err != nil {
		return err
	}
	for _, id := range ids {
		if err := q.Exec(ctx, `INSERT OR IGNORE INTO officer_subteams(user_id,subteam_id) VALUES(?,?)`, userID, id); err != nil {
			return err
		}
	}
	return nil
}

// SaveProfile inserts or replaces the whole row. The person's teams are not part of it:
// see SetUserSubteams.
func (q *Queries) SaveProfile(ctx context.Context, p Profile) error {
	if p.DeliveryMode == "" {
		p.DeliveryMode = "ics"
	}
	return q.Exec(ctx, `INSERT INTO officer_profiles(`+profileCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET phone=excluded.phone,birthday=excluded.birthday,
		preferred_name=excluded.preferred_name,pronouns=excluded.pronouns,
		grad_date=excluded.grad_date,title=excluded.title,start_term=excluded.start_term,
		linkedin=excluded.linkedin,calendar_delivery_mode=excluded.calendar_delivery_mode,team=excluded.team`,
		p.UserID, p.Phone, p.Birthday, p.PreferredName, p.Pronouns, p.GradDate, p.Title, p.StartTerm, p.LinkedIn, p.DeliveryMode, p.Team)
}

// ProfilePatch is what a director may change on someone else's profile.
type ProfilePatch struct {
	Title Opt[string]
}

func (q *Queries) PatchProfile(ctx context.Context, userID string, p ProfilePatch) error {
	sets, args := []string{}, []any{}
	if p.Title.Set {
		sets, args = append(sets, "title=?"), append(args, p.Title.val())
	}
	if len(sets) == 0 {
		return nil
	}
	res, err := q.q.ExecContext(ctx, `UPDATE officer_profiles SET `+strings.Join(sets, ",")+` WHERE user_id=?`, append(args, userID)...)
	return oneRow(res, err)
}

func (q *Queries) SetDeliveryMode(ctx context.Context, userID, mode string) error {
	res, err := q.q.ExecContext(ctx, `UPDATE officer_profiles SET calendar_delivery_mode=? WHERE user_id=?`, mode, userID)
	return oneRow(res, err)
}

// GoogleToken is an officer's Google Calendar grant. AccountSub is the ID token's sub,
// Google's stable id for the account; every grant since V0.14.1 has one. AccountEmail is
// for display only.
type GoogleToken struct {
	UserID        string
	AccountSub    *string
	AccountEmail  *string
	SealedRefresh string
	SealedAccess  *string
	AccessExpires *int64
	ConnectedAt   int64
	// ClientID is the OAuth client that issued the grant (nil: stored before it was kept).
	ClientID *string
}

func (q *Queries) GoogleTokenFor(ctx context.Context, userID string) (*GoogleToken, error) {
	var t GoogleToken
	var exp *Ms
	var at Ms
	err := q.q.QueryRowContext(ctx, `SELECT user_id,account_sub,account_email,sealed_refresh_token,sealed_access_token,access_expires_at,connected_at,oauth_client_id FROM google_calendar_tokens WHERE user_id=?`, userID).
		Scan(&t.UserID, &t.AccountSub, &t.AccountEmail, &t.SealedRefresh, &t.SealedAccess, &exp, &at, &t.ClientID)
	if err != nil {
		return nil, notFound(err)
	}
	t.AccessExpires, t.ConnectedAt = msPtr(exp), int64(at)
	return &t, nil
}

func (q *Queries) SaveGoogleToken(ctx context.Context, t GoogleToken) error {
	return q.Exec(ctx, `INSERT INTO google_calendar_tokens(user_id,account_sub,account_email,sealed_refresh_token,sealed_access_token,access_expires_at,connected_at,oauth_client_id) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET account_sub=excluded.account_sub,account_email=excluded.account_email,sealed_refresh_token=excluded.sealed_refresh_token,
		sealed_access_token=excluded.sealed_access_token,access_expires_at=excluded.access_expires_at,connected_at=excluded.connected_at,oauth_client_id=excluded.oauth_client_id`,
		t.UserID, t.AccountSub, t.AccountEmail, t.SealedRefresh, t.SealedAccess, t.AccessExpires, t.ConnectedAt, t.ClientID)
}

func (q *Queries) UpdateGoogleAccess(ctx context.Context, userID, sealedAccess string, expires int64) error {
	return q.Exec(ctx, `UPDATE google_calendar_tokens SET sealed_access_token=?,access_expires_at=? WHERE user_id=?`, sealedAccess, expires, userID)
}

func (q *Queries) DeleteGoogleToken(ctx context.Context, userID string) error {
	return q.Exec(ctx, `DELETE FROM google_calendar_tokens WHERE user_id=?`, userID)
}
