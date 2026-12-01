-- Several teams per person, no preset team, and design powers as a switch on any team.
--
-- handles_design replaces the match on the team name "Design": members of any team with the
-- switch on run the design desk. An existing team named Design keeps its powers.
ALTER TABLE subteams ADD COLUMN handles_design INTEGER NOT NULL DEFAULT 0 CHECK(handles_design IN (0,1));
--> statement-breakpoint
UPDATE subteams SET handles_design=1 WHERE trim(name)='Design' COLLATE NOCASE;
--> statement-breakpoint
-- A person's teams. Rows exist once the person has a profile; all teams are equal.
CREATE TABLE officer_subteams (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 subteam_id TEXT NOT NULL REFERENCES subteams(id),
 PRIMARY KEY(user_id, subteam_id)
) WITHOUT ROWID;
--> statement-breakpoint
CREATE INDEX officer_subteams_team ON officer_subteams(subteam_id);
--> statement-breakpoint
INSERT INTO officer_subteams(user_id, subteam_id) SELECT user_id, subteam_id FROM officer_profiles;
--> statement-breakpoint
-- The teams an invite gives, held there until the invitee finishes onboarding.
CREATE TABLE invite_subteams (
 invite_id TEXT NOT NULL REFERENCES invites(id) ON DELETE CASCADE,
 subteam_id TEXT NOT NULL REFERENCES subteams(id),
 PRIMARY KEY(invite_id, subteam_id)
) WITHOUT ROWID;
--> statement-breakpoint
CREATE INDEX invite_subteams_team ON invite_subteams(subteam_id);
--> statement-breakpoint
INSERT INTO invite_subteams(invite_id, subteam_id) SELECT id, subteam_id FROM invites;
--> statement-breakpoint
-- No preset team: the Design row that migration 0008 added goes away where nothing uses it
-- and organization setup has not finished. An install in use keeps it as an ordinary team
-- with the switch on. (Design requests never pointed at a team.)
DELETE FROM subteams WHERE id='team-design'
 AND (SELECT org_setup_completed_at FROM club_settings WHERE id=1) IS NULL
 AND NOT EXISTS(SELECT 1 FROM officer_subteams WHERE subteam_id='team-design')
 AND NOT EXISTS(SELECT 1 FROM invite_subteams WHERE subteam_id='team-design')
 AND NOT EXISTS(SELECT 1 FROM events WHERE host_subteam_id='team-design')
 AND NOT EXISTS(SELECT 1 FROM org_cal_invitees WHERE kind='subteam' AND ref='team-design');
--> statement-breakpoint
-- The single-team columns are gone, not kept as legacy: both were NOT NULL with a foreign
-- key, so a kept column would need a value on every insert and would block removing its
-- team. DROP COLUMN leaves each table's rows, indexes and triggers in place (no rebuild).
ALTER TABLE officer_profiles DROP COLUMN subteam_id;
--> statement-breakpoint
ALTER TABLE invites DROP COLUMN subteam_id;
