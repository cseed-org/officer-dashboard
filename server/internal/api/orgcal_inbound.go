package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// Invitations someone else sends the org account (design §7.4). They land on the org
// account's own calendar ("primary"), which the loop reads like the four org calendars and
// imports as External meetings with origin "inbound". The organizer owns them: the
// dashboard files them under Internal or External, shows who's going, and can add officers
// when the organizer lets guests invite others. It never edits or deletes them in Google.
const orgInbox = "primary"

// orgPullInbox imports changes on the org account's own calendar.
func (s *Server) orgPullInbox(ctx context.Context, client orgcal.Client, token string) error {
	q := s.db.Read()
	syncToken, err := q.OrgInboxSyncToken(ctx)
	if err != nil {
		return err
	}
	remote, next, err := client.Events(ctx, token, orgInbox, syncToken)
	if orgcal.IsStatus(err, 410) {
		syncToken = ""
		remote, next, err = client.Events(ctx, token, orgInbox, "")
	}
	if err != nil {
		return err
	}
	people, err := q.OfficerEmailIndex(ctx)
	if err != nil {
		return err
	}
	account := ""
	if a, err := q.OrgGoogleAccount(ctx); err == nil {
		account = strings.ToLower(a.Email)
	}
	full := syncToken == ""
	return s.db.Write(ctx, func(q *store.Queries) error {
		if full {
			if err := q.ClearOrgInboundOverrides(ctx); err != nil {
				return err
			}
		}
		seen := []string{}
		var instances []orgcal.Event
		for _, g := range remote {
			if g.RecurringEventID != "" {
				instances = append(instances, g) // after the series themselves, below
				continue
			}
			e, err := q.OrgEventByInbound(ctx, g.ID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if err != nil {
				e = nil
			}
			if g.Status == "cancelled" || !orgInvitedHere(g, account) {
				// Cancelled, the org account was taken off the guest list, or it is the org's
				// own entry (never imported).
				if e != nil && e.DeletedAt == nil {
					now := s.nowMs()
					e.DeletedAt, e.UpdatedAt = &now, now
					if err := q.SaveOrgEvent(ctx, *e, false); err != nil {
						return err
					}
					// A guest add still waiting has no meeting to go to. Left queued, it would also
					// make this import skip the invitation if the organizer restores it.
					if err := q.DropOrgJob(ctx, e.ID); err != nil {
						return err
					}
				}
				continue
			}
			seen = append(seen, g.ID)
			if e != nil {
				if e.GoogleETag != nil && *e.GoogleETag == g.ETag && e.DeletedAt == nil {
					continue
				}
				pending, err := q.OrgEventPending(ctx, e.ID)
				if err != nil {
					return err
				}
				if pending {
					next = syncToken // a guest add waits: read this change again after it
					continue
				}
			} else {
				e = &store.OrgEvent{ID: auth.UUID(), CalendarKey: "external", SourceKind: "manual", Origin: "inbound", InboundGoogleID: &g.ID, CreatedAt: s.nowMs()}
			}
			if !orgFillInbound(e, g, people, account) {
				continue
			}
			e.UpdatedAt = s.nowMs()
			if err := q.SaveOrgEvent(ctx, *e, false); err != nil {
				return err
			}
		}
		for _, g := range instances {
			master, err := q.OrgEventByInbound(ctx, g.RecurringEventID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if g.OriginalStartTime == nil {
				continue
			}
			raw, _ := json.Marshal(g)
			original := g.OriginalStartTime.DateTime
			if original == "" {
				original = g.OriginalStartTime.Date
			}
			if err := q.SaveOrgOverride(ctx, master.CalendarKey, store.OrgRemoteOverride{ID: g.ID, MasterID: g.RecurringEventID, OriginalStart: original, Payload: string(raw)}); err != nil {
				return err
			}
		}
		if full {
			if err := q.OrgInboxFullResync(ctx, seen, s.nowMs()); err != nil {
				return err
			}
		}
		return q.SetOrgInboxState(ctx, next, s.nowMs())
	})
}

// orgInvitedHere: an ordinary event someone else organizes, with the org account a guest.
func orgInvitedHere(g orgcal.Event, account string) bool {
	if g.EventType != "" && g.EventType != "default" {
		return false
	}
	if g.Organizer == nil || g.Organizer.Self || strings.EqualFold(g.Organizer.Email, account) {
		return false
	}
	for _, a := range g.Attendees {
		if a.Self || (account != "" && strings.EqualFold(a.Email, account)) {
			return true
		}
	}
	return false
}

// orgFillInbound copies the organizer's event onto the row: the organizer is the source of
// truth for every field. Officers among the guests (by any address they are known by)
// become user invitees, so the meeting is theirs in "My meetings"; everyone else an email.
func orgFillInbound(e *store.OrgEvent, g orgcal.Event, people map[string]store.OfficerRef, account string) bool {
	e.Title, e.Description, e.Location = g.Summary, g.Description, g.Location
	if e.Title == "" {
		e.Title = "(No title)"
	}
	e.DeletedAt = nil
	e.GoogleETag = &g.ETag
	e.SendInvites = false
	e.OrganizerEmail = nil
	if g.Organizer != nil && g.Organizer.Email != "" {
		email := strings.ToLower(g.Organizer.Email)
		e.OrganizerEmail = &email
	}
	e.GuestsCanInvite = g.GuestsCanInviteOthers == nil || *g.GuestsCanInviteOthers
	e.StartsAt, e.EndsAt, e.TentativeFrom, e.TentativeTo = nil, nil, nil, nil
	e.AllDay = g.Start.Date != ""
	if e.AllDay {
		e.StartsAt, e.EndsAt = &g.Start.Date, &g.End.Date
	} else {
		e.StartsAt, e.EndsAt = &g.Start.DateTime, &g.End.DateTime
	}
	if *e.StartsAt == "" || *e.EndsAt == "" {
		return false
	}
	e.Recurrence, e.RRule = g.Recurrence, nil
	for _, rule := range g.Recurrence {
		if strings.HasPrefix(rule, "RRULE:") {
			rule := rule
			e.RRule = &rule
			break
		}
	}
	e.TimeZone = g.Start.TimeZone
	if e.TimeZone == "" {
		e.TimeZone = "America/Los_Angeles"
	}
	e.Reminders = []store.OrgReminder{}
	e.Invitees = []store.OrgInvitee{}
	added := map[string]bool{}
	for _, a := range g.Attendees {
		email := strings.ToLower(strings.TrimSpace(a.Email))
		if email == "" || a.Self || email == account || a.Resource {
			continue
		}
		v := store.OrgInvitee{Kind: "email", Ref: email}
		if p, ok := people[email]; ok && p.Active {
			v = store.OrgInvitee{Kind: "user", Ref: p.UserID}
		}
		if !added[v.Kind+":"+v.Ref] {
			added[v.Kind+":"+v.Ref] = true
			e.Invitees = append(e.Invitees, v)
		}
	}
	e.AttendeeStatus = orgAttendeeStatus(g.Attendees)
	return true
}

// orgInboundAnswers is status with each officer's answer under the address the dashboard shows
// them by, when the organizer invited another of their addresses.
func orgInboundAnswers(status map[string]string, people []store.OrgAttendee, index map[string]store.OfficerRef) map[string]string {
	out := maps.Clone(status)
	for _, p := range people {
		if have := status[p.Email]; p.UserID == nil || have != "" && have != "needsAction" {
			continue
		}
		for address, answer := range status {
			// The first by name when two of their addresses answered, so it never flickers.
			if have := out[p.Email]; index[address].UserID == *p.UserID && answer != "needsAction" && (have == "" || have == "needsAction" || answer < have) {
				out[p.Email] = answer
			}
		}
	}
	return out
}

// orgPushInbound adds the officers someone added on the dashboard to the organizer's event
// (a guest adding people, which the organizer allows). The organizer's own guests are never
// removed, and people they already invited are not sent again. When Google refuses (the
// organizer turned "guests can invite" off), the row says so and goes back to the organizer's
// list.
func (s *Server) orgPushInbound(ctx context.Context, client orgcal.Client, token string, e store.OrgEvent) error {
	if e.DeletedAt != nil || e.InboundGoogleID == nil {
		return nil
	}
	people, err := s.db.Read().OrgInviteePeople(ctx, e.ID)
	if err != nil {
		return err
	}
	want := make([]string, len(people))
	for i, p := range people {
		want[i] = p.Email
	}
	if want, err = s.inboundAddresses(ctx, want); err != nil {
		return err
	}
	index, err := s.db.Read().OfficerEmailIndex(ctx)
	if err != nil {
		return err
	}
	// Only newly added people are sent. A guest is known by address and, for an officer, by
	// user, since the organizer may have invited them at another of their addresses.
	known := func(have map[string]bool, email string) {
		email = strings.ToLower(strings.TrimSpace(email))
		have[email] = true
		if o, ok := index[email]; ok {
			have[o.UserID] = true
		}
	}
	for attempt := 0; ; attempt++ {
		g, err := client.Get(ctx, token, orgInbox, *e.InboundGoogleID)
		if orgcal.IsStatus(err, 404) || orgcal.IsStatus(err, 410) {
			return nil // gone: the next read of the calendar removes the row
		}
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for email := range e.AttendeeStatus { // the organizer's guests at the last import
			known(have, email)
		}
		for _, a := range g.Attendees {
			known(have, a.Email)
		}
		attendees := append([]orgcal.Attendee{}, g.Attendees...)
		for i, email := range want {
			if email == "" || have[email] || (people[i].UserID != nil && have[*people[i].UserID]) {
				continue
			}
			known(have, email)
			attendees = append(attendees, orgcal.Attendee{Email: email, ResponseStatus: "needsAction"})
		}
		if len(attendees) == len(g.Attendees) {
			return nil
		}
		if len(attendees) > orgMaxAttendees {
			return errTooManyGuests
		}
		_, err = client.PatchAttendees(ctx, token, orgInbox, g.ID, g.ETag, attendees, orgcal.SendAll)
		if orgcal.IsStatus(err, 412) && attempt == 0 {
			continue // someone answered in between: read again
		}
		if orgcal.IsStatus(err, 403) && !quotaError(err) { // usage limits are 403 too: those retry
			account := ""
			if a, err := s.db.Read().OrgGoogleAccount(ctx); err == nil {
				account = strings.ToLower(a.Email)
			}
			return s.db.Write(ctx, func(q *store.Queries) error {
				cur, err := q.OrgEvent(ctx, e.ID)
				if err != nil {
					return err
				}
				orgFillInbound(cur, g, index, account) // back to the organizer's guest list
				cur.GuestsCanInvite = false
				if err := q.SaveOrgEvent(ctx, *cur, false); err != nil {
					return err
				}
				if err := q.DropOrgJob(ctx, e.ID); err != nil { // the add is refused, not retried
					return err
				}
				s.log.Warn("org calendar: the organizer doesn't let guests add people; the added guests were not sent", "event", e.ID)
				return nil
			})
		}
		return err
	}
}

// orgInboundWrite applies a PATCH to an imported invitation: it can be filed under Internal
// or External (on the dashboard only) and officers can be added. The rest is the
// organizer's.
func (c *Ctx) orgInboundWrite(ctx context.Context, q *store.Queries, e *store.OrgEvent, fields map[string]json.RawMessage) (enqueue bool, err error) {
	for k := range fields {
		if k != "calendarKey" && k != "invitees" {
			return false, forbidden("This invitation belongs to its organizer: here you can file it under Internal or External and add officers")
		}
	}
	if raw := fields["calendarKey"]; raw != nil {
		var key string
		if json.Unmarshal(raw, &key) != nil {
			return false, badRequest("Invalid field type")
		}
		if key != "internal" && key != "external" {
			return false, forbidden("An invitation can be filed under Internal or External Meetings only")
		}
		if key != e.CalendarKey {
			e.CalendarKey = key
			if err := q.MoveOrgInboundOverrides(ctx, *e.InboundGoogleID, key); err != nil {
				return false, err
			}
		}
	}
	if raw := fields["invitees"]; raw != nil {
		var list []store.OrgInvitee
		if json.Unmarshal(raw, &list) != nil {
			return false, badRequest("Invalid field type")
		}
		if err := validateOrgInvitees(list); err != nil {
			return false, err
		}
		key := func(v store.OrgInvitee) string { return v.Kind + ":" + strings.ToLower(v.Ref) }
		next := map[string]bool{}
		for _, v := range list {
			next[key(v)] = true
		}
		for _, v := range e.Invitees {
			if !next[key(v)] {
				return false, badRequest("Only the organizer can remove guests from this invitation")
			}
		}
		if len(next) > len(e.Invitees) {
			if !e.GuestsCanInvite {
				return false, fail(409, "conflict", "The organizer doesn't let guests add people")
			}
			enqueue = true
		}
		e.Invitees = list
	}
	return enqueue, nil
}

// inboundAddresses swaps a CSEED calendar officer's dashboard-only address for their email:
// copies are of club meetings only, so someone else's meeting invites the email. An
// officer who is gone, or has no email, is left out ("").
func (s *Server) inboundAddresses(ctx context.Context, want []string) ([]string, error) {
	for i, email := range want {
		if personalGuest.Attends(email) {
			continue
		}
		want[i] = ""
		pc, err := s.db.Read().OfficerCalendar(ctx, strings.TrimSuffix(email, store.OfficerCopyDomain))
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if pc.Email != nil {
			want[i] = *pc.Email
		}
	}
	return want, nil
}
