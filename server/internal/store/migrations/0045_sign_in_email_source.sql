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
-- What each officer typed in their profile, trimmed and lower-cased. A value that is not an
-- address (older rows were not checked) is left behind.
UPDATE users SET
 school_email = (SELECT lower(trim(p.school_email)) FROM officer_profiles p WHERE p.user_id = users.id
  AND length(trim(p.school_email)) BETWEEN 3 AND 254 AND instr(trim(p.school_email), '@') > 1),
 personal_email = (SELECT lower(trim(p.personal_email)) FROM officer_profiles p WHERE p.user_id = users.id
  AND length(trim(p.personal_email)) BETWEEN 3 AND 254 AND instr(trim(p.personal_email), '@') > 1);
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
-- another account or an open invite already has that address, or an earlier account has the
-- same school email. Those are skipped and listed below.
UPDATE users SET access_email = school_email
 WHERE access_email IS NULL AND school_email IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM users o WHERE o.id <> users.id AND o.access_email = users.school_email)
 AND NOT EXISTS (SELECT 1 FROM users o WHERE o.rowid < users.rowid AND o.school_email = users.school_email)
 AND NOT EXISTS (SELECT 1 FROM invites i WHERE i.accepted_at IS NULL AND i.access_email = users.school_email);
--> statement-breakpoint
-- The skipped ones, as the conflict entries leadership sees at the top of the Officers page.
INSERT INTO audit_log(id, actor_user_id, action, entity_type, entity_id, after_json, created_at)
 SELECT lower(hex(randomblob(16))), id, 'access_email.conflict', 'user', id,
  json_object('accessEmail', school_email, 'source', 'migration',
   'heldBy', CASE WHEN EXISTS (SELECT 1 FROM users o WHERE o.id <> users.id AND o.access_email = users.school_email) THEN 'user' ELSE 'invite' END,
   'heldByName', coalesce((SELECT o.name FROM users o WHERE o.id <> users.id AND o.access_email = users.school_email),
    (SELECT i.name FROM invites i WHERE i.accepted_at IS NULL AND i.access_email = users.school_email), '')),
  CAST(strftime('%s','now') AS INTEGER) * 1000
 FROM users WHERE access_email IS NULL AND school_email IS NOT NULL;
--> statement-breakpoint
-- An invite's email was typed as the sign-in email: it is the invitee's school email.
UPDATE invites SET school_email = access_email WHERE access_email IS NOT NULL;
--> statement-breakpoint
ALTER TABLE officer_profiles DROP COLUMN school_email;
--> statement-breakpoint
ALTER TABLE officer_profiles DROP COLUMN personal_email;
