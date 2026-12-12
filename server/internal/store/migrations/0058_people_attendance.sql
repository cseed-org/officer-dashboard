-- Who each guest is (internal/store/people.go): event_guests stays the one attendance table,
-- and every row now belongs to a member (member_id) or an attendee, a non-member with a
-- history of their own. Member links are plain person ids with no foreign key, because the
-- member mirror is wiped and refilled on every sync.
CREATE TABLE attendees (
 id TEXT PRIMARY KEY,
 email TEXT NOT NULL UNIQUE CHECK(email = lower(email)),
 name TEXT,
 first_seen_at INTEGER NOT NULL,
 created_at INTEGER NOT NULL
);
-- Addresses an officer confirmed belong to a member and D1 does not hold. D1 wins over these
-- when it names one member, and they say nothing while that person is not in the mirror.
CREATE TABLE member_emails (
 email TEXT PRIMARY KEY CHECK(email = lower(email)),
 person_id TEXT NOT NULL,
 confirmed_by TEXT REFERENCES users(id),
 confirmed_at INTEGER NOT NULL
);
CREATE INDEX member_emails_person ON member_emails(person_id);
-- Whose each address is: the one rule for imports, this backfill and person_events. A UW
-- address beats a CS one and a CS one a personal one. Two members with the same best claim
-- leave it nobody's, unless an officer confirmed whose it is: attendance is never a guess.
CREATE VIEW member_email AS
WITH best AS (
 SELECT DISTINCT email, person_id FROM (
  SELECT email, person_id, rank, min(rank) OVER (PARTITION BY email) AS top FROM (
   SELECT lower(trim(uw_email, char(9,10,13,32))) AS email, person_id, 1 AS rank FROM members_mirror
   UNION ALL SELECT lower(trim(json_extract(record_json, '$.cs_email'), char(9,10,13,32))), person_id, 2 FROM members_mirror
   UNION ALL SELECT lower(trim(json_extract(record_json, '$.personal_email'), char(9,10,13,32))), person_id, 3 FROM members_mirror
  ) WHERE email <> ''
 ) WHERE rank = top
), claim AS (SELECT email, count(*) AS people, min(person_id) AS person_id FROM best GROUP BY email)
SELECT email, person_id, 'email' AS via FROM claim WHERE people = 1
UNION ALL
SELECT a.email, a.person_id, 'alias' FROM member_emails a LEFT JOIN claim c ON c.email = a.email
 WHERE coalesce(c.people, 0) <> 1 AND a.person_id IN (SELECT person_id FROM members_mirror);
-- One row per uploaded file. file_sha256 covers the file, what it was imported as and the club
-- time zone its times were read in. held_json keeps a held file's rows until an officer
-- decides; duplicate_of names the import that already applied the same file to the event.
CREATE TABLE import_batches (
 id TEXT PRIMARY KEY,
 event_id TEXT REFERENCES events(id) ON DELETE CASCADE,
 source TEXT NOT NULL CHECK(source IN ('csv','api','ingest')),
 kind TEXT NOT NULL CHECK(kind IN ('luma_guests','reflections')),
 file_sha256 TEXT,
 file_name TEXT,
 rows_total INTEGER NOT NULL DEFAULT 0,
 status TEXT NOT NULL CHECK(status IN ('previewed','held','applied','duplicate')),
 counts_json TEXT,
 duplicate_of TEXT REFERENCES import_batches(id) ON DELETE SET NULL,
 held_json TEXT,
 created_by TEXT REFERENCES users(id),
 created_at INTEGER NOT NULL,
 CHECK((status = 'held') = (held_json IS NOT NULL))
);
CREATE UNIQUE INDEX import_batches_applied ON import_batches(event_id, file_sha256) WHERE status = 'applied';
-- "Is this guest that member?" A pair is asked once: rejected rows stay so it never returns.
-- superseded means it was settled another way (the email reached a member, or the member left).
CREATE TABLE match_reviews (
 id TEXT PRIMARY KEY,
 attendee_id TEXT REFERENCES attendees(id) ON DELETE SET NULL,
 email TEXT NOT NULL,
 guest_name TEXT NOT NULL,
 candidate_person_id TEXT NOT NULL,
 reason TEXT NOT NULL DEFAULT 'name',
 status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','confirmed','rejected','superseded')),
 decided_by TEXT REFERENCES users(id),
 decided_at INTEGER,
 batch_id TEXT REFERENCES import_batches(id) ON DELETE SET NULL,
 created_at INTEGER NOT NULL,
 UNIQUE(email, candidate_person_id)
);
CREATE INDEX match_reviews_pending ON match_reviews(created_at) WHERE status = 'pending';
CREATE INDEX match_reviews_attendee ON match_reviews(attendee_id);
-- A new event that looks like ones that exist: same title, same day, no shared id. A file
-- (batch_id) waits for the answer. The ingest API never waits: event_id is the event it made,
-- listed so an officer can look.
CREATE TABLE event_holds (
 id TEXT PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind IN ('luma_guests','reflections')),
 batch_id TEXT REFERENCES import_batches(id) ON DELETE CASCADE,
 event_id TEXT REFERENCES events(id) ON DELETE CASCADE,
 incoming_luma_id TEXT NOT NULL,
 incoming_name TEXT NOT NULL,
 incoming_starts_at TEXT NOT NULL,
 status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','merged','separate')),
 merged_into TEXT REFERENCES events(id) ON DELETE SET NULL,
 decided_by TEXT REFERENCES users(id),
 decided_at INTEGER,
 created_at INTEGER NOT NULL,
 CHECK((batch_id IS NULL) <> (event_id IS NULL))
);
CREATE UNIQUE INDEX event_holds_pending ON event_holds(incoming_luma_id, kind) WHERE status = 'pending';
CREATE INDEX event_holds_batch ON event_holds(batch_id);
CREATE INDEX event_holds_event ON event_holds(event_id);
CREATE TABLE event_hold_candidates (
 hold_id TEXT NOT NULL REFERENCES event_holds(id) ON DELETE CASCADE,
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 PRIMARY KEY(hold_id, event_id)
) WITHOUT ROWID;
CREATE INDEX event_hold_candidates_event ON event_hold_candidates(event_id);
-- Hosts as the Luma API lists them (Plus only; the CSV export has none).
CREATE TABLE event_luma_hosts (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 host_id TEXT NOT NULL,
 email TEXT NOT NULL CHECK(email = lower(email)),
 name TEXT,
 PRIMARY KEY(event_id, host_id)
) WITHOUT ROWID;

ALTER TABLE event_guests ADD COLUMN member_id TEXT;
ALTER TABLE event_guests ADD COLUMN attendee_id TEXT REFERENCES attendees(id) CHECK(member_id IS NULL OR attendee_id IS NULL);
ALTER TABLE event_guests ADD COLUMN match TEXT NOT NULL DEFAULT 'none' CHECK(match IN ('email','alias','name_pending','none'));
ALTER TABLE event_guests ADD COLUMN batch_id TEXT REFERENCES import_batches(id) ON DELETE SET NULL;
ALTER TABLE event_guests ADD COLUMN source TEXT CHECK(source IN ('csv','api','ingest'));

-- Every address of a guest who used more than one at an event. A member registered twice has
-- one event_guests row that combines their registrations, each kept here as it arrived, so the
-- order they arrive in does not matter and they can be taken apart again. former = 1 is an
-- address the guest replaced on Luma: it only says whose survey response it was.
CREATE TABLE event_guest_addresses (
 guest_row_id TEXT NOT NULL REFERENCES event_guests(id) ON DELETE CASCADE,
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 email TEXT NOT NULL CHECK(email = lower(email)),
 former INTEGER NOT NULL DEFAULT 0 CHECK(former IN (0,1)),
 name TEXT,
 luma_guest_id TEXT,
 approval_status TEXT,
 registered_at INTEGER,
 checked_in_at INTEGER,
 PRIMARY KEY(guest_row_id, email)
) WITHOUT ROWID;
CREATE INDEX event_guest_addresses_email ON event_guest_addresses(event_id, email);
-- rsvp follows luma.IsRegistered.
CREATE VIEW guest_rsvp AS
SELECT id, event_id, member_id, attendee_id, checked_in_at IS NOT NULL AS attended,
 (checked_in_at IS NOT NULL OR approval_status IS NULL OR
  replace(replace(replace(replace(lower(trim(approval_status)), '-', ' '), '  ', ' '), '  ', ' '), ' ', '_') NOT IN
  ('declined','rejected','waitlist','waitlisted','pending','pending_approval','invited','cancelled','canceled')) AS rsvp
FROM event_guests;

-- Guests already stored, combined by the rules of internal/store/people.go.
UPDATE event_guests SET luma_guest_id = NULL WHERE trim(luma_guest_id) = '';
-- One Luma guest under several addresses changed theirs: the newest row is how Luma has them,
-- with the earliest registration and any check-in.
CREATE TABLE people_fold AS
 SELECT id, first_value(id) OVER (PARTITION BY event_id, luma_guest_id ORDER BY created_at DESC, id) AS keep,
  event_id, email, name, registered_at, checked_in_at, created_at
 FROM event_guests WHERE luma_guest_id IS NOT NULL;
DELETE FROM people_fold WHERE keep IN (SELECT keep FROM people_fold GROUP BY keep HAVING count(*) = 1);
CREATE INDEX people_fold_keep ON people_fold(keep);
INSERT INTO event_guest_addresses(guest_row_id, event_id, email, former) SELECT keep, event_id, email, 1 FROM people_fold WHERE id <> keep;
DELETE FROM event_guests WHERE id IN (SELECT id FROM people_fold WHERE id <> keep);
UPDATE event_guests SET
 name = coalesce(name, (SELECT f.name FROM people_fold f WHERE f.keep = event_guests.id AND f.name IS NOT NULL ORDER BY f.created_at DESC, f.id LIMIT 1)),
 registered_at = (SELECT min(f.registered_at) FROM people_fold f WHERE f.keep = event_guests.id),
 checked_in_at = (SELECT min(f.checked_in_at) FROM people_fold f WHERE f.keep = event_guests.id)
 WHERE id IN (SELECT keep FROM people_fold);
DROP TABLE people_fold;
-- Addresses of members already in the mirror go to them.
UPDATE event_guests SET member_id = m.person_id, match = 'email' FROM member_email m WHERE m.email = event_guests.email;
-- A member with several addresses at one event has one row there. The first row stays.
CREATE TABLE people_fold AS
 SELECT g.id, first_value(g.id) OVER (PARTITION BY g.event_id, g.member_id ORDER BY g.created_at, g.id) AS keep,
  g.event_id, g.email, g.name, g.luma_guest_id, g.approval_status, g.registered_at, g.checked_in_at, r.rsvp
 FROM event_guests g JOIN guest_rsvp r ON r.id = g.id WHERE g.member_id IS NOT NULL;
DELETE FROM people_fold WHERE keep IN (SELECT keep FROM people_fold GROUP BY keep HAVING count(*) = 1);
CREATE INDEX people_fold_keep ON people_fold(keep);
INSERT INTO event_guest_addresses(guest_row_id, event_id, email, name, luma_guest_id, approval_status, registered_at, checked_in_at)
 SELECT keep, event_id, email, name, luma_guest_id, approval_status, registered_at, checked_in_at FROM people_fold WHERE true
 ON CONFLICT DO UPDATE SET former = 0, name = excluded.name, luma_guest_id = excluded.luma_guest_id, approval_status = excluded.approval_status,
  registered_at = excluded.registered_at, checked_in_at = excluded.checked_in_at;
UPDATE OR IGNORE event_guest_addresses SET guest_row_id = (SELECT f.keep FROM people_fold f WHERE f.id = guest_row_id)
 WHERE former = 1 AND guest_row_id IN (SELECT id FROM people_fold WHERE id <> keep);
DELETE FROM event_guests WHERE id IN (SELECT id FROM people_fold WHERE id <> keep);
UPDATE event_guests SET
 name = coalesce(name, (SELECT f.name FROM people_fold f WHERE f.keep = event_guests.id AND f.name IS NOT NULL ORDER BY f.email LIMIT 1)),
 luma_guest_id = coalesce(luma_guest_id, (SELECT f.luma_guest_id FROM people_fold f WHERE f.keep = event_guests.id AND f.luma_guest_id IS NOT NULL ORDER BY f.email LIMIT 1)),
 approval_status = (SELECT f.approval_status FROM people_fold f WHERE f.keep = event_guests.id ORDER BY f.rsvp DESC, f.id <> f.keep, f.email LIMIT 1),
 registered_at = (SELECT min(f.registered_at) FROM people_fold f WHERE f.keep = event_guests.id),
 checked_in_at = (SELECT min(f.checked_in_at) FROM people_fold f WHERE f.keep = event_guests.id)
 WHERE id IN (SELECT keep FROM people_fold);
DROP TABLE people_fold;
-- Everyone else becomes an attendee. Name matches are proposed by the next member sync or import.
INSERT INTO attendees(id, email, name, first_seen_at, created_at)
 SELECT lower(hex(randomblob(16))), email, name, seen, unixepoch('subsec') * 1000 FROM (
  SELECT email, name, min(coalesce(registered_at, created_at)) OVER (PARTITION BY email) AS seen,
   row_number() OVER (PARTITION BY email ORDER BY name IS NULL, created_at DESC, id) AS n
  FROM event_guests WHERE member_id IS NULL) WHERE n = 1;
UPDATE event_guests SET attendee_id = a.id FROM attendees AS a WHERE a.email = event_guests.email AND event_guests.member_id IS NULL;

CREATE UNIQUE INDEX event_guests_event_luma_guest_uq ON event_guests(event_id, luma_guest_id) WHERE luma_guest_id IS NOT NULL;
CREATE INDEX event_guests_member ON event_guests(member_id) WHERE member_id IS NOT NULL;
CREATE INDEX event_guests_attendee ON event_guests(attendee_id) WHERE attendee_id IS NOT NULL;

-- One row per person and event: registered, attended, hosted. A host, whether a dashboard host
-- officer or one Luma lists, is the member their address belongs to, or else the attendee who
-- has it. Hosting through both counts once. An officer's school, personal and sign-in
-- addresses are tried in that order.
CREATE VIEW person_events AS
WITH person_email AS (
 SELECT email, 'member' AS kind, person_id, 0 AS rank FROM member_email
 UNION ALL SELECT email, 'attendee', id, 10 FROM attendees
), officer_person AS (
 SELECT user_id, kind, person_id, min(rank) FROM (
  SELECT u.user_id, p.kind, p.person_id, p.rank + u.rank AS rank FROM (
   SELECT id AS user_id, lower(trim(school_email)) AS email, 1 AS rank FROM users
   UNION ALL SELECT id, lower(trim(personal_email)), 2 FROM users
   UNION ALL SELECT id, lower(trim(email)), 3 FROM users
  ) u JOIN person_email p ON p.email = u.email
 ) GROUP BY user_id
), luma_host AS (
 SELECT l.event_id, l.host_id, p.kind, p.person_id, min(p.rank) FROM event_luma_hosts l JOIN person_email p ON p.email = l.email GROUP BY l.event_id, l.host_id
)
SELECT person_kind, person_id, event_id, max(rsvp) AS rsvp, max(attended) AS attended, max(hosted) AS hosted FROM (
 SELECT CASE WHEN member_id IS NOT NULL THEN 'member' ELSE 'attendee' END AS person_kind, coalesce(member_id, attendee_id) AS person_id, event_id, rsvp, attended, 0 AS hosted FROM guest_rsvp
 UNION ALL SELECT o.kind, o.person_id, h.event_id, 0, 0, 1 FROM event_host_officers h JOIN officer_person o ON o.user_id = h.user_id
 UNION ALL SELECT kind, person_id, event_id, 0, 0, 1 FROM luma_host
) WHERE person_id IS NOT NULL GROUP BY person_kind, person_id, event_id;
