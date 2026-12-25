package api

import (
	"strings"
	"testing"
)

// Findings from the independent review of #151 (head 26b12b1). A verified Access email
// proves who holds a mailbox; it never chooses or changes which address gets someone
// through Cloudflare. Capture only fills an account that has no sign-in address.

// Finding 1: capture cannot undo an administrator's choice.
func TestReview151CaptureNeverReversesAnAdminsChoice(t *testing.T) {
	t.Parallel()
	a := newAccessSigner(t)
	e := newEnv(t, func(c *Config) { c.Access = a.verifier })
	d := through(e.director(), a.sign(captureAud, map[string]any{"sub": "s"}))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"schoolEmail": "ava@school.edu", "personalEmail": "ava@home.example", "usePersonalEmail": true}, d))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"usePersonalEmail": false}, d))
	// Ava still holds a valid assertion for her personal mailbox.
	e.mustOK(e.get("/api/me", through(e.as("user-ava"), a.person("ava@home.example"))))
	if got := signInRow(e, "user-ava"); got != "ava@school.edu|ava@home.example|0|ava@school.edu" {
		t.Fatalf("capture changed an administrator's choice: %s", got)
	}
	// An account that has a sign-in address is never switched, even on first sight.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-riley", map[string]any{"schoolEmail": "riley@school.edu"}, d))
	e.mustOK(e.get("/api/me", through(e.as("user-riley"), a.person("riley@example.org"))))
	if got := signInRow(e, "user-riley"); got != "riley@school.edu|riley@example.org|0|riley@school.edu" {
		t.Fatalf("capture switched an enrolled account to its personal email: %s", got)
	}
}

// Finding 2: with no sign-in address, a person cannot choose one for themself in their
// profile or onboarding; only someone with edit rights (or a verified capture) sets it.
func TestReview151NobodySetsTheirOwnSignInAddress(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	off := e.officer() // user-priya: no school email, no sign-in email
	r := e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0100", "birthday": "01-15", "schoolEmail": "anything@example.org"}, off)
	if r.Status != 400 || !strings.Contains(string(r.Raw), "schoolEmail") {
		t.Fatalf("own school email with no sign-in address → %d %s", r.Status, r.Raw)
	}
	if got := signInRow(e, "user-priya"); got != "-|priya@example.org|0|-" {
		t.Fatalf("the profile save set a sign-in address: %s", got)
	}
	// The profile says the school email is locked, so the form shows it read-only.
	if p := e.mustOK(e.get("/api/me/profile", off)); p.str("emails", "locked") != "school" {
		t.Fatalf("profile emails: %s", p.Raw)
	}
	// The personal email is still theirs to edit: it does not become a sign-in address.
	e.mustOK(e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0100", "birthday": "01-15", "personalEmail": "p2@home.example"}, off))
	if got := signInRow(e, "user-priya"); got != "-|p2@home.example|0|-" {
		t.Fatalf("after editing the personal email: %s", got)
	}
}

// Finding 4 (capture half): a school email the migration could not use, because someone
// else had it then, is filled once it is free.
func TestReview151CaptureFillsAFreedSchoolEmail(t *testing.T) {
	t.Parallel()
	a := newAccessSigner(t)
	e := newEnv(t, func(c *Config) { c.Access = a.verifier })
	e.exec(`UPDATE users SET school_email='priya@school.edu', access_email=NULL WHERE id='user-priya'`)
	e.mustOK(e.get("/api/me", through(e.as("user-priya"), a.person("priya@school.edu"))))
	if got := signInRow(e, "user-priya"); got != "priya@school.edu|priya@example.org|0|priya@school.edu" {
		t.Fatalf("free school email not filled: %s", got)
	}
	if n := auditActions(e, "access_email.conflict", "user-priya"); n != 0 {
		t.Fatalf("%d conflicts for a free address", n)
	}
}

// Finding 7: a capture conflict on an account that already has a sign-in address is shown
// with Approve sign-in changes, until an admin edits that person's emails.
func TestReview151ConflictsOnEnrolledAccountsAreVisible(t *testing.T) {
	t.Parallel()
	a := newAccessSigner(t)
	e := newEnv(t, func(c *Config) { c.Access = a.verifier })
	lead := through(e.as("user-leadership"), a.sign(captureAud, map[string]any{"sub": "s"}))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-marcus", map[string]any{"schoolEmail": "marcus@school.edu"}, lead))
	e.mustOK(e.get("/api/me", through(e.as("user-marcus"), a.person("marcus@elsewhere.example"))))
	list := e.mustOK(e.get("/api/officers", lead))
	var found map[string]any
	for _, v := range list.list("signInAttention") {
		if m := v.(map[string]any); m["userId"] == "user-marcus" {
			found = m
		}
	}
	if found == nil || found["kind"] != "conflict" || found["email"] != "marcus@elsewhere.example" {
		t.Fatalf("Marcus's conflict = %v in %s", found, list.Raw)
	}
	// An admin edit of his emails settles it.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-marcus", map[string]any{"personalEmail": "marcus@elsewhere.example"}, lead))
	for _, v := range e.mustOK(e.get("/api/officers", lead)).list("signInAttention") {
		if v.(map[string]any)["userId"] == "user-marcus" {
			t.Fatalf("settled conflict still listed: %v", v)
		}
	}
}
