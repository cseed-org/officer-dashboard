// Package lumamock is a fake Luma API for tests, driven by Luma's OpenAPI spec
// (testdata/openapi.json, trimmed by subset.py to the operations the dashboard calls). It
// answers only the spec's paths and methods, refuses a request body that misses a required
// field, sends a field the spec does not declare or breaks an enum or pattern, and checks
// that each answer it gives carries the fields the spec requires.
package lumamock

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/lumasync/plus"
)

//go:embed testdata/openapi.json
var specJSON []byte

type schema = map[string]any

type spec struct {
	Paths      map[string]map[string]schema `json:"paths"`
	Components struct {
		Schemas map[string]schema `json:"schemas"`
	} `json:"components"`
}

// Event is a mock Luma event.
type Event struct {
	ID, Name, StartAt, EndAt, Timezone, DescriptionMD, CoverURL, Address string
	MaxCapacity                                                          *int64
	RequireApproval, Closed, Waitlist                                    bool
	Hosts                                                                []Host
}

// Host is a mock event host.
type Host struct{ ID, Email, Name string }

type Guest struct {
	ID, Email, Name, Status, RegisteredAt, CheckedInAt string
	NoTickets                                          bool // the answer leaves event_tickets out
}

// Server is a running mock.
type Server struct {
	*httptest.Server
	t    testing.TB
	spec spec
	Key  string

	mu     sync.Mutex
	Events map[string]*Event
	Guests map[string][]*Guest
	Slugs  map[string]string // slug or URL → event id
	Calls  []string          // "POST /v1/events/create"
	Bodies map[string][]map[string]any
	Secret string // the webhook secret /v2/webhooks/create returns
	// Lenient lets a test send a request the spec refuses without failing; it still gets 400.
	Lenient bool
	// After, when set, runs once Luma has done an operation and before its answer is sent. A
	// status other than 0 is sent in place of the answer: the operation happened, its caller
	// does not learn the result.
	After    func(op string) int
	HookURL  string
	Webhooks map[string]map[string]any // id → the webhook as /v1/webhooks/list shows it
	PageSize int
	seq      int
}

// New starts a mock that accepts key.
func New(t testing.TB, key string) *Server {
	s := &Server{t: t, Key: key, Events: map[string]*Event{}, Guests: map[string][]*Guest{}, Slugs: map[string]string{}, Bodies: map[string][]map[string]any{}, Webhooks: map[string]map[string]any{}, Secret: "whsec_test", PageSize: 100}
	if err := json.Unmarshal(specJSON, &s.spec); err != nil {
		t.Fatal(err)
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// Client is a plus.Client pointed at the mock.
func (s *Server) Client() *plus.Client {
	return &plus.Client{Base: s.URL, Key: s.Key, HTTP: s.Server.Client()}
}

// Called counts the calls to one operation ("POST /v1/events/update").
func (s *Server) Called(op string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.Calls {
		if c == op {
			n++
		}
	}
	return n
}

// Last is the last body sent to an operation.
func (s *Server) Last(op string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.Bodies[op]
	if len(b) == 0 {
		return nil
	}
	return b[len(b)-1]
}

// AddEvent puts an event on the mock calendar, reachable by its slug.
func (s *Server) AddEvent(e Event, slug string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Events[e.ID] = &e
	if slug != "" {
		s.Slugs[slug] = e.ID
	}
}

// AddGuest adds a guest to an event.
func (s *Server) AddGuest(eventID string, g Guest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Guests[eventID] = append(s.Guests[eventID], &g)
}

func (s *Server) fail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/upload/") {
		w.WriteHeader(http.StatusOK)
		return
	}
	ops, ok := s.spec.Paths[r.URL.Path]
	if !ok {
		s.fail(w, 404, "no such path in the OpenAPI spec: "+r.URL.Path)
		return
	}
	op, ok := ops[strings.ToLower(r.Method)]
	if !ok {
		s.fail(w, 405, "method not in the spec")
		return
	}
	if r.Header.Get("x-luma-api-key") != s.Key || s.Key == "" {
		s.fail(w, 401, "invalid API key")
		return
	}
	name := r.Method + " " + r.URL.Path
	var body map[string]any
	if rb, ok := op["requestBody"].(schema); ok {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			s.fail(w, 400, "body is not JSON")
			return
		}
		sch := s.resolve(rb["content"].(schema)["application/json"].(schema)["schema"].(schema))
		if msg := s.check(sch, body); msg != "" {
			if !s.Lenient {
				s.t.Errorf("lumamock: %s: %s", name, msg)
			}
			s.fail(w, 400, msg)
			return
		}
	}
	for _, p := range asList(op["parameters"]) {
		ps := p.(schema)
		if ps["required"] == true && r.URL.Query().Get(ps["name"].(string)) == "" {
			s.fail(w, 400, "missing query parameter "+ps["name"].(string))
			return
		}
	}
	s.mu.Lock()
	s.Calls = append(s.Calls, name)
	s.Bodies[name] = append(s.Bodies[name], body)
	out, status, msg := s.answer(r, body)
	s.mu.Unlock()
	if s.After != nil {
		if st := s.After(name); st != 0 {
			status, msg = st, "mock failure"
		}
	}
	if status != 200 {
		s.fail(w, status, msg)
		return
	}
	resp := s.resolve(op["responses"].(schema)["200"].(schema)["content"].(schema)["application/json"].(schema)["schema"].(schema))
	if miss := s.missing(resp, out); miss != "" {
		s.t.Errorf("lumamock: answer to %s lacks %s", name, miss)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func asList(v any) []any { l, _ := v.([]any); return l }

// resolve follows $ref, and takes the last oneOf branch (the manager's view).
func (s *Server) resolve(sch schema) schema {
	for range 10 {
		if ref, ok := sch["$ref"].(string); ok {
			sch = s.spec.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")]
			continue
		}
		if one := asList(sch["oneOf"]); len(one) > 0 {
			sch = one[len(one)-1].(schema)
			continue
		}
		return sch
	}
	return sch
}

// check validates a request body's top level against its schema.
func (s *Server) check(sch schema, body map[string]any) string {
	props, _ := sch["properties"].(schema)
	for _, req := range asList(sch["required"]) {
		if _, ok := body[req.(string)]; !ok {
			return "missing required field " + req.(string)
		}
	}
	for k, v := range body {
		p, ok := props[k].(schema)
		if !ok {
			return "field not in the spec: " + k
		}
		p = s.resolve(p)
		if v == nil {
			continue
		}
		if enum := asList(p["enum"]); len(enum) > 0 && !slices.Contains(enum, v) {
			return fmt.Sprintf("%s: %v is not one of %v", k, v, enum)
		}
		if pat, ok := p["pattern"].(string); ok {
			if str, ok := v.(string); ok && !regexp.MustCompile(pat).MatchString(str) {
				return fmt.Sprintf("%s: %q does not match %s", k, str, pat)
			}
		}
		if alts := asList(p["anyOf"]); len(alts) > 0 && k == "geo_address_json" {
			if m, ok := v.(map[string]any); ok && m["type"] != "manual" && m["type"] != "google" {
				return "geo_address_json needs a type"
			}
		}
	}
	return ""
}

// missing names a required field the answer lacks, or "".
func (s *Server) missing(sch schema, out any) string {
	raw, _ := json.Marshal(out)
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, req := range asList(sch["required"]) {
		if _, ok := m[req.(string)]; !ok {
			return req.(string)
		}
	}
	return ""
}

func (s *Server) newID(prefix string) string {
	s.seq++
	return fmt.Sprintf("%s-mock%04d", prefix, s.seq)
}

func str(v any) string { x, _ := v.(string); return x }

func (s *Server) answer(r *http.Request, b map[string]any) (any, int, string) {
	q := r.URL.Query()
	switch r.URL.Path {
	case "/v1/api-keys/get-self":
		return map[string]any{"id": "key-mock", "name": "Dashboard", "masked_key": "secret-…", "scope": "calendar",
			"calendar": map[string]any{"id": "cal-mock", "name": "CSEED"}, "acting_user": nil, "created_at": "2026-01-01T00:00:00Z", "last_used_at": nil}, 200, ""
	case "/v1/entities/lookup":
		slug := q.Get("slug")
		slug = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(slug, "https://"), "lu.ma/"), "luma.com/")
		id, ok := s.Slugs[slug]
		if !ok {
			return map[string]any{"entity": nil}, 200, ""
		}
		e := s.Events[id]
		return map[string]any{"entity": map[string]any{"type": "event", "event": map[string]any{"id": id, "name": e.Name, "slug": slug, "cover_url": "", "start_at": e.StartAt, "end_at": e.EndAt}}}, 200, ""
	case "/v1/events/create":
		e := &Event{ID: s.newID("evt")}
		s.apply(e, b)
		s.Events[e.ID] = e
		return map[string]any{"id": e.ID}, 200, ""
	case "/v1/events/update":
		e, ok := s.Events[str(b["event_id"])]
		if !ok {
			return nil, 404, "event not found"
		}
		s.apply(e, b)
		return map[string]any{}, 200, ""
	case "/v1/events/get":
		e, ok := s.Events[q.Get("event_id")]
		if !ok {
			return nil, 404, "event not found"
		}
		return s.detail(e), 200, ""
	case "/v1/events/guests/list":
		id := q.Get("event_id")
		if _, ok := s.Events[id]; !ok {
			return nil, 404, "event not found"
		}
		all := s.Guests[id]
		start, _ := strconv.Atoi(q.Get("pagination_cursor"))
		end := min(start+s.PageSize, len(all))
		entries := []any{}
		for _, g := range all[start:end] {
			entries = append(entries, guestJSON(g))
		}
		out := map[string]any{"entries": entries, "has_more": end < len(all)}
		if end < len(all) {
			out["next_cursor"] = strconv.Itoa(end)
		}
		return out, 200, ""
	case "/v1/events/guests/update-status":
		for _, g := range s.Guests[str(b["event_id"])] {
			if g.ID == str(b["guest_id"]) {
				g.Status = str(b["status"])
				return map[string]any{}, 200, ""
			}
		}
		return nil, 404, "guest not found"
	case "/v1/images/create-upload-url":
		id := s.newID("img")
		return map[string]any{"upload_url": s.URL + "/upload/" + id, "file_url": "https://images.lumacdn.com/mock/" + id}, 200, ""
	case "/v2/webhooks/create":
		s.HookURL = str(b["url"])
		hook := map[string]any{"id": s.newID("whk"), "url": s.HookURL, "secret": s.Secret, "event_types": b["event_types"], "status": "active", "created_at": "2026-01-01T00:00:00Z"}
		s.Webhooks[hook["id"].(string)] = hook
		return hook, 200, ""
	case "/v1/webhooks/list":
		entries := []any{}
		for _, h := range s.Webhooks {
			entries = append(entries, h)
		}
		return map[string]any{"entries": entries, "has_more": false}, 200, ""
	case "/v1/webhooks/delete":
		if _, ok := s.Webhooks[str(b["id"])]; !ok {
			return nil, 404, "webhook not found"
		}
		delete(s.Webhooks, str(b["id"]))
		return map[string]any{}, 200, ""
	}
	return nil, 404, "not mocked"
}

func (s *Server) apply(e *Event, b map[string]any) {
	if v, ok := b["name"].(string); ok {
		e.Name = v
	}
	if v, ok := b["start_at"].(string); ok {
		e.StartAt = v
	}
	if v, ok := b["end_at"].(string); ok {
		e.EndAt = v
	}
	if v, ok := b["timezone"].(string); ok {
		e.Timezone = v
	}
	if v, ok := b["description_md"].(string); ok {
		e.DescriptionMD = v
	}
	if v, ok := b["cover_url"].(string); ok {
		e.CoverURL = v
	}
	if v, ok := b["max_capacity"].(float64); ok {
		n := int64(v)
		e.MaxCapacity = &n
	} else if v, sent := b["max_capacity"]; sent && v == nil {
		e.MaxCapacity = nil
	}
	if v, ok := b["geo_address_json"].(map[string]any); ok {
		e.Address = str(v["address"])
	}
}

// Detail is the event as GET /v1/events/get returns it.
func (s *Server) detail(e *Event) map[string]any {
	counts := map[string]any{}
	for _, st := range []string{"approved", "checked_in", "declined", "invited", "pending_approval", "waitlist"} {
		counts[st] = map[string]any{"guests": 0, "tickets": 0}
	}
	n := map[string]int{}
	for _, g := range s.Guests[e.ID] {
		st := g.Status
		if st == "approved" && g.CheckedInAt != "" {
			st = "checked_in"
		}
		n[st]++
	}
	for st, c := range n {
		counts[st] = map[string]any{"guests": c, "tickets": c}
	}
	var spots any
	if e.MaxCapacity != nil {
		spots = max(0, int(*e.MaxCapacity)-n["approved"]-n["checked_in"])
	}
	wl := "disabled"
	if e.Waitlist {
		wl = "enabled"
	}
	var geo any
	if e.Address != "" {
		geo = map[string]any{"type": "manual", "address": e.Address}
	}
	hosts := []any{}
	for _, h := range e.Hosts {
		hosts = append(hosts, map[string]any{"id": h.ID, "email": h.Email, "name": h.Name, "first_name": nil, "last_name": nil, "avatar_url": "https://images.example/avatar.png"})
	}
	out := map[string]any{"platform": "luma", "id": e.ID, "user_id": nil, "created_by_api_key_id": "key-mock", "calendar_id": "cal-mock",
		"start_at": e.StartAt, "duration_interval": "PT2H", "end_at": e.EndAt, "created_at": "2026-01-01T00:00:00Z", "timezone": e.Timezone, "name": e.Name,
		"geo_address_json": geo, "coordinate": nil, "meeting_url": nil, "location_type": "offline", "location_visibility": "public", "cover_url": e.CoverURL,
		"url": "https://luma.com/" + strings.TrimPrefix(e.ID, "evt-"), "visibility": "public", "waitlist_status": wl, "registration_open": !e.Closed,
		"require_approval": e.RequireApproval, "max_capacity": e.MaxCapacity, "can_register_for_multiple_tickets": false, "spots_remaining": spots,
		"display_price": nil, "feedback_email": nil, "name_requirement": "full-name", "phone_number_requirement": nil, "reminders_disabled": false,
		"show_guest_list": false, "access": "public", "description": e.DescriptionMD, "description_md": e.DescriptionMD, "confirmation_email_md": nil,
		"pending_approval_email_md": nil, "declined_email_md": nil, "hosts": hosts, "guest_counts": counts, "tax_config": nil}
	return out
}

func guestJSON(g *Guest) map[string]any {
	var checked any
	if g.CheckedInAt != "" {
		checked = g.CheckedInAt
	}
	out := map[string]any{"id": g.ID, "user_email": g.Email, "user_name": g.Name, "approval_status": g.Status, "registered_at": g.RegisteredAt}
	if !g.NoTickets {
		out["event_tickets"] = []any{map[string]any{"checked_in_at": checked}}
	}
	return out
}

// Hook signs and sends a webhook delivery to url as Luma would.
func (s *Server) Hook(url, deliveryID, typ string, data any, at time.Time) (*http.Response, error) {
	body, _ := json.Marshal(map[string]any{"type": typ, "actor": map[string]any{"type": "user"}, "data": data})
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Webhook-Id", deliveryID)
	req.Header.Set("Webhook-Timestamp", strconv.FormatInt(at.Unix(), 10))
	req.Header.Set(plus.SignatureHeader, plus.Sign(s.Secret, at, body))
	return http.DefaultClient.Do(req)
}

// EventJSON is an event as a webhook carries it.
func (s *Server) EventJSON(id string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.detail(s.Events[id])
}
