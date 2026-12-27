package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

// BotCheck is one thing a bot checks about itself.
type BotCheck struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
}

// BotStatus is what a Discord bot last said about itself.
type BotStatus struct {
	Bot          string // "dobby" or "public"
	TokenID      string // the service token it called with
	Version      string
	StartedAt    int64
	PracticeMode *bool
	Checks       []BotCheck
	LastSeenAt   int64
	// AlertedAt is when Discord was told that the bot is silent; nil once it was told of its return.
	AlertedAt *int64
}

// BotStatuses lists the bots that ever called.
func (q *Queries) BotStatuses(ctx context.Context) ([]BotStatus, error) {
	var out []BotStatus
	err := iter(q.q.QueryContext(ctx, `SELECT bot, token_id, version, started_at, practice_mode, checks_json, last_seen_at, alerted_at FROM bot_status ORDER BY bot`)).each(func(rows *sql.Rows) error {
		var b BotStatus
		var checks string
		if err := rows.Scan(&b.Bot, &b.TokenID, &b.Version, &b.StartedAt, &b.PracticeMode, &checks, &b.LastSeenAt, &b.AlertedAt); err != nil {
			return err
		}
		out = append(out, b)
		return json.Unmarshal([]byte(checks), &out[len(out)-1].Checks)
	})
	return out, err
}

// SaveBotStatus stores what a bot says now. When Discord was told about it stays as it is.
func (q *Queries) SaveBotStatus(ctx context.Context, b BotStatus) error {
	checks, err := json.Marshal(b.Checks)
	if err != nil {
		return err
	}
	return q.Exec(ctx, `INSERT INTO bot_status (bot, token_id, version, started_at, practice_mode, checks_json, last_seen_at) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT (bot) DO UPDATE SET token_id = excluded.token_id, version = excluded.version, started_at = excluded.started_at,
		practice_mode = excluded.practice_mode, checks_json = excluded.checks_json, last_seen_at = excluded.last_seen_at`,
		b.Bot, b.TokenID, b.Version, b.StartedAt, b.PracticeMode, string(checks), b.LastSeenAt)
}

// SetBotAlerted records when Discord was told that a bot is silent, or with nil that it is back.
func (q *Queries) SetBotAlerted(ctx context.Context, bot string, at *int64) error {
	return q.Exec(ctx, `UPDATE bot_status SET alerted_at = ? WHERE bot = ?`, at, bot)
}
