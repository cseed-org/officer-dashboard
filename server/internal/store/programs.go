package store

import (
	"context"
	"database/sql"
	"errors"
)

func (q *Queries) ProgramTrack(ctx context.Context, id string) (t ProgramTrack, err error) {
	err = q.q.QueryRowContext(ctx, `SELECT id,key,name,hue FROM program_tracks WHERE id=?`, id).Scan(&t.ID, &t.Key, &t.Name, &t.Hue)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return t, err
}

// UpdateProgramTrack writes the name and hue; the key never changes.
func (q *Queries) UpdateProgramTrack(ctx context.Context, t ProgramTrack) error {
	return q.Exec(ctx, `UPDATE program_tracks SET name=?,hue=? WHERE id=?`, t.Name, t.Hue, t.ID)
}
