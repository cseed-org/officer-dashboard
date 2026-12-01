-- The sign-in email is derived, not typed: it is the person's school email, unless the flag
-- access_use_personal is on, in which case it is their personal email. users.access_email and
-- invites.access_email stay as the stored result the Access sync reads; the dashboard
-- recomputes them whenever one of the three inputs changes (store/access_email.go).
--
-- The school and personal emails move from officer_profiles to users, because a person has
-- them from the moment they are invited or added, before a profile exists. An invite carries
-- them until it is accepted.
ALTER TABLE users ADD COLUMN school_email TEXT CHECK(school_email IS NULL OR
 (school_email = lower(trim(school_email)) AND length(school_email) BETWEEN 3 AND 254 AND instr(school_email, '@') > 1));
--> statement-breakpoint
ALTER TABLE users ADD COLUMN personal_email TEXT CHECK(personal_email IS NULL OR
 (personal_email = lower(trim(personal_email)) AND length(personal_email) BETWEEN 3 AND 254 AND instr(personal_email, '@') > 1));
--> statement-breakpoint
ALTER TABLE users ADD COLUMN access_use_personal INTEGER NOT NULL DEFAULT 0 CHECK(access_use_personal IN (0,1));
--> statement-breakpoint
ALTER TABLE invites ADD COLUMN school_email TEXT CHECK(school_email IS NULL OR
 (school_email = lower(trim(school_email)) AND length(school_email) BETWEEN 3 AND 254 AND instr(school_email, '@') > 1));
--> statement-breakpoint
ALTER TABLE invites ADD COLUMN personal_email TEXT CHECK(personal_email IS NULL OR
 (personal_email = lower(trim(personal_email)) AND length(personal_email) BETWEEN 3 AND 254 AND instr(personal_email, '@') > 1));
--> statement-breakpoint
ALTER TABLE invites ADD COLUMN access_use_personal INTEGER NOT NULL DEFAULT 0 CHECK(access_use_personal IN (0,1));
--> statement-breakpoint
-- Every sign-in address an owner has had while an owner, however it changed: an
-- administrator's edit, a capture from a verified Cloudflare sign-in, this migration. The Access sync never removes
-- an address listed here for someone who is an owner now (accesssync: owner protection).
-- Triggers fill it, so no code path can forget to.
CREATE TABLE owner_access_emails (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 email TEXT NOT NULL CHECK(email = lower(trim(email)) AND instr(email, '@') > 1),
 PRIMARY KEY(user_id, email)
) WITHOUT ROWID;
--> statement-breakpoint
CREATE TRIGGER owner_access_emails_insert AFTER INSERT ON users
WHEN NEW.is_owner = 1 AND NEW.access_email IS NOT NULL
BEGIN INSERT OR IGNORE INTO owner_access_emails(user_id, email) VALUES(NEW.id, NEW.access_email); END;
--> statement-breakpoint
CREATE TRIGGER owner_access_emails_update AFTER UPDATE OF access_email, is_owner ON users
WHEN NEW.is_owner = 1
BEGIN
 INSERT OR IGNORE INTO owner_access_emails(user_id, email) SELECT NEW.id, NEW.access_email WHERE NEW.access_email IS NOT NULL;
 INSERT OR IGNORE INTO owner_access_emails(user_id, email) SELECT NEW.id, OLD.access_email WHERE OLD.access_email IS NOT NULL AND OLD.is_owner = 1;
END;
--> statement-breakpoint
-- What was protected until now: today's owners' addresses, and those in the before-images of
-- their user.updated entries.
INSERT OR IGNORE INTO owner_access_emails(user_id, email) SELECT id, access_email FROM users WHERE is_owner = 1 AND access_email IS NOT NULL;
--> statement-breakpoint
INSERT OR IGNORE INTO owner_access_emails(user_id, email)
 SELECT u.id, json_extract(a.before_json, '$.accessEmail') FROM users u
 JOIN audit_log a ON a.entity_type = 'user' AND a.entity_id = u.id AND a.action = 'user.updated'
 WHERE u.is_owner = 1 AND json_extract(a.before_json, '$.accessEmail') IS NOT NULL
 AND json_extract(a.before_json, '$.accessEmail') = lower(trim(json_extract(a.before_json, '$.accessEmail')))
 AND instr(json_extract(a.before_json, '$.accessEmail'), '@') > 1;
--> statement-breakpoint
-- A profile value that fails the application's email rule (older rows were not always
-- checked) is not used. The original is kept in an audit entry, so nothing is lost when the
-- profile columns go.
INSERT INTO audit_log(id, action, entity_type, entity_id, after_json, created_at)
 SELECT lower(hex(randomblob(16))), 'access_email.migration_rejected', 'user', p.user_id,
  json_object('field', f.field, 'value', f.value, 'source', 'migration'), CAST(strftime('%s','now') AS INTEGER) * 1000
 FROM officer_profiles p
 JOIN (SELECT user_id, 'schoolEmail' AS field, school_email AS value FROM officer_profiles
       UNION ALL SELECT user_id, 'personalEmail', personal_email FROM officer_profiles) f ON f.user_id = p.user_id
 WHERE trim(coalesce(f.value, '')) <> ''
 AND NOT (app_is_email(lower(trim(f.value))) AND length(trim(f.value)) <= 254);
--> statement-breakpoint
-- What each officer typed in their profile, trimmed and lower-cased, when it passes.
UPDATE users SET
 school_email = (SELECT lower(trim(p.school_email)) FROM officer_profiles p WHERE p.user_id = users.id
  AND app_is_email(lower(trim(p.school_email))) AND length(trim(p.school_email)) <= 254),
 personal_email = (SELECT lower(trim(p.personal_email)) FROM officer_profiles p WHERE p.user_id = users.id
  AND app_is_email(lower(trim(p.personal_email))) AND length(trim(p.personal_email)) <= 254);
--> statement-breakpoint
-- People who already have a sign-in email keep it, so nobody's one-time code moves.
-- No school email: the sign-in email is their school email.
UPDATE users SET school_email = access_email WHERE access_email IS NOT NULL AND school_email IS NULL;
--> statement-breakpoint
-- A sign-in email that differs from the school email is their personal email, with the flag
-- on. A different personal email they had typed is replaced; the audit log keeps it.
INSERT INTO audit_log(id, action, entity_type, entity_id, after_json, created_at)
 SELECT lower(hex(randomblob(16))), 'access_email.migrated', 'user', id,
  json_object('accessEmail', access_email, 'schoolEmail', school_email, 'previousPersonalEmail', personal_email, 'usePersonalEmail', json('true'), 'source', 'migration'),
  CAST(strftime('%s','now') AS INTEGER) * 1000
 FROM users WHERE access_email IS NOT NULL AND school_email <> access_email AND personal_email IS NOT NULL AND personal_email <> access_email;
--> statement-breakpoint
UPDATE users SET personal_email = access_email, access_use_personal = 1 WHERE access_email IS NOT NULL AND school_email <> access_email;
--> statement-breakpoint
-- People with a school email and no sign-in email get it from the school email, unless
-- another account or an open invite already signs in with that address, or an earlier
-- account that is also waiting for it has the same school email. Those are skipped and
-- listed below. (An earlier account that signs in with its personal email does not count:
-- it is not using the school address.)
UPDATE users SET access_email = school_email
 WHERE access_email IS NULL AND access_use_personal = 0 AND school_email IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM users o WHERE o.id <> users.id AND o.access_email = users.school_email)
 AND NOT EXISTS (SELECT 1 FROM users o WHERE o.rowid < users.rowid AND o.access_email IS NULL AND o.access_use_personal = 0 AND o.school_email = users.school_email)
 AND NOT EXISTS (SELECT 1 FROM invites i WHERE i.accepted_at IS NULL AND i.access_email = users.school_email);
--> statement-breakpoint
-- The skipped ones, as the conflict entries leadership sees at the top of the Officers page,
-- naming who has the address.
INSERT INTO audit_log(id, actor_user_id, action, entity_type, entity_id, after_json, created_at)
 SELECT lower(hex(randomblob(16))), id, 'access_email.conflict', 'user', id,
  json_object('accessEmail', school_email, 'source', 'migration',
   'heldBy', CASE WHEN EXISTS (SELECT 1 FROM users o WHERE o.id <> users.id AND o.access_email = users.school_email) THEN 'user'
    WHEN EXISTS (SELECT 1 FROM invites i WHERE i.accepted_at IS NULL AND i.access_email = users.school_email) THEN 'invite' ELSE '' END,
   'heldByName', coalesce((SELECT o.name FROM users o WHERE o.id <> users.id AND o.access_email = users.school_email),
    (SELECT i.name FROM invites i WHERE i.accepted_at IS NULL AND i.access_email = users.school_email), '')),
  CAST(strftime('%s','now') AS INTEGER) * 1000
 FROM users WHERE access_email IS NULL AND access_use_personal = 0 AND school_email IS NOT NULL;
--> statement-breakpoint
-- An invite's email was typed as the sign-in email: it is the invitee's school email.
UPDATE invites SET school_email = access_email WHERE access_email IS NOT NULL;
--> statement-breakpoint
ALTER TABLE officer_profiles DROP COLUMN school_email;
--> statement-breakpoint
ALTER TABLE officer_profiles DROP COLUMN personal_email;
