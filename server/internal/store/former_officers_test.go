package store

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestFormerOfficersMigrationMovesNobody(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0068")
	must(`INSERT INTO users(id,discord_id,name,active) VALUES('on','100000000000000001','On',1),('off','100000000000000002','Off',0)`)
	must(`INSERT INTO subteams(id,name) VALUES('t-old','Old team')`)
	must(`INSERT INTO officer_subteams(user_id,subteam_id) VALUES('on','t-old'),('off','t-old')`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var former, teams, active int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM former_officers),(SELECT count(*) FROM officer_subteams),(SELECT count(*) FROM users WHERE active=1)`).Scan(&former, &teams, &active); err != nil {
		t.Fatal(err)
	}
	if former != 0 || teams != 2 || active != 1 {
		t.Fatalf("former %d, teams %d, active %d", former, teams, active)
	}
}

// The operator's recovery owner is an officer again, not a former one who is signed in.
func TestBootstrapOwnerEndsFormerOfficer(t *testing.T) {
	t.Parallel()
	db, err := OpenReady(t.TempDir() + "/former.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.Write(ctx, func(q *Queries) error {
		if err := q.InsertUser(ctx, User{ID: "u", DiscordID: "123456789012345678", Name: "Former", Role: "officer"}); err != nil {
			return err
		}
		return q.InsertFormerRecord(ctx, FormerRecord{UserID: "u", MadeAt: 5, SubteamIDs: []string{"a", "b"}})
	}); err != nil {
		t.Fatal(err)
	}
	f, err := db.Read().FormerRecord(ctx, "u")
	if err != nil || f.MadeAt != 5 || f.MadeBy != nil || !slices.Equal(f.SubteamIDs, []string{"a", "b"}) {
		t.Fatalf("%+v %v", f, err)
	}
	if _, err := db.BootstrapOwner(ctx, "123456789012345678", "", 6); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Read().FormerRecord(ctx, "u"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("still former: %v", err)
	}
}
