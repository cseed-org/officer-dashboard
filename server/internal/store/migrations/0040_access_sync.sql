-- Officer access sync (PR 2 of the Cloudflare Access sync). 0039 made the three tables; this
-- adds the state the worker needs and the triggers that tell it the roster changed. It only
-- adds a row, nullable columns and triggers: nothing runs until the club configures the sync.
INSERT OR IGNORE INTO access_sync_state(id) VALUES(1);
--> statement-breakpoint
-- The group's content (a hash of every field but updated_at) as of the dashboard's last
-- verified write or an owner's approval. A different hash means someone else changed the group.
ALTER TABLE access_sync_state ADD COLUMN group_fingerprint TEXT;
--> statement-breakpoint
-- The content an unconfirmed write would produce, so a write that landed before a crash or
-- timeout isn't mistaken for a hand edit.
ALTER TABLE access_sync_state ADD COLUMN pending_fingerprint TEXT;
--> statement-breakpoint
-- Set when the group changed behind the dashboard's back; removals wait for an owner until then.
ALTER TABLE access_sync_state ADD COLUMN drift_at INTEGER;
--> statement-breakpoint
-- Why the sync is paused: 'owner', or what the worker didn't expect (verify, group_missing, rejected_write).
ALTER TABLE access_sync_state ADD COLUMN paused_reason TEXT;
--> statement-breakpoint
-- When the current run of failures began (the banner shows after 15 minutes).
ALTER TABLE access_sync_state ADD COLUMN failing_since INTEGER;
--> statement-breakpoint
-- The held plan an owner approved, by fingerprint; a plan that changed since needs a new approval.
ALTER TABLE access_sync_state ADD COLUMN approved_fingerprint TEXT;
--> statement-breakpoint
-- When the plan was held, and when Cloudflare last refused a session revoke (403).
ALTER TABLE access_sync_state ADD COLUMN held_at INTEGER;
--> statement-breakpoint
ALTER TABLE access_sync_state ADD COLUMN revoke_refused_at INTEGER;
--> statement-breakpoint
-- Who should be in the group can change only through these columns; each change bumps the
-- generation so the worker plans again.
CREATE TRIGGER access_sync_user_insert AFTER INSERT ON users BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;
--> statement-breakpoint
CREATE TRIGGER access_sync_user_update AFTER UPDATE OF access_email,active,is_owner ON users BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;
--> statement-breakpoint
CREATE TRIGGER access_sync_user_delete AFTER DELETE ON users BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;
--> statement-breakpoint
CREATE TRIGGER access_sync_invite_insert AFTER INSERT ON invites BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;
--> statement-breakpoint
CREATE TRIGGER access_sync_invite_update AFTER UPDATE ON invites BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;
--> statement-breakpoint
CREATE TRIGGER access_sync_invite_delete AFTER DELETE ON invites BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;
