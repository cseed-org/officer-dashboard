package api

import (
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
)

// "[Tentative] " in a Google title marks a date range, never a series.

// tentativeSeries puts a repeating all-day event with that title on the Internal calendar
// in Google, with one occurrence moved, and reads it. It returns the local row.
func tentativeSeries(t *testing.T) (*testEnv, *orgFake, string) {
	t.Helper()
	e, f := orgGoogleEnv(t)
	original := orgcal.Time{Date: "2026-11-10"}
	f.mu.Lock()
	f.events["internal"] = []orgcal.Event{
		{ID: "series", ETag: "v1", Summary: "[Tentative] Retreat", Status: "confirmed", Start: orgcal.Time{Date: "2026-11-03"}, End: orgcal.Time{Date: "2026-11-04"}, Recurrence: []string{"RRULE:FREQ=WEEKLY;COUNT=3"}},
		{ID: "series_20261110", ETag: "v1", Summary: "[Tentative] Retreat", Status: "confirmed", RecurringEventID: "series", OriginalStartTime: &original, Start: orgcal.Time{Date: "2026-11-12"}, End: orgcal.Time{Date: "2026-11-13"}},
	}
	f.mu.Unlock()
	e.syncOrg(0)
	id, _ := e.scalar(`SELECT id FROM org_cal_events WHERE google_event_id='series'`).(string)
	if id == "" {
		t.Fatal("not imported")
	}
	return e, f, id
}

func TestOrgPulledSeriesIsNeverTentative(t *testing.T) {
	t.Parallel()
	e, _, id := tentativeSeries(t)
	if e.scalar(`SELECT starts_at FROM org_cal_events WHERE id=?`, id) != "2026-11-03" {
		t.Error("the series lost its start")
	}
	r := e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01&cal=internal", e.officer())
	if r.Status != 200 {
		t.Fatal(r.Status, string(r.Raw))
	}
	days := []string{}
	for i := range r.list("events") {
		days = append(days, r.str("events", i, "startsAt"))
	}
	if got := strings.Join(days, ","); got != "2026-11-03,2026-11-17,2026-11-12" {
		t.Fatal("occurrences:", got)
	}
	// Its other fields stay editable, though nobody may type such a title.
	e.mustOK(e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"title": "[Tentative] Retreat", "location": "Lodge"}, e.officer()))
}

// A row an older version stored without a start lists as its date range.
func TestOrgListSurvivesASeriesWithoutAStart(t *testing.T) {
	t.Parallel()
	e, f, id := tentativeSeries(t)
	e.exec(`UPDATE org_cal_events SET title='Retreat',starts_at=NULL,ends_at=NULL,tentative_from='2026-11-03',tentative_to='2026-11-03' WHERE id=?`, id)
	e.meeting(map[string]any{"calendarKey": "internal", "title": "Other", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"})
	r := e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01&cal=internal", e.officer())
	if r.Status != 200 || len(r.list("events")) != 2 {
		t.Fatal(r.Status, string(r.Raw))
	}
	// The next change in Google gives it its start back.
	f.edit("internal", "series", func(g *orgcal.Event) { g.Location = "Lodge" })
	e.syncOrg(6 * time.Minute)
	if e.scalar(`SELECT starts_at FROM org_cal_events WHERE id=?`, id) != "2026-11-03" {
		t.Fatal("still without a start")
	}
}

func TestOrgTentativeTitlePrefixIsReserved(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	body := map[string]any{"calendarKey": "internal", "title": "Plan", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"}
	id := e.mustOK(e.post("/api/orgcal/events", body, e.officer())).str("event", "id")
	for _, title := range []string{"[Tentative] Plan", "  [Tentative] Plan"} {
		body["title"] = title
		expectStatus(t, "create "+title, e.post("/api/orgcal/events", body, e.officer()), 400)
		expectStatus(t, "rename "+title, e.do("PATCH", "/api/orgcal/events/"+id, map[string]any{"title": title}, e.officer()), 400)
	}
	body["title"] = "Tentative plan"
	e.mustOK(e.post("/api/orgcal/events", body, e.officer()))
}
