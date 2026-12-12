-- Member admin: Remove (with a 30-day Undo), Delete, and the potential alum mark.
-- Both tables are keyed by the D1 person_id with no foreign key, because the member mirror is
-- wiped and refilled by every sync (ReplaceMembers) and these rows must outlive that.
--
-- member_status holds one row per removed member until they are undone or deleted.
-- 'removing' is written before D1 is called, so a crash or a lost answer never loses the
-- member's record: the row says what was being removed and the removal can be finished.
-- 'removed' can be undone until undo_until; after that the private copy is erased and the row
-- becomes 'expired' (snapshot_json '{}'), which keeps Delete possible and nothing else.
-- 'restored' is undone, but a delete D1 never answered may still run: the member is an ordinary
-- one again, and the copy stays until a later sync finds every row in D1.
-- unanswered_at is when that delete was sent. mismatch is what the last sync found: 'back', D1
-- has a removed member again; 'gone', D1 lacks rows of a restored one.
-- snapshot_json is the member's D1 row and submissions; undo_json is what else Remove changed,
-- and once expired which survey, Luma guest, host and attendee rows have an email of theirs
-- (event_guests rows say so themselves, in member_id). registered_again is the join date of a
-- different record D1 has under the same ID since the removal.
CREATE TABLE member_status (
 person_id TEXT PRIMARY KEY,
 state TEXT NOT NULL CHECK(state IN ('removing','removed','restored','expired')),
 removed_at INTEGER NOT NULL,
 removed_by TEXT,
 undo_until INTEGER NOT NULL,
 snapshot_json TEXT NOT NULL CHECK(json_valid(snapshot_json)),
 undo_json TEXT CHECK(undo_json IS NULL OR json_valid(undo_json)),
 registered_again TEXT,
 unanswered_at INTEGER,
 mismatch TEXT CHECK(mismatch IN ('back','gone')),
 CHECK(state <> 'expired' OR snapshot_json = '{}')
);
--> statement-breakpoint
-- name is filled when a marked member's private copy is erased, so the mark stays readable.
CREATE TABLE member_flags (
 person_id TEXT PRIMARY KEY,
 potential_alum_at INTEGER,
 potential_alum_by TEXT,
 note TEXT,
 name TEXT
);
--> statement-breakpoint
-- The Luma ids of people Delete erased from past events, and nothing else about them: a later
-- import, webhook or Luma check that names one is skipped, so it can't bring them back. A guest id
-- is one registration; a host id is the person's own, so it counts for that event only.
CREATE TABLE erased_guests (luma_guest_id TEXT PRIMARY KEY) WITHOUT ROWID;
--> statement-breakpoint
CREATE TABLE erased_hosts (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 host_id TEXT NOT NULL,
 PRIMARY KEY(event_id, host_id)
) WITHOUT ROWID;
--> statement-breakpoint
-- Guests Delete left under an address that another member has too, with a third person's name on
-- them. The address alone would put them in that member's history, so it doesn't, unless the name
-- becomes theirs.
CREATE TABLE guests_apart (guest_row_id TEXT PRIMARY KEY REFERENCES event_guests(id) ON DELETE CASCADE) WITHOUT ROWID;
--> statement-breakpoint
-- Delete erases a member for good, and earlier edits left copies of their record in the audit
-- log. The log stays append-only with one exception: once a member's deletion is itself in the
-- log ('member.deleted'), both snapshots of that member's other entries may be blanked, together
-- and with nothing else changed. Who did what to which id, and when, always stays.
-- Five kinds of entry can be about the member and filed under somebody else. Those may be blanked
-- when the deletion names them, in its alsoBlanked list.
DROP TRIGGER audit_log_no_update;
--> statement-breakpoint
CREATE TRIGGER audit_log_no_update
BEFORE UPDATE ON audit_log
WHEN NOT (
  OLD.action <> 'member.deleted'
  AND NEW.before_json IS NULL AND NEW.after_json IS NULL
  AND NEW.rowid IS OLD.rowid AND NEW.id IS OLD.id
  AND NEW.actor_user_id IS OLD.actor_user_id AND NEW.actor_token_id IS OLD.actor_token_id AND NEW.actor_agent_id IS OLD.actor_agent_id
  AND NEW.action IS OLD.action AND NEW.entity_type IS OLD.entity_type AND NEW.entity_id IS OLD.entity_id
  AND NEW.created_at IS OLD.created_at
  AND (
    OLD.entity_type = 'member' AND EXISTS (SELECT 1 FROM audit_log d WHERE d.entity_type = 'member' AND d.entity_id = OLD.entity_id AND d.action = 'member.deleted')
    OR OLD.action IN ('attendee.merged','attendance.moved','member_email.removed','match_review.confirmed','match_review.rejected')
     AND EXISTS (SELECT 1 FROM audit_log d, json_each(d.after_json, '$.alsoBlanked') j WHERE d.entity_type = 'member' AND d.action = 'member.deleted' AND j.value = OLD.id)
  )
)
BEGIN
  SELECT RAISE(ABORT, 'audit_log is append-only');
END;
