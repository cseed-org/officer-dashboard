CREATE TABLE team_permissions (
    subteam_id TEXT NOT NULL REFERENCES subteams(id) ON DELETE CASCADE,
    permission TEXT NOT NULL,
    PRIMARY KEY (subteam_id, permission)
) WITHOUT ROWID;

INSERT INTO team_permissions (subteam_id, permission)
SELECT id, 'handles_design' FROM subteams WHERE handles_design = 1;

DROP TRIGGER IF EXISTS users_last_director;
DROP TRIGGER IF EXISTS users_last_leadership;
DROP TRIGGER IF EXISTS users_last_leadership_delete;
