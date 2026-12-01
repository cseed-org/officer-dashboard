-- Organization setup resumes where it stopped: the furthest step leadership has reached is
-- kept here, not in the browser, so signing out, closing the tab or using another device
-- returns to it. Steps, in order: organization, teams, connections, review, then invite
-- (setup is finished, the first invitations are being sent) and done (the wizard was left).
-- An install whose setup is already finished is done.
ALTER TABLE club_settings ADD COLUMN org_setup_step TEXT NOT NULL DEFAULT 'organization'
  CHECK(org_setup_step IN ('organization','teams','connections','review','invite','done'));
--> statement-breakpoint
UPDATE club_settings SET org_setup_step='done' WHERE id=1 AND org_setup_completed_at IS NOT NULL;
