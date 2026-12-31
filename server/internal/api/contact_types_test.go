package api

import (
	"slices"
	"strings"
	"testing"
)

const contactTypesPath = "/api/contact-types"

func newContactType(e *testEnv, name, hue string) string {
	return e.mustOK(e.post(contactTypesPath, map[string]any{"name": name, "hue": hue}, e.officer())).str("type", "id")
}

func newContact(e *testEnv, name string, types ...string) string {
	return e.mustOK(e.post("/api/contacts", map[string]any{"name": name, "types": append([]string{}, types...)}, e.officer())).str("contact", "id")
}

func contactTypesOf(e *testEnv, id string) string {
	types, _ := e.mustOK(e.get("/api/contacts/"+id, e.officer())).at("contact", "types").([]any)
	out := []string{}
	for _, t := range types {
		out = append(out, t.(string))
	}
	return strings.Join(out, ",")
}

func TestContactHasAnyNumberOfTypes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	donor := newContactType(e, "Donor", "pink")
	none, many := newContact(e, "Nobody Yet"), newContact(e, "Dana Advisor", donor, "club_support", "speaker", "speaker")
	if got := contactTypesOf(e, none); got != "" {
		t.Errorf("no types: %q", got)
	}
	if got := contactTypesOf(e, many); got != "speaker,club_support,"+donor {
		t.Errorf("types in their order, once each: %q", got)
	}
	for _, id := range []string{"speaker", "club_support", donor} {
		if s := string(e.mustOK(e.get("/api/contacts?type="+id, e.officer())).Raw); !strings.Contains(s, many) || strings.Contains(s, none) {
			t.Errorf("filter %s: %s", id, s)
		}
	}
	if s := string(e.mustOK(e.get("/api/contacts?type=mentor", e.officer())).Raw); strings.Contains(s, many) {
		t.Errorf("filter mentor: %s", s)
	}
	if s := string(e.mustOK(e.get("/api/search?q=Dana%20Advisor", e.officer())).Raw); !strings.Contains(s, "Speaker, Club Support, Donor") {
		t.Errorf("search names the types: %s", s)
	}
	// A patch without types keeps them, one with types replaces them.
	e.mustOK(e.do("PATCH", "/api/contacts/"+many, map[string]any{"org": "Lab"}, e.officer()))
	if got := contactTypesOf(e, many); got != "speaker,club_support,"+donor {
		t.Errorf("after another field: %q", got)
	}
	e.mustOK(e.do("PATCH", "/api/contacts/"+many, map[string]any{"types": []string{"mentor"}}, e.officer()))
	if got := contactTypesOf(e, many); got != "mentor" {
		t.Errorf("after types: %q", got)
	}
	// An unknown type saves nothing, and older clients hear what changed.
	path := "/api/contacts/" + many
	expectStatus(t, "unknown type", e.do("PATCH", path, map[string]any{"name": "Changed", "types": []string{"speaker", "missing"}}, e.officer()), 400)
	expectStatus(t, "unknown type on create", e.post("/api/contacts", map[string]any{"name": "Changed", "types": []string{"missing"}}, e.officer()), 400)
	if n := e.scalar(`SELECT count(*) FROM contacts WHERE name='Changed'`); n != int64(0) || contactTypesOf(e, many) != "mentor" {
		t.Errorf("a refused save left %v changes", n)
	}
	expectStatus(t, "old type", e.post("/api/contacts", map[string]any{"name": "Old", "type": "both"}, e.officer()), 400)
	expectStatus(t, "old club support", e.do("PATCH", path, map[string]any{"clubSupport": true}, e.officer()), 400)
	expectStatus(t, "old filter", e.get("/api/contacts?clubSupport=true", e.officer()), 400)
	expectStatus(t, "unknown filter", e.get("/api/contacts?type=both", e.officer()), 400)
}

func TestContactTypeLifecycle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := newContactType(e, "  Café partner ", "pink")
	list := e.mustOK(e.get(contactTypesPath, e.officer())).list("items")
	var ids []string
	for _, v := range list {
		ids = append(ids, v.(map[string]any)["id"].(string))
	}
	if !slices.Equal(ids, []string{"speaker", "mentor", "club_support", id}) {
		t.Fatalf("a new type goes last: %v", ids)
	}
	if v := list[3].(map[string]any); v["name"] != "Café partner" || v["builtin"] != false || v["contacts"] != float64(0) {
		t.Fatalf("new type: %v", v)
	}

	post := func(name, hue any) int {
		return e.post(contactTypesPath, map[string]any{"name": name, "hue": hue}, e.officer()).Status
	}
	patch := func(id string, body map[string]any) int {
		return e.do("PATCH", contactTypesPath+"/"+id, body, e.officer()).Status
	}
	for label, got := range map[string][2]int{
		"duplicate, other case":    {post("CAFÉ PARTNER", "blue"), 409},
		"duplicate of a built-in":  {post(" speaker", "blue"), 409},
		"blank name":               {post("  ", "blue"), 400},
		"41 characters":            {post(strings.Repeat("é", 41), "blue"), 400},
		"unknown hue":              {post("Red", "red"), 400},
		"free color":               {post("Red", "#ff0000"), 400},
		"no hue":                   {post("Red", nil), 400},
		"rename to a taken name":   {patch(id, map[string]any{"name": "MENTOR"}), 409},
		"recolor to unknown":       {patch(id, map[string]any{"hue": "red"}), 400},
		"rename one that is gone":  {patch("missing", map[string]any{"name": "New"}), 404},
		"delete one that is gone":  {e.do("DELETE", contactTypesPath+"/missing", nil, e.officer()).Status, 404},
		"delete speaker":           {e.do("DELETE", contactTypesPath+"/speaker", nil, e.officer()).Status, 409},
		"delete mentor":            {e.do("DELETE", contactTypesPath+"/mentor", nil, e.director()).Status, 409},
		"delete club support":      {e.do("DELETE", contactTypesPath+"/club_support", nil, e.officer()).Status, 409},
		"40 characters":            {post(strings.Repeat("é", 40), "slate"), 200},
		"its own name, other case": {patch(id, map[string]any{"name": "CAFÉ partner"}), 200},
		"rename a built-in":        {patch("mentor", map[string]any{"name": "Coach", "hue": "olive"}), 200},
		"nothing changed":          {patch("mentor", map[string]any{"name": "Coach"}), 200},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: %d, want %d", label, got[0], got[1])
		}
	}
	// A renamed built-in type still does its job: the roster goes by its id.
	mentor := newContact(e, "Renamed Mentor", "mentor")
	e.mustOK(e.do("PUT", contactMentors+mentor+"/settings", map[string]any{"available": true, "maxProjects": nil}, e.director()))

	// Deleting takes off this tag only. The contacts, their other types and links stay.
	keep, only := newContact(e, "Keep Both", "speaker", id), newContact(e, "Only This", id)
	event := e.scalar(`SELECT id FROM events LIMIT 1`)
	e.mustOK(e.do("PATCH", "/api/contacts/"+keep, map[string]any{"eventIds": []any{event}}, e.officer()))
	e.mustOK(e.do("DELETE", contactTypesPath+"/"+id, nil, e.officer()))
	if a, b := contactTypesOf(e, keep), contactTypesOf(e, only); a != "speaker" || b != "" {
		t.Errorf("after the delete: %q and %q", a, b)
	}
	if n := e.scalar(`SELECT count(*) FROM contact_events WHERE contact_id=?`, keep); n != int64(1) {
		t.Errorf("%v event links left", n)
	}
	before, _ := e.scalar(`SELECT before_json FROM audit_log WHERE action='contact_type.deleted' AND entity_type='contact_type' AND entity_id=?`, id).(string)
	if !strings.Contains(before, keep) || !strings.Contains(before, only) || !strings.Contains(before, "CAFÉ partner") {
		t.Errorf("the audit entry names the type and its contacts: %s", before)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE entity_type='contact_type'`); n != int64(5) {
		t.Errorf("%v audit entries, want 5: refusals and unchanged saves write none", n)
	}
	// Deleting a contact takes its links along.
	e.mustOK(e.do("DELETE", "/api/contacts/"+keep, nil, e.officer()))
	if n := e.scalar(`SELECT count(*) FROM contact_type_links WHERE contact_id=?`, keep); n != int64(0) {
		t.Errorf("%v links left", n)
	}
}

func TestContactTypesAreForOfficers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := newContactType(e, "Donor", "pink")
	mentor := e.portalLogin("lp-account-maya")
	for _, r := range []struct {
		method, path string
		body         map[string]any
	}{
		{"GET", contactTypesPath, nil},
		{"POST", contactTypesPath, map[string]any{"name": "Vendor", "hue": "blue"}},
		{"PATCH", contactTypesPath + "/" + id, map[string]any{"name": "Vendor"}},
		{"DELETE", contactTypesPath + "/" + id, nil},
	} {
		expectStatus(t, "anonymous "+r.method, e.do(r.method, r.path, r.body, actor{}), 401)
		expectStatus(t, "portal mentor "+r.method, e.do(r.method, r.path, r.body, mentor), 401)
	}
	_, tokens := connectAgent(t, e, "user-priya", "Claude")
	if text, isErr := toolCall(e, tokens.str("access_token"), "delete_contact_type", map[string]any{"id": id}); isErr {
		t.Fatalf("an officer's agent: %s", text)
	}
	if text, isErr := toolCall(e, tokens.str("access_token"), "create_contact", map[string]any{"body": map[string]any{"name": "Old agent", "type": "both"}}); !isErr || !strings.Contains(text, "types") {
		t.Fatalf("an agent with the old tools: %v %s", isErr, text)
	}
}

// The officer is asked for again inside the write.
func TestContactTypeWritesReloadTheOfficerAtCommit(t *testing.T) {
	e := newEnv(t)
	id := newContactType(e, "Donor", "pink")
	off := func() { e.exec(`UPDATE users SET active=0 WHERE id='user-director'`) }
	on := func() { e.exec(`UPDATE users SET active=1 WHERE id='user-director'`) }
	for _, r := range []struct {
		method, path string
		body         map[string]any
	}{
		{"POST", contactTypesPath, map[string]any{"name": "Vendor", "hue": "blue"}},
		{"PATCH", contactTypesPath + "/" + id, map[string]any{"name": "Vendor"}},
		{"DELETE", contactTypesPath + "/" + id, nil},
	} {
		if got := pausedDirectorRequest(t, e, r.method, r.path, r.body, off); got.Status != 401 && got.Status != 403 {
			t.Errorf("%s after the account was turned off: %d %s", r.method, got.Status, got.Raw)
		}
		on()
	}
	if n := e.scalar(`SELECT count(*) FROM contact_types WHERE name='Donor'`); n != int64(1) {
		t.Errorf("a refused write changed or deleted the type")
	}
	if n := e.scalar(`SELECT count(*) FROM contact_types WHERE name='Vendor'`); n != int64(0) {
		t.Errorf("a refused write made or renamed a type: %v named Vendor", n)
	}
}
