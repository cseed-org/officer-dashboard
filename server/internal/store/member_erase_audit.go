package store

import (
	"context"
	"database/sql"
	"slices"
)

// The audit entries about a member that are filed under somebody else (member_erase.go).

// planAudit lists the visits that went from or to them, answers about them or their address, and
// the merges of their record, those that failed or were undone too.
func (q *Queries) planAudit(ctx context.Context, p *ErasePlan) (err error) {
	theirs := slices.DeleteFunc(slices.Clone(p.Emails), func(e string) bool { return !p.erasable(e) })
	names := func(field string) string {
		return `(json_extract(` + field + `) = ?1 AND a.created_at >= ?3 OR json_extract(` + field + `) IN (SELECT value FROM json_each(?4)))`
	}
	p.audit, err = q.texts(ctx, `SELECT a.id FROM audit_log a WHERE NOT (a.entity_type = 'member' AND a.entity_id IS ?1) AND (a.before_json IS NOT NULL OR a.after_json IS NOT NULL)
	 AND (a.action IN ('attendee.merged','attendance.moved','member_email.removed','match_review.confirmed','match_review.rejected')
	   AND (`+names("a.before_json,'$.memberId'")+` OR `+names("a.after_json,'$.memberId'")+`
	    OR EXISTS (SELECT 1 FROM json_tree(json_array(json(a.before_json), json(a.after_json))) t WHERE t.type = 'text' AND lower(trim(t.value)) IN (SELECT value FROM json_each(?2))))
	  OR a.action LIKE 'member.merge%' AND a.entity_type = 'member' AND (`+names("a.after_json,'$.kept'")+` OR `+names("a.after_json,'$.extra'")+`)) ORDER BY a.created_at, a.id`,
		p.t.PersonID, jsonList(theirs), p.t.Merged.Blank, jsonList(p.t.Merged.Erased()))
	return err
}

// planAuditNames does the same for the entries about visits that changed hands, and about
// attendees: what is theirs by name and address is blanked, and the rest is about somebody else.
func (q *Queries) planAuditNames(ctx context.Context, p *ErasePlan, asked answers) error {
	var found []KeptVisits
	if err := iter(q.q.QueryContext(ctx, `SELECT DISTINCT a.id, json_extract(t.value,'$.email'), json_extract(t.value,'$.name') FROM audit_log a, json_tree(json_array(json(a.before_json), json(a.after_json))) t
		WHERE a.action IN ('attendee.merged','attendance.moved') AND (a.before_json IS NOT NULL OR a.after_json IS NOT NULL) AND NOT (a.entity_type = 'member' AND a.entity_id IS ?1)
		 AND t.type = 'object' AND json_extract(t.value,'$.email') IS NOT NULL AND json_extract(t.value,'$.name') IS NOT NULL ORDER BY 2, 1`, p.t.PersonID)).each(func(rows *sql.Rows) error {
		var id, email, name string
		if err := rows.Scan(&id, &email, &name); err != nil {
			return err
		}
		switch {
		case !p.names[MatchKey(name)] || slices.Contains(p.audit, id):
			return nil
		case p.known[email] && p.theirs(email, name, false) == "":
			p.audit = append(p.audit, id)
			return nil
		case !p.mayStay(email, name, asked):
			return nil
		}
		i := slices.IndexFunc(found, func(k KeptVisits) bool { return k.Email == email })
		if i < 0 {
			i, found = len(found), append(found, KeptVisits{Email: email, Reason: KeptAuditLog})
		}
		found[i].add(name, 1)
		return nil
	}); err != nil {
		return err
	}
	p.Kept = append(p.Kept, found...)
	return nil
}
