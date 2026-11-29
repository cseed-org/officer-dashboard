package accesssync

import (
	"context"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/accesssync/accessfake"
	"officerdashboard/internal/store"
)

// handAdded puts plain email rules in the group by hand and lets a pass read them.
func (e *env) handAdded(emails ...string) {
	e.t.Helper()
	for _, m := range emails {
		e.fake.HandAdd(`{"email":{"email":"` + m + `"}}`)
	}
	_ = e.pass()
}

// driftAcknowledged is the state an owner's approval leaves: the group as last read is the
// baseline again, so G5 holds nothing until the next change behind the dashboard's back.
func (e *env) driftAcknowledged() {
	e.t.Helper()
	p, _ := e.svc.LastPlan()
	e.exec(`UPDATE access_sync_state SET drift_at=NULL, group_fingerprint=? WHERE id=1`, p.GroupFingerprint)
}

func (e *env) preview(emails ...string) (*TakeOverPreview, error) {
	return e.svc.PreviewTakeOver(context.Background(), emails, e.takeOverList().Fingerprint)
}

// Limit: only plain email rules in the last successful read of the configured group, and only
// ones the dashboard has no record of. Never a rule of another kind, never an email the read
// didn't see, never one that is already the dashboard's.
func TestTakeOverOnlyPlainEmailRulesFromTheLastRead(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandAdd(`{"email":{"email":"Jo@Example.org"}}`)                   // not in the stored form
	e.fake.HandAdd(`{"email_domain":{"domain":"example.org"}}`)              // another kind
	e.fake.HandAdd(`{"email":{"email":"wrapped@example.org"},"extra":true}`) // not a plain email rule
	e.handAdded("stranger@example.org")
	e.fake.HandAdd(`{"email":{"email":"after@example.org"}}`) // after the last read
	l := e.takeOverList()
	if len(l.Candidates) != 1 || l.Candidates[0].Email != "stranger@example.org" || l.Candidates[0].Match != MatchNobody {
		t.Fatalf("candidates = %+v", l.Candidates)
	}
	for _, email := range []string{"jo@example.org", "Jo@Example.org", "wrapped@example.org", "example.org", "after@example.org", "nobody@example.org"} {
		if _, err := e.preview(email); code(err) != "not_in_group" {
			t.Errorf("%s: %v", email, err)
		}
	}
	if _, err := e.preview("priya@example.org"); code(err) != "already_recorded" {
		t.Errorf("an email the dashboard already records: %v", err)
	}
	if _, err := e.preview("stranger@example.org"); err != nil {
		t.Fatal(err)
	}
}

// Limit: refused while the sync is not started, paused, before any read, after a failed read, or
// when the last read is stale (and then the worker is asked to read again).
func TestTakeOverIsRefusedUnlessTheLastReadIsGoodAndFresh(t *testing.T) {
	e := newEnv(t)
	e.fake.HandAdd(`{"email":{"email":"stranger@example.org"}}`)
	for id, email := range five {
		e.setEmail(id, email)
	}
	_ = e.pass() // the switch-on preview
	if _, err := e.preview("stranger@example.org"); code(err) != RefusedNotStarted {
		t.Fatalf("not started: %v", err)
	}
	e.approve()
	_ = e.pass() // the pass that starts: its read is still the preview's
	if _, err := e.preview("stranger@example.org"); code(err) != RefusedNotStarted {
		t.Fatalf("right after starting: %v", err)
	}
	e.later(time.Hour)
	_ = e.pass()
	if _, err := e.preview("stranger@example.org"); err != nil {
		t.Fatalf("setup: %v", err)
	}

	// A restart: no read since the server started.
	e.svc = e.service()
	if _, err := e.preview("stranger@example.org"); code(err) != RefusedNoRead {
		t.Fatalf("no read: %v", err)
	}
	_ = e.pass()

	// Started for another group (the settings now name a different one): not started for this one.
	e.exec(`UPDATE access_sync_state SET group_id='11111111-0000-4000-8000-000000000000' WHERE id=1`)
	if _, err := e.preview("stranger@example.org"); code(err) != RefusedNotStarted {
		t.Fatalf("started for another group: %v", err)
	}
	e.exec(`UPDATE access_sync_state SET group_id=? WHERE id=1`, testGroup)

	e.exec(`UPDATE access_sync_state SET paused=1, paused_reason='owner' WHERE id=1`)
	if _, err := e.preview("stranger@example.org"); code(err) != RefusedPaused {
		t.Fatalf("paused: %v", err)
	}
	e.exec(`UPDATE access_sync_state SET paused=0, paused_reason=NULL WHERE id=1`)

	e.fake.Fail(accessfake.Failure{Op: "get", Status: 503})
	_ = e.pass()
	if _, err := e.preview("stranger@example.org"); code(err) != RefusedReadFailed {
		t.Fatalf("read failed: %v", err)
	}
	e.later(2 * time.Minute)
	_ = e.pass()
	if _, err := e.preview("stranger@example.org"); err != nil {
		t.Fatalf("after recovering: %v", err)
	}

	// Stale: refused, and the worker is asked for a fresh read; a fresh read lifts it.
	e.later(TakeOverFreshFor + time.Second)
	if _, err := e.preview("stranger@example.org"); code(err) != RefusedStale {
		t.Fatalf("stale: %v", err)
	}
	if len(e.svc.kick) != 1 {
		t.Fatal("a stale refusal didn't ask for a fresh read")
	}
	l := e.takeOverList()
	if _, err := e.svc.TakeOver(context.Background(), TakeOverRequest{Emails: []string{"stranger@example.org"}, Fingerprint: l.Fingerprint, Confirm: "take over 1"}, asOwner); code(err) != RefusedStale {
		t.Fatalf("take-over while stale: %v", err)
	}
	if l.Allowed || l.Refused != RefusedStale {
		t.Fatalf("list = %+v", l)
	}
	_ = e.pass()
	if _, err := e.preview("stranger@example.org"); err != nil {
		t.Fatalf("after a fresh read: %v", err)
	}
	if e.members()["stranger@example.org"] != "" {
		t.Fatal("a refused take-over recorded something")
	}
}

// Limit: the request carries the fingerprint of the list the owner saw. A new email in the group,
// or a change in who an email belongs to, changes the list and refuses the take-over.
func TestTakeOverIsRefusedWhenTheListChanged(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.setEmail("user-marcus", "marcus@example.org")
	e.exec(`UPDATE users SET active=0 WHERE id='user-marcus'`)
	e.handAdded("stranger@example.org", "marcus@example.org")
	seen := e.takeOverList()
	pv, err := e.svc.PreviewTakeOver(context.Background(), []string{"stranger@example.org"}, seen.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	req := TakeOverRequest{Emails: []string{"stranger@example.org"}, Fingerprint: seen.Fingerprint, PreviewFingerprint: pv.PreviewFingerprint, Confirm: "take over 1"}

	e.exec(`UPDATE users SET active=1 WHERE id='user-marcus'`) // marcus now stays: the list changed
	if _, err := e.svc.TakeOver(context.Background(), req, asOwner); code(err) != "list_changed" {
		t.Fatalf("after a person changed: %v", err)
	}
	e.exec(`UPDATE users SET active=0 WHERE id='user-marcus'`)
	if _, err := e.svc.TakeOver(context.Background(), req, asOwner); err != nil {
		t.Fatalf("the same list again: %v", err)
	}

	seen = e.takeOverList()
	e.handAdded("newcomer@example.org")
	if _, err := e.svc.TakeOver(context.Background(), TakeOverRequest{Emails: []string{"marcus@example.org"}, Fingerprint: seen.Fingerprint, Confirm: "take over 1"}, asOwner); code(err) != "list_changed" {
		t.Fatalf("after a new email: %v", err)
	}
	if _, err := e.svc.PreviewTakeOver(context.Background(), []string{"marcus@example.org"}, "made-up"); code(err) != "list_changed" {
		t.Fatalf("a made-up fingerprint: %v", err)
	}
}

// Limit: at most as many per request as the additions hold allows; each email named once; a
// typed confirmation, not one click.
func TestTakeOverNamesFewEmailsAndNeedsTheTypedConfirmation(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	var many []string
	for i := 0; i <= TakeOverMax; i++ {
		many = append(many, "person"+itoa(i)+"@example.org")
	}
	e.handAdded(many...)
	if _, err := e.preview(many...); code(err) != "too_many" {
		t.Fatalf("%d emails: %v", len(many), err)
	}
	if _, err := e.preview(); code(err) != "no_emails" {
		t.Fatalf("none: %v", err)
	}
	if _, err := e.preview(many[0], many[0]); code(err) != "duplicate" {
		t.Fatalf("twice: %v", err)
	}
	p, err := e.preview(many[:TakeOverMax]...)
	if err != nil || p.ConfirmPhrase != "take over 10" {
		t.Fatalf("ten: %v %+v", err, p)
	}
	l := e.takeOverList()
	for _, typed := range []string{"", "yes", "take over 9", "Take over 10 "} {
		if _, err := e.svc.TakeOver(context.Background(), TakeOverRequest{Emails: many[:TakeOverMax], Fingerprint: l.Fingerprint, PreviewFingerprint: p.PreviewFingerprint, Confirm: typed}, asOwner); code(err) != "confirm" {
			t.Fatalf("typed %q: %v", typed, err)
		}
	}
	if len(e.members()) != len(five) {
		t.Fatalf("a refused take-over recorded something: %v", e.members())
	}
	if _, err := e.svc.TakeOver(context.Background(), TakeOverRequest{Emails: many[:TakeOverMax], Fingerprint: l.Fingerprint, PreviewFingerprint: p.PreviewFingerprint, Confirm: "take over 10"}, asOwner); err != nil {
		t.Fatal(err)
	}
	if len(e.members()) != len(five)+TakeOverMax {
		t.Fatalf("members = %v", e.members())
	}
}

// The authorize callback runs inside the write: a refusal there records nothing.
func TestTakeOverRecordsNothingWhenNotAuthorized(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.handAdded("stranger@example.org")
	l := e.takeOverList()
	no := func(*store.Queries) (string, error) { return "", refuse(403, "forbidden", "Requires dashboard owner") }
	if _, err := e.svc.TakeOver(context.Background(), TakeOverRequest{Emails: []string{"stranger@example.org"}, Fingerprint: l.Fingerprint, Confirm: "take over 1"}, no); code(err) != "forbidden" {
		t.Fatalf("err = %v", err)
	}
	if err := e.svc.ReleaseTakeOver(context.Background(), "stranger@example.org", no); code(err) != "forbidden" {
		t.Fatalf("release err = %v", err)
	}
	if e.members()["stranger@example.org"] != "" || len(e.audits("access.taken_over")) != 0 {
		t.Fatal("recorded without authorization")
	}
}

// A hand-added email that matches an active officer is taken over and simply stays, managed
// from then on: turned off later, it is removed like any other.
func TestTakenOverActiveOfficerStaysAndIsManaged(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandAdd(`{"email":{"email":"marcus@example.org"}}`)
	e.setEmail("user-marcus", "marcus@example.org") // already in the group: unrecorded (by hand)
	_ = e.pass()
	email := "marcus@example.org"
	if c := e.candidate(e.takeOverList(), email); c == nil || c.Match != MatchActive || c.Outcome != OutcomeStays {
		t.Fatalf("candidate = %+v", c)
	}
	e.fake.Reset()
	p, err := e.takeOver(email)
	if err != nil || len(p.Stays) != 1 || len(p.Removed) != 0 || p.Held {
		t.Fatalf("%v %+v", err, p)
	}
	_ = e.pass()
	if !has(e.fake.Emails(), email) || strings.Contains(methods(e.fake.Calls()), "PUT") {
		t.Fatalf("calls %s, group %v", methods(e.fake.Calls()), e.fake.Emails())
	}
	x, _ := Index(context.Background(), e.db.Read(), e.svc, e.clock)
	if st := x.For(&email, true); st.State != PersonHasAccess {
		t.Fatalf("state = %+v", st)
	}
	e.later(time.Hour)
	e.exec(`UPDATE users SET active=0 WHERE id='user-marcus'`)
	_ = e.pass()
	// The hand edit that put it there is a change behind the dashboard's back: G5 holds the
	// removal for an owner, as for any other email.
	if !has(e.fake.Emails(), email) || !has(e.heldGuards(), "G5") {
		t.Fatalf("group %v held %v", e.fake.Emails(), e.heldGuards())
	}
	e.approve()
	_ = e.pass()
	if has(e.fake.Emails(), email) || !has(e.fake.Revoked(), email) {
		t.Fatalf("turned off after the take-over: group %v revoked %v", e.fake.Emails(), e.fake.Revoked())
	}
}

// A take-over of people who match nobody, beyond what the sync removes on its own, is spelled
// out and held: nothing leaves until an owner approves. One within the hold goes at the next pass.
func TestTakeOverBeyondTheHoldIsSpelledOutAndHeld(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	strangers := []string{"s1@example.org", "s2@example.org", "s3@example.org", "s4@example.org", "s5@example.org"}
	e.handAdded(strangers...)
	e.driftAcknowledged()

	// One, within every hold: it goes at the next pass, as confirmed.
	p, err := e.takeOver(strangers[0])
	if err != nil || len(p.Removed) != 1 || p.Held {
		t.Fatalf("%v %+v", err, p)
	}
	_ = e.pass()
	if has(e.fake.Emails(), strangers[0]) || !has(e.fake.Revoked(), strangers[0]) {
		t.Fatalf("group %v revoked %v", e.fake.Emails(), e.fake.Revoked())
	}

	// Four more: over three account removals at once, so the preview says it will be held, and it is.
	e.later(25 * time.Hour)
	_ = e.pass()
	p, err = e.preview(strangers[1:]...)
	if err != nil || len(p.Removed) != 4 || !p.Held || len(p.Holds) == 0 || p.Holds[0].Guard != "G3" {
		t.Fatalf("%v %+v", err, p)
	}
	if _, err := e.takeOver(strangers[1:]...); err != nil {
		t.Fatal(err)
	}
	e.fake.Reset()
	_ = e.pass()
	if !has(e.heldGuards(), "G3") || methods(e.fake.Calls()) != "GET" {
		t.Fatalf("held %v, calls %s", e.heldGuards(), methods(e.fake.Calls()))
	}
	for _, s := range strangers[1:] {
		if !has(e.fake.Emails(), s) {
			t.Fatalf("%s removed before approval", s)
		}
	}
	e.approve()
	_ = e.pass()
	for _, s := range strangers[1:] {
		if has(e.fake.Emails(), s) {
			t.Fatalf("%s still in the group after approval", s)
		}
	}
}

// An owner's email can be taken over but is never removed (G2), active owner or not.
func TestTakenOverOwnerEmailIsNeverRemoved(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE users SET role='leadership' WHERE id='user-director'`)
	e.exec(`UPDATE users SET is_owner=1, access_email='second.owner@example.org' WHERE id='user-director'`)
	e.fake.HandAdd(`{"email":{"email":"second.owner@example.org"}}`)
	// A turned-off owner (as after a bad restore; the API can't produce it).
	if _, err := e.db.W.Exec(`PRAGMA ignore_check_constraints=1`); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET active=0 WHERE id='user-director'`)
	if _, err := e.db.W.Exec(`PRAGMA ignore_check_constraints=0`); err != nil {
		t.Fatal(err)
	}
	_ = e.pass()
	e.driftAcknowledged()
	c := e.candidate(e.takeOverList(), "second.owner@example.org")
	if c == nil || !c.Owner || c.Outcome != OutcomeKept || c.Match != MatchTurnedOff {
		t.Fatalf("candidate = %+v", c)
	}
	p, err := e.takeOver("second.owner@example.org")
	if err != nil || len(p.Kept) != 1 || len(p.Removed) != 0 {
		t.Fatalf("%v %+v", err, p)
	}
	_ = e.pass()
	e.later(25 * time.Hour)
	_ = e.pass()
	if !has(e.fake.Emails(), "second.owner@example.org") {
		t.Fatal("an owner's taken-over email was removed")
	}
	pl, _ := e.svc.LastPlan()
	if len(pl.Kept) != 1 || !pl.Kept[0].TakenOver {
		t.Fatalf("kept = %+v", pl.Kept)
	}
}

// Undo: release before the pass that would remove it, and after.
func TestReleaseBeforeAndAfterTheRemoval(t *testing.T) {
	e := restoredAndTurnedOff(t)
	email := "marcus@example.org"
	if _, err := e.takeOver(email); err != nil {
		t.Fatal(err)
	}
	_ = e.pass() // held by G5
	if !has(e.heldGuards(), "G5") {
		t.Fatalf("held = %v", e.heldGuards())
	}
	l := e.takeOverList()
	if len(l.TakenOver) != 1 || !l.TakenOver[0].Releasable || !l.TakenOver[0].Held || l.TakenOver[0].By != "user-leadership" || l.TakenOver[0].Outcome != OutcomeRemoved {
		t.Fatalf("taken over = %+v", l.TakenOver)
	}
	// Release: back to "not recorded"; the next pass removes nothing and holds nothing.
	if err := e.svc.ReleaseTakeOver(context.Background(), email, asOwner); err != nil {
		t.Fatal(err)
	}
	if e.members()[email] != "" {
		t.Fatalf("still recorded: %v", e.members())
	}
	if a := e.audits("access.released"); len(a) != 1 || !strings.Contains(a[0], email) {
		t.Fatalf("release audit = %v", a)
	}
	_ = e.pass()
	if !has(e.fake.Emails(), email) || e.state().HeldPlan != nil {
		t.Fatalf("after release: group %v held %v", e.fake.Emails(), e.heldGuards())
	}
	if c := e.candidate(e.takeOverList(), email); c == nil {
		t.Fatal("not listed as not recorded again")
	}
	if err := e.svc.ReleaseTakeOver(context.Background(), email, asOwner); code(err) != "not_taken_over" {
		t.Fatalf("release twice: %v", err)
	}

	// Taken over again, approved and removed: release now says the way back.
	if _, err := e.takeOver(email); err != nil {
		t.Fatal(err)
	}
	_ = e.pass()
	e.approve()
	_ = e.pass()
	if has(e.fake.Emails(), email) {
		t.Fatal("setup: not removed")
	}
	err := e.svc.ReleaseTakeOver(context.Background(), email, asOwner)
	if code(err) != "removed" || !strings.Contains(err.Error(), "sign-in email") || !strings.Contains(err.Error(), "invite") {
		t.Fatalf("release after removal: %v", err)
	}
	if l := e.takeOverList(); len(l.Removed) != 1 || l.Removed[0].Email != email || len(l.TakenOver) != 0 {
		t.Fatalf("list after removal = %+v", l)
	}
}

// A pass that has committed its removal intent (and may have written) can't be undone by a
// release: the email is being removed.
func TestReleaseIsRefusedOnceAPassStartedRemoving(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.handAdded("stranger@example.org")
	e.driftAcknowledged()
	if _, err := e.takeOver("stranger@example.org"); err != nil {
		t.Fatal(err)
	}
	e.svc.hook = func(step string) error {
		if step == "intents" {
			return context.Canceled // a crash right after the intents were committed
		}
		return nil
	}
	_ = e.pass()
	e.svc.hook = nil
	if e.members()["stranger@example.org"] != StateRemoving {
		t.Fatalf("setup: %v", e.members())
	}
	if err := e.svc.ReleaseTakeOver(context.Background(), "stranger@example.org", asOwner); code(err) != "removing" {
		t.Fatalf("release while removing: %v", err)
	}
	if l := e.takeOverList(); len(l.TakenOver) != 1 || l.TakenOver[0].Releasable {
		t.Fatalf("taken over = %+v", l.TakenOver)
	}
}

// Visibility: every take-over is audited with the owner, each email and what it leads to; owners
// get one alert per take-over, with no email in it.
func TestTakeOverIsAuditedAndAlertedWithoutEmails(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.setEmail("user-marcus", "marcus@example.org")
	e.exec(`UPDATE users SET active=0 WHERE id='user-marcus'`)
	e.handAdded("stranger@example.org", "marcus@example.org", "owner2@example.org")
	before := len(e.alerts.keys())
	if _, err := e.takeOver("stranger@example.org", "marcus@example.org"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.takeOver("owner2@example.org"); err != nil {
		t.Fatal(err)
	}
	rows, err := e.db.R.Query(`SELECT actor_user_id, after_json FROM audit_log WHERE action='access.taken_over' ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var actor, after string
		_ = rows.Scan(&actor, &after)
		if actor != "user-leadership" {
			t.Fatalf("actor = %s", actor)
		}
		got = append(got, after)
	}
	if len(got) != 2 {
		t.Fatalf("audits = %v", got)
	}
	for _, want := range []string{`"email":"stranger@example.org"`, `"match":"nobody"`, `"email":"marcus@example.org"`, `"match":"turned_off"`, `"outcome":"removed"`, `"removed":2`, `"source":"taken_over"`, `"held":true`, `"G5"`} {
		if !strings.Contains(got[0], want) {
			t.Errorf("audit lacks %s: %s", want, got[0])
		}
	}
	keys := e.alerts.keys()[before:]
	n := 0
	for _, k := range keys {
		if strings.HasPrefix(k, "access-sync-taken-over-") {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("alerts = %v", keys)
	}
	for _, a := range e.alerts.list[before:] {
		if strings.Contains(a, "@") {
			t.Fatalf("an alert carries an email: %s", a)
		}
	}
}

// A pending invite's email in the group with no record is listed as the invite's, and stays.
func TestTakenOverInviteEmailStays(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandAdd(`{"email":{"email":"sam@example.org"}}`)
	e.exec(`INSERT INTO invites(id,name,discord_id,subteam_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 VALUES('inv-sam','Sam Lee','100000000000000777','team-events','user-director','link','h-sam',?,'sam@example.org',?)`, e.clock.Add(7*24*time.Hour).UnixMilli(), e.clock.UnixMilli())
	_ = e.pass()
	c := e.candidate(e.takeOverList(), "sam@example.org")
	if c == nil || c.Match != MatchInvite || c.Outcome != OutcomeStays || c.Name != "Sam Lee" {
		t.Fatalf("candidate = %+v", c)
	}
}
