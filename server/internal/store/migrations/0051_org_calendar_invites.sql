-- Org calendar invites (#187, #188). The org Google account invites people as attendees;
-- personal Google sync and .ics delivery are retired.

-- Optional address for calendar invites; NULL means the account email (users.email).
ALTER TABLE users ADD COLUMN calendar_email TEXT CHECK(calendar_email IS NULL OR
 (calendar_email = lower(trim(calendar_email)) AND length(calendar_email) BETWEEN 3 AND 254 AND instr(calendar_email,'@') > 1));
--> statement-breakpoint
-- Carry over the address people picked for .ics invites when it differs from their account email.
UPDATE users SET calendar_email = (SELECT lower(trim(c.email)) FROM calendar_emails c WHERE c.user_id = users.id AND c.active = 1)
 WHERE EXISTS (SELECT 1 FROM calendar_emails c WHERE c.user_id = users.id AND c.active = 1
  AND lower(trim(c.email)) <> lower(trim(coalesce(users.email,'')))
  AND length(trim(c.email)) BETWEEN 3 AND 254 AND instr(trim(c.email),'@') > 1);
--> statement-breakpoint
-- Invite generation: anything that changes who an invitee expands to, or at which address.
CREATE TABLE org_cal_invite_state (id INTEGER PRIMARY KEY CHECK(id=1), generation INTEGER NOT NULL DEFAULT 0);
INSERT INTO org_cal_invite_state VALUES(1,0);
CREATE TRIGGER org_cal_invite_users_upd AFTER UPDATE OF email, active, calendar_email ON users BEGIN UPDATE org_cal_invite_state SET generation=generation+1; END;
CREATE TRIGGER org_cal_invite_users_ins AFTER INSERT ON users BEGIN UPDATE org_cal_invite_state SET generation=generation+1; END;
CREATE TRIGGER org_cal_invite_users_del AFTER DELETE ON users BEGIN UPDATE org_cal_invite_state SET generation=generation+1; END;
CREATE TRIGGER org_cal_invite_teams_ins AFTER INSERT ON officer_subteams BEGIN UPDATE org_cal_invite_state SET generation=generation+1; END;
CREATE TRIGGER org_cal_invite_teams_del AFTER DELETE ON officer_subteams BEGIN UPDATE org_cal_invite_state SET generation=generation+1; END;
--> statement-breakpoint
-- Title prefix on Google ("[Internal] Weekly sync"). External meetings are seen by people outside
-- the club, so they carry the neutral club name instead of the calendar's.
ALTER TABLE org_calendars ADD COLUMN title_prefix TEXT NOT NULL DEFAULT '';
UPDATE org_calendars SET title_prefix = CASE key WHEN 'internal' THEN 'Internal' WHEN 'external' THEN 'CSEED'
 WHEN 'programs' THEN 'Programs' ELSE 'Events' END;
--> statement-breakpoint
-- Where the Google copy lives now (differs from calendar_key while a move is pending).
ALTER TABLE org_cal_events ADD COLUMN google_calendar_key TEXT REFERENCES org_calendars(key);
UPDATE org_cal_events SET google_calendar_key = calendar_key WHERE google_event_id IS NOT NULL;
-- Fingerprint of everything the dashboard owns, as last pushed (drift and roster requeue).
ALTER TABLE org_cal_events ADD COLUMN pushed_hash TEXT;
-- Fingerprint of the material fields last sent with sendUpdates=all (no update spam).
ALTER TABLE org_cal_events ADD COLUMN invite_hash TEXT;
-- Invites the org Google account received from someone else.
ALTER TABLE org_cal_events ADD COLUMN origin TEXT NOT NULL DEFAULT 'dashboard' CHECK(origin IN ('dashboard','inbound'));
ALTER TABLE org_cal_events ADD COLUMN inbound_google_id TEXT;
ALTER TABLE org_cal_events ADD COLUMN organizer_email TEXT;
ALTER TABLE org_cal_events ADD COLUMN guests_can_invite INTEGER NOT NULL DEFAULT 0 CHECK(guests_can_invite IN (0,1));
CREATE UNIQUE INDEX org_cal_events_inbound ON org_cal_events(inbound_google_id) WHERE inbound_google_id IS NOT NULL;
--> statement-breakpoint
-- New invitee kind 'all' (every active officer). SQLite cannot alter a CHECK: rebuild the table.
CREATE TABLE org_cal_invitees_next (
 event_id TEXT NOT NULL REFERENCES org_cal_events(id) ON DELETE CASCADE,
 kind TEXT NOT NULL CHECK(kind IN ('subteam','user','email','all')), ref TEXT NOT NULL,
 PRIMARY KEY(event_id,kind,ref)
);
INSERT INTO org_cal_invitees_next SELECT event_id,kind,ref FROM org_cal_invitees;
DROP TABLE org_cal_invitees;
ALTER TABLE org_cal_invitees_next RENAME TO org_cal_invitees;
--> statement-breakpoint
-- One Google push channel per watched calendar. 'inbox' is the org account's own calendar.
CREATE TABLE org_cal_channels (
 calendar_ref TEXT PRIMARY KEY CHECK(calendar_ref IN ('internal','external','programs','events','inbox')),
 channel_id TEXT NOT NULL UNIQUE, resource_id TEXT NOT NULL, token_hash TEXT NOT NULL,
 address TEXT NOT NULL, expires_at INTEGER NOT NULL, created_at INTEGER NOT NULL,
 confirmed_at INTEGER, last_message_at INTEGER
);
-- Channels replaced during renewal: still accepted until stopped (overlap), then deleted.
CREATE TABLE org_cal_old_channels (
 channel_id TEXT PRIMARY KEY, calendar_ref TEXT NOT NULL, resource_id TEXT NOT NULL,
 token_hash TEXT NOT NULL, stop_after INTEGER NOT NULL
);
-- Sync token for the org account's own calendar (org_cal_sync_state is keyed by org_calendars).
CREATE TABLE org_cal_inbox_state (id INTEGER PRIMARY KEY CHECK(id=1), sync_token TEXT, last_import_at INTEGER);
INSERT INTO org_cal_inbox_state VALUES(1,NULL,NULL);
