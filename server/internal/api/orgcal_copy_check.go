package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// copyCheckSettle is how long the check watches for the copy spreading to a guest.
var copyCheckSettle = 15 * time.Second

// CheckCalendarCopy proves the CSEED calendar copy path against the live Google account
// (D-37). It is operator-invoked only and never called by the sync loop; its command
// refuses production builds. It writes through writeCopy, as the sync does, to a temporary
// calendar. The guests are the org account itself and a reserved example.com address; no
// officer is invited and import notifies nobody.
func (s *Server) CheckCalendarCopy(ctx context.Context, out io.Writer) (result error) {
	pass := func(line string) { fmt.Fprintln(out, "PASS "+line) }
	fail := func(line string, err error) error {
		fmt.Fprintln(out, "FAIL "+line)
		if err == nil {
			err = errors.New(line)
		}
		return err
	}
	if !DevBuild {
		return errors.New("calendar-copy-check requires a dev build")
	}
	token, err := s.orgAccess(ctx)
	if err != nil {
		return fail("connected org account", err)
	}
	account, err := s.db.Read().OrgGoogleAccount(ctx)
	if err != nil {
		return fail("connected org account", err)
	}
	client := orgcal.Client{OAuth: s.orgGoogle(s.cfg.AppURL)}
	var cal struct {
		ID string `json:"id"`
	}
	if err = client.Request(ctx, token, "POST", "/calendars", map[string]any{"summary": "CSEED copy live check (temporary)", "timeZone": "America/Los_Angeles"}, &cal); err != nil || cal.ID == "" {
		return fail("create temporary calendar", err)
	}
	pass("create temporary calendar")
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := client.Request(cleanup, token, "DELETE", orgcal.CalendarPath(cal.ID), nil, nil); err != nil {
			result = errors.Join(result, fail("cleanup temporary calendar", err))
		} else {
			pass("cleanup temporary calendar")
		}
	}()

	const guest = "copy-check@example.com"
	start := s.now().Add(24 * time.Hour).Truncate(time.Minute)
	uid := fmt.Sprintf("c5eedc0p%x@cseed-copy", uint64(s.now().UnixNano()))
	var eventID string
	people := []store.OrgAttendee{{Email: account.Email}, {Email: guest}}
	dropped := false
	write := func(guestStatus string, seq int64) (orgcal.Event, error) {
		status := map[string]string{account.Email: "accepted", guest: guestStatus}
		w := copyWant{row: store.OfficerCopy{CalendarID: cal.ID}, body: copyEvent{ICalUID: uid, Sequence: seq}}
		w.body.Summary = "CSEED copy live check (temporary)"
		w.body.Description = strings.TrimPrefix(orgBlockMark, "\n\n") + orgRSVPBlock(people, status, strings.TrimRight(s.cfg.AppURL, "/")+"/calendar")
		w.body.Start = orgcal.Time{DateTime: start.Format(time.RFC3339)}
		w.body.End = orgcal.Time{DateTime: start.Add(time.Minute).Format(time.RFC3339)}
		w.body.Status = "confirmed"
		w.body.Reminders = orgcal.Reminders{Overrides: []orgcal.Reminder{}}
		w.body.Organizer = &orgcal.Person{Email: account.Email}
		for _, p := range people {
			w.body.Attendees = append(w.body.Attendees, orgcal.Attendee{Email: p.Email, ResponseStatus: status[p.Email]})
		}
		out, d, err := s.writeCopy(ctx, client, token, w)
		dropped = d
		return out, err
	}
	// check reads the copy back: guests with their answers, or (Google refused guests) the
	// description fallback naming them.
	check := func(label, guestStatus, block string) error {
		g, err := client.Get(ctx, token, cal.ID, eventID)
		if err != nil {
			return fail(label, err)
		}
		if dropped {
			if len(g.Attendees) == 0 && strings.Contains(g.Description, block) {
				pass(label + " (Google refused guests: description fallback)")
				return nil
			}
			return fail(label+" (description fallback)", nil)
		}
		got := orgAttendeeStatus(g.Attendees)
		if got[guest] == guestStatus && got[strings.ToLower(account.Email)] == "accepted" {
			pass(label)
			return nil
		}
		return fail(label, fmt.Errorf("guest answers read back as %v", got))
	}

	// The temporary calendar also covers cleanup after an ambiguous import response.
	defer func() {
		if eventID == "" {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := client.Delete(cleanup, token, cal.ID, eventID, false); err != nil {
			result = errors.Join(result, fail("cleanup temporary copy", err))
		} else {
			pass("cleanup temporary copy")
		}
	}()
	seq := s.now().Unix()
	created, err := write("tentative", seq)
	if err != nil {
		return fail("import private copy with guests", err)
	}
	eventID = created.ID
	pass("import private copy with guests")
	if err = check("copy keeps guest answers", "tentative", "Maybe (1): "+guest); err != nil {
		return err
	}
	if _, err = write("declined", seq+1); err != nil {
		return fail("update copy", err)
	}
	if err = check("update copy guest answers", "declined", "Not going (1): "+guest); err != nil {
		return err
	}
	// A copy must stay private: the org account is a guest, so its own calendar shows
	// whether Google spread the copy to its guests.
	deadline := time.Now().Add(copyCheckSettle)
	for {
		var page orgcal.EventPage
		if err = client.Request(ctx, token, "GET", orgcal.CalendarPath("primary")+"/events?iCalUID="+url.QueryEscape(uid), nil, &page); err != nil {
			return fail("copy stays off guests' calendars", err)
		}
		for _, v := range page.Items {
			if v.Status != "cancelled" {
				_ = client.Delete(ctx, token, "primary", v.ID, false)
				return fail("copy stays off guests' calendars", nil)
			}
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	pass("copy stays off guests' calendars")
	return nil
}
