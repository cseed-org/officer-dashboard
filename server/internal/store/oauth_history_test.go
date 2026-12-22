package store

import (
	"context"
	"slices"
	"testing"
)

func TestPurgeOAuthBoundsRefreshHistory(t *testing.T) {
	db, err := Open(t.TempDir() + "/oauth.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	const day = 24 * 60 * 60 * 1000
	err = db.Write(ctx, func(q *Queries) error {
		if err := q.Exec(ctx, `INSERT INTO users(id,discord_id,name) VALUES('u','discord-u','User')`); err != nil {
			return err
		}
		if err := q.InsertOAuthClient(ctx, OAuthClient{ID: "client", Name: "Client", CreatedAt: 1}); err != nil {
			return err
		}
		for _, id := range []string{"used", "revoked"} {
			if err := q.InsertOAuthGrant(ctx, OAuthGrant{ID: id, ClientID: "client", UserID: "u", AccessHash: id + "-a", RefreshHash: id + "-0", RefreshExpiresAt: 30 * day, CreatedAt: 1}); err != nil {
				return err
			}
		}
		for _, r := range []struct {
			id, next string
			day      int64
		}{{"used", "used-1", 10}, {"used", "used-2", 11}, {"used", "used-3", 40}, {"revoked", "revoked-1", 40}} {
			if err := q.RotateGrant(ctx, r.id, r.next+"-a", 0, r.next, (r.day+30)*day, r.day*day); err != nil {
				return err
			}
		}
		if err := q.RevokeGrant(ctx, "revoked", 41*day); err != nil {
			return err
		}
		_, err := q.PurgeOAuth(ctx, 41*day)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.R.Query(`SELECT refresh_hash FROM oauth_refresh_history ORDER BY refresh_hash`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var kept []string
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			t.Fatal(err)
		}
		kept = append(kept, hash)
	}
	// used-0 was rotated 31 days ago; used-1 exactly 30 days ago and used-2 yesterday still count as replays.
	if want := []string{"used-1", "used-2"}; !slices.Equal(kept, want) {
		t.Fatalf("kept %v, want %v", kept, want)
	}
	if g, err := db.Read().GrantByRotatedRefreshHash(ctx, "used-1"); err != nil || g.ID != "used" {
		t.Fatalf("replay within 30 days: %+v, %v", g, err)
	}
}

// A connection older than the history keeps its last rotated token through migration 0026.
func TestRefreshHistoryMigrationKeepsTheRotatedToken(t *testing.T) {
	db, must := upgradeFrom(t, "0026")
	must(`INSERT INTO users(id,discord_id,name) VALUES('u','discord-u','User')`)
	must(`INSERT INTO oauth_clients(id,name,redirect_uris,created_at) VALUES('client','Client','[]',1)`)
	must(`INSERT INTO oauth_grants(id,client_id,user_id,access_hash,access_expires_at,refresh_hash,refresh_expires_at,prev_refresh_hash,rotated_at,created_at) VALUES('grant','client','u','a1',100,'r1',100,'r0',10,1)`)
	ctx := context.Background()
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	g, err := (&Queries{q: db}).GrantByRotatedRefreshHash(ctx, "r0")
	if err != nil || g.ID != "grant" || *g.RotatedAt != 10 {
		t.Fatalf("rotated token after the upgrade: %+v, %v", g, err)
	}
}
