package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// 0044 moves each person and invite from one team to a list of teams, turns the Design
// team's powers into a switch, and removes the preset Design team where nobody uses it.

func column(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.Query(query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

func TestMultiTeamsMigrationRemovesOnlyAnUnusedPresetTeam(t *testing.T) {
	t.Parallel()
	const owner = `INSERT INTO users(id,discord_id,name,role,is_owner,active,created_at,updated_at) VALUES('u-owner','100000000000000001','Owner','leadership',1,1,1,1)`
	const done = `UPDATE club_settings SET org_name='Club', org_setup_completed_at=5 WHERE id=1`
	const event = `INSERT INTO events(id,name,starts_at,created_at,updated_at,host_subteam_id) VALUES('e1','Demo night','2026-12-01T02:00:00Z',1,1,'team-design')`
	const calEvent = `INSERT INTO org_cal_events(id,calendar_key,title,starts_at,ends_at,created_at,updated_at) VALUES('c1','internal','Sync','2026-12-01T02:00:00Z','2026-12-01T03:00:00Z',1,1)`
	cases := []struct {
		name  string
		rows  []string
		teams string
	}{
		{"empty database", nil, ""},
		{"only the bootstrap owner, setup not complete", []string{owner}, ""},
		{"setup not complete, another team exists", []string{owner, `INSERT INTO subteams(id,name) VALUES('t-ops','Operations')`}, "t-ops:0"},
		{"setup complete, nothing on Design", []string{owner, done}, "team-design:1"},
		{"a profile on Design", []string{owner, `INSERT INTO officer_profiles(user_id,subteam_id,phone,birthday) VALUES('u-owner','team-design','+12065550100','01-15')`}, "team-design:1"},
		{"an invite on Design", []string{owner, `INSERT INTO invites(id,name,discord_id,subteam_id,invited_by,method,token_hash,created_at) VALUES('i1','New','100000000000000009','team-design','u-owner','link','h',1)`}, "team-design:1"},
		{"an event hosted by Design", []string{owner, event}, "team-design:1"},
		{"a calendar invitee on Design", []string{owner, calEvent, `INSERT INTO org_cal_invitees(event_id,kind,ref) VALUES('c1','subteam','team-design')`}, "team-design:1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, must := upgradeFrom(t, "0044")
			for _, row := range tc.rows {
				must(row)
			}
			if err := migrate(context.Background(), db); err != nil {
				t.Fatal(err)
			}
			if got := column(t, db, `SELECT id||':'||handles_design FROM subteams ORDER BY id`); got != tc.teams {
				t.Fatalf("teams after the migration = %q, want %q", got, tc.teams)
			}
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil || n != MigrationCount() {
				t.Fatalf("migrations applied = %d, want %d (%v)", n, MigrationCount(), err)
			}
			if err := migrate(context.Background(), db); err != nil { // every start reruns it
				t.Fatal(err)
			}
		})
	}
}

func TestMultiTeamsMigrationKeepsEveryTeamAsAMembership(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0044")
	must(`INSERT INTO subteams(id,name) VALUES('team-events','Events'),('team-build','Build')`)
	must(`INSERT INTO users(id,discord_id,name,role,is_owner,active,created_at,updated_at) VALUES
 ('u-owner','100000000000000001','Owner','leadership',1,1,1,1),('u-two','100000000000000002','Two','officer',0,1,1,1),
 ('u-none','100000000000000004','No profile','officer',0,1,1,1)`)
	// An invite is accepted after it is made: a trigger refuses invites for existing accounts.
	must(`INSERT INTO invites(id,name,discord_id,subteam_id,invited_by,method,token_hash,expires_at,access_email,created_at) VALUES
 ('i-pending','Pending','100000000000000009','team-build','u-owner','link','h1',9999999999999,'pending@example.org',1),
 ('i-done','Three','100000000000000003','team-design','u-owner','dm','h2',NULL,NULL,1)`)
	must(`INSERT INTO users(id,discord_id,name,role,is_owner,active,created_at,updated_at) VALUES('u-three','100000000000000003','Three','officer',0,1,1,1)`)
	must(`UPDATE invites SET accepted_at=5,user_id='u-three' WHERE id='i-done'`)
	must(`INSERT INTO officer_profiles(user_id,subteam_id,phone,birthday,title,team) VALUES
 ('u-owner','team-events','+12065550100','01-15','President','Board'),('u-two','team-design','+12065550101','02-29',NULL,NULL),('u-three','team-build','+12065550102','12-31',NULL,NULL)`)
	must(`UPDATE club_settings SET org_name='Club', org_setup_completed_at=5 WHERE id=1`)
	// Everything that hangs off the two tables must survive the column drop.
	const shape = `SELECT type||' '||name FROM sqlite_master WHERE tbl_name IN ('invites','officer_profiles') AND name NOT LIKE 'sqlite_%'
 AND name NOT LIKE 'invites_group_email_%' ORDER BY 1` // 0070 adds these
	before := column(t, db, shape)
	if !strings.Contains(before, "trigger invites_no_existing_user") || !strings.Contains(before, "index invites_pending_access_email") {
		t.Fatalf("unexpected starting schema: %s", before)
	}
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if after := column(t, db, shape); after != before {
		t.Errorf("indexes and triggers changed:\n before %s\n after  %s", before, after)
	}
	if got := column(t, db, `SELECT id||':'||handles_design FROM subteams ORDER BY id`); got != "team-build:0,team-design:1,team-events:0" {
		t.Errorf("teams = %q", got)
	}
	if got := column(t, db, `SELECT user_id||'>'||subteam_id FROM officer_subteams ORDER BY 1`); got != "u-owner>team-events,u-three>team-build,u-two>team-design" {
		t.Errorf("memberships = %q", got)
	}
	if got := column(t, db, `SELECT invite_id||'>'||subteam_id FROM invite_subteams ORDER BY 1`); got != "i-done>team-design,i-pending>team-build" {
		t.Errorf("invite teams = %q", got)
	}
	for _, table := range []string{"officer_profiles", "invites"} {
		if got := column(t, db, `SELECT name FROM pragma_table_info(?) WHERE name='subteam_id'`, table); got != "" {
			t.Errorf("%s still has subteam_id", table)
		}
	}
	// The rest of each row is untouched, the deprecated free-text team included.
	if got := column(t, db, `SELECT user_id||'|'||phone||'|'||birthday||'|'||coalesce(title,'')||'|'||coalesce(team,'') FROM officer_profiles ORDER BY 1`); got != "u-owner|+12065550100|01-15|President|Board,u-three|+12065550102|12-31||,u-two|+12065550101|02-29||" {
		t.Errorf("profiles = %q", got)
	}
	if got := column(t, db, `SELECT id||'|'||name||'|'||method||'|'||token_hash||'|'||coalesce(access_email,'')||'|'||coalesce(user_id,'') FROM invites ORDER BY 1`); got != "i-done|Three|dm|h2||u-three,i-pending|Pending|link|h1|pending@example.org|" {
		t.Errorf("invites = %q", got)
	}
	// The invite triggers still fire on the altered table.
	if _, err := db.Exec(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,created_at) VALUES('i-dup','Dup','100000000000000002','u-owner','link','h3',1)`); err == nil {
		t.Error("an invite for a Discord account that already has a user was accepted")
	}
	if _, err := db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM subteams WHERE id='team-build'`); err == nil {
		t.Error("a team with members was deleted from under them")
	}
	// A team named "design" in any letter case had the powers before, so it keeps them. The
	// old designer queries compared the name with NOCASE alone, so a padded " Design " never
	// had them and must not gain them.
	db2, must2 := upgradeFrom(t, "0044")
	must2(`UPDATE subteams SET name='DESIGN' WHERE id='team-design'`)
	must2(`INSERT INTO subteams(id,name) VALUES('t-padded',' Design ')`)
	must2(`UPDATE club_settings SET org_setup_completed_at=5 WHERE id=1`)
	if err := migrate(context.Background(), db2); err != nil {
		t.Fatal(err)
	}
	if got := column(t, db2, `SELECT id||':'||handles_design FROM subteams ORDER BY id`); got != "t-padded:0,team-design:1" {
		t.Errorf("design switch after the migration = %q, want t-padded:0,team-design:1", got)
	}
}
