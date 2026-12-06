-- Q-1: club Events and Weekly Programs reach people as Google invitations. Every upcoming
-- Event keeps today's audience (every officer); Programs start with nobody until a team is
-- picked. Both send invitations. The org calendar sync pushes the change on its next pass.
UPDATE org_cal_events SET send_invites = 1 WHERE source_kind IN ('event','program');
--> statement-breakpoint
INSERT OR IGNORE INTO org_cal_invitees(event_id, kind, ref)
 SELECT id, 'all', '' FROM org_cal_events
 WHERE source_kind = 'event' AND deleted_at IS NULL
  AND (julianday(coalesce(ends_at, starts_at)) > julianday('now') OR tentative_to >= date('now'));
