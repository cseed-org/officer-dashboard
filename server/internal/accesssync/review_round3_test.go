package accesssync

import (
	"strings"
	"testing"
	"time"
)

// Regression tests for the third review pass of PR #132 (fix round 3, R-4): whether a removal
// counts toward G3 depends on where the email came from when the dashboard added it, not on
// who holds it now.

// P11: clearing four of five officers' emails in one pass is held, not done.
func TestMassClearOfOfficersEmailsIsHeld(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE users SET access_email=NULL WHERE id IN ('user-director','user-priya','user-ava','user-riley')`)
	_ = e.pass()
	if got := methods(e.fake.Calls()); got != "GET" || len(e.fake.Emails()) != 5 || !has(e.heldGuards(), "G3") || len(e.fake.Revoked()) != 0 {
		t.Fatalf("calls %q group %v held %v revoked %v", got, e.fake.Emails(), e.heldGuards(), e.fake.Revoked())
	}
}

// P12: changing four of five officers' emails to other addresses is held too: the four old
// addresses are account emails the dashboard added.
func TestMassChangeOfOfficersEmailsIsHeld(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	for _, id := range []string{"user-director", "user-priya", "user-ava", "user-riley"} {
		e.exec(`UPDATE users SET access_email=? WHERE id=?`, strings.TrimPrefix(id, "user-")+".junk@example.net", id)
	}
	_ = e.pass()
	if len(e.fake.Revoked()) != 0 || !has(e.heldGuards(), "G3") || !has(e.fake.Emails(), "priya@example.org") {
		t.Fatalf("group %v held %v revoked %v", e.fake.Emails(), e.heldGuards(), e.fake.Revoked())
	}
}

// One email change in a pass still goes through on its own. The arithmetic: one account
// removal; per pass 1 <= 3 and 1*4 = 4 is not over max(5 managed, 4) = 5; within 24 hours the
// same 1 <= 3 and 4 is not over max(5+0, 4) = 5.
func TestOneEmailChangeGoesThroughWithoutAHold(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.setEmail("user-ava", "ava.new@example.org")
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if len(e.heldGuards()) != 0 || has(e.fake.Emails(), "ava@example.org") || !has(e.fake.Emails(), "ava.new@example.org") {
		t.Fatalf("group %v held %v", e.fake.Emails(), e.heldGuards())
	}
	// It counted as an account removal: a second one within 24 hours is held.
	if a := e.audits("access.removed"); len(a) != 1 || !strings.Contains(a[0], `"account":true`) {
		t.Fatalf("removal audit %v", a)
	}
	e.later(time.Hour)
	e.setEmail("user-riley", "riley.new@example.org")
	_ = e.pass()
	if !has(e.heldGuards(), "G3") || !has(e.fake.Emails(), "riley@example.org") || !has(e.fake.Emails(), "riley.new@example.org") {
		t.Fatalf("second change within 24 hours: group %v held %v", e.fake.Emails(), e.heldGuards())
	}
}

// Where an email came from is recorded when the dashboard adds it, and an accepted invite's
// email becomes an account's. A row with no recorded source counts as an account's.
func TestSourceIsRecordedAndInviteBecomesAccountOnAcceptance(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	exp := e.clock.Add(7 * 24 * time.Hour).UnixMilli()
	e.exec(`INSERT INTO invites(id,name,discord_id,subteam_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 SELECT 'inv-s','Sam',?,id,'user-director','link','hs',?,'sam@example.org',? FROM subteams LIMIT 1`, "100000000000000777", exp, e.clock.UnixMilli())
	_ = e.pass()
	if got := e.scalar(`SELECT source FROM access_sync_members WHERE email='sam@example.org'`); got != "invite" {
		t.Fatalf("invite source = %v", got)
	}
	if got := e.scalar(`SELECT source FROM access_sync_members WHERE email='priya@example.org'`); got != "account" {
		t.Fatalf("account source = %v", got)
	}
	// Accepted: the account holds the email now, and the next pass records it as an account's.
	e.exec(`INSERT INTO users(id,discord_id,name,role,active,access_email,created_at,updated_at) VALUES('user-sam','100000000000000777','Sam','officer',1,'sam@example.org',0,0)`)
	e.exec(`UPDATE invites SET accepted_at=1, user_id='user-sam' WHERE id='inv-s'`)
	_ = e.pass()
	if got := e.scalar(`SELECT source FROM access_sync_members WHERE email='sam@example.org'`); got != "account" {
		t.Fatalf("after acceptance source = %v", got)
	}
	// A row from before the source was recorded counts as an account's.
	e.exec(`UPDATE access_sync_members SET source=NULL WHERE email='riley@example.org'`)
	e.exec(`UPDATE users SET access_email=NULL WHERE id='user-riley'`)
	e.later(time.Hour)
	_ = e.pass()
	if a := e.audits("access.removed"); len(a) == 0 || !strings.Contains(a[len(a)-1], `"account":true`) {
		t.Fatalf("an unrecorded source wasn't counted as an account: %v", a)
	}
}
