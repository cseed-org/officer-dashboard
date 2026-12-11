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
-- Addresses an officer confirmed belong to a member and D1 does not hold. D1 wins over these.
CREATE TABLE member_emails (
 email TEXT PRIMARY KEY CHECK(email = lower(email)),
 person_id TEXT NOT NULL,
 confirmed_by TEXT REFERENCES users(id),
 confirmed_at INTEGER NOT NULL
);
CREATE INDEX member_emails_person ON member_emails(person_id);
-- One row per uploaded guest file. held_json keeps a held file's guests until an officer
-- decides; duplicate_of names the import that already applied the same file to the event.
CREATE TABLE import_batches (
 id TEXT PRIMARY KEY,
 event_id TEXT REFERENCES events(id) ON DELETE CASCADE,
 source TEXT NOT NULL CHECK(source IN ('csv','api','ingest')),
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
-- An import whose new event looks like one that exists: same title, same day, no shared id.
CREATE TABLE event_holds (
 id TEXT PRIMARY KEY,
 batch_id TEXT NOT NULL REFERENCES import_batches(id) ON DELETE CASCADE,
 candidate_event_id TEXT REFERENCES events(id) ON DELETE SET NULL,
 incoming_luma_id TEXT NOT NULL,
 incoming_name TEXT NOT NULL,
 incoming_starts_at TEXT NOT NULL,
 status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','merged','separate')),
 decided_by TEXT REFERENCES users(id),
 decided_at INTEGER,
 created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX event_holds_pending ON event_holds(incoming_luma_id) WHERE status = 'pending';
CREATE INDEX event_holds_batch ON event_holds(batch_id);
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

-- Guests already stored. A Luma guest id now appears once per event: the newest row keeps it.
UPDATE event_guests SET luma_guest_id = NULL WHERE trim(luma_guest_id) = '';
UPDATE event_guests SET luma_guest_id = NULL WHERE id IN (
 SELECT id FROM (SELECT id, row_number() OVER (PARTITION BY event_id, luma_guest_id ORDER BY created_at DESC, id) AS n
  FROM event_guests WHERE luma_guest_id IS NOT NULL) WHERE n > 1);
-- Addresses of members already in the mirror go to them, everyone else becomes an attendee.
-- Name matches are proposed by the next member sync or import.
UPDATE event_guests SET member_id = m.person_id, match = 'email' FROM (
 SELECT email, person_id, max(rank) FROM (
  SELECT lower(trim(uw_email)) AS email, person_id, join_date || ' ' || person_id AS rank FROM members_mirror
  UNION ALL SELECT lower(trim(json_extract(record_json, '$.cs_email'))), person_id, join_date || ' ' || person_id FROM members_mirror
  UNION ALL SELECT lower(trim(json_extract(record_json, '$.personal_email'))), person_id, join_date || ' ' || person_id FROM members_mirror
 ) WHERE email <> '' GROUP BY email
) AS m WHERE m.email = event_guests.email;
INSERT INTO attendees(id, email, name, first_seen_at, created_at)
 SELECT lower(hex(randomblob(16))), email, name, seen, unixepoch('subsec') * 1000 FROM (
  SELECT email, name, min(coalesce(registered_at, created_at)) OVER (PARTITION BY email) AS seen,
   row_number() OVER (PARTITION BY email ORDER BY name IS NULL, created_at DESC, id) AS n
  FROM event_guests WHERE member_id IS NULL) WHERE n = 1;
UPDATE event_guests SET attendee_id = a.id FROM attendees AS a WHERE a.email = event_guests.email AND event_guests.member_id IS NULL;

CREATE UNIQUE INDEX event_guests_event_luma_guest_uq ON event_guests(event_id, luma_guest_id) WHERE luma_guest_id IS NOT NULL;
CREATE INDEX event_guests_member ON event_guests(member_id) WHERE member_id IS NOT NULL;
CREATE INDEX event_guests_attendee ON event_guests(attendee_id) WHERE attendee_id IS NOT NULL;

-- One row per person and event: registered, attended, hosted. Dashboard host officers are
-- linked to their member record by email, as the Members page does; Luma hosts by email to a
-- member or an attendee. Hosting through both counts once. rsvp follows luma.IsRegistered.
CREATE VIEW person_events AS
WITH member_email AS (
 SELECT email, person_id, max(rank) FROM (
  SELECT lower(trim(uw_email)) AS email, person_id, '1 ' || join_date || ' ' || person_id AS rank FROM members_mirror
  UNION ALL SELECT lower(trim(json_extract(record_json, '$.cs_email'))), person_id, '1 ' || join_date || ' ' || person_id FROM members_mirror
  UNION ALL SELECT lower(trim(json_extract(record_json, '$.personal_email'))), person_id, '1 ' || join_date || ' ' || person_id FROM members_mirror
  UNION ALL SELECT email, person_id, '0' FROM member_emails
 ) WHERE email <> '' GROUP BY email
), officer_member AS (
 SELECT user_id, person_id, min(rank) FROM (
  SELECT id AS user_id, lower(trim(school_email)) AS email, 1 AS rank FROM users
  UNION ALL SELECT id, lower(trim(personal_email)), 2 FROM users
  UNION ALL SELECT id, lower(trim(email)), 3 FROM users
 ) JOIN member_email USING (email) GROUP BY user_id
)
SELECT person_kind, person_id, event_id, max(rsvp) AS rsvp, max(attended) AS attended, max(hosted) AS hosted FROM (
 SELECT CASE WHEN member_id IS NOT NULL THEN 'member' ELSE 'attendee' END AS person_kind,
  coalesce(member_id, attendee_id) AS person_id, event_id,
  (checked_in_at IS NOT NULL OR approval_status IS NULL OR
   replace(replace(replace(replace(lower(trim(approval_status)), '-', ' '), '  ', ' '), '  ', ' '), ' ', '_') NOT IN
   ('declined','rejected','waitlist','waitlisted','pending','pending_approval','invited','cancelled','canceled')) AS rsvp,
  checked_in_at IS NOT NULL AS attended, 0 AS hosted
 FROM event_guests
 UNION ALL
 SELECT 'member', o.person_id, h.event_id, 0, 0, 1 FROM event_host_officers h JOIN officer_member o USING (user_id)
 UNION ALL
 SELECT CASE WHEN m.person_id IS NOT NULL THEN 'member' ELSE 'attendee' END, coalesce(m.person_id, a.id), l.event_id, 0, 0, 1
 FROM event_luma_hosts l LEFT JOIN member_email m ON m.email = l.email LEFT JOIN attendees a ON a.email = l.email
) WHERE person_id IS NOT NULL GROUP BY person_kind, person_id, event_id;
