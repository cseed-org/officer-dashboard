package lumasync

import (
	"context"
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
	// Saving only the notes sends nothing; the next change of anything else goes without them.
	e.edit("ev-n", store.EventPatch{Description: text(strings.Repeat(secretNotes+"\n", 300))})
	e.s.Pass(e.ctx)
	if n := mock.Called("POST /v1/events/update"); n != 0 {
		t.Fatalf("a save of the notes sent %d updates", n)
	}
	e.edit("ev-n", store.EventPatch{Name: text("Renamed")})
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

// Every part Luma gets queues a send when it changes, and none when it is saved as it was.
func TestOnlyAChangeForLumaIsSent(t *testing.T) {
	e, mock := plusEnv(t)
	e.plusEvent("ev-s")
	ev := e.get("ev-s")
	updates := func() int { e.s.Pass(e.ctx); return mock.Called("POST /v1/events/update") }
	sent := updates()
	unchanged := store.EventPatch{Name: text(ev.Name), StartsAt: text(ev.StartsAt), EndsAt: text(*ev.EndsAt), Location: text(*ev.Location), Status: text(ev.Status), LumaDescription: text(*ev.LumaDescription), Description: text("other notes")}
	e.edit("ev-s", unchanged)
	if n := updates(); n != sent {
		t.Fatalf("saving the same values sent %d updates", n-sent)
	}
	for name, p := range map[string]store.EventPatch{
		"name": {Name: text("New name")}, "end": {EndsAt: text(e.now.Add(99 * time.Hour).UTC().Format(time.RFC3339))}, "place": {Location: text("Room 9")},
		"capacity": {Capacity: store.Opt[int64]{Set: true, V: 40}}, "Luma description": {LumaDescription: text("New text")}, "status": {Status: text("completed")},
	} {
		sent = updates()
		e.edit("ev-s", p)
		if n := updates(); n != sent+1 {
			t.Errorf("%s: %d updates, want 1", name, n-sent)
		}
	}
	noNotes(t, mock)
}

// A change made on Luma that arrives after an officer saved only the notes still counts: the notes'
// save is no newer edit of what Luma has. A real edit in between is.
func TestANotesSaveIsNoNewerEdit(t *testing.T) {
	for _, typ := range []string{"event.updated", "event.canceled"} {
		e, mock := plusEnv(t)
		data := mock.EventJSON(e.plusEvent("ev-o"))
		e.s.Pass(e.ctx)
		data["description_md"] = "Changed on Luma"
		e.now = e.now.Add(time.Minute)
		signed := e.now
		for _, notes := range []string{"first", "second"} {
			e.now = e.now.Add(time.Second)
			e.edit("ev-o", store.EventPatch{Description: text(notes)})
		}
		want := map[string]string{"event.updated": "updated", "event.canceled": "cancelled"}[typ]
		if got := e.apply("o-1", typ, data, signed); got != want {
			t.Fatalf("%s after a save of the notes: %q", typ, got)
		}
		if got := *e.get("ev-o").Description; got != "second" {
			t.Fatalf("notes %q", got)
		}
	}
	e, mock := plusEnv(t)
	data := mock.EventJSON(e.plusEvent("ev-r"))
	data["description_md"] = "Changed on Luma"
	signed := e.now.Add(time.Minute)
	e.now = signed.Add(time.Second)
	e.edit("ev-r", store.EventPatch{Name: text("Renamed here")})
	e.s.Pass(e.ctx)
	e.now = e.now.Add(time.Second)
	e.edit("ev-r", store.EventPatch{Description: text("later notes")})
	if got := e.apply("r-1", "event.updated", data, signed); got != "dashboard newer" {
		t.Fatalf("after a real edit: %q", got)
	}
}

// Any save tries again what Luma refused for good or never got, one of only the notes too.
func TestAnySaveRetriesWhatLumaDoesNotHave(t *testing.T) {
	const create, update, upload = "POST /v1/events/create", "POST /v1/events/update", "POST /v1/images/create-upload-url"
	notes := store.EventPatch{Description: text("INTERNAL-NOTES: longer")}
	refuse := func(mock *lumamock.Server, op string) {
		mock.After = func(o string) int {
			if o == op {
				return 400
			}
			return 0
		}
	}
	for name, patch := range map[string]store.EventPatch{"unchanged": {}, "only the notes": notes} {
		t.Run(name, func(t *testing.T) {
			e, mock := plusEnv(t)
			tries := func(op string, want int) {
				t.Helper()
				e.s.Pass(e.ctx)
				if got := mock.Called(op); got != want {
					t.Fatalf("%s: %d calls, want %d", op, got, want)
				}
			}
			// A create Luma refused.
			e.plan(PlanPlus)
			e.event("ev-c", "published", "", e.now.Add(96*time.Hour))
			refuse(mock, create)
			e.saved("ev-c", nil)
			tries(create, 1)
			e.now = e.now.Add(time.Hour)
			tries(create, 1)
			mock.After = nil
			e.edit("ev-c", patch)
			tries(create, 2)
			// An update Luma refused; once it has gone through, the same save sends nothing.
			refuse(mock, update)
			e.edit("ev-c", store.EventPatch{Name: text("Renamed")})
			tries(update, 1)
			mock.After = nil
			e.edit("ev-c", patch)
			tries(update, 2)
			e.edit("ev-c", patch)
			tries(update, 2)
			// Published while Luma was off: never sent.
			e.plan(PlanNone)
			e.event("ev-off", "published", "", e.now.Add(96*time.Hour))
			e.saved("ev-off", nil)
			e.plan(PlanPlus)
			tries(create, 2)
			e.edit("ev-off", patch)
			tries(create, 3)
			// A refused cover goes again alone.
			e.write(func(w *store.Queries) error {
				return w.PutEventCover(e.ctx, store.Cover{EventID: "ev-c", MimeType: "image/png", Bytes: []byte("png"), Filename: "c.png", UpdatedAt: 1})
			})
			refuse(mock, upload)
			e.saved("ev-c", nil)
			tries(upload, 1)
			tries(upload, 1)
			mock.After = nil
			e.edit("ev-c", patch)
			tries(upload, 2)
			if b := mock.Last(update); b["name"] != nil || b["description_md"] != nil {
				t.Fatalf("more than the cover went again: %v", b)
			}
			noNotes(t, mock)
		})
	}
}

// Notes on a past event Luma never got, such as a recap, make no Luma event; on one that still runs they do.
func TestNotesOnAPastEventMakeNoLumaEvent(t *testing.T) {
	const create = "POST /v1/events/create"
	e, mock := plusEnv(t)
	e.plan(PlanPlus)
	recap := store.EventPatch{Description: text("INTERNAL-NOTES: recap")}
	e.event("ev-past", "published", "", e.now.Add(-24*time.Hour))
	e.event("ev-refused", "published", "", e.now.Add(time.Hour))
	mock.After = func(op string) int {
		if op == create {
			return 400
		}
		return 0
	}
	e.saved("ev-refused", nil)
	e.s.Pass(e.ctx)
	mock.After = nil
	e.now = e.now.Add(4 * time.Hour) // it ended an hour ago
	e.event("ev-runs", "published", "", e.now.Add(-time.Hour))
	for _, c := range []struct {
		id      string
		creates int
	}{{"ev-past", 1}, {"ev-refused", 1}, {"ev-runs", 2}} {
		e.edit(c.id, recap)
		e.s.Pass(e.ctx)
		if n := mock.Called(create); n != c.creates {
			t.Errorf("%s: %d creates, want %d", c.id, n, c.creates)
		}
	}
	noNotes(t, mock)
}

// A plan chosen while an older version ran is gone from its column once this one has started, and
// this one keeps its own.
func TestStartTurnsLumaOffForOlderVersions(t *testing.T) {
	e, _ := plusEnv(t)
	e.plan(PlanFree)
	e.write(func(w *store.Queries) error { return w.Exec(e.ctx, `UPDATE luma_settings SET plan = 'plus'`) })
	ctx, stop := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { e.s.Run(ctx); close(done) }()
	for end := time.Now().Add(10 * time.Second); e.scalar(`SELECT plan FROM luma_settings`) != "none"; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the older column still holds a plan")
		}
	}
	stop()
	<-done
	if got := e.scalar(`SELECT plan_in_use FROM luma_settings`); got != "free" {
		t.Fatalf("plan %v", got)
	}
}
