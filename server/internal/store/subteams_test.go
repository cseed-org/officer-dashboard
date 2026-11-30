package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func teamsDB(t *testing.T) (*DB, context.Context) {
	t.Helper()
	db, err := Open(t.TempDir() + "/teams.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db, context.Background()
}

func TestTeamNamesAreTrimmedBoundedAndUniqueIgnoringCase(t *testing.T) {
	db, ctx := teamsDB(t)
	err := db.Write(ctx, func(w *Queries) error {
		team, err := w.CreateSubteam(ctx, "t-ops", "  Operations  ")
		if err != nil || team.Name != "Operations" {
			t.Fatalf("create trims: %+v %v", team, err)
		}
		for _, name := range []string{"operations", "OPERATIONS", " Operations "} {
			if _, err := w.CreateSubteam(ctx, "t-dup", name); !errors.Is(err, ErrTeamNameTaken) {
				t.Errorf("create %q: %v, want ErrTeamNameTaken", name, err)
			}
		}
		for _, name := range []string{"", "   ", strings.Repeat("x", TeamNameMax+1)} {
			if _, err := w.CreateSubteam(ctx, "t-bad", name); !errors.Is(err, ErrTeamName) {
				t.Errorf("create %q: %v, want ErrTeamName", name, err)
			}
		}
		if _, err := w.CreateSubteam(ctx, "t-max", strings.Repeat("é", TeamNameMax)); err != nil {
			t.Errorf("60 characters (not bytes) are allowed: %v", err)
		}
		if _, err := w.CreateSubteam(ctx, "t-events", "Events"); err != nil {
			return err
		}
		if _, err := w.RenameSubteam(ctx, "t-events", "OPERATIONS"); !errors.Is(err, ErrTeamNameTaken) {
			t.Errorf("rename onto another team: %v", err)
		}
		// A team may change the letter case of its own name.
		if team, err := w.RenameSubteam(ctx, "t-events", " EVENTS "); err != nil || team.Name != "EVENTS" {
			t.Errorf("rename own case: %+v %v", team, err)
		}
		if _, err := w.RenameSubteam(ctx, "t-missing", "Anything"); !errors.Is(err, ErrNotFound) {
			t.Errorf("rename unknown: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDesignTeamIsProtected(t *testing.T) {
	db, ctx := teamsDB(t)
	err := db.Write(ctx, func(w *Queries) error {
		// Migration 0008 created it.
		design, err := w.SubteamByID(ctx, "team-design")
		if err != nil || design.Name != "Design" {
			t.Fatalf("design team: %+v %v", design, err)
		}
		if _, err := w.CreateSubteam(ctx, "t-ops", "Operations"); err != nil {
			return err
		}
		if _, err := w.CreateSubteam(ctx, "t-build", "Build"); err != nil {
			return err
		}
		for _, name := range []string{"Design", "design", " DESIGN "} {
			if _, err := w.CreateSubteam(ctx, "t-d2", name); !errors.Is(err, ErrDesignTeamProtected) {
				t.Errorf("create %q: %v", name, err)
			}
			if _, err := w.RenameSubteam(ctx, "t-ops", name); !errors.Is(err, ErrDesignTeamProtected) {
				t.Errorf("rename to %q: %v", name, err)
			}
		}
		if _, err := w.RenameSubteam(ctx, "team-design", "Creative"); !errors.Is(err, ErrDesignTeamProtected) {
			t.Errorf("rename Design: %v", err)
		}
		if _, err := w.DeleteSubteam(ctx, "team-design", ""); !errors.Is(err, ErrDesignTeamProtected) {
			t.Errorf("delete Design: %v", err)
		}
		if _, err := w.DeleteSubteam(ctx, "team-design", "t-ops"); !errors.Is(err, ErrDesignTeamProtected) {
			t.Errorf("delete Design with reassign: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDeleteTeamReassignsEverythingAndKeepsTheLastTeam(t *testing.T) {
	db, ctx := teamsDB(t)
	err := db.Write(ctx, func(w *Queries) error {
		for _, team := range [][2]string{{"t-ops", "Operations"}, {"t-events", "Events"}} {
			if _, err := w.CreateSubteam(ctx, team[0], team[1]); err != nil {
				return err
			}
		}
		for _, stmt := range []string{
			`INSERT INTO users(id,discord_id,name,role,active,created_at,updated_at) VALUES('u1','100000000000000001','One','leadership',1,1,1)`,
			`INSERT INTO officer_profiles(user_id,subteam_id,phone,birthday) VALUES('u1','t-ops','+12065550100','01-15')`,
			`INSERT INTO invites(id,name,discord_id,subteam_id,invited_by,method,token_hash,created_at) VALUES('i1','New','100000000000000009','t-ops','u1','link','h',1)`,
			`INSERT INTO events(id,name,starts_at,created_at,updated_at,host_subteam_id) VALUES('e1','Demo night','2026-12-01T02:00:00Z',1,1,'t-ops')`,
			`INSERT INTO org_cal_events(id,calendar_key,title,starts_at,ends_at,created_at,updated_at) VALUES('c1','internal','Sync','2026-12-01T02:00:00Z','2026-12-01T03:00:00Z',1,1),('c2','internal','Retro','2026-12-02T02:00:00Z','2026-12-02T03:00:00Z',1,1)`,
			// c1 invites both teams (the move must not collide with the primary key); c2 only Operations.
			`INSERT INTO org_cal_invitees(event_id,kind,ref) VALUES('c1','subteam','t-ops'),('c1','subteam','t-events'),('c2','subteam','t-ops'),('c2','user','u1')`,
		} {
			if err := w.Exec(ctx, stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
		use, err := w.SubteamUsage(ctx, "t-ops")
		if err != nil || use != (SubteamUse{Profiles: 1, Invites: 1, Events: 1, CalendarInvitees: 2}) {
			t.Fatalf("usage %+v %v", use, err)
		}
		if got, err := w.DeleteSubteam(ctx, "t-ops", ""); !errors.Is(err, ErrTeamInUse) || got != use {
			t.Fatalf("delete in use: %+v %v", got, err)
		}
		for _, to := range []string{"t-ops", "t-missing"} {
			if _, err := w.DeleteSubteam(ctx, "t-ops", to); !errors.Is(err, ErrTeamReassign) {
				t.Errorf("reassign to %q: %v", to, err)
			}
		}
		if _, err := w.DeleteSubteam(ctx, "t-ops", "t-events"); err != nil {
			t.Fatalf("delete with reassign: %v", err)
		}
		if _, err := w.SubteamByID(ctx, "t-ops"); !errors.Is(err, ErrNotFound) {
			t.Errorf("team still there: %v", err)
		}
		moved, err := w.SubteamUsage(ctx, "t-events")
		if err != nil || moved != (SubteamUse{Profiles: 1, Invites: 1, Events: 1, CalendarInvitees: 2}) {
			t.Errorf("after the move %+v %v", moved, err)
		}
		if left, _ := w.SubteamUsage(ctx, "t-ops"); left.Total() != 0 {
			t.Errorf("rows left on the removed team: %+v", left)
		}
		var users int
		if err := w.q.QueryRowContext(ctx, `SELECT count(*) FROM org_cal_invitees WHERE kind='user'`).Scan(&users); err != nil || users != 1 {
			t.Errorf("a user invitee was touched: %d %v", users, err)
		}
		// Events is now the only team besides Design: it stays, in use or not, with or without a target.
		for _, to := range []string{"", "team-design"} {
			if _, err := w.DeleteSubteam(ctx, "t-events", to); !errors.Is(err, ErrLastTeam) {
				t.Errorf("delete the last team (reassign %q): %v", to, err)
			}
		}
		if _, err := w.DeleteSubteam(ctx, "t-missing", ""); !errors.Is(err, ErrNotFound) {
			t.Errorf("delete unknown: %v", err)
		}
		// An unused team needs no target.
		if _, err := w.CreateSubteam(ctx, "t-build", "Build"); err != nil {
			return err
		}
		if _, err := w.DeleteSubteam(ctx, "t-build", ""); err != nil {
			t.Errorf("delete unused: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
