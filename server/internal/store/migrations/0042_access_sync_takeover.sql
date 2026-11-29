-- Officer access sync: an owner's take-over of emails already in the dashboard's Access group
-- that it had no record of (for example after a database restore). A taken-over row is an
-- ordinary 'added' row with source 'account'; these two columns say who took it over and when,
-- so the page can show it and an owner can release it before the pass that would remove it.
-- Additive and nullable: the previous image never names the columns and keeps working.
ALTER TABLE access_sync_members ADD COLUMN taken_over_at INTEGER;
--> statement-breakpoint
ALTER TABLE access_sync_members ADD COLUMN taken_over_by TEXT;
