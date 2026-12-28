package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/store"
)

// One person's page (/members/{id}): a member, a removed member while their name is known, or an
// attendee. Every officer sees the same page, except what the directory keeps from them too:
// removed members (canSeeRemoved) and the potential alum mark (Admin).

const (
	personMember   = "member"
	personRemoved  = "removed"
	personAttendee = "attendee"
)

// PersonProfileDTO is GET /api/people/{id}.
type PersonProfileDTO struct {
	ID     string             `json:"id"` // the member's, when the link was to an attendee who became one
	Kind   string             `json:"kind"`
	Name   string             `json:"name"`
	Member *cloudflare.Person `json:"member"`
	// JoinedTerm is the term of the join date, like "Spring 2026".
	JoinedTerm *string `json:"joinedTerm"`
	// FirstSeenAt is an attendee's first event or registration, whichever came first.
	FirstSeenAt   *string            `json:"firstSeenAt"`
	Removal       *MemberRemovalDTO  `json:"removal"`
	Past          *PastRemovalDTO    `json:"past"`
	PotentialAlum *MemberAlumDTO     `json:"potentialAlum"`
	Accounts      []MemberAccountDTO `json:"accounts"`
	Officers      []PersonOfficerDTO `json:"officers"`
	OffOfficers   []PersonOfficerDTO `json:"offOfficers"`
	Figures       PersonFiguresDTO   `json:"figures"`
	Emails        []PersonEmailDTO   `json:"emails"`
	// Discord are the member's Discord accounts, null for anybody who isn't a member now.
	Discord []PersonDiscordDTO `json:"discord"`
	Events  []PersonEventDTO   `json:"events"`
	Merges  []PersonMergeDTO   `json:"merges"`
	// Merging: this officer may merge the member with another one. Merge is one that can still be
	// undone or isn't settled, for them only.
	Merging bool            `json:"merging"`
	Merge   *memberMergeDTO `json:"merge"`
}

type PersonOfficerDTO struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Title   *string `json:"title"`
	IsOwner bool    `json:"isOwner"`
	// Match is how the account is this member's, for those who may link and unlink.
	Match *officerMatchDTO `json:"match"`
}

// PersonFiguresDTO leaves out cancelled events. RSVP and Hosted have upcoming ones too.
type PersonFiguresDTO struct {
	RSVP     int `json:"rsvp"`
	Attended int `json:"attended"`
	Hosted   int `json:"hosted"`
	// Rate counts as Home does: check-ins over registrations, at events that have started.
	Rate PersonRateDTO `json:"rate"`
}

type PersonRateDTO struct {
	Attended int `json:"attended"`
	Of       int `json:"of"`
}

// PersonEmailDTO is one address and where it came from: uw, cs or personal (the member record),
// confirmed (an officer said a guest is them), luma (an event registration).
type PersonEmailDTO struct {
	Email       string  `json:"email"`
	Source      string  `json:"source"`
	ConfirmedBy *string `json:"confirmedBy"`
	ConfirmedAt *string `json:"confirmedAt"`
}

// PersonDiscordDTO is a Discord account that the membership site's bot has linked to the member.
type PersonDiscordDTO struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

type PersonEventDTO struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	StartsAt      string  `json:"startsAt"`
	Location      *string `json:"location"`
	Term          string  `json:"term"`
	Cancelled     bool    `json:"cancelled"`
	Upcoming      bool    `json:"upcoming"`
	RSVP          bool    `json:"rsvp"`
	Attended      bool    `json:"attended"`
	Hosted        bool    `json:"hosted"`
	NoShow        bool    `json:"noShow"`
	BeforeJoining bool    `json:"beforeJoining"`
}

// PersonMergeDTO is a guest who was made part of this member. Blocked says why it can't be undone.
type PersonMergeDTO struct {
	ID      string  `json:"id"`
	Email   string  `json:"email"`
	Name    *string `json:"name"`
	By      *string `json:"by"`
	At      string  `json:"at"`
	Answer  bool    `json:"answer"`
	Events  int     `json:"events"`
	Blocked *string `json:"blocked"`
}

var mergeBlocked = map[string]string{
	store.MergeOnRecord:   "This email is on their member record, so it would be matched to them again. Take it off the record first.",
	store.MergeMemberAway: "They are removed. Undo the removal first.",
	store.MergeMovedOn:    "Its events are no longer under this member, so there is nothing to take back.",
}

func noProfile(message string) error { return fail(http.StatusNotFound, "not_found", message) }

func (c *Ctx) personProfile() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	ctx := c.Context()
	var out *PersonProfileDTO
	err := c.S.db.ReadTx(ctx, func(q *store.Queries) error {
		id := c.R.PathValue("id")
		var err error
		if out, err = c.memberProfile(ctx, q, id); !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if out, err = c.attendeeProfile(ctx, q, id); !errors.Is(err, store.ErrNotFound) {
			return err
		}
		to, err := q.MergedInto(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			to, err = q.MergedMember(ctx, id)
		}
		if err == nil {
			out, err = c.memberProfile(ctx, q, to)
		}
		return err
	})
	if errors.Is(err, store.ErrNotFound) && c.canSeeRemoved() != nil {
		// The same for every address, or it would say who was removed.
		return noProfile("This page isn't available to you.")
	}
	if errors.Is(err, store.ErrNotFound) {
		return noProfile("A person who was deleted has no profile, and a removed member has none once their name is erased.")
	}
	if err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, out)
	return nil
}

func (c *Ctx) memberProfile(ctx context.Context, q *store.Queries, id string) (*PersonProfileDTO, error) {
	t, err := c.S.loadMemberTarget(ctx, q, id)
	if errors.Is(err, store.ErrNotFound) && t.gone() {
		return c.pastProfile(ctx, q, *t.past)
	}
	if err != nil {
		return nil, err
	}
	if t.status != nil && c.canSeeRemoved() != nil {
		// As memberDetail: only the directory, so nothing once a removal is confirmed.
		t.status = nil
		if t.person, err = q.Member(ctx, id); err != nil {
			return nil, err
		}
	}
	p := t.person
	p.Demographics = nil
	out := &PersonProfileDTO{ID: p.ID, Kind: personMember, Name: memberName(p), Member: &p, OffOfficers: []PersonOfficerDTO{}, Emails: []PersonEmailDTO{}, Merges: []PersonMergeDTO{}}
	if out.Removal, out.PotentialAlum, out.Accounts, err = c.memberAdminDetail(ctx, q, t); err != nil {
		return nil, err
	}
	var kept []string
	if t.status != nil && t.status.State != store.MemberRestored {
		out.Kind = personRemoved
		kept = personEmails(p)
	}
	known := []string{}
	for _, e := range []struct {
		source string
		email  *string
	}{{"uw", p.UWEmail}, {"cs", p.CSEmail}, {"personal", p.PersonalEmail}} {
		if v := strings.TrimSpace(deref(e.email)); v != "" {
			out.Emails = append(out.Emails, PersonEmailDTO{Email: v, Source: e.source})
			known = append(known, store.Fold(v))
		}
	}
	others, err := q.MemberOtherEmails(ctx, p.ID, known)
	if err != nil {
		return nil, err
	}
	for _, o := range others {
		d := PersonEmailDTO{Email: o.Email, Source: "luma"}
		if o.ConfirmedAt != nil {
			at := isoMs(*o.ConfirmedAt)
			d.Source, d.ConfirmedAt = "confirmed", &at
			if d.ConfirmedBy, err = userName(ctx, q, o.ConfirmedBy); err != nil {
				return nil, err
			}
		}
		out.Emails = append(out.Emails, d)
	}
	if kept == nil {
		linked, err := q.MemberDiscord(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		out.Discord = []PersonDiscordDTO{}
		for _, a := range linked[p.ID] {
			out.Discord = append(out.Discord, PersonDiscordDTO{a.ID, a.Username})
		}
	}
	accounts, err := c.memberOfficerAccounts(ctx, q, p.ID, kept != nil)
	if err != nil {
		return nil, err
	}
	out.Officers = activeOfficers(accounts)
	if kept == nil {
		if err := c.officerDetails(ctx, q, p, accounts, out.Officers); err != nil {
			return nil, err
		}
		if out.OffOfficers, err = c.offOfficers(ctx, q, p, accounts); err != nil {
			return nil, err
		}
	}
	out.Merging = c.mayMerge() && out.Kind == personMember
	if out.Kind == personMember && c.canChangeMembers() == nil {
		if out.Merge, err = c.memberMergeState(ctx, q, p.ID, out.PotentialAlum != nil); err != nil {
			return nil, err
		}
	}
	merges, err := q.PersonMerges(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	for _, m := range merges {
		d := PersonMergeDTO{ID: m.ID, Email: m.Email, Name: m.Name, At: isoMs(m.At), Answer: m.Answer, Events: m.Events}
		if d.By, err = userName(ctx, q, m.By); err != nil {
			return nil, err
		}
		if why, ok := mergeBlocked[m.Blocked]; ok {
			d.Blocked = &why
		}
		out.Merges = append(out.Merges, d)
	}
	hosted := []string{}
	if kept != nil {
		for _, u := range accounts {
			hosted = append(hosted, u.ID)
		}
	}
	return out, c.personHistory(ctx, q, out, personMember, p.JoinDate, kept, hosted)
}

// pastProfile is a member whose 30 days are over: their name is left only with a potential alum
// mark, which is Admin's to see.
func (c *Ctx) pastProfile(ctx context.Context, q *store.Queries, st store.MemberStatus) (*PersonProfileDTO, error) {
	if c.canSeeRemoved() != nil || !c.has(auth.Admin) {
		return nil, store.ErrNotFound
	}
	flags, err := q.MemberFlags(ctx)
	if err != nil {
		return nil, err
	}
	f := flags[st.PersonID]
	if f.Name == nil {
		return nil, store.ErrNotFound
	}
	out := &PersonProfileDTO{ID: st.PersonID, Kind: personRemoved, Name: *f.Name, Accounts: []MemberAccountDTO{}, Officers: []PersonOfficerDTO{}, OffOfficers: []PersonOfficerDTO{}, Emails: []PersonEmailDTO{}, Merges: []PersonMergeDTO{},
		Past: &PastRemovalDTO{PersonID: st.PersonID, Name: f.Name, RemovedAt: isoMs(st.RemovedAt), UndoEndedAt: isoMs(st.UndoUntil), PotentialAlum: f.PotentialAlumAt != nil}}
	if out.PotentialAlum, err = alumDTO(ctx, q, f); err != nil {
		return nil, err
	}
	return out, c.personHistory(ctx, q, out, personMember, "", nil, nil)
}

func (c *Ctx) attendeeProfile(ctx context.Context, q *store.Queries, id string) (*PersonProfileDTO, error) {
	a, err := q.Attendee(ctx, id)
	if err != nil {
		return nil, err
	}
	seen := isoMs(a.FirstSeenAt)
	out := &PersonProfileDTO{ID: a.ID, Kind: personAttendee, Name: strings.TrimSpace(deref(a.Name)), FirstSeenAt: &seen, Accounts: []MemberAccountDTO{}, OffOfficers: []PersonOfficerDTO{},
		Emails: []PersonEmailDTO{{Email: a.Email, Source: "luma"}}, Merges: []PersonMergeDTO{}}
	if out.Name == "" {
		out.Name = a.Email
	}
	accounts, err := c.guestOfficerAccounts(ctx, q, a.Email)
	if err != nil {
		return nil, err
	}
	out.Officers = activeOfficers(accounts)
	if err := c.personHistory(ctx, q, out, personAttendee, "", nil, nil); err != nil || len(out.Events) == 0 {
		return out, err
	}
	// Without a registration time on the list, first seen is when it was imported.
	if first, err := luma.ParseInstant(out.Events[len(out.Events)-1].StartsAt); err == nil && first.UnixMilli() < a.FirstSeenAt {
		seen = isoMs(first.UnixMilli())
	}
	return out, nil
}

// personHistory fills in the timeline and the figures.
func (c *Ctx) personHistory(ctx context.Context, q *store.Queries, out *PersonProfileDTO, kind, joined string, kept, accounts []string) error {
	onRecord, err := c.cachedMemberEmails(ctx, q)
	if err != nil {
		return err
	}
	events, err := q.PersonEvents(ctx, kind, out.ID, kept, accounts, onRecord)
	if err != nil {
		return err
	}
	zone, now := c.S.clubLocation(ctx, q), c.S.now()
	if day, err := time.ParseInLocation("2006-01-02", joined[:min(len(joined), 10)], zone); err == nil {
		term := currentTerm(day)
		out.JoinedTerm = &term
	}
	out.Events = []PersonEventDTO{}
	for _, e := range events {
		at, err := luma.ParseInstant(e.StartsAt)
		if err != nil {
			continue
		}
		over := at
		if end, err := luma.ParseInstant(deref(e.EndsAt)); err == nil && end.After(at) {
			over = end
		}
		d := PersonEventDTO{ID: e.ID, Name: e.Name, StartsAt: e.StartsAt, Location: e.Location, Term: currentTerm(at.In(zone)), Cancelled: e.Status == "cancelled", Upcoming: at.After(now),
			RSVP: e.RSVP, Attended: e.Attended, Hosted: e.Hosted}
		// Someone is a no-show only where a door list was kept.
		d.NoShow = e.RSVP && !e.Attended && !e.Hosted && !d.Cancelled && e.CheckIns && over.Before(now)
		d.BeforeJoining = out.JoinedTerm != nil && at.In(zone).Format("2006-01-02") < joined[:10]
		out.Events = append(out.Events, d)
		if d.Cancelled {
			continue
		}
		f := &out.Figures
		if d.RSVP {
			f.RSVP++
		}
		if d.Attended {
			f.Attended++
		}
		if d.Hosted {
			f.Hosted++
		}
		if d.RSVP && !d.Upcoming {
			f.Rate.Of++
			if d.Attended {
				f.Rate.Attended++
			}
		}
	}
	return nil
}

// mergeUndo takes back "It's them": the guest is nobody's, or whoever's the address is by now.
func (c *Ctx) mergeUndo() error {
	if _, err := c.can(auth.EditOfficers); err != nil {
		return err
	}
	if c.Agent != "" {
		return forbidden("A person decides this in the dashboard")
	}
	ctx := c.Context()
	id := c.R.PathValue("id")
	var res store.MergeUndone
	var movedTo *string
	err := c.S.db.Write(ctx, func(w *store.Queries) (err error) {
		if _, err := c.canIn(w, auth.EditOfficers); err != nil {
			return err
		}
		if err := c.answerSettledIn(w, id); err != nil {
			return err
		}
		if res, err = w.UndoMerge(ctx, id, c.auditActor()); err != nil || res.MemberID == "" {
			return err
		}
		p, err := w.Member(ctx, res.MemberID)
		name := memberName(p)
		movedTo = &name
		return err
	})
	switch {
	case errors.Is(err, store.ErrDecided):
		return conflict("This was already undone. Reload to see where the events are now.")
	case errors.Is(err, store.ErrMergeBlocked):
		return conflict(c.whyBlocked(ctx, res.From, id))
	case errors.Is(err, store.ErrNotFound):
		return noProfile("This can't be undone any more: what it needs was erased when someone was deleted.")
	case err != nil:
		return err
	}
	person := res.AttendeeID
	if person == "" {
		person = res.MemberID
	}
	writeJSON(c.W, 200, map[string]any{"ok": true, "events": res.Events, "personId": nilIfEmpty(person), "member": movedTo})
	return nil
}

func (c *Ctx) whyBlocked(ctx context.Context, person, merge string) string {
	list, err := c.S.db.Read().PersonMerges(ctx, person)
	if i := slices.IndexFunc(list, func(m store.PersonMerge) bool { return m.ID == merge }); err == nil && i >= 0 && mergeBlocked[list[i].Blocked] != "" {
		return "Nothing was changed. " + mergeBlocked[list[i].Blocked]
	}
	return "Nothing was changed: this can't be undone now. Reload and try again."
}
