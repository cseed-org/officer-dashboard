//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"officerdashboard/internal/store"
)

// Host senders share the existing database volume. Read-only failures fail open;
// this also supports an old database while a new image is starting up.
func discordSettings() (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(operationContext, 2*time.Second)
	defer cancel()
	return store.ReadHostDiscordMessages(ctx, dbPath())
}

func discordEnabled(id string) bool {
	settings, err := discordSettings()
	if err != nil {
		return true
	}
	enabled, exists := settings[id]
	return !exists || enabled
}

// Refresh independently of backup work, which may take longer than the lease.
// No new dashboard credential or network path is needed. A stale lease causes
// the Worker to send again, even if the backup service stops entirely.
func relayDiscordSettings(ctx context.Context) {
	sync := func() {
		settings, err := discordSettings()
		if err != nil {
			return
		}
		s, err := newSink()
		if err != nil {
			return
		}
		bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := s.requestContext(bounded, "/discord-settings", "PUT", map[string]any{"messages": settings}, nil); err != nil {
			fmt.Fprintln(os.Stderr, "Could not relay Discord settings; Worker alerts will default to sending.")
		}
	}
	sync()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sync()
		}
	}
}

func printDiscordSetting(id string) error {
	return json.NewEncoder(os.Stdout).Encode(map[string]bool{"enabled": discordEnabled(id)})
}
