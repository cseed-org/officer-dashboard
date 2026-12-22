package store

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
)

func (q *Queries) DiscordMessageEnabled(ctx context.Context, id string, fallback bool) (bool, error) {
	var enabled bool
	err := q.queryRow(ctx, `SELECT enabled FROM discord_message_settings WHERE message_id=?`, id).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	}
	return enabled, err
}

func (q *Queries) SetDiscordMessage(ctx context.Context, id string, enabled bool) error {
	return q.Exec(ctx, `INSERT INTO discord_message_settings(message_id,enabled) VALUES(?,?)
		ON CONFLICT(message_id) DO UPDATE SET enabled=excluded.enabled`, id, enabled)
}

type DiscordTeamMember struct {
	DiscordID string
	OnlyTeam  bool
}

func (q *Queries) DiscordTeamMembers(ctx context.Context, teamID string) ([]DiscordTeamMember, error) {
	var members []DiscordTeamMember
	err := iter(q.query(ctx, `SELECT u.discord_id, NOT EXISTS (
		SELECT 1 FROM officer_subteams other WHERE other.user_id=u.id AND other.subteam_id<>m.subteam_id)
		FROM officer_subteams m JOIN users u ON u.id=m.user_id
		WHERE m.subteam_id=? AND u.active=1`, teamID)).each(func(rows *sql.Rows) error {
		var member DiscordTeamMember
		err := rows.Scan(&member.DiscordID, &member.OnlyTeam)
		members = append(members, member)
		return err
	})
	return members, err
}

// ReadHostDiscordMessages reads the existing database without migrating or creating it.
// Maintenance commands and the backup sidecar use it even while the app is down.
func ReadHostDiscordMessages(ctx context.Context, path string) (map[string]bool, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: absolute, RawQuery: "mode=ro&_busy_timeout=1000"}
	db, err := sql.Open(driverName, u.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	settings := map[string]bool{}
	err = iter(db.QueryContext(ctx, "SELECT message_id, enabled FROM discord_message_settings WHERE message_id LIKE 'host.%'")).each(func(rows *sql.Rows) error {
		var id string
		var enabled bool
		err := rows.Scan(&id, &enabled)
		settings[id] = enabled
		return err
	})
	if err != nil {
		return nil, err // verify-discord goes on without settings
	}
	return settings, nil
}
