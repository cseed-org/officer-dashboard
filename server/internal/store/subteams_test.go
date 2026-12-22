package store

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
)

func teamsDB(t *testing.T) (*DB, context.Context) {
	t.Helper()
	db, err := OpenReady(t.TempDir() + "/teams.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db, context.Background()
}

func TestTeamNamesAreTrimmedBoundedAndUniqueIgnoringCase(t *testing.T) {
	t.Parallel()
	db, ctx := teamsDB(t)
	err := db.Write(ctx, func(w *Queries) error {
		team, err := w.CreateSubteam(ctx, "t-ops", "  Operations  ", false)
		if err != nil || team.Name != "Operations" {
			t.Fatalf("create trims: %+v %v", team, err)
		}
		for _, name := range []string{"operations", "OPERATIONS", " Operations "} {
			if _, err := w.CreateSubteam(ctx, "t-dup", name, false); !errors.Is(err, ErrTeamNameTaken) {
				t.Errorf("create %q: %v, want ErrTeamNameTaken", name, err)
			}
		}
		for _, name := range []string{"", "   ", strings.Repeat("x", TeamNameMax+1)} {
			if _, err := w.CreateSubteam(ctx, "t-bad", name, false); !errors.Is(err, ErrTeamName) {
				t.Errorf("create %q: %v, want ErrTeamName", name, err)
			}
		}
		if _, err := w.CreateSubteam(ctx, "t-max", strings.Repeat("é", TeamNameMax), false); err != nil {
			t.Errorf("60 characters (not bytes) are allowed: %v", err)
		}
		if _, err := w.CreateSubteam(ctx, "t-events", "Events", false); err != nil {
			return err
		}
		if _, err := w.UpdateSubteam(ctx, "t-events", SubteamPatch{Name: new("OPERATIONS")}); !errors.Is(err, ErrTeamNameTaken) {
			t.Errorf("rename onto another team: %v", err)
		}
		// A team may change the letter case of its own name.
		if team, err := w.UpdateSubteam(ctx, "t-events", SubteamPatch{Name: new(" EVENTS ")}); err != nil || team.Name != "EVENTS" {
			t.Errorf("rename own case: %+v %v", team, err)
		}
		if _, err := w.UpdateSubteam(ctx, "t-missing", SubteamPatch{Name: new("Anything")}); !errors.Is(err, ErrNotFound) {
			t.Errorf("rename unknown: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// teamFixture: three teams (Design with the switch on) and four people. u1 is on Operations
// only, u2 on Operations and Events, u3 on Design only, u4 has no profile yet.
func teamFixture(t *testing.T, ctx context.Context, w *Queries) {
	t.Helper()
	for _, team := range []struct {
		id, name string
		design   bool
	}{{"t-ops", "Operations", false}, {"t-events", "Events", false}, {"t-design", "Design", true}} {
		if _, err := w.CreateSubteam(ctx, team.id, team.name, team.design); err != nil {
			t.Fatal(err)
		}
	}
	for _, stmt := range []string{
		`INSERT INTO users(id,discord_id,name,role,active,email,created_at,updated_at) VALUES
 ('u1','100000000000000001','One','leadership',1,'one@example.org',1,1),('u2','100000000000000002','Two','officer',1,'two@example.org',1,1),
 ('u3','100000000000000003','Three','officer',1,'three@example.org',1,1),('u4','100000000000000004','Four','officer',1,'four@example.org',1,1)`,
		`INSERT INTO officer_profiles(user_id,phone,birthday) VALUES('u1','+12065550100','01-15'),('u2','+12065550101','01-15'),('u3','+12065550102','01-15')`,
	} {
		if err := w.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	for user, teams := range map[string][]string{"u1": {"t-ops"}, "u2": {"t-ops", "t-events"}, "u3": {"t-design"}} {
		if err := w.SetUserSubteams(ctx, user, teams); err != nil {
			t.Fatal(err)
		}
	}
}

func teamsOf(t *testing.T, ctx context.Context, w *Queries, user string) string {
	t.Helper()
	ids, err := w.UserSubteams(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(ids, ",")
}

// A new install has no teams at all: migration 0044 removes the Design row 0008 added.
func TestNewInstallHasNoTeams(t *testing.T) {
	t.Parallel()
	db, ctx := teamsDB(t)
	teams, err := db.Read().Subteams(ctx)
	if err != nil || len(teams) != 0 {
		t.Fatalf("teams on a new install: %+v %v", teams, err)
	}
}

func TestMembershipsAddRemoveAndReplace(t *testing.T) {
	t.Parallel()
	db, ctx := teamsDB(t)
	err := db.Write(ctx, func(w *Queries) error {
		teamFixture(t, ctx, w)
		// Listed by team name, whatever order they were given in.
		if got := teamsOf(t, ctx, w, "u2"); got != "t-events,t-ops" {
			t.Errorf("u2 teams = %q", got)
		}
		if got := teamsOf(t, ctx, w, "u4"); got != "" {
			t.Errorf("no teams = %q", got)
		}
		if err := w.SetUserSubteams(ctx, "u1", []string{"t-ops", "t-events", "t-events"}); err != nil { // twice counts once
			return err
		}
		if got := teamsOf(t, ctx, w, "u1"); got != "t-events,t-ops" {
			t.Errorf("after add = %q", got)
		}
		if err := w.SetUserSubteams(ctx, "u1", []string{"t-events"}); err != nil {
			return err
		}
		if got := teamsOf(t, ctx, w, "u1"); got != "t-events" {
			t.Errorf("after remove = %q", got)
		}
		if err := w.SetUserSubteams(ctx, "u1", []string{"t-design", "t-ops", "t-ops"}); err != nil {
			return err
		}
		if got := teamsOf(t, ctx, w, "u1"); got != "t-design,t-ops" {
			t.Errorf("after replace = %q", got)
		}
		p, err := w.ProfileByUser(ctx, "u1")
		if err != nil || strings.Join(p.SubteamIDs, ",") != "t-design,t-ops" {
			t.Errorf("profile teams %+v %v", p, err)
		}
		all, err := w.Profiles(ctx)
		if err != nil || strings.Join(all["u2"].SubteamIDs, ",") != "t-events,t-ops" || len(all["u3"].SubteamIDs) != 1 {
			t.Errorf("profiles %+v %v", all, err)
		}
		members, err := w.SubteamMembers(ctx)
		if err != nil || members["t-ops"] != 2 || members["t-events"] != 1 || members["t-design"] != 2 {
			t.Errorf("member counts %+v %v", members, err)
		}
		if err := w.SetUserSubteams(ctx, "u1", []string{"t-missing"}); err == nil {
			t.Error("a membership on an unknown team was accepted")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Design powers follow the switch on any of a person's teams, never a team's name.
func TestDesignerComesFromAnySwitchedOnTeam(t *testing.T) {
	t.Parallel()
	db, ctx := teamsDB(t)
	err := db.Write(ctx, func(w *Queries) error {
		teamFixture(t, ctx, w)
		designers := func() string {
			ids, err := w.DesignTeamIDs(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return strings.Join(ids, ",")
		}
		if got := designers(); got != "u3" {
			t.Errorf("designers = %q, want u3", got)
		}
		// A second team gets the switch: its members are designers too, each listed once.
		on, off := true, false
		if _, err := w.UpdateSubteam(ctx, "t-events", SubteamPatch{HandlesDesign: &on}); err != nil {
			return err
		}
		if err := w.SetUserSubteams(ctx, "u3", []string{"t-design", "t-events"}); err != nil {
			return err
		}
		if got := designers(); got != "u3,u2" { // ordered by name: Three, Two
			t.Errorf("designers = %q, want u3,u2", got)
		}
		for user, want := range map[string]bool{"u1": false, "u2": true, "u3": true, "u4": false} {
			if got, err := w.IsDesigner(ctx, user); err != nil || got != want {
				t.Errorf("IsDesigner(%s) = %v %v, want %v", user, got, err, want)
			}
		}
		// The former Design team is an ordinary team: renamed, switched off, and removed.
		if team, err := w.UpdateSubteam(ctx, "t-design", SubteamPatch{Name: new("Creative")}); err != nil || team.Name != "Creative" || !team.HandlesDesign {
			t.Errorf("rename Design: %+v %v", team, err)
		}
		// A team named Design with the switch off gives no powers, and the name is free to take.
		if _, err := w.CreateSubteam(ctx, "t-d2", "design", false); err != nil {
			t.Errorf("another team takes the name: %v", err)
		}
		if err := w.SetUserSubteams(ctx, "u1", []string{"t-ops", "t-d2"}); err != nil {
			return err
		}
		if got, _ := w.IsDesigner(ctx, "u1"); got {
			t.Error("the name Design alone gave design powers")
		}
		if _, err := w.UpdateSubteam(ctx, "t-events", SubteamPatch{HandlesDesign: &off}); err != nil {
			return err
		}
		if got := designers(); got != "u3" {
			t.Errorf("designers after switching Events off = %q", got)
		}
		if _, err := w.DeleteSubteam(ctx, "t-design", "t-ops"); err != nil {
			t.Errorf("delete the former Design team: %v", err)
		}
		if got := designers(); got != "" {
			t.Errorf("designers after removing the team = %q", got)
		}
		if got := teamsOf(t, ctx, w, "u3"); got != "t-events" {
			t.Errorf("u3 kept their other team only: %q", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDeleteTeamReassignsAndKeepsTheLastTeam(t *testing.T) {
	t.Parallel()
	db, ctx := teamsDB(t)
	err := db.Write(ctx, func(w *Queries) error {
		teamFixture(t, ctx, w)
		for _, stmt := range []string{
			// i1 has Operations only, i2 Operations and Events.
			`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,created_at) VALUES('i1','New','100000000000000009','u1','link','h',1),('i2','Newer','100000000000000010','u1','link','h2',1)`,
			`INSERT INTO invite_subteams(invite_id,subteam_id) VALUES('i1','t-ops'),('i2','t-ops'),('i2','t-events')`,
			`INSERT INTO events(id,name,starts_at,created_at,updated_at,host_subteam_id) VALUES('e1','Demo night','2026-12-01T02:00:00Z',1,1,'t-ops')`,
			`INSERT INTO org_cal_events(id,calendar_key,title,starts_at,ends_at,created_at,updated_at) VALUES('c1','internal','Sync','2026-12-01T02:00:00Z','2026-12-01T03:00:00Z',1,1),('c2','internal','Retro','2026-12-02T02:00:00Z','2026-12-02T03:00:00Z',1,1)`,
			// c1 invites both teams (the move must not collide with the primary key); c2 only Operations.
			`INSERT INTO org_cal_invitees(event_id,kind,ref) VALUES('c1','subteam','t-ops'),('c1','subteam','t-design'),('c2','subteam','t-ops'),('c2','user','u1')`,
		} {
			if err := w.Exec(ctx, stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
		use, err := w.SubteamUsage(ctx, "t-ops")
		if err != nil || use != (SubteamUse{Profiles: 2, Invites: 2, Events: 1, CalendarInvitees: 2}) {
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
		if _, err := w.DeleteSubteam(ctx, "t-ops", "t-design"); err != nil {
			t.Fatalf("delete with reassign: %v", err)
		}
		if _, err := w.SubteamByID(ctx, "t-ops"); !errors.Is(err, ErrNotFound) {
			t.Errorf("team still there: %v", err)
		}
		// u1 had only Operations and moves to the target; u2 had Events too and just loses it.
		if got := teamsOf(t, ctx, w, "u1"); got != "t-design" {
			t.Errorf("one team: moved to %q, want t-design", got)
		}
		if got := teamsOf(t, ctx, w, "u2"); got != "t-events" {
			t.Errorf("several teams: left with %q, want t-events", got)
		}
		i1, err := w.InviteByID(ctx, "i1")
		if err != nil || strings.Join(i1.SubteamIDs, ",") != "t-design" {
			t.Errorf("invite with one team: %+v %v", i1, err)
		}
		i2, err := w.InviteByID(ctx, "i2")
		if err != nil || strings.Join(i2.SubteamIDs, ",") != "t-events" {
			t.Errorf("invite with two teams: %+v %v", i2, err)
		}
		moved, err := w.SubteamUsage(ctx, "t-design")
		if err != nil || moved != (SubteamUse{Profiles: 2, Invites: 1, Events: 1, CalendarInvitees: 2}) {
			t.Errorf("after the move %+v %v", moved, err)
		}
		if left, _ := w.SubteamUsage(ctx, "t-ops"); left.Total() != 0 {
			t.Errorf("rows left on the removed team: %+v", left)
		}
		var users int
		if err := w.q.QueryRowContext(ctx, `SELECT count(*) FROM org_cal_invitees WHERE kind='user'`).Scan(&users); err != nil || users != 1 {
			t.Errorf("a user invitee was touched: %d %v", users, err)
		}
		if _, err := w.DeleteSubteam(ctx, "t-missing", ""); !errors.Is(err, ErrNotFound) {
			t.Errorf("delete unknown: %v", err)
		}
		// An unused team needs no target.
		if _, err := w.CreateSubteam(ctx, "t-build", "Build", false); err != nil {
			return err
		}
		if _, err := w.DeleteSubteam(ctx, "t-build", ""); err != nil {
			t.Errorf("delete unused: %v", err)
		}
		// Down to one team. Before organization setup is complete even that one may go
		// (here it is in use, so it has nowhere to move its people and stays for that reason).
		if _, err := w.DeleteSubteam(ctx, "t-events", "t-design"); err != nil {
			t.Fatalf("delete down to one team: %v", err)
		}
		if _, err := w.DeleteSubteam(ctx, "t-design", ""); !errors.Is(err, ErrTeamInUse) {
			t.Errorf("last team, in use, setup not complete: %v", err)
		}
		if _, err := w.CompleteOrgSetup(ctx, 5); err != nil {
			return err
		}
		if _, err := w.DeleteSubteam(ctx, "t-design", ""); !errors.Is(err, ErrLastTeam) {
			t.Errorf("last team once setup is complete: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Before setup is complete the last team can be removed, leaving none.
func TestLastUnusedTeamCanGoBeforeSetupCompletes(t *testing.T) {
	t.Parallel()
	db, ctx := teamsDB(t)
	err := db.Write(ctx, func(w *Queries) error {
		if _, err := w.CreateSubteam(ctx, "t-ops", "Operations", false); err != nil {
			return err
		}
		if _, err := w.DeleteSubteam(ctx, "t-ops", ""); err != nil {
			t.Errorf("delete the only team before setup: %v", err)
		}
		if n, err := w.TeamCount(ctx); err != nil || n != 0 {
			t.Errorf("teams left: %d %v", n, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A team invitee reaches a person through each of their teams, and their address is sent once.
func TestCalendarTeamInviteesUseMemberships(t *testing.T) {
	t.Parallel()
	db, ctx := teamsDB(t)
	err := db.Write(ctx, func(w *Queries) error {
		teamFixture(t, ctx, w)
		for _, stmt := range []string{
			`INSERT INTO org_cal_events(id,calendar_key,title,starts_at,ends_at,created_at,updated_at) VALUES('c1','internal','Sync','2026-12-01T02:00:00Z','2026-12-01T03:00:00Z',1,1),('c2','internal','Retro','2026-12-02T02:00:00Z','2026-12-02T03:00:00Z',1,1)`,
			// c1 invites both of u2's teams; c2 only Events, which u2 is on as their second team.
			`INSERT INTO org_cal_invitees(event_id,kind,ref) VALUES('c1','subteam','t-ops'),('c1','subteam','t-events'),('c2','subteam','t-events')`,
		} {
			if err := w.Exec(ctx, stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
		emails, err := w.OrgInviteeEmails(ctx, "c1")
		if err != nil {
			return err
		}
		sort.Strings(emails)
		if got := strings.Join(emails, ","); got != "one@example.org,two@example.org" {
			t.Errorf("c1 emails = %q", got)
		}
		emails, err = w.OrgInviteeEmails(ctx, "c2")
		if err != nil || strings.Join(emails, ",") != "two@example.org" {
			t.Errorf("c2 emails = %v %v", emails, err)
		}
		exp, err := w.OrgInviteeExpansion(ctx, "c1")
		if err != nil {
			return err
		}
		ops := append([]string{}, exp["subteam:t-ops"]...)
		sort.Strings(ops)
		if strings.Join(ops, ",") != "one@example.org,two@example.org" || strings.Join(exp["subteam:t-events"], ",") != "two@example.org" {
			t.Errorf("expansion = %+v", exp)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
