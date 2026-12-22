package accesssync

import (
	"context"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/accesssync/accessfake"
)

// Review 2 of #135: the reviewer's probes as tests.

// R2-2 (Q-1), pinned as the guard behaves (the guard is unchanged): a take-over held only by
// G3's 24-hour rule goes on its own once the earlier removal is more than 24 hours old, with no
// approval. The dialog, the alert and the guide now say so.
func TestATwentyFourHourHoldLetsATakenOverRemovalGoWithoutApproval(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
	_ = e.pass() // one account removal, counted for 24 hours
	e.later(23*time.Hour + 50*time.Minute)
	e.handAdded("s1@example.org")
	e.driftAcknowledged()
	p, err := e.takeOver("s1@example.org")
	if err != nil || !p.Held || len(p.Holds) != 1 || p.Holds[0].Guard != "G3" || p.Holds[0].Scope != "account_removals" {
		t.Fatalf("setup: %v %+v", err, p)
	}
	_ = e.pass()
	if !has(e.fake.Emails(), "s1@example.org") {
		t.Fatal("removed at the first pass, while the hold applied")
	}
	e.later(15 * time.Minute) // 24 hours after the earlier removal; nobody approved
	_ = e.pass()
	if has(e.fake.Emails(), "s1@example.org") || len(e.audits("access.approved")) != 0 {
		t.Fatalf("the 24-hour hold didn't lapse on its own: group %v approvals %v", e.fake.Emails(), e.audits("access.approved"))
	}
	// The alert said it was held "for now", not that an owner must approve.
	var alert string
	for _, a := range e.alerts.list {
		if strings.HasPrefix(a, "access-sync-taken-over-") {
			alert = a
		}
	}
	if !strings.Contains(alert, "held for now") || strings.Contains(alert, "once an owner approves") {
		t.Fatalf("alert = %q", alert)
	}
}

// R2-3a (Q-2): after a write fails part-way, the refusal doesn't claim there was no read since
// the server started.
func TestTheNoReadReasonIsTrueAfterAFailedWrite(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.handAdded("stranger@example.org")
	e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
	e.driftAcknowledged()
	e.svc.hook = func(step string) error {
		if step == "recorded" {
			return context.Canceled // the write landed and was recorded; the pass stops after
		}
		return nil
	}
	_ = e.pass()
	e.svc.hook = nil
	l := e.takeOverList()
	if l.Refused != RefusedNoRead || strings.Contains(l.Reason, "none since the server started.") || !strings.Contains(l.Reason, "its last write didn't finish") {
		t.Fatalf("refused %q: %q", l.Refused, l.Reason)
	}
}

// F-2, R2-8: every way a write can fail at or after the PUT leaves no read to take over from.
func TestEveryFailureAtOrAfterThePutForgetsTheRead(t *testing.T) {
	cases := map[string]func(e *env){
		"the PUT fails": func(e *env) { e.fake.Fail(accessfake.Failure{Op: "put", Status: 503}) },
		"the verify read fails": func(e *env) {
			e.svc.hook = func(step string) error {
				if step == "put" {
					e.fake.Fail(accessfake.Failure{Op: "get", Status: 503})
				}
				return nil
			}
		},
		"the verify read differs": func(e *env) {
			e.svc.hook = func(step string) error {
				if step == "put" {
					e.fake.HandAdd(`{"email_domain":{"domain":"example.net"}}`)
				}
				return nil
			}
		},
		"recording the result fails": func(e *env) {
			e.svc.hook = func(step string) error {
				if step == "recorded" {
					return context.Canceled
				}
				return nil
			}
		},
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.started(five)
			e.handAdded("stranger@example.org")
			e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
			e.driftAcknowledged()
			breakIt(e)
			_ = e.pass()
			e.svc.hook = nil
			if _, g, _ := e.svc.lastRead(); g != nil {
				t.Fatal("a read from before a write that failed part-way is still kept")
			}
			want := RefusedNoRead
			if name == "the verify read differs" {
				want = RefusedPaused // the sync pauses itself
			}
			if _, err := e.preview("stranger@example.org"); code(err) != want {
				t.Fatalf("take-over with no read after a failed write: %v, want %s", err, want)
			}
		})
	}
}

// R2-7: a pass that finds the group changed just before its write forgets its planning read.
func TestAnAbortedWriteForgetsTheRead(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.handAdded("stranger@example.org")
	e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
	e.driftAcknowledged()
	// A hand edit between the planning read and the write: the re-read differs, so the pass aborts.
	e.svc.hook = func(step string) error {
		if step == "intents" {
			e.fake.HandAdd(`{"email":{"email":"another@example.org"}}`)
		}
		return nil
	}
	gen, again, err := e.svc.pass(context.Background())
	e.svc.hook = nil
	_ = gen
	if err != nil || !again {
		t.Fatalf("setup: the pass didn't abort: again=%v err=%v", again, err)
	}
	if _, g, _ := e.svc.lastRead(); g != nil {
		t.Fatal("the planning read, known stale, is kept after an abort")
	}
}

// R2-4 (Q-3): during a backoff the pass honours, a release of a wanted email makes no call and
// says when to try again.
func TestReleaseRespectsTheBackoff(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandAdd(`{"email":{"email":"marcus@example.org"}}`)
	e.setEmail("user-marcus", "marcus@example.org")
	_ = e.pass()
	e.driftAcknowledged()
	if _, err := e.takeOver("marcus@example.org"); err != nil {
		t.Fatal(err)
	}
	e.fake.Fail(accessfake.Failure{Op: "get", Status: 429, RetryAfter: 600})
	_ = e.pass()
	e.fake.Reset()
	err := e.svc.ReleaseTakeOver(context.Background(), "marcus@example.org", asOwner)
	if code(err) != RefusedReadFailed || !strings.Contains(err.Error(), "Try again after") {
		t.Fatalf("release during the backoff: %v", err)
	}
	if calls := e.fake.Calls(); len(calls) != 0 {
		t.Fatalf("release called Cloudflare during the backoff: %s", methods(calls))
	}
	if e.members()["marcus@example.org"] != StateAdded {
		t.Fatal("released during the backoff")
	}
}

// R2-4: every refusal that depends on the row alone is made before any Cloudflare call, for an
// email someone holds.
func TestReleaseRefusesOnTheRowBeforeAnyCall(t *testing.T) {
	e := newEnv(t)
	e.started(five) // priya@example.org is an active officer's, recorded by the dashboard
	e.fake.Reset()
	if err := e.svc.ReleaseTakeOver(context.Background(), "priya@example.org", asOwner); code(err) != "not_taken_over" {
		t.Fatalf("never taken over: %v", err)
	}
	for _, c := range []struct{ state, added, want string }{
		{"removing", "NULL", "removing"},
		{"missing", "NULL", "not_in_group"},
		{"added", "1", "added_since"},
	} {
		e.exec(`UPDATE access_sync_members SET state=?, added_at=`+c.added+`, taken_over_at=1, taken_over_by='user-leadership' WHERE email='priya@example.org'`, c.state)
		if err := e.svc.ReleaseTakeOver(context.Background(), "priya@example.org", asOwner); code(err) != c.want {
			t.Fatalf("%s: %v", c.state, err)
		}
	}
	if calls := e.fake.Calls(); len(calls) != 0 {
		t.Fatalf("row-state refusals called Cloudflare: %s", methods(calls))
	}
}

// R2-5 (Q-4): a release refused because the email left the group asks for a pass, so the hand
// removal is marked soon and the panel stops offering Release.
func TestARemovedByHandRefusalAsksForAPass(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandAdd(`{"email":{"email":"marcus@example.org"}}`)
	e.setEmail("user-marcus", "marcus@example.org")
	_ = e.pass()
	e.driftAcknowledged()
	if _, err := e.takeOver("marcus@example.org"); err != nil {
		t.Fatal(err)
	}
	for len(e.svc.kick) > 0 {
		<-e.svc.kick
	}
	e.fake.HandRemove("marcus@example.org")
	if err := e.svc.ReleaseTakeOver(context.Background(), "marcus@example.org", asOwner); code(err) != "removed_by_hand" {
		t.Fatalf("setup: %v", err)
	}
	if len(e.svc.kick) != 1 {
		t.Fatal("no pass asked for")
	}
	_ = e.pass()
	if l := e.takeOverList(); len(l.TakenOver) != 1 || l.TakenOver[0].Releasable || l.TakenOver[0].State != StateMissing {
		t.Fatalf("after the pass: %+v", l.TakenOver)
	}
}

// R2-3b (Q-5): a taken-over email claimed after a pass stopped part-way (it never left the group)
// is described truly: recorded as the dashboard's own, not "added again after a removal".
func TestAClaimedTakeOverIsDescribedTruly(t *testing.T) {
	e := restoredAndTurnedOff(t)
	email := "marcus@example.org"
	if _, err := e.takeOver(email); err != nil {
		t.Fatal(err)
	}
	_ = e.pass() // held by G5
	e.approve()
	e.svc.hook = func(step string) error {
		if step == "intents" {
			return context.Canceled
		}
		return nil
	}
	_ = e.pass()
	e.svc.hook = nil
	e.exec(`UPDATE users SET active=1 WHERE id='user-marcus'`)
	e.later(time.Minute)
	_ = e.pass()
	err := e.svc.ReleaseTakeOver(context.Background(), email, asOwner)
	if code(err) != "added_since" || strings.Contains(err.Error(), "turned back on") || !strings.Contains(err.Error(), "confirmed it in the group") {
		t.Fatalf("release: %v", err)
	}
}

// R2-6: the preview fingerprint covers the hold's guard, not only whether it is held: a change of
// guard with "held" unchanged refuses the confirm.
func TestThePreviewFingerprintCoversTheGuard(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
	_ = e.pass() // one account removal, counted for 24 hours
	e.later(time.Hour)
	e.handAdded("s1@example.org") // a hand edit: G5 as well
	l := e.takeOverList()
	p, err := e.svc.PreviewTakeOver(context.Background(), []string{"s1@example.org"}, l.Fingerprint)
	if err != nil || !p.Held || len(p.Holds) != 2 {
		t.Fatalf("setup: %v %+v", err, p)
	}
	e.driftAcknowledged() // an owner approved the drift: G3 alone now, still held
	q, err := e.svc.PreviewTakeOver(context.Background(), []string{"s1@example.org"}, l.Fingerprint)
	if err != nil || !q.Held || len(q.Holds) != 1 || q.Holds[0].Guard != "G3" {
		t.Fatalf("setup: %v %+v", err, q)
	}
	req := TakeOverRequest{Emails: []string{"s1@example.org"}, Fingerprint: l.Fingerprint, PreviewFingerprint: p.PreviewFingerprint, Confirm: p.ConfirmPhrase}
	if _, err := e.svc.TakeOver(context.Background(), req, asOwner); code(err) != "preview_changed" {
		t.Fatalf("confirm after the guard changed: %v", err)
	}
}
