package store

import (
	"context"
	"testing"
)

// Migration 0076 only adds a table: tokens stay as they are, and the last release's server, which
// doesn't know the table, goes on with the database after an update is taken back.
func TestBotStatusUpgradeFromV142(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0070") // v1.4.2 ends at 0069
	must(`INSERT INTO users(id,discord_id,name) VALUES('u','100000000000000001','Ana')`)
	must(`INSERT INTO service_tokens(id,name,token_hash,prefix,scopes,created_by) VALUES('t','Old','h','cseed_old','["bot:launchpad-roles","ingest:luma"]','u')`)
	ctx := context.Background()
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	q := &Queries{q: db}
	tok, err := q.TokenByID(ctx, "t")
	if err != nil || len(tok.Scopes) != 2 {
		t.Fatalf("the token after the update: %+v %v", tok, err)
	}
	if bots, err := q.BotStatuses(ctx); err != nil || len(bots) != 0 {
		t.Fatalf("bots before any call: %+v %v", bots, err)
	}
	b := BotStatus{Bot: "dobby", TokenID: "t", Version: "1", StartedAt: 1, Checks: []BotCheck{{"discord", true}}, LastSeenAt: 2}
	if err := q.SaveBotStatus(ctx, b); err != nil {
		t.Fatal(err)
	}
	at := int64(3)
	if err := q.SetBotAlerted(ctx, "dobby", &at); err != nil {
		t.Fatal(err)
	}
	b.LastSeenAt = 4
	if err := q.SaveBotStatus(ctx, b); err != nil {
		t.Fatal(err)
	}
	if bots, err := q.BotStatuses(ctx); err != nil || len(bots) != 1 || bots[0].LastSeenAt != 4 || bots[0].AlertedAt == nil || *bots[0].AlertedAt != 3 || len(bots[0].Checks) != 1 {
		t.Fatalf("stored: %+v %v", bots, err)
	}
	// What the last release does with a token: revoke it, never delete it.
	must(`PRAGMA foreign_keys=ON`)
	must(`UPDATE service_tokens SET revoked_at=5 WHERE id='t'`)
	b.Bot = "other"
	if err := q.SaveBotStatus(ctx, b); err == nil {
		t.Fatal("stored a bot that doesn't exist")
	}
}
