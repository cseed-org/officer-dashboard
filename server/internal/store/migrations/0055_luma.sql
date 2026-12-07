-- Luma (internal/lumasync): the plan, and per-event state in tables of its own. Turning
-- Luma off leaves events untouched; none of these tables is read by the events code.
CREATE TABLE luma_settings (
 id INTEGER PRIMARY KEY CHECK(id = 1),
 plan TEXT NOT NULL DEFAULT 'none' CHECK(plan IN ('none','free','plus')),
 webhook_id TEXT,
 updated_at INTEGER,
 updated_by TEXT REFERENCES users(id)
);
INSERT INTO luma_settings(id) VALUES (1);
-- One row per event that chose No Luma or is linked to a Luma event. luma_event_id and
-- url are the Plus link (Free uses the link pasted into events.luma_url).
CREATE TABLE luma_links (
 event_id TEXT PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
 no_luma INTEGER NOT NULL DEFAULT 0 CHECK(no_luma IN (0,1)),
 luma_event_id TEXT,
 url TEXT,
 push_pending INTEGER NOT NULL DEFAULT 0 CHECK(push_pending IN (0,1)),
 pushed_at INTEGER,
 sync_error TEXT
);
CREATE UNIQUE INDEX luma_links_luma_event ON luma_links(luma_event_id) WHERE luma_event_id IS NOT NULL;
CREATE INDEX luma_links_pending ON luma_links(push_pending) WHERE push_pending = 1;
-- The last status read from Luma. The figures are the last good ones; error and checked_at
-- say how the latest check went. guests_error is a failed Plus guest-list read (the status
-- read is kept). The phase is worked out on read.
CREATE TABLE luma_status (
 event_id TEXT PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
 registered INTEGER,
 capacity INTEGER,
 registration TEXT CHECK(registration IN ('open','waitlist','sold_out','closed')),
 approval_required INTEGER CHECK(approval_required IN (0,1)),
 starts_at TEXT,
 ends_at TEXT,
 ok_at INTEGER,
 checked_at INTEGER,
 error TEXT,
 guests_error TEXT,
 next_check_at INTEGER
);
CREATE INDEX luma_status_due ON luma_status(next_check_at) WHERE next_check_at IS NOT NULL;
-- Plus guests, kept current by the API and webhooks. member_id is the matched member.
CREATE TABLE luma_guests (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 guest_id TEXT NOT NULL,
 email TEXT NOT NULL,
 name TEXT,
 status TEXT NOT NULL,
 registered_at TEXT,
 checked_in_at TEXT,
 member_id TEXT,
 updated_at INTEGER NOT NULL,
 PRIMARY KEY(event_id, guest_id)
) WITHOUT ROWID;
CREATE INDEX luma_guests_email ON luma_guests(email);
-- Webhook deliveries by Webhook-Id: a repeat is acknowledged and skipped.
CREATE TABLE luma_webhook_events (
 id TEXT PRIMARY KEY,
 type TEXT NOT NULL,
 event_id TEXT,
 received_at INTEGER NOT NULL,
 outcome TEXT NOT NULL
);
-- Discord milestone alerts already sent, so each fires once per event.
CREATE TABLE luma_milestones (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 milestone TEXT NOT NULL CHECK(milestone IN ('half_full','sold_out','waitlist')),
 fired_at INTEGER NOT NULL,
 PRIMARY KEY(event_id, milestone)
) WITHOUT ROWID;
