package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
	"sort"
	"strings"
	"time"
)

func (s *Server) orgPull(ctx context.Context, client orgcal.Client, token string, cal store.OrgCalendar, cals map[string]store.OrgCalendar) error {
	syncToken, err := s.db.Read().OrgSyncToken(ctx, cal.Key)
	if err != nil {
		return err
	}
	remote, next, err := client.Events(ctx, token, *cal.GoogleCalendarID, syncToken)
	if orgcal.IsStatus(err, 410) {
		syncToken = ""
		remote, next, err = client.Events(ctx, token, *cal.GoogleCalendarID, "")
	}
	if err != nil {
		return err
	}
	if cal.Locked {
		return s.orgPullLocked(ctx, client, token, cal, cals, remote, next, syncToken == "")
	}
	return s.db.Write(ctx, func(q *store.Queries) error {
		if syncToken == "" {
			if err := q.ClearOrgOverrides(ctx, cal.Key); err != nil {
				return err
			}
		}
		seen := []string{}
		for _, g := range remote {
			seen = append(seen, g.ID)
			if g.RecurringEventID != "" && g.OriginalStartTime != nil {
				raw, _ := json.Marshal(g)
				original := g.OriginalStartTime.DateTime
				if original == "" {
					original = g.OriginalStartTime.Date
				}
				if err := q.SaveOrgOverride(ctx, cal.Key, store.OrgRemoteOverride{ID: g.ID, MasterID: g.RecurringEventID, OriginalStart: original, Payload: string(raw)}); err != nil {
					return err
				}
				continue
			}
			e, err := q.OrgEventByGoogle(ctx, cal.Key, g.ID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if err == nil {
				pending, err := q.OrgEventPending(ctx, e.ID)
				if err != nil {
					return err
				}
				if pending {
					continue
				}
				if e.GoogleETag != nil && *e.GoogleETag == g.ETag && g.Status != "cancelled" {
					continue
				}
			}
			if g.Status == "cancelled" {
				if e != nil && err == nil {
					now := s.nowMs()
					e.DeletedAt = &now
					e.UpdatedAt = now
					e.GoogleETag = &g.ETag
					if err = q.SaveOrgEvent(ctx, *e, false); err != nil {
						return err
					}
					if err = q.DropOrgJob(ctx, e.ID); err != nil { // a queued refresh
						return err
					}
				}
				continue
			}
			before := map[string]string{}
			told := false // the guests were told everything up to this edit
			if e == nil || err != nil {
				// Imported events never start sending invites: a person turns them on (F-6). What
				// Google has counts as pushed, so that turning them on reads as a first announcement.
				owned := orgOwnedHash(g, cals, cal.Key)
				e = &store.OrgEvent{ID: auth.UUID(), CalendarKey: cal.Key, SourceKind: "manual", CreatedAt: s.nowMs(), PushedHash: &owned}
			} else {
				before = e.AttendeeStatus
				if e.InviteHash != nil {
					was, err := s.orgGoogleEvent(ctx, *e, cals, nil)
					if err != nil {
						return err
					}
					told = *e.InviteHash == was.Material
				}
			}
			if g.RecurringEventID != "" {
				continue
			} // persisted separately as occurrence overrides below
			// The prefix and the guest list block are the dashboard's own additions on Google.
			e.Title = cmp.Or(stripOrgTitle(cals, cal.Key, g.Summary), "(No title)")
			e.Description = stripOrgBlock(g.Description)
			e.Location = g.Location
			e.DeletedAt = nil
			e.UpdatedAt = s.nowMs()
			e.GoogleEventID = &g.ID
			e.GoogleETag = &g.ETag
			if !orgTakeTimes(e, g) {
				continue
			}
			// A tentative range never repeats: a series with that title keeps its title and start.
			if e.AllDay && len(g.Recurrence) == 0 && strings.HasPrefix(e.Title, orgTentativePrefix) {
				e.Title = strings.TrimPrefix(e.Title, orgTentativePrefix)
				e.TentativeFrom = e.StartsAt
				end, err := time.Parse("2006-01-02", *e.EndsAt)
				if err != nil {
					return err
				}
				last := end.AddDate(0, 0, -1).Format("2006-01-02")
				e.TentativeTo = &last
				e.StartsAt = nil
				e.EndsAt = nil
			}
			// A deadline Google moved to a time or several days, or made repeat, is a meeting now.
			if e.Kind == "deadline" && (len(e.Recurrence) > 0 || validateOrgKind(e) != nil) {
				e.Kind = "meeting"
				e.Done = false
			}
			e.Reminders = []store.OrgReminder{}
			for _, r := range g.Reminders.Overrides {
				e.Reminders = append(e.Reminders, store.OrgReminder{Method: r.Method, Minutes: r.Minutes})
			}
			if e.Invitees, err = mergePulledInvitees(ctx, q, e, g.Attendees); err != nil {
				return err
			}
			e.AttendeeStatus = keepCopyAnswers(before, orgAttendeeStatus(g.Attendees))
			if err = q.SaveOrgEvent(ctx, *e, false); err != nil {
				return err
			}
			if told { // Google tells them about its own edit: only dashboard edits are news
				people, err := q.OrgInviteePeople(ctx, e.ID)
				if err != nil {
					return err
				}
				g.Status = "confirmed" // as every push sets it
				if err = q.SetOrgInviteHash(ctx, e.ID, orgMaterialHash(cmp.Or(stripOrgTitle(cals, cal.Key, g.Summary), "(No title)"), g, orgPeopleEmails(people))); err != nil {
					return err
				}
			}
			// New answers: refresh the guest list in the description once the burst settles.
			if orgShowsRSVPs(cal.Key) && orgStatusChanged(before, e.AttendeeStatus) {
				if err = q.EnqueueOrgEventAt(ctx, e.ID, s.now().Add(orgRSVPRefreshDelay).UnixMilli()); err != nil {
					return err
				}
			}
		}
		if syncToken == "" {
			if err = q.OrgFullResync(ctx, cal.Key, seen, s.nowMs()); err != nil {
				return err
			}
		}
		return q.SetOrgSyncToken(ctx, cal.Key, next)
	})
}

// orgTakeTimes copies when g is, its repeat and its zone onto e; false when Google sent no times.
func orgTakeTimes(e *store.OrgEvent, g orgcal.Event) bool {
	e.TentativeFrom, e.TentativeTo = nil, nil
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
			e.RRule = &rule
			break
		}
	}
	e.TimeZone = cmp.Or(g.Start.TimeZone, "America/Los_Angeles")
	return true
}

// Locked calendars never import Google edits. An edit made in Google (the event differs
// from what was pushed) and missing/cancelled events requeue the authoritative dashboard
// projection; extra remote events are removed. A guest's answer alone is stored and only
// refreshes the guest list in the description, after a short delay.
func (s *Server) orgPullLocked(ctx context.Context, client orgcal.Client, token string, cal store.OrgCalendar, cals map[string]store.OrgCalendar, remote []orgcal.Event, next string, full bool) error {
	seen := map[string]bool{}
	for _, g := range remote {
		seen[g.ID] = true
		if g.RecurringEventID != "" {
			master, err := s.db.Read().OrgEventByGoogle(ctx, cal.Key, g.RecurringEventID)
			if err == nil {
				if err = s.db.Write(ctx, func(q *store.Queries) error { return q.EnqueueOrgEventAt(ctx, master.ID, 0) }); err != nil {
					return err
				}
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			continue
		}
		e, err := s.db.Read().OrgEventByGoogle(ctx, cal.Key, g.ID)
		if errors.Is(err, store.ErrNotFound) {
			if g.Status != "cancelled" {
				if err = client.Delete(ctx, token, *cal.GoogleCalendarID, g.ID, false); err != nil {
					return err
				}
			}
			continue
		}
		if err != nil {
			return err
		}
		if e.DeletedAt != nil {
			if g.Status != "cancelled" {
				if err = s.db.Write(ctx, func(q *store.Queries) error { return q.EnqueueOrgEventAt(ctx, e.ID, 0) }); err != nil {
					return err
				}
			}
			continue
		}
		if g.Status != "cancelled" && e.GoogleETag != nil && *e.GoogleETag == g.ETag {
			continue
		}
		drift := g.Status == "cancelled" || e.PushedHash == nil || *e.PushedHash != orgOwnedHash(g, cals, cal.Key)
		status := keepCopyAnswers(e.AttendeeStatus, orgAttendeeStatus(g.Attendees))
		err = s.db.Write(ctx, func(q *store.Queries) error {
			if drift {
				return q.EnqueueOrgEventAt(ctx, e.ID, 0)
			}
			if err := q.SetOrgGoogleETag(ctx, e.ID, g.ETag); err != nil {
				return err
			}
			if !orgStatusChanged(e.AttendeeStatus, status) {
				return nil
			}
			if err := q.SetOrgAttendeeStatus(ctx, e.ID, status); err != nil {
				return err
			}
			return q.EnqueueOrgEventAt(ctx, e.ID, s.now().Add(orgRSVPRefreshDelay).UnixMilli())
		})
		if err != nil {
			return err
		}
	}
	return s.db.Write(ctx, func(q *store.Queries) error {
		if full {
			all, err := q.OrgEvents(ctx)
			if err != nil {
				return err
			}
			for _, e := range all {
				if e.CalendarKey == cal.Key && e.GoogleEventID != nil && !seen[*e.GoogleEventID] {
					if err = q.EnqueueOrgEventAt(ctx, e.ID, 0); err != nil {
						return err
					}
				}
			}
		}
		return q.SetOrgSyncToken(ctx, cal.Key, next)
	})
}

// mergePulledInvitees reconciles Google's attendee list with the local invitees instead of
// flattening subteam/user rows into emails (F-2). A group or user row stays while every
// address it expands to is still attending; email rows stay while attending; Google-side
// additions become email rows. An RSVP-only change therefore leaves invitees untouched.
func mergePulledInvitees(ctx context.Context, q *store.Queries, e *store.OrgEvent, attendees []orgcal.Attendee) ([]store.OrgInvitee, error) {
	remote := map[string]bool{}
	for _, a := range attendees {
		if email := strings.ToLower(strings.TrimSpace(a.Email)); email != "" {
			remote[email] = true
		}
	}
	expansion := map[string][]string{}
	if e.ID != "" && len(e.Invitees) > 0 {
		var err error
		if expansion, err = q.OrgInviteeExpansion(ctx, e.ID); err != nil {
			return nil, err
		}
	}
	out := []store.OrgInvitee{}
	covered := map[string]bool{}
	for _, v := range e.Invitees {
		if v.Kind == "email" {
			email := strings.ToLower(strings.TrimSpace(v.Ref))
			if remote[email] {
				out = append(out, v)
				covered[email] = true
			}
			continue
		}
		emails := expansion[v.Kind+":"+v.Ref]
		present := true
		for _, email := range emails {
			present = present && (remote[email] || !orgAttends(email))
		}
		if present {
			out = append(out, v)
			for _, email := range emails {
				covered[email] = true
			}
		}
	}
	extra := []string{}
	for email := range remote {
		if !covered[email] {
			extra = append(extra, email)
		}
	}
	sort.Strings(extra)
	for _, email := range extra {
		out = append(out, store.OrgInvitee{Kind: "email", Ref: email})
	}
	return out, nil
}
