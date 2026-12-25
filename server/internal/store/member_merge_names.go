package store

import (
	"context"
	"database/sql"
	"errors"
)

// mergeStayNames say in words what a row of a section of MergeLocal is, and at which event.
var mergeStayNames = map[string]string{
	"confirmed":  `SELECT ?1, NULL`,
	"builders":   `SELECT name, NULL FROM buildspace_launchpad_people WHERE id=?1`,
	"links":      `SELECT name, NULL FROM users WHERE id=?1`,
	"reviews":    `SELECT coalesce(nullif(guest_name,''),email), NULL FROM match_reviews WHERE id=?1`,
	"attendees":  `SELECT coalesce(nullif(name,''),email), NULL FROM attendees WHERE id=?1`,
	// A visit is a row, or a row and the address in it.
	"guests": `SELECT CASE instr(?1,'/') WHEN 0 THEN coalesce(nullif(g.name,''),g.email) ELSE substr(?1,instr(?1,'/')+1) END, e.name FROM event_guests g JOIN events e ON e.id=g.event_id
	 WHERE g.id=CASE instr(?1,'/') WHEN 0 THEN ?1 ELSE substr(?1,1,instr(?1,'/')-1) END`,
	"dismissals": `SELECT coalesce((SELECT name FROM users WHERE id=d.a_id),(SELECT group_concat(first_name||' '||last_name,', ') FROM members_mirror WHERE person_id IN (d.a_id,d.b_id))), NULL FROM duplicate_dismissals d WHERE d.id=?1`,
}

// MergeStayName is what the row that an undo leaves is called, and its event; both are "" when it is
// gone or has no name. It can be an address.
func (q *Queries) MergeStayName(ctx context.Context, section, key string) (name, event string, err error) {
	query, ok := mergeStayNames[section]
	if !ok {
		return "", "", nil
	}
	var n, e *string
	err = q.q.QueryRowContext(ctx, query, key).Scan(&n, &e)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return deref(n), deref(e), err
}
