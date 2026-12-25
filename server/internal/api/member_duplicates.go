package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Member records that may be one person twice, and the answer that they aren't. The rules are in
// store/member_duplicates.go. It shows only what every officer sees in the directory. An agent gets
// neither: whether two people are one is for a person to say.

type duplicatePersonDTO struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	PreferredName *string `json:"preferredName"`
	// Email is the address the two share, as this record has it, or else their first one.
	Email    *string `json:"email"`
	JoinDate string  `json:"joinDate"`
}

type duplicatePairDTO struct {
	Reason string `json:"reason"`
	// Field is where both have the address, when that is the same place: "uw", "cs" or "personal".
	Field  *string              `json:"field"`
	People []duplicatePersonDTO `json:"people"`
	// Fingerprint stands for the rest: an answer is only for what the officer saw.
	Fingerprint string `json:"fingerprint"`
}

type crowdedGroupDTO struct {
	Reason  string `json:"reason"`
	Value   string `json:"value"`
	Members int    `json:"members"`
}

func duplicatePair(p store.DuplicatePair) (duplicatePairDTO, error) {
	out := duplicatePairDTO{Reason: p.Reason}
	fields := [2][]string{}
	for i, m := range []cloudflare.Person{p.A, p.B} {
		who := duplicatePersonDTO{ID: m.ID, Name: memberName(m), JoinDate: m.JoinDate}
		if called := strings.TrimSpace(deref(m.PreferredName)); called != "" {
			who.PreferredName = &called
		}
		var first *string
		for _, f := range []struct {
			name  string
			email *string
		}{{"uw", m.UWEmail}, {"cs", m.CSEmail}, {"personal", m.PersonalEmail}} {
			written := strings.TrimSpace(deref(f.email))
			if written == "" {
				continue
			}
			if first == nil {
				first = &written
			}
			if key, _ := store.DuplicateEmailKey(written); key == p.Shared {
				if who.Email == nil {
					who.Email = &written
				}
				fields[i] = append(fields[i], f.name)
			}
		}
		if who.Email == nil {
			who.Email = first
		}
		out.People = append(out.People, who)
	}
	if i := slices.IndexFunc(fields[0], func(f string) bool { return slices.Contains(fields[1], f) }); i >= 0 {
		out.Field = &fields[0][i]
	}
	raw, err := json.Marshal(out)
	sum := sha256.Sum256(raw)
	out.Fingerprint = hex.EncodeToString(sum[:])
	return out, err
}

func (c *Ctx) duplicatesAllowed() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	if c.Agent != "" {
		return forbidden("Possible duplicate members are not shown to agents")
	}
	return nil
}

// duplicatesList is a page of the pairs that wait for an officer.
func (c *Ctx) duplicatesList() error {
	if err := c.duplicatesAllowed(); err != nil {
		return err
	}
	var limit, offset int
	if err := c.query(func(r *validate.Reader) {
		limit = int(r.Int("limit", validate.I{Min: validate.Lo(1), Max: validate.Lo(100), HasDef: true, Def: 10}).V)
		offset = int(r.Int("offset", validate.I{Min: validate.Lo(0), Max: validate.Lo(1000000), HasDef: true, Def: 0}).V)
	}); err != nil {
		return err
	}
	var pairs []store.DuplicatePair
	var groups []store.CrowdedGroup
	if err := c.S.db.ReadTx(c.Context(), func(q *store.Queries) (err error) {
		pairs, groups, err = q.DuplicateMembers(c.Context())
		return err
	}); err != nil {
		return err
	}
	items, crowded := []duplicatePairDTO{}, []crowdedGroupDTO{}
	for _, p := range pairs[min(offset, len(pairs)):min(offset+limit, len(pairs))] {
		item, err := duplicatePair(p)
		if err != nil {
			return err
		}
		items = append(items, item)
	}
	for _, g := range groups {
		crowded = append(crowded, crowdedGroupDTO(g))
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, map[string]any{"items": items, "total": len(pairs), "limit": limit, "offset": offset, "crowded": crowded})
	return nil
}

// duplicateDismiss answers "not the same person" for a pair on the list. The evidence is looked at
// again in the same transaction, so nobody answers for a pair that has changed since they saw it.
func (c *Ctx) duplicateDismiss() error {
	if err := c.duplicatesAllowed(); err != nil {
		return err
	}
	if _, err := c.can(auth.EditOfficers); err != nil {
		return err
	}
	var ids []string
	var seen string
	if err := c.jsonBody(func(r *validate.Reader) {
		ids = r.Strings("personIds", true, 2, 2, nil, 500)
		seen = r.Str("fingerprint", validate.S{Req: true, Min: 1, Max: 64}).V
	}); err != nil {
		return err
	}
	ctx := c.Context()
	if err := c.S.db.Write(ctx, func(w *store.Queries) error {
		u, err := c.canIn(w, auth.EditOfficers)
		if err != nil {
			return err
		}
		pairs, _, err := w.DuplicateMembers(ctx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(pairs, func(p store.DuplicatePair) bool {
			return p.A.ID != p.B.ID && slices.Contains(ids, p.A.ID) && slices.Contains(ids, p.B.ID)
		})
		if i < 0 {
			return conflict("This pair is no longer on the list: somebody answered it, or one of the records changed.")
		}
		now, err := duplicatePair(pairs[i])
		if err != nil {
			return err
		}
		if now.Fingerprint != seen {
			return conflict("One of these records changed since you saw it. Look at the pair again.")
		}
		if err := w.DismissDuplicate(ctx, pairs[i], &u.ID, c.S.nowMs()); err != nil {
			return err
		}
		return c.auditDismissal(ctx, w, pairs[i])
	}); err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

// auditDismissal says who answered for which IDs. No name or address: the log can't be rewritten.
func (c *Ctx) auditDismissal(ctx context.Context, w *store.Queries, p store.DuplicatePair) error {
	return c.audit(ctx, w, "member.duplicate_dismissed", "member", p.A.ID, nil, map[string]any{"otherId": p.B.ID, "reason": p.Reason})
}
