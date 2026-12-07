package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"

	"officerdashboard/internal/orgcal"
)

// CheckCalendarGuest is operator-invoked only; it is never called by the sync loop.
// Its command refuses production builds. No officer or external address is invited.
func (s *Server) CheckCalendarGuest(ctx context.Context, out io.Writer) (result error) {
	defer func() {
		if result != nil {
			fmt.Fprintln(out, "FAIL calendar guest live check")
		}
	}()
	if !DevBuild {
		return errors.New("calendar-guest-check requires a dev build")
	}
	token, err := s.orgAccess(ctx)
	if err != nil {
		fmt.Fprintln(out, "FAIL connected org account")
		return err
	}
	client := orgcal.Client{OAuth: s.orgGoogle(s.cfg.AppURL)}
	var cal struct {
		ID string `json:"id"`
	}
	if err = client.Request(ctx, token, "POST", "/calendars", map[string]any{"summary": "CSEED guest live check (temporary)", "timeZone": "America/Los_Angeles"}, &cal); err != nil || cal.ID == "" {
		fmt.Fprintln(out, "FAIL create temporary calendar")
		return errors.New("temporary calendar create failed")
	}
	fmt.Fprintln(out, "PASS create temporary calendar")
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := client.Request(cleanup, token, "DELETE", orgcal.CalendarPath(cal.ID), nil, nil); err != nil {
			fmt.Fprintln(out, "FAIL cleanup temporary calendar")
			result = errors.Join(result, err)
		} else {
			fmt.Fprintln(out, "PASS cleanup temporary calendar")
		}
	}()
	for _, send := range []string{orgcal.SendNone, orgcal.SendAll} {
		err = s.checkCalendarGuestEvent(ctx, client, token, cal.ID, send, out)
		if err != nil {
			return err
		}
	}
	return nil
}
func (s *Server) checkCalendarGuestEvent(ctx context.Context, client orgcal.Client, token, calID, send string, out io.Writer) (result error) {
	eventID := "" // assigned before insert: cleanup also runs after an ambiguous insert response
	defer func() {
		if eventID == "" {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := client.Delete(cleanup, token, "primary", eventID, false); err != nil && !orgcal.IsStatus(err, 404) && !orgcal.IsStatus(err, 410) {
			fmt.Fprintln(out, "FAIL cleanup temporary event")
			result = errors.Join(result, err)
		} else {
			fmt.Fprintln(out, "PASS cleanup temporary event")
		}
	}()
	eventID = "c5eed" + fmt.Sprintf("%x", s.now().UnixNano()) + map[string]string{"none": "0", "all": "1"}[send]
	start := s.now().Add(24 * time.Hour)
	body := orgcal.Event{ID: eventID, Summary: "CSEED guest live check (temporary)", Start: orgcal.Time{DateTime: start.Format(time.RFC3339)}, End: orgcal.Time{DateTime: start.Add(time.Minute).Format(time.RFC3339)}, Attendees: []orgcal.Attendee{{Email: calID}}, Reminders: orgcal.Reminders{Overrides: []orgcal.Reminder{}}}
	g, err := client.Insert(ctx, token, "primary", body, send)
	if err != nil {
		fmt.Fprintln(out, "FAIL invite secondary calendar sendUpdates="+send)
		return err
	}
	// Google propagates attendee copies asynchronously. Match iCalUID via the copy list;
	// event ids are not assumed to be identical across calendars.
	var uid struct {
		UID string `json:"iCalUID"`
	}
	if err = client.Request(ctx, token, "GET", orgcal.CalendarPath("primary")+"/events/"+eventID, nil, &uid); err != nil || uid.UID == "" {
		fmt.Fprintln(out, "FAIL organizer event identity")
		return errors.New("no organizer iCalUID")
	}
	copyID := ""
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for copyID == "" {
		var page orgcal.EventPage
		err = client.Request(ctx, token, "GET", orgcal.CalendarPath(calID)+"/events?iCalUID="+url.QueryEscape(uid.UID), nil, &page)
		if err != nil {
			return err
		}
		for _, v := range page.Items {
			if v.Status != "cancelled" {
				copyID = v.ID
				break
			}
		}
		if copyID != "" {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			fmt.Fprintln(out, "FAIL secondary calendar copy sendUpdates="+send)
			return errors.New("secondary calendar copy did not appear")
		case <-tick.C:
		}
	}
	fmt.Fprintln(out, "PASS secondary calendar copy sendUpdates="+send)
	for i := range g.Attendees {
		if g.Attendees[i].Email == calID {
			personalGuest.Answer(&g.Attendees[i], "accepted")
		}
	}
	if _, err = client.Patch(ctx, token, "primary", g.ID, g.ETag, g, orgcal.SendNone); err != nil {
		fmt.Fprintln(out, "FAIL set calendar attendee response")
		return err
	}
	g, err = client.Get(ctx, token, "primary", eventID)
	if err != nil {
		return err
	}
	for _, a := range g.Attendees {
		if a.Email == calID && a.ResponseStatus == "accepted" {
			fmt.Fprintln(out, "PASS set calendar attendee response sendUpdates="+send)
			return nil
		}
	}
	fmt.Fprintln(out, "FAIL set calendar attendee response sendUpdates="+send)
	return errors.New("calendar attendee response was not retained")
}
