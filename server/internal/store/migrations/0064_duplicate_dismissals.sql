-- Two records an officer said are not the same person (Members → Needs review). It holds IDs and the
-- kind of evidence, never a name or an address. The pair is listed again only for a stronger kind,
-- so a pair has one row for each kind it was answered for, and Undo takes away only its own.
-- pair says what the IDs are. 'members': two D1 person_ids, the lower one first. 'officer_member':
-- a users.id and a person_id. The IDs have no foreign key, because every sync refills the mirror.
CREATE TABLE duplicate_dismissals (
 id TEXT PRIMARY KEY,
 pair TEXT NOT NULL CHECK(pair IN ('members','officer_member')),
 a_id TEXT NOT NULL,
 b_id TEXT NOT NULL,
 reason TEXT NOT NULL CHECK(reason IN ('uw_email','email','name','preferred_name')),
 decided_by TEXT REFERENCES users(id),
 decided_at INTEGER NOT NULL,
 UNIQUE(pair, a_id, b_id, reason),
 CHECK(pair <> 'members' OR a_id < b_id)
);
--> statement-breakpoint
-- The audit entry for such an answer is filed under one of the two and names the other. Deleting the
-- other blanks it, as it does the five kinds of entry of migration 0059: only those two actions are
-- new here.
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
    OR OLD.action IN ('attendee.merged','attendance.moved','member_email.removed','match_review.confirmed','match_review.rejected','member.duplicate_dismissed','member.duplicate_dismissal_undone')
     AND EXISTS (SELECT 1 FROM audit_log d, json_each(d.after_json, '$.alsoBlanked') j WHERE d.entity_type = 'member' AND d.action = 'member.deleted' AND j.value = OLD.id)
  )
)
BEGIN
  SELECT RAISE(ABORT, 'audit_log is append-only');
END;
