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
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Linking an officer account to a member record by hand, for an account whose emails are on no
// member's record. store/officer_links.go says what a link counts for: who somebody is, and never
// what they may do. Edit officers decides it, and an owner for an owner's account.

type linkOfficerDTO struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Title    *string  `json:"title"`
	Subteams []string `json:"subteams"`
	Emails   []string `json:"emails"`
}

type linkMemberDTO struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	PreferredName *string  `json:"preferredName"`
	Major         *string  `json:"major"`
	GradYear      *string  `json:"gradYear"`
	Campus        *string  `json:"campus"`
	Emails        []string `json:"emails"`
	JoinDate      string   `json:"joinDate"`
}

// officerLinkDTO is the link an account has now. Paused: why it doesn't count (store.LinkEmails…).
type officerLinkDTO struct {
	MemberID string       `json:"memberId"`
	By       *UserSummary `json:"by"`
	At       string       `json:"at"`
	Paused   *string      `json:"paused"`
	PausedAt *string      `json:"pausedAt"`
	Revision string       `json:"revision"`
}

// linkPreviewDTO is what an officer confirms. Remove says what removing the member does to the
// account: turns_off (one email is exactly the same), shared (it is, but it is on another member's
// record too, so the account stays on) or stays. HostedEvents isn't in the fingerprint.
type linkPreviewDTO struct {
	Officer      linkOfficerDTO  `json:"officer"`
	Member       linkMemberDTO   `json:"member"`
	Reason       *string         `json:"reason"` // why they may be one person, as in Possible duplicates
	Remove       string          `json:"remove"`
	Link         *officerLinkDTO `json:"link"`
	HostedEvents int             `json:"hostedEvents"`
	Fingerprint  string          `json:"fingerprint"`
}

// linkAccess is who may link or unlink. With a transaction it reads their rights again there.
func (c *Ctx) linkAccess(q *store.Queries) error {
	if c.Agent != "" {
		return forbidden("Linking an officer to a member is done in the dashboard, not by an agent")
	}
	_, err := c.canIn(q, auth.EditOfficers)
	return err
}

// linkAccount is the account, for a caller who may link it.
func (c *Ctx) linkAccount(ctx context.Context, q *store.Queries, id string) (*store.User, error) {
	u, err := q.UserByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, notFoundErr("Officer not found")
	}
	if err != nil {
		return nil, err
	}
	if u.IsOwner {
		if _, err := c.ownerIn(q); err != nil {
			return nil, forbidden("This is an owner's account, so only an owner can link or unlink it.")
		}
	}
	return u, nil
}

// linkPreview checks that this account can be linked to this member now, and says what that does.
func (c *Ctx) linkPreview(ctx context.Context, q *store.Queries, userID, memberID string) (out linkPreviewDTO, err error) {
	u, err := c.linkAccount(ctx, q, userID)
	if err != nil {
		return out, err
	}
	if !u.Active {
		return out, conflict("This officer account is turned off, so it can't be linked.")
	}
	m, err := q.LinkableMember(ctx, memberID)
	if errors.Is(err, store.ErrNotFound) {
		return out, conflict("This member isn't in the directory any more.")
	}
	if err != nil {
		return out, err
	}
	if err := c.mergeSettledIn(q, memberID); err != nil {
		return out, err
	}
	link, err := q.OfficerLink(ctx, u.ID)
	if err != nil {
		return out, err
	}
	if link != nil {
		if link.Paused == nil {
			return out, conflict("This officer is already linked to a member. Unlink them first.")
		}
		if err := c.mergeSettledIn(q, link.MemberID); err != nil {
			return out, err
		}
		if out.Link, err = c.officerLinkDTO(ctx, q, link); err != nil {
			return out, err
		}
	}
	claims, err := q.LinkClaims(ctx)
	if err != nil {
		return out, err
	}
	named, err := q.AddressMember(ctx, u.ID)
	switch {
	case err != nil:
		return out, err
	case named.Conflict:
		return out, conflict("This officer's emails are on two member records, and a link can't choose between them. Correct the email that is wrong first.")
	case named.MemberID == memberID && claims[u.ID].MemberID != "" && claims[u.ID].MemberID != memberID:
		return out, conflict("This officer is linked to another member. That link is paused because they have an email of this one, and needs a look first: end it, and the email decides.")
	case named.MemberID == memberID:
		return out, conflict("These two are one line already: this officer has an email of this member.")
	case named.MemberID != "":
		return out, conflict("This officer has an email of another member, and a link can't outvote it. Correct the email that is wrong first.")
	}
	var called string
	if out.Officer, called, err = c.linkOfficer(ctx, q, u); err != nil {
		return out, err
	}
	reason, err := q.PairReason(ctx, store.NewPairOfficer(u.ID, u.Name, called, store.PairOfficer{Emails: out.Officer.Emails}), memberID)
	if err != nil {
		return out, err
	}
	if reason != "" {
		out.Reason = &reason
	}
	out.Member = linkMemberDTO{ID: m.ID, Name: memberName(m), PreferredName: m.PreferredName, Major: m.Major, GradYear: m.GradYear, Campus: m.Campus, Emails: written(m.UWEmail, m.CSEmail, m.PersonalEmail), JoinDate: m.JoinDate}
	accounts, err := linkedAccounts(ctx, q, m.ID, personEmails(m))
	if err != nil {
		return out, err
	}
	out.Remove = removeEffect(accounts, u.ID)
	changes, err := q.LinkChanges(ctx, u.ID)
	if err != nil {
		return out, err
	}
	raw, err := json.Marshal(map[string]any{"seen": out, "changes": changes})
	if err != nil {
		return out, err
	}
	sum := sha256.Sum256(raw)
	out.Fingerprint = hex.EncodeToString(sum[:])
	out.HostedEvents, err = q.HostedEvents(ctx, u.ID)
	return out, err
}

// linkOfficer is the account as the preview shows it, and the name they go by.
func (c *Ctx) linkOfficer(ctx context.Context, q *store.Queries, u *store.User) (out linkOfficerDTO, called string, err error) {
	p, err := q.ProfileByUser(ctx, u.ID)
	has := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return out, "", err
	}
	out = linkOfficerDTO{ID: u.ID, Name: u.Name, Title: u.Title, Subteams: []string{}, Emails: shownEmails(u, has, true)}
	if !has {
		return out, "", nil
	}
	if out.Title == nil {
		out.Title = p.Title
	}
	people, err := loadPeople(ctx, q)
	if err != nil {
		return out, "", err
	}
	for _, t := range people.teams(p.SubteamIDs) {
		out.Subteams = append(out.Subteams, t.Name)
	}
	return out, deref(p.PreferredName), nil
}

// written are the addresses that aren't empty, as they were written.
func written(emails ...*string) []string {
	out := []string{}
	for _, e := range emails {
		if v := strings.TrimSpace(deref(e)); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (c *Ctx) officerLinkDTO(ctx context.Context, q *store.Queries, l *store.OfficerLink) (*officerLinkDTO, error) {
	out := &officerLinkDTO{MemberID: l.MemberID, At: isoMs(l.At), Paused: l.Paused, PausedAt: isoPtr(l.PausedAt), Revision: l.Revision}
	if l.By == nil {
		return out, nil
	}
	by, err := q.UserByID(ctx, *l.By)
	if err != nil {
		return nil, err
	}
	who := userSummary(by)
	out.By = &who
	return out, nil
}

type linkedPersonDTO struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	JoinDate string `json:"joinDate"`
}

func linkedPerson(p cloudflare.Person) linkedPersonDTO {
	return linkedPersonDTO{ID: p.ID, Name: memberName(p), JoinDate: p.JoinDate}
}

// officerLinkCurrent is the link an account has, whatever its state and whether or not a new one
// would be allowed, so that whoever may end it always can.
func (c *Ctx) officerLinkCurrent() error {
	if err := c.linkAccess(c.S.db.Read()); err != nil {
		return err
	}
	var user string
	if err := c.query(func(r *validate.Reader) {
		user = r.Str("userId", validate.S{Req: true, Min: 1, Max: 64}).V
	}); err != nil {
		return err
	}
	var out struct {
		Link *officerLinkDTO `json:"link"`
		// Member is the one with the link's ID now; null when nobody in the directory has it.
		Member       *linkedPersonDTO `json:"member"`
		HostedEvents int              `json:"hostedEvents"`
	}
	ctx := c.Context()
	if err := c.S.db.ReadTx(ctx, func(q *store.Queries) error {
		if err := c.linkAccess(q); err != nil {
			return err
		}
		if _, err := c.linkAccount(ctx, q, user); err != nil {
			return err
		}
		link, err := q.OfficerLink(ctx, user)
		if err != nil || link == nil {
			return err
		}
		if out.Link, err = c.officerLinkDTO(ctx, q, link); err != nil {
			return err
		}
		m, err := q.Member(ctx, link.MemberID)
		if err == nil {
			who := linkedPerson(m)
			out.Member = &who
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		out.HostedEvents, err = q.HostedEvents(ctx, user)
		return err
	}); err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, out)
	return nil
}

func (c *Ctx) officerLinkPreview() error {
	if err := c.linkAccess(c.S.db.Read()); err != nil {
		return err
	}
	var user, member string
	if err := c.query(func(r *validate.Reader) {
		user = r.Str("userId", validate.S{Req: true, Min: 1, Max: 64}).V
		member = r.Str("memberId", validate.S{Req: true, Min: 1, Max: 500}).V
	}); err != nil {
		return err
	}
	var out linkPreviewDTO
	if err := c.S.db.ReadTx(c.Context(), func(q *store.Queries) (err error) {
		if err := c.linkAccess(q); err != nil {
			return err
		}
		out, err = c.linkPreview(c.Context(), q, user, member)
		return err
	}); err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, out)
	return nil
}

// officerLink links an account to a member as the officer saw both. Everything they saw is looked
// at again in the transaction that writes the link.
func (c *Ctx) officerLink() error {
	if err := c.linkAccess(c.S.db.Read()); err != nil {
		return err
	}
	var user, member, seen string
	if err := c.jsonBody(func(r *validate.Reader) {
		user = r.Str("userId", validate.S{Req: true, Min: 1, Max: 64}).V
		member = r.Str("memberId", validate.S{Req: true, Min: 1, Max: 500}).V
		seen = r.Str("fingerprint", validate.S{Req: true, Min: 1, Max: 64}).V
	}); err != nil {
		return err
	}
	ctx := c.Context()
	var revision string
	if err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if err := c.linkAccess(w); err != nil {
			return err
		}
		now, err := c.linkPreview(ctx, w, user, member)
		if err != nil {
			return err
		}
		if now.Fingerprint != seen {
			return conflict("The officer or the member changed since you saw them. Look at both again.")
		}
		if now.Link != nil { // linking again ends the paused link
			if err := c.auditLink(ctx, w, "member.officer_unlinked", now.Link.MemberID, user); err != nil {
				return err
			}
		}
		if revision, err = w.SaveOfficerLink(ctx, user, member, &c.User.ID, c.S.nowMs()); err != nil {
			return err
		}
		return c.auditLink(ctx, w, "member.officer_linked", member, user)
	}); err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"revision": revision})
	return nil
}

// officerUnlink ends a link, paused or not, if it is still the one the officer saw.
func (c *Ctx) officerUnlink() error {
	if err := c.linkAccess(c.S.db.Read()); err != nil {
		return err
	}
	var user, revision string
	if err := c.jsonBody(func(r *validate.Reader) {
		user = r.Str("userId", validate.S{Req: true, Min: 1, Max: 64}).V
		revision = r.Str("revision", validate.S{Req: true, Min: 1, Max: 64}).V
	}); err != nil {
		return err
	}
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if err := c.linkAccess(w); err != nil {
			return err
		}
		if _, err := c.linkAccount(ctx, w, user); err != nil {
			return err
		}
		link, err := w.OfficerLink(ctx, user)
		if err != nil {
			return err
		}
		if link == nil {
			return store.ErrOutdated
		}
		if err := c.mergeSettledIn(w, link.MemberID); err != nil {
			return err
		}
		if err := w.DeleteOfficerLink(ctx, user, revision); err != nil {
			return err
		}
		return c.auditLink(ctx, w, "member.officer_unlinked", link.MemberID, user)
	})
	if errors.Is(err, store.ErrOutdated) {
		return conflict("This link was changed or ended since you saw it. Look at it again.")
	}
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

// auditLink files the entry under the member, so Delete blanks it with their other ones. IDs only:
// the log can't be rewritten.
func (c *Ctx) auditLink(ctx context.Context, w *store.Queries, action, memberID, userID string) error {
	return c.audit(ctx, w, action, "member", memberID, nil, map[string]any{"accountId": userID})
}
