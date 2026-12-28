package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// discordTable is the membership site's table of members' Discord accounts, which its Discord bot
// fills. An account is one member's; after a merge a member can have two.
const discordTable = "Member_discord"

// DiscordAccount is one row of it. The ID is text everywhere: it is too long for a JavaScript number.
type DiscordAccount struct {
	ID       string `json:"discord_id"`
	PersonID string `json:"person_id"`
	Username string `json:"username"`
}

// PullDiscord reads every member's Discord accounts, by pages. It is nil when the database has no such
// table. It has a short time of its own, so that it can't use up that of the members' sync.
func (c *Client) PullDiscord(ctx context.Context) ([]DiscordAccount, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, cursor := []DiscordAccount{}, ""
	for {
		res, err := c.Query(ctx, "SELECT discord_id, person_id, username FROM "+discordTable+" WHERE discord_id > ? ORDER BY discord_id LIMIT 250", cursor)
		if e, ok := errors.AsType[*RejectedError](err); ok && strings.Contains(e.Detail, "no such table") {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		rows := res[0].Results
		if rows == nil {
			return nil, errors.New("D1 returned no list of Discord accounts")
		}
		for _, raw := range rows {
			var a DiscordAccount
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, errors.New("D1 returned an unreadable Discord account")
			}
			if a.ID <= cursor {
				return nil, errors.New("D1 returned unordered Discord accounts")
			}
			cursor = a.ID
			out = append(out, a)
		}
		if len(rows) < 250 {
			return out, nil
		}
	}
}

// Discord are the Discord accounts among a record's linked rows.
func (r MemberRecord) Discord() ([]DiscordAccount, error) {
	out := []DiscordAccount{}
	for _, raw := range r.linkedIn(discordTable) {
		var a DiscordAccount
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}
