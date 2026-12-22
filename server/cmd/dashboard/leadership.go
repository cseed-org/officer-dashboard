package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// leadershipCmd explicitly provisions ownership for an existing active account.
func leadershipCmd(args []string, getenv func(string) string, stdout io.Writer) error {
	fs := flag.NewFlagSet("provision-leadership", flag.ContinueOnError)
	var discordID string
	var owner bool
	fs.BoolVar(&owner, "owner", false, "provision dashboard ownership (required)")
	fs.StringVar(&discordID, "discord-id", "", "existing active user's Discord ID (required)")
	cfg, err := loadSettings(fs, args, getenv)
	if err != nil {
		return err
	}
	if !owner {
		return fmt.Errorf("--owner is required")
	}
	discordID = strings.TrimSpace(discordID)
	if !validate.IsDiscordID(discordID) {
		return fmt.Errorf("--discord-id must be a 17–20 digit Discord ID")
	}
	db, err := openExistingDB(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	err = db.Write(ctx, func(q *store.Queries) error {
		user, err := q.UserByDiscordID(ctx, discordID)
		if err != nil {
			return err
		}
		if !user.Active {
			return fmt.Errorf("cannot provision an inactive user")
		}
		if user.IsOwner {
			return nil
		}
		if err := q.SetOwner(ctx, user.ID, true, time.Now().UnixMilli()); err != nil {
			return err
		}
		agents, err := q.DeleteUserSessions(ctx, user.ID, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		before, _ := json.Marshal(map[string]any{"isOwner": user.IsOwner, "active": user.Active})
		afterRaw, _ := json.Marshal(map[string]any{"isOwner": true, "source": "operator CLI", "agentsDisconnected": agents})
		after := string(afterRaw)
		prior := string(before)
		return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), Action: "user.provision_owner", EntityType: "user", EntityID: &user.ID, BeforeJSON: &prior, AfterJSON: &after, CreatedAt: store.Ms(time.Now().UnixMilli())})
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Ownership provisioned for Discord ID %s\n", discordID)
	return nil
}

// openExistingDB is openDB for a maintenance command: it never creates the database, because
// an empty one at the real path would pass the entrypoint's missing-database check.
func openExistingDB(path string) (*store.DB, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("there is no database at %s: check DB_PATH and that the data volume is mounted; nothing was created", path)
	} else if err != nil {
		return nil, err
	}
	return openDB(path)
}
