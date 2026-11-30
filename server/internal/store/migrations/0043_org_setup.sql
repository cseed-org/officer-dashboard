-- Organization setup: the organization's own name, and when leadership finished the
-- one-time setup of a new install. An install already in use (anyone has a profile, an
-- invite exists, or there is more than the bootstrap owner) is marked complete and keeps
-- the name it has always shown. Migrations run before the bootstrap owner is created, so a
-- new install has no users here and goes through setup.
ALTER TABLE club_settings ADD COLUMN org_name TEXT NOT NULL DEFAULT '';
--> statement-breakpoint
ALTER TABLE club_settings ADD COLUMN org_setup_completed_at INTEGER;
--> statement-breakpoint
UPDATE club_settings SET org_name='CSEED',
  org_setup_completed_at=CAST(strftime('%s','now') AS INTEGER)*1000
WHERE id=1 AND (EXISTS(SELECT 1 FROM officer_profiles)
  OR EXISTS(SELECT 1 FROM invites)
  OR (SELECT count(*) FROM users) > 1);
