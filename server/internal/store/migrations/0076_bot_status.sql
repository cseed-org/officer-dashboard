-- What each Discord bot last said about itself (POST /api/bot/status), one row a bot. A bot that never
-- called has none. last_seen_at is written at most every five minutes; alerted_at is when the club's
-- Discord channel was told that the bot is silent, until it hears that the bot is back.
CREATE TABLE bot_status (
 bot TEXT PRIMARY KEY NOT NULL CHECK (bot IN ('dobby', 'public')),
 token_id TEXT NOT NULL REFERENCES service_tokens(id),
 version TEXT NOT NULL,
 started_at INTEGER NOT NULL,
 practice_mode INTEGER CHECK (practice_mode IN (0, 1)),
 checks_json TEXT NOT NULL CHECK (json_valid(checks_json)),
 last_seen_at INTEGER NOT NULL,
 alerted_at INTEGER
);
