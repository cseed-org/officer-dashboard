package api

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// Copies on CSEED calendars (D-37). Google refuses a secondary calendar as an attendee, so
// for each officer in calendar mode the dashboard imports its own copy of every org event
// they are invited to onto their CSEED calendar. A copy carries the meeting's guests with
// their answers and a Going/Maybe block in its description. Import makes a private copy:
// Google sends nobody anything and adds nothing to the guests' own calendars. Officers
// answer with the dashboard's buttons; the answer reaches the org event, then the copies.

// copyWritesPerPass caps Google writes per sync pass; the rest follow on the next pass.
var copyWritesPerPass = 60

// copyEvent is an import body: Google upserts by iCalUID, applying a higher sequence.
type copyEvent struct {
	orgcal.Event
	// Imports omit recurrence on single events. The shared PATCH body sends an empty list to clear it.
	Recurrence []string `json:"recurrence,omitempty"`
	ICalUID    string   `json:"iCalUID"`
	Sequence   int64    `json:"sequence"`
}

type copyWant struct {
	row  store.OfficerCopy
	body copyEvent
}

func copyKey(event, occurrence, user string) string {
	return event + "\x00" + occurrence + "\x00" + user
}

// syncOfficerCopies brings every copy in line with its org event. Only copies whose
// content or answers changed are written; a quota holdback stops the pass.
func (s *Server) syncOfficerCopies(ctx context.Context, client orgcal.Client, token string) error {
	if !s.cfg.OrgCalendarPersonalMode || s.orgQuotaHeld() {
		return nil
	}
	officers, err := s.db.Read().OfficerCalendars(ctx)
	if err != nil {
		return err
	}
	byUser, ready := map[string]store.OfficerCalendar{}, map[string]string{}
	for _, c := range officers {
		byUser[c.UserID] = c
		if c.Active && c.Mode == "calendar" && c.State == "ready" && c.GoogleCalendarID != nil {
			ready[c.UserID] = *c.GoogleCalendarID
		}
	}
	cals, err := s.db.Read().OrgCalendars(ctx)
	if err != nil {
		return err
	}
	_, byKey := orgCalendarMaps(cals)
	events, err := s.db.Read().OrgEvents(ctx)
	if err != nil {
		return err
	}
	want := map[string]copyWant{}
	ended := map[string]bool{} // event+user pairs whose copies stay as they are
	for _, e := range events {
		if e.Origin != "dashboard" || e.DeletedAt != nil || orgInvitesHeld(e) {
			continue
		}
		people, err := s.db.Read().OrgInviteePeople(ctx, e.ID)
		if err != nil {
			return err
		}
		users := []string{}
		for _, p := range people {
			if p.UserID != nil && !orgAttends(p.Email) && ready[*p.UserID] != "" {
				users = append(users, *p.UserID)
			}
		}
		if len(users) == 0 {
			continue
		}
		if orgEnded(e, s.now()) && orgOver(e, s.now()) {
			for _, u := range users {
				ended[e.ID+"\x00"+u] = true
			}
			continue
		}
		bodies, err := s.copyBodies(ctx, e, byKey)
		if err != nil {
			return err
		}
		for _, u := range users {
			for occ, b := range bodies {
				b.ICalUID = calendar.EventID(e.ID+"\x00"+occ, u) + "@cseed-copy"
				raw, _ := json.Marshal(b)
				row := store.OfficerCopy{EventID: e.ID, Occurrence: occ, UserID: u, CalendarID: ready[u], Hash: orgHash(ready[u], string(raw))}
				want[copyKey(e.ID, occ, u)] = copyWant{row, b}
			}
		}
	}
	existing, err := s.db.Read().OfficerCopies(ctx)
	if err != nil {
		return err
	}
	have := map[string]store.OfficerCopy{}
	writes := 0
	for _, row := range existing {
		k := copyKey(row.EventID, row.Occurrence, row.UserID)
		have[k] = row
		if _, ok := want[k]; ok || ended[row.EventID+"\x00"+row.UserID] {
			continue
		}
		c, known := byUser[row.UserID]
		switch {
		case !known || c.GoogleCalendarID == nil || *c.GoogleCalendarID != row.CalendarID:
			// The calendar was deleted or replaced: its copies went with it.
		case !c.Active || (c.Mode == "calendar" && c.State != "ready"):
			continue // offboarding deletes the calendar; a problem is retried
		default:
			if writes >= copyWritesPerPass {
				continue
			}
			writes++
			if err := client.Delete(ctx, token, row.CalendarID, row.CopyID, false); err != nil {
				if s.copyFailed(ctx, err, row) {
					return err
				}
				continue
			}
		}
		if err := s.db.Write(ctx, func(q *store.Queries) error { return q.DeleteOfficerCopy(ctx, row) }); err != nil {
			return err
		}
	}
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w := want[k]
		if old, ok := have[k]; ok && old.Hash == w.row.Hash && old.CalendarID == w.row.CalendarID {
			continue
		}
		if writes >= copyWritesPerPass {
			break
		}
		writes++
		out, _, err := s.writeCopy(ctx, client, token, w)
		if err != nil {
			if s.copyFailed(ctx, err, w.row) {
				return err
			}
			continue
		}
		w.row.CopyID = out.ID
		if err := s.db.Write(ctx, func(q *store.Queries) error { return q.SaveOfficerCopy(ctx, w.row) }); err != nil {
			return err
		}
	}
	return nil
}

// writeCopy imports (creates or updates) one private copy. If Google answers
// 400 and the same copy without guests is accepted, that copy alone is written without
// guests (dropped=true); its description block still lists who is coming. Other copies
// keep their guests, and a 400 for another reason fails as it is, unless the retry hit a
// quota or rate limit, which is returned instead so the pass holds back.
func (s *Server) writeCopy(ctx context.Context, client orgcal.Client, token string, w copyWant) (out orgcal.Event, dropped bool, err error) {
	// Google requires the destination calendar to organize or attend an import.
	w.body.Organizer = &orgcal.Person{Email: w.row.CalendarID}
	if seq := s.now().Unix(); seq > w.body.Sequence {
		w.body.Sequence = seq // an update needs a higher sequence than the last import
	}
	path := orgcal.CalendarPath(w.row.CalendarID) + "/events/import"
	err = client.Request(ctx, token, "POST", path, w.body, &out)
	if orgcal.IsStatus(err, 400) && len(w.body.Attendees) > 0 {
		w.body.Attendees = []orgcal.Attendee{}
		var bare orgcal.Event
		if rerr := client.Request(ctx, token, "POST", path, w.body, &bare); rerr == nil {
			s.log.Warn("Google refused the guests on a calendar copy; it lists them in its description only", "user", w.row.UserID, "event", w.row.EventID)
			out, dropped, err = bare, true, nil
		} else if quotaError(rerr) {
			err = rerr // so copyFailed holds back the pass
		}
	}
	if err == nil && out.ID == "" {
		err = errors.New("Google calendar import returned no event ID")
	}
	return out, dropped, err
}

// copyFailed logs a failed copy write and reports whether the pass must stop (quota or a
// cancelled pass). Other failures are retried on the next pass.
func (s *Server) copyFailed(ctx context.Context, err error, row store.OfficerCopy) bool {
	if quotaError(err) {
		s.orgRunMu.Lock()
		s.orgQuotaUntil = s.now().Add(time.Hour)
		s.orgRunMu.Unlock()
		return true
	}
	if ctx.Err() != nil {
		return true
	}
	s.log.Warn("calendar copy write retained for retry", "user", row.UserID, "event", row.EventID)
	return false
}

func quotaError(err error) bool {
	return orgcal.IsReason(err, "quotaExceeded", "rateLimitExceeded", "userRateLimitExceeded")
}

func (s *Server) orgQuotaHeld() bool {
	s.orgRunMu.Lock()
	defer s.orgRunMu.Unlock()
	return s.orgQuotaUntil.After(s.now())
}

// copyBodies builds the copies of e by occurrence: "" is the event or series; each moved
// occurrence of a series gets its own copy, keyed by its original start, and is excluded
// from the series copy. Cancelled occurrences are excluded only.
func (s *Server) copyBodies(ctx context.Context, e store.OrgEvent, cals map[string]store.OrgCalendar) (map[string]copyEvent, error) {
	push, err := s.orgGoogleEvent(ctx, e, cals, e.AttendeeStatus)
	if err != nil {
		return nil, err
	}
	base := push.Body
	desc := stripOrgBlock(base.Description)
	if e.SourceKind == "event" {
		desc = push.Notes // a copy is the officer's own, whoever else is invited
	}
	block := orgRSVPBlock(push.People, e.AttendeeStatus, s.orgEventDashboardLink(e))
	if desc == "" {
		base.Description = strings.TrimPrefix(orgBlockMark, "\n\n") + block
	} else {
		base.Description = desc + orgBlockMark + block
	}
	occs, err := s.copyOccurrences(ctx, e, base)
	if err != nil {
		return nil, err
	}
	out := map[string]copyEvent{}
	keys := make([]string, 0, len(occs))
	for k := range occs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	series := base
	series.Recurrence = append([]string{}, base.Recurrence...)
	for _, k := range keys {
		series.Recurrence = append(series.Recurrence, copyExdate(k, base.Start))
		if b := occs[k]; b != nil {
			out[k] = copyEvent{Event: *b}
		}
	}
	out[""] = copyEvent{Event: series, Recurrence: series.Recurrence}
	return out, nil
}

// copyOccurrences lists e's changed occurrences by original start (RFC 3339, or a date for
// all-day series): a moved one maps to its body, a cancelled one to nil.
func (s *Server) copyOccurrences(ctx context.Context, e store.OrgEvent, base orgcal.Event) (map[string]*orgcal.Event, error) {
	out := map[string]*orgcal.Event{}
	if len(base.Recurrence) == 0 {
		return out, nil
	}
	single := func(start, end orgcal.Time, location string) *orgcal.Event {
		b := base
		b.Recurrence = []string{}
		b.Start, b.End, b.Location = start, end, location
		return &b
	}
	if e.SourceKind == "program" && e.SourceID != nil {
		p, err := s.db.Read().Program(ctx, *e.SourceID)
		if err != nil {
			return nil, err
		}
		for _, ex := range p.Exceptions {
			if ex.Kind != "move" || ex.NewStartsAt == nil || ex.NewEndsAt == nil {
				continue
			}
			t, err := time.ParseInLocation("2006-01-02 15:04", ex.OnDate+" "+p.StartTime, orgTZ())
			if err != nil {
				return nil, err
			}
			loc := base.Location
			if ex.NewLocation != nil {
				loc = *ex.NewLocation
			}
			zone := "America/Los_Angeles"
			out[t.UTC().Format(time.RFC3339)] = single(orgcal.Time{DateTime: *ex.NewStartsAt, TimeZone: zone}, orgcal.Time{DateTime: *ex.NewEndsAt, TimeZone: zone}, loc)
		}
		return out, nil
	}
	if e.GoogleEventID == nil {
		return out, nil
	}
	overrides, err := s.db.Read().OrgOverrides(ctx, e.CalendarKey, *e.GoogleEventID)
	if err != nil {
		return nil, err
	}
	for _, o := range overrides {
		var g orgcal.Event
		if err := json.Unmarshal([]byte(o.Payload), &g); err != nil {
			continue
		}
		key := o.OriginalStart
		if t, err := time.Parse(time.RFC3339Nano, key); err == nil {
			key = t.UTC().Format(time.RFC3339)
		}
		if copyExdate(key, base.Start) == "" {
			continue // no usable original start: leave the series as it is
		}
		if g.Status == "cancelled" {
			out[key] = nil
			continue
		}
		b := single(g.Start, g.End, g.Location)
		if g.Summary != "" {
			b.Summary = g.Summary
		}
		out[key] = b
	}
	return out, nil
}

// copyExdate excludes the occurrence that originally started at key from a series copy.
func copyExdate(key string, start orgcal.Time) string {
	if len(key) == len("2006-01-02") {
		if _, err := time.Parse("2006-01-02", key); err != nil {
			return ""
		}
		return "EXDATE;VALUE=DATE:" + strings.ReplaceAll(key, "-", "")
	}
	zone := start.TimeZone
	if zone == "" {
		zone = "America/Los_Angeles"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		loc = orgTZ()
	}
	t, err := time.Parse(time.RFC3339, key)
	if err != nil || t.IsZero() {
		return ""
	}
	return "EXDATE;TZID=" + zone + ":" + t.In(loc).Format("20060102T150405")
}
