-- What the club's Discord bot last said about the settings it uses (POST /api/bot/settings/current), as
-- one JSON object: IDs and practice mode, never a name or a key. No row: it never said.
CREATE TABLE discord_bot_report (
 id INTEGER PRIMARY KEY CHECK(id = 1),
 report TEXT NOT NULL CHECK(json_valid(report)),
 reported_at INTEGER NOT NULL
);
