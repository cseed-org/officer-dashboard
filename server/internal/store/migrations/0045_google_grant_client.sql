-- The OAuth client ID that issued each stored Google grant. A grant only works with the
-- client that issued it: when an owner switches the dashboard to another client, grants
-- bound to the old one are reported as needing reconnection instead of failing later.
-- NULL is a grant stored before this column existed; the server binds those to the client
-- in effect (store.AdoptGoogleGrants).
ALTER TABLE google_calendar_tokens ADD COLUMN oauth_client_id TEXT;
--> statement-breakpoint
ALTER TABLE org_google_account ADD COLUMN oauth_client_id TEXT;
--> statement-breakpoint
ALTER TABLE drive_google_account ADD COLUMN oauth_client_id TEXT;
--> statement-breakpoint
-- A check value of the token sealing key the stored Google tokens are sealed with
-- (calendar.SealingKeyFingerprint: an HMAC of a fixed text, not the key). The server
-- records it the first time it runs with a key and refuses to rewrite tokens under any
-- other key, which would make them unreadable once the right key is back.
CREATE TABLE token_sealing_key_check (
 id INTEGER PRIMARY KEY CHECK(id=1),
 fingerprint TEXT NOT NULL,
 recorded_at INTEGER NOT NULL
);
