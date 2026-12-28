package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"officerdashboard/internal/cloudflare"
)

// ReplaceMemberDiscord makes the copy of the members' Discord accounts these. Call it once the members
// are in step. Accounts of anybody who isn't listed are left out, and those of an unsettled merge's two
// members stay as they were, as the members do (ReplaceMembers).
func (q *Queries) ReplaceMemberDiscord(ctx context.Context, accounts []cloudflare.DiscordAccount) error {
	held, err := q.unsettledMembers(ctx)
	if err != nil {
		return err
	}
	if err := q.Exec(ctx, `DELETE FROM member_discord WHERE person_id NOT IN (SELECT value FROM json_each(?))`, jsonList(held)); err != nil {
		return err
	}
	return q.addMemberDiscord(ctx, accounts, held)
}

// SaveMemberDiscord puts back the accounts of a member who is in the directory again.
func (q *Queries) SaveMemberDiscord(ctx context.Context, accounts []cloudflare.DiscordAccount) error {
	return q.addMemberDiscord(ctx, accounts, []string{})
}

func (q *Queries) addMemberDiscord(ctx context.Context, accounts []cloudflare.DiscordAccount, held []string) error {
	raw, err := json.Marshal(accounts)
	if err != nil {
		return err
	}
	return q.Exec(ctx, `INSERT OR IGNORE INTO member_discord(discord_id,person_id,username)
	 SELECT value->>'$.discord_id', value->>'$.person_id', value->>'$.username' FROM json_each(?1)
	 WHERE value->>'$.person_id' IN (SELECT person_id FROM members_mirror) AND value->>'$.person_id' NOT IN (SELECT value FROM json_each(?2))`, string(raw), jsonList(held))
}

// MemberDiscord are these members' Discord accounts, by member.
func (q *Queries) MemberDiscord(ctx context.Context, personIDs ...string) (map[string][]cloudflare.DiscordAccount, error) {
	out := map[string][]cloudflare.DiscordAccount{}
	return out, iter(q.q.QueryContext(ctx, `SELECT discord_id,person_id,username FROM member_discord WHERE person_id IN (SELECT value FROM json_each(?)) ORDER BY discord_id`, jsonList(personIDs))).each(func(rows *sql.Rows) error {
		var a cloudflare.DiscordAccount
		err := rows.Scan(&a.ID, &a.PersonID, &a.Username)
		out[a.PersonID] = append(out[a.PersonID], a)
		return err
	})
}
