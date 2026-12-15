package store

import (
	"context"
	"slices"
	"testing"

	"officerdashboard/internal/auth"
)

func TestTeamPermissionsUpgradePreservesDesignAndStartsWithOwnerAdministration(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0048")
	must(`INSERT INTO users(id,discord_id,name,role,is_owner,active) VALUES
		('owner','100000000000000001','Owner','leadership',1,1),
		('lead','100000000000000002','Former leadership','leadership',0,1),
		('director','100000000000000003','Former director','director',0,1)`)
	must(`INSERT INTO subteams(id,name,handles_design) VALUES ('studio','Studio',1),('other','Other',0)`)
	must(`INSERT INTO officer_subteams(user_id,subteam_id) VALUES ('lead','studio'),('director','other')`)
	ctx := context.Background()
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	q := &Queries{q: db}
	for id, want := range map[string][]auth.Permission{
		"owner": auth.Permissions(), "lead": {auth.HandlesDesign}, "director": {},
	} {
		user, err := q.UserByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		got, err := q.UserPermissions(ctx, user)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s permissions = %v (%v), want %v", id, got, err, want)
		}
	}
	if got := column(t, db, `SELECT name FROM sqlite_master WHERE type='trigger' AND name IN
		('users_last_director','users_last_leadership','users_last_leadership_delete')`); got != "" {
		t.Errorf("legacy rank triggers survived: %s", got)
	}
}
