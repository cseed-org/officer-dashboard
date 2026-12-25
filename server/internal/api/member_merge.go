package api

import "officerdashboard/internal/store"

// mergeSettled refuses to change a member while a merge of theirs, or its undo, isn't finished:
// D1 may be half way, and statements it never answered may still run. The caller holds the lock.
func (c *Ctx) mergeSettled(personID string) error {
	return c.mergeSettledIn(c.S.db.Read(), personID)
}

func (c *Ctx) mergeSettledIn(q *store.Queries, personID string) error {
	unsettled, stuck, err := q.MemberMergeUnsettled(c.Context(), personID)
	switch {
	case err != nil:
		return err
	case stuck:
		return conflict("Nothing was changed: a merge of this member's records, or its undo, stopped half way because Cloudflare had something unexpected. Someone who looks after the dashboard has to settle it first.")
	case unsettled:
		return conflict("Nothing was changed: Cloudflare hasn't confirmed a merge of this member's records, or its undo, yet. The dashboard checks it by itself; try again in 20 minutes.")
	}
	return nil
}
