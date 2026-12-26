-- The changes Dobby made for an officer, by the Idempotency-Key it sent, so that a retry answers with
-- what the first one made. Rows go after 30 days (store/dobby.go). fingerprint is a SHA-256 of the
-- request, never its text; result_id is what it made or changed.
CREATE TABLE dobby_requests (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 key TEXT NOT NULL,
 fingerprint TEXT NOT NULL,
 result_id TEXT NOT NULL,
 created_at INTEGER NOT NULL,
 PRIMARY KEY (user_id, key)
) WITHOUT ROWID;
--> statement-breakpoint
CREATE INDEX dobby_requests_created ON dobby_requests(created_at);
