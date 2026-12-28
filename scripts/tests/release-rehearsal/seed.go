// Compiled inside the verified package, so only the published store and seed
// program can write the starting database. The release server excludes seed.
package main

import (
	"context"
	_ "embed"
	"os"
	"strings"
	"time"

	"officerdashboard/internal/seed"
	"officerdashboard/internal/store"
)

//go:embed seed.sql
var samples string

func main() {
	ctx := context.Background()
	db, err := store.Open(os.Getenv("DB_PATH"))
	if err != nil {
		panic(err)
	}
	defer db.Close()
	if err := seed.Apply(ctx, db); err != nil {
		panic(err)
	}
	if err := db.Write(ctx, func(q *store.Queries) error {
		now := time.Now().UnixMilli()
		for _, id := range []string{"alpha", "beta"} {
			email := id + "@example.invalid"
			if err := q.InsertInvite(ctx, store.Invite{ID: id, Name: id, DiscordID: id, InvitedBy: "user-leadership",
				Method: "link", TokenHash: "unused-invite-" + id, SchoolEmail: &email, SubteamIDs: []string{"team-events"}}, now); err != nil {
				return err
			}
			if err := q.InsertToken(ctx, store.ServiceToken{ID: id, Name: id, TokenHash: "unused-service-" + id,
				Prefix: id, Scopes: []string{"events:read"}, CreatedBy: "user-leadership", CreatedAt: store.Ms(now)}); err != nil {
				return err
			}
			if err := q.InsertAudit(ctx, store.AuditEntry{ID: id, ActorToken: &id, Action: "event.read",
				EntityType: "event", CreatedAt: store.Ms(now)}); err != nil {
				return err
			}
		}
		// An offline history of a managed event and a local one. No provider keys.
		if err := q.Exec(ctx, `UPDATE events SET description=? WHERE id IN ('event-kickoff','event-hack-night')`,
			strings.Repeat("long text ", 500)); err != nil {
			return err
		}
		return q.Exec(ctx, samples)
	}); err != nil {
		panic(err)
	}
}
