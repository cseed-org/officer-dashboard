package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// BotSettings are the Discord bot's settings that an owner may change in the dashboard. A field that is
// nil keeps the value from the bot's setup; an empty list means none.
type BotSettings struct {
	MemberRoleID            *string   `json:"memberRoleId,omitempty"`
	BuilderRoleID           *string   `json:"builderRoleId,omitempty"`
	MentorRoleID            *string   `json:"mentorRoleId,omitempty"`
	OfficerRoleID           *string   `json:"officerRoleId,omitempty"`
	OfficerChannelID        *string   `json:"officerChannelId,omitempty"`
	OfficerChannelViewerIDs *[]string `json:"officerChannelViewerIds,omitempty"`
	MentionChannelIDs       *[]string `json:"mentionChannelIds,omitempty"`
	PracticeMode            *bool     `json:"practiceMode,omitempty"`
}

// SavedBotSettings is the last save. Revision 0: nobody has saved any yet.
type SavedBotSettings struct {
	Revision  int64
	Settings  BotSettings
	UpdatedAt *int64
	UpdatedBy *string // the owner's name
}

func (q *Queries) BotSettings(ctx context.Context) (SavedBotSettings, error) {
	var s SavedBotSettings
	var raw string
	err := q.q.QueryRowContext(ctx, `SELECT s.revision, s.settings, s.updated_at, u.name
		FROM discord_bot_settings s LEFT JOIN users u ON u.id = s.updated_by WHERE s.id = 1`).
		Scan(&s.Revision, &raw, &s.UpdatedAt, &s.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return SavedBotSettings{}, nil
	}
	if err != nil {
		return SavedBotSettings{}, err
	}
	return s, json.Unmarshal([]byte(raw), &s.Settings)
}

// SaveBotSettings stores s as the given revision.
func (q *Queries) SaveBotSettings(ctx context.Context, revision int64, s BotSettings, by string, now int64) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return q.Exec(ctx, `INSERT INTO discord_bot_settings(id, revision, settings, updated_at, updated_by) VALUES(1, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET revision = excluded.revision, settings = excluded.settings,
		updated_at = excluded.updated_at, updated_by = excluded.updated_by`, revision, string(raw), now, by)
}
