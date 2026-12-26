package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"officerdashboard/internal/calendar"
	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

var googleIDChars = regexp.MustCompile(`^[0-9a-v]+$`)

func validGoogleID(id string) bool {
	return len(id) >= 5 && len(id) <= 1024 && googleIDChars.MatchString(id)
}

func TestGoogleEventIDRules(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"abcde", "v0123", strings.Repeat("0", 1024)} {
		if !validGoogleID(id) {
			t.Errorf("rejected valid ID of length %d", len(id))
		}
	}
	for _, id := range []string{"abcd", "c5eedc0py0", "Abcde", strings.Repeat("0", 1025)} {
		if validGoogleID(id) {
			t.Errorf("accepted invalid ID of length %d", len(id))
		}
	}
}

// invalidImportField checks the import fields used by the copy writer.
func invalidImportField(body map[string]any) string {
	if uid, _ := body["iCalUID"].(string); uid == "" {
		return "iCalUID"
	}
	if _, present := body["id"]; present {
		return "id"
	}
	var event struct {
		orgcal.Event
		Sequence int32
	}
	raw, _ := json.Marshal(body)
	if err := json.Unmarshal(raw, &event); err != nil {
		return "event"
	}
	if _, set := body["recurrence"]; set && len(event.Recurrence) == 0 {
		return "recurrence"
	}
	if event.EventType != "" && event.EventType != "default" {
		return "eventType"
	}
	if event.Organizer != nil && !validImportEmail(event.Organizer.Email) {
		return "organizer.email"
	}
	for _, guest := range event.Attendees {
		if !validImportEmail(guest.Email) {
			return "attendees.email"
		}
		switch guest.ResponseStatus {
		case "", "accepted", "declined", "tentative", "needsAction":
		default:
			return "attendees.responseStatus"
		}
	}
	switch event.Status {
	case "", "confirmed", "tentative", "cancelled":
	default:
		return "status"
	}
	for _, part := range []string{"start", "end"} {
		t := event.Start
		if part == "end" {
			t = event.End
		}
		if t.TimeZone != "" {
			if _, err := time.LoadLocation(t.TimeZone); err != nil {
				return part + ".timeZone"
			}
		}
		if t.Date != "" { // all-day recurrences are floating: no timeZone needed
			if _, err := time.Parse(time.DateOnly, t.Date); err != nil || t.DateTime != "" {
				return part
			}
			continue
		}
		if len(event.Recurrence) > 0 && t.TimeZone == "" {
			return part + ".timeZone"
		}
		if _, err := time.Parse(time.RFC3339, t.DateTime); err != nil {
			if _, localErr := time.Parse("2006-01-02T15:04:05", t.DateTime); localErr != nil || t.TimeZone == "" {
				return part
			}
		}
	}
	if overrides := event.Reminders.Overrides; len(overrides) > 0 {
		reminders, _ := body["reminders"].(map[string]any)
		if reminders["useDefault"] != false {
			return "reminders.useDefault"
		}
		if len(overrides) > 5 {
			return "reminders.overrides"
		}
		for _, r := range overrides {
			if (r.Method != "email" && r.Method != "popup") || r.Minutes < 0 || r.Minutes > 40320 {
				return "reminders.overrides"
			}
		}
	}
	return ""
}

func validImportEmail(value string) bool {
	a, err := mail.ParseAddress(value)
	return err == nil && a.Address == value
}

type orgRequest struct {
	Method, Path, Query string
	Body                map[string]any
	IfMatch             string
}
type orgFake struct {
	personal                 map[string]map[string]any
	personalACL              map[string]orgcal.ACL
	mu                       sync.Mutex
	requests                 []orgRequest
	events                   map[string][]orgcal.Event
	failWrites               bool
	failACLInsert            bool
	revoked                  bool
	refuseRevoke             bool
	noScope                  bool // sign-ins grant only the email
	revokedToken             string
	gone                     bool
	instances                []orgcal.Event
	pauseWrite, enteredWrite chan struct{}
	// acl is what GET …/acl lists on every calendar (nil: one stale non-officer reader).
	acl []orgcal.ACL
	// fail412 makes the next n conditional PATCHes answer 412 (an answer came in between).
	fail412 int
	// onPatch runs (locked) before a PATCH is applied: a guest answering mid-write.
	onPatch func(cal, id string)
	// failWith answers the next write with this status and reason.
	failWith       int
	failWithReason string
	etags          int
	// Push channels: open ones by id, the ids stopped, and a reason to refuse the next watch.
	watched   map[string]orgWatch
	stopped   []string
	failWatch string
	clock     func() time.Time
	// refuseCopyGuests answers an import with guests 400, as Google might for copies;
	// refuseCopyGuest does so only when this address is among them (one bad event).
	refuseCopyGuests bool
	refuseCopyGuest  string
	// failImports answers every import 400, guests or not (a body bad for another reason).
	failImports bool
	// lostInsert applies the next insert but loses its answer: "cut" ends the connection
	// halfway through a 200, "error" answers 503.
	lostInsert string
	// lostMove applies the next move but answers 503.
	lostMove bool
	// incremental answers a sync token with only what changed since it was issued, as Google does.
	incremental bool
	// missing answers everything about this calendar 404, until it is created again.
	missing string
	// onMissing runs (locked) when that calendar itself is looked up.
	onMissing func()
	// failList answers the next read of this calendar's events 500.
	failList string
}

type orgWatch struct{ Cal, Resource, Token, Address string }

func (f *orgFake) nextETag() string { f.etags++; return fmt.Sprintf("etag-%d", f.etags) }

func (f *orgFake) list(cal, token string) []orgcal.Event {
	var since, n int
	if _, err := fmt.Sscanf(token, "sync-%d", &since); err != nil || !f.incremental {
		return f.events[cal]
	}
	out := []orgcal.Event{}
	for _, e := range f.events[cal] {
		if _, err := fmt.Sscanf(e.ETag, "etag-%d", &n); err != nil || n > since {
			out = append(out, e)
		}
	}
	return out
}

// find returns the index of event id on cal, or -1.
func (f *orgFake) find(cal, id string) int {
	for i, e := range f.events[cal] {
		if e.ID == id {
			return i
		}
	}
	return -1
}

// rsvp answers as a guest would in Google: it changes the event and its etag.
func (f *orgFake) rsvp(cal, id, email, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.find(cal, id)
	if i < 0 {
		panic("rsvp: no event " + cal + "/" + id)
	}
	e := &f.events[cal][i]
	for j := range e.Attendees {
		if strings.EqualFold(e.Attendees[j].Email, email) {
			e.Attendees[j].ResponseStatus = status
		}
	}
	e.ETag = f.nextETag()
}

// event returns a copy of event id on cal (ok=false when absent).
func (f *orgFake) event(cal, id string) (orgcal.Event, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := f.find(cal, id); i >= 0 {
		return f.events[cal][i], true
	}
	return orgcal.Event{}, false
}

// writes lists the recorded requests with this method whose path contains part.
func (f *orgFake) writes(method, part string) []orgRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []orgRequest{}
	for _, r := range f.requests {
		if r.Method == method && strings.Contains(r.Path, part) {
			out = append(out, r)
		}
	}
	return out
}

func (f *orgFake) clear() { f.mu.Lock(); f.requests = nil; f.mu.Unlock() }

func (f *orgFake) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead && r.URL.Path == "/" {
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/events") {
		f.mu.Lock()
		pause, entered := f.pauseWrite, f.enteredWrite
		f.pauseWrite = nil
		f.mu.Unlock()
		if pause != nil {
			close(entered)
			<-pause
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = r.ParseForm()
	var b map[string]any
	_ = json.NewDecoder(r.Body).Decode(&b)
	f.requests = append(f.requests, orgRequest{r.Method, r.URL.Path, r.URL.RawQuery, b, r.Header.Get("If-Match")})
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/token" && f.revoked {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		return
	}
	if r.URL.Path == "/revoke" {
		f.revokedToken = r.PostForm.Get("token")
		if f.refuseRevoke {
			w.WriteHeader(503)
		}
		return
	}
	if r.URL.Path == "/token" {
		claims := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"org-sub","email":"org@example.org"}`))
		scope := " https://www.googleapis.com/auth/calendar https://www.googleapis.com/auth/drive"
		if f.noScope {
			scope = ""
		}
		_, _ = fmt.Fprintf(w, `{"access_token":"access","refresh_token":"refresh","expires_in":3600,"id_token":"x.%s.x","scope":"openid email%s"}`, claims, scope)
		return
	}
	if r.URL.Path == "/calendars" {
		name, _ := b["summary"].(string)
		id := map[string]string{"Internal Meetings": "internal", "External Meetings": "external", "Weekly Programs": "programs", "Events": "events"}[name]
		if strings.HasPrefix(name, "CSEED – ") {
			if f.personal == nil {
				f.personal = map[string]map[string]any{}
				f.personalACL = map[string]orgcal.ACL{}
			}
			id = fmt.Sprintf("personal-%d@group.calendar.google.com", len(f.personal)+1)
			f.personal[id] = b
		}
		if id == "" && strings.Contains(name, "live check") {
			id = "temp-calendar@group.calendar.google.com"
		}
		if id == f.missing {
			f.missing, f.events[id] = "", nil
		}
		_, _ = fmt.Fprintf(w, `{"id":%q}`, id)
		return
	}
	if r.URL.Path == "/users/me/calendarList" {
		items := []map[string]any{}
		for id, v := range f.personal {
			items = append(items, map[string]any{"id": id, "description": v["description"]})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		return
	}
	pp := strings.Split(r.URL.Path, "/")
	if len(pp) >= 3 && pp[1] == "calendars" && pp[2] == f.missing {
		if len(pp) == 3 && f.onMissing != nil {
			f.onMissing()
		}
		w.WriteHeader(404)
		return
	}
	if len(pp) >= 3 && strings.HasPrefix(pp[2], "personal-") {
		id := pp[2]
		if len(pp) == 3 {
			v, ok := f.personal[id]
			if !ok {
				w.WriteHeader(404)
				return
			}
			if r.Method == "DELETE" {
				delete(f.personal, id)
				w.WriteHeader(204)
				return
			}
			if r.Method == "PATCH" {
				v["summary"] = b["summary"]
			}
			_ = json.NewEncoder(w).Encode(v)
			return
		}
		if pp[3] == "acl" {
			if f.failACLInsert {
				w.WriteHeader(400)
				return
			}
			if r.Method == "GET" {
				items := []orgcal.ACL{}
				if a, ok := f.personalACL[id]; ok {
					items = append(items, a)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
				return
			}
			if r.Method == "DELETE" {
				delete(f.personalACL, id)
				w.WriteHeader(204)
				return
			}
			var a orgcal.ACL
			raw, _ := json.Marshal(b)
			_ = json.Unmarshal(raw, &a)
			a.ID = "reader-rule"
			f.personalACL[id] = a
			_ = json.NewEncoder(w).Encode(a)
			return
		}
	}
	if strings.HasSuffix(r.URL.Path, "/acl") && r.Method == "GET" {
		acl := f.acl
		if acl == nil {
			// An officer the dashboard shared the calendar with, and someone shared by hand.
			var officer, byHand orgcal.ACL
			officer.ID, officer.Role, officer.Scope.Type, officer.Scope.Value = "stale", "reader", "user", "priya@example.org"
			byHand.ID, byHand.Role, byHand.Scope.Type, byHand.Scope.Value = "by-hand", "reader", "user", "advisor@example.org"
			acl = []orgcal.ACL{officer, byHand}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": acl})
		return
	}
	if strings.Contains(r.URL.Path, "/acl") && r.Method != "GET" && f.failACLInsert {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"code":400,"message":"Invalid scope value"}}`))
		return
	}
	if strings.Contains(r.URL.Path, "/acl") {
		w.WriteHeader(204)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/events/watch") {
		if f.failWatch != "" {
			w.WriteHeader(401)
			_, _ = fmt.Fprintf(w, `{"error":{"code":401,"message":"Unauthorized WebHook callback channel: x","errors":[{"reason":%q}]}}`, f.failWatch)
			return
		}
		if f.watched == nil {
			f.watched = map[string]orgWatch{}
		}
		id, _ := b["id"].(string)
		tok, _ := b["token"].(string)
		addr, _ := b["address"].(string)
		res := "res-" + strings.Split(r.URL.Path, "/")[2]
		f.watched[id] = orgWatch{strings.Split(r.URL.Path, "/")[2], res, tok, addr}
		_, _ = fmt.Fprintf(w, `{"kind":"api#channel","id":%q,"resourceId":%q,"expiration":"%d"}`, id, res, f.clock().Add(7*24*time.Hour).UnixMilli())
		return
	}
	if r.URL.Path == "/channels/stop" {
		id, _ := b["id"].(string)
		if _, ok := f.watched[id]; !ok {
			w.WriteHeader(404)
			return
		}
		delete(f.watched, id)
		f.stopped = append(f.stopped, id)
		w.WriteHeader(204)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/instances") {
		// An instance nobody changed carries its master's title and description.
		parts := strings.Split(r.URL.Path, "/")
		items := []orgcal.Event{}
		for _, in := range f.instances {
			if i := f.find(parts[2], parts[4]); i >= 0 && in.Summary == "" && in.Description == "" {
				in.Summary, in.Description = f.events[parts[2]][i].Summary, f.events[parts[2]][i].Description
			}
			items = append(items, in)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		return
	}
	// /calendars/{cal}/events[/{id}[/move]]
	parts := strings.Split(r.URL.Path, "/")
	key := parts[2]
	id := ""
	if len(parts) > 4 {
		id = parts[4]
	}
	if r.Method == "GET" && id == "" {
		if f.failList == key {
			f.failList = ""
			w.WriteHeader(500)
			return
		}
		if f.gone && r.URL.Query().Get("syncToken") != "" {
			f.gone = false
			w.WriteHeader(410)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.list(key, r.URL.Query().Get("syncToken")), "nextSyncToken": fmt.Sprintf("sync-%d", f.etags)})
		return
	}
	if r.Method == "GET" {
		if i := f.find(key, id); i >= 0 {
			_ = json.NewEncoder(w).Encode(f.events[key][i])
			return
		}
		w.WriteHeader(404)
		return
	}
	if f.failWrites {
		w.WriteHeader(503)
		return
	}
	if f.failWith != 0 {
		status, reason := f.failWith, f.failWithReason
		f.failWith, f.failWithReason = 0, ""
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"error":{"code":%d,"errors":[{"reason":%q}]}}`, status, reason)
		return
	}
	if r.Method == "DELETE" {
		items := f.events[key][:0]
		for _, e := range f.events[key] {
			if e.ID != id {
				items = append(items, e)
			}
		}
		f.events[key] = items
		w.WriteHeader(204)
		return
	}
	if r.Method == "POST" && len(parts) > 5 && parts[5] == "move" {
		i := f.find(key, id)
		if i < 0 {
			w.WriteHeader(404)
			return
		}
		ev := f.events[key][i]
		f.events[key] = append(f.events[key][:i], f.events[key][i+1:]...)
		to := r.URL.Query().Get("destination")
		ev.ETag = f.nextETag()
		f.events[to] = append(f.events[to], ev)
		if f.lostMove {
			f.lostMove = false
			w.WriteHeader(503)
			return
		}
		_ = json.NewEncoder(w).Encode(ev)
		return
	}
	if r.Method == "PATCH" && f.onPatch != nil {
		f.onPatch(key, id)
	}
	if r.Method == "POST" && id == "import" {
		if field := invalidImportField(b); field != "" || r.URL.Query().Has("sendUpdates") {
			w.WriteHeader(400)
			_, _ = fmt.Fprintf(w, `{"error":{"message":"Invalid import","errors":[{"reason":"invalid","location":%q}]}}`, field)
			return
		}
		id = calendar.EventID(b["iCalUID"].(string), key) // opaque server-assigned ID
		guests, _ := b["attendees"].([]any)
		organizer, _ := b["organizer"].(map[string]any)
		ownerParticipates := organizer["email"] == key
		bad := f.refuseCopyGuests && len(guests) > 0
		for _, g := range guests {
			m, _ := g.(map[string]any)
			ownerParticipates = ownerParticipates || m["email"] == key
			if f.refuseCopyGuest != "" && m["email"] == f.refuseCopyGuest {
				bad = true
			}
		}
		if !ownerParticipates {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"message":"The owner of the calendar must either be the organizer or an attendee of an event that is imported.","errors":[{"reason":"participantIsNeitherOrganizerNorAttendee"}]}}`))
			return
		}
		if bad || f.failImports {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"code":400,"errors":[{"reason":"invalid"}]}}`))
			return
		}
		if i := f.find(key, id); i >= 0 {
			f.events[key] = append(f.events[key][:i], f.events[key][i+1:]...)
		}
	} else if r.Method == "POST" {
		id, _ = b["id"].(string)
		if id != "" && !validGoogleID(id) {
			w.WriteHeader(400)
			return
		}
		if f.find(key, id) >= 0 {
			w.WriteHeader(409)
			return
		}
	}
	// A PATCH merges the sent fields into the stored event (an unknown id is created, as
	// for the recurrence instances the tests list).
	merged := map[string]any{}
	if i := f.find(key, id); i >= 0 {
		cur := f.events[key][i]
		if m := r.Header.Get("If-Match"); m != "" {
			if f.fail412 > 0 || m != cur.ETag {
				if f.fail412 > 0 {
					f.fail412--
				}
				w.WriteHeader(412)
				return
			}
		}
		raw, _ := json.Marshal(cur)
		_ = json.Unmarshal(raw, &merged)
	}
	for k, v := range b {
		merged[k] = v
	}
	var event orgcal.Event
	raw, _ := json.Marshal(merged)
	_ = json.Unmarshal(raw, &event)
	event.ID = id
	event.ETag = f.nextETag()
	items := f.events[key][:0]
	for _, old := range f.events[key] {
		if old.ID != id {
			items = append(items, old)
		}
	}
	f.events[key] = append(items, event)
	if lost := f.lostInsert; lost != "" && r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/events") {
		f.lostInsert = ""
		if lost == "error" {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Length", "4096")
		_, _ = w.Write([]byte(`{"id":"`))
		return
	}
	_ = json.NewEncoder(w).Encode(event)
}

func TestOrgCalendarGoogleProgramSkipMoveAndRestore(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	original := orgcal.Time{DateTime: "2026-11-03T10:00:00-08:00", TimeZone: "America/Los_Angeles"}
	f.instances = []orgcal.Event{{ID: "instance-3", Start: original, End: orgcal.Time{DateTime: "2026-11-03T11:00:00-08:00"}, OriginalStartTime: &original, Status: "confirmed"}}
	who := e.officer()
	r := e.mustOK(e.post("/api/programs", map[string]any{"trackId": "buildspace", "name": "Program", "weekday": 2, "startTime": "10:00", "durationMin": 60, "startsOn": "2026-11-01", "endsOn": "2026-11-30"}, who))
	id := r.str("program", "id")
	e.srv.WaitBackground()
	e.mustOK(e.post("/api/programs/"+id+"/exceptions", map[string]any{"onDate": "2026-11-10", "kind": "skip"}, who))
	e.srv.WaitBackground()
	e.mustOK(e.post("/api/programs/"+id+"/exceptions", map[string]any{"onDate": "2026-11-03", "kind": "move", "newStartsAt": "2026-11-04T18:00:00Z", "newEndsAt": "2026-11-04T19:00:00Z", "newLocation": "New room"}, who))
	e.srv.WaitBackground()
	f.mu.Lock()
	skip, moved := false, false
	for _, r := range f.requests {
		if recurrence, ok := r.Body["recurrence"].([]any); ok {
			for _, v := range recurrence {
				if v == "EXDATE;TZID=America/Los_Angeles:20261110T100000" {
					skip = true
				}
			}
		}
		if r.Path == "/calendars/programs/events/instance-3" && r.Method == "PATCH" && r.Body["location"] == "New room" {
			moved = true
		}
	}
	f.mu.Unlock()
	if !skip || !moved {
		t.Fatalf("skip=%v move=%v", skip, moved)
	}
	e.mustOK(e.do("DELETE", "/api/programs/"+id+"/exceptions?onDate=2026-11-03", nil, who))
	e.srv.WaitBackground()
}
func orgGoogleEnv(t testing.TB, opts ...func(*Config)) (*testEnv, *orgFake) {
	f := &orgFake{events: map[string][]orgcal.Event{}}
	httpSrv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(httpSrv.Close)
	g := calendar.NewGoogle("cid", "secret")
	g.APIBase = httpSrv.URL
	g.TokenURL = httpSrv.URL + "/token"
	g.AuthURL = httpSrv.URL + "/consent"
	g.RevokeURL = httpSrv.URL + "/revoke"
	e := newEnv(t, append([]func(*Config){func(c *Config) { c.Google = g }}, opts...)...)
	f.clock = func() time.Time { return e.clock }
	ctx := context.Background()
	err := e.db.Write(ctx, func(q *store.Queries) error {
		return q.SaveOrgGoogleAccount(ctx, store.OrgGoogleAccount{Subject: "org-sub", Email: "org@example.org", SealedRefresh: e.srv.sealer().Seal("refresh"), SealedAccess: e.srv.sealer().Seal("access"), ExpiresAt: e.clock.Add(time.Hour).UnixMilli()})
	})
	if err != nil {
		t.Fatal(err)
	}
	return e, f
}
func TestOrgCalendarGoogleBootstrapDeliveryACLAndDelete(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	r := e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "external", "title": "Meeting", "tentativeFrom": "2026-11-24", "tentativeTo": "2026-11-28", "invitees": []any{map[string]any{"kind": "email", "ref": "guest@example.org"}}, "reminders": []any{map[string]any{"method": "popup", "minutes": 15}}}, e.officer()))
	id := r.str("event", "id")
	e.srv.WaitBackground()
	f.mu.Lock()
	made, pushed, removed := 0, false, false
	for _, r := range f.requests {
		if r.Path == "/calendars" {
			made++
		}
		if r.Path == "/calendars/external/events" && r.Method == "POST" {
			pushed = true
			// External carries the neutral club prefix and no guest list (Q-3).
			if r.Query != "sendUpdates=all" || r.Body["summary"] != "[CSEED] [Tentative] Meeting" || !strings.Contains(r.Body["description"].(string), orgBlockLink) || strings.Contains(r.Body["description"].(string), "No reply (") {
				t.Error(r)
			}
			start := r.Body["start"].(map[string]any)
			end := r.Body["end"].(map[string]any)
			if start["date"] != "2026-11-24" || end["date"] != "2026-11-29" {
				t.Error(start, end)
			}
			if len(r.Body["attendees"].([]any)) != 1 {
				t.Error(r.Body)
			}
		}
		if r.Path == "/calendars/internal/acl/stale" && r.Method == "DELETE" {
			removed = true
		}
		if strings.Contains(r.Path, "/acl/by-hand") || (strings.HasSuffix(r.Path, "/acl") && r.Method == "POST") {
			t.Error("touched a hand-made share or added a reader", r) // Q-2: readers are only removed
		}
	}
	f.mu.Unlock()
	if made != 4 || !pushed || !removed {
		t.Fatalf("bootstrap=%d pushed=%v removed stale=%v", made, pushed, removed)
	}
	cals := e.mustOK(e.get("/api/orgcal/calendars", e.officer()))
	if cals.at("calendars", 0, "googleCalendarId") != "internal" {
		t.Fatal(string(cals.Raw))
	}
	e.mustOK(e.do("DELETE", "/api/orgcal/events/"+id, nil, e.officer()))
	e.srv.WaitBackground()
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for _, r := range f.requests {
		if r.Method == "DELETE" && strings.Contains(r.Path, "/external/events/") {
			found = true
		}
	}
	if !found {
		t.Fatal("missing Google delete")
	}
}
func TestOrgCalendarGooglePullAnd410(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	f.events["internal"] = []orgcal.Event{{ID: "remote", ETag: "remote-v1", Summary: "From Google", Start: orgcal.Time{DateTime: "2026-11-24T18:00:00Z"}, End: orgcal.Time{DateTime: "2026-11-24T19:00:00Z"}}}
	if err := e.srv.syncOrgCalendar(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01&cal=internal", e.officer()))
	if len(r.list("events")) != 1 || r.str("events", 0, "title") != "From Google" {
		t.Fatal(string(r.Raw))
	}
	f.mu.Lock()
	f.gone = true
	f.events["internal"] = []orgcal.Event{}
	f.mu.Unlock()
	e.clock = e.clock.Add(6 * time.Minute)
	if err := e.srv.syncOrgCalendar(context.Background()); err != nil {
		t.Fatal(err)
	}
	r = e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01&cal=internal", e.officer()))
	if len(r.list("events")) != 0 {
		t.Fatal("full resync did not remove missing remote event", string(r.Raw))
	}
}
func TestOrgCalendarGoogleFailedSendRetriedAfterRestart(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	f.failWrites = true
	e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "Retry", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z"}, e.officer()))
	e.srv.WaitBackground()
	f.mu.Lock()
	f.failWrites = false
	f.mu.Unlock()
	e.clock = e.clock.Add(time.Hour)
	restarted := New(e.cfg)
	if err := restarted.syncOrgCalendar(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := e.mustOK(e.get("/api/orgcal/events?from=2026-11-01&to=2026-12-01&cal=internal", e.officer()))
	if r.at("events", 0, "googleEventId") == nil {
		t.Fatal("retry did not record Google id", string(r.Raw))
	}
}
func TestOrgCalendarOAuthOwnerAndPKCE(t *testing.T) {
	t.Parallel()
	e, _ := orgGoogleEnv(t)
	r := e.get("/api/settings/org-google/connect", e.officer())
	if r.Status != 403 {
		t.Fatal(r.Status)
	}
	leader := e.as("user-leadership")
	r = e.get("/api/settings/org-google/connect", leader)
	if r.Status != 302 {
		t.Fatal(r.Status, string(r.Raw))
	}
	u, _ := url.Parse(r.Header.Get("Location"))
	if u.Query().Get("scope") != orgcal.Scope || u.Query().Get("redirect_uri") != "http://localhost:8090/auth/org-google/callback" {
		t.Fatal(u)
	}
	leader.cookies = (&http.Response{Header: r.Header}).Cookies()
	r = e.get("/auth/org-google/callback?state="+url.QueryEscape(u.Query().Get("state"))+"&code=code", leader)
	if r.Status != 302 || !strings.Contains(r.Header.Get("Location"), "connected") {
		t.Fatal(r.Status, string(r.Raw), r.Header)
	}
	e.srv.WaitBackground()
	e.mustOK(e.do("DELETE", "/api/settings/org-google", nil, leader))
	r = e.mustOK(e.get("/api/settings/org-google/status", leader))
	if r.at("connected") != false {
		t.Fatal(string(r.Raw))
	}
}

func TestOrgGoogleSignInRequiresOwnerIncludingNonOwnerLeadership(t *testing.T) {
	t.Parallel()
	e, _ := orgGoogleEnv(t)
	for _, role := range []string{"officer", "director", "leadership"} {
		t.Run(role, func(t *testing.T) {
			if err := e.db.Write(context.Background(), func(q *store.Queries) error {
				return q.Exec(context.Background(), `UPDATE users SET role=?,is_owner=0 WHERE id='user-director'`, role)
			}); err != nil {
				t.Fatal(err)
			}
			who := e.as("user-director")
			expectStatus(t, "connect", e.get("/api/settings/org-google/connect", who), 403)
			expectStatus(t, "callback", e.get("/auth/org-google/callback?state=synthetic-state&code=synthetic-code", who), 403)
			expectStatus(t, "disconnect", e.do("DELETE", "/api/settings/org-google", nil, who), 403)
			r := e.mustOK(e.get("/api/settings/org-google/status", e.as("user-leadership")))
			if r.at("connected") != true {
				t.Fatal("unauthorized request disconnected the account")
			}
		})
	}
}

func TestOrgGoogleCallbackRechecksOwnershipAfterTokenExchange(t *testing.T) {
	t.Parallel()
	e, fake := orgGoogleEnv(t)
	// Keep a co-owner so the database's last-owner guard permits this revocation.
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		return q.Exec(context.Background(), `UPDATE users SET role='leadership',is_owner=1 WHERE id='user-director'`)
	}); err != nil {
		t.Fatal(err)
	}
	owner := e.as("user-leadership")
	connect := e.get("/api/settings/org-google/connect", owner)
	expectStatus(t, "owner connect", connect, 302)
	consent, err := url.Parse(connect.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	owner.cookies = (&http.Response{Header: connect.Header}).Cookies()
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := e.db.Write(context.Background(), func(q *store.Queries) error {
			return q.Exec(context.Background(), `UPDATE users SET is_owner=0 WHERE id='user-leadership'`)
		})
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		fake.serve(w, r)
	}))
	defer tokenServer.Close()
	e.srv.cfg.Google.TokenURL = tokenServer.URL + "/token"
	result := e.get("/auth/org-google/callback?state="+url.QueryEscape(consent.Query().Get("state"))+"&code=synthetic-code", owner)
	expectStatus(t, "ownership removed during exchange", result, 403)
}
