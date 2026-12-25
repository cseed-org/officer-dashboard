package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestContactLifecycleAndOutreach(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	expectStatus(t, "anonymous", e.get("/api/contacts", actor{}), 401)
	created := e.mustOK(e.post("/api/contacts", map[string]any{"name": "Ada Example", "org": "Climate Lab", "type": "both", "topics": []string{"Climate tech", " climate TECH ", "R&D"}, "notes": "General context"}, e.officer()))
	var body struct {
		Contact struct {
			ID string `json:"id"`
		}
	}
	if err := json.Unmarshal(created.Raw, &body); err != nil {
		t.Fatal(err)
	}
	id := body.Contact.ID
	path := "/api/contacts/" + id
	if id == "" {
		t.Fatal("no contact ID")
	}
	e.mustOK(e.post(path+"/outreach", map[string]any{"date": "2026-10-30T10:00:00-07:00", "channel": "email", "outcome": "interested", "note": "Latest"}, e.officer()))
	e.mustOK(e.post(path+"/outreach", map[string]any{"date": "2026-10-30T16:00:00Z", "channel": "linkedin", "outcome": "awaiting_reply", "note": "Older"}, e.director()))
	updated := e.mustOK(e.do("PATCH", path, map[string]any{"org": "New lab"}, e.director()))
	var v struct {
		Contact struct {
			Notes  string   `json:"notes"`
			Topics []string `json:"topics"`
			Last   struct {
				OfficerID string `json:"officerId"`
				Note      string `json:"note"`
			} `json:"lastOutreach"`
		}
	}
	if err := json.Unmarshal(updated.Raw, &v); err != nil {
		t.Fatal(err)
	}
	if v.Contact.Last.OfficerID != "user-priya" || v.Contact.Last.Note != "Latest" || v.Contact.Notes != "General context" || len(v.Contact.Topics) != 2 {
		t.Fatalf("incorrect contact: %s", updated.Raw)
	}
	for _, url := range []string{"/api/contacts?type=mentor&topic=climate%20TECH", "/api/contacts?q=New%20lab", "/api/search?q=Ada%20Example", "/api/search?q=R%26D"} {
		r := e.mustOK(e.get(url, e.officer()))
		if !strings.Contains(string(r.Raw), id) {
			t.Fatalf("missing result %s", r.Raw)
		}
	}
	var eventID string
	if err := e.db.R.QueryRow(`SELECT id FROM events LIMIT 1`).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	linked := e.mustOK(e.do("PATCH", path, map[string]any{"eventIds": []string{eventID}, "email": " ada@example.org ", "linkedin": " https://linkedin.com/in/ada "}, e.officer()))
	if !strings.Contains(string(linked.Raw), eventID) || !strings.Contains(string(linked.Raw), `"email":"ada@example.org"`) {
		t.Fatalf("link or normalization: %s", linked.Raw)
	}
	expectStatus(t, "duplicate event", e.do("PATCH", path, map[string]any{"eventIds": []string{eventID, eventID}}, e.officer()), 400)
	expectStatus(t, "bad event", e.do("PATCH", path, map[string]any{"name": "Should rollback", "eventIds": []string{"missing"}}, e.officer()), 400)
	if r := e.mustOK(e.get(path, e.officer())); strings.Contains(string(r.Raw), "Should rollback") {
		t.Fatal("partial update escaped rollback")
	}
	for _, b := range []map[string]any{{"name": " "}, {"type": "other"}, {"email": "bad"}, {"topics": []string{" "}}, {"topics": nil}, {"linkedin": "javascript:alert(1)"}} {

		expectStatus(t, "invalid patch", e.do("PATCH", path, b, e.officer()), 400)
	}
	expectStatus(t, "missing", e.get("/api/contacts/missing", e.officer()), 404)
	e.mustOK(e.do("DELETE", path, nil, e.officer()))
	expectStatus(t, "deleted", e.get(path, e.officer()), 404)
	var n int
	if err := e.db.R.QueryRow(`SELECT count(*) FROM contact_outreach WHERE contact_id=?`, id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("orphan outreach %d %v", n, err)
	}
	if err := e.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE entity_id=?`, id).Scan(&n); err != nil || n != 6 {
		t.Fatalf("audit mutations %d %v", n, err)
	}
}

func TestContactSpeakingHistory(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	created := e.mustOK(e.post("/api/contacts", map[string]any{"name": "Spoken contact", "type": "speaker", "hasSpokenForUs": true}, e.officer()))
	var v struct {
		Contact struct {
			ID        string `json:"id"`
			HasSpoken bool   `json:"hasSpokenForUs"`
		}
	}
	if err := json.Unmarshal(created.Raw, &v); err != nil {
		t.Fatal(err)
	}
	if !v.Contact.HasSpoken {
		t.Fatalf("missing history: %s", created.Raw)
	}
	path := "/api/contacts/" + v.Contact.ID
	for _, b := range []map[string]any{{"hasSpokenForUs": nil}, {"hasSpokenForUs": "true"}, {"hasSpokenForUs": 1}} {
		expectStatus(t, "invalid boolean", e.do("PATCH", path, b, e.officer()), 400)
	}
	expectStatus(t, "invalid filter", e.get("/api/contacts?hasSpokenForUs=yes", e.officer()), 400)
	preserved := e.mustOK(e.do("PATCH", path, map[string]any{"org": "Updated"}, e.officer()))
	if !strings.Contains(string(preserved.Raw), `"hasSpokenForUs":true`) {
		t.Fatal("omitted flag lost")
	}
	for _, flag := range []string{"true", "false"} {
		r := e.mustOK(e.get("/api/contacts?hasSpokenForUs="+flag, e.officer()))
		if strings.Contains(string(r.Raw), v.Contact.ID) != (flag == "true") {
			t.Fatalf("wrong filter: %s", r.Raw)
		}
	}
	updated := e.mustOK(e.do("PATCH", path, map[string]any{"hasSpokenForUs": false}, e.officer()))
	if !strings.Contains(string(updated.Raw), `"hasSpokenForUs":false`) {
		t.Fatal("cannot clear flag")
	}
	search := e.mustOK(e.get("/api/search?q=Spoken%20contact", e.officer()))
	if !strings.Contains(string(search.Raw), "/contacts?person="+v.Contact.ID) {
		t.Fatalf("wrong search link: %s", search.Raw)
	}
	var before, after string
	if err := e.db.R.QueryRow(`SELECT before_json,after_json FROM audit_log WHERE entity_id=? AND action='contact.updated' ORDER BY rowid DESC LIMIT 1`, v.Contact.ID).Scan(&before, &after); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(before, `"hasSpokenForUs":true`) || !strings.Contains(after, `"hasSpokenForUs":false`) {
		t.Fatalf("audit history: %s %s", before, after)
	}
	created = e.mustOK(e.post("/api/contacts", map[string]any{"name": "New contact", "type": "mentor"}, e.officer()))
	if !strings.Contains(string(created.Raw), `"hasSpokenForUs":false`) {
		t.Fatal("new default not false")
	}
}

func TestLegacySpeakersRedirect(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, path := range []string{"/speakers?id=contact-1", "/speakers/?id=contact-1"} {
		r := e.get(path, e.officer())
		expectStatus(t, "redirect", r, 308)
		if r.Header.Get("Location") != "/contacts?id=contact-1&tab=speakers" {
			t.Fatalf("lost deep link: %s", r.Header.Get("Location"))
		}
	}
}

func TestContactClubSupportFlagAndFilter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	post := func(name string, extra map[string]any) string {
		b := map[string]any{"name": name, "type": "mentor"}
		for k, v := range extra {
			b[k] = v
		}
		r := e.mustOK(e.post("/api/contacts", b, e.officer()))
		return r.at("contact", "id").(string)
	}
	plain := post("Plain Person", nil)
	support := post("Dana Advisor", map[string]any{"clubSupport": true})
	if r := e.mustOK(e.get("/api/contacts/"+plain, e.officer())); r.at("contact", "clubSupport") != false {
		t.Fatalf("default should be false: %s", r.Raw)
	}
	r := e.mustOK(e.get("/api/contacts?clubSupport=true", e.officer()))
	if s := string(r.Raw); !strings.Contains(s, support) || strings.Contains(s, plain) {
		t.Fatalf("filter true: %s", s)
	}
	e.mustOK(e.do("PATCH", "/api/contacts/"+plain, map[string]any{"clubSupport": true}, e.officer()))
	e.mustOK(e.do("PATCH", "/api/contacts/"+support, map[string]any{"clubSupport": false}, e.officer()))
	r = e.mustOK(e.get("/api/contacts?clubSupport=true", e.officer()))
	if s := string(r.Raw); !strings.Contains(s, plain) || strings.Contains(s, support) {
		t.Fatalf("after toggle: %s", s)
	}
	expectStatus(t, "bad filter", e.get("/api/contacts?clubSupport=maybe", e.officer()), 400)
}

const contactMentors = "/api/buildspace-launchpad/mentors/"

// mentorWithAccount is a mentor contact with roster settings, an active portal account and a portal session.
func mentorWithAccount(t *testing.T, e *testEnv, name, discordID string) (contactID, accountID string) {
	t.Helper()
	email := strings.ToLower(strings.ReplaceAll(name, " ", ".")) + "@example.org"
	contactID = e.mustOK(e.post("/api/contacts", map[string]any{"name": name, "type": "mentor", "email": email}, e.officer())).str("contact", "id")
	e.mustOK(e.do("PUT", contactMentors+contactID+"/settings", map[string]any{"available": true, "maxProjects": 2}, e.director()))
	accountID = e.mustOK(e.post(contactMentors+contactID+"/invite", map[string]any{"method": "link"}, e.director())).str("account", "id")
	e.activate(accountID, discordID)
	return contactID, accountID
}

func contactRows(e *testEnv, contactID, accountID string) int64 {
	return e.scalar(`SELECT (SELECT count(*) FROM contacts WHERE id=?)+(SELECT count(*) FROM buildspace_launchpad_accounts WHERE id=?)+
 (SELECT count(*) FROM buildspace_launchpad_sessions WHERE account_id=?)+(SELECT count(*) FROM buildspace_launchpad_mentor_settings WHERE contact_id=?)`,
		contactID, accountID, accountID, contactID).(int64)
}

func TestContactDeleteWithPortalAccountNeedsManageLaunchpad(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id, account := mentorWithAccount(t, e, "Mira Mentor", "discord-mira")
	deletions := `SELECT count(*) FROM audit_log WHERE entity_id IN (?,?) AND action LIKE '%.deleted'`

	r := e.do("DELETE", "/api/contacts/"+id, nil, e.officer())
	if r.Status != 403 || !strings.Contains(string(r.Raw), "Mira Mentor has a Launchpad portal account") || !strings.Contains(string(r.Raw), "Manage Launchpad") {
		t.Errorf("officer without the permission: %d %s", r.Status, r.Raw)
	}
	_, tokens := connectAgent(t, e, "user-priya", "Claude")
	if text, isErr := toolCall(e, tokens.str("access_token"), "delete_contact", map[string]any{"id": id}); !isErr || !strings.Contains(text, "Manage Launchpad") {
		t.Errorf("their agent: %v %s", isErr, text)
	}
	if n := contactRows(e, id, account); n != 4 {
		t.Fatalf("a refused delete left %d of 4 rows", n)
	}
	if n := e.scalar(deletions, id, account); n != int64(0) {
		t.Fatalf("a refused delete wrote %v audit entries", n)
	}

	e.mustOK(e.do("DELETE", "/api/contacts/"+id, nil, e.director()))
	if n := contactRows(e, id, account); n != 0 {
		t.Fatalf("%d rows left", n)
	}
	if n := e.scalar(deletions, id, account); n != int64(2) {
		t.Fatalf("want an audit entry each for the contact and the account, got %v", n)
	}
	before, _ := e.scalar(`SELECT before_json FROM audit_log WHERE action='buildspace_launchpad.account.deleted' AND entity_type='buildspace_launchpad_account' AND entity_id=? AND actor_user_id='user-director'`, account).(string)
	for _, want := range []string{`"email":"mira.mentor@example.org"`, `"kind":"mentor"`, `"status":"active"`, `"contactId":"` + id + `"`} {
		if !strings.Contains(before, want) {
			t.Errorf("account audit %s has no %s", before, want)
		}
	}

	id, account = mentorWithAccount(t, e, "Noor Mentor", "discord-noor")
	_, tokens = connectAgent(t, e, "user-director", "Claude")
	if text, isErr := toolCall(e, tokens.str("access_token"), "delete_contact", map[string]any{"id": id}); isErr {
		t.Fatalf("agent with the permission: %s", text)
	}
	if n := contactRows(e, id, account); n != 0 {
		t.Fatalf("%d rows left", n)
	}
}

// Roster settings alone are no account: they go with the contact, whoever deletes it.
func TestContactDeleteWithoutPortalAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/contacts", map[string]any{"name": "Omar Mentor", "type": "mentor"}, e.officer())).str("contact", "id")
	e.mustOK(e.do("PUT", contactMentors+id+"/settings", map[string]any{"available": false, "maxProjects": nil}, e.director()))
	e.mustOK(e.do("DELETE", "/api/contacts/"+id, nil, e.officer()))
	if n := contactRows(e, id, ""); n != 0 {
		t.Fatalf("%d rows left", n)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='buildspace_launchpad.account.deleted'`); n != int64(0) {
		t.Fatalf("%v account deletions in the audit log", n)
	}
}

func TestContactDeleteReloadsPermissionAtCommit(t *testing.T) {
	e := newEnv(t)
	id, account := mentorWithAccount(t, e, "Pia Mentor", "discord-pia")
	r := pausedDirectorRequest(t, e, "DELETE", "/api/contacts/"+id, nil, func() { demoteDirector(e) })
	expectStatus(t, "permission lost before the write", r, 403)
	if n := contactRows(e, id, account); n != 4 {
		t.Fatalf("a refused delete left %d of 4 rows", n)
	}
}
