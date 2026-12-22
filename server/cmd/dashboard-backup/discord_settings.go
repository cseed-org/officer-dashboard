//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"officerdashboard/internal/store"
)

// Host senders share the existing database volume. Read-only failures fail open;
// this also supports an old database while a new image is starting up.
// The read deliberately ignores operationContext: shutdown alerts (host.backup.paused,
// host.backup.stopped) are sent after it is cancelled, and must still honor their mutes.
func discordSettings() (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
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

const backupBlocked = diagnostic("BACKUP BLOCKED: reservation or daily budget exhausted; operator action required if storage remains full")

// failureMessage returns the ID and text of the one alert about a failed command.
func failureMessage(command string, err error) (string, string) {
	id := "host.backup.failed"
	if errors.Is(err, backupBlocked) {
		id = "host.backup.blocked"
	}
	return id, "Backup " + command + " failed: " + sanitize(err, os.Stderr)
}

// Refresh independently of backup work, which may take longer than the lease.
// No new dashboard credential or network path is needed. A stale lease causes
// the Worker to send again, even if the backup service stops entirely.
func relayDiscordSettings(ctx context.Context) {
	var r discordRelay
	r.sync(ctx, os.Stderr)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.sync(ctx, os.Stderr)
		}
	}
}

// discordRelay logs relay failures only when the state changes (the first failure
// and the recovery), so an unreachable Worker does not log every minute.
type discordRelay struct{ failing bool }

func (r *discordRelay) sync(ctx context.Context, journal io.Writer) {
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
	err = s.requestContext(bounded, "/discord-settings", "PUT", map[string]any{"messages": settings}, nil)
	switch {
	case err != nil && !r.failing:
		fmt.Fprintln(journal, "Could not relay Discord settings; Worker alerts will default to sending until the relay recovers.")
	case err == nil && r.failing:
		fmt.Fprintln(journal, "Discord settings relay recovered.")
	}
	r.failing = err != nil
}

func printDiscordSetting(id string) error {
	return json.NewEncoder(os.Stdout).Encode(map[string]bool{"enabled": discordEnabled(id)})
}
