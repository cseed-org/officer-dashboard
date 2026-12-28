-- A copy of the membership database's Member_discord: the Discord accounts of members, as its bot last
-- sent them. The daily sync writes it. A member can have several after a merge.
CREATE TABLE member_discord (
 discord_id TEXT PRIMARY KEY NOT NULL,
 person_id TEXT NOT NULL REFERENCES members_mirror(person_id) ON DELETE CASCADE,
 username TEXT NOT NULL
);
--> statement-breakpoint
CREATE INDEX member_discord_person ON member_discord(person_id);
