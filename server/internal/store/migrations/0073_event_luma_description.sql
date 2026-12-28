-- description becomes the officers' internal notes (20,000 characters). luma_description is the
-- public text on Luma: NULL when nobody ever wrote one, '' when an officer cleared it.
CREATE TABLE events_next (
 id TEXT PRIMARY KEY NOT NULL, luma_id TEXT, name TEXT NOT NULL, starts_at TEXT, ends_at TEXT,
 location TEXT, url TEXT, host_user_id TEXT REFERENCES users(id),
 created_at INTEGER NOT NULL DEFAULT (unixepoch('subsec')*1000), updated_at INTEGER NOT NULL DEFAULT (unixepoch('subsec')*1000),
 status TEXT NOT NULL DEFAULT 'published' CHECK(status IN ('draft','published','completed','cancelled')),
 description TEXT CHECK(description IS NULL OR length(description)<=20000),
 capacity INTEGER CHECK(capacity IS NULL OR (typeof(capacity)='integer' AND capacity BETWEEN 1 AND 100000)),
 host_subteam_id TEXT REFERENCES subteams(id), luma_url TEXT CHECK(luma_url IS NULL OR luma_url GLOB 'https://*'), notion_url TEXT,
 design_need TEXT NOT NULL DEFAULT 'unknown' CHECK(design_need IN ('unknown','needed','not_needed')), starts_at_ms INTEGER,
 tentative_from TEXT, tentative_to TEXT,
 luma_description TEXT CHECK(luma_description IS NULL OR length(luma_description)<=5000),
 CHECK(starts_at IS NOT NULL OR (tentative_from IS NOT NULL AND tentative_to>=tentative_from))
);
--> statement-breakpoint
-- Only an event that Luma Plus manages keeps its text in both, so its next edit changes nothing on
-- Luma. For any other link the text on Luma can be another one, and NULL leaves it alone.
INSERT INTO events_next(rowid,id,luma_id,name,starts_at,ends_at,location,url,host_user_id,created_at,updated_at,status,description,capacity,host_subteam_id,luma_url,notion_url,design_need,starts_at_ms,tentative_from,tentative_to,luma_description)
 SELECT e.rowid,e.id,e.luma_id,e.name,e.starts_at,e.ends_at,e.location,e.url,e.host_user_id,e.created_at,e.updated_at,e.status,e.description,e.capacity,e.host_subteam_id,e.luma_url,e.notion_url,e.design_need,e.starts_at_ms,e.tentative_from,e.tentative_to,
 CASE WHEN EXISTS(SELECT 1 FROM luma_links l WHERE l.event_id=e.id AND l.luma_event_id IS NOT NULL) THEN e.description END
 FROM events e;
--> statement-breakpoint
DROP TABLE events;
--> statement-breakpoint
ALTER TABLE events_next RENAME TO events;
--> statement-breakpoint
CREATE UNIQUE INDEX events_luma_id_unique ON events(luma_id);
--> statement-breakpoint
CREATE INDEX events_starts_idx ON events(starts_at);
--> statement-breakpoint
CREATE UNIQUE INDEX events_luma_url_unique ON events(lower(luma_url)) WHERE luma_url IS NOT NULL;
--> statement-breakpoint
CREATE INDEX events_calendar_start_idx ON events(julianday(starts_at));
--> statement-breakpoint
CREATE INDEX events_starts_ms_id_idx ON events(starts_at_ms,id);
--> statement-breakpoint
CREATE TRIGGER event_calendar_history_insert AFTER INSERT ON events WHEN NEW.starts_at IS NOT NULL BEGIN
 INSERT INTO event_calendar_history VALUES(NEW.id,json_object('id',NEW.id,'name',NEW.name,'startsAt',NEW.starts_at,'endsAt',NEW.ends_at,'location',NEW.location,'url',NEW.url));
END;
--> statement-breakpoint
CREATE TRIGGER event_calendar_history_update AFTER UPDATE ON events WHEN NEW.starts_at IS NOT NULL BEGIN
 INSERT INTO event_calendar_history VALUES(NEW.id,json_object('id',NEW.id,'name',NEW.name,'startsAt',NEW.starts_at,'endsAt',NEW.ends_at,'location',NEW.location,'url',NEW.url))
 ON CONFLICT(event_id) DO UPDATE SET snapshot=excluded.snapshot;
END;
--> statement-breakpoint
-- Older versions send description, now the notes, to Luma. They read the plan from luma_settings.plan:
-- it says none from here on, so they send nothing and take nothing. plan_in_use is the plan.
ALTER TABLE luma_settings ADD COLUMN plan_in_use TEXT NOT NULL DEFAULT 'none' CHECK(plan_in_use IN ('none','free','plus'));
--> statement-breakpoint
UPDATE luma_settings SET plan_in_use = plan, plan = 'none';
--> statement-breakpoint
-- notes_at: the last save that changed nothing for Luma. edited_at: the last change before it.
ALTER TABLE luma_links ADD COLUMN edited_at INTEGER;
--> statement-breakpoint
ALTER TABLE luma_links ADD COLUMN notes_at INTEGER;
