package api

import (
	"strings"
	"testing"
)

// Re-review of #151 (head 0baf549), items N1 to N3. An address a person typed themself
// becomes a Cloudflare sign-in address only with proof (a verified Access email) or an admin.

// N1: an account with a school email on record but no sign-in address (the migration leaves
// self-typed profile emails unconfirmed) is listed for Approve sign-in changes, an admin confirms it by
// saving the same school email, and a verified sign-in with it enrols it.
func TestRereview151UnconfirmedSchoolEmailIsListedAndConfirmed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	lead := e.as("user-leadership")
	e.exec(`UPDATE users SET school_email='priya@school.edu', access_email=NULL WHERE id='user-priya'`)
	var found map[string]any
	for _, v := range e.mustOK(e.get("/api/officers", lead)).list("signInAttention") {
		if m := v.(map[string]any); m["userId"] == "user-priya" {
			found = m
		}
	}
	if found == nil || found["kind"] != "unconfirmed" || found["email"] != "priya@school.edu" {
		t.Fatalf("Priya's entry = %v", found)
	}
	// Saving the same school email is the admin's confirmation.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya@school.edu"}, e.director()))
	if got := signInRow(e, "user-priya"); got != "priya@school.edu|priya@example.org|0|priya@school.edu" {
		t.Fatalf("admin confirmation: %s", got)
	}
}

func TestRereview151CaptureEnrolsAnUnconfirmedPersonalEmail(t *testing.T) {
	t.Parallel()
	a := newAccessSigner(t)
	e := newEnv(t, func(c *Config) { c.Access = a.verifier })
	e.exec(`UPDATE users SET school_email='riley@school.edu', access_email=NULL WHERE id='user-riley'`)
	e.mustOK(e.get("/api/me", through(e.as("user-riley"), a.person("riley@example.org"))))
	if got := signInRow(e, "user-riley"); got != "riley@school.edu|riley@example.org|1|riley@example.org" {
		t.Fatalf("capture of the stored personal email: %s", got)
	}
}

// N2: a profile save never enrols an address, and does not fail because the unconfirmed
// school email is held by someone else.
func TestRereview151ProfileSaveNeverEnrols(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	off := e.officer() // user-priya
	e.mustOK(e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"schoolEmail": "held@school.edu"}, e.director()))
	e.exec(`UPDATE users SET school_email='held@school.edu', access_email=NULL WHERE id='user-priya'`)
	save := func() reply {
		return e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0100", "birthday": "01-15", "personalEmail": "p.new@home.example"}, off)
	}
	if r := save(); r.Status != 200 {
		t.Fatalf("personal email edit while the school email is held → %d %s", r.Status, r.Raw)
	}
	// The address becomes free; the next profile save still does not enrol it.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"schoolEmail": "ava2@school.edu"}, e.director()))
	e.mustOK(save())
	if got := signInRow(e, "user-priya"); got != "held@school.edu|p.new@home.example|0|-" {
		t.Fatalf("a profile save enrolled an address: %s", got)
	}
}

// N3: nobody but an owner changes their own sign-in address. An owner may always change
// their own school email and choice (an install may have one owner and no other admin);
// with Access verification on, only to the address they are signed in with.
func TestRereview151OnlyOwnersChangeTheirOwnSignInAddress(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.as("user-leadership")
	lead := e.mustOK(e.post("/api/admin/users", map[string]any{"discordId": "100000000000000904", "name": "Lee Kim", "subteamIds": []string{"team-coordination"}, "schoolEmail": "lee@school.edu"}, owner)).str("user", "id")
	onboard(e, lead)
	e.exec(`INSERT INTO officer_subteams(user_id,subteam_id) VALUES(?,'team-coordination')`, lead)
	refused(t, "leadership changes own school email", e.do("PATCH", "/api/admin/users/"+lead, map[string]any{"schoolEmail": "lee2@school.edu"}, e.as(lead)), "your own sign-in email")
	e.mustOK(e.do("PATCH", "/api/admin/users/"+lead, map[string]any{"personalEmail": "lee@home.example"}, e.as(lead))) // not the sign-in address
	refused(t, "leadership ticks own box", e.do("PATCH", "/api/admin/users/"+lead, map[string]any{"usePersonalEmail": true}, e.as(lead)), "your own sign-in email")
	// The organization-setup route is for owners, during setup.
	expectStatus(t, "leadership via org setup", e.do("PUT", "/api/org-setup/sign-in-email", map[string]any{"schoolEmail": "lee3@school.edu"}, e.as(lead)), 403)
	// An owner may, without verification: school email and the tick box.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "sam@school.edu", "personalEmail": "sam@home.example"}, owner))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"usePersonalEmail": true}, owner))
	if got := signInRow(e, "user-leadership"); got != "sam@school.edu|sam@home.example|1|sam@home.example" {
		t.Fatalf("owner's own change: %s", got)
	}
	// After setup the organization-setup route is closed.
	expectStatus(t, "owner via org setup after setup", e.do("PUT", "/api/org-setup/sign-in-email", map[string]any{"schoolEmail": "sam2@school.edu"}, owner), 409)
}

func TestRereview151OwnersOwnChangeNeedsProofWhenVerified(t *testing.T) {
	t.Parallel()
	a := newAccessSigner(t)
	e := newEnv(t, func(c *Config) { c.Access = a.verifier })
	as := func(email string) actor { return through(e.as("user-leadership"), a.person(email)) }
	// The owner's sign-in address is captured from their first request.
	e.mustOK(e.get("/api/me", as("sam@school.edu")))
	r := e.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "other@school.edu"}, as("sam@school.edu"))
	if r.Status != 403 || !strings.Contains(string(r.Raw), "signed in") {
		t.Fatalf("unproven own change → %d %s", r.Status, r.Raw)
	}
	e.mustOK(e.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "new@school.edu"}, as("new@school.edu")))
	if got := signInRow(e, "user-leadership"); !strings.HasSuffix(got, "|new@school.edu") {
		t.Fatalf("proven own change: %s", got)
	}
}
