-- Meeting notes (store/meeting_notes.go). Who may read one is its status: a draft its recorder only,
-- a shared one every active officer, a private one its recorder and the marked attendees.
--  starts_at, ends_at  epoch milliseconds
--  event_id            the event it was started for; items name their own events
--  gaps                what is missing from the notes, a JSON list of texts
--  restricted          it comes from a Discord channel that not every officer can read
--  recording           how far Dobby is with a recorded one, null for one written by hand
--  recording_at        when Dobby last said so: after 28 hours without a word it counts as failed
--  text_edited         an officer wrote in the summary, items or gaps, so Dobby may not replace them
--  officer_start, officer_end, officer_attendees  an officer changed those, so Dobby leaves them
--  version             goes up with every change; a save names the one it started from
CREATE TABLE meeting_notes (
 id TEXT PRIMARY KEY,
 title TEXT NOT NULL CHECK(length(title) BETWEEN 1 AND 200),
 starts_at INTEGER NOT NULL,
 ends_at INTEGER CHECK(ends_at IS NULL OR ends_at >= starts_at),
 kind TEXT NOT NULL CHECK(kind IN ('in_person','discord','written')),
 recorder_id TEXT NOT NULL REFERENCES users(id),
 event_id TEXT REFERENCES events(id) ON DELETE SET NULL,
 summary TEXT NOT NULL DEFAULT '' CHECK(length(summary) <= 4000),
 gaps TEXT NOT NULL DEFAULT '[]',
 status TEXT NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','shared','private')),
 restricted INTEGER NOT NULL DEFAULT 0 CHECK(restricted IN (0,1)),
 recording TEXT CHECK(recording IN ('recording','processing','failed','done')),
 recording_reason TEXT CHECK(length(recording_reason) <= 200),
 recording_at INTEGER,
 text_edited INTEGER NOT NULL DEFAULT 0 CHECK(text_edited IN (0,1)),
 officer_start INTEGER NOT NULL DEFAULT 0 CHECK(officer_start IN (0,1)),
 officer_end INTEGER NOT NULL DEFAULT 0 CHECK(officer_end IN (0,1)),
 officer_attendees INTEGER NOT NULL DEFAULT 0 CHECK(officer_attendees IN (0,1)),
 version INTEGER NOT NULL DEFAULT 1,
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL,
 updated_by TEXT REFERENCES users(id)
);
--> statement-breakpoint
CREATE INDEX meeting_notes_starts ON meeting_notes(starts_at DESC, id DESC);
--> statement-breakpoint
CREATE INDEX meeting_notes_drafts ON meeting_notes(created_at) WHERE status = 'draft';
--> statement-breakpoint
CREATE TABLE meeting_note_attendees (
 meeting_id TEXT NOT NULL REFERENCES meeting_notes(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id),
 PRIMARY KEY (meeting_id, user_id)
) WITHOUT ROWID;
--> statement-breakpoint
CREATE TABLE meeting_note_items (
 id TEXT PRIMARY KEY,
 meeting_id TEXT NOT NULL REFERENCES meeting_notes(id) ON DELETE CASCADE,
 position INTEGER NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('decision','update','task')),
 certainty TEXT NOT NULL CHECK(certainty IN ('decided','proposed','unclear')),
 text TEXT NOT NULL CHECK(length(text) BETWEEN 1 AND 500),
 owner TEXT CHECK(length(owner) <= 100),
 due TEXT CHECK(length(due) <= 100),
 done INTEGER NOT NULL DEFAULT 0 CHECK(done IN (0,1) AND (done = 0 OR kind = 'task'))
);
--> statement-breakpoint
CREATE INDEX meeting_note_items_meeting ON meeting_note_items(meeting_id, position);
--> statement-breakpoint
CREATE TABLE meeting_note_item_events (
 item_id TEXT NOT NULL REFERENCES meeting_note_items(id) ON DELETE CASCADE,
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 PRIMARY KEY (item_id, event_id)
) WITHOUT ROWID;
--> statement-breakpoint
CREATE INDEX meeting_note_item_events_event ON meeting_note_item_events(event_id);
--> statement-breakpoint
-- The parts that Share wrote into events' notes: one per meeting and event, so that it is added once.
-- part_sha recognizes a part nobody has edited since. The text itself is only in the event's notes.
CREATE TABLE meeting_note_parts (
 meeting_id TEXT NOT NULL REFERENCES meeting_notes(id) ON DELETE CASCADE,
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 part_sha TEXT NOT NULL,
 added_at INTEGER NOT NULL,
 PRIMARY KEY (meeting_id, event_id)
) WITHOUT ROWID;
--> statement-breakpoint
CREATE INDEX meeting_note_parts_event ON meeting_note_parts(event_id);
--> statement-breakpoint
CREATE TABLE meeting_note_item_projects (
 item_id TEXT NOT NULL REFERENCES meeting_note_items(id) ON DELETE CASCADE,
 project_id TEXT NOT NULL REFERENCES buildspace_launchpad_projects(id) ON DELETE CASCADE,
 PRIMARY KEY (item_id, project_id)
) WITHOUT ROWID;
--> statement-breakpoint
CREATE INDEX meeting_note_item_projects_project ON meeting_note_item_projects(project_id);
