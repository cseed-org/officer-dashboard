package store

import (
	"context"
	"testing"
)

func TestDiscordSettingsUpgradePreservesDefaultsAndStoresOverrides(t *testing.T) {
	t.Parallel()
	db, _ := upgradeFrom(t, "0050")
	ctx := context.Background()
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	q := &Queries{q: db}
	check := func(id string, fallback, want bool) {
		t.Helper()
		if got, err := q.DiscordMessageEnabled(ctx, id, fallback); err != nil || got != want {
			t.Fatalf("%s enabled = %v (%v), want %v", id, got, err, want)
		}
	}
	check("invite.dm", true, true)
	check("invite.accepted.dm", false, false)
	if err := q.SetDiscordMessage(ctx, "invite.dm", false); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	check("invite.dm", true, false)
	check("invite.accepted.dm", false, false)
}
