package accesssync

import (
	"context"
	"testing"
	"time"

	setupplan "officerdashboard/internal/setup/plan"
	"officerdashboard/internal/store"
)

// Everyone has a sign-in email, and the group follows the roster on the next pass: these
// tests walk each way a person's place in it changes. The group starts as the five seeded
// accounts (env_test.go), already started by an owner.

func (e *env) group(want ...string) {
	e.t.Helper()
	if got := e.fake.Emails(); !sameSet(got, want...) {
		e.t.Fatalf("group = %v, want %v", got, want)
	}
}

func (e *env) mustPass() {
	e.t.Helper()
	if err := e.pass(); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) invite(id, discordID, email string, expires time.Time) {
	e.t.Helper()
	e.exec(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 VALUES(?,?,?,'user-director','link',?,?,?,?)`, id, "Invitee "+id, discordID, "hash-"+id, expires.UnixMilli(), email, e.clock.UnixMilli())
}

func TestAddChangeRemoveAndDeactivateReachTheGroup(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	rest := []string{"owner@example.org", "director@example.org", "priya@example.org", "riley@example.org"}

	// Add: someone gets a sign-in email (added by a director, or captured at sign-in).
	e.setEmail("user-marcus", "marcus@example.org")
	e.mustPass()
	e.group(append([]string{"ava@example.org", "marcus@example.org"}, rest...)...)

	// Change: the old address leaves in the same write the new one arrives in, and its
	// Cloudflare session is ended.
	e.fake.Reset()
	e.setEmail("user-ava", "ava.new@example.org")
	e.mustPass()
	if got := methods(e.fake.Calls()); got != "GET GET PUT GET REVOKE" {
		t.Fatalf("calls = %q", got)
	}
	e.group(append([]string{"ava.new@example.org", "marcus@example.org"}, rest...)...)
	if !sameSet(e.fake.Revoked(), "ava@example.org") {
		t.Fatalf("revoked = %v, want the old address", e.fake.Revoked())
	}

	// Deactivate (how a person is removed from the dashboard): their address leaves. A day
	// passes first: a second removal within 24 hours on a roster this small waits for an
	// owner (the quarter hold), which is its own test.
	e.later(25 * time.Hour)
	e.fake.Reset()
	e.exec(`UPDATE users SET active=0 WHERE id='user-marcus'`)
	e.mustPass()
	e.group(append([]string{"ava.new@example.org"}, rest...)...)
	if !sameSet(e.fake.Revoked(), "marcus@example.org") {
		t.Fatalf("revoked = %v, want the deactivated person's address", e.fake.Revoked())
	}
	if len(e.heldGuards()) != 0 {
		t.Fatalf("ordinary turnover was held: %v", e.heldGuards())
	}
}

func TestOpenInvitesAndUnfinishedOnboardingKeepAccessExpiredInvitesLoseIt(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	all := []string{"owner@example.org", "director@example.org", "priya@example.org", "ava@example.org", "riley@example.org"}
	week := 7 * 24 * time.Hour

	// Two invites: Sam accepts and stops halfway through onboarding; Kai never accepts.
	e.invite("inv-sam", "100000000000000777", "sam@example.org", e.clock.Add(week))
	e.invite("inv-kai", "100000000000000778", "kai@example.org", e.clock.Add(week))
	e.mustPass()
	e.group(append([]string{"sam@example.org", "kai@example.org"}, all...)...)

	// Sam signs in: the account takes the email, and the invite is accepted but not onboarded.
	now := e.clock.UnixMilli()
	e.exec(`INSERT INTO users(id,discord_id,name,role,active,access_email,created_at,updated_at) VALUES('user-sam','100000000000000777','Sam Lee','officer',1,'sam@example.org',?,?)`, now, now)
	e.exec(`UPDATE invites SET accepted_at=?, user_id='user-sam' WHERE id='inv-sam'`, now)
	if n := e.scalar(`SELECT count(*) FROM invites WHERE id='inv-sam' AND onboarded_at IS NULL`); n != int64(1) {
		t.Fatal("the test's invite is not mid-onboarding")
	}
	e.fake.Reset()
	e.mustPass()
	e.group(append([]string{"sam@example.org", "kai@example.org"}, all...)...)
	if len(e.fake.Revoked()) != 0 {
		t.Fatalf("accepting an invite ended a session: %v", e.fake.Revoked())
	}

	// Weeks later Sam still has not finished onboarding. They keep their access and can
	// resume; Kai's invite expired unaccepted, so that address drops out.
	e.later(3 * week)
	e.fake.Reset()
	e.mustPass()
	e.group(append([]string{"sam@example.org"}, all...)...)
	if !sameSet(e.fake.Revoked(), "kai@example.org") {
		t.Fatalf("revoked = %v, want only the expired invite's address", e.fake.Revoked())
	}

	// A reissued invite comes back in.
	e.exec(`UPDATE invites SET expires_at=? WHERE id='inv-kai'`, e.clock.Add(week).UnixMilli())
	e.mustPass()
	e.group(append([]string{"sam@example.org", "kai@example.org"}, all...)...)
}

func TestOwnerEmailsAreNeverRemoved(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	rest := []string{"director@example.org", "priya@example.org", "ava@example.org", "riley@example.org"}

	// The owner changes their sign-in email, as PATCH /api/admin/users/:id records it. The
	// new address goes in; the old one stays, reported as kept, never as a removal.
	e.setEmail("user-leadership", "owner.new@example.org")
	e.exec(`INSERT INTO audit_log(id,actor_user_id,action,entity_type,entity_id,before_json,after_json,created_at)
 VALUES('audit-owner-email','user-leadership','user.updated','user','user-leadership','{"accessEmail":"owner@example.org"}','{"accessEmail":"owner.new@example.org"}',?)`, e.clock.UnixMilli())
	e.mustPass()
	e.group(append([]string{"owner@example.org", "owner.new@example.org"}, rest...)...)
	if len(e.fake.Revoked()) != 0 {
		t.Fatalf("an owner's session was ended: %v", e.fake.Revoked())
	}
	p, _ := e.svc.LastPlan()
	if len(p.Kept) != 1 || p.Kept[0].Email != "owner@example.org" || len(p.Removes) != 0 {
		t.Fatalf("plan after an owner's email change: kept %v, removes %v", p.Kept, p.Removes)
	}

	// The same change by someone who is not an owner removes the old address.
	e.later(2 * time.Hour)
	e.setEmail("user-priya", "priya.new@example.org")
	e.exec(`INSERT INTO audit_log(id,actor_user_id,action,entity_type,entity_id,before_json,after_json,created_at)
 VALUES('audit-priya-email','user-director','user.updated','user','user-priya','{"accessEmail":"priya@example.org"}','{"accessEmail":"priya.new@example.org"}',?)`, e.clock.UnixMilli())
	e.mustPass()
	e.group("owner@example.org", "owner.new@example.org", "director@example.org", "priya.new@example.org", "ava@example.org", "riley@example.org")

	// An owner's old address that has since gone to someone else follows that person: when
	// they are turned off it leaves like anyone's.
	e.later(25 * time.Hour)
	e.setEmail("user-marcus", "owner@example.org")
	e.mustPass()
	e.later(25 * time.Hour)
	e.exec(`UPDATE users SET active=0 WHERE id='user-marcus'`)
	e.mustPass()
	e.group("owner.new@example.org", "director@example.org", "priya.new@example.org", "ava@example.org", "riley@example.org")

	// The planner's input says the same, straight from the database.
	var snap *store.AccessSnapshot
	if err := e.db.ReadTx(context.Background(), func(q *store.Queries) (err error) {
		snap, err = q.AccessSnapshot(context.Background(), 0)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	in := InputFrom(snap, testGroup, nil, e.clock.UnixMilli())
	if !in.OwnerEmails["owner.new@example.org"] || in.OwnerEmails["owner@example.org"] || in.OwnerEmails["priya@example.org"] {
		t.Fatalf("owner emails = %v", in.OwnerEmails)
	}
}

// Setup creates the group with one placeholder member, because Cloudflare refuses an empty
// group. The sync keeps it in every write and never reports it as someone to deal with.
func TestTheSetupPlaceholderIsKeptAndNeverReported(t *testing.T) {
	if SetupPlaceholderEmail != setupplan.SignInPlaceholderEmail {
		t.Fatalf("the sync ignores %q but setup creates the group with %q", SetupPlaceholderEmail, setupplan.SignInPlaceholderEmail)
	}
	e := newEnv(t)
	e.handAdded(SetupPlaceholderEmail)
	e.setEmail("user-leadership", "owner@example.org")
	e.setEmail("user-priya", "priya@example.org")
	e.mustPass()
	p, _ := e.svc.LastPlan()
	if !p.Preview || len(p.Unrecorded) != 0 || len(p.ByHand) != 0 || len(p.Adds) != 2 {
		t.Fatalf("preview over a group holding only the placeholder: adds %v, unrecorded %v, by hand %v", p.Adds, p.Unrecorded, p.ByHand)
	}
	for _, h := range p.Holds {
		if h.Guard != "G7" {
			t.Fatalf("the placeholder raised the hold %q: %s", h.Guard, h.Reason)
		}
	}
	e.approve()
	e.mustPass()
	e.group(SetupPlaceholderEmail, "owner@example.org", "priya@example.org")
	// Later passes still keep it, and it never becomes an alert, an audit row or a removal.
	e.later(time.Hour)
	e.setEmail("user-ava", "ava@example.org")
	e.mustPass()
	e.group(SetupPlaceholderEmail, "owner@example.org", "priya@example.org", "ava@example.org")
	p, _ = e.svc.LastPlan()
	if len(p.Unrecorded)+len(p.Removes)+len(p.Kept) != 0 {
		t.Fatalf("plan with the placeholder present: unrecorded %v, removes %v, kept %v", p.Unrecorded, p.Removes, p.Kept)
	}
	if n := len(e.audits("access.unmanaged")); n != 0 {
		t.Fatalf("%d access.unmanaged audit rows for the placeholder", n)
	}
	for _, key := range e.alerts.keys() {
		if key == "access-sync-unmanaged" {
			t.Fatal("the placeholder raised the unmanaged alert")
		}
	}
}
