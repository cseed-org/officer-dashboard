package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPersonalCalendarDefaultAndChoice(t *testing.T) {
	e := newEnv(t, personalOn)
	who := e.as("user-priya")
	r := e.mustOK(e.get("/api/me/calendar", who))
	if r.str("mode") != "invites" {
		t.Fatal(string(r.Raw))
	}
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, who))
	r = e.mustOK(e.get("/api/me/calendar", who))
	if r.str("mode") != "calendar" || r.str("calendarState") != "creating" {
		t.Fatal(string(r.Raw))
	}
	expectStatus(t, "invalid mode", e.do("PUT", "/api/me/calendar", map[string]any{"mode": "other"}, who), 400)
	expectStatus(t, "admin gate", e.get("/api/settings/officer-calendars", who), 403)
}

func TestPersonalCalendarSwitchAndRSVP(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Mode switch", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true, "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	gid := e.orgGoogleID(id)
	f.rsvp("internal", gid, "priya@example.org", "accepted")
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, e.as("user-priya")))
	e.srv.WaitBackground()
	r := e.mustOK(e.get("/api/me/calendar", e.as("user-priya")))
	if r.str("calendarState") != "ready" {
		t.Fatal(string(r.Raw))
	}
	g, _ := f.event("internal", gid)
	if len(g.Attendees) != 1 || !strings.HasSuffix(g.Attendees[0].Email, "@group.calendar.google.com") || g.Attendees[0].ResponseStatus != "accepted" {
		t.Fatal(g.Attendees)
	}
	if w := lastWrite(t, f, "PATCH", gid); w.Query != "sendUpdates=none" {
		t.Fatal(w.Query)
	}
	e.mustOK(e.post("/api/orgcal/events/"+id+"/rsvp", map[string]any{"status": "tentative"}, e.as("user-priya")))
	e.srv.WaitBackground()
	g, _ = f.event("internal", gid)
	if g.Attendees[0].ResponseStatus != "tentative" {
		t.Fatal(g.Attendees)
	}
	f.rsvp("internal", gid, g.Attendees[0].Email, "declined")
	e.syncOrg(6 * time.Minute)
	r = e.mustOK(e.get("/api/orgcal/events?from=2026-11-24&to=2026-11-25", e.as("user-priya")))
	if r.str("events", 0, "myStatus") != "declined" || r.str("events", 0, "invitees", 0, "kind") != "user" {
		t.Fatal(string(r.Raw))
	}
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "invites"}, e.as("user-priya")))
	e.srv.WaitBackground()
	g, _ = f.event("internal", gid)
	if len(g.Attendees) != 1 || g.Attendees[0].Email != "priya@example.org" || g.Attendees[0].ResponseStatus != "declined" {
		t.Fatal(g.Attendees)
	}
	if w := lastWrite(t, f, "PATCH", gid); w.Query != "sendUpdates=none" {
		t.Fatal(w.Query)
	}
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, e.as("user-priya")))
	e.srv.WaitBackground()
	expectStatus(t, "not invited", e.post("/api/orgcal/events/"+id+"/rsvp", map[string]any{"status": "accepted"}, e.as("user-leadership")), 403)
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": false}, e.as("user-leadership")))
	e.srv.WaitBackground()
	pc, err := e.db.Read().OfficerCalendar(context.Background(), "user-priya")
	if err != nil || pc.State != "offboarded" {
		t.Fatal("offboarding did not immediately reconcile", pc, err)
	}
	e.syncOrg(time.Minute)
	if len(f.writes("DELETE", "/acl/")) == 0 {
		t.Fatal("not unshared")
	}
	e.syncOrg(29 * 24 * time.Hour)
	if n := e.scalar(`SELECT count(*) FROM officer_calendars WHERE state='deleted'`); n != int64(0) {
		t.Fatal("deleted early")
	}
	e.clock = e.clock.Add(24 * time.Hour)
	if err := e.srv.syncOrgCalendar(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := e.scalar(`SELECT count(*) FROM officer_calendars WHERE state='deleted'`); n != int64(1) {
		t.Fatal(n)
	}
	if e.auditCount("calendar.unshared", "user-priya") != 1 || e.auditCount("calendar.deleted", "user-priya") != 1 {
		t.Fatal("missing lifecycle audits")
	}
}

func TestPersonalCalendarTeamAndAllExpansion(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, e.as("user-priya")))
	e.srv.WaitBackground()
	pc, err := e.db.Read().OfficerCalendar(context.Background(), "user-priya")
	if err != nil {
		t.Fatal(err)
	}
	for _, invite := range []map[string]any{{"kind": "subteam", "ref": "team-events"}, {"kind": "all", "ref": ""}} {
		id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Group", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{invite}})
		g, _ := f.event("internal", e.orgGoogleID(id))
		found := false
		for _, a := range g.Attendees {
			if a.Email == "priya@example.org" {
				t.Fatal("email invited in calendar mode")
			}
			if a.Email == *pc.GoogleCalendarID {
				found = true
			}
		}
		if !found {
			t.Fatal("calendar guest missing", invite, g.Attendees)
		}
	}
}

func TestPersonalCalendarRenameReshareRepairAndDailyReconcile(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	who := e.as("user-priya")
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, who))
	e.srv.WaitBackground()
	pc, err := e.db.Read().OfficerCalendar(context.Background(), "user-priya")
	if err != nil {
		t.Fatal(err)
	}
	cal := *pc.GoogleCalendarID
	e.exec(`UPDATE users SET name='Priya New' WHERE id='user-priya'`)
	e.syncOrg(time.Minute)
	f.mu.Lock()
	name := f.personal[cal]["summary"]
	f.mu.Unlock()
	if name != "CSEED – Priya New" {
		t.Fatal(name)
	}
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"calendarEmail": "new@example.org"}, who))
	e.srv.WaitBackground()
	f.mu.Lock()
	acl := f.personalACL[cal]
	delete(f.personalACL, cal)
	f.mu.Unlock()
	if acl.Scope.Value != "new@example.org" || acl.Role != "reader" {
		t.Fatal(acl)
	}
	e.syncOrg(24 * time.Hour)
	f.mu.Lock()
	acl, ok := f.personalACL[cal]
	delete(f.personal, cal)
	f.mu.Unlock()
	if !ok || acl.Role != "reader" {
		t.Fatal("ACL not repaired")
	}
	e.mustOK(e.post("/api/settings/officer-calendars/user-priya/repair", nil, e.as("user-leadership")))
	e.srv.WaitBackground()
	pc, err = e.db.Read().OfficerCalendar(context.Background(), "user-priya")
	if err != nil || pc.State != "ready" {
		t.Fatal(pc, err)
	}
	f.clear()
	e.syncOrg(time.Minute)
	if len(f.writes("POST", "/calendars")) != 0 {
		t.Fatal("created duplicate calendar")
	}
}

func TestPersonalCalendarQuotaAndBackoff(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	f.mu.Lock()
	f.failACLInsert = true
	f.mu.Unlock()
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, e.as("user-priya")))
	e.srv.WaitBackground()
	r := e.mustOK(e.get("/api/me/calendar", e.as("user-priya")))
	if r.str("calendarState") != "problem" {
		t.Fatal(string(r.Raw))
	}
	f.clear()
	if err := e.srv.syncOrgCalendar(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.writes("POST", "/acl")) != 0 {
		t.Fatal("ignored retry backoff")
	}
	e.srv.orgRunMu.Lock()
	e.srv.orgQuotaUntil = e.clock.Add(time.Hour)
	e.srv.orgRunMu.Unlock()
	e.clock = e.clock.Add(2 * time.Minute)
	e.mustOK(e.post("/api/settings/officer-calendars/user-priya/repair", nil, e.as("user-leadership")))
	e.srv.WaitBackground()
	if len(f.writes("POST", "/acl")) != 0 {
		t.Fatal("repair ignored quota holdback")
	}
	f.mu.Lock()
	f.failACLInsert = false
	f.mu.Unlock()
	e.syncOrg(time.Hour)
	r = e.mustOK(e.get("/api/me/calendar", e.as("user-priya")))
	if r.str("calendarState") != "ready" {
		t.Fatal(string(r.Raw))
	}
}

func TestPersonalCalendarOnboardingChoice(t *testing.T) {
	e := newEnv(t, personalOn)
	e.exec(`UPDATE users SET onboarding_version=0 WHERE id='user-priya'`)
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, e.as("user-priya")))
	if v := e.mustOK(e.get("/api/me/calendar", e.as("user-priya"))).str("mode"); v != "calendar" {
		t.Fatal(v)
	}
}

func TestPersonalCalendarExplicitEmailKeepsItsAnswer(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Email guest", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "email", "ref": "priya@example.org"}}})
	gid := e.orgGoogleID(id)
	f.rsvp("internal", gid, "priya@example.org", "accepted")
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, e.as("user-priya")))
	e.srv.WaitBackground()
	g, _ := f.event("internal", gid)
	if len(g.Attendees) != 1 || g.Attendees[0].Email != "priya@example.org" || g.Attendees[0].ResponseStatus != "accepted" {
		t.Fatal(g.Attendees)
	}
	e.mustOK(e.post("/api/orgcal/events/"+id+"/rsvp", map[string]any{"status": "tentative"}, e.as("user-priya")))
	e.srv.WaitBackground()
	g, _ = f.event("internal", gid)
	if g.Attendees[0].ResponseStatus != "tentative" {
		t.Fatal(g.Attendees)
	}
}

func TestOrgQuotaHoldbackStillPulls(t *testing.T) {
	e, f := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Held writes", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	e.srv.orgRunMu.Lock()
	e.srv.orgQuotaUntil = e.clock.Add(time.Hour)
	e.srv.orgRunMu.Unlock()
	f.rsvp("internal", e.orgGoogleID(id), "priya@example.org", "accepted")
	e.syncOrg(6 * time.Minute)
	r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-24&to=2026-11-25", e.as("user-priya")))
	if r.str("events", 0, "myStatus") != "accepted" {
		t.Fatal("quota holdback stopped the pull:", string(r.Raw))
	}
}

func TestOrgRSVPRefusesAgents(t *testing.T) {
	e, _ := orgGoogleEnv(t)
	id := e.meeting(map[string]any{"calendarKey": "internal", "title": "Agent answer", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "user", "ref": "user-priya"}}})
	u, err := e.db.Read().UserByID(context.Background(), "user-priya")
	if err != nil {
		t.Fatal(err)
	}
	// The principal MCP dispatches with when an agent acts as the officer.
	mux := http.NewServeMux()
	e.srv.routes(mux)
	req := httptest.NewRequest("POST", "http://localhost:8090/api/orgcal/events/"+id+"/rsvp", strings.NewReader(`{"status":"accepted"}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), principalKey{}, principal{user: u, agentID: "grant-1"}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 403 || e.auditCount("orgcal.rsvp_changed", id) != 0 {
		t.Fatal(rec.Code, rec.Body)
	}
	e.mustOK(e.post("/api/orgcal/events/"+id+"/rsvp", map[string]any{"status": "accepted"}, e.as("user-priya")))
}

func TestPersonalCalendarMarkerRecoveryAndCaseOnlyEmail(t *testing.T) {
	e, f := orgGoogleEnv(t, personalOn)
	e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"mode": "calendar"}, e.as("user-priya")))
	e.srv.WaitBackground()
	// A create whose local commit was lost, and a share recorded in another case.
	e.exec(`UPDATE officer_calendars SET google_calendar_id=NULL, shared_to=upper(shared_to), next_attempt_at=0 WHERE user_id='user-priya'`)
	f.clear()
	e.syncOrg(time.Minute)
	if len(f.writes("POST", "/calendars")) != 0 || len(f.writes("DELETE", "/acl/")) != 0 {
		t.Fatal("recreated or reshared the calendar")
	}
	if e.auditCount("calendar.created", "user-priya") != 1 || e.auditCount("calendar.recovered", "user-priya") != 1 {
		t.Fatal("recovery audited as a create")
	}
}
