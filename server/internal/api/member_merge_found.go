package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/mail"
	"slices"
	"strings"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// A merge or undo that didn't finish: what an admin sees of it, and "Look again". Both work while
// merging is switched off, because one that is stuck still has to be settled.

type mergeFoundDTO struct {
	Kind  string         `json:"kind"` // merge | undo
	Kept  mergePersonDTO `json:"kept"`
	Extra mergePersonDTO `json:"extra"`
	At    string         `json:"at"`
	By    *string        `json:"by"`
	// Answer is Cloudflare's: read, unreadable, silent or not_connected. Stands is null without read.
	Answer string  `json:"answer"`
	Stands *string `json:"stands"` // start | step | end | unknown
	// TryAgainAt is when a look can decide something, null for now.
	TryAgainAt *string         `json:"tryAgainAt"`
	InTheWay   []mergeThingDTO `json:"inTheWay"`
	Needs      *string         `json:"needs"`
}

// mergeThingDTO is a store.MergeThing. Name is the address, the officer or, for other, the saved reason.
type mergeThingDTO struct {
	Kind   string          `json:"kind"`
	Name   string          `json:"name"`
	Person *mergePersonDTO `json:"person"`
}

type mergePersonDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// canSettleMerges: Admin, because it shows what was saved, with the right to merge at all.
func (c *Ctx) canSettleMerges() error {
	if _, err := c.can(auth.Admin); err != nil {
		return err
	}
	return c.canChangeMembers()
}

// unsettledMerge is the unsettled merge that this member is in, with its officer accounts.
func (c *Ctx) unsettledMerge(q *store.Queries) (m store.MemberMerge, accounts []store.User, err error) {
	ctx, id := c.Context(), c.R.PathValue("id")
	all, err := q.UnsettledMerges(ctx)
	if err != nil {
		return m, nil, err
	}
	i := slices.IndexFunc(all, func(m store.MemberMerge) bool { return m.Names(id) })
	if i < 0 {
		return m, nil, notFoundErr("Nothing is left to settle: the merge or its undo is finished, or was given up")
	}
	m = all[i]
	was, extra, err := savedMembers(m)
	if err != nil {
		return m, nil, err
	}
	people := []cloudflare.Person{was, extra}
	if live, err := q.Member(ctx, m.KeptID); err == nil {
		people = append(people, live)
	} else if !errors.Is(err, store.ErrNotFound) {
		return m, nil, err
	}
	saved := m.Local
	if m.Moved != nil {
		saved = *m.Moved
	}
	accounts, err = c.mergeAccounts(ctx, q, m.KeptID, slices.Sorted(maps.Keys(saved.Sections["accounts"].Original)), people...)
	return m, accounts, err
}

// savedMembers are the two as they were before the merge.
func savedMembers(m store.MemberMerge) (kept, extra cloudflare.Person, err error) {
	kept, err1 := (cloudflare.MemberRecord{Person: m.Plan.First().Kept}).Member()
	extra, err2 := (cloudflare.MemberRecord{Person: m.Plan.First().Extra}).Member()
	return kept, extra, errors.Join(err1, err2)
}

// stuckMerges are the members whose merge waits for a person, for the people who can settle it.
func (c *Ctx) stuckMerges(ctx context.Context, q *store.Queries) ([]mergePersonDTO, error) {
	out := []mergePersonDTO{}
	if c.canSettleMerges() != nil {
		return out, nil
	}
	ids, err := q.StuckMerges(ctx, c.S.d1Connected())
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		name, err := memberNameOr(ctx, q, id)
		if err != nil {
			return nil, err
		}
		out = append(out, mergePersonDTO{id, name})
	}
	return out, nil
}

func (s *Server) d1Connected() bool {
	return s.cfg.Cloudflare != nil && s.cfg.Cloudflare.Client.D1Connected()
}

// memberNameOr is a member's name, or the ID of somebody the directory doesn't have.
func memberNameOr(ctx context.Context, q *store.Queries, id string) (string, error) {
	p, err := q.Member(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return id, nil
	}
	return memberName(p), err
}

func (c *Ctx) memberMergeFound() error {
	if err := c.canSettleMerges(); err != nil {
		return err
	}
	svc := c.S.cfg.Cloudflare
	if !svc.Lock() {
		return conflict("A sync or member update is already running")
	}
	defer svc.Unlock()
	ctx, q := c.Context(), c.S.db.Read()
	m, accounts, err := c.unsettledMerge(q)
	if err != nil {
		return err
	}
	found, err := svc.Found(ctx, m)
	if err != nil {
		return err
	}
	out := mergeFoundDTO{Kind: "merge", At: isoMs(m.StartedAt), Answer: found.Answer, InTheWay: []mergeThingDTO{}, Needs: c.mergeNeeds(accounts)}
	kept, extra, err := savedMembers(m)
	if err != nil {
		return err
	}
	out.Kept, out.Extra = mergePersonDTO{kept.ID, memberName(kept)}, mergePersonDTO{extra.ID, memberName(extra)}
	if m.State == store.MergeUndoing {
		out.Kind = "undo"
	}
	if out.By, err = userName(ctx, q, m.StartedBy); err != nil {
		return err
	}
	if found.Wait > 0 {
		at := isoMs(c.S.nowMs() + found.Wait.Milliseconds())
		out.TryAgainAt = &at
	}
	if found.Answer == "read" {
		stands := map[int]string{-1: "unknown", 0: "start", found.End: "end"}[found.Step]
		if stands == "" {
			stands = "step"
		}
		out.Stands = &stands
	}
	for _, t := range found.InTheWay {
		d, err := mergeThing(ctx, q, t)
		if err != nil {
			return err
		}
		out.InTheWay = append(out.InTheWay, d)
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, out)
	return nil
}

func mergeThing(ctx context.Context, q *store.Queries, t store.MergeThing) (out mergeThingDTO, err error) {
	out = mergeThingDTO{Kind: t.Kind, Name: t.Key}
	if t.Kind == "officer" {
		name, err := userName(ctx, q, &t.Key)
		if err != nil {
			return out, err
		}
		if name != nil {
			out.Name = *name
		}
	}
	if t.PersonID != "" {
		name, err := memberNameOr(ctx, q, t.PersonID)
		if err != nil {
			return out, err
		}
		out.Person = &mergePersonDTO{t.PersonID, name}
	}
	return out, nil
}

// memberMergeLookAgain settles the merge now, if Cloudflare and the dashboard let it.
func (c *Ctx) memberMergeLookAgain() error {
	if err := c.canSettleMerges(); err != nil {
		return err
	}
	svc := c.S.cfg.Cloudflare
	if !svc.Client.D1Connected() {
		return fail(503, "internal", "Cloudflare D1 is not connected")
	}
	if !svc.Lock() {
		return conflict("A sync or member update is already running")
	}
	defer svc.Unlock()
	c.R = c.R.WithContext(context.WithoutCancel(c.R.Context()))
	m, accounts, err := c.unsettledMerge(c.S.db.Read())
	if err != nil {
		return err
	}
	if err := c.canMergeAccounts(c.S.db.Read(), accounts); err != nil {
		return err
	}
	err = svc.LookAgain(c.Context(), m, c.User.ID, func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.Admin); err != nil {
			return err
		}
		_, accounts, err := c.unsettledMerge(q)
		if err != nil {
			return err
		}
		return c.canMergeAccounts(q, accounts)
	})
	var not *cfsync.MergeNotMade
	result := "done"
	switch {
	case errors.As(err, &not):
		result = "back"
	case errors.Is(err, cfsync.ErrMergeStuck):
		result = "stuck"
	case errors.Is(err, cfsync.ErrMergeUnconfirmed):
		result = "waiting"
	case err != nil:
		return err
	}
	writeJSON(c.W, 200, map[string]any{"result": result})
	return nil
}

// wayBack says how an edited record can be undone after all: the details as the merge left them. "" when
// that isn't the way.
func wayBack(r *cfsync.MergeRefused) (string, error) {
	if r.Was == nil {
		return "", nil
	}
	var was map[string]any
	if err := json.Unmarshal(r.Was, &was); err != nil {
		return "", err
	}
	parts, where := []string{}, ""
	for _, m := range mergeShown {
		if !slices.Contains(r.Columns, m.column) {
			continue
		}
		if mark, ok := was[m.column].(float64); ok && m.column == formerColumn {
			parts = append(parts, map[bool]string{false: "no ", true: "the "}[mark == 1]+m.name)
			continue
		}
		value, _ := was[m.column].(string)
		if value == "" {
			parts = append(parts, "no "+m.name)
		} else {
			parts = append(parts, fmt.Sprintf("%s “%s”", m.name, value))
		}
		if was[m.column] != nil && !editorTakes(m.column, value) {
			where = " in the membership database, because the dashboard's own form doesn't take that value"
		}
	}
	out := ""
	if len(parts) > 0 {
		out = " Right after the merge it had: " + strings.Join(parts, ", ") + "."
	}
	if len(parts) < len(r.Columns) {
		out += " A detail that isn't shown here differs too."
		where = " in the membership database"
	}
	return out + " If this is still the same person, put that back" + where + ", undo the merge, and then edit it again.", nil
}

// editorTakes: the edit form (memberUpdate) can put this value back. It writes NULL for an empty text.
func editorTakes(column, value string) bool {
	if value == "" || value != strings.TrimSpace(value) {
		return false
	}
	if a, err := mail.ParseAddress(value); strings.HasSuffix(column, "email") && (err != nil || a.Address != value) {
		return false
	}
	domain := map[string]string{"uw_email": "@uw.edu", "cs_email": "@cs.washington.edu"}[column]
	return strings.HasSuffix(strings.ToLower(value), domain)
}
