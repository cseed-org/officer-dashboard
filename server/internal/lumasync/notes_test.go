package lumasync

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/lumasync/lumamock"
	"officerdashboard/internal/store"
)

// secretNotes are the officers' notes of every test event: no request to Luma may hold them.
const secretNotes = "INTERNAL-NOTES: the speaker fee is not public"

func noNotes(t *testing.T, mock *lumamock.Server) {
	t.Helper()
	raw, err := json.Marshal(mock.Bodies)
	if err != nil {
		t.Fatal(err)
	}
	if len(mock.Bodies) == 0 {
		t.Fatal("nothing was sent to Luma, so this proves nothing")
	}
	if strings.Contains(string(raw), "INTERNAL-NOTES") {
		t.Fatalf("the notes went to Luma: %s", raw)
	}
}

// Creating, retrying and updating send the Luma description and never the notes.
func TestNotesNeverGoToLuma(t *testing.T) {
	e, mock := plusEnv(t)
	e.plan(PlanPlus)
	mock.After = func(op string) int { // Luma refuses the first try for now
		if op == "POST /v1/events/create" {
			return 500
		}
		return 0
	}
	e.event("ev-n", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-n", nil)
	e.s.Pass(e.ctx)
	mock.After = nil
	e.now = e.now.Add(time.Hour)
	e.s.Pass(e.ctx)
	if b := mock.Last("POST /v1/events/create"); b == nil || b["description_md"] != "Bring a **laptop**." {
		t.Fatalf("create body %v", b)
	}
	// A longer note, past the old limit, changes nothing on Luma.
	e.edit("ev-n", store.EventPatch{Description: text(strings.Repeat(secretNotes+"\n", 300))})
	e.s.Pass(e.ctx)
	if b := mock.Last("POST /v1/events/update"); b == nil || b["description_md"] != "Bring a **laptop**." {
		t.Fatalf("update body %v", b)
	}
	noNotes(t, mock)
}

// Changing from Free to Plus adopts by the link and publishes; neither sends the notes, and the
// next edit leaves Luma's own text alone while nobody wrote a Luma description here.
func TestNotesStayHereWhenPlusAdopts(t *testing.T) {
	e, mock := plusEnv(t)
	starts := e.now.Add(96 * time.Hour)
	mock.AddEvent(lumamock.Event{ID: "evt-adopt", Name: "Theirs", DescriptionMD: "Luma's own text", StartAt: starts.Format(time.RFC3339), EndAt: starts.Add(time.Hour).Format(time.RFC3339)}, "adopt-me")
	e.plan(PlanFree)
	e.event("ev-a", "published", "https://lu.ma/adopt-me", starts)
	e.edit("ev-a", store.EventPatch{LumaDescription: none})
	e.plan(PlanPlus)
	e.s.Pass(e.ctx)
	if id := e.view("ev-a").LumaEventID; id == nil || *id != "evt-adopt" {
		t.Fatalf("not adopted: %v", id)
	}
	e.edit("ev-a", store.EventPatch{Name: text("Renamed here")})
	e.s.Pass(e.ctx)
	b := mock.Last("POST /v1/events/update")
	if _, sent := b["description_md"]; b == nil || sent {
		t.Fatalf("an unwritten description was sent: %v", b)
	}
	if got := mock.Events["evt-adopt"].DescriptionMD; got != "Luma's own text" {
		t.Fatalf("Luma holds %q", got)
	}
	// Written, then deliberately cleared: both reach Luma.
	e.edit("ev-a", store.EventPatch{LumaDescription: text("Doors at six")})
	e.s.Pass(e.ctx)
	if got := mock.Events["evt-adopt"].DescriptionMD; got != "Doors at six" {
		t.Fatalf("Luma holds %q", got)
	}
	e.edit("ev-a", store.EventPatch{LumaDescription: text("")})
	e.s.Pass(e.ctx)
	if b := mock.Last("POST /v1/events/update"); b["description_md"] != "" {
		t.Fatalf("clearing was not sent: %v", b)
	}
	noNotes(t, mock)
}

// A new Luma event of an event without a Luma description has no description at all.
func TestCreateWithoutALumaDescriptionSendsNone(t *testing.T) {
	e, mock := plusEnv(t)
	e.plan(PlanPlus)
	e.event("ev-e", "published", "", e.now.Add(96*time.Hour))
	e.edit("ev-e", store.EventPatch{LumaDescription: none})
	e.s.Pass(e.ctx)
	b := mock.Last("POST /v1/events/create")
	if _, sent := b["description_md"]; b == nil || sent {
		t.Fatalf("create body %v", b)
	}
	noNotes(t, mock)
}

// Luma's text comes back into the Luma description; the notes stay as they were.
func TestLumaChangesNeverTouchTheNotes(t *testing.T) {
	e, mock := plusEnv(t)
	data := mock.EventJSON(e.plusEvent("ev-w"))
	data["description_md"] = "Changed on Luma"
	e.now = e.now.Add(time.Minute)
	if got := e.apply("n-1", "event.updated", data, e.now); got != "updated" {
		t.Fatalf("outcome %q", got)
	}
	ev := e.get("ev-w")
	if *ev.Description != secretNotes || *ev.LumaDescription != "Changed on Luma" {
		t.Fatalf("notes %q, Luma description %q", *ev.Description, *ev.LumaDescription)
	}
	entry := `SELECT coalesce(json_extract(after_json, '$.lumaDescription'), '') || '|' || coalesce(json_extract(after_json, '$.description'), '') FROM audit_log WHERE entity_id = 'ev-w' ORDER BY rowid DESC LIMIT 1`
	if got := e.scalar(entry); got != "Changed on Luma|" {
		t.Fatalf("history %v", got)
	}
	// Cleared on Luma: cleared here, and the notes still stay.
	data["description_md"] = ""
	e.now = e.now.Add(time.Minute)
	if got := e.apply("n-2", "event.updated", data, e.now); got != "updated" {
		t.Fatalf("outcome %q", got)
	}
	if ev := e.get("ev-w"); *ev.Description != secretNotes || *ev.LumaDescription != "" {
		t.Fatalf("notes %q, Luma description %q", *ev.Description, *ev.LumaDescription)
	}
}
