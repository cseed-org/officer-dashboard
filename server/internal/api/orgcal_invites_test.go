package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
)

// Org calendar invites (#187, #188): titles, the guest list block, all-day bodies, the
// sendUpdates policy and roster changes, against the fake Google Calendar.

func (e *testEnv) orgGoogleID(id string) string {
	e.t.Helper()
	v, _ := e.scalar(`SELECT google_event_id FROM org_cal_events WHERE id=?`, id).(string)
	if v == "" {
		e.t.Fatalf("event %s has no Google id", id)
	}
	return v
}

// syncOrg runs one pass now, after the clock moves on by d (0: no move).
func (e *testEnv) syncOrg(d time.Duration) {
	e.t.Helper()
	e.srv.WaitBackground()
	e.clock = e.clock.Add(d)
	if err := e.srv.syncOrgCalendar(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) meeting(body map[string]any) string {
	e.t.Helper()
	r := e.mustOK(e.post("/api/orgcal/events", body, e.officer()))
	e.srv.WaitBackground()
	return r.str("event", "id")
}

func lastWrite(t *testing.T, f *orgFake, method, part string) orgRequest {
	t.Helper()
	all := f.writes(method, part)
	if len(all) == 0 {
		t.Fatalf("no %s %s; requests: %v", method, part, f.requests)
	}
	return all[len(all)-1]
}

func TestOrgInvitesAllDayBodies(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	one := e.meeting(map[string]any{"calendarKey": "internal", "title": "Retreat day", "allDay": true, "startsAt": "2026-11-24", "endsAt": "2026-11-25"})
	three := e.meeting(map[string]any{"calendarKey": "internal", "title": "Hack days", "allDay": true, "startsAt": "2026-11-24", "endsAt": "2026-11-27"})
	weekly := e.meeting(map[string]any{"calendarKey": "internal", "title": "Theme day", "allDay": true, "startsAt": "2026-11-24", "endsAt": "2026-11-25", "rrule": "RRULE:FREQ=WEEKLY;COUNT=4"})
	for id, end := range map[string]string{one: "2026-11-25", three: "2026-11-27", weekly: "2026-11-25"} {
		g, ok := f.event("internal", e.orgGoogleID(id))
		if !ok {
			t.Fatal("not pushed", id)
		}
		if g.Start.Date != "2026-11-24" || g.End.Date != end || g.Start.DateTime != "" || g.End.DateTime != "" {
			t.Fatalf("all-day body %s: %+v %+v", id, g.Start, g.End)
		}
		if (id == weekly) != (g.Start.TimeZone != "") {
			t.Fatalf("time zone on %s: %q (recurring all-day events need one)", id, g.Start.TimeZone)
		}
	}
	// An all-day event made in Google comes back as dates.
	f.mu.Lock()
	f.events["internal"] = append(f.events["internal"], orgcal.Event{ID: "g-allday", ETag: "v1", Summary: "Holiday", Status: "confirmed", Start: orgcal.Time{Date: "2026-12-24"}, End: orgcal.Time{Date: "2026-12-26"}})
	f.mu.Unlock()
	e.syncOrg(6 * time.Minute)
	r := e.mustOK(e.get("/api/orgcal/events?from=2026-12-20&to=2027-01-01&cal=internal", e.officer()))
	if len(r.list("events")) != 1 || r.at("events", 0, "allDay") != true || r.str("events", 0, "startsAt") != "2026-12-24" || r.str("events", 0, "endsAt") != "2026-12-26" {
		t.Fatal(string(r.Raw))
	}
}

func TestOrgInvitesTitlePrefixAndGuestBlock(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	in := e.meeting(map[string]any{"calendarKey": "internal", "title": "Weekly sync", "description": "Agenda in the doc.", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z",
		"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "guest@example.org"}}})
	ex := e.meeting(map[string]any{"calendarKey": "external", "title": "Meeting with Acme", "description": "Bring the deck.", "startsAt": "2026-11-25T18:00:00Z", "endsAt": "2026-11-25T19:00:00Z",
		"invitees": []any{map[string]any{"kind": "email", "ref": "partner@acme.com"}}})
	g, _ := f.event("internal", e.orgGoogleID(in))
	if g.Summary != "[Internal] Weekly sync" {
		t.Fatal(g.Summary)
	}
	want := "Agenda in the doc." + orgBlockMark + "No reply (2): Priya Shah, guest@example.org\n" + orgBlockLink + "http://localhost:8090/calendar?id=" + in + "&m=2026-11"
	if g.Description != want {
		t.Fatalf("description:\n%q\nwant\n%q", g.Description, want)
	}
	if g.GuestsCanInviteOthers == nil || *g.GuestsCanInviteOthers || g.GuestsCanModify == nil || *g.GuestsCanModify {
		t.Fatal("guest permissions must be sent as false", g.GuestsCanInviteOthers, g.GuestsCanModify)
	}
	// External: the neutral club prefix and no guest list, since partners see both (Q-3).
	x, _ := f.event("external", e.orgGoogleID(ex))
	if x.Summary != "[CSEED] Meeting with Acme" || stripOrgBlock(x.Description) != "Bring the deck." || !strings.Contains(x.Description, orgBlockLink) {
		t.Fatalf("external: %q %q", x.Summary, x.Description)
	}
	// A pull strips both, so they never reach the dashboard.
	f.rsvp("internal", e.orgGoogleID(in), "priya@example.org", "accepted")
	f.rsvp("external", e.orgGoogleID(ex), "partner@acme.com", "accepted")
	e.syncOrg(6 * time.Minute)
	r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01", e.officer()))
	for i := range r.list("events") {
		title, desc := r.str("events", i, "title"), r.str("events", i, "description")
		if strings.HasPrefix(title, "[") || strings.Contains(desc, "— — —") {
			t.Fatalf("prefix or block reached the dashboard: %q %q", title, desc)
		}
	}
}

func TestOrgInvitesStripOnlyOurOwnAdditions(t *testing.T) {
	t.Parallel()
	e, _ := orgGoogleEnv(t)
	cs, err := e.db.Read().OrgCalendars(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, byKey := orgCalendarMaps(cs)
	if got := stripOrgTitle(byKey, "internal", "[Internal] [Internal] x"); got != "[Internal] x" {
		t.Fatal(got)
	}
	if got := stripOrgTitle(byKey, "external", "[Internal] x"); got != "[Internal] x" {
		t.Fatal("stripped another calendar's prefix:", got)
	}
	typed := "Notes\n\n— — —\nMy own footer"
	if stripOrgBlock(typed) != typed {
		t.Fatal("a separator someone typed was removed")
	}
	if got := stripOrgBlock("Notes" + orgBlockMark + "Going (1): Ana\n" + orgBlockLink + "x"); got != "Notes" {
		t.Fatal(got)
	}
	if got := stripOrgBlock(orgBlockMark[2:] + orgBlockLink + "x"); got != "" {
		t.Fatalf("block on an empty description: %q", got)
	}
}

func TestOrgInvitesSendUpdatesPolicy(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	who := e.officer()
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true,
		"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	if q := lastWrite(t, f, "POST", "/calendars/internal/events").Query; q != "sendUpdates=all" {
		t.Fatal("insert:", q)
	}
	patch := func(body map[string]any) string {
		t.Helper()
		f.clear()
		e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, body, who))
		e.srv.WaitBackground()
		return lastWrite(t, f, "PATCH", "/calendars/internal/events/").Query
	}
	// The cases share the event, so they run in order: "guest removed" undoes
	// "guest added", and the checks after the loop rely on the final state.
	for _, c := range []struct {
		name string
		body map[string]any
		want string
	}{
		{"description only", map[string]any{"description": "New notes"}, "sendUpdates=none"},
		{"reminders", map[string]any{"reminders": []any{map[string]any{"method": "popup", "minutes": 10}}}, "sendUpdates=none"},
		{"time", map[string]any{"startsAt": "2026-11-24T20:00:00Z", "endsAt": "2026-11-24T21:00:00Z"}, "sendUpdates=all"},
		{"title", map[string]any{"title": "Planning v2"}, "sendUpdates=all"},
		{"location", map[string]any{"location": "Room 4"}, "sendUpdates=all"},
		{"guest added", map[string]any{"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "new@example.org"}}}, "sendUpdates=all"},
		{"guest removed", map[string]any{"invitees": []any{map[string]any{"kind": "email", "ref": "new@example.org"}}}, "sendUpdates=all"},
		{"repeat", map[string]any{"rrule": "RRULE:FREQ=WEEKLY;COUNT=3"}, "sendUpdates=all"},
	} {
		if got := patch(c.body); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	// The same body again is no news.
	if got := patch(map[string]any{"title": "Planning v2"}); got != "sendUpdates=none" {
		t.Error("unchanged save:", got)
	}
	// sendInvites off: people are still added as guests, but nobody is emailed.
	if got := patch(map[string]any{"sendInvites": false, "title": "Quiet"}); got != "sendUpdates=none" {
		t.Error("sendInvites off:", got)
	}
	g, _ := f.event("internal", e.orgGoogleID(id))
	if len(g.Attendees) != 1 || g.Attendees[0].Email != "new@example.org" {
		t.Fatal("guests without invites", g.Attendees)
	}
}

func TestOrgInvitesPeopleDefaultToSendingOnBothCalendars(t *testing.T) {
	t.Parallel()
	e, _ := orgGoogleEnv(t)
	for _, key := range []string{"internal", "external"} {
		r := e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": key, "title": "Default", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"}, e.officer()))
		if r.at("event", "sendInvites") != true {
			t.Fatalf("%s: people's meetings send invites by default: %s", key, r.Raw)
		}
	}
}

func TestOrgInvitesTeamsCalendarEmailAndRoster(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	team := e.scalar(`SELECT subteam_id FROM officer_subteams WHERE user_id='user-priya' LIMIT 1`).(string)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Team sync", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z",
		"invitees": []any{map[string]any{"kind": "subteam", "ref": team}}})
	gid := e.orgGoogleID(id)
	has := func(email string) bool {
		g, _ := f.event("internal", gid)
		for _, a := range g.Attendees {
			if a.Email == email {
				return true
			}
		}
		return false
	}
	if !has("priya@example.org") {
		t.Fatal("team member missing")
	}
	// A calendar email replaces the account email on upcoming invites.
	f.clear()
	r := e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"calendarEmail": "Priya.Cal@Gmail.com"}, e.officer()))
	if r.str("calendarEmail") != "priya.cal@gmail.com" || r.str("effectiveEmail") != "priya.cal@gmail.com" || r.str("accountEmail") != "priya@example.org" {
		t.Fatal(string(r.Raw))
	}
	e.syncOrg(0)
	if !has("priya.cal@gmail.com") || has("priya@example.org") {
		t.Fatal("calendar email not used")
	}
	if q := lastWrite(t, f, "PATCH", gid).Query; q != "sendUpdates=all" {
		t.Fatal("address change must reach the new address:", q)
	}
	if e.auditCount("calendar.email_changed", "user-priya") != 1 {
		t.Fatal("not audited")
	}
	// Back to the account email.
	r = e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"calendarEmail": nil}, e.officer()))
	if r.at("calendarEmail") != nil || r.str("effectiveEmail") != "priya@example.org" {
		t.Fatal(string(r.Raw))
	}
	e.syncOrg(0)
	if !has("priya@example.org") || has("priya.cal@gmail.com") {
		t.Fatal("account email not restored")
	}
	// Deactivation removes them; nobody else is touched when nothing changed.
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	e.syncOrg(0)
	if has("priya@example.org") {
		t.Fatal("deactivated officer still invited")
	}
	f.clear()
	e.syncOrg(0)
	if len(f.writes("PATCH", gid)) != 0 {
		t.Fatal("re-pushed without a change")
	}
}

func TestOrgInvitesPastEventsAreNotRepushedOnRosterChange(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Old", "startsAt": "2026-10-01T18:00:00Z", "endsAt": "2026-10-01T19:00:00Z",
		"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	f.clear()
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"calendarEmail": "priya.cal@gmail.com"}, e.officer()))
	e.syncOrg(0)
	if len(f.writes("PATCH", e.orgGoogleID(id))) != 0 {
		t.Fatal("a past meeting was re-sent")
	}
}

func TestOrgInvitesGuestCap(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	invitees := []any{}
	for i := 0; i < 201; i++ {
		invitees = append(invitees, map[string]any{"kind": "email", "ref": fmt.Sprintf("guest%d@example.org", i)})
	}
	r := e.do("POST", "/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "Huge", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": invitees}, e.officer())
	if r.Status == 200 {
		// The API caps the list itself; a team can still expand past 200 at push time.
		t.Fatal("201 invitees accepted")
	}
	team := e.scalar(`SELECT subteam_id FROM officer_subteams WHERE user_id='user-priya' LIMIT 1`).(string)
	for i := 0; i < 200; i++ {
		uid := fmt.Sprintf("bulk-%d", i)
		e.exec(`INSERT INTO users(id,discord_id,name,email,role,is_owner,active) VALUES(?,?,?,?, 'officer',0,1)`, uid, fmt.Sprintf("2%017d", i), "Bulk", uid+"@example.org")
		e.exec(`INSERT INTO officer_subteams(user_id,subteam_id) VALUES(?,?)`, uid, team)
	}
	f.clear()
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Team", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "subteam", "ref": team}}})
	if len(f.writes("POST", "/calendars/internal/events")) != 0 {
		t.Fatal("sent past the 200-guest limit")
	}
	if msg, _ := e.scalar(`SELECT last_error FROM org_cal_outbox WHERE event_id=?`, id).(string); !strings.Contains(msg, "More than 200 guests") {
		t.Fatal("no clear error:", msg)
	}
}

// Turning invitations on for a meeting Google already has announces it once: to guests added
// while they were off, and to the guests of a meeting imported from Google.
func TestOrgInvitesTurnedOnLaterAnnounceOnce(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	who := e.officer()
	query := func(id string, body map[string]any) string {
		t.Helper()
		f.clear()
		e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, body, who))
		e.srv.WaitBackground()
		return lastWrite(t, f, "PATCH", "/calendars/internal/events/").Query
	}
	guest := []any{map[string]any{"kind": "email", "ref": "guest@example.org"}}
	made := e.meeting(map[string]any{"calendarKey": "internal", "title": "Made quietly", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": false, "invitees": guest})
	f.mu.Lock()
	f.events["internal"] = append(f.events["internal"], orgcal.Event{ID: "g-import", ETag: "v1", Summary: "Made in Google", Status: "confirmed", Start: orgcal.Time{DateTime: "2026-11-25T18:00:00Z"}, End: orgcal.Time{DateTime: "2026-11-25T19:00:00Z"}, Attendees: []orgcal.Attendee{{Email: "guest@example.org", ResponseStatus: "needsAction"}}})
	f.mu.Unlock()
	e.syncOrg(6 * time.Minute)
	imported := e.scalar(`SELECT id FROM org_cal_events WHERE google_event_id='g-import'`).(string)
	for name, id := range map[string]string{"made here": made, "imported": imported} {
		if got := query(id, map[string]any{"sendInvites": true}); got != "sendUpdates=all" {
			t.Errorf("%s, turned on: %s", name, got)
		}
		if got := query(id, map[string]any{"description": "Notes"}); got != "sendUpdates=none" {
			t.Errorf("%s, next quiet edit: %s", name, got)
		}
		// Off and on again with nothing new: the guests already know.
		query(id, map[string]any{"sendInvites": false})
		if got := query(id, map[string]any{"sendInvites": true}); got != "sendUpdates=none" {
			t.Errorf("%s, off and on again: %s", name, got)
		}
	}
	// A row pushed before invites were tracked has neither fingerprint: its next push is silent.
	legacy := e.meeting(map[string]any{"calendarKey": "internal", "title": "Before tracking", "startsAt": "2026-11-26T18:00:00Z", "endsAt": "2026-11-26T19:00:00Z", "sendInvites": true, "invitees": guest})
	e.exec(`UPDATE org_cal_events SET pushed_hash=NULL,invite_hash=NULL WHERE id=?`, legacy)
	if got := query(legacy, map[string]any{"description": "Notes"}); got != "sendUpdates=none" {
		t.Error("a row from before tracking emailed everybody:", got)
	}
}

// An answer or a delivery change waiting with a real edit doesn't silence the edit.
func TestOrgInvitesPendingAnswerKeepsTheAnnouncement(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	priya := e.as("user-priya")
	guests := []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "guest@example.org"}}
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true, "invitees": guests})
	gid := e.orgGoogleID(id)
	// held queues everything, then sends it in one pass.
	held := func(queue func()) []orgRequest {
		t.Helper()
		e.srv.WaitBackground()
		f.clear()
		e.srv.orgMu.Lock()
		queue()
		e.srv.WaitBackground()
		e.srv.orgMu.Unlock()
		e.syncOrg(0)
		return append(f.writes("PATCH", gid), f.writes("POST", "/calendars/internal/events")...)
	}
	answer := func(status string) {
		e.mustOK(e.post("/api/orgcal/events/"+id+"/rsvp", map[string]any{"status": status}, priya))
	}
	edit := func(body map[string]any) { e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, body, priya)) }
	mode := func(m string) { e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": m}, priya)) }
	for _, c := range []struct {
		name  string
		queue func()
		want  string
	}{
		{"answer alone", func() { answer("accepted") }, "sendUpdates=none"},
		{"answer, then a new time", func() {
			answer("tentative")
			edit(map[string]any{"startsAt": "2026-11-24T20:00:00Z", "endsAt": "2026-11-24T21:00:00Z"})
		}, "sendUpdates=all"},
		{"a quiet edit, then an answer", func() { edit(map[string]any{"description": "Notes"}); answer("accepted") }, "sendUpdates=none"},
		{"a new guest, then an answer", func() {
			edit(map[string]any{"invitees": append(guests, map[string]any{"kind": "email", "ref": "new@example.org"})})
			answer("accepted")
		}, "sendUpdates=all"},
		{"delivery change alone", func() { mode("calendar") }, "sendUpdates=none"},
		{"delivery change and a new place", func() { mode("invites"); edit(map[string]any{"location": "Room 4"}) }, "sendUpdates=all"},
	} {
		w := held(c.queue)
		if len(w) != 1 || w[0].Query != c.want {
			t.Errorf("%s: %d writes %+v, want one %s", c.name, len(w), w, c.want)
		}
		e.syncOrg(0)
		if got := f.writes("PATCH", gid); len(got) != 1 {
			t.Errorf("%s: sent again: %d", c.name, len(got))
		}
	}
	// The first push of a new meeting is an invitation, whoever already answered here.
	w := held(func() {
		r := e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "New", "startsAt": "2026-11-25T18:00:00Z", "endsAt": "2026-11-25T19:00:00Z", "sendInvites": true, "invitees": guests}, priya))
		id = r.str("event", "id")
		answer("accepted")
	})
	if len(w) != 1 || w[0].Method != "POST" || w[0].Query != "sendUpdates=all" {
		t.Errorf("new meeting with an answer: %+v", w)
	}
}

// Switching delivery is no news to the guests, also for an officer invited twice: by name and
// by address.
func TestOrgInvitesDeliverySwitchOfADoubleInvite(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, personalOn)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true,
		"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "Priya@example.org"}, map[string]any{"kind": "email", "ref": "guest@example.org"}}})
	gid := e.orgGoogleID(id)
	for _, mode := range []string{"calendar", "invites"} {
		f.clear()
		e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": mode}, e.as("user-priya")))
		e.srv.WaitBackground()
		e.syncOrg(0)
		w := f.writes("PATCH", gid)
		if len(w) == 0 {
			t.Errorf("to %s: nothing sent", mode)
		}
		for _, r := range w {
			if r.Query != "sendUpdates=none" {
				t.Errorf("to %s: %s", mode, r.Query)
			}
		}
	}
}

// A meeting from before invites were tracked stays silent, except for a new guest, also when an
// answer waits with it.
func TestOrgInvitesBeforeTrackingAnnounceANewGuest(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	guests := []any{map[string]any{"kind": "user", "ref": "user-priya"}}
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true, "invitees": guests})
	for _, c := range []struct {
		invitees []any
		want     string
	}{{guests, "sendUpdates=none"}, {append(guests, map[string]any{"kind": "email", "ref": "new@example.org"}), "sendUpdates=all"}} {
		e.srv.WaitBackground()
		e.exec(`UPDATE org_cal_events SET pushed_hash=NULL,invite_hash=NULL WHERE id=?`, id)
		f.clear()
		e.srv.orgMu.Lock()
		e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"invitees": c.invitees, "description": c.want}, e.officer()))
		e.mustOK(e.post("/api/orgcal/events/"+id+"/rsvp", map[string]any{"status": "accepted"}, e.as("user-priya")))
		e.srv.WaitBackground()
		e.srv.orgMu.Unlock()
		e.syncOrg(0)
		if got := lastWrite(t, f, "PATCH", "/calendars/internal/events/").Query; got != c.want {
			t.Errorf("%d invitees: %s, want %s", len(c.invitees), got, c.want)
		}
	}
}

// An edit made in Google is Google's news: an answer or a delivery switch after it emails nobody.
// What was changed here and not told yet still is.
func TestOrgInvitesAfterAnEditMadeInGoogle(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (e *testEnv, f *orgFake, id string, rename func()) {
		e, f = orgGoogleEnv(t, personalOn)
		id = e.meeting(map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true,
			"invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}, map[string]any{"kind": "email", "ref": "guest@example.org"}}})
		gid := e.orgGoogleID(id)
		return e, f, id, func() {
			f.edit("internal", gid, func(g *orgcal.Event) { g.Summary = "[Internal] Renamed in Google" })
			e.srv.orgNextPull = time.Time{}
			e.syncOrg(0)
			f.clear()
		}
	}
	sent := func(t *testing.T, e *testEnv, f *orgFake, want string) {
		t.Helper()
		e.srv.WaitBackground()
		e.syncOrg(2 * time.Hour)
		w := f.writes("PATCH", "/calendars/internal/events/")
		if len(w) == 0 || w[0].Query != want {
			t.Errorf("want one %s first: %+v", want, w)
		}
		for _, r := range w[min(1, len(w)):] {
			if r.Query != "sendUpdates=none" {
				t.Errorf("emailed again: %+v", r)
			}
		}
		f.clear()
	}
	t.Run("answer, then delivery switch", func(t *testing.T) {
		e, f, id, rename := setup(t)
		rename()
		if e.scalar(`SELECT title FROM org_cal_events WHERE id=?`, id) != "Renamed in Google" {
			t.Fatal("not pulled")
		}
		e.mustOK(e.post("/api/orgcal/events/"+id+"/rsvp", map[string]any{"status": "accepted"}, e.as("user-priya")))
		sent(t, e, f, "sendUpdates=none")
		calendarOfficer(t, e)
		sent(t, e, f, "sendUpdates=none")
	})
	t.Run("unsent edit", func(t *testing.T) {
		e, f, id, rename := setup(t)
		f.mu.Lock()
		f.failWith, f.failWithReason = 503, "backendError"
		f.mu.Unlock()
		e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"location": "Room 4"}, e.officer()))
		e.srv.WaitBackground()
		e.exec(`UPDATE org_cal_outbox SET next_attempt_at=?`, e.clock.Add(time.Hour).UnixMilli()) // the pull comes first
		rename()
		sent(t, e, f, "sendUpdates=all")
	})
	t.Run("edit sent quietly", func(t *testing.T) {
		e, f, id, rename := setup(t)
		e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"location": "Room 4", "sendInvites": false}, e.officer()))
		e.srv.WaitBackground()
		rename()
		e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"sendInvites": true}, e.officer()))
		sent(t, e, f, "sendUpdates=all")
	})
}
