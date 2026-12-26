package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"officerdashboard/internal/auth"
)

// Whose a visit was before a member merge. The merge joined two rows of one event and may have made
// a guest the member, and since then guests may have checked in, changed their address or signed up.

// savedVisit is a guest row from before the merge (guestRow.snapshot).
type savedVisit struct {
	savedRegistration
	ID, EventID, Match   string
	MemberID, AttendeeID *string
	BatchID, Source      *string
	CreatedAt            int64
	Registrations        []savedRegistration
	FormerEmails         []string
	Apart                bool
}

type savedRegistration struct {
	Email       string
	LumaGuestID *string
}

func (v *savedVisit) all() []savedRegistration {
	if len(v.Registrations) > 0 {
		return v.Registrations
	}
	return []savedRegistration{v.savedRegistration}
}

// visitOwner is a member or a guest, by ID.
type visitOwner struct{ member, attendee string }

func (v *savedVisit) owner() visitOwner { return visitOwner{deref(v.MemberID), deref(v.AttendeeID)} }

// visits gives every registration that the kept member has now to whose it was, as it is now: a
// check-in since goes along. One that is new goes by its address, and so does one that could be
// either's, or else it stays; that one is listed.
func (b *mergeBack) visits(ctx context.Context) error {
	saved, err := b.savedVisits()
	if err != nil {
		return err
	}
	guests, err := b.guests(ctx, saved)
	if err != nil {
		return err
	}
	addresses, err := b.MemberMatches(ctx)
	if err != nil {
		return err
	}
	rows, err := b.guestRows(ctx, `member_id = ?`, b.Kept.ID)
	if err != nil {
		return err
	}
	seen, returned := map[*savedVisit]bool{}, map[string][]string{}
	for _, g := range rows {
		was := saved[g.EventID]
		groups, order, moved, err := b.share(ctx, g, couldBe(g, was, seen), guests, addresses)
		if err != nil {
			return err
		}
		from := map[visitOwner]*savedVisit{}
		for _, to := range order {
			for _, id := range []string{to.attendee, moved[to.attendee]} {
				i := slices.IndexFunc(was, func(v *savedVisit) bool {
					return deref(v.MemberID) == to.member && guests[deref(v.AttendeeID)] == id && (id != "" || to.attendee == "")
				})
				if i >= 0 {
					from[to] = was[i]
					break
				}
			}
		}
		// Whoever this row was comes last, and keeps it if the kept member has nothing in it.
		slices.SortStableFunc(order, func(x, y visitOwner) int {
			return map[bool]int{true: 1}[from[x] != nil && from[x].ID == g.ID] - map[bool]int{true: 1}[from[y] != nil && from[y].ID == g.ID]
		})
		for _, to := range order {
			if to.attendee != "" {
				id := cmp.Or(moved[to.attendee], to.attendee)
				returned[id] = append(returned[id], g.EventID)
			}
			if err := b.giveBack(ctx, g, groups[to], to, from[to], addresses); err != nil {
				return err
			}
		}
	}
	// Moved to somebody else since, or gone.
	for _, list := range saved {
		for _, v := range list {
			if !seen[v] && deref(v.MemberID) == b.Extra.ID {
				b.stay("guests", v.ID, false)
			}
		}
	}
	if err := b.dropUnseenAttendees(ctx, slices.Collect(maps.Values(guests))); err != nil {
		return err
	}
	return b.closeEntries(ctx, guests, returned)
}

// share is which addresses of a row go to whom, but for what stays with the kept member. A guest's
// visit whose address was changed since goes to the guest of that address, as in an import; moved
// has the guest it was by the one it goes to.
func (b *mergeBack) share(ctx context.Context, g *guestRow, could []map[visitOwner]bool, guests map[string]string, addresses map[string]MemberMatch) (groups map[visitOwner][]string, order []visitOwner, moved map[string]string, err error) {
	groups, moved = map[visitOwner][]string{}, map[string]string{}
	for i, r := range g.all() {
		address := addresses[Fold(r.Email)].PersonID
		to, clear := b.whose(could[i], address)
		if to.attendee != "" {
			to.attendee = guests[to.attendee]
			clear = to.attendee != ""
		}
		if clear && to.attendee != "" {
			was, err := b.Attendee(ctx, to.attendee)
			if err != nil {
				return nil, nil, nil, err
			}
			if was.Email != r.Email {
				a, _, err := b.attendeeFor(ctx, r.Email, r.Name, was.FirstSeenAt, b.Now)
				if err != nil {
					return nil, nil, nil, err
				}
				moved[a.ID], to.attendee = was.ID, a.ID
			}
		}
		if !clear {
			// The next sync would give it to whoever has the address.
			toExtra := address == b.Extra.ID
			b.stays = append(b.stays, MergeStay{"guests", g.ID + "/" + r.Email, true, toExtra})
			to = visitOwner{member: map[bool]string{true: b.Extra.ID, false: b.Kept.ID}[toExtra]}
		}
		if to.member == b.Kept.ID {
			continue
		}
		if groups[to] == nil {
			order = append(order, to)
		}
		groups[to] = append(groups[to], r.Email)
	}
	return groups, order, moved, nil
}

// closeEntries says in the log that guests are back whom the merge made the member, or have visits
// back, as UndoMerge does, so that the member's profile doesn't offer it a second time.
func (b *mergeBack) closeEntries(ctx context.Context, guests map[string]string, returned map[string][]string) error {
	s, _, err := b.Moved.Section("attendees")
	if err != nil {
		return err
	}
	for _, was := range slices.Sorted(maps.Keys(guests)) {
		events := append([]string{}, returned[guests[was]]...)
		if len(events) == 0 {
			// One who only hosts an event has no visit.
			if isNull(s.Original[was]) || !isNull(s.Intended[was]) {
				continue
			}
			if _, err := b.Attendee(ctx, guests[was]); errors.Is(err, ErrNotFound) {
				continue
			} else if err != nil {
				return err
			}
		}
		entries, err := b.texts(ctx, `SELECT a.id FROM audit_log a WHERE a.entity_type='attendee' AND a.entity_id=?1 AND a.action='attendee.merged' AND json_extract(a.after_json,'$.memberId')=?2
		 AND NOT EXISTS (SELECT 1 FROM audit_log u WHERE u.entity_type='attendee' AND u.entity_id=?1 AND u.action='attendee.unmerged' AND json_extract(u.before_json,'$.mergeId')=a.id)
		 ORDER BY a.created_at DESC, a.rowid DESC LIMIT 1`, was, b.Kept.ID)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := b.auditAs(ctx, AuditEntry{ActorUserID: b.By, CreatedAt: Ms(b.Now)}, "attendee.unmerged", "attendee", was,
				map[string]any{"memberId": b.Kept.ID, "mergeId": entry}, map[string]any{"attendeeId": guests[was], "memberId": nil, "eventIds": events}); err != nil {
				return err
			}
		}
	}
	return nil
}

// savedVisits are the rows from before the merge, by event.
func (b *mergeBack) savedVisits() (map[string][]*savedVisit, error) {
	s, _, err := b.Moved.Section("guests")
	if err != nil {
		return nil, err
	}
	out := map[string][]*savedVisit{}
	for _, raw := range s.Original {
		if isNull(raw) {
			continue
		}
		v := &savedVisit{}
		if err := json.Unmarshal(raw, v); err != nil {
			return nil, err
		}
		out[v.EventID] = append(out[v.EventID], v)
	}
	return out, nil
}

// guests brings back the guests that the merge made the member, and returns their IDs now by their
// IDs then: a guest with the address may be there already. One the merge took only in part still is.
func (b *mergeBack) guests(ctx context.Context, saved map[string][]*savedVisit) (map[string]string, error) {
	s, _, err := b.Moved.Section("attendees")
	if err != nil {
		return nil, err
	}
	out := map[string]string{"": ""}
	for id, raw := range s.Original {
		if isNull(raw) || !isNull(s.Intended[id]) {
			continue
		}
		was := attendee{ID: id}
		if err := json.Unmarshal(raw, &was); err != nil {
			return nil, err
		}
		a, err := b.returnAttendee(ctx, was)
		if err != nil {
			return nil, err
		}
		out[id] = a.ID
	}
	for _, list := range saved {
		for _, v := range list {
			id := deref(v.AttendeeID)
			if _, known := out[id]; known {
				continue
			}
			if _, err := b.Attendee(ctx, id); err == nil {
				out[id] = id
			} else if !errors.Is(err, ErrNotFound) {
				return nil, err
			}
		}
	}
	return out, nil
}

// couldBe finds, for each registration of a row, whose it can have been: by its Luma guest ID and by
// its address, which can disagree. A saved registration that is gone, and whose address the row
// remembers, may have become any of them.
func couldBe(g *guestRow, was []*savedVisit, seen map[*savedVisit]bool) []map[visitOwner]bool {
	regs := g.all()
	out := make([]map[visitOwner]bool, len(regs))
	for i := range out {
		out[i] = map[visitOwner]bool{}
	}
	for _, v := range was {
		for _, old := range v.all() {
			found := false
			for i, r := range regs {
				if r.Email == old.Email || r.GuestID != nil && old.LumaGuestID != nil && *r.GuestID == *old.LumaGuestID {
					out[i][v.owner()], found = true, true
				}
			}
			if !found && slices.Contains(g.former, old.Email) {
				for i := range regs {
					out[i][v.owner()] = true
				}
				found = true
			}
			seen[v] = seen[v] || found
		}
	}
	return out
}

// whose decides between who can have had a registration and which member has its address after the
// undo (""), and says when that isn't clear.
func (b *mergeBack) whose(could map[visitOwner]bool, address string) (to visitOwner, clear bool) {
	ours := address == b.Kept.ID || address == b.Extra.ID
	switch len(could) {
	case 0:
		if ours {
			return visitOwner{member: address}, true
		}
		return visitOwner{member: b.Kept.ID}, address != ""
	case 1:
		for to = range could {
		}
		if ours && to.attendee != "" {
			return visitOwner{member: address}, true
		}
		return to, !ours || to.member == address
	}
	return to, false
}

// giveBack takes these addresses' registrations out of the kept member's row. from is the row they
// were in before the merge, nil when they are new.
func (b *mergeBack) giveBack(ctx context.Context, g *guestRow, emails []string, to visitOwner, from *savedVisit, addresses map[string]MemberMatch) error {
	back := &guestRow{ID: g.ID, EventID: g.EventID, Match: "none", BatchID: g.BatchID, Source: g.Source, CreatedAt: g.CreatedAt}
	if from != nil {
		back.Match = from.Match
		// The address that led the row leads it again.
		lead := func(x, y string) int {
			return map[bool]int{true: 1}[y == from.Email] - map[bool]int{true: 1}[x == from.Email]
		}
		slices.SortStableFunc(emails, lead)
		slices.SortStableFunc(g.parts, func(x, y *registration) int { return lead(x.Email, y.Email) })
	}
	if to.member != "" {
		back.MemberID = &to.member
		if o := addresses[Fold(emails[0])]; o.PersonID == to.member {
			back.Match = o.Via
		}
	} else {
		back.AttendeeID = &to.attendee
	}
	if len(emails) == len(g.all()) {
		g.combine()
		g.MemberID, g.AttendeeID, g.Match = back.MemberID, back.AttendeeID, back.Match
		if err := b.saveGuestRow(ctx, g); err != nil {
			return err
		}
	} else {
		var regs []*registration
		for _, e := range emails {
			r := *g.byEmail(e)
			regs = append(regs, &r)
		}
		back.ID, back.registration = auth.UUID(), *regs[0]
		if len(regs) > 1 {
			back.add(regs[1:]...)
		}
		if err := b.asBefore(ctx, g, back, from); err != nil {
			return err
		}
		for _, e := range emails {
			g.take(e)
		}
		if o := addresses[Fold(g.Email)]; o.PersonID == b.Kept.ID {
			g.Match = o.Via
		}
		if err := b.saveGuestRow(ctx, g); err != nil {
			return err
		}
		if err := b.insertGuestRow(ctx, back); err != nil {
			return err
		}
	}
	if from == nil || !from.Apart || to.attendee == "" {
		return nil
	}
	return b.Exec(ctx, `INSERT OR IGNORE INTO guests_apart(guest_row_id) VALUES(?)`, back.ID)
}

// asBefore gives a row that is split off what it had of its own before the merge: its ID if that is
// free, where it came from, and the older addresses that say whose a survey answer is.
func (b *mergeBack) asBefore(ctx context.Context, g, back *guestRow, from *savedVisit) error {
	if from == nil {
		return nil
	}
	back.Source, back.CreatedAt = from.Source, from.CreatedAt
	var taken bool
	if err := b.q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM event_guests WHERE id=?), (SELECT id FROM import_batches WHERE id=?)`, from.ID, from.BatchID).Scan(&taken, &back.BatchID); err != nil {
		return err
	}
	if !taken {
		back.ID = from.ID
	}
	old := slices.Clone(from.FormerEmails)
	for _, r := range from.all() {
		old = append(old, r.Email)
	}
	for _, e := range g.former {
		if slices.Contains(old, e) {
			back.remember(e)
		}
	}
	g.former = slices.DeleteFunc(g.former, func(e string) bool { return slices.Contains(old, e) })
	return nil
}
