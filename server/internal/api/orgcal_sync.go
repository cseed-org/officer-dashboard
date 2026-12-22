package api

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"officerdashboard/internal/calendar"
	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
	"strings"
	"time"
)

// StartOrgCalendar drains on startup, polls Google every five minutes, checks roster
// changes each minute, and stops with the server context. Only one sync runs at a time.
func (s *Server) StartOrgCalendar(ctx context.Context) {
	s.orgRunMu.Lock()
	s.orgCtx = ctx
	s.orgRunMu.Unlock()
	s.kickOrgCalendar()
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.kickOrgCalendar()
			}
		}
	}()
}

func (s *Server) resumeOrgCalendar() {
	if s.google() == nil {
		return
	}
	_ = s.db.Write(context.Background(), func(q *store.Queries) error { return q.RetryOrgJobs(context.Background()) })
	s.kickOrgCalendar()
}
func (s *Server) kickOrgCalendar() {
	if s.google() == nil {
		return
	}
	s.orgRunMu.Lock()
	s.orgKicked = true
	if s.orgRunning {
		s.orgRunMu.Unlock()
		return
	}
	ctx := s.orgCtx
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		s.orgRunMu.Unlock()
		return
	}
	s.orgRunning = true
	s.bg.Add(1)
	s.orgRunMu.Unlock()
	go func() {
		defer s.bg.Done()
		for {
			s.orgRunMu.Lock()
			s.orgKicked = false
			s.orgRunMu.Unlock()
			pass, cancel := context.WithTimeout(ctx, 4*time.Minute)
			s.orgRunMu.Lock()
			s.orgPassCancel = cancel
			s.orgRunMu.Unlock()
			err := s.syncOrgCalendar(pass)
			cancel()
			s.orgRunMu.Lock()
			s.orgPassCancel = nil
			s.orgRunMu.Unlock()
			if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, context.Canceled) {
				s.log.Warn("org calendar sync failed; retained for retry", "error", err)
			}
			s.orgRunMu.Lock()
			if !s.orgKicked || ctx.Err() != nil {
				s.orgRunning = false
				s.orgRunMu.Unlock()
				return
			}
			s.orgRunMu.Unlock()
		}
	}()
}
func (s *Server) syncOrgCalendar(ctx context.Context) error {
	if !s.orgMu.TryLock() {
		return nil
	}
	defer s.orgMu.Unlock()
	if s.now().Before(s.orgRetryAt) {
		return nil
	}
	err := s.syncOrgLocked(ctx)
	outcome := err
	if errors.Is(err, errOrgCalendarMissing) {
		err = nil // the pass did everything else: only show it
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.orgFailures++
		s.orgRetryAt = s.now().Add(calendarBackoff(s.orgFailures))
	} else {
		s.orgFailures = 0
		s.orgRetryAt = time.Time{}
	}
	// A meeting waiting for its retry is still a problem to show, though the pass went on
	// and only that meeting backs off.
	if outcome == nil {
		failing, readErr := s.db.Read().OrgJobsFailing(ctx)
		if readErr != nil {
			outcome = readErr
		} else if failing {
			outcome = errOrgJobsFailing
		}
	}
	if ctx.Err() == nil { // a cancelled pass (account change, shutdown) says nothing about Google
		s.recordOrgSync(outcome)
	}
	return err
}

var errOrgJobsFailing = errors.New("some meetings could not be sent to Google")

// errOrgCalendarMissing follows the calendars' names on the status card.
var errOrgCalendarMissing = errors.New("can't be found in Google. If it was deleted there, Reconnect creates it again with its meetings and invites their guests again")

// orgPassLost reports a failure of the whole pass (the token, the network or the pass's own
// context) rather than of the one meeting being sent.
func orgPassLost(ctx context.Context, err error) bool {
	var transport *url.Error
	return ctx.Err() != nil || errors.Is(err, calendar.ErrGoogleRevoked) || errors.Is(err, orgcal.ErrAnswerLost) || errors.As(err, &transport)
}

// recordOrgSync keeps the last pass outcome for GET /api/settings/org-google/status.
func (s *Server) recordOrgSync(err error) {
	s.orgRunMu.Lock()
	defer s.orgRunMu.Unlock()
	if err == nil || errors.Is(err, store.ErrNotFound) {
		s.orgLastError, s.orgNeedsReauth = "", false
		return
	}
	s.orgNeedsReauth = errors.Is(err, calendar.ErrGoogleRevoked)
	switch {
	case s.orgNeedsReauth:
		s.orgLastError = "Calendar sync failed: reconnect the calendar account."
	case errors.Is(err, errOrgCalendarMissing):
		s.orgLastError = err.Error() + "."
	case errors.Is(err, errOrgJobsFailing):
		s.orgLastError = "Some meetings could not be sent to Google. They will be retried."
	default:
		s.orgLastError = "Calendar sync failed. It will be retried."
	}
}

// cancelOrgPass stops a running sync pass so connect/disconnect need not wait for it.
func (s *Server) cancelOrgPass() {
	s.orgRunMu.Lock()
	defer s.orgRunMu.Unlock()
	if s.orgPassCancel != nil {
		s.orgPassCancel()
	}
}
func (s *Server) syncOrgLocked(ctx context.Context) error {
	// A quota holdback only defers writes: the officer calendars, the outbox and the copies
	// check orgQuotaHeld themselves, so pulls and channel upkeep keep running.
	token, err := s.orgAccess(ctx)
	if err != nil {
		return err
	}
	g := s.googleAt(s.cfg.AppURL, orgGoogleCallback)
	if g == nil {
		return errGoogleNotConfigured // removed since the token was read
	}
	client := orgcal.Client{OAuth: g}
	if err = s.reconcileOfficerCalendars(ctx, client, token); err != nil {
		return err
	}
	cals, err := s.db.Read().OrgCalendars(ctx)
	if err != nil {
		return err
	}
	for i := range cals {
		c := &cals[i]
		if c.GoogleCalendarID != nil {
			continue
		}
		var out struct {
			ID string `json:"id"`
		}
		if err = client.Request(ctx, token, "POST", "/calendars", map[string]any{"summary": c.Name, "timeZone": "America/Los_Angeles"}, &out); err != nil {
			return err
		}
		if out.ID == "" {
			return errors.New("Google calendar bootstrap returned no ID")
		}
		if err = s.db.Write(ctx, func(q *store.Queries) error { return q.SetOrgCalendarID(ctx, c.Key, out.ID) }); err != nil {
			return err
		}
		c.GoogleCalendarID = &out.ID
	}
	generation, err := s.db.Read().OrgACLGeneration(ctx)
	if err != nil {
		return err
	}
	// ACL cleanup is best effort with its own backoff: an entry Google refuses to remove
	// must never stop meeting, Event and program delivery or the pull.
	if generation != s.orgACLGeneration || !s.now().Before(s.orgNextACL) {
		s.orgACLGeneration = generation
		if err := s.orgSyncACL(ctx, client, token, cals); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.orgACLFailures++
			s.orgNextACL = s.now().Add(calendarBackoff(s.orgACLFailures))
			s.log.Warn("org calendar ACL sync incomplete; retrying with backoff", "error", err, "failures", s.orgACLFailures)
		} else {
			s.orgACLFailures = 0
			s.orgNextACL = s.now().Add(24 * time.Hour)
		}
	}
	invites, err := s.db.Read().OrgInviteGeneration(ctx)
	if err != nil {
		return err
	}
	if !s.orgInvitesChecked || invites != s.orgInviteGeneration {
		_, byKey := orgCalendarMaps(cals)
		if err = s.orgRequeueRoster(ctx, byKey, !s.orgInvitesChecked); err != nil {
			return err
		}
		s.orgInvitesChecked, s.orgInviteGeneration = true, invites
	}
	if err = s.orgDrain(ctx, client, token, cals); err != nil {
		return err
	}
	// Every five minutes, every calendar; in between, those a push message marked dirty.
	due, dirty := !s.now().Before(s.orgNextPull), s.takeOrgDirty()
	if due || len(dirty) > 0 {
		_, byKey := orgCalendarMaps(cals)
		for _, c := range cals {
			if !due && !dirty[c.Key] {
				continue
			}
			err = s.orgPull(ctx, client, token, c, byKey)
			if err != nil && !orgcal.IsStatus(err, 404) {
				return err
			}
			s.orgMissing[c.Key] = err != nil
		}
		// Invitations someone else sent the org account (orgcal_inbound.go).
		if due || dirty["inbox"] {
			if err = s.orgPullInbox(ctx, client, token); err != nil {
				return err
			}
		}
		if due {
			s.orgNextPull = s.now().Add(5 * time.Minute)
		}
		if err = s.orgDrain(ctx, client, token, cals); err != nil {
			return err
		}
	}
	if err = s.syncOfficerCopies(ctx, client, token); err != nil {
		return err
	}
	targets, missing := orgWatchTargets(cals), []string{}
	for _, c := range cals {
		if s.orgMissing[c.Key] {
			delete(targets, c.Key)
			missing = append(missing, c.Name)
		}
	}
	s.orgSyncChannels(ctx, client, token, targets)
	if len(missing) > 0 {
		if soon := s.now().Add(time.Minute); soon.Before(s.orgNextPull) {
			s.orgNextPull = soon // a 404 can be temporary: look again in a minute
		}
		return fmt.Errorf("%s %w", strings.Join(missing, ", "), errOrgCalendarMissing)
	}
	return nil
}

// orgWatchTargets maps each watched calendar to its Google id.
func orgWatchTargets(cals []store.OrgCalendar) map[string]string {
	out := map[string]string{"inbox": orgInbox}
	for _, c := range cals {
		if c.GoogleCalendarID != nil {
			out[c.Key] = *c.GoogleCalendarID
		}
	}
	return out
}

// orgSyncACL removes the reader access the dashboard used to give every officer on the
// four org calendars (Q-2): people now get their own invitations, and a shared org
// calendar would show each of their meetings twice. Only officers' reader entries go, with
// no emails; owners and anything shared by hand with someone else stay.
func (s *Server) orgSyncACL(ctx context.Context, client orgcal.Client, token string, cals []store.OrgCalendar) error {
	index, err := s.db.Read().OfficerEmailIndex(ctx)
	if err != nil {
		return err
	}
	// Keep diagnostics, not roster addresses or URL-bearing transport errors.
	failed := 0
	skip := func(c store.OrgCalendar, action string, err error) {
		var upstream *orgcal.HTTPError
		status := 0
		if errors.As(err, &upstream) {
			status = upstream.Status
		}
		s.log.Warn("org calendar ACL entry failed", "calendar", c.Key, "action", action, "http_status", status)
		failed++
	}
	for _, c := range cals {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		acl, err := client.ACLs(ctx, token, *c.GoogleCalendarID)
		if err != nil {
			skip(c, "list", err)
			continue
		}
		base := orgcal.CalendarPath(*c.GoogleCalendarID) + "/acl"
		for _, a := range acl {
			if a.Role != "reader" || a.Scope.Type != "user" {
				continue
			}
			if _, officer := index[strings.ToLower(strings.TrimSpace(a.Scope.Value))]; !officer {
				continue
			}
			if err = client.Request(ctx, token, "DELETE", base+"/"+url.PathEscape(a.ID)+"?sendNotifications=false", nil, nil); err != nil && !orgcal.IsStatus(err, 404) {
				skip(c, "remove", err)
			}
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d org calendar ACL entries failed", failed)
	}
	return nil
}

func orgCalendarMaps(cals []store.OrgCalendar) (ids map[string]string, byKey map[string]store.OrgCalendar) {
	ids, byKey = map[string]string{}, map[string]store.OrgCalendar{}
	for _, c := range cals {
		if c.GoogleCalendarID != nil {
			ids[c.Key] = *c.GoogleCalendarID
		}
		byKey[c.Key] = c
	}
	return ids, byKey
}

// orgDrain sends every due job. A job that fails keeps its error and its own retry time in
// the outbox and the drain goes on; only an error about the whole pass is returned.
func (s *Server) orgDrain(ctx context.Context, client orgcal.Client, token string, cals []store.OrgCalendar) error {
	ids, byKey := orgCalendarMaps(cals)
	for {
		jobs, err := s.db.Read().OrgCalendarJobs(ctx, s.nowMs())
		if err != nil {
			return err
		}
		if len(jobs) == 0 {
			return nil
		}
		for _, job := range jobs {
			if s.orgQuotaHeld() {
				return nil // the rest waits, with its attempts and times as they are
			}
			e, err := s.db.Read().OrgEvent(ctx, job.EventID)
			if err != nil {
				return err
			}
			if e.Revision != job.Revision {
				// Edited since the list was read (the row already matches again), or left out of
				// step by an older version. Either way the next read sends the latest revision.
				if err = s.db.Write(ctx, func(q *store.Queries) error { return q.MatchOrgJob(ctx, job.EventID) }); err != nil {
					return err
				}
				continue
			}
			gkey := e.CalendarKey
			if e.GoogleCalendarKey != nil {
				gkey = *e.GoogleCalendarKey
			}
			result := store.OrgPushResult{CalendarKey: e.CalendarKey}
			var status map[string]string
			save := func(done func(*store.Queries, context.Context, store.OrgCalendarJob, store.OrgPushResult) error) error {
				return s.db.Write(ctx, func(q *store.Queries) error {
					current, err := q.OrgEvent(ctx, e.ID)
					if err != nil {
						return err
					}
					if status != nil && current.Revision == job.Revision {
						if err := q.SetOrgAttendeeStatus(ctx, e.ID, status); err != nil {
							return err
						}
					}
					return done(q, ctx, job, result)
				})
			}
			if e.GoogleEventID != nil && e.GoogleETag == nil {
				gkey, err = orgCopyCalendar(ctx, client, token, ids, gkey, *e.GoogleEventID)
				e.GoogleCalendarKey = &gkey
			}
			switch {
			case err != nil:
			case e.Origin == "inbound":
				err = s.orgPushInbound(ctx, client, token, *e)
			case e.DeletedAt != nil:
				existing := calendar.EventID(e.ID, ids[gkey])
				if e.GoogleEventID != nil {
					existing = *e.GoogleEventID
				}
				result.ID, result.CalendarKey = existing, gkey
				err = client.Delete(ctx, token, ids[gkey], existing, e.SendInvites && !orgInvitesHeld(*e))
			default:
				var r orgPushResult
				r, err = s.orgPushEvent(ctx, client, token, ids, byKey, *e)
				if err == nil {
					result.ID, result.ETag, result.PushedHash, result.InviteHash = r.Event.ID, r.Event.ETag, r.Owned, r.Invite
					status = r.Status
					if e.SourceKind == "program" {
						// Its guests were told: a retry for the sessions must not tell them again.
						if err = save((*store.Queries).SaveOrgPush); err == nil {
							err = s.orgPushExceptions(ctx, client, token, ids[e.CalendarKey], result.ID, *e, byKey)
						}
					}
				}
			}
			if quotaError(err) {
				s.orgRunMu.Lock() // Settings reads it
				s.orgQuotaUntil = s.now().Add(time.Hour)
				s.orgRunMu.Unlock()
			}
			if err == nil {
				err = save((*store.Queries).FinishOrgJob)
			} else {
				sendErr := err
				next := s.now().Add(calendarBackoff(job.Attempts + 1))
				if s.orgQuotaUntil.After(next) {
					next = s.orgQuotaUntil
				}
				err = s.db.Write(ctx, func(q *store.Queries) error {
					return q.FailOrgJob(ctx, job, next.UnixMilli(), sendErr.Error())
				})
				if orgPassLost(ctx, sendErr) {
					return sendErr
				}
				s.log.Warn("org calendar meeting not sent; retained for retry", "event", e.ID, "error", sendErr)
			}
			if err != nil {
				return err
			}
		}
	}
}

// orgCopyCalendar finds the calendar that has event id, or returns key when none does.
func orgCopyCalendar(ctx context.Context, client orgcal.Client, token string, ids map[string]string, key, id string) (string, error) {
	for k, cal := range ids {
		g, err := client.Get(ctx, token, cal, id)
		if err == nil && g.Status != "cancelled" {
			return k, nil
		}
		if err != nil && !orgcal.IsStatus(err, 404) && !orgcal.IsStatus(err, 410) {
			return key, err
		}
	}
	return key, nil
}

// Move a recurrence instance using its original start; reset a move removed locally.
// Instances inherit the master's guests, title and description; only their times and
// place are set here. A moved or restored session is news to its guests.
func (s *Server) orgPushExceptions(ctx context.Context, client orgcal.Client, token, calID, master string, e store.OrgEvent, cals map[string]store.OrgCalendar) error {
	p, err := s.db.Read().Program(ctx, *e.SourceID)
	if err != nil {
		return err
	}
	cur, err := client.Get(ctx, token, calID, master)
	if err != nil {
		return err
	}
	summary, description := cur.Summary, cur.Description
	base := orgcal.CalendarPath(calID) + "/events/" + url.PathEscape(master)
	page := ""
	for {
		// Program masters are finite (at most five years). Enumerate all instances:
		// actual-date bounds would hide sessions moved outside the original window.
		v := url.Values{"maxResults": {"2500"}, "showDeleted": {"true"}}
		if page != "" {
			v.Set("pageToken", page)
		}
		var out orgcal.EventPage
		if err = client.Request(ctx, token, "GET", base+"/instances?"+v.Encode(), nil, &out); err != nil {
			return err
		}
		for _, instance := range out.Items {
			if instance.OriginalStartTime == nil || instance.OriginalStartTime.DateTime == "" {
				continue
			}
			t, err := time.Parse(time.RFC3339Nano, instance.OriginalStartTime.DateTime)
			if err != nil {
				return err
			}
			date := t.In(orgTZ()).Format("2006-01-02")
			var ex *store.ProgramException
			for i := range p.Exceptions {
				if p.Exceptions[i].OnDate == date {
					ex = &p.Exceptions[i]
					break
				}
			}
			if ex != nil && ex.Kind == "skip" {
				continue
			}
			start := t
			end := t.Add(time.Duration(p.DurationMin) * time.Minute)
			loc := p.Location
			if ex != nil {
				start, _ = time.Parse(time.RFC3339Nano, *ex.NewStartsAt)
				end, _ = time.Parse(time.RFC3339Nano, *ex.NewEndsAt)
				if ex.NewLocation != nil {
					loc = *ex.NewLocation
				}
			}
			when := sameInstant(instance.Start.DateTime, start) && sameInstant(instance.End.DateTime, end) && instance.Location == loc && instance.Status != "cancelled"
			if when && instance.Summary == summary && instance.Description == description && len(instance.Reminders.Overrides) == 0 && !instance.Reminders.UseDefault {
				continue
			}
			send := orgcal.SendNone
			if !when && e.SendInvites && len(cur.Attendees) > 0 && end.After(s.now()) {
				send = orgcal.SendAll
			}
			patch := map[string]any{"status": "confirmed", "summary": summary, "description": description, "reminders": orgcal.Reminders{Overrides: []orgcal.Reminder{}}, "start": orgcal.Time{DateTime: start.Format(time.RFC3339), TimeZone: "America/Los_Angeles"}, "end": orgcal.Time{DateTime: end.Format(time.RFC3339), TimeZone: "America/Los_Angeles"}, "location": loc}
			if err = client.Request(ctx, token, "PATCH", orgcal.CalendarPath(calID)+"/events/"+url.PathEscape(instance.ID)+"?sendUpdates="+send, patch, nil); err != nil {
				return err
			}
		}
		if out.NextPageToken == "" {
			return nil
		}
		page = out.NextPageToken
	}
}

// sameInstant compares a Google dateTime with t as instants, whatever offset form either uses.
func sameInstant(raw string, t time.Time) bool {
	v, err := time.Parse(time.RFC3339Nano, raw)
	return err == nil && v.Equal(t)
}
