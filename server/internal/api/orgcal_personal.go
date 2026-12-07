package api

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// calendarGuest isolates how an officer in CSEED calendar mode takes part in a meeting.
// Google refuses a secondary calendar as an attendee (D-37), so copyCalendarGuest keeps
// them off the Google event: their answer is stored under a dashboard-only address and
// syncOfficerCopies writes a copy of the event onto their calendar.
type calendarGuest interface {
	Address(store.OfficerCalendar) string
	// Attends reports whether an invitee address goes on the Google event.
	Attends(address string) bool
	Answer(*orgcal.Attendee, string)
	Read(context.Context, orgcal.Client, string, string, string) (orgcal.Event, error)
	Write(context.Context, orgcal.Client, string, string, *orgcal.Event, orgcal.Event, string) (orgcal.Event, error)
}
type copyCalendarGuest struct{}

func (copyCalendarGuest) Address(c store.OfficerCalendar) string {
	return c.UserID + store.OfficerCopyDomain
}
func (copyCalendarGuest) Attends(address string) bool {
	return !strings.HasSuffix(address, store.OfficerCopyDomain)
}
func (copyCalendarGuest) Answer(a *orgcal.Attendee, status string) { a.ResponseStatus = status }
func (copyCalendarGuest) Read(ctx context.Context, client orgcal.Client, token, cal, id string) (orgcal.Event, error) {
	return client.Get(ctx, token, cal, id)
}
func (copyCalendarGuest) Write(ctx context.Context, client orgcal.Client, token, cal string, current *orgcal.Event, want orgcal.Event, send string) (orgcal.Event, error) {
	if current != nil {
		return client.Patch(ctx, token, cal, current.ID, current.ETag, want, send)
	}
	return client.Insert(ctx, token, cal, want, send)
}

var personalGuest calendarGuest = copyCalendarGuest{}

// keepCopyAnswers returns fresh (answers read from Google) plus the answers of officers in
// calendar mode from old: those never reach Google, so a pull must not drop them.
func keepCopyAnswers(old, fresh map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range old {
		if !personalGuest.Attends(k) {
			out[k] = v
		}
	}
	for k, v := range fresh {
		out[k] = v
	}
	return out
}

func officerDelivery(c store.OfficerCalendar) string {
	if c.Mode == "calendar" {
		return personalGuest.Address(c)
	}
	if c.Email != nil {
		return *c.Email
	}
	return ""
}
func (s *Server) queueOfficerSwaps(ctx context.Context, q *store.Queries, old store.OfficerCalendar) error {
	events, err := q.OrgEvents(ctx)
	if err != nil {
		return err
	}
	for _, e := range events {
		if e.Origin != "dashboard" || orgEnded(e, s.now()) {
			continue
		}
		invited := false
		// Explicit email invitees stay email guests, even when the address belongs to
		// an officer. Delivery preferences apply to roster invitees only.
		for _, i := range e.Invitees {
			if i.Kind == "all" || i.Kind == "user" && i.Ref == old.UserID {
				invited = true
			}
		}
		if !invited { // subteam expansion before the mode changed
			for _, i := range e.Invitees {
				if i.Kind == "subteam" {
					var n int
					if err := q.ScanOfficerTeam(ctx, old.UserID, i.Ref, &n); err != nil {
						return err
					}
					invited = invited || n > 0
				}
			}
		}
		if invited {
			if err := q.QueueOrgGuestChange(ctx, e.ID, old.UserID, officerDelivery(old), nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Ctx) orgRSVP() error {
	u, err := c.officer()
	if err != nil {
		return err
	}
	if c.Token != nil || c.Agent != "" {
		return forbidden("Answer invitations from your own dashboard session, not through a token or agent")
	}
	var status validate.Field[string]
	if err = c.jsonBody(func(r *validate.Reader) {
		status = r.Str("status", validate.S{Req: true, Enum: []string{"accepted", "declined", "tentative"}})
	}); err != nil {
		return err
	}
	id := c.R.PathValue("id")
	err = c.S.db.Write(c.Context(), func(q *store.Queries) error {
		e, err := q.OrgEvent(c.Context(), id)
		if err != nil {
			return err
		}
		if e.DeletedAt != nil {
			return store.ErrNotFound
		}
		if e.Origin != "dashboard" {
			return fail(403, "forbidden", "Answer this invitation in Google Calendar")
		}
		people, err := q.OrgInviteePeople(c.Context(), id)
		if err != nil {
			return err
		}
		address := ""
		for _, p := range people {
			if p.UserID != nil && *p.UserID == u.ID {
				address = p.Email
			}
		}
		if address == "" || orgInvitesHeld(*e) {
			return fail(403, "forbidden", "You are not invited to this event")
		}
		if err = q.QueueOrgGuestChange(c.Context(), id, u.ID, address, &status.V); err != nil {
			return err
		}
		e.AttendeeStatus[address] = status.V
		if err = q.SetOrgAttendeeStatus(c.Context(), id, e.AttendeeStatus); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "orgcal.rsvp_changed", "org_cal_event", id, nil, map[string]any{"status": status.V})
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}
func (c *Ctx) officerCalendars() error {
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	out, err := c.S.db.Read().OfficerCalendars(c.Context())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"officers": out})
	return nil
}
func (c *Ctx) repairOfficerCalendar() error {
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	id := c.R.PathValue("id")
	err := c.S.db.Write(c.Context(), func(q *store.Queries) error {
		if _, err := c.canManageConnections(q); err != nil {
			return err
		}
		pc, err := q.OfficerCalendar(c.Context(), id)
		if err != nil {
			return err
		}
		pc.NextAttempt, pc.Attempts = 0, 0
		if pc.Active && pc.Mode == "calendar" {
			pc.State = "creating"
		}
		if err = q.SaveOfficerCalendar(c.Context(), *pc); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "calendar.repair_requested", "user", id, nil, nil)
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

func (s *Server) personalAudit(ctx context.Context, c store.OfficerCalendar, action string) error {
	return s.db.Write(ctx, func(q *store.Queries) error {
		if err := q.SaveOfficerCalendar(ctx, c); err != nil {
			return err
		}
		return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), Action: action, EntityType: "user", EntityID: &c.UserID, CreatedAt: store.Ms(s.nowMs())})
	})
}
func (s *Server) reconcileOfficerCalendars(ctx context.Context, client orgcal.Client, token string) error {
	if !s.cfg.OrgCalendarPersonalMode {
		return nil // hidden until its live check passes (ORG_CALENDAR_PERSONAL_MODE)
	}
	s.orgRunMu.Lock()
	quota := s.orgQuotaUntil
	s.orgRunMu.Unlock()
	if quota.After(s.now()) {
		return nil
	}
	all, err := s.db.Read().OfficerCalendars(ctx)
	if err != nil {
		return err
	}
	account, err := s.db.Read().OrgGoogleAccount(ctx)
	if err != nil {
		return err
	}
	for _, c := range all {
		if c.NextAttempt > s.nowMs() {
			continue
		}
		if c.GoogleCalendarID == nil && (!c.Active || c.Mode != "calendar") {
			continue
		}
		if c.State == "deleted" && (!c.Active || c.Mode != "calendar") {
			continue
		}
		err = s.reconcileOfficerCalendar(ctx, client, token, account.Subject, &c)
		if err != nil {
			c.State = "problem"
			c.Attempts++
			c.NextAttempt = s.now().Add(calendarBackoff(c.Attempts)).UnixMilli()
			if orgcal.IsReason(err, "quotaExceeded") {
				s.orgRunMu.Lock()
				s.orgQuotaUntil = s.now().Add(time.Hour)
				c.NextAttempt = s.orgQuotaUntil.UnixMilli()
				s.orgRunMu.Unlock()
			}
			if save := s.db.Write(ctx, func(q *store.Queries) error { return q.SaveOfficerCalendar(ctx, c) }); save != nil {
				return save
			}
			if orgcal.IsReason(err, "quotaExceeded") || ctx.Err() != nil {
				return err
			}
			s.log.Warn("officer calendar reconcile retained for retry", "user", c.UserID)
		}
	}
	return nil
}
func (s *Server) reconcileOfficerCalendar(ctx context.Context, client orgcal.Client, token, subject string, c *store.OfficerCalendar) error {
	save := func() error {
		return s.db.Write(ctx, func(q *store.Queries) error { return q.SaveOfficerCalendar(ctx, *c) })
	}
	removeShare := func() error {
		if c.GoogleCalendarID != nil {
			// Recover a successful share whose response/local commit was lost too.
			acls, err := client.ACLs(ctx, token, *c.GoogleCalendarID)
			if err != nil && !orgcal.IsStatus(err, 404) && !orgcal.IsStatus(err, 410) {
				return err
			}
			ids := map[string]bool{}
			if c.ACLRuleID != nil {
				ids[*c.ACLRuleID] = true
			}
			for _, a := range acls {
				if a.Role != "owner" && a.Scope.Type == "user" && ((c.SharedTo != nil && strings.EqualFold(a.Scope.Value, *c.SharedTo)) || (c.Email != nil && strings.EqualFold(a.Scope.Value, *c.Email))) {
					ids[a.ID] = true
				}
			}
			for id := range ids {
				err = client.Request(ctx, token, "DELETE", orgcal.CalendarPath(*c.GoogleCalendarID)+"/acl/"+url.PathEscape(id)+"?sendNotifications=false", nil, nil)
				if err != nil && !orgcal.IsStatus(err, 404) && !orgcal.IsStatus(err, 410) {
					return err
				}
			}
		}
		c.ACLRuleID, c.SharedTo = nil, nil
		return nil
	}
	// Never mutate calendars belonging to a previously connected org account.
	if c.OwnerSubject != "" && c.OwnerSubject != subject {
		if err := s.db.Write(ctx, func(q *store.Queries) error { return s.queueOfficerSwaps(ctx, q, *c) }); err != nil {
			return err
		}
		c.GoogleCalendarID, c.ACLRuleID, c.SharedTo = nil, nil, nil
		c.State = "creating"
	}
	c.OwnerSubject = subject
	if !c.Active {
		if c.OffboardedAt == nil {
			now := s.nowMs()
			due := s.now().Add(30 * 24 * time.Hour).UnixMilli()
			c.OffboardedAt, c.DeleteAfter = &now, &due
			if err := save(); err != nil {
				return err
			}
		}
		if c.State != "offboarded" || c.ACLRuleID != nil || c.SharedTo != nil {
			if err := removeShare(); err != nil {
				return err
			}
			c.State = "offboarded"
			if err := s.personalAudit(ctx, *c, "calendar.unshared"); err != nil {
				return err
			}
		}
		if c.GoogleCalendarID != nil && c.DeleteAfter != nil && *c.DeleteAfter <= s.nowMs() {
			err := client.Request(ctx, token, "DELETE", orgcal.CalendarPath(*c.GoogleCalendarID), nil, nil)
			if err != nil && !orgcal.IsStatus(err, 404) && !orgcal.IsStatus(err, 410) {
				return err
			}
			c.GoogleCalendarID = nil
			c.State = "deleted"
			return s.personalAudit(ctx, *c, "calendar.deleted")
		}
		c.State = "offboarded"
		c.NextAttempt = s.now().Add(24 * time.Hour).UnixMilli()
		return save()
	}
	c.OffboardedAt, c.DeleteAfter = nil, nil
	if c.Mode != "calendar" {
		if err := removeShare(); err != nil {
			return err
		}
		c.State = "ready"
		c.NextAttempt = s.now().Add(24 * time.Hour).UnixMilli()
		return save()
	}
	if c.Email == nil || !strings.Contains(*c.Email, "@") {
		return errors.New("officer has no calendar sharing address")
	}
	name := "CSEED – " + c.Name
	if c.GoogleCalendarID != nil {
		var remote struct {
			Summary string `json:"summary"`
		}
		err := client.Request(ctx, token, "GET", orgcal.CalendarPath(*c.GoogleCalendarID), nil, &remote)
		if orgcal.IsStatus(err, 404) || orgcal.IsStatus(err, 410) {
			if err = s.db.Write(ctx, func(q *store.Queries) error { return s.queueOfficerSwaps(ctx, q, *c) }); err != nil {
				return err
			}
			c.GoogleCalendarID, c.ACLRuleID, c.SharedTo = nil, nil, nil
			if err = save(); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if remote.Summary != name {
			if err = client.Request(ctx, token, "PATCH", orgcal.CalendarPath(*c.GoogleCalendarID), map[string]any{"summary": name}, nil); err != nil {
				return err
			}
			c.CalendarName = name
			if err = s.personalAudit(ctx, *c, "calendar.renamed"); err != nil {
				return err
			}
		}
	}
	if c.GoogleCalendarID == nil {
		// Recover a create whose response or local commit was lost, using a private marker.
		marker := "cseed-officer:" + c.UserID
		page := ""
		for {
			var list struct {
				Items         []struct{ ID, Description string }
				NextPageToken string
			}
			if err := client.Request(ctx, token, "GET", "/users/me/calendarList?maxResults=250&pageToken="+url.QueryEscape(page), nil, &list); err != nil {
				return err
			}
			for _, v := range list.Items {
				if v.Description == marker {
					id := v.ID
					c.GoogleCalendarID = &id
				}
			}
			if c.GoogleCalendarID != nil || list.NextPageToken == "" {
				break
			}
			page = list.NextPageToken
		}
		action := "calendar.recovered"
		if c.GoogleCalendarID == nil {
			action = "calendar.created"
			var out struct {
				ID string `json:"id"`
			}
			if err := client.Request(ctx, token, "POST", "/calendars", map[string]any{"summary": name, "description": marker, "timeZone": "America/Los_Angeles"}, &out); err != nil {
				return err
			}
			if out.ID == "" {
				return errors.New("calendar create returned no ID")
			}
			c.GoogleCalendarID = &out.ID
		}
		if err := save(); err != nil {
			return err
		}
		if err := s.personalAudit(ctx, *c, action); err != nil {
			return err
		}
	}
	c.CalendarName = name
	if c.SharedTo != nil && !strings.EqualFold(*c.SharedTo, *c.Email) {
		if err := removeShare(); err != nil {
			return err
		}
		if err := save(); err != nil {
			return err
		}
	}
	acls, err := client.ACLs(ctx, token, *c.GoogleCalendarID)
	if err != nil {
		return err
	}
	c.ACLRuleID = nil
	shared := false
	for _, a := range acls {
		if a.Scope.Type == "user" && strings.EqualFold(a.Scope.Value, *c.Email) {
			if a.Role == "owner" {
				return errors.New("sharing address is the calendar owner")
			}
			if a.Role != "reader" {
				if err := client.Request(ctx, token, "PATCH", orgcal.CalendarPath(*c.GoogleCalendarID)+"/acl/"+url.PathEscape(a.ID)+"?sendNotifications=false", map[string]string{"role": "reader"}, nil); err != nil {
					return err
				}
			}
			id := a.ID
			c.ACLRuleID = &id
		}
	}
	if c.ACLRuleID == nil {
		var out struct {
			ID string `json:"id"`
		}
		err = client.Request(ctx, token, "POST", orgcal.CalendarPath(*c.GoogleCalendarID)+"/acl?sendNotifications=false", map[string]any{"role": "reader", "scope": map[string]string{"type": "user", "value": *c.Email}}, &out)
		if err != nil {
			return err
		}
		if out.ID == "" {
			return errors.New("ACL create returned no ID")
		}
		c.ACLRuleID = &out.ID
		shared = true
	}
	c.SharedTo = c.Email
	c.State = "ready"
	c.Attempts = 0
	c.NextAttempt = s.now().Add(24 * time.Hour).UnixMilli()
	if shared {
		return s.personalAudit(ctx, *c, "calendar.shared")
	}
	return save()
}
