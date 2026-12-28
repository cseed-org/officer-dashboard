package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// Org calendar invites (#187, #188). The org Google account puts each invitee on the org
// event as an attendee, so the meeting reaches them as a normal Google invitation with
// Yes/No/Maybe, and their answers come back on the next pull.
//
// Titles on Google carry the calendar's prefix ("[Internal] Weekly sync"); External carries
// the neutral "[CSEED]" because people outside the club see it (Q-3). Internal, Programs and
// Events descriptions end with a generated block that lists who is coming. Neither ever
// reaches the dashboard: a pull strips both.

// orgMaxAttendees: above 200 guests Google stops passing responses on (Events resource).
const orgMaxAttendees = 200

// orgBlockMark separates the stored description from the generated block.
const orgBlockMark = "\n\n— — —\n"

// orgBlockLink starts the block's last line.
const orgBlockLink = "Open in the CSEED dashboard: "

// orgRSVPRefreshDelay collects a burst of answers into one description write.
const orgRSVPRefreshDelay = 2 * time.Minute

var errTooManyGuests = errors.New("More than 200 guests: Google stops passing on answers above 200. Invite fewer people or teams.")

// orgTitlePrefix is "[Name] " for the calendar, or "" when it has none.
func orgTitlePrefix(cals map[string]store.OrgCalendar, key string) string {
	if p := cals[key].TitlePrefix; p != "" {
		return "[" + p + "] "
	}
	return ""
}

// orgShowsRSVPs: External meetings carry no guest list in their description (Q-3).
func orgShowsRSVPs(key string) bool { return key != "external" }

// stripOrgTitle removes the calendar's own prefix once. A title someone typed with the
// same prefix keeps its own copy ("[Internal] [Internal] x" → "[Internal] x").
func stripOrgTitle(cals map[string]store.OrgCalendar, key, summary string) string {
	return strings.TrimPrefix(summary, orgTitlePrefix(cals, key))
}

// stripOrgBlock removes the generated block: everything from the last separator when what
// follows is ours (it starts with a status line or the dashboard link). A separator a person
// typed without our trailer survives.
func stripOrgBlock(desc string) string {
	i := strings.LastIndex(desc, orgBlockMark)
	rest := ""
	switch {
	case i >= 0:
		rest = desc[i+len(orgBlockMark):]
	case strings.HasPrefix(desc, orgBlockMark[2:]): // the block alone, on an empty description
		i, rest = 0, desc[len(orgBlockMark)-2:]
	default:
		return desc
	}
	for _, p := range []string{"Going (", "Maybe (", "Not going (", "No reply (", orgBlockLink} {
		if strings.HasPrefix(rest, p) {
			return desc[:i]
		}
	}
	return desc
}

// orgPersonLabel is how the block names someone: an officer's name, else the address.
func orgPersonLabel(a store.OrgAttendee) string {
	if a.Name != nil && strings.TrimSpace(*a.Name) != "" {
		return *a.Name
	}
	if !orgAttends(a.Email) { // never show the dashboard-only key
		return a.RealEmail
	}
	return a.Email
}

// orgRSVPBlock lists invitees by answer, then the dashboard link.
func orgRSVPBlock(people []store.OrgAttendee, status map[string]string, link string) string {
	groups := map[string][]string{}
	for _, p := range people {
		s := status[p.Email]
		switch s {
		case "accepted", "tentative", "declined":
		default:
			s = "needsAction"
		}
		groups[s] = append(groups[s], orgPersonLabel(p))
	}
	var b strings.Builder
	for _, g := range []struct{ key, label string }{{"accepted", "Going"}, {"tentative", "Maybe"}, {"declined", "Not going"}, {"needsAction", "No reply"}} {
		names := groups[g.key]
		if len(names) == 0 {
			continue
		}
		sort.Strings(names)
		fmt.Fprintf(&b, "%s (%d): %s\n", g.label, len(names), strings.Join(names, ", "))
	}
	b.WriteString(orgBlockLink + link)
	return b.String()
}

// orgInvitesHeld: Events send no invites while they are drafts or tentative (and cancelled
// ones are deleted), so nobody is invited to something that may not happen. The web's
// invitesHeld (web/src/lib/orgcal.ts) mirrors it to hide RSVP buttons orgRSVP would refuse.
func orgInvitesHeld(e store.OrgEvent) bool {
	return e.SourceKind == "event" && (e.StartsAt == nil || strings.HasPrefix(e.Title, "[Draft] "))
}

func (s *Server) orgEventDashboardLink(e store.OrgEvent) string {
	link := strings.TrimRight(s.cfg.AppURL, "/") + "/calendar?id=" + url.QueryEscape(e.ID)
	date := e.StartsAt
	if date == nil {
		date = e.TentativeFrom
	}
	if date != nil && len(*date) >= 7 {
		link += "&m=" + url.QueryEscape((*date)[:7])
	}
	return link
}

// orgPush is the body the dashboard wants on Google, with what decides how it is sent.
type orgPush struct {
	Body orgcal.Event
	// People are the expanded invitees (empty while invites are held).
	People []store.OrgAttendee
	// Notes is what officers read of a club event's notes, also when Body leaves them out.
	Notes string
	// Material fingerprints what guests are emailed about: the title without its prefix,
	// times, place, repeat rules, status and the guest list. Owned fingerprints everything
	// the dashboard owns except answers and the generated block (drift, roster requeue).
	Material, Owned string
}

// beforeSwaps is p with the guest list from before delivery changes (swapped: new address to
// old). An officer also invited by address keeps that one too.
func (p orgPush) beforeSwaps(e store.OrgEvent, cals map[string]store.OrgCalendar, swapped map[string]string) orgPush {
	emails := []string{}
	p.Body.Attendees = nil
	add := func(email string) {
		if email == "" || slices.Contains(emails, email) {
			return
		}
		emails = append(emails, email)
		if orgAttends(email) {
			p.Body.Attendees = append(p.Body.Attendees, orgcal.Attendee{Email: email})
		}
	}
	for _, v := range p.People {
		old, ok := swapped[v.Email]
		add(old)
		if !ok || slices.ContainsFunc(e.Invitees, func(i store.OrgInvitee) bool {
			return i.Kind == "email" && strings.EqualFold(strings.TrimSpace(i.Ref), v.Email)
		}) {
			add(v.Email)
		}
	}
	p.Material = orgMaterialHash(stripOrgTitle(cals, e.CalendarKey, p.Body.Summary), p.Body, emails)
	return p
}

// orgGoogleEvent builds the Google body for e. status holds the live answers by address;
// they go on the attendees (a PATCH replaces the list) and into the block.
func (s *Server) orgGoogleEvent(ctx context.Context, e store.OrgEvent, cals map[string]store.OrgCalendar, status map[string]string) (orgPush, error) {
	zone := e.TimeZone
	if zone == "" {
		zone = "America/Los_Angeles"
	}
	f := false
	title := e.Title
	body := orgcal.Event{Description: e.Description, Location: e.Location, Status: "confirmed", Attendees: []orgcal.Attendee{}, Recurrence: []string{}, Reminders: orgcal.Reminders{Overrides: []orgcal.Reminder{}}, GuestsCanModify: &f, GuestsCanInviteOthers: &f}
	if e.StartsAt == nil {
		title = orgTentativePrefix + title
		body.Start = orgcal.Time{Date: *e.TentativeFrom}
		d, _ := time.Parse("2006-01-02", *e.TentativeTo)
		body.End = orgcal.Time{Date: d.AddDate(0, 0, 1).Format("2006-01-02")}
	} else if e.AllDay {
		body.Start = orgcal.Time{Date: *e.StartsAt}
		body.End = orgcal.Time{Date: *e.EndsAt}
	} else {
		body.Start = orgcal.Time{DateTime: *e.StartsAt, TimeZone: zone}
		body.End = orgcal.Time{DateTime: *e.EndsAt, TimeZone: zone}
	}
	body.Summary = orgTitlePrefix(cals, e.CalendarKey) + title
	if e.RRule != nil {
		body.Recurrence = append(body.Recurrence, *e.RRule)
	}
	if len(e.Recurrence) > 0 {
		body.Recurrence = append([]string{}, e.Recurrence...)
		for i, rule := range body.Recurrence {
			if strings.HasPrefix(rule, "RRULE:") && e.RRule != nil {
				body.Recurrence[i] = *e.RRule
			}
		}
	}
	// Google requires a time zone on recurring events, all-day ones included.
	if len(body.Recurrence) > 0 && body.Start.Date != "" {
		body.Start.TimeZone, body.End.TimeZone = zone, zone
	}
	if e.SourceKind == "program" && e.SourceID != nil {
		p, err := s.db.Read().Program(ctx, *e.SourceID)
		if err != nil {
			return orgPush{}, err
		}
		for _, ex := range p.Exceptions {
			if ex.Kind == "skip" {
				t, _ := time.ParseInLocation("2006-01-02 15:04", ex.OnDate+" "+p.StartTime, orgTZ())
				body.Recurrence = append(body.Recurrence, "EXDATE;TZID=America/Los_Angeles:"+t.Format("20060102T150405"))
			}
		}
	}
	people := []store.OrgAttendee{}
	if !orgInvitesHeld(e) {
		var err error
		if people, err = s.db.Read().OrgInviteePeople(ctx, e.ID); err != nil {
			return orgPush{}, err
		}
	}
	for _, p := range people {
		if orgAttends(p.Email) { // CSEED calendar officers get copies instead
			body.Attendees = append(body.Attendees, orgcal.Attendee{Email: p.Email, ResponseStatus: status[p.Email]})
		}
	}
	notes := ""
	if e.SourceKind == "event" {
		notes = s.googleNotes(e, people)
		body.Description = notes
		if slices.ContainsFunc(people, func(p store.OrgAttendee) bool { return p.Outside }) {
			body.Description = "" // the notes are for officers only
		}
	}
	if orgShowsRSVPs(e.CalendarKey) {
		link := s.orgEventDashboardLink(e)
		block := orgRSVPBlock(people, status, link)
		if body.Description == "" {
			body.Description = strings.TrimPrefix(orgBlockMark, "\n\n") + block
		} else {
			body.Description += orgBlockMark + block
		}
	} else {
		link := s.orgEventDashboardLink(e)
		body.Description += orgBlockMark + orgBlockLink + link
	}
	for _, r := range e.Reminders {
		body.Reminders.Overrides = append(body.Reminders.Overrides, orgcal.Reminder{Method: r.Method, Minutes: r.Minutes})
	}
	return orgPush{Body: body, People: people, Notes: notes, Material: orgMaterialHash(title, body, orgPeopleEmails(people)), Owned: orgOwnedHash(body, cals, e.CalendarKey)}, nil
}

// orgInstant normalizes a Google time so the same moment hashes the same however written.
func orgInstantKey(t orgcal.Time) string {
	if t.Date != "" {
		return "d:" + t.Date
	}
	if v, err := time.Parse(time.RFC3339Nano, t.DateTime); err == nil {
		return "t:" + v.UTC().Format(time.RFC3339)
	}
	return "t:" + t.DateTime
}

func orgHash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s|", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

func orgSortedLower(in []string) string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		out = append(out, strings.ToLower(strings.TrimSpace(v)))
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func orgPeopleEmails(people []store.OrgAttendee) []string {
	emails := make([]string, 0, len(people))
	for _, p := range people {
		emails = append(emails, p.Email)
	}
	return emails
}

func orgMaterialHash(title string, b orgcal.Event, emails []string) string {
	rec := append([]string{}, b.Recurrence...)
	sort.Strings(rec)
	return orgHash(title, orgInstantKey(b.Start), orgInstantKey(b.End), b.Location, strings.Join(rec, "\n"), b.Status, orgSortedLower(emails))
}

// orgOwnedHash fingerprints a body as the dashboard owns it, whether it was built here or
// read back from Google: answers and the generated block are left out, so an RSVP alone
// never counts as a change.
func orgOwnedHash(b orgcal.Event, cals map[string]store.OrgCalendar, key string) string {
	rec := append([]string{}, b.Recurrence...)
	sort.Strings(rec)
	emails := make([]string, 0, len(b.Attendees))
	for _, a := range b.Attendees {
		if !a.Organizer && !a.Self {
			emails = append(emails, a.Email)
		}
	}
	rem := []string{}
	for _, r := range b.Reminders.Overrides {
		rem = append(rem, fmt.Sprintf("%s:%d", r.Method, r.Minutes))
	}
	sort.Strings(rem)
	status := b.Status
	if status == "" {
		status = "confirmed"
	}
	return orgHash(b.Summary, stripOrgBlock(b.Description), b.Location, orgInstantKey(b.Start), orgInstantKey(b.End), strings.Join(rec, "\n"), status, orgSortedLower(emails), strings.Join(rem, ","))
}

// orgAttendeeStatus reads Google's answers by lower-case address, leaving out the
// organizer's own entry.
func orgAttendeeStatus(attendees []orgcal.Attendee) map[string]string {
	out := map[string]string{}
	for _, a := range attendees {
		if a.ResponseStatus != "" && !a.Self {
			out[strings.ToLower(strings.TrimSpace(a.Email))] = a.ResponseStatus
		}
	}
	return out
}

func orgEmailSet(attendees []orgcal.Attendee) string {
	emails := []string{}
	for _, a := range attendees {
		if !a.Self && !a.Organizer {
			emails = append(emails, a.Email)
		}
	}
	return orgSortedLower(emails)
}

// orgSendUpdates picks how a write is announced: "all" for a new invitation
// and for a material change (time, title, place, repeat, cancellation, guests added or
// removed), "none" for the RSVP block, reminders, the description and moves. A meeting
// whose sendInvites is off never emails anyone; turning it on announces what guests weren't
// told. cur is the live Google copy (nil on insert).
func orgSendUpdates(e store.OrgEvent, want orgPush, cur *orgcal.Event) string {
	if !e.SendInvites {
		return orgcal.SendNone
	}
	if cur == nil {
		return orgcal.SendAll
	}
	if e.InviteHash == nil && e.PushedHash != nil {
		return orgcal.SendAll // on Google while sendInvites was off: never announced
	}
	if e.InviteHash == nil {
		// Pushed before invites were tracked: only a changed guest list is news.
		if orgEmailSet(cur.Attendees) != orgEmailSet(want.Body.Attendees) {
			return orgcal.SendAll
		}
		return orgcal.SendNone
	}
	if *e.InviteHash != want.Material {
		return orgcal.SendAll
	}
	return orgcal.SendNone
}

// orgPushResult is what one push left on Google.
type orgPushResult struct {
	Event  orgcal.Event
	Status map[string]string
	Owned  string
	Invite *string
}

// orgPushEvent writes one live dashboard row to Google: a pending move first, then a read
// of the live copy so the answers guests gave since the last pull are kept, then a
// conditional PATCH (or an insert). A 412 (someone answered between the read and the
// write) repeats the read once. On an unlocked calendar a guest list refresh leaves what
// changed in Google to the pull, and emails nobody.
func (s *Server) orgPushEvent(ctx context.Context, client orgcal.Client, token string, ids map[string]string, cals map[string]store.OrgCalendar, e store.OrgEvent) (orgPushResult, error) {
	calID := ids[e.CalendarKey]
	existing := ""
	if e.GoogleEventID != nil {
		existing = *e.GoogleEventID
	}
	if existing != "" && e.GoogleCalendarKey != nil && *e.GoogleCalendarKey != e.CalendarKey {
		from := ids[*e.GoogleCalendarKey]
		if err := s.db.Write(ctx, func(q *store.Queries) error {
			return q.SetOrgCopyUnconfirmed(ctx, e.ID, existing, *e.GoogleCalendarKey)
		}); err != nil {
			return orgPushResult{}, err
		}
		if _, err := client.Move(ctx, token, from, existing, calID, orgcal.SendNone); err != nil && !orgcal.IsStatus(err, 404) && !orgcal.IsStatus(err, 410) {
			return orgPushResult{}, err
		}
		// 404 on the source: either the move's answer was lost (the GET below finds it on
		// the destination) or the event is gone (insert below).
	}
	refresh := false
	if existing != "" && !cals[e.CalendarKey].Locked {
		var err error
		if refresh, err = s.db.Read().OrgRefreshQueued(ctx, e.ID); err != nil {
			return orgPushResult{}, err
		}
	}
	for attempt := 0; ; attempt++ {
		var cur *orgcal.Event
		if existing != "" {
			g, err := client.Get(ctx, token, calID, existing)
			switch {
			case err == nil:
				cur = &g
			case orgcal.IsStatus(err, 404) || orgcal.IsStatus(err, 410):
			default:
				return orgPushResult{}, err
			}
		}
		if refresh {
			if cur == nil || cur.Status == "cancelled" {
				return orgPushResult{}, nil
			}
			if e.GoogleETag != nil && *e.GoogleETag != cur.ETag {
				return orgPushResult{}, s.db.Write(ctx, func(q *store.Queries) error {
					return q.DelayOrgRefresh(ctx, e.ID, e.Revision, s.now().Add(orgRSVPRefreshDelay).UnixMilli())
				})
			}
		}
		status := keepCopyAnswers(e.AttendeeStatus, nil)
		if cur != nil {
			status = keepCopyAnswers(e.AttendeeStatus, orgAttendeeStatus(cur.Attendees))
		}
		changes, err := s.db.Read().OrgGuestChanges(ctx, e.ID)
		if err != nil {
			return orgPushResult{}, err
		}
		people, err := s.db.Read().OrgInviteePeople(ctx, e.ID)
		if err != nil {
			return orgPushResult{}, err
		}
		invited := map[string]bool{}
		for _, p := range people {
			invited[p.Email] = true
		}
		swapped := map[string]string{}
		for _, change := range changes {
			pc, err := s.db.Read().OfficerCalendar(ctx, change.UserID)
			if err != nil {
				return orgPushResult{}, err
			}
			address := officerDelivery(*pc)
			if change.Status != nil && !invited[address] && invited[change.OldAddress] {
				address = change.OldAddress
			}
			if address != change.OldAddress && (!orgAttends(address) || !orgAttends(change.OldAddress)) {
				swapped[address] = change.OldAddress // switched delivery mode: not a new guest
			}
			answer := status[change.OldAddress]
			if answer == "" {
				answer = e.AttendeeStatus[change.OldAddress]
			}
			if change.Status != nil {
				answer = *change.Status
			}
			if answer != "" {
				status[address] = answer
			}
		}
		want, err := s.orgGoogleEvent(ctx, e, cals, status)
		if err != nil {
			return orgPushResult{}, err
		}
		if len(want.Body.Attendees) > orgMaxAttendees {
			return orgPushResult{}, errTooManyGuests
		}
		news := want
		if len(swapped) > 0 { // a delivery change is no news, but an edit waiting with it is
			news = want.beforeSwaps(e, cals, swapped)
		}
		send := orgSendUpdates(e, news, cur)
		if cur == nil && orgOver(e, s.now()) || refresh && orgEmailSet(cur.Attendees) == orgEmailSet(want.Body.Attendees) {
			send = orgcal.SendNone
		}
		var out orgcal.Event
		if cur != nil {
			out, err = client.Patch(ctx, token, calID, cur.ID, cur.ETag, want.Body, send)
			if orgcal.IsStatus(err, 412) && attempt == 0 {
				continue
			}
			if orgcal.IsStatus(err, 404) || orgcal.IsStatus(err, 410) {
				existing, cur = "", nil
				if attempt == 0 {
					continue
				}
			}
		} else {
			want.Body.ID = calendar.EventID(e.ID, calID)
			if err := s.db.Write(ctx, func(q *store.Queries) error { return q.SetOrgCopyUnconfirmed(ctx, e.ID, want.Body.ID, e.CalendarKey) }); err != nil {
				return orgPushResult{}, err
			}
			out, err = client.Insert(ctx, token, calID, want.Body, send)
			if orgcal.IsStatus(err, 409) && attempt == 0 {
				// Inserted before, its answer lost: read it and patch it like any other.
				existing = want.Body.ID
				continue
			}
		}
		if err != nil {
			return orgPushResult{}, err
		}
		r := orgPushResult{Event: out, Status: orgAttendeeStatus(want.Body.Attendees), Owned: want.Owned}
		for _, p := range want.People {
			if v := status[p.Email]; v != "" && !orgAttends(p.Email) {
				r.Status[p.Email] = v
			}
		}
		if e.SendInvites && (send == orgcal.SendAll || e.InviteHash == nil || len(changes) > 0 || refresh) {
			r.Invite = &want.Material
		}
		return r, nil
	}
}

// orgRequeueRoster requeues upcoming rows whose guest list or body would now
// differ from what was pushed: someone's email or calendar email changed, they left or
// joined a team, or were deactivated. all=true checks every live row (the first pass after
// a start, which also brings rows pushed before this release to the new titles).
func (s *Server) orgRequeueRoster(ctx context.Context, cals map[string]store.OrgCalendar, all bool) error {
	var ids []string
	var err error
	if all {
		evs, err := s.db.Read().OrgEvents(ctx)
		if err != nil {
			return err
		}
		for _, e := range evs {
			if e.Origin == "dashboard" {
				ids = append(ids, e.ID)
			}
		}
	} else if ids, err = s.db.Read().OrgRosterInviteRows(ctx); err != nil {
		return err
	}
	now := s.now()
	for _, id := range ids {
		e, err := s.db.Read().OrgEvent(ctx, id)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return err
		}
		if e.DeletedAt != nil || e.GoogleEventID == nil || orgEnded(*e, now) {
			continue
		}
		want, err := s.orgGoogleEvent(ctx, *e, cals, e.AttendeeStatus)
		if err != nil {
			return err
		}
		if e.PushedHash != nil && *e.PushedHash == want.Owned {
			continue
		}
		inGoogle := []string{}
		for email := range e.AttendeeStatus {
			if orgAttends(email) {
				inGoogle = append(inGoogle, email)
			}
		}
		if err = s.db.Write(ctx, func(q *store.Queries) error {
			if refresh, err := q.OrgRefreshQueued(ctx, id); err != nil || refresh && orgSortedLower(inGoogle) == orgEmailSet(want.Body.Attendees) {
				return err // same guests: the refresh does it, after an edit made in Google
			}
			return q.EnqueueOrgEvent(ctx, id)
		}); err != nil {
			return err
		}
	}
	return nil
}

// orgEnded: the row's last occurrence is over. Unbounded or COUNT rules never end here.
func orgEnded(e store.OrgEvent, now time.Time) bool {
	if e.RRule != nil {
		for _, part := range strings.Split(strings.TrimPrefix(*e.RRule, "RRULE:"), ";") {
			if v, ok := strings.CutPrefix(part, "UNTIL="); ok {
				if t, err := time.Parse("20060102T150405Z", v); err == nil {
					return t.Before(now)
				}
				if t, err := time.Parse("20060102", v); err == nil {
					return t.AddDate(0, 0, 1).Before(now)
				}
			}
		}
		return false
	}
	end := ""
	switch {
	case e.EndsAt != nil:
		end = *e.EndsAt
	case e.TentativeTo != nil:
		end = *e.TentativeTo
	}
	if t, err := time.Parse(time.RFC3339Nano, end); err == nil {
		return t.Before(now)
	}
	if t, err := time.Parse("2006-01-02", end); err == nil {
		return t.AddDate(0, 0, 1).Before(now)
	}
	return false
}

// orgOver is orgEnded for a new invitation: a rule with UNTIL or COUNT is over after its last
// occurrence, wherever single ones were moved, and after the last date Google added (RDATE).
func orgOver(e store.OrgEvent, now time.Time) bool {
	for _, t := range orgListedDates(e, "RDATE") {
		start, _ := orgStartInZone(e)
		one := e
		one.RRule, one.Recurrence = nil, nil
		if !orgEnded(one, now.Add(start.Sub(t))) {
			return false
		}
	}
	if e.RRule != nil && e.StartsAt != nil && (strings.Contains(*e.RRule, "UNTIL=") || strings.Contains(*e.RRule, "COUNT=")) {
		if start, err := orgStartInZone(e); err == nil {
			if all := orgcal.Occurrences(start, *e.RRule, "", "9999"); len(all) > 0 {
				e.RRule, now = nil, now.Add(start.Sub(all[len(all)-1])) // compare the first one
			}
		}
	}
	return orgEnded(e, now)
}

// orgListedDates returns the starts that e's RDATE (dates added in Google) or EXDATE lines name.
func orgListedDates(e store.OrgEvent, property string) []time.Time {
	out := []time.Time{}
	for _, line := range e.Recurrence {
		name, dates, _ := strings.Cut(line, ":")
		if e.StartsAt == nil || !strings.HasPrefix(name, property) {
			continue
		}
		start, err := orgStartInZone(e)
		if err != nil {
			continue
		}
		loc := start.Location()
		if _, zone, ok := strings.Cut(name, "TZID="); ok {
			if z, err := time.LoadLocation(zone); err == nil {
				loc = z
			}
		}
		for _, date := range strings.Split(dates, ",") {
			t, err := time.Parse("20060102T150405Z", date)
			if err != nil {
				t, err = time.ParseInLocation("20060102T150405"[:min(len(date), 15)], date, loc)
			}
			if err == nil && len(date) == 8 && property == "EXDATE" { // the series' own time that day
				t = time.Date(t.Year(), t.Month(), t.Day(), start.Hour(), start.Minute(), start.Second(), 0, start.Location())
			}
			if err == nil {
				out = append(out, t)
			}
		}
	}
	return out
}

// orgRepeats: e has a rule or added dates.
func orgRepeats(e store.OrgEvent) bool {
	return e.StartsAt != nil && (e.RRule != nil || len(orgListedDates(e, "RDATE")) > 0)
}

// orgKeepDates keeps the dates added (RDATE) and removed (EXDATE) in Google through an edit of the
// series; when the regular dates move they move with them (orgcal.MoveDates).
func orgKeepDates(e *store.OrgEvent, before store.OrgEvent, ruleSent bool) {
	if len(e.Recurrence) == 0 || before.StartsAt == nil {
		return
	}
	if e.StartsAt == nil || e.Kind == "deadline" { // neither can repeat
		e.Recurrence = nil
		return
	}
	from, err := orgStartInZone(before)
	to, err2 := orgStartInZone(*e)
	moved := !from.Equal(to) || e.AllDay != before.AllDay
	if err != nil || err2 != nil || !ruleSent && !moved {
		return
	}
	lines := []string{}
	if e.RRule != nil {
		lines = append(lines, *e.RRule)
	}
	for _, line := range e.Recurrence {
		date := strings.HasPrefix(line, "RDATE") || strings.HasPrefix(line, "EXDATE")
		if strings.HasPrefix(line, "RRULE") || moved && date {
			continue
		}
		lines = append(lines, line)
	}
	e.Recurrence = lines
	if !moved {
		return
	}
	was, now := "", ""
	if before.RRule != nil {
		was = *before.RRule
	}
	if e.RRule != nil {
		now = *e.RRule
	}
	added, removed := orgListedDates(before, "RDATE"), orgListedDates(before, "EXDATE")
	name, layout := ";TZID="+to.Location().String(), "20060102T150405"
	if e.AllDay {
		name, layout = ";VALUE=DATE", "20060102"
		removed = slices.DeleteFunc(removed, func(t time.Time) bool { // at another time it excluded nothing
			return t.In(from.Location()).Format("1504") != from.Format("1504") && !slices.ContainsFunc(added, t.Equal)
		})
		midnight := func(t time.Time) time.Time {
			y, m, d := t.In(from.Location()).Date()
			return time.Date(y, m, d, 0, 0, 0, 0, from.Location())
		}
		for _, dates := range [][]time.Time{added, removed} {
			for i, t := range dates {
				dates[i] = midnight(t)
			}
		}
		from = midnight(from)
	}
	added, removed = orgcal.MoveDates(from, to, was, now, added, removed)
	for i, dates := range [][]time.Time{added, removed} {
		if len(dates) == 0 {
			continue
		}
		text := []string{}
		for _, t := range dates {
			text = append(text, t.Format(layout))
		}
		e.Recurrence = append(e.Recurrence, []string{"RDATE", "EXDATE"}[i]+name+":"+strings.Join(text, ","))
	}
}

// orgStatusChanged reports whether two answer maps differ.
func orgStatusChanged(a, b map[string]string) bool {
	if len(a) != len(b) {
		return true
	}
	for k, v := range a {
		if b[k] != v {
			return true
		}
	}
	return false
}
