package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strings"
)

// Ms is a millisecond timestamp column. Columns defaulted by SQLite itself hold REAL
// (unixepoch('subsec') * 1000), so Scan accepts both.
type Ms int64

func (m *Ms) Scan(v any) error {
	switch t := v.(type) {
	case int64:
		*m = Ms(t)
	case float64:
		*m = Ms(math.Round(t))
	case nil:
		*m = 0
	default:
		return fmt.Errorf("cannot scan %T into Ms", v)
	}
	return nil
}

// Opt is a patch value: Set means the field was supplied, Null that it was explicitly null.
type Opt[T any] struct {
	V    T
	Set  bool
	Null bool
}

// val is the SQL value for a Set option.
func (o Opt[T]) val() any {
	if o.Null {
		return nil
	}
	return o.V
}

// User is a users row.
type User struct {
	ID        string
	DiscordID string
	Name      string
	Email     *string
	// SchoolEmail and PersonalEmail are the person's own addresses. One of them is their
	// sign-in email: the school email, or the personal email while AccessUsePersonal is on.
	SchoolEmail       *string
	PersonalEmail     *string
	AccessUsePersonal bool
	// AccessEmail is where Cloudflare Access sends this person's sign-in PIN: the stored
	// result of the rule above (access_email.go). Read-only everywhere else.
	AccessEmail *string
	AvatarURL   *string
	IsOwner     bool
	Role        string // Legacy column retained for compatibility and the historical owner constraint.
	Active      bool
	Title       *string
	LastLoginAt *int64
	CreatedAt   Ms
	UpdatedAt   Ms
}

const userCols = `id, discord_id, name, email, school_email, personal_email, access_use_personal, access_email, avatar_url, role, is_owner, active, title, last_login_at, created_at, updated_at`

func scanUser(s interface{ Scan(...any) error }) (*User, error) {
	var u User
	var last *Ms
	if err := s.Scan(&u.ID, &u.DiscordID, &u.Name, &u.Email, &u.SchoolEmail, &u.PersonalEmail, &u.AccessUsePersonal, &u.AccessEmail, &u.AvatarURL, &u.Role, &u.IsOwner, &u.Active, &u.Title, &last, &u.CreatedAt, &u.UpdatedAt); err != nil {
		return nil, err
	}
	u.LastLoginAt = msPtr(last)
	return &u, nil
}

// UserByID returns ErrNotFound for an unknown id.
func (q *Queries) UserByID(ctx context.Context, id string) (*User, error) {
	u, err := scanUser(q.queryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
	return u, notFound(err)
}

// UserByDiscordID returns ErrNotFound for an unknown Discord account.
func (q *Queries) UserByDiscordID(ctx context.Context, discordID string) (*User, error) {
	u, err := scanUser(q.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE discord_id = ?`, discordID))
	return u, notFound(err)
}

// Users lists everyone in insertion order.
func (q *Queries) Users(ctx context.Context) ([]User, error) {
	var out []User
	err := iter(q.query(ctx, `SELECT `+userCols+` FROM users ORDER BY rowid`)).each(func(rows *sql.Rows) error {
		u, err := scanUser(rows)
		if err != nil {
			return err
		}
		out = append(out, *u)
		return nil
	})
	return out, err
}

// InsertUser adds a user. The sign-in email is derived from the school email, the personal
// email and the flag; u.AccessEmail is ignored.
func (q *Queries) InsertUser(ctx context.Context, u User) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO users (id, discord_id, name, email, school_email, personal_email, access_use_personal, avatar_url, role, is_owner, active, title, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		u.ID, u.DiscordID, u.Name, u.Email, u.SchoolEmail, u.PersonalEmail, u.AccessUsePersonal, u.AvatarURL, u.Role, u.IsOwner, u.Active, u.Title, int64(u.CreatedAt), int64(u.UpdatedAt))
	if err != nil {
		return err
	}
	// A new account is made by an administrator, an accepted invite or the bootstrap: enrol.
	return q.recomputeAccessEmail(ctx, "users", u.ID, true)
}

// UserPatch lists editable user fields.
type UserPatch struct {
	Name   Opt[string]
	Active Opt[bool]
	Title  Opt[string]
	Email  Opt[string]
	// SchoolEmail and PersonalEmail must already be trimmed and lower-case (the schema refuses
	// anything else). Setting any of these three recomputes the sign-in email.
	SchoolEmail       Opt[string]
	PersonalEmail     Opt[string]
	AccessUsePersonal Opt[bool]
	// Enrol lets this write give a sign-in address to an account that has none. Set it for
	// an administrator's edit and a verified capture; never for a person's own profile save.
	Enrol bool
}

// UpdateUser applies a patch and stamps updated_at.
func (q *Queries) UpdateUser(ctx context.Context, id string, p UserPatch, now int64) error {
	sets, args := []string{}, []any{}
	add := func(col string, set bool, v any) {
		if set {
			sets = append(sets, col+" = ?")
			args = append(args, v)
		}
	}
	add("name", p.Name.Set, p.Name.val())
	add("active", p.Active.Set, p.Active.val())
	add("title", p.Title.Set, p.Title.val())
	add("email", p.Email.Set, p.Email.val())
	add("school_email", p.SchoolEmail.Set, p.SchoolEmail.val())
	add("personal_email", p.PersonalEmail.Set, p.PersonalEmail.val())
	add("access_use_personal", p.AccessUsePersonal.Set, p.AccessUsePersonal.val())
	sets = append(sets, "updated_at = ?")
	args = append(args, now, id)
	if _, err := q.q.ExecContext(ctx, `UPDATE users SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
		return err
	}
	if p.SchoolEmail.Set || p.PersonalEmail.Set || p.AccessUsePersonal.Set {
		return q.recomputeAccessEmail(ctx, "users", id, p.Enrol)
	}
	return nil
}

// SetAvatar refreshes the avatar from Discord on login.
func (q *Queries) SetAvatar(ctx context.Context, id string, avatar *string) error {
	return q.Exec(ctx, `UPDATE users SET avatar_url = ? WHERE id = ?`, avatar, id)
}

// Session is a sessions row joined to its active user.
type Session struct {
	ID        string
	ExpiresAt int64
	CreatedAt int64 // sign-in time; bounds the session's absolute lifetime
	User      User  // without LastLoginAt
	// Teams is two JSON arrays, one after the other: the user's team IDs, then every team's
	// permissions as [team ID, permission] pairs. Any change to the user's memberships or to
	// any team's permissions changes it, so it is part of the permission version the API sends.
	Teams string
}

// InsertSession stores a session under the sha256 of its cookie token and stamps last login.
func (q *Queries) InsertSession(ctx context.Context, idHash, userID string, expiresAt int64, userAgent string, now int64) error {
	var ua any
	if userAgent != "" {
		ua = userAgent
	}
	if _, err := q.q.ExecContext(ctx, `INSERT INTO sessions (id, user_id, expires_at, user_agent, created_at) VALUES (?,?,?,?,?)`, idHash, userID, expiresAt, ua, now); err != nil {
		return err
	}
	_, err := q.q.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, now, userID)
	return err
}

// SessionByHash returns the live session and its active user, or ErrNotFound.
func (q *Queries) SessionByHash(ctx context.Context, idHash string, now int64) (*Session, error) {
	row := q.queryRow(ctx, `SELECT s.id, s.expires_at, s.created_at, u.id, u.discord_id, u.name, u.email, u.school_email, u.personal_email, u.access_use_personal, u.access_email, u.avatar_url, u.role, u.is_owner, u.active, u.title, u.created_at, u.updated_at,
		COALESCE((SELECT json_group_array(subteam_id) FROM (SELECT subteam_id FROM officer_subteams WHERE user_id=u.id ORDER BY subteam_id)), '[]')
        || COALESCE((SELECT json_group_array(json_array(subteam_id, permission)) FROM (SELECT subteam_id, permission FROM team_permissions ORDER BY subteam_id, permission)), '[]')
        FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.id = ? AND s.expires_at > ? AND u.active = 1`, idHash, now)
	var s Session
	var exp, created Ms
	err := row.Scan(&s.ID, &exp, &created, &s.User.ID, &s.User.DiscordID, &s.User.Name, &s.User.Email, &s.User.SchoolEmail, &s.User.PersonalEmail, &s.User.AccessUsePersonal, &s.User.AccessEmail, &s.User.AvatarURL, &s.User.Role, &s.User.IsOwner, &s.User.Active, &s.User.Title, &s.User.CreatedAt, &s.User.UpdatedAt, &s.Teams)
	if err != nil {
		return nil, notFound(err)
	}
	s.ExpiresAt, s.CreatedAt = int64(exp), int64(created)
	return &s, nil
}

// ExtendSession slides the expiry.
func (q *Queries) ExtendSession(ctx context.Context, idHash string, expiresAt int64) error {
	return q.Exec(ctx, `UPDATE sessions SET expires_at = ? WHERE id = ?`, expiresAt, idHash)
}

// DeleteSession signs one session out.
func (q *Queries) DeleteSession(ctx context.Context, idHash string) error {
	return q.Exec(ctx, `DELETE FROM sessions WHERE id = ?`, idHash)
}

// DeleteUserSessions ends every session of a user and disconnects their MCP agents, so
// signing someone out everywhere also cuts off the agents acting as them. It reports how
// many live agents were disconnected, for the caller's audit entry.
func (q *Queries) DeleteUserSessions(ctx context.Context, userID string, now int64) (agents int64, err error) {
	if _, err := q.q.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return 0, err
	}
	return q.RevokeUserGrants(ctx, userID, now)
}

// PurgeExpiredSessions removes dead officer and portal sessions (housekeeping). A portal
// session past its sliding expiry is already refused by LaunchpadSessionByHash, so this
// only stops abandoned rows from accumulating.
func (q *Queries) PurgeExpiredSessions(ctx context.Context, now int64) (int64, error) {
	var total int64
	for _, stmt := range []string{
		`DELETE FROM sessions WHERE expires_at <= ?`,
		`DELETE FROM buildspace_launchpad_sessions WHERE expires_at <= ?`,
	} {
		res, err := q.q.ExecContext(ctx, stmt, now)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// UserCalendarEmail is the optional address for calendar invites (nil = account email).
func (q *Queries) UserCalendarEmail(ctx context.Context, id string) (*string, error) {
	var v *string
	err := q.q.QueryRowContext(ctx, `SELECT calendar_email FROM users WHERE id=?`, id).Scan(&v)
	return v, notFound(err)
}

// SetCalendarEmail stores the invite address (lower-case, trimmed); nil or the account
// email itself clears it. The invite-generation trigger requeues affected events.
func (q *Queries) SetCalendarEmail(ctx context.Context, id string, email *string) error {
	if email != nil {
		v := strings.ToLower(strings.TrimSpace(*email))
		email = &v
	}
	return q.Exec(ctx, `UPDATE users SET calendar_email=CASE WHEN ? IS NULL OR ?=lower(trim(coalesce(email,''))) THEN NULL ELSE ? END WHERE id=?`, email, email, email, id)
}

// FormerOfficer is what an event calls a host FormerOfficers names.
const FormerOfficer = "A former officer"

// FormerOfficers finds which of these accounts an event must not name as a host. Removing or
// deleting a member turns their account off and keeps its name, so a host whose account is off is
// named only while one of its addresses is a current member's. Whose credit the event is, MatchOfficer
// says; that doesn't matter here.
func (q *Queries) FormerOfficers(ctx context.Context, users []User) (map[string]bool, error) {
	return q.FormerOfficersBy(ctx, users, func() (map[string]string, error) { return q.MemberIDsByEmail(ctx) })
}

// FormerOfficersBy is FormerOfficers for a caller that may have MemberIDsByEmail already. It asks
// only when an account is off.
func (q *Queries) FormerOfficersBy(ctx context.Context, users []User, memberIDsByEmail func() (map[string]string, error)) (map[string]bool, error) {
	out := map[string]bool{}
	if !slices.ContainsFunc(users, func(u User) bool { return !u.Active }) {
		return out, nil
	}
	onRecord, err := memberIDsByEmail()
	if err != nil {
		return nil, err
	}
	addresses := func(u User) (out []string) {
		for _, e := range []*string{u.SchoolEmail, u.PersonalEmail, u.Email} {
			if e != nil {
				out = append(out, Fold(strings.TrimSpace(*e)))
			}
		}
		return out
	}
	emails := []string{}
	for _, u := range users {
		if !u.Active {
			emails = append(emails, addresses(u)...)
		}
	}
	members, err := q.currentMemberEmails(ctx, emails, onRecord)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		out[u.ID] = !u.Active && !slices.ContainsFunc(addresses(u), func(e string) bool { return members[e] })
	}
	return out, nil
}
