-- One rule for which member an officer is (store/officer_match.go has the same in Go). Views only: no
-- table and no row changes.
CREATE VIEW officer_address AS
SELECT id AS user_id, lower(trim(school_email, char(9,10,13,32))) AS email, 1 AS rank FROM users WHERE trim(school_email, char(9,10,13,32)) <> ''
UNION ALL SELECT id, lower(trim(personal_email, char(9,10,13,32))), 2 FROM users WHERE trim(personal_email, char(9,10,13,32)) <> ''
UNION ALL SELECT id, lower(trim(email, char(9,10,13,32))), 3 FROM users WHERE trim(email, char(9,10,13,32)) <> '';
--> statement-breakpoint
-- The accounts with a member's address. person_id is NULL when their addresses name different members.
CREATE VIEW officer_member AS
SELECT a.user_id, CASE WHEN min(m.person_id) = max(m.person_id) THEN min(m.person_id) END AS person_id
FROM officer_address a JOIN member_email m ON m.email = a.email GROUP BY a.user_id;
--> statement-breakpoint
DROP VIEW person_events;
--> statement-breakpoint
-- As in 0058, but an officer who hosts is the member of officer_member. An attendee only when none of
-- the account's addresses is a member's.
CREATE VIEW person_events AS
WITH person_email AS (
 SELECT email, 'member' AS kind, person_id, 0 AS rank FROM member_email
 UNION ALL SELECT email, 'attendee', id, 10 FROM attendees
), officer_match AS MATERIALIZED (
 SELECT user_id, person_id FROM officer_member
), officer_person AS (
 SELECT user_id, 'member' AS kind, person_id FROM officer_match
 UNION ALL SELECT user_id, 'attendee', person_id FROM (
  SELECT u.user_id, a.id AS person_id, min(u.rank) FROM officer_address u JOIN attendees a ON a.email = u.email
  WHERE u.user_id NOT IN (SELECT user_id FROM officer_match) GROUP BY u.user_id
 )
), luma_host AS (
 SELECT l.event_id, l.host_id, p.kind, p.person_id, min(p.rank) FROM event_luma_hosts l JOIN person_email p ON p.email = l.email GROUP BY l.event_id, l.host_id
)
SELECT person_kind, person_id, event_id, max(rsvp) AS rsvp, max(attended) AS attended, max(hosted) AS hosted FROM (
 SELECT CASE WHEN member_id IS NOT NULL THEN 'member' ELSE 'attendee' END AS person_kind, coalesce(member_id, attendee_id) AS person_id, event_id, rsvp, attended, 0 AS hosted FROM guest_rsvp
 UNION ALL SELECT o.kind, o.person_id, h.event_id, 0, 0, 1 FROM event_host_officers h JOIN officer_person o ON o.user_id = h.user_id
 UNION ALL SELECT kind, person_id, event_id, 0, 0, 1 FROM luma_host
) WHERE person_id IS NOT NULL GROUP BY person_kind, person_id, event_id;
