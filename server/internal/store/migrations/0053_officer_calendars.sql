ALTER TABLE users ADD COLUMN calendar_mode TEXT NOT NULL DEFAULT 'invites' CHECK(calendar_mode IN ('invites','calendar'));
--> statement-breakpoint
CREATE TABLE officer_calendars (
 user_id TEXT PRIMARY KEY REFERENCES users(id),
 google_calendar_id TEXT UNIQUE, acl_rule_id TEXT, shared_to TEXT,
 name TEXT NOT NULL DEFAULT '', owner_subject TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL DEFAULT 'creating' CHECK(state IN ('creating','ready','problem','offboarded','deleted')),
 offboarded_at INTEGER, delete_after INTEGER,
 next_attempt_at INTEGER NOT NULL DEFAULT 0, attempts INTEGER NOT NULL DEFAULT 0
);
CREATE TRIGGER officer_calendar_mode AFTER UPDATE OF calendar_mode ON users BEGIN
 UPDATE org_cal_invite_state SET generation=generation+1;
 UPDATE officer_calendars SET next_attempt_at=0 WHERE user_id=new.id;
END;
CREATE TRIGGER officer_calendar_name AFTER UPDATE OF name ON users BEGIN
 UPDATE officer_calendars SET next_attempt_at=0 WHERE user_id=new.id;
END;
CREATE TRIGGER officer_calendar_roster AFTER UPDATE OF active,email,calendar_email ON users BEGIN
 UPDATE officer_calendars SET next_attempt_at=0 WHERE user_id=new.id;
END;
CREATE TRIGGER officer_calendar_delivery AFTER UPDATE OF google_calendar_id ON officer_calendars BEGIN
 UPDATE org_cal_invite_state SET generation=generation+1;
END;
--> statement-breakpoint
-- Durable attendee swaps and explicit answers travel with the ordinary event outbox.
CREATE TABLE org_cal_guest_changes (
 event_id TEXT NOT NULL REFERENCES org_cal_events(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id), old_address TEXT NOT NULL,
 status TEXT, revision INTEGER NOT NULL,
 PRIMARY KEY(event_id,user_id)
);
