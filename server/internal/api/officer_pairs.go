package api

import (
	"context"
	"errors"
	"slices"
	"strings"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// What Members shows about officers and their member records: the pairs that may be one person, the
// emails that name two members, the links that are paused, and how an account is a member's.

// shownEmails are an account's emails that this officer sees elsewhere: the school and personal ones
// as in officerDTO, or else the old sign-in email, which the directory shows then.
func shownEmails(u *store.User, hasProfile, editor bool) []string {
	if hasProfile || editor {
		if out := written(u.SchoolEmail, u.PersonalEmail); len(out) > 0 {
			return out
		}
	}
	return written(u.Email)
}

// waitsForAnswer says whether a paused link needs an officer's decision, so that nothing else is
// suggested for the account meanwhile. One that a removal paused doesn't: the Undo or the end of the
// 30 days settles it.
func waitsForAnswer(l store.OfficerLink, removed map[string]store.MemberStatus) bool {
	_, gone := removed[l.MemberID]
	return l.Paused != nil && (*l.Paused != store.LinkRemoved || !gone)
}

func removedMembers(ctx context.Context, q *store.Queries) (map[string]store.MemberStatus, error) {
	list, err := q.RemovedMembers(ctx)
	out := make(map[string]store.MemberStatus, len(list))
	for _, m := range list {
		out[m.PersonID] = m
	}
	return out, err
}

// pairOfficers are the accounts to look for beside the members: active, no member's, and with no
// link that waits by itself.
func (c *Ctx) pairOfficers(ctx context.Context, q *store.Queries) ([]*store.DuplicateMember, error) {
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	profiles, err := q.Profiles(ctx)
	if err != nil {
		return nil, err
	}
	matches, err := c.officerMatches(ctx, q, users)
	if err != nil {
		return nil, err
	}
	links, err := q.OfficerLinks(ctx)
	if err != nil {
		return nil, err
	}
	removed, err := removedMembers(ctx, q)
	if err != nil {
		return nil, err
	}
	editor := c.hasIn(q, auth.EditOfficers)
	out := []*store.DuplicateMember{}
	for i := range users {
		u := &users[i]
		l, linked := links[u.ID]
		if !u.Active || !matches[u.ID].None() || linked && waitsForAnswer(l, removed) {
			continue
		}
		p, has := profiles[u.ID]
		title := u.Title
		if title == nil {
			title = p.Title
		}
		out = append(out, store.NewPairOfficer(u.ID, u.Name, deref(p.PreferredName), store.PairOfficer{Title: title, IsOwner: u.IsOwner, Emails: shownEmails(u, has, editor)}))
	}
	return out, nil
}

// waitingPair is the pair as the list has it for this officer now, or nil.
func (c *Ctx) waitingPair(ctx context.Context, w *store.Queries, kind, one, other string) (*store.DuplicatePair, error) {
	if kind == store.PairMembers {
		return w.WaitingDuplicate(ctx, one, other)
	}
	if _, err := c.linkAccount(ctx, w, one); err != nil {
		return nil, err
	}
	officers, err := c.pairOfficers(ctx, w)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(officers, func(o *store.DuplicateMember) bool { return o.ID == one })
	if i < 0 {
		return nil, nil
	}
	return w.WaitingOfficerPair(ctx, officers[i], other)
}

// emailClaimDTO is one email of an account and the member it names. Email is null for an old
// sign-in email that the dashboard doesn't show.
type emailClaimDTO struct {
	Field  string          `json:"field"` // "school", "personal" or "sign_in"
	Email  *string         `json:"email"`
	Member linkedPersonDTO `json:"member"`
}

// officerReviewDTO is an account whose emails name two members, or whose link is paused.
type officerReviewDTO struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Title   *string         `json:"title"`
	IsOwner bool            `json:"isOwner"`
	Active  bool            `json:"active"` // a conflict of an account that is off isn't listed
	Claims  []emailClaimDTO `json:"claims"`
	// Match is the member whose line the account is on now, by its emails.
	Match *linkedPersonDTO `json:"match"`
	// Link is set for a paused link, with who has its member ID now, or else the removal whose Undo
	// brings them back.
	Link    *officerLinkDTO  `json:"link"`
	Member  *linkedPersonDTO `json:"member"`
	Removal *linkRemovalDTO  `json:"removal"`
}

type linkRemovalDTO struct {
	Name string `json:"name"`
	// State: only a "removed" one ends at UndoUntil, and the link with it.
	State     string `json:"state"`
	UndoUntil string `json:"undoUntil"`
}

// reviewLink adds the paused link, and its member or their removal.
func (c *Ctx) reviewLink(ctx context.Context, q *store.Queries, d *officerReviewDTO, l *store.OfficerLink, removed map[string]store.MemberStatus) (err error) {
	m, err := q.Member(ctx, l.MemberID)
	if err == nil {
		who := linkedPerson(m)
		d.Member = &who
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	} else if st, gone := removed[l.MemberID]; gone && stillKept(st, c.S.nowMs()) {
		_, p, err := snapshotOf(st)
		if err != nil {
			return err
		}
		d.Removal = &linkRemovalDTO{Name: memberName(p), State: st.State, UndoUntil: isoMs(st.UndoUntil)}
	}
	d.Link, err = c.officerLinkDTO(ctx, q, l)
	return err
}

// officerLinksList has the emails that name two members, and every paused link: this is where one is
// ended, whatever paused it.
func (c *Ctx) officerLinksList() error {
	if err := c.linkAccess(c.S.db.Read()); err != nil {
		return err
	}
	ctx := c.Context()
	conflicts, paused := []officerReviewDTO{}, []officerReviewDTO{}
	if err := c.S.db.ReadTx(ctx, func(q *store.Queries) error {
		if err := c.linkAccess(q); err != nil {
			return err
		}
		users, err := q.Users(ctx)
		if err != nil {
			return err
		}
		profiles, err := q.Profiles(ctx)
		if err != nil {
			return err
		}
		matches, err := c.officerMatches(ctx, q, users)
		if err != nil {
			return err
		}
		member, err := c.memberOfEmail(ctx, q, users)
		if err != nil {
			return err
		}
		links, err := q.OfficerLinks(ctx)
		if err != nil {
			return err
		}
		removed, err := removedMembers(ctx, q)
		if err != nil {
			return err
		}
		for i := range users {
			u := &users[i]
			l, linked := links[u.ID]
			isPaused := linked && l.Paused != nil
			if !isPaused && (!u.Active || !matches[u.ID].Conflict) {
				continue
			}
			p, has := profiles[u.ID]
			d := officerReviewDTO{ID: u.ID, Name: u.Name, Title: u.Title, IsOwner: u.IsOwner, Active: u.Active}
			if d.Title == nil {
				d.Title = p.Title
			}
			if d.Claims, err = emailClaims(ctx, q, u, shownEmails(u, has, true), member); err != nil {
				return err
			}
			if !isPaused {
				conflicts = append(conflicts, d)
				continue
			}
			if k := slices.IndexFunc(d.Claims, func(e emailClaimDTO) bool { return e.Member.ID == matches[u.ID].MemberID }); k >= 0 {
				d.Match = &d.Claims[k].Member
			}
			if err := c.reviewLink(ctx, q, &d, &l, removed); err != nil {
				return err
			}
			paused = append(paused, d)
		}
		return nil
	}); err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, map[string]any{"conflicts": conflicts, "paused": paused})
	return nil
}

func emailClaims(ctx context.Context, q *store.Queries, u *store.User, shown []string, member func(string) string) ([]emailClaimDTO, error) {
	out, seen := []emailClaimDTO{}, []string{}
	for _, f := range []struct {
		field string
		email *string
	}{{"school", u.SchoolEmail}, {"personal", u.PersonalEmail}, {"sign_in", u.Email}} {
		key := store.MatchKeyEmail(deref(f.email))
		if key == "" || slices.Contains(seen, key) || member(key) == "" {
			continue
		}
		seen = append(seen, key)
		m, err := q.Member(ctx, member(key))
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		d := emailClaimDTO{Field: f.field, Member: linkedPerson(m)}
		if e := strings.TrimSpace(*f.email); slices.Contains(shown, e) {
			d.Email = &e
		}
		out = append(out, d)
	}
	return out, nil
}

// officerMatchDTO is how an account is a member's: by an email of the account, by a link, or both.
// Remove is as in linkPreviewDTO.
type officerMatchDTO struct {
	ByEmail      bool            `json:"byEmail"`
	Email        *string         `json:"email"`
	Link         *officerLinkDTO `json:"link"`
	Remove       string          `json:"remove"`
	HostedEvents int             `json:"hostedEvents"`
}

// offOfficers are the accounts that are off and still linked to the member, so that the link can be
// ended.
func (c *Ctx) offOfficers(ctx context.Context, q *store.Queries, p cloudflare.Person, accounts []store.User) ([]PersonOfficerDTO, error) {
	out := []PersonOfficerDTO{}
	for _, u := range accounts {
		if !u.Active {
			out = append(out, PersonOfficerDTO{ID: u.ID, Name: u.Name, Title: u.Title, IsOwner: u.IsOwner})
		}
	}
	err := c.officerDetails(ctx, q, p, accounts, out)
	return slices.DeleteFunc(out, func(o PersonOfficerDTO) bool { return o.Match == nil || o.Match.Link == nil }), err
}

// officerDetails adds to the accounts on a member's profile how each is theirs, for a reader who may
// link and unlink.
func (c *Ctx) officerDetails(ctx context.Context, q *store.Queries, p cloudflare.Person, accounts []store.User, out []PersonOfficerDTO) error {
	if c.Agent != "" || !c.has(auth.EditOfficers) {
		return nil
	}
	member, err := c.memberOfEmail(ctx, q, accounts)
	if err != nil {
		return err
	}
	exact, err := linkedAccounts(ctx, q, p.ID, personEmails(p))
	if err != nil {
		return err
	}
	for i := range out {
		u := accounts[slices.IndexFunc(accounts, func(u store.User) bool { return u.ID == out[i].ID })]
		d := &officerMatchDTO{Remove: removeEffect(exact, u.ID)}
		link, err := q.OfficerLink(ctx, u.ID)
		if err != nil {
			return err
		}
		if link != nil && link.Paused == nil {
			if d.Link, err = c.officerLinkDTO(ctx, q, link); err != nil {
				return err
			}
		}
		_, err = q.ProfileByUser(ctx, u.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		claims, err := emailClaims(ctx, q, &u, shownEmails(&u, err == nil, true), member)
		if err != nil {
			return err
		}
		if len(claims) > 0 {
			d.ByEmail, d.Email = true, claims[0].Email
		}
		if d.HostedEvents, err = q.HostedEvents(ctx, u.ID); err != nil {
			return err
		}
		out[i].Match = d
	}
	return nil
}

// removeEffect says what removing a member does to an account, given linkedAccounts of the member.
func removeEffect(exact []linkedAccount, userID string) string {
	i := slices.IndexFunc(exact, func(a linkedAccount) bool { return a.ID == userID })
	switch {
	case i < 0:
		return "stays"
	case exact[i].shared:
		return "shared"
	}
	return "turns_off"
}

type linkedAccountDTO struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	// Paused is a link that Remove doesn't touch and Delete erases.
	Paused bool `json:"paused"`
}

// onlyLinked are the active accounts linked to a member that Remove doesn't touch, for those who may
// link: Admin by itself opens a removed member, and learns of no link. touched are the ones it does.
func (c *Ctx) onlyLinked(ctx context.Context, q *store.Queries, memberID string, touched []MemberAccountDTO) ([]linkedAccountDTO, error) {
	out := []linkedAccountDTO{}
	if c.Agent != "" || !c.has(auth.EditOfficers) {
		return out, nil
	}
	links, err := q.OfficerLinks(ctx)
	if err != nil {
		return nil, err
	}
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	for i := range users {
		u := &users[i]
		l := links[u.ID]
		if l.MemberID != memberID || !u.Active || slices.ContainsFunc(touched, func(a MemberAccountDTO) bool { return a.ID == u.ID }) {
			continue
		}
		d := linkedAccountDTO{ID: u.ID, Name: u.Name, Paused: l.Paused != nil}
		if shown := shownEmails(u, false, true); len(shown) > 0 {
			d.Email = shown[0]
		}
		out = append(out, d)
	}
	return out, nil
}
