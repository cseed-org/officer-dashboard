package accesssync

import (
	"context"
	"testing"
	"time"

	"officerdashboard/internal/accesssync/accessfake"
	"officerdashboard/internal/store"
)

// Review of #135, round 1: the reviewer's probes as tests, each failing before its fix.

// F-2 (P-1): after a pass removes an email, the take-over list is built from the group as the
// pass left it, so the removed email is not offered as "in the group, not recorded".
func TestTakeOverListIsTheGroupAfterThePassesOwnWrite(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
	if err := e.pass(); err != nil || has(e.fake.Emails(), "riley@example.org") {
		t.Fatalf("setup: %v %v", err, e.fake.Emails())
	}
	if c := e.candidate(e.takeOverList(), "riley@example.org"); c != nil {
		t.Fatalf("the email the last pass removed is offered: %+v", *c)
	}
}

// F-2 (P-1b): turned back on before the next pass, that email can't be taken over (it isn't in
// the group), and the next pass puts it back instead of reading it as a hand removal.
func TestAJustRemovedEmailCantBeTakenOverAndComesBackWhenTurnedOn(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
	_ = e.pass()
	e.exec(`UPDATE users SET active=1 WHERE id='user-riley'`) // turned back on; no pass yet
	if _, err := e.takeOver("riley@example.org"); code(err) != "not_in_group" {
		t.Fatalf("take-over of an email the last pass removed: %v", err)
	}
	_ = e.pass()
	if !has(e.fake.Emails(), "riley@example.org") || e.members()["riley@example.org"] != StateAdded {
		t.Fatalf("riley not put back: group %v members %v", e.fake.Emails(), e.members())
	}
}

// F-2: any error after the write starts forgets the last read, so a take-over waits for a new one.
func TestAWriteThatFailsAfterThePutForgetsTheLastRead(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.handAdded("stranger@example.org")
	e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
	e.driftAcknowledged()
	e.fake.Fail(accessfake.Failure{Op: "put", Status: 503})
	_ = e.pass()
	if _, err := e.preview("stranger@example.org"); code(err) != RefusedNoRead && code(err) != RefusedReadFailed {
		t.Fatalf("after a failed write: %v", err)
	}
	if _, g, _ := e.svc.lastRead(); g != nil {
		t.Fatal("the read from before a failed write is still kept")
	}
}

// F-3 (P-2): the preview said "held"; by the confirm the 24-hour window has moved, so the
// recomputed preview differs from the one the owner saw, and the take-over is refused.
func TestTakeOverIsRefusedWhenThePreviewChanged(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
	_ = e.pass() // one account removal, counted for 24 hours
	e.later(23*time.Hour + 50*time.Minute)
	e.handAdded("s1@example.org")
	e.driftAcknowledged()
	l := e.takeOverList()
	p, err := e.svc.PreviewTakeOver(context.Background(), []string{"s1@example.org"}, l.Fingerprint)
	if err != nil || !p.Held || p.PreviewFingerprint == "" {
		t.Fatalf("setup: %v %+v", err, p)
	}
	e.later(11 * time.Minute) // the owner reads the dialog and types the phrase
	_ = e.pass()              // a fresh read, so only the preview differs
	l = e.takeOverList()
	req := TakeOverRequest{Emails: []string{"s1@example.org"}, Fingerprint: l.Fingerprint, PreviewFingerprint: p.PreviewFingerprint, Confirm: p.ConfirmPhrase}
	if _, err := e.svc.TakeOver(context.Background(), req, asOwner); code(err) != "preview_changed" {
		t.Fatalf("confirm after the hold lapsed: %v", err)
	}
	req.PreviewFingerprint = ""
	if _, err := e.svc.TakeOver(context.Background(), req, asOwner); code(err) != "preview_changed" {
		t.Fatalf("confirm without the preview's fingerprint: %v", err)
	}
	if e.members()["s1@example.org"] != "" {
		t.Fatal("a refused take-over recorded the email")
	}
	_ = e.pass()
	if !has(e.fake.Emails(), "s1@example.org") {
		t.Fatal("removed without the approval the preview promised")
	}
}

// F-5 (P-3): a taken-over email the dashboard has since added again itself is its own: Release is
// refused, and the panel doesn't offer it.
func TestReleaseIsRefusedOnceTheDashboardAddedTheEmailItself(t *testing.T) {
	e := restoredAndTurnedOff(t)
	email := "marcus@example.org"
	if _, err := e.takeOver(email); err != nil {
		t.Fatal(err)
	}
	_ = e.pass() // held by G5
	e.approve()
	e.svc.hook = func(step string) error {
		if step == "put" {
			return context.Canceled // the removal landed; the pass stops before recording it
		}
		return nil
	}
	_ = e.pass()
	e.svc.hook = nil
	if has(e.fake.Emails(), email) || e.members()[email] != StateRemoving {
		t.Fatalf("setup: group %v members %v", e.fake.Emails(), e.members())
	}
	e.exec(`UPDATE users SET active=1 WHERE id='user-marcus'`)
	e.later(time.Minute)
	_ = e.pass()
	if !has(e.fake.Emails(), email) || e.members()[email] != StateAdded {
		t.Fatalf("setup: not added again: group %v members %v", e.fake.Emails(), e.members())
	}
	if l := e.takeOverList(); len(l.TakenOver) != 1 || l.TakenOver[0].Releasable || !l.TakenOver[0].AddedSince {
		t.Fatalf("taken over = %+v", l.TakenOver)
	}
	if err := e.svc.ReleaseTakeOver(context.Background(), email, asOwner); code(err) != "added_since" {
		t.Fatalf("release of an email the dashboard added itself: %v", err)
	}
	if e.members()[email] != StateAdded {
		t.Fatal("the dashboard forgot an email it added")
	}
}

// F-1 (P-6): an active officer's taken-over email removed by hand in Cloudflare can't be released
// (the release reads the group), so the next pass marks it removed by hand and never puts it back.
func TestReleaseAfterAHandRemovalIsRefusedAndTheEmailStaysOut(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandAdd(`{"email":{"email":"marcus@example.org"}}`)
	e.setEmail("user-marcus", "marcus@example.org") // in the group with no record
	_ = e.pass()
	e.driftAcknowledged()
	if _, err := e.takeOver("marcus@example.org"); err != nil {
		t.Fatal(err)
	}
	e.fake.HandRemove("marcus@example.org") // removed by hand, on purpose
	e.fake.Reset()
	err := e.svc.ReleaseTakeOver(context.Background(), "marcus@example.org", asOwner)
	if code(err) != "removed_by_hand" {
		t.Fatalf("release after a hand removal: %v", err)
	}
	if got := methods(e.fake.Calls()); got != "GET" {
		t.Fatalf("the release made %q, want one GET", got)
	}
	_ = e.pass()
	if has(e.fake.Emails(), "marcus@example.org") || e.members()["marcus@example.org"] != StateMissing {
		t.Fatalf("the hand removal was undone: group %v members %v", e.fake.Emails(), e.members())
	}
}

// F-1: a wanted email is released only after a read shows it is still in the group; a failed read
// refuses; while paused (no Cloudflare call at all) it is refused with "resume first". An email
// nobody holds is released from the database alone, paused or not.
func TestReleaseOfAWantedEmailChecksTheGroupFirst(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandAdd(`{"email":{"email":"marcus@example.org"}}`)
	e.setEmail("user-marcus", "marcus@example.org")
	e.handAdded("stranger@example.org")
	e.driftAcknowledged()
	if _, err := e.takeOver("marcus@example.org", "stranger@example.org"); err != nil {
		t.Fatal(err)
	}

	e.exec(`UPDATE access_sync_state SET paused=1, paused_reason='owner' WHERE id=1`)
	e.fake.Reset()
	if err := e.svc.ReleaseTakeOver(context.Background(), "marcus@example.org", asOwner); code(err) != RefusedPaused {
		t.Fatalf("release of a wanted email while paused: %v", err)
	}
	if err := e.svc.ReleaseTakeOver(context.Background(), "stranger@example.org", asOwner); err != nil {
		t.Fatalf("release of an unwanted email while paused: %v", err)
	}
	if calls := e.fake.Calls(); len(calls) != 0 {
		t.Fatalf("a paused sync called Cloudflare: %s", methods(calls))
	}
	e.exec(`UPDATE access_sync_state SET paused=0, paused_reason=NULL WHERE id=1`)

	e.fake.Fail(accessfake.Failure{Op: "get", Status: 503})
	if err := e.svc.ReleaseTakeOver(context.Background(), "marcus@example.org", asOwner); code(err) != RefusedReadFailed {
		t.Fatalf("release when the read fails: %v", err)
	}
	if e.members()["marcus@example.org"] != StateAdded {
		t.Fatal("released although the group couldn't be read")
	}
	if err := e.svc.ReleaseTakeOver(context.Background(), "marcus@example.org", asOwner); err != nil {
		t.Fatalf("release once the read works: %v", err)
	}
	if e.members()["marcus@example.org"] != "" {
		t.Fatal("not released")
	}
}

// F-4 (P-7): an active owner's own email, taken over after a restore, is kept: never removed by
// the sync, and the preview says so.
func TestAnActiveOwnersEmailIsKept(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`DELETE FROM access_sync_members WHERE email='owner@example.org'`) // lost in a restore
	_ = e.pass()
	e.driftAcknowledged()
	c := e.candidate(e.takeOverList(), "owner@example.org")
	if c == nil || !c.Owner || c.Outcome != OutcomeKept || c.Match != MatchActive {
		t.Fatalf("candidate = %+v", c)
	}
	p, err := e.preview("owner@example.org")
	if err != nil || len(p.Kept) != 1 || len(p.Stays) != 0 {
		t.Fatalf("%v %+v", err, p)
	}
}

// N-2: a release and a take-over never run inside a pass: each waits for the pass lock, so a
// release can't land between a pass's plan and its write (which would remove a released email).
func TestTakeOverAndReleaseWaitForARunningPass(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.handAdded("s1@example.org", "s2@example.org")
	e.driftAcknowledged()
	if _, err := e.takeOver("s1@example.org"); err != nil {
		t.Fatal(err)
	}
	l := e.takeOverList()
	p, err := e.preview("s2@example.org")
	if err != nil {
		t.Fatal(err)
	}
	released, tookOver := make(chan error, 1), make(chan error, 1)
	fired := false
	duringPass := map[string]bool{}
	e.svc.hook = func(step string) error {
		if step != "start" || fired {
			return nil
		}
		fired = true
		go func() { released <- e.svc.ReleaseTakeOver(context.Background(), "s1@example.org", asOwner) }()
		go func() {
			_, err := e.svc.TakeOver(context.Background(), TakeOverRequest{Emails: []string{"s2@example.org"}, Fingerprint: l.Fingerprint, PreviewFingerprint: p.PreviewFingerprint, Confirm: p.ConfirmPhrase}, asOwner)
			tookOver <- err
		}()
		time.Sleep(300 * time.Millisecond) // long enough for either to finish if nothing held it
		duringPass["release"], duringPass["takeOver"] = len(released) > 0, len(tookOver) > 0
		return nil
	}
	_ = e.pass()
	e.svc.hook = nil
	if duringPass["release"] || duringPass["takeOver"] {
		t.Fatalf("ran inside a pass: %v", duringPass)
	}
	<-released
	<-tookOver
}

// F-1: whether someone holds the email is checked again inside the release's write. If someone
// took the email between the first check (no read needed) and the write, the release is refused.
func TestReleaseIsRefusedWhenSomeoneTakesTheEmailMeanwhile(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.handAdded("stranger@example.org")
	e.driftAcknowledged()
	if _, err := e.takeOver("stranger@example.org"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	meanwhile := func(w *store.Queries) (string, error) {
		calls++
		if calls == 2 { // inside the write: the email is given to an active officer just now
			if err := w.Exec(context.Background(), `UPDATE users SET access_email='stranger@example.org' WHERE id='user-marcus'`); err != nil {
				return "", err
			}
		}
		return "user-leadership", nil
	}
	if err := e.svc.ReleaseTakeOver(context.Background(), "stranger@example.org", meanwhile); code(err) != "list_changed" {
		t.Fatalf("release while the email became someone's: %v", err)
	}
	if e.members()["stranger@example.org"] != StateAdded {
		t.Fatal("released without the read a held email needs")
	}
}
