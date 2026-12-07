-- Several host teams and chosen host officers per event. The lead stays in
-- events.host_user_id and is always one of the host officers.
CREATE TABLE event_host_teams (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 subteam_id TEXT NOT NULL REFERENCES subteams(id),
 position INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(event_id, subteam_id)
) WITHOUT ROWID;
CREATE INDEX event_host_teams_team ON event_host_teams(subteam_id);
CREATE TABLE event_host_officers (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id),
 position INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(event_id, user_id)
) WITHOUT ROWID;
CREATE INDEX event_host_officers_user ON event_host_officers(user_id);
-- An event without a host officer gets whoever created it as lead. Events created by a
-- service token or before the audit log keep no lead and show "Lead needed".
UPDATE events SET host_user_id = (
 SELECT a.actor_user_id FROM audit_log a
 WHERE a.action = 'event.created' AND a.entity_type = 'event' AND a.entity_id = events.id AND a.actor_user_id IS NOT NULL
 ORDER BY a.created_at LIMIT 1
) WHERE host_user_id IS NULL;
INSERT INTO event_host_officers(event_id, user_id, position) SELECT id, host_user_id, 0 FROM events WHERE host_user_id IS NOT NULL;
INSERT INTO event_host_teams(event_id, subteam_id, position) SELECT id, host_subteam_id, 0 FROM events WHERE host_subteam_id IS NOT NULL;
