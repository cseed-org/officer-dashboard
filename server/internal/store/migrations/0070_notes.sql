-- Officers' notes on an event or a Buildspace project (store/notes.go), one row per record that has
-- some. They are apart from the record's own row so that nothing which reads an event or a project,
-- the builders' and mentors' portal and the Drive export above all, picks them up unasked.
CREATE TABLE record_notes (
 event_id TEXT UNIQUE REFERENCES events(id) ON DELETE CASCADE,
 project_id TEXT UNIQUE REFERENCES buildspace_launchpad_projects(id) ON DELETE CASCADE,
 body TEXT NOT NULL CHECK(length(body) <= 20000),
 updated_at INTEGER NOT NULL,
 CHECK((event_id IS NULL) <> (project_id IS NULL))
);
--> statement-breakpoint
-- The entries that were added on top, by the key their sender chose: the same key adds nothing twice,
-- also after an officer has edited or removed the entry. No text is kept here, only what recognizes it:
--  request_sha  what was asked for, so that a key used for something else is refused
--  entry_sha    the entry as it was put into the notes, entry_bytes long
CREATE TABLE record_note_entries (
 event_id TEXT REFERENCES events(id) ON DELETE CASCADE,
 project_id TEXT REFERENCES buildspace_launchpad_projects(id) ON DELETE CASCADE,
 key TEXT NOT NULL CHECK(length(key) BETWEEN 1 AND 100),
 request_sha TEXT NOT NULL,
 entry_sha TEXT NOT NULL,
 entry_bytes INTEGER NOT NULL CHECK(entry_bytes > 0),
 created_at INTEGER NOT NULL,
 CHECK((event_id IS NULL) <> (project_id IS NULL)),
 UNIQUE(event_id, key),
 UNIQUE(project_id, key)
);
