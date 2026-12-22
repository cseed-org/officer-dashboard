package api

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// Calendar service tokens are deliberately confined to these endpoints.
func (c *Ctx) orgOfficer(write bool) error {
	if c.User != nil {
		return nil

	}
	scope := "calendar:read"
	if write {
		scope = "calendar:write"
	}
	tok, err := c.authenticateToken(scope)
	if err != nil && !write {
		tok, err = c.authenticateToken("calendar:write")
	}
	if err != nil {
		return err
	}
	c.User, err = c.S.db.Read().UserByID(c.Context(), tok.CreatedBy)
	if err != nil {
		return err
	}
	if pending, err := c.S.onboardingPending(c.Context(), c.User.ID); err != nil {
		return err
	} else if pending {
		return fail(403, "onboarding_required", "Finish setting up your account first")
	}
	return nil
}
func (c *Ctx) orgCalendars() error {
	if err := c.orgOfficer(false); err != nil {
		return err
	}
	out, err := c.S.db.Read().OrgCalendars(c.Context())
	if err != nil {
		return err
	}
	// Booleans only: the account email and error text stay on the leadership status endpoint.
	email, reconnect, lastErr, err := c.orgGoogleState()
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"calendars": out, "timezone": "America/Los_Angeles",
		"googleConnected": email != nil && !reconnect, "syncProblem": reconnect || lastErr != ""})
	return nil
}
func orgDate(s string) bool    { _, err := time.Parse("2006-01-02", s); return err == nil }
func orgInstant(s string) bool { _, err := time.Parse(time.RFC3339Nano, s); return err == nil }
func (c *Ctx) orgEvents() error {
	if err := c.orgOfficer(false); err != nil {
		return err
	}
	v := c.R.URL.Query()
	from, to := v.Get("from"), v.Get("to")
	if !orgDate(from) || !orgDate(to) || from >= to {
		return badRequest("from and to must be dates in increasing order (to is exclusive)")
	}
	a, _ := time.Parse("2006-01-02", from)
	b, _ := time.Parse("2006-01-02", to)
	if b.Sub(a) > 366*24*time.Hour {
		return badRequest("Calendar range must be at most 366 days")
	}
	keys := map[string]bool{}
	if raw := v.Get("cal"); raw != "" {
		for _, k := range strings.Split(raw, ",") {
			if k != "internal" && k != "external" && k != "programs" && k != "events" {
				return badRequest("Unknown calendar")
			}
			keys[k] = true
		}
	}
	all, err := c.S.db.Read().OrgEventsNear(c.Context(), from, to)
	if err != nil {
		return err
	}
	out := []store.OrgEvent{}
	var programs []store.Program
	for _, e := range all {
		if len(keys) > 0 && !keys[e.CalendarKey] {
			continue
		}
		// Every occurrence below is a copy of e, so all carry the master's times.
		e = withSeries(e)
		if e.SourceKind == "program" && e.SourceID != nil {
			if programs == nil {
				if programs, err = c.S.db.Read().Programs(c.Context()); err != nil {
					return err
				}
			}
			i := slices.IndexFunc(programs, func(p store.Program) bool { return p.ID == *e.SourceID })
			if i < 0 {
				return store.ErrNotFound
			}
			p := programs[i]
			for _, v := range expandOrgEvent(e, from, to) {
				date := (*v.StartsAt)[:10]
				skip := false
				for _, ex := range p.Exceptions {
					if ex.OnDate == date {
						skip = true
						break
					}
				}
				if !skip {
					out = append(out, v)
				}
			}
			for _, ex := range p.Exceptions {
				if ex.Kind != "move" {
					continue
				}
				v := e
				v.RRule = nil
				v.StartsAt = ex.NewStartsAt
				v.EndsAt = ex.NewEndsAt
				if ex.NewLocation != nil {
					v.Location = *ex.NewLocation
				}
				out = append(out, expandOrgEvent(v, from, to)...)
			}
		} else {
			items := expandOrgEvent(e, from, to)
			master := e.GoogleEventID
			if e.Origin == "inbound" {
				master = e.InboundGoogleID // overrides from the org account's own calendar
			}
			// A series an older version stored without a start lists as its date range only.
			if master != nil && e.RRule != nil && e.StartsAt != nil {
				overrides, err := c.S.db.Read().OrgOverrides(c.Context(), e.CalendarKey, *master)
				if err != nil {
					return err
				}
				for _, o := range overrides {
					var g orgcal.Event
					if err = json.Unmarshal([]byte(o.Payload), &g); err != nil {
						return err
					}
					keep := items[:0]
					for _, v := range items {
						matches := *v.StartsAt == o.OriginalStart
						if !matches && !e.AllDay {
							a, ea := time.Parse(time.RFC3339Nano, *v.StartsAt)
							b, eb := time.Parse(time.RFC3339Nano, o.OriginalStart)
							matches = ea == nil && eb == nil && a.Equal(b)
						}
						if !matches {
							keep = append(keep, v)
						}
					}
					items = keep
					if g.Status != "cancelled" {
						v := e
						v.RRule = nil
						v.Title = g.Summary
						v.Location = g.Location
						v.Description = g.Description
						if g.Start.Date != "" {
							v.AllDay = true
							v.StartsAt = &g.Start.Date
							v.EndsAt = &g.End.Date
						} else {
							v.AllDay = false
							v.StartsAt = &g.Start.DateTime
							v.EndsAt = &g.End.DateTime
						}
						items = append(items, expandOrgEvent(v, from, to)...)
					}
				}
			}
			out = append(out, items...)
		}
	}
	if err := c.orgFillAttendees(out); err != nil {
		return err
	}
	if v.Get("mine") == "1" {
		mine := out[:0]
		for _, e := range out {
			if e.MyStatus != nil || (e.Kind == "deadline" && len(e.Invitees) == 0) {
				mine = append(mine, e)
			}
		}
		out = mine
	}
	writeJSON(c.W, 200, map[string]any{"events": out, "timezone": "America/Los_Angeles"})
	return nil
}

// orgFillAttendees adds who each item invites, with their last answer in Google, and the
// caller's own answer (myStatus: null when the caller isn't invited).
func (c *Ctx) orgFillAttendees(list []store.OrgEvent) error {
	me := ""
	if c.User != nil {
		me = c.User.ID
	}
	ids := make([]string, len(list))
	for i := range list {
		ids[i] = list[i].ID
	}
	invited, err := c.S.db.Read().OrgInviteePeopleOf(c.Context(), ids)
	if err != nil {
		return err
	}
	cache := map[string][]store.OrgAttendee{}
	var index map[string]store.OfficerRef
	for i := range list {
		e := &list[i]
		people, ok := cache[e.ID]
		if !ok {
			people = invited[e.ID]
			status := e.AttendeeStatus
			if e.Origin == "inbound" {
				if index == nil {
					if index, err = c.S.db.Read().OfficerEmailIndex(c.Context()); err != nil {
						return err
					}
				}
				status = orgInboundAnswers(status, people, index)
			}
			for j := range people {
				if people[j].Status = status[people[j].Email]; people[j].Status == "" {
					people[j].Status = "needsAction"
				}
				if !personalGuest.Attends(people[j].Email) { // never show the dashboard-only key
					people[j].Email = people[j].RealEmail
				}
			}
			cache[e.ID] = people
		}
		e.Attendees, e.MyStatus = people, nil
		for _, a := range people {
			if me != "" && a.UserID != nil && *a.UserID == me {
				status := a.Status
				e.MyStatus = &status
			}
		}
	}
	return nil
}

// mergeOrgJSON preserves omitted PATCH fields while rejecting malformed JSON types.
func (c *Ctx) mergeOrgJSON(dst any) error {
	raw, err := readBody(c, 1<<20)
	if err != nil {
		return err
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return badRequest("Expected a JSON object")
	}
	if err = json.Unmarshal(raw, dst); err != nil {
		return badRequest("Invalid field type")
	}
	return nil
}

// orgTentativePrefix leads the Google title of a tentative date range; a pull reads it back.
const orgTentativePrefix = "[Tentative] "

// validateOrgText checks the text this write changes against before, the stored item (blank on
// create): what it leaves alone may come from Google and break the dashboard's limits.
func validateOrgText(e *store.OrgEvent, before store.OrgEvent, create bool) error {
	badTitle := false
	if create || e.Title != before.Title {
		e.Title = strings.TrimSpace(e.Title)
		badTitle = e.Title == "" || utf8.RuneCountInString(e.Title) > 200
	}
	if badTitle || e.Description != before.Description && utf8.RuneCountInString(e.Description) > 10000 || e.Location != before.Location && utf8.RuneCountInString(e.Location) > 500 {
		return badRequest("Title is required (at most 200 characters); description/location too long")
	}
	return nil
}

func validateOrgEvent(e *store.OrgEvent, before store.OrgEvent, create, checkRecurrence bool) error {
	if e.CalendarKey != "internal" && e.CalendarKey != "external" {
		return forbidden("Weekly Programs and Events calendars are locked; edit the source program or event")
	}
	if err := validateOrgText(e, before, create); err != nil {
		return err
	}
	if e.StartsAt != nil {
		if e.EndsAt == nil {
			return badRequest("endsAt is required")
		}
		layout := orgInstant
		if e.AllDay {
			layout = orgDate
		}
		if !layout(*e.StartsAt) || !layout(*e.EndsAt) {
			return badRequest("Invalid start/end")
		}
		if e.AllDay {
			if *e.EndsAt <= *e.StartsAt {
				return badRequest("End must follow start")
			}
		} else {
			a, _ := time.Parse(time.RFC3339Nano, *e.StartsAt)
			b, _ := time.Parse(time.RFC3339Nano, *e.EndsAt)
			if !b.After(a) {
				return badRequest("End must follow start")
			}
		}
		e.TentativeFrom = nil
		e.TentativeTo = nil
	} else {
		if e.TentativeFrom == nil || e.TentativeTo == nil || !orgDate(*e.TentativeFrom) || !orgDate(*e.TentativeTo) || *e.TentativeTo < *e.TentativeFrom {
			return badRequest("Set a start/end or a tentativeFrom/tentativeTo date range (inclusive)")
		}
		e.EndsAt = nil
		e.AllDay = true
		// A tentative entry is one all-day range in Google; a recurring range has no meaning.
		if e.RRule != nil {
			return badRequest("A tentative meeting cannot recur; send rrule:null with the tentative range")
		}
	}
	if err := validateOrgKind(e); err != nil {
		return err
	}
	if e.RRule != nil && checkRecurrence {
		if err := validateOrgRecurrence(*e.RRule, e); err != nil {
			return err
		}
	}
	if len(e.Invitees) > 200 || len(e.Reminders) > 5 {
		return badRequest("Too many invitees or reminders")
	}
	if err := validateOrgInvitees(e.Invitees); err != nil {
		return err
	}
	for _, v := range e.Reminders {
		if (v.Method != "email" && v.Method != "popup") || v.Minutes < 0 || v.Minutes > 40320 {
			return badRequest("Invalid reminder")
		}
	}
	return nil
}

// validateOrgKind: a meeting (the default), or a deadline: a task due on one all-day date,
// startsAt YYYY-MM-DD with endsAt the next day. A deadline is never a tentative range and never
// repeats.
func validateOrgKind(e *store.OrgEvent) error {
	if e.Kind == "" {
		e.Kind = "meeting"
	}
	if e.Kind != "meeting" && e.Kind != "deadline" {
		return badRequest("kind is meeting or deadline")
	}
	if e.Kind == "deadline" {
		if e.RRule != nil {
			return badRequest("A deadline cannot repeat; send rrule:null, or kind:meeting")
		}
		if e.StartsAt == nil || e.EndsAt == nil || !e.AllDay {
			return badRequest("A deadline is due on one date: set startsAt (YYYY-MM-DD) and endsAt the next day")
		}
		day, err := time.Parse("2006-01-02", *e.StartsAt)
		if err != nil || *e.EndsAt != day.AddDate(0, 0, 1).Format("2006-01-02") {
			return badRequest("A deadline is due on one date: set startsAt (YYYY-MM-DD) and endsAt the next day")
		}
	}
	return nil
}

// orgInviteeEmail is the web form's check (EMAIL in web/src/ui/views/calendar/meeting.ts).
var orgInviteeEmail = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// validateOrgInvitees: people, teams, addresses, or everyone (kind "all", ref "").
func validateOrgInvitees(list []store.OrgInvitee) error {
	if len(list) > 200 {
		return badRequest("Too many invitees or reminders")
	}
	for _, v := range list {
		if v.Kind == "all" {
			if v.Ref != "" {
				return badRequest("Invalid invitee")
			}
			continue
		}
		if v.Ref == "" || len(v.Ref) > 254 || (v.Kind != "email" && v.Kind != "user" && v.Kind != "subteam") {
			return badRequest("Invalid invitee")
		}
		if v.Kind == "email" && !orgInviteeEmail.MatchString(strings.TrimSpace(v.Ref)) {
			return badRequest("Invalid invitee email: " + v.Ref)
		}
	}
	return nil
}

func (c *Ctx) orgEventWrite() error {
	if err := c.orgOfficer(true); err != nil {
		return err
	}
	ctx := c.Context()
	id := c.R.PathValue("id")
	create := id == ""
	if create {
		id = auth.UUID()
	}
	// Decode to raw fields first: clients cannot alter source or Google metadata.
	raw, err := readBody(c, 1<<20)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return badRequest("Expected JSON object")
	}
	allowed := map[string]bool{"done": !create}
	for _, k := range []string{"calendarKey", "title", "description", "location", "startsAt", "endsAt", "allDay", "tentativeFrom", "tentativeTo", "rrule", "reminders", "sendInvites", "invitees", "kind", "moveSeriesStart"} {
		allowed[k] = true
	}
	for k := range fields {
		if !allowed[k] {
			return badRequest("Unknown field: " + k)
		}
	}
	var done *bool
	if raw := fields["done"]; raw != nil {
		if len(fields) != 1 || json.Unmarshal(raw, &done) != nil || done == nil {
			return badRequest("Send done alone as a boolean")
		}
	}
	moveSeries := false
	if raw := fields["moveSeriesStart"]; raw != nil {
		if create || json.Unmarshal(raw, &moveSeries) != nil {
			return badRequest("moveSeriesStart is a boolean for PATCH only")
		}
	}
	var out *store.OrgEvent
	err = c.officerWrite(func(q *store.Queries) error {
		e := &store.OrgEvent{ID: id, SourceKind: "manual", Origin: "dashboard", CreatedBy: &c.User.ID, UpdatedBy: &c.User.ID, CreatedAt: c.S.nowMs(), Reminders: []store.OrgReminder{}, Invitees: []store.OrgInvitee{}}
		if !create {
			var err error
			e, err = q.OrgEvent(ctx, id)
			if err != nil {
				return err
			}
			if e.DeletedAt != nil {
				return store.ErrNotFound
			}
			if e.Origin == "inbound" {
				before := *e
				before.Invitees = append([]store.OrgInvitee{}, e.Invitees...)
				enqueue, err := c.orgInboundWrite(ctx, q, e, fields)
				if err != nil {
					return err
				}
				e.UpdatedBy, e.UpdatedAt = &c.User.ID, c.S.nowMs()
				if c.Token != nil {
					if _, err := c.serviceTokenIn(q, "calendar:write"); err != nil {
						return err
					}
				}
				if err := q.SaveOrgEvent(ctx, *e, enqueue); err != nil {
					return err
				}
				if err := c.audit(ctx, q, "orgcal.saved", "org_cal_event", id, before, e); err != nil {
					return err
				}
				saved := withSeries(*e)
				out = &saved
				return nil
			}
			if e.SourceKind != "manual" {
				// Events and Weekly Programs: only who is invited, and whether they are emailed.
				for k := range fields {
					if k != "invitees" && k != "sendInvites" {
						return forbidden("This calendar is locked; edit the source event or program")
					}
				}
			}
		}
		if c.Token != nil {
			if _, err := c.serviceTokenIn(q, "calendar:write"); err != nil {
				return err
			}
			if err := q.TouchToken(ctx, c.Token.ID, c.S.nowMs()); err != nil {
				return err
			}
		}
		if done != nil {
			if e.CalendarKey != "internal" && e.CalendarKey != "external" {
				return forbidden("This calendar is locked")
			}
			if e.Kind != "deadline" {
				return badRequest("Only deadlines can be marked done")
			}
			before := *e
			e.Done, e.UpdatedBy, e.UpdatedAt = *done, &c.User.ID, c.S.nowMs()
			if err := c.audit(ctx, q, "orgcal.saved", "org_cal_event", id, before, e); err != nil {
				return err
			}
			out = e
			return q.SetOrgEventDone(ctx, *e)
		}
		before := orgSnapshot(*e)
		oldRule := ""
		if e.RRule != nil {
			oldRule = *e.RRule
		}
		if err := json.Unmarshal(raw, e); err != nil {
			return badRequest("Invalid field type")
		}
		if e.Kind != "deadline" {
			e.Done = false
		}
		if fields["rrule"] != nil {
			e.Recurrence = nil
		}
		if fields["startsAt"] != nil && fields["allDay"] == nil && e.StartsAt != nil {
			e.AllDay = orgDate(*e.StartsAt)
		}
		if !create && !moveSeries && before.RRule != nil && e.RRule != nil && before.StartsAt != nil && (fields["startsAt"] != nil || fields["endsAt"] != nil) {
			keepSeriesDate(e, before, fields["startsAt"] == nil)
		}
		// Meetings people make invite their guests by default (#188). Service tokens and
		// MCP agents (D-6) send invites only when the request sets sendInvites itself.
		agent := c.Token != nil || c.Agent != ""
		if raw := string(fields["sendInvites"]); raw == "" || agent && raw == "null" {
			if create {
				e.SendInvites = !agent
			} else if agent && e.SourceKind == "manual" {
				e.SendInvites = false
			} else if agent && e.SendInvites && fields["invitees"] != nil {
				return badRequest("Changing who this invites emails them: send sendInvites:true with invitees, or sendInvites:false, which also silences later changes and cancellations until somebody turns it on")
			}
		}
		// A calendarKey change (Internal ⇄ External) moves the meeting in Google too
		// (events.move, in the drain); validateOrgEvent refuses the locked calendars.
		checkRule := create || (fields["rrule"] != nil && e.RRule != nil && *e.RRule != oldRule)
		// A moved start must still fall on a manual rule's BYDAY; pulled rules outside the subset are kept.
		if !checkRule && fields["startsAt"] != nil && e.RRule != nil && validateOrgRecurrence(*e.RRule, nil) == nil {
			checkRule = true
		}
		if e.SourceKind != "manual" {
			if err := validateOrgInvitees(e.Invitees); err != nil {
				return err
			}
		} else if err := validateOrgEvent(e, before, create, checkRule); err != nil {
			return err
		}
		// A title pulled from Google may have it (a repeating event): only typing it is refused.
		if e.Title != before.Title && strings.HasPrefix(e.Title, orgTentativePrefix) {
			return badRequest("A title cannot start with \"[Tentative] \": set tentativeFrom/tentativeTo to mark a meeting tentative")
		}
		if e.Invitees == nil {
			e.Invitees = []store.OrgInvitee{}
		}
		if e.Reminders == nil {
			e.Reminders = []store.OrgReminder{}
		}
		e.UpdatedBy = &c.User.ID
		e.UpdatedAt = c.S.nowMs()
		if err := q.SaveOrgEvent(ctx, *e, true); err != nil {
			return err
		}
		if err := c.audit(ctx, q, "orgcal.saved", "org_cal_event", id, before, e); err != nil {
			return err
		}
		saved := withSeries(*e)
		out = &saved
		return nil
	})
	if err != nil {
		return err
	}
	one := []store.OrgEvent{*out}
	if err := c.orgFillAttendees(one); err != nil {
		return err
	}
	out = &one[0]
	if done == nil {
		c.S.kickOrgCalendar()
	}
	writeJSON(c.W, 200, map[string]any{"event": out})
	return nil
}
func (c *Ctx) orgEventDelete() error {
	if err := c.orgOfficer(true); err != nil {
		return err
	}
	id := c.R.PathValue("id")
	err := c.officerWrite(func(q *store.Queries) error {
		if c.Token != nil {
			if _, err := c.serviceTokenIn(q, "calendar:write"); err != nil {
				return err
			}
			if err := q.TouchToken(c.Context(), c.Token.ID, c.S.nowMs()); err != nil {
				return err
			}
		}
		e, err := q.OrgEvent(c.Context(), id)
		if err != nil {
			return err
		}
		if e.SourceKind != "manual" || (e.CalendarKey != "internal" && e.CalendarKey != "external") {
			return forbidden("This calendar is locked; edit the source event or program")
		}
		if e.Origin == "inbound" {
			return forbidden("This is an invitation from someone else: decline it in Google, or ask the organizer")
		}
		if e.DeletedAt != nil {
			return store.ErrNotFound
		}
		now := c.S.nowMs()
		e.DeletedAt = &now
		e.UpdatedAt = now
		e.UpdatedBy = &c.User.ID
		if err = q.SaveOrgEvent(c.Context(), *e, true); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "orgcal.deleted", "org_cal_event", id, e, nil)
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

// validateOrgRecurrence accepts the manual-meeting subset that Google and the local
// expander agree on: FREQ=DAILY|WEEKLY|MONTHLY, INTERVAL=1..52, BYDAY (weekly only) and
// at most one of UNTIL / COUNT=1..500. Monthly repeats on the start's day of month.
func validateOrgRecurrence(rule string, e *store.OrgEvent) error {
	const help = "Supported recurrence: RRULE:FREQ=DAILY|WEEKLY|MONTHLY with optional INTERVAL=1..52, BYDAY (weekly only, e.g. MO,WE) and one of UNTIL or COUNT=1..500"
	if len(rule) > 500 || !strings.HasPrefix(rule, "RRULE:") || strings.ContainsAny(rule, "\r\n") {
		return badRequest("Use a single RRULE line. " + help)
	}
	fields := map[string]string{}
	for _, part := range strings.Split(strings.TrimPrefix(rule, "RRULE:"), ";") {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 || kv[1] == "" {
			return badRequest("Invalid recurrence part \"" + part + "\". " + help)
		}
		if _, dup := fields[kv[0]]; dup {
			return badRequest("Recurrence repeats " + kv[0] + ". " + help)
		}
		fields[kv[0]] = kv[1]
	}
	for k, v := range fields {
		switch k {
		case "FREQ":
			if v != "DAILY" && v != "WEEKLY" && v != "MONTHLY" {
				return badRequest("Recurrence FREQ must be DAILY, WEEKLY or MONTHLY")
			}
		case "INTERVAL":
			if n, err := strconv.Atoi(v); err != nil || n < 1 || n > 52 || strconv.Itoa(n) != v {
				return badRequest("Recurrence INTERVAL must be 1 to 52")
			}
		case "COUNT":
			if n, err := strconv.Atoi(v); err != nil || n < 1 || n > 500 || strconv.Itoa(n) != v {
				return badRequest("Recurrence COUNT must be 1 to 500")
			}
		case "UNTIL":
			if _, err := time.Parse("20060102T150405Z", v); err != nil {
				if _, err := time.Parse("20060102", v); err != nil || len(v) != 8 {
					return badRequest("Recurrence UNTIL must be YYYYMMDD or YYYYMMDDTHHMMSSZ")
				}
			}
		case "BYDAY":
			seen := map[string]bool{}
			for _, d := range strings.Split(v, ",") {
				if !strings.Contains(" SU MO TU WE TH FR SA ", " "+d+" ") || len(d) != 2 || seen[d] {
					return badRequest("Recurrence BYDAY must list distinct weekdays such as MO,WE")
				}
				seen[d] = true
			}
		default:
			return badRequest("Unsupported recurrence field " + k + ". " + help)
		}
	}
	freq := fields["FREQ"]
	if freq == "" {
		return badRequest("Recurrence FREQ is required. " + help)
	}
	if fields["UNTIL"] != "" && fields["COUNT"] != "" {
		return badRequest("Use UNTIL or COUNT, not both")
	}
	if days := fields["BYDAY"]; days != "" {
		if freq != "WEEKLY" {
			return badRequest("BYDAY is only supported with FREQ=WEEKLY")
		}
		// RFC 5545 always counts the start; Google does not. Require it to match the rule.
		if e != nil && e.StartsAt != nil {
			start, err := orgStartInZone(*e)
			if err == nil && !strings.Contains(days, [...]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}[start.Weekday()]) {
				return badRequest("The start date must fall on one of the BYDAY weekdays")
			}
		}
	}
	return nil
}

// orgStartInZone is the meeting start in its own timezone (America/Los_Angeles by default).
func orgStartInZone(e store.OrgEvent) (time.Time, error) {
	loc := orgTZ()
	if e.TimeZone != "" {
		if z, err := time.LoadLocation(e.TimeZone); err == nil {
			loc = z
		}
	}
	if e.AllDay {
		return time.ParseInLocation("2006-01-02", *e.StartsAt, loc)
	}
	t, err := time.Parse(time.RFC3339Nano, *e.StartsAt)
	return t.In(loc), err
}

// withSeries fills the recurring master's DTSTART/DTEND for the response.
func withSeries(e store.OrgEvent) store.OrgEvent {
	e.SeriesStartsAt, e.SeriesEndsAt = nil, nil
	if e.RRule != nil && e.StartsAt != nil {
		e.SeriesStartsAt, e.SeriesEndsAt = clonePtr(e.StartsAt), clonePtr(e.EndsAt)
	}
	return e
}

// orgSnapshot is e with its own copies of what json.Unmarshal writes through: pointers and slices.
func orgSnapshot(e store.OrgEvent) store.OrgEvent {
	e.StartsAt, e.EndsAt, e.RRule = clonePtr(e.StartsAt), clonePtr(e.EndsAt), clonePtr(e.RRule)
	e.TentativeFrom, e.TentativeTo = clonePtr(e.TentativeFrom), clonePtr(e.TentativeTo)
	e.Invitees, e.Reminders = slices.Clone(e.Invitees), slices.Clone(e.Reminders)
	return e
}

func clonePtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

// keepSeriesDate stops a PATCH sent from a later occurrence from re-anchoring the series
// (which would drop every earlier occurrence, in Google too). The new times of day and
// duration apply on the series' original date; moveSeriesStart:true skips this.
// Unparseable values are left for validateOrgEvent to reject.
func keepSeriesDate(e *store.OrgEvent, before store.OrgEvent, endOnly bool) {
	if e.StartsAt == nil || e.EndsAt == nil {
		return
	}
	orig, err := orgStartInZone(before)
	if err != nil {
		return
	}
	y, m, d := orig.Date()
	loc := orig.Location()
	if e.AllDay {
		a, ea := time.Parse("2006-01-02", *e.StartsAt)
		b, eb := time.Parse("2006-01-02", *e.EndsAt)
		if ea != nil || eb != nil {
			return
		}
		start := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		days := int(b.Sub(a).Hours() / 24)
		e.StartsAt, e.EndsAt = strPtr(start.Format("2006-01-02")), strPtr(start.AddDate(0, 0, days).Format("2006-01-02"))
		return
	}
	a, ea := time.Parse(time.RFC3339Nano, *e.StartsAt)
	b, eb := time.Parse(time.RFC3339Nano, *e.EndsAt)
	if ea != nil || eb != nil || before.AllDay {
		return
	}
	w := a.In(loc)
	start := time.Date(y, m, d, w.Hour(), w.Minute(), w.Second(), w.Nanosecond(), loc)
	end := start.Add(b.Sub(a))
	was := a
	if before.EndsAt != nil {
		was, _ = time.Parse(time.RFC3339Nano, *before.EndsAt)
	}
	if endOnly && b.After(a.Add(24*time.Hour)) && was.Before(a.Add(24*time.Hour)) {
		// Only endsAt sent, taken from a later occurrence: use its time on the series date.
		// A series of 24 hours or more ends on another day anyway: its endsAt is the series' own.
		v := b.In(loc)
		end = time.Date(y, m, d, v.Hour(), v.Minute(), v.Second(), v.Nanosecond(), loc)
		if !end.After(start) {
			end = end.AddDate(0, 0, 1)
		}
	}
	e.StartsAt, e.EndsAt = strPtr(start.UTC().Format(time.RFC3339Nano)), strPtr(end.UTC().Format(time.RFC3339Nano))
}
