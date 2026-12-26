package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Merging two members, and undoing it: who may, what they agreed to, and the answers. How it is done
// is in internal/cfsync/merge.go. member_merge_preview.go has what an officer sees first.

// mergingMembers switches merging on. It stays off for everybody until the last pull request of the
// feature. Only tests get past it, with the field mergesInTests of Server.
const mergingMembers = false

// mergingOn: a release build has nothing but the constant. A dev build can switch it on for the
// browser tests, with DEV_MEMBER_MERGING.
func (s *Server) mergingOn() bool {
	return mergingMembers || s.mergesInTests || DevBuild && s.cfg.DevMemberMerging
}

// mayMerge says to a page whether to offer merging.
func (c *Ctx) mayMerge() bool { return c.S.mergingOn() && c.canChangeMembers() == nil }

// mergingAllowed is asked first by every merge route.
func (c *Ctx) mergingAllowed() error {
	if err := c.canChangeMembers(); err != nil {
		return err
	}
	if !c.S.mergingOn() {
		return conflict("Merging members isn't switched on yet.")
	}
	return nil
}

// mergeColumns are the details that can come from the record that goes, with their names in words.
var mergeColumns = []struct{ column, name string }{
	{"first_name", "first name"}, {"last_name", "last name"}, {"preferred_name", "preferred name"},
	{"uw_email", "UW email"}, {"cs_email", "CS email"}, {"personal_email", "personal email"},
	{"major", "major"}, {"grad_year", "graduation year"}, {"campus", "campus"}, {"pronouns", "pronouns"}, {"join_date", "join date"},
}

// mergeShown are the details that a refusal names.
var mergeShown = append(slices.Clone(mergeColumns), struct{ column, name string }{formerColumn, "former officer mark"})

// mergeAsk is a merge that an officer looks at or confirms.
type mergeAsk struct {
	kept, extra cloudflare.Person
	request     cfsync.MergeRequest
	fingerprint string
}

// readMergeAsk reads the request and takes the lock, which the caller gives back with unlock.
func (c *Ctx) readMergeAsk(confirm bool) (ask mergeAsk, unlock func(), err error) {
	columns := make([]string, len(mergeColumns))
	for i, m := range mergeColumns {
		columns[i] = m.column
	}
	keptID, extraID := c.R.PathValue("id"), ""
	var take []string
	if err := c.jsonBody(func(r *validate.Reader) {
		extraID = r.Str("extraId", validate.S{Req: true, Min: 1, Max: 128}).V
		take = r.Strings("take", true, 0, len(columns), columns, 0)
		if confirm {
			ask.fingerprint = r.Str("fingerprint", validate.S{Req: true, Min: 1, Max: 64}).V
		}
		if extraID == keptID {
			r.Issues.Add("extraId", "Choose two different records")
		}
	}); err != nil {
		return ask, nil, err
	}
	_, unlock, err = c.lockMembers()
	if err != nil {
		return ask, nil, err
	}
	if err := c.mergeAskIn(&ask, keptID, extraID, take); err != nil {
		unlock()
		return ask, nil, err
	}
	return ask, unlock, nil
}

func (c *Ctx) mergeAskIn(ask *mergeAsk, keptID, extraID string, take []string) (err error) {
	q := c.S.db.Read()
	if err := c.mergeSettledIn(q, extraID); err != nil {
		return err
	}
	if ask.kept, err = q.Member(c.Context(), keptID); err != nil {
		return err
	}
	if ask.extra, err = q.Member(c.Context(), extraID); err != nil {
		// Trying again after an answer that got lost.
		if m, e := c.mergeOf(c.Context(), q, keptID); errors.Is(err, store.ErrNotFound) && e == nil && m.ExtraID == extraID {
			return conflict("These two are already merged.")
		}
		return err
	}
	// The merge itself refuses when the directory isn't what D1 has.
	theirs, err := personColumns(ask.extra)
	if err != nil {
		return err
	}
	ask.request = cfsync.MergeRequest{KeptID: keptID, ExtraID: extraID, By: c.User.ID, Changes: map[string]any{}}
	for _, column := range take {
		ask.request.Changes[column] = theirs[column]
	}
	return nil
}

func personColumns(p cloudflare.Person) (out map[string]any, err error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(raw, &out)
}

// memberMerge makes one member of two.
func (c *Ctx) memberMerge() error {
	if err := c.mergingAllowed(); err != nil {
		return err
	}
	ask, unlock, err := c.readMergeAsk(true)
	if err != nil {
		return err
	}
	defer unlock()
	ctx := c.Context()
	allowed := func(q *store.Queries) ([]store.User, error) {
		accounts, err := c.mergeAccounts(ctx, q, ask.kept.ID, nil, ask.kept, ask.extra)
		if err != nil {
			return nil, err
		}
		return accounts, c.canMergeAccounts(q, accounts)
	}
	if _, err := allowed(c.S.db.Read()); err != nil {
		return err
	}
	ask.request.Agreed = func(q *store.Queries, plan cloudflare.MergePlan, local store.MergeLocal) error {
		accounts, err := allowed(q)
		if err != nil {
			return err
		}
		now, err := mergeFingerprint(plan, local, accounts)
		if err == nil && now != ask.fingerprint {
			err = errMergeChanged()
		}
		return err
	}
	id, err := c.S.cfg.Cloudflare.Merge(ctx, ask.request)
	if err != nil {
		return c.mergeAnswer(err, false)
	}
	m, err := c.mergeOf(ctx, c.S.db.Read(), ask.kept.ID)
	if err != nil {
		return err
	}
	if m.ID != id {
		return errMergeChanged()
	}
	member, err := c.mergedMember(ask.kept.ID)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"member": member, "undoUntil": isoMs(m.UndoUntil)})
	return nil
}

// memberMergeUndo makes two members of one again.
func (c *Ctx) memberMergeUndo() error {
	if err := c.mergingAllowed(); err != nil {
		return err
	}
	fingerprint := ""
	if err := c.jsonBody(func(r *validate.Reader) {
		fingerprint = r.Str("fingerprint", validate.S{Req: true, Min: 1, Max: 64}).V
	}); err != nil {
		return err
	}
	_, unlock, err := c.lockMembers()
	if err != nil {
		return err
	}
	defer unlock()
	u, err := c.undoOf()
	if err != nil {
		return err
	}
	if err := c.canMergeAccounts(c.S.db.Read(), u.accounts); err != nil {
		return err
	}
	agreed := func(q *store.Queries, now cfsync.UndoOutcome) error {
		accounts, err := u.accountsIn(c, q)
		if err != nil {
			return err
		}
		if err := c.canMergeAccounts(q, accounts); err != nil {
			return err
		}
		is, err := u.fingerprint(now, accounts)
		if err == nil && is != fingerprint {
			err = errMergeChanged()
		}
		return err
	}
	if err := c.S.cfg.Cloudflare.UndoMerge(c.Context(), cfsync.UndoRequest{ID: u.merge.ID, By: c.User.ID, Agreed: agreed}); err != nil {
		return c.mergeAnswer(err, true)
	}
	kept, err := c.mergedMember(u.merge.KeptID)
	if err != nil {
		return err
	}
	extra, err := c.mergedMember(u.merge.ExtraID)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"member": kept, "extra": extra})
	return nil
}

func (c *Ctx) mergedMember(id string) (cloudflare.Person, error) {
	p, err := c.S.db.Read().Member(c.Context(), id)
	p.Demographics = nil
	return p, err
}

// mergeOf is the merge that made this member of two and can still be undone.
func (c *Ctx) mergeOf(ctx context.Context, q *store.Queries, keptID string) (store.MemberMerge, error) {
	all, err := q.MemberMerges(ctx)
	if err != nil {
		return store.MemberMerge{}, err
	}
	i := slices.IndexFunc(all, func(m store.MemberMerge) bool { return m.KeptID == keptID })
	if i < 0 {
		return store.MemberMerge{}, notFoundErr("This member has no merge that can be undone")
	}
	return all[i], nil
}

// mergeAccounts are the active officer accounts with an email of these records, and those a merge
// found when it was made (saved).
func (c *Ctx) mergeAccounts(ctx context.Context, q *store.Queries, keptID string, saved []string, people ...cloudflare.Person) ([]store.User, error) {
	linked, err := linkedAccounts(ctx, q, keptID, personEmails(people...))
	if err != nil {
		return nil, err
	}
	out := []store.User{}
	for _, a := range linked {
		out = append(out, a.User)
	}
	for _, id := range saved {
		if slices.ContainsFunc(out, func(u store.User) bool { return u.ID == id }) {
			continue
		}
		u, err := q.UserByID(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if u.Active {
			out = append(out, *u)
		}
	}
	return out, nil
}

func ownersAmong(accounts []store.User) (n int) {
	for _, u := range accounts {
		if u.IsOwner {
			n++
		}
	}
	return n
}

// canMergeAccounts is the authority of Remove: a merge changes no account, but it decides which ones a
// later Remove turns off.
func (c *Ctx) canMergeAccounts(q *store.Queries, accounts []store.User) error {
	return c.canAdminMember(q, len(accounts), ownersAmong(accounts))
}

// mergeKey is this process's own. A plain hash would let somebody try out what they may not see, such
// as demographics or an alum mark. After a restart an officer has to look again.
var mergeKey = sync.OnceValues(func() ([]byte, error) {
	key := make([]byte, 32)
	_, err := rand.Read(key)
	return key, err
})

func keyedHash(about ...any) (string, error) {
	key, err := mergeKey()
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(about)
	if err != nil {
		return "", err
	}
	h := hmac.New(sha256.New, key)
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// mergeFingerprint stands for everything a merge would do. What the dashboard's rows become has new
// IDs and times in it; it follows from the plan and what the rows are. Open invites aren't in it: a
// merge changes none, so one that was sent since the preview is no reason to ask again.
func mergeFingerprint(plan cloudflare.MergePlan, local store.MergeLocal, accounts []store.User) (string, error) {
	rows := map[string]map[string]json.RawMessage{}
	for name, s := range local.Sections {
		rows[name] = s.Original
	}
	return keyedHash(plan, rows, accountIDs(accounts))
}

func accountIDs(accounts []store.User) []string {
	out := []string{}
	for _, u := range accounts {
		out = append(out, u.ID)
	}
	slices.Sort(out)
	return out
}

// errMergeChanged doesn't say what: it can be something the officer may not see.
func errMergeChanged() error {
	return conflict("Something about these two members changed since you looked. Look at it again.")
}

const (
	mergeHidden      = "This merge can't be undone any more. An admin can see why."
	mergeUnconfirmed = "Cloudflare hasn't confirmed this yet. It may be done, partly done or not done. Both original records are saved, so nothing is lost. The dashboard checks again by itself. Don't try again: look at the member in 20 minutes."
	mergeRefused     = "Cloudflare refused this. Nothing is known to have changed, and both original records are saved. The dashboard checks again by itself in about ten minutes. If nothing changed, "
	mergeStuck       = "This stopped half way, because Cloudflare had something unexpected. Both original records are saved, so nothing is lost. Someone who looks after the dashboard has to settle it."
)

// mergeAnswer is a failed merge or undo in words for this officer.
func (c *Ctx) mergeAnswer(err error, undo bool) error {
	var refused *cfsync.MergeRefused
	var not *cfsync.MergeNotMade
	switch {
	case errors.As(err, &refused):
		if refused.AlumMark && !c.has(auth.Admin) {
			return conflict(mergeHidden)
		}
		back, err := wayBack(refused)
		if err != nil {
			return err
		}
		return conflict(refused.Reason + c.mergeInTheWay(refused) + back)
	case errors.As(err, &not) && undo:
		return fail(502, "internal", "Cloudflare did not undo the merge. The records are still merged.")
	case errors.As(err, &not):
		return fail(502, "internal", "Cloudflare did not make the merge. Both records are as they were.")
	case errors.Is(err, cfsync.ErrMergeStuck):
		c.S.cfg.Log.Error("a member merge stopped half way", "error", err)
		return fail(502, "internal", mergeStuck)
	case errors.Is(err, cfsync.ErrMergeRefusedByD1) && undo:
		return fail(502, "internal", mergeRefused+"the records are still merged, and you can try the undo again.")
	case errors.Is(err, cfsync.ErrMergeRefusedByD1):
		return fail(502, "internal", mergeRefused+"it closes this, and both members are free again.")
	case errors.Is(err, cfsync.ErrMergeUnconfirmed):
		return fail(502, "internal", mergeUnconfirmed)
	}
	return err
}

// mergeInTheWay names the details and the member that a refusal is about. Columns that the directory
// doesn't show stay unnamed.
func (c *Ctx) mergeInTheWay(r *cfsync.MergeRefused) string {
	names, out := []string{}, ""
	for _, m := range mergeShown {
		if slices.Contains(r.Columns, m.column) {
			names = append(names, m.name)
		}
	}
	if len(names) > 0 {
		out = " It is about: " + strings.Join(names, ", ") + "."
	}
	if r.PersonID != "" {
		if p, err := c.S.db.Read().Member(c.Context(), r.PersonID); err == nil {
			out += " The other member is " + memberName(p) + "."
		}
	}
	return out
}
