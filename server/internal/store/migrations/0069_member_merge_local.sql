-- The dashboard's side of a member merge (store/member_merge_move.go).
-- moved_json is what the move really changed here, in the layout of local_json. local_json stays what
-- the officer agreed to: guests go on signing up while Cloudflare hasn't answered.
ALTER TABLE member_merges ADD COLUMN moved_json TEXT CHECK(moved_json IS NULL OR json_valid(moved_json));
--> statement-breakpoint
-- A member record that was merged into another, one row per registration: the same ID with another
-- join date is somebody else, and so is the member it became. trace_json is private: the names and
-- emails both records had, and the officer accounts with those. It outlives the merge's own row, so
-- that Remove and Delete still find what is theirs.
-- No foreign key: every sync refills the mirror. merge_id outlives its row.
CREATE TABLE merged_members (
 old_id TEXT NOT NULL,
 old_joined TEXT NOT NULL,
 person_id TEXT NOT NULL CHECK(person_id <> old_id),
 person_joined TEXT NOT NULL,
 merge_id TEXT NOT NULL,
 merged_at INTEGER NOT NULL,
 trace_json TEXT NOT NULL CHECK(json_valid(trace_json)),
 PRIMARY KEY(old_id, old_joined)
);
--> statement-breakpoint
CREATE INDEX merged_members_person ON merged_members(person_id);
--> statement-breakpoint
-- As in 0064, and the entries of a merge: they are filed under the kept member and name the other.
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
    OR OLD.action IN ('attendee.merged','attendance.moved','member_email.removed','match_review.confirmed','match_review.rejected','member.duplicate_dismissed','member.duplicate_dismissal_undone',
      'member.merge_requested','member.merged','member.merge_failed','member.merge_unconfirmed','member.merge_unfinished',
      'member.merge_undo_requested','member.merge_undone','member.merge_undo_failed','member.merge_undo_unconfirmed')
     AND EXISTS (SELECT 1 FROM audit_log d, json_each(d.after_json, '$.alsoBlanked') j WHERE d.entity_type = 'member' AND d.action = 'member.deleted' AND j.value = OLD.id)
  )
)
BEGIN
  SELECT RAISE(ABORT, 'audit_log is append-only');
END;
