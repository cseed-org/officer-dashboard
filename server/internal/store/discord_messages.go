package store

import (
	"context"
	"database/sql"
	"errors"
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
	rows, err := q.query(ctx, `SELECT u.discord_id, NOT EXISTS (
		SELECT 1 FROM officer_subteams other WHERE other.user_id=u.id AND other.subteam_id<>m.subteam_id)
		FROM officer_subteams m JOIN users u ON u.id=m.user_id
		WHERE m.subteam_id=? AND u.active=1`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var members []DiscordTeamMember
	for rows.Next() {
		var member DiscordTeamMember
		if err := rows.Scan(&member.DiscordID, &member.OnlyTeam); err != nil {
			return nil, err
		}
		members = append(members, member)
	}
	return members, rows.Err()
}
