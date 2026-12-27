-- What an owner changed for the club's Discord bot in Settings, as one JSON object. A field that is not
-- in it keeps the value from the bot's own setup. No row: never saved. revision goes up with every save.
CREATE TABLE discord_bot_settings (
 id INTEGER PRIMARY KEY CHECK(id = 1),
 revision INTEGER NOT NULL CHECK(revision > 0),
 settings TEXT NOT NULL CHECK(json_valid(settings)),
 updated_at INTEGER NOT NULL,
 updated_by TEXT REFERENCES users(id)
);
