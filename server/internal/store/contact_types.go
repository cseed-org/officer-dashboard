package store

import (
	"context"
	"database/sql"
	"errors"
)

// The built-in contact types. They can be renamed and recolored but never deleted, so what depends
// on a type asks for its id: Launchpad's mentors and the club support list on Officers.
const (
	ContactSpeaker     = "speaker"
	ContactMentor      = "mentor"
	ContactClubSupport = "club_support"
)

// ContactType is a tag that officers put on contacts. Contacts counts those that have it.
type ContactType struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Hue       string `json:"hue"`
	Builtin   bool   `json:"builtin"`
	Contacts  int    `json:"contacts"`
	Position  int64  `json:"-"`
	CreatedAt int64  `json:"-"`
	UpdatedAt int64  `json:"-"`
}

// ContactTypes are all types in their order.
func (q *Queries) ContactTypes(ctx context.Context) ([]ContactType, error) {
	out := []ContactType{}
	err := iter(q.q.QueryContext(ctx, `SELECT t.id,t.name,t.hue,t.builtin,t.position,t.created_at,t.updated_at,
 (SELECT count(*) FROM contact_type_links l WHERE l.type_id=t.id) FROM contact_types t ORDER BY t.position,t.id`)).each(func(rows *sql.Rows) error {
		var t ContactType
		if err := rows.Scan(&t.ID, &t.Name, &t.Hue, &t.Builtin, &t.Position, &t.CreatedAt, &t.UpdatedAt, &t.Contacts); err != nil {
			return err
		}
		out = append(out, t)
		return nil
	})
	return out, err
}

// ContactTypeExists reports whether there is a type with this id.
func (q *Queries) ContactTypeExists(ctx context.Context, id string) (bool, error) {
	var one int
	err := q.q.QueryRowContext(ctx, `SELECT 1 FROM contact_types WHERE id=?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// InsertContactType adds a type after the others.
func (q *Queries) InsertContactType(ctx context.Context, t ContactType) error {
	return q.Exec(ctx, `INSERT INTO contact_types(id,name,hue,builtin,position,created_at,updated_at)
 VALUES(?,?,?,0,(SELECT COALESCE(max(position),0)+1 FROM contact_types),?,?)`, t.ID, t.Name, t.Hue, t.CreatedAt, t.UpdatedAt)
}

// UpdateContactType saves a type's name and hue.
func (q *Queries) UpdateContactType(ctx context.Context, t ContactType) error {
	return q.Exec(ctx, `UPDATE contact_types SET name=?,hue=?,updated_at=? WHERE id=?`, t.Name, t.Hue, t.UpdatedAt, t.ID)
}

// DeleteContactType removes a type, and with it the tag from its contacts. Never a built-in one.
func (q *Queries) DeleteContactType(ctx context.Context, id string) error {
	return q.Exec(ctx, `DELETE FROM contact_types WHERE id=? AND builtin=0`, id)
}

// ContactIDsOfType are the contacts that have the type.
func (q *Queries) ContactIDsOfType(ctx context.Context, typeID string) ([]string, error) {
	out := []string{}
	err := iter(q.q.QueryContext(ctx, `SELECT contact_id FROM contact_type_links WHERE type_id=? ORDER BY contact_id`, typeID)).each(func(rows *sql.Rows) error {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		out = append(out, id)
		return nil
	})
	return out, err
}

// SetContactTypes gives a contact exactly these types.
func (q *Queries) SetContactTypes(ctx context.Context, contactID string, typeIDs []string) error {
	if err := q.Exec(ctx, `DELETE FROM contact_type_links WHERE contact_id=?`, contactID); err != nil {
		return err
	}
	for _, id := range typeIDs {
		if err := q.Exec(ctx, `INSERT INTO contact_type_links(contact_id,type_id) VALUES(?,?) ON CONFLICT DO NOTHING`, contactID, id); err != nil {
			return err
		}
	}
	return nil
}
