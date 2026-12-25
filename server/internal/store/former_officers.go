package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

// FormerRecord is a former_officers row: someone made a former officer, whose account only "Make
// officer again" turns on. A deactivated account has no row.
type FormerRecord struct {
	UserID string
	MadeAt int64
	MadeBy *string
	// SubteamIDs are the teams they had. Some may be gone by now.
	SubteamIDs []string
}

const formerCols = `user_id, made_at, made_by, team_ids`

func scanFormer(s interface{ Scan(...any) error }) (*FormerRecord, error) {
	var f FormerRecord
	var teams string
	if err := s.Scan(&f.UserID, &f.MadeAt, &f.MadeBy, &teams); err != nil {
		return nil, err
	}
	return &f, json.Unmarshal([]byte(teams), &f.SubteamIDs)
}

// FormerRecord returns ErrNotFound for anyone who wasn't made a former officer.
func (q *Queries) FormerRecord(ctx context.Context, userID string) (*FormerRecord, error) {
	f, err := scanFormer(q.q.QueryRowContext(ctx, `SELECT `+formerCols+` FROM former_officers WHERE user_id=?`, userID))
	return f, notFound(err)
}

// IsFormerOfficer reports whether someone was made a former officer.
func (q *Queries) IsFormerOfficer(ctx context.Context, userID string) (bool, error) {
	return q.exists(ctx, `former_officers WHERE user_id=?`, userID)
}

// FormerRecords maps user ID to the record of everyone made a former officer.
func (q *Queries) FormerRecords(ctx context.Context) (map[string]*FormerRecord, error) {
	out := map[string]*FormerRecord{}
	err := iter(q.q.QueryContext(ctx, `SELECT `+formerCols+` FROM former_officers`)).each(func(rows *sql.Rows) error {
		f, err := scanFormer(rows)
		if err != nil {
			return err
		}
		out[f.UserID] = f
		return nil
	})
	return out, err
}

// InsertFormerRecord records someone as a former officer.
func (q *Queries) InsertFormerRecord(ctx context.Context, f FormerRecord) error {
	teams, err := json.Marshal(append([]string{}, f.SubteamIDs...))
	if err != nil {
		return err
	}
	return q.Exec(ctx, `INSERT INTO former_officers(`+formerCols+`) VALUES(?,?,?,?)`, f.UserID, f.MadeAt, f.MadeBy, string(teams))
}

// EndAccountUndo makes the member removals that turned this account off leave it off when they are
// undone. The entry stays, as Delete reads whose the account was.
func (q *Queries) EndAccountUndo(ctx context.Context, userID string) error {
	return q.Exec(ctx, `UPDATE member_status SET undo_json=json_set(undo_json,'$.accounts',json((
 SELECT json_group_array(json(CASE WHEN a.value->>'userId'=?1 THEN json_set(a.value,'$.leftOff',json('true')) ELSE a.value END)) FROM json_each(undo_json,'$.accounts') a)))
 WHERE EXISTS(SELECT 1 FROM json_each(undo_json,'$.accounts') a WHERE a.value->>'userId'=?1)`, userID)
}

// DeleteFormerRecord ends the status.
func (q *Queries) DeleteFormerRecord(ctx context.Context, userID string) error {
	return q.Exec(ctx, `DELETE FROM former_officers WHERE user_id=?`, userID)
}
