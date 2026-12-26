-- Someone made a former officer: when, by whom, and the teams they had (a JSON array of team IDs, so a
-- team can still be deleted). The row is the status: it goes when they are made an officer again. An
-- account that is only deactivated has none, and nobody gets one here.
CREATE TABLE former_officers (
 user_id TEXT PRIMARY KEY NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 made_at INTEGER NOT NULL,
 made_by TEXT REFERENCES users(id) ON DELETE SET NULL,
 team_ids TEXT NOT NULL CHECK(json_type(team_ids) = 'array')
) WITHOUT ROWID;
