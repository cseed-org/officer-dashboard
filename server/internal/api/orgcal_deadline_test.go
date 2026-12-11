package api

import (
	"testing"

	"officerdashboard/internal/store"
)

// A deadline is a manual org calendar item due on one all-day date; meetings stay the default.
func TestOrgCalendarDeadlines(t *testing.T) {
	e := newEnv(t)
	who := e.officer()

	r := e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "Weekly sync", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"}, who))
	if r.str("event", "kind") != "meeting" {
		t.Fatalf("a meeting by default: %s", r.Raw)
	}

	r = e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "kind": "deadline", "title": "Grant report", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true, "sendInvites": false}, who))
	id := r.str("event", "id")
	if r.str("event", "kind") != "deadline" || r.str("event", "startsAt") != "2026-11-25" {
		t.Fatal(string(r.Raw))
	}
	listed := e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01", who))
	found := false
	for _, v := range listed.list("events") {
		if item := v.(map[string]any); item["id"] == id {
			found = item["kind"] == "deadline"
		}
	}
	if !found {
		t.Fatal("deadline not listed as one:", string(listed.Raw))
	}

	// Moving it keeps it a deadline; a title-only edit keeps the kind.
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"startsAt": "2026-11-27", "endsAt": "2026-11-28"}, who))
	r = e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"title": "Grant report (final)"}, who))
	if r.str("event", "kind") != "deadline" || r.str("event", "startsAt") != "2026-11-27" {
		t.Fatal(string(r.Raw))
	}

	for name, body := range map[string]map[string]any{
		"timed":     {"calendarKey": "internal", "kind": "deadline", "title": "x", "startsAt": "2026-11-25T18:00:00Z", "endsAt": "2026-11-25T19:00:00Z"},
		"two days":  {"calendarKey": "internal", "kind": "deadline", "title": "x", "startsAt": "2026-11-25", "endsAt": "2026-11-27", "allDay": true},
		"tentative": {"calendarKey": "internal", "kind": "deadline", "title": "x", "tentativeFrom": "2026-11-25", "tentativeTo": "2026-11-28"},
		"unknown":   {"calendarKey": "internal", "kind": "reminder", "title": "x", "startsAt": "2026-11-25", "endsAt": "2026-11-26", "allDay": true},
	} {
		if got := e.post("/api/orgcal/events", body, who); got.Status != 400 {
			t.Fatalf("%s: %d %s", name, got.Status, got.Raw)
		}
	}
	// A deadline can't become a timed item without becoming a meeting.
	if got := e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"startsAt": "2026-11-27T18:00:00Z", "endsAt": "2026-11-27T19:00:00Z"}, who); got.Status != 400 {
		t.Fatalf("timed deadline: %d %s", got.Status, got.Raw)
	}
	r = e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"kind": "meeting", "startsAt": "2026-11-27T18:00:00Z", "endsAt": "2026-11-27T19:00:00Z"}, who))
	if r.str("event", "kind") != "meeting" {
		t.Fatal(string(r.Raw))
	}
}

func TestOrgKindValidation(t *testing.T) {
	day, next, later := "2026-11-25", "2026-11-26", "2026-11-27"
	ok := store.OrgEvent{Kind: "deadline", StartsAt: &day, EndsAt: &next, AllDay: true}
	if err := validateOrgKind(&ok); err != nil {
		t.Fatal(err)
	}
	long := store.OrgEvent{Kind: "deadline", StartsAt: &day, EndsAt: &later, AllDay: true}
	if validateOrgKind(&long) == nil {
		t.Fatal("a deadline across two days passed")
	}
	blank := store.OrgEvent{}
	if err := validateOrgKind(&blank); err != nil || blank.Kind != "meeting" {
		t.Fatal(blank.Kind, err)
	}
}
