package api

import (
	"strings"
	"testing"
	"time"
)

// The sign-in email is derived: the school email, or the personal email while
// "Use personal email for sign-in" is on (access_email.go).

func signInRow(e *testEnv, userID string) string {
	return e.scalar(`SELECT coalesce(school_email,'-')||'|'||coalesce(personal_email,'-')||'|'||access_use_personal||'|'||coalesce(access_email,'-') FROM users WHERE id=?`, userID).(string)
}

func TestSignInEmailFollowsSchoolPersonalAndTheFlag(t *testing.T) {
	e := newEnv(t)
	d := e.director()
	patch := func(label, id string, body map[string]any, want string) {
		t.Helper()
		r := e.mustOK(e.do("PATCH", "/api/admin/users/"+id, body, d))
		if got := signInRow(e, id); got != want {
			t.Fatalf("%s: %s, want %s (%s)", label, got, want, r.Raw)
		}
	}
	patch("school email", "user-priya", map[string]any{"schoolEmail": " Priya@School.EDU "}, "priya@school.edu|priya@example.org|0|priya@school.edu")
	patch("personal email changes, school in use", "user-priya", map[string]any{"personalEmail": "priya@home.example"}, "priya@school.edu|priya@home.example|0|priya@school.edu")
	patch("flag on", "user-priya", map[string]any{"usePersonalEmail": true}, "priya@school.edu|priya@home.example|1|priya@home.example")
	patch("personal email changes, in use", "user-priya", map[string]any{"personalEmail": "p2@home.example"}, "priya@school.edu|p2@home.example|1|p2@home.example")
	patch("school email changes, personal in use", "user-priya", map[string]any{"schoolEmail": "p2@school.edu"}, "p2@school.edu|p2@home.example|1|p2@home.example")
	patch("flag off", "user-priya", map[string]any{"usePersonalEmail": false}, "p2@school.edu|p2@home.example|0|p2@school.edu")
	// accessEmail is still accepted for one release, as the school email.
	r := e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"accessEmail": "P3@school.edu"}, d))
	if r.str("user", "schoolEmail") != "p3@school.edu" || r.str("user", "accessEmail") != "p3@school.edu" || signInRow(e, "user-priya") != "p3@school.edu|p2@home.example|0|p3@school.edu" {
		t.Fatalf("alias: %s", r.Raw)
	}
	if a := e.scalar(`SELECT after_json FROM audit_log WHERE action='user.updated' AND entity_id='user-priya' ORDER BY rowid DESC LIMIT 1`).(string); !strings.Contains(a, `"schoolEmail":"p3@school.edu"`) || !strings.Contains(a, `"accessEmail":"p3@school.edu"`) {
		t.Errorf("audit: %s", a)
	}

	bad := func(label string, body map[string]any, field string) {
		t.Helper()
		r := e.do("PATCH", "/api/admin/users/user-priya", body, d)
		if r.Status != 400 || !strings.Contains(string(r.Raw), `"`+field+`"`) {
			t.Errorf("%s → %d %s, want a 400 on %s", label, r.Status, r.Raw, field)
		}
	}
	bad("clear the school email", map[string]any{"schoolEmail": nil}, "schoolEmail")
	bad("clear the school email by alias", map[string]any{"accessEmail": ""}, "accessEmail")
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"usePersonalEmail": true}, d))
	bad("clear the personal email while it is used", map[string]any{"personalEmail": nil}, "personalEmail")
	// Ava has no personal email in this test: the flag needs one.
	e.exec(`UPDATE users SET personal_email=NULL WHERE id='user-ava'`)
	e.mustOK(e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"schoolEmail": "ava@school.edu"}, d))
	r = e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"usePersonalEmail": true}, d)
	if r.Status != 400 || !strings.Contains(string(r.Raw), "usePersonalEmail") {
		t.Fatalf("flag without a personal email → %d %s", r.Status, r.Raw)
	}
	// Both in one request is fine.
	patch("personal email and flag together", "user-ava", map[string]any{"personalEmail": "ava@home.example", "usePersonalEmail": true}, "ava@school.edu|ava@home.example|1|ava@home.example")
	if got := signInRow(e, "user-priya"); got != "p3@school.edu|p2@home.example|1|p2@home.example" {
		t.Fatalf("refused changes moved Priya's emails: %s", got)
	}

	// The flag follows the sign-in email rules: an officer can't, a director can't for a
	// director, and nobody switches their own.
	refused(t, "officer sets the flag", e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"usePersonalEmail": false}, e.officer()), "director role")
	refused(t, "director sets a director's", e.do("PATCH", "/api/admin/users/user-director", map[string]any{"usePersonalEmail": true}, d), "Requires leadership role")
	owner := e.as("user-leadership")
	e.mustOK(e.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "sam@school.edu"}, owner))
	refused(t, "owner sets their own", e.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"usePersonalEmail": true}, owner), "your own sign-in email")
	e.mustOK(e.do("PATCH", "/api/admin/users/user-director", map[string]any{"schoolEmail": "jordan@school.edu", "usePersonalEmail": true}, owner))
	if got := signInRow(e, "user-director"); got != "jordan@school.edu|jordan@example.org|1|jordan@example.org" {
		t.Fatalf("leadership sets a director's flag: %s", got)
	}

	// Uniqueness is on the result: a second person may not end up with the same sign-in email.
	r = e.do("PATCH", "/api/admin/users/user-marcus", map[string]any{"schoolEmail": "p3@school.edu", "personalEmail": "p2@home.example", "usePersonalEmail": true}, d)
	expectStatus(t, "same sign-in email as Priya", r, 409)
	if !strings.Contains(string(r.Raw), "Priya Shah") {
		t.Errorf("409 should name who has it: %s", r.Raw)
	}
	// The same school email is fine while one of the two signs in with their personal email.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-marcus", map[string]any{"schoolEmail": "p3@school.edu"}, d))
}

func TestAddPersonTakesSchoolAndPersonalEmail(t *testing.T) {
	e := newEnv(t)
	d := e.director()
	r := e.post("/api/admin/users", map[string]any{"discordId": "100000000000000901", "name": "Noor Ali", "subteamId": "team-events", "personalEmail": "noor@home.example"}, d)
	if r.Status != 400 || !strings.Contains(string(r.Raw), "schoolEmail") {
		t.Fatalf("no school email → %d %s", r.Status, r.Raw)
	}
	r = e.post("/api/admin/users", map[string]any{"discordId": "100000000000000901", "name": "Noor Ali", "subteamId": "team-events", "schoolEmail": "noor@school.edu", "usePersonalEmail": true}, d)
	if r.Status != 400 || !strings.Contains(string(r.Raw), "usePersonalEmail") {
		t.Fatalf("flag without personal → %d %s", r.Status, r.Raw)
	}
	created := e.mustOK(e.post("/api/admin/users", map[string]any{"discordId": "100000000000000901", "name": "Noor Ali", "subteamId": "team-events", "schoolEmail": "Noor@School.edu", "personalEmail": "noor@home.example", "usePersonalEmail": true}, d))
	id := created.str("user", "id")
	if got := signInRow(e, id); got != "noor@school.edu|noor@home.example|1|noor@home.example" {
		t.Fatalf("created: %s", got)
	}
	// The alias still works for one release.
	alias := e.mustOK(e.post("/api/admin/users", map[string]any{"discordId": "100000000000000902", "name": "Lee", "subteamId": "team-events", "accessEmail": "lee@school.edu"}, d))
	if got := signInRow(e, alias.str("user", "id")); got != "lee@school.edu|-|0|lee@school.edu" {
		t.Fatalf("alias: %s", got)
	}
}

// An invite carries both emails and the flag until it is accepted; the new account starts
// with them, and onboarding shows them so the officer does not type them again. In their own
// profile a person cannot change whichever of the two is their sign-in email.
func TestInviteEmailsPrefillTheProfileAndTheSignInOneIsLocked(t *testing.T) {
	e := discordEnv(t, `{"id":"`+inviteeID+`","username":"alex","global_name":"Alex"}`, nil)
	body := map[string]any{"name": "Alex Chen", "discordId": inviteeID, "subteamId": "team-events", "method": "link", "schoolEmail": "Alex@School.edu", "personalEmail": "alex@home.example"}
	inv := e.mustOK(e.post("/api/invites", body, e.director()))
	id := inv.str("invite", "id")
	if inv.str("invite", "schoolEmail") != "alex@school.edu" || inv.str("invite", "personalEmail") != "alex@home.example" || inv.str("invite", "accessEmail") != "alex@school.edu" {
		t.Fatalf("invite: %s", inv.Raw)
	}
	ed := e.mustOK(e.do("PATCH", "/api/invites/"+id, map[string]any{"usePersonalEmail": true}, e.director()))
	if ed.str("invite", "accessEmail") != "alex@home.example" {
		t.Fatalf("invite flag: %s", ed.Raw)
	}
	for what, r := range map[string]reply{
		"clear the school email":          e.do("PATCH", "/api/invites/"+id, map[string]any{"schoolEmail": nil}, e.director()),
		"clear the personal email in use": e.do("PATCH", "/api/invites/"+id, map[string]any{"personalEmail": ""}, e.director()),
	} {
		expectStatus(t, what, r, 400)
	}
	// A re-invite that leaves the fields out keeps them and the flag.
	re := e.mustOK(e.post("/api/invites", map[string]any{"name": "Alex Chen", "discordId": inviteeID, "subteamId": "team-events", "method": "link"}, e.director()))
	if re.str("invite", "accessEmail") != "alex@home.example" {
		t.Fatalf("re-invite: %s", re.Raw)
	}
	cb := signInAsInvitee(t, e, "invite="+re.str("token"))
	if cb.Header.Get("Location") != "/onboarding" {
		t.Fatalf("invitee → %s", cb.Header.Get("Location"))
	}
	userID := e.scalar(`SELECT id FROM users WHERE discord_id=?`, inviteeID).(string)
	if got := signInRow(e, userID); got != "alex@school.edu|alex@home.example|1|alex@home.example" {
		t.Fatalf("account: %s", got)
	}
	me := e.as(userID)
	prof := e.mustOK(e.get("/api/me/profile", me))
	if prof.str("emails", "schoolEmail") != "alex@school.edu" || prof.str("emails", "personalEmail") != "alex@home.example" || prof.str("emails", "signInUses") != "personal" {
		t.Fatalf("prefill: %s", prof.Raw)
	}
	save := func(extra map[string]any) reply {
		b := map[string]any{"phone": "+1 206 555 0100", "birthday": "01-15"}
		for k, v := range extra {
			b[k] = v
		}
		return e.do("PUT", "/api/me/profile", b, me)
	}
	// Saving without the email fields, or with them unchanged, keeps them.
	e.mustOK(save(nil))
	e.mustOK(save(map[string]any{"schoolEmail": "alex@school.edu", "personalEmail": "alex@home.example"}))
	// The personal email is their sign-in email: locked.
	r := save(map[string]any{"personalEmail": "other@home.example"})
	if r.Status != 400 || !strings.Contains(string(r.Raw), "This is your sign-in email. Ask an admin to change it.") {
		t.Fatalf("change own sign-in email → %d %s", r.Status, r.Raw)
	}
	// The school email is not: it changes, and the sign-in email stays.
	got := e.mustOK(save(map[string]any{"schoolEmail": "alex.chen@school.edu"}))
	if got.str("profile", "schoolEmail") != "alex.chen@school.edu" || signInRow(e, userID) != "alex.chen@school.edu|alex@home.example|1|alex@home.example" {
		t.Fatalf("school change: %s / %s", got.Raw, signInRow(e, userID))
	}
	// Once an admin switches them back to the school email, that one is locked instead.
	e.mustOK(e.do("PATCH", "/api/admin/users/"+userID, map[string]any{"usePersonalEmail": false}, e.director()))
	if r := save(map[string]any{"schoolEmail": "x@school.edu"}); r.Status != 400 || !strings.Contains(string(r.Raw), "schoolEmail") {
		t.Fatalf("change own school email while it is the sign-in one → %d %s", r.Status, r.Raw)
	}
	e.mustOK(save(map[string]any{"personalEmail": "alex2@home.example"}))
	e.mustOK(save(map[string]any{"personalEmail": nil}))
	if got := signInRow(e, userID); got != "alex.chen@school.edu|-|0|alex.chen@school.edu" {
		t.Fatalf("after own edits: %s", got)
	}
}

// Someone who predates the rule and has no school email may give one in their own profile:
// it becomes their sign-in email.
func TestOwnProfileMayGiveAMissingSchoolEmail(t *testing.T) {
	e := newEnv(t)
	off := e.officer()
	r := e.mustOK(e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0100", "birthday": "01-15", "schoolEmail": "priya@school.edu"}, off))
	if r.str("emails", "signInUses") != "school" || signInRow(e, "user-priya") != "priya@school.edu|priya@example.org|0|priya@school.edu" {
		t.Fatalf("%s / %s", r.Raw, signInRow(e, "user-priya"))
	}
	// Not one someone else already signs in with.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"schoolEmail": "taken@school.edu"}, e.director()))
	e.exec(`UPDATE users SET school_email=NULL, access_email=NULL WHERE id='user-priya'`)
	if r := e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0100", "birthday": "01-15", "schoolEmail": "taken@school.edu"}, off); r.Status != 400 || strings.Contains(string(r.Raw), "Ava") {
		t.Fatalf("taken school email → %d %s", r.Status, r.Raw)
	}
}

// Capture maps the verified Cloudflare address onto the person's two emails.
func TestCaptureMapsOntoSchoolAndPersonalEmail(t *testing.T) {
	a := newAccessSigner(t)
	e := newEnv(t, func(c *Config) { c.Access = a.verifier })
	d := through(e.director(), a.sign(captureAud, map[string]any{"sub": "s"}))
	sign := func(id, email string) {
		t.Helper()
		e.mustOK(e.get("/api/me", through(e.as(id), a.person(email))))
	}
	// 1. No school email: the address becomes it.
	sign("user-priya", "Priya@School.edu")
	if got := signInRow(e, "user-priya"); got != "priya@school.edu|priya@example.org|0|priya@school.edu" {
		t.Fatalf("no school email: %s", got)
	}
	if a := e.scalar(`SELECT after_json FROM audit_log WHERE action='access_email.captured' AND entity_id='user-priya'`).(string); !strings.Contains(a, `"schoolEmail":"priya@school.edu"`) {
		t.Errorf("captured audit: %s", a)
	}
	// 2. Their personal email: the flag goes on.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"schoolEmail": "ava@school.edu"}, d))
	sign("user-ava", "ava@example.org")
	if got := signInRow(e, "user-ava"); got != "ava@school.edu|ava@example.org|1|ava@example.org" {
		t.Fatalf("personal email: %s", got)
	}
	// 3. Their school email: nothing to do.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-riley", map[string]any{"schoolEmail": "riley@school.edu"}, d))
	before := e.scalar(`SELECT count(*) FROM audit_log`).(int64)
	sign("user-riley", "riley@school.edu")
	if got := signInRow(e, "user-riley"); got != "riley@school.edu|riley@example.org|0|riley@school.edu" || e.scalar(`SELECT count(*) FROM audit_log`).(int64) != before {
		t.Fatalf("school email: %s", got)
	}
	// 4. Anything else: one conflict entry, nothing changes.
	sign("user-riley", "riley@elsewhere.example")
	sign("user-riley", "riley@elsewhere.example")
	if got := signInRow(e, "user-riley"); got != "riley@school.edu|riley@example.org|0|riley@school.edu" {
		t.Fatalf("other address changed the emails: %s", got)
	}
	if n := auditActions(e, "access_email.conflict", "user-riley"); n != 1 {
		t.Fatalf("%d conflict entries, want 1", n)
	}
}

// The sync follows each change: the new address goes in and the old one comes out.
func TestSyncFollowsEachEmailChange(t *testing.T) {
	s := newSyncEnv(t)
	owner, d := s.as("user-leadership"), s.director()
	s.mustOK(s.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "owner@school.edu"}, owner))
	s.mustOK(s.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya@school.edu"}, d))
	s.pass()
	st := s.mustOK(s.get("/api/admin/access-sync", owner))
	s.mustOK(s.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": st.str("held", "fingerprint")}, owner))
	s.pass()
	group := func() string { return "," + strings.Join(s.fake.Emails(), ",") + "," }
	check := func(label, in, out string) {
		t.Helper()
		// A day apart: the sync holds a second account removal within 24 hours in a group
		// this small for an owner (guard G3).
		s.later(25 * time.Hour)
		s.pass()
		g := group()
		if !strings.Contains(g, ","+in+",") || strings.Contains(g, ","+out+",") {
			t.Fatalf("%s: group %s, want %s in and %s out; status %s", label, g, in, out, s.mustOK(s.get("/api/admin/access-sync", owner)).Raw)
		}
	}
	if !strings.Contains(group(), ",priya@school.edu,") {
		t.Fatalf("first pass: %s", group())
	}
	s.mustOK(s.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya.shah@school.edu"}, d))
	check("school email changed", "priya.shah@school.edu", "priya@school.edu")
	s.mustOK(s.do("PATCH", "/api/admin/users/user-priya", map[string]any{"usePersonalEmail": true}, d))
	check("flag on", "priya@example.org", "priya.shah@school.edu")
	s.mustOK(s.do("PATCH", "/api/admin/users/user-priya", map[string]any{"personalEmail": "priya@home.example"}, d))
	check("personal email changed", "priya@home.example", "priya@example.org")
	s.mustOK(s.do("PATCH", "/api/admin/users/user-priya", map[string]any{"usePersonalEmail": false}, d))
	check("flag off", "priya.shah@school.edu", "priya@home.example")
}
