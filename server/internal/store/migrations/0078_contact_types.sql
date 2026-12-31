-- A contact's types become rows that officers manage, any number for each contact. They replace
-- contacts.type ('both' was speaker and mentor) and the club_support flag. Code relies on the ids of
-- the three built-in types, never on their names.
CREATE TABLE contact_types (
 id TEXT PRIMARY KEY NOT NULL,
 name TEXT NOT NULL CHECK(length(trim(name)) BETWEEN 1 AND 40),
 hue TEXT NOT NULL,
 builtin INTEGER NOT NULL DEFAULT 0 CHECK(builtin IN (0,1)),
 position INTEGER NOT NULL,
 created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
);
--> statement-breakpoint
CREATE UNIQUE INDEX contact_types_name ON contact_types(name COLLATE NOCASE);
--> statement-breakpoint
CREATE TABLE contact_type_links (
 contact_id TEXT NOT NULL REFERENCES contacts(id) ON DELETE CASCADE,
 type_id TEXT NOT NULL REFERENCES contact_types(id) ON DELETE CASCADE,
 PRIMARY KEY(contact_id,type_id)
) WITHOUT ROWID;
--> statement-breakpoint
CREATE INDEX contact_type_links_type ON contact_type_links(type_id);
--> statement-breakpoint
-- A fixed time (2026-12-31 UTC), so every database gets the same rows.
INSERT INTO contact_types(id,name,hue,builtin,position,created_at,updated_at) VALUES
 ('speaker','Speaker','blue',1,1,1798675200000,1798675200000),
 ('mentor','Mentor','teal',1,2,1798675200000,1798675200000),
 ('club_support','Club Support','amber',1,3,1798675200000,1798675200000);
--> statement-breakpoint
INSERT INTO contact_type_links(contact_id,type_id)
 SELECT id,'speaker' FROM contacts WHERE type IN ('speaker','both')
 UNION ALL SELECT id,'mentor' FROM contacts WHERE type IN ('mentor','both')
 UNION ALL SELECT id,'club_support' FROM contacts WHERE club_support=1;
--> statement-breakpoint
ALTER TABLE contacts DROP COLUMN type;
--> statement-breakpoint
ALTER TABLE contacts DROP COLUMN club_support;
