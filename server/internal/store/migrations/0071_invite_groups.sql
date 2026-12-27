-- One link that lets a named group of people become officers (docs/api.md, "Group invites"). A
-- person is let in by the email Cloudflare Access verified, not by the link alone.
--
-- The link's token is looked up by its hash. sealed_token is the copyable form, encrypted; it is
-- erased when the group ends (its time is over, or someone turned it off).
CREATE TABLE invite_groups (
 id TEXT PRIMARY KEY NOT NULL,
 created_by TEXT NOT NULL REFERENCES users(id),
 token_hash TEXT NOT NULL UNIQUE,
 sealed_token TEXT,
 expires_at INTEGER NOT NULL,
 created_at INTEGER NOT NULL,
 ended_at INTEGER,
 end_reason TEXT CHECK(end_reason IN ('expired','turned_off')),
 never_joined INTEGER NOT NULL DEFAULT 0,
 CHECK((ended_at IS NULL) = (sealed_token IS NOT NULL)),
 CHECK((ended_at IS NULL) = (end_reason IS NULL))
);
--> statement-breakpoint
CREATE INDEX invite_groups_open ON invite_groups(expires_at) WHERE ended_at IS NULL;
--> statement-breakpoint
-- The teams everyone in the group gets. An ended group doesn't keep a team from being deleted.
CREATE TABLE invite_group_subteams (
 group_id TEXT NOT NULL REFERENCES invite_groups(id) ON DELETE CASCADE,
 subteam_id TEXT NOT NULL REFERENCES subteams(id) ON DELETE CASCADE,
 PRIMARY KEY(group_id, subteam_id)
) WITHOUT ROWID;
--> statement-breakpoint
CREATE INDEX invite_group_subteams_team ON invite_group_subteams(subteam_id);
--> statement-breakpoint
-- Someone waiting has a name and an email. Once they joined, both are on their account and only
-- the account is kept here. Whoever still waits when the group ends is deleted.
CREATE TABLE invite_group_people (
 id TEXT PRIMARY KEY NOT NULL,
 group_id TEXT NOT NULL REFERENCES invite_groups(id) ON DELETE CASCADE,
 name TEXT CHECK(name IS NULL OR length(trim(name)) > 0),
 email TEXT CHECK(email IS NULL OR
  (email = lower(trim(email)) AND length(email) BETWEEN 3 AND 254 AND instr(email, '@') > 1)),
 created_at INTEGER NOT NULL,
 joined_at INTEGER,
 user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
 CHECK((joined_at IS NULL) = (email IS NOT NULL)),
 CHECK((joined_at IS NULL) = (name IS NOT NULL)),
 CHECK(user_id IS NULL OR joined_at IS NOT NULL)
);
--> statement-breakpoint
CREATE INDEX invite_group_people_group ON invite_group_people(group_id);
--> statement-breakpoint
CREATE UNIQUE INDEX invite_group_people_email ON invite_group_people(email) WHERE email IS NOT NULL;
--> statement-breakpoint
CREATE UNIQUE INDEX invite_group_people_user ON invite_group_people(user_id) WHERE user_id IS NOT NULL;
--> statement-breakpoint
-- One person per sign-in email, in both directions, as 0039 does for accounts and invites.
CREATE TRIGGER invite_group_people_email_insert BEFORE INSERT ON invite_group_people
WHEN NEW.email IS NOT NULL
 AND (EXISTS (SELECT 1 FROM users WHERE access_email = NEW.email)
  OR EXISTS (SELECT 1 FROM invites WHERE accepted_at IS NULL AND access_email = NEW.email))
BEGIN SELECT RAISE(ABORT, 'access email belongs to an account or a pending invite'); END;
--> statement-breakpoint
CREATE TRIGGER invite_group_people_email_update BEFORE UPDATE OF email ON invite_group_people
WHEN NEW.email IS NOT NULL
 AND (EXISTS (SELECT 1 FROM users WHERE access_email = NEW.email)
  OR EXISTS (SELECT 1 FROM invites WHERE accepted_at IS NULL AND access_email = NEW.email))
BEGIN SELECT RAISE(ABORT, 'access email belongs to an account or a pending invite'); END;
--> statement-breakpoint
CREATE TRIGGER users_group_email_insert BEFORE INSERT ON users
WHEN NEW.access_email IS NOT NULL AND EXISTS (SELECT 1 FROM invite_group_people WHERE email = NEW.access_email)
BEGIN SELECT RAISE(ABORT, 'access email belongs to a group invite'); END;
--> statement-breakpoint
CREATE TRIGGER users_group_email_update BEFORE UPDATE OF access_email ON users
WHEN NEW.access_email IS NOT NULL AND EXISTS (SELECT 1 FROM invite_group_people WHERE email = NEW.access_email)
BEGIN SELECT RAISE(ABORT, 'access email belongs to a group invite'); END;
--> statement-breakpoint
CREATE TRIGGER invites_group_email_insert BEFORE INSERT ON invites
WHEN NEW.access_email IS NOT NULL AND NEW.accepted_at IS NULL
 AND EXISTS (SELECT 1 FROM invite_group_people WHERE email = NEW.access_email)
BEGIN SELECT RAISE(ABORT, 'access email belongs to a group invite'); END;
--> statement-breakpoint
CREATE TRIGGER invites_group_email_update BEFORE UPDATE OF access_email ON invites
WHEN NEW.access_email IS NOT NULL AND NEW.accepted_at IS NULL
 AND EXISTS (SELECT 1 FROM invite_group_people WHERE email = NEW.access_email)
BEGIN SELECT RAISE(ABORT, 'access email belongs to a group invite'); END;
--> statement-breakpoint
-- Who should be in the Access group changes with these; each change makes the sync plan again (0040).
CREATE TRIGGER access_sync_group_person_insert AFTER INSERT ON invite_group_people BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;
--> statement-breakpoint
CREATE TRIGGER access_sync_group_person_update AFTER UPDATE ON invite_group_people BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;
--> statement-breakpoint
CREATE TRIGGER access_sync_group_person_delete AFTER DELETE ON invite_group_people BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;
--> statement-breakpoint
CREATE TRIGGER access_sync_group_expiry AFTER UPDATE OF expires_at, ended_at ON invite_groups BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;
--> statement-breakpoint
-- The group invite the sync added an email for, who that is in it (invite_group_people.id), and
-- whether someone approved it. Kept from before the write, so one that lands without an answer still
-- counts toward the daily limit of group invites. No foreign keys: the person is deleted before their
-- email leaves, and the audit log then names them by these ids, never by name or email.
ALTER TABLE access_sync_members ADD COLUMN invite_group_id TEXT;
--> statement-breakpoint
ALTER TABLE access_sync_members ADD COLUMN invite_person_id TEXT;
--> statement-breakpoint
ALTER TABLE access_sync_revocations ADD COLUMN invite_group_id TEXT;
--> statement-breakpoint
ALTER TABLE access_sync_revocations ADD COLUMN invite_person_id TEXT;
--> statement-breakpoint
ALTER TABLE access_sync_members ADD COLUMN group_approved INTEGER NOT NULL DEFAULT 0 CHECK(group_approved IN (0,1));
