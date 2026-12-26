package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Two records that may be one person, members or an officer and a member, and the answer that they
// aren't. The rules are in store/member_duplicates.go and officer_pairs.go. It shows only what this
// officer sees elsewhere. An agent gets neither: whether two people are one is for a person to say.

type duplicatePersonDTO struct {
	Kind          string  `json:"kind"` // "member" or "officer"
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	PreferredName *string `json:"preferredName"`
	// Email is the address the two share, as this record has it, or else their first one.
	Email    *string `json:"email"`
	JoinDate *string `json:"joinDate"`
	// Of an officer. Only an owner answers about an owner's account.
	Title   *string `json:"title"`
	IsOwner bool    `json:"isOwner"`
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

type fieldEmail struct{ name, email string }

func emailsOf(m *store.DuplicateMember) (out []fieldEmail) {
	if m.Officer == nil {
		return []fieldEmail{{"uw", m.UWEmail}, {"cs", m.CSEmail}, {"personal", m.PersonalEmail}}
	}
	for _, e := range m.Officer.Emails {
		out = append(out, fieldEmail{"account", e})
	}
	return out
}

func duplicatePair(p *store.DuplicatePair) (duplicatePairDTO, error) {
	out := duplicatePairDTO{Reason: p.Reason}
	fields := [2][]string{}
	for i, m := range []*store.DuplicateMember{p.A, p.B} {
		who := duplicatePersonDTO{ID: m.ID, Name: strings.TrimSpace(m.FirstName + " " + m.LastName), Kind: "member", JoinDate: &m.JoinDate}
		if m.Officer != nil {
			who.Kind, who.JoinDate, who.Title, who.IsOwner = "officer", nil, m.Officer.Title, m.Officer.IsOwner
		}
		if called := strings.TrimSpace(m.PreferredName); called != "" {
			who.PreferredName = &called
		}
		var first *string
		for _, f := range emailsOf(m) {
			written := strings.TrimSpace(f.email)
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
	var pairs []*store.DuplicatePair
	var groups []store.CrowdedGroup
	if err := c.S.db.ReadTx(c.Context(), func(q *store.Queries) error {
		officers, err := c.pairOfficers(c.Context(), q)
		if err != nil {
			return err
		}
		pairs, groups, err = q.DuplicateMembers(c.Context(), officers...)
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
	writeJSON(c.W, 200, map[string]any{"items": items, "total": len(pairs), "limit": limit, "offset": offset, "crowded": crowded, "merging": c.mayMerge()})
	return nil
}

// duplicateDismiss answers "not the same person" for a pair on the list. The evidence is looked at
// again in the same transaction, so nobody answers for a pair that has changed since they saw it.
// answerId is for its Undo.
func (c *Ctx) duplicateDismiss() error {
	if err := c.duplicatesAllowed(); err != nil {
		return err
	}
	if _, err := c.can(auth.EditOfficers); err != nil {
		return err
	}
	var ids []string
	var kind, seen, answer string
	if err := c.jsonBody(func(r *validate.Reader) {
		kind = r.Str("kind", validate.S{Enum: []string{store.PairMembers, store.PairOfficerMember}, HasDef: true, Default: store.PairMembers}).V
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
		pair, err := c.waitingPair(ctx, w, kind, ids[0], ids[1])
		if err != nil {
			return err
		}
		if pair == nil {
			return conflict("This pair is no longer on the list: somebody answered it, or one of the records changed.")
		}
		now, err := duplicatePair(pair)
		if err != nil {
			return err
		}
		if now.Fingerprint != seen {
			return conflict("One of these records changed since you saw it. Look at the pair again.")
		}
		if answer, err = w.DismissDuplicate(ctx, pair, &u.ID, c.S.nowMs()); err != nil {
			return err
		}
		if kind == store.PairOfficerMember {
			return c.auditLink(ctx, w, "member.officer_pair_dismissed", pair.B.ID, pair.A.ID)
		}
		return c.auditDuplicate(ctx, w, "member.duplicate_dismissed", pair.A.ID, pair.B.ID, pair.Reason)
	}); err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"answerId": answer})
	return nil
}

// duplicateDismissUndo takes back one answer, and only that one.
func (c *Ctx) duplicateDismissUndo() error {
	if err := c.duplicatesAllowed(); err != nil {
		return err
	}
	if _, err := c.can(auth.EditOfficers); err != nil {
		return err
	}
	var answer string
	if err := c.jsonBody(func(r *validate.Reader) {
		answer = r.Str("answerId", validate.S{Req: true, Min: 1, Max: 64}).V
	}); err != nil {
		return err
	}
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := c.canIn(w, auth.EditOfficers); err != nil {
			return err
		}
		was, err := w.UndoDismissal(ctx, answer)
		if err != nil {
			return err
		}
		if was.Kind == store.PairOfficerMember {
			if _, err := c.linkAccount(ctx, w, was.A); err != nil {
				return err
			}
			return c.auditLink(ctx, w, "member.officer_pair_dismissal_undone", was.B, was.A)
		}
		return c.auditDuplicate(ctx, w, "member.duplicate_dismissal_undone", was.A, was.B, was.Reason)
	})
	if errors.Is(err, store.ErrOutdated) {
		return conflict("This answer can't be undone: it was undone already, or somebody answered the pair again since.")
	}
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

// auditDuplicate says who answered for which IDs. No name or address: the log can't be rewritten.
func (c *Ctx) auditDuplicate(ctx context.Context, w *store.Queries, action, id, other, reason string) error {
	return c.audit(ctx, w, action, "member", id, nil, map[string]any{"otherId": other, "reason": reason})
}
