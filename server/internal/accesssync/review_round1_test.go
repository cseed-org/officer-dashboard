package accesssync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/accesssync/accessfake"
	"officerdashboard/internal/store"
)

// Regression tests for the review of PR #132 (fix round 1). Each names its finding.

// F-1: after a restore, an officer's email can be in the group without the dashboard's record.
// Turning that officer off must not read "No access" while the email stays: the person shows
// as unmanaged, the plan lists it for the panel, and one alert (with no email) goes out.
func TestRestoreThenTurnOffShowsTheEmailStillInTheGroup(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	backup := t.TempDir() + "/backup.db"
	if _, err := e.db.W.Exec(`VACUUM INTO '` + backup + `'`); err != nil {
		t.Fatal(err)
	}
	e.setEmail("user-marcus", "marcus@example.org")
	if err := e.pass(); err != nil || !has(e.fake.Emails(), "marcus@example.org") {
		t.Fatalf("setup: %v %v", err, e.fake.Emails())
	}
	old, err := store.Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(old.Close)
	e.db = old
	e.svc = e.service()
	_ = e.pass()
	e.setEmail("user-marcus", "marcus@example.org") // a director types it again
	_ = e.pass()
	email := "marcus@example.org"
	x, _ := Index(context.Background(), e.db.Read(), e.svc, e.clock)
	if st := x.For(&email, true); st.State != PersonByHand || !strings.Contains(st.Detail, "not the dashboard's") {
		t.Fatalf("wanted but unrecorded: %+v", st)
	}

	before := len(e.alerts.keys())
	e.exec(`UPDATE users SET active=0 WHERE id='user-marcus'`)
	e.fake.Reset()
	_ = e.pass()
	if !has(e.fake.Emails(), email) {
		t.Fatal("setup: the dashboard removed an email it never recorded (G1)")
	}
	p, _ := e.svc.LastPlan()
	if !has(p.Unrecorded, email) {
		t.Fatalf("the plan doesn't list it for the panel: %+v", p.Unrecorded)
	}
	x, _ = Index(context.Background(), e.db.Read(), e.svc, e.clock)
	if st := x.For(&email, false); st.State != PersonUnmanaged {
		t.Fatalf("a turned-off officer still in the group shows %q, want %q", st.State, PersonUnmanaged)
	}
	newAlerts := e.alerts.keys()[before:]
	if !has(newAlerts, "access-sync-unmanaged") {
		t.Fatalf("no unmanaged alert: %v", newAlerts)
	}
	for _, a := range e.alerts.list {
		if strings.Contains(a, "@") {
			t.Fatalf("an alert carries an email: %s", a)
		}
	}
	if len(e.audits("access.unmanaged")) == 0 {
		t.Fatal("not audited")
	}
	// Once: the next pass doesn't alert again for the same email.
	n := len(e.alerts.keys())
	_ = e.pass()
	if len(e.alerts.keys()) != n {
		t.Fatalf("alerted again: %v", e.alerts.keys()[n:])
	}
}

// F-2: an approval lifts only the plan that was held when it was given. When the plan changes
// before the pass runs, the approval is spent; an identical plan later needs a new one.
func TestStaleApprovalIsNeverReplayed(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE users SET active=0 WHERE id IN ('user-priya','user-ava')`)
	_ = e.pass()
	if !has(e.heldGuards(), "G3") {
		t.Fatalf("setup: held=%v", e.heldGuards())
	}
	e.approve()
	e.exec(`UPDATE users SET active=1 WHERE id='user-ava'`) // the plan changes before the pass
	_ = e.pass()
	if e.state().ApprovedFingerprint != nil || len(e.audits("access.approval_expired")) != 1 {
		t.Fatalf("a stale approval was kept: %+v", e.state().ApprovedFingerprint)
	}
	// Priya's removal (one of five, a day later) went through on its own; bring her back,
	// then turn both off again a day later: the same plan as the one approved before.
	e.later(25 * time.Hour)
	_ = e.pass()
	e.exec(`UPDATE users SET active=1 WHERE id='user-priya'`)
	e.later(25 * time.Hour)
	_ = e.pass()
	e.later(25 * time.Hour)
	e.fake.Reset()
	e.exec(`UPDATE users SET active=0 WHERE id IN ('user-priya','user-ava')`)
	_ = e.pass()
	if got := methods(e.fake.Calls()); got != "GET" || !has(e.heldGuards(), "G3") {
		t.Fatalf("calls %q held %v: an old approval lifted a new hold", got, e.heldGuards())
	}
}

// F-3: a hand removal made between the sync's planning read and its write is not overwritten:
// the read just before the PUT sees it, nothing is written, and the next plan flags it.
func TestHandRemovalBetweenReadAndWriteIsNotOverwritten(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	var once sync.Once
	e.fake.AfterGet = func(f *accessfake.Fake, n int) {
		once.Do(func() { f.HandRemove("ava@example.org") }) // right after the pass's planning read
	}
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	_ = e.pass()
	if has(e.fake.Emails(), "ava@example.org") {
		t.Fatalf("the hand removal was overwritten: %v", e.fake.Emails())
	}
	if e.members()["ava@example.org"] != StateMissing {
		t.Fatalf("the hand removal isn't flagged: %v", e.members())
	}
	for _, c := range e.fake.Calls() {
		if c.Method == "PUT" && strings.Contains(string(c.Body), "ava@example.org") {
			t.Fatal("a write put ava back")
		}
	}
	// The group changed behind our back, so priya's removal now waits for an owner.
	if !has(e.heldGuards(), "G5") || !has(e.fake.Emails(), "priya@example.org") {
		t.Fatalf("held %v group %v", e.heldGuards(), e.fake.Emails())
	}
}

// F-6: a grant confirmed by the next read after a crash is audited with its invite and sender.
func TestCrashRecoveryAuditsTheInviteGrantInFull(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	exp := e.clock.Add(7 * 24 * time.Hour).UnixMilli()
	e.exec(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 SELECT 'inv-x','Newbie','100000000000000777','user-director','link','h',?,'newbie@example.org',?`, exp, e.clock.UnixMilli())
	e.svc.hook = func(step string) error {
		if step == "put" {
			return &APIError{Op: "test", Reason: "crash"}
		}
		return nil
	}
	_ = e.pass()
	e.svc.hook = nil
	_ = e.pass()
	a := e.audits("access.added")
	last := a[len(a)-1]
	for _, want := range []string{`"source":"invite"`, `"inviteId":"inv-x"`, `"invitedBy":"user-director"`, `"confirmedBy":"group read"`} {
		if !strings.Contains(last, want) {
			t.Errorf("recovery audit %s lacks %s", last, want)
		}
	}
}

// F-7: a panic in a pass pauses the sync with internal_error and alerts; it never reaches the
// process, and the next run makes no call (no crash loop).
func TestAPanicInThePassPausesInsteadOfCrashing(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.svc.hook = func(step string) error {
		if step == "start" {
			panic("planner bug with priya@example.org")
		}
		return nil
	}
	e.svc.safeRun(context.Background()) // must not panic
	st := e.state()
	if !st.Paused || st.PausedReason == nil || *st.PausedReason != "internal_error" || !e.alerts.has("access-sync-paused") {
		t.Fatalf("state %+v alerts %v", st, e.alerts.keys())
	}
	if strings.Contains(e.logs.String(), "priya@example.org") {
		t.Fatal("the panic value (with an email) was logged")
	}
	e.fake.Reset()
	e.svc.safeRun(context.Background())
	if len(e.fake.Calls()) != 0 {
		t.Fatal("a paused sync called Cloudflare after the panic")
	}
}

// F-10: removals one at a time are counted over 24 hours, so a second removal within a day
// on a five-person group is held as two at once would be.
func TestRemovalsAreCountedOverTwentyFourHours(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	_ = e.pass()
	if has(e.fake.Emails(), "priya@example.org") {
		t.Fatal("setup: the first removal should go through")
	}
	e.later(time.Minute)
	e.exec(`UPDATE users SET active=0 WHERE id='user-ava'`)
	_ = e.pass()
	if !has(e.fake.Emails(), "ava@example.org") || !has(e.heldGuards(), "G3") {
		t.Fatalf("a second removal within 24 hours wasn't held: %v %v", e.fake.Emails(), e.heldGuards())
	}
	e.later(25 * time.Hour) // a day later it counts alone again
	_ = e.pass()
	if has(e.fake.Emails(), "ava@example.org") {
		t.Fatalf("after 24 hours the removal should go through: %v %v", e.fake.Emails(), e.heldGuards())
	}
}

// F-11: on a group of one to three emails, one removal goes through (the quarter rule counts
// at least four); emptying the group is still held, by G4.
func TestSmallGroupsCanRemoveOneButNotEmpty(t *testing.T) {
	in := planInput()
	for _, e := range []string{"b@x.org", "c@x.org", "d@x.org"} {
		delete(in.Wanted, e)
		delete(in.Members, e)
	}
	in.Group, _ = ParseGroup(in.Group.WithInclude(in.Group.Change(nil, []string{"b@x.org", "c@x.org", "d@x.org"})))
	delete(in.Wanted, "e@x.org") // a@x.org (owner) and e@x.org: remove e
	if p := Build(in); has(holdsOf(p), "G3") || !has(emailsOf(p.Removes), "e@x.org") {
		t.Fatalf("one removal of two was held: %v", holdsOf(p))
	}
	in.OwnerEmails = map[string]bool{}
	delete(in.Wanted, "a@x.org")
	if p := Build(in); !has(holdsOf(p), "G4") {
		t.Fatalf("emptying the group wasn't held: %v", holdsOf(p))
	}
}

// F-12: a 429's Retry-After is capped at an hour.
func TestRetryAfterIsCappedAtAnHour(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "999999")
		w.WriteHeader(429)
	}))
	defer srv.Close()
	c := NewClient(Config{Token: secretToken(), AccountID: testAccount, GroupID: testGroup})
	c.BaseURL = srv.URL
	_, err := c.GetGroup(context.Background())
	if ra := retryAfter(err); ra != time.Hour {
		t.Fatalf("retry after %v", ra)
	}
}

// F-16: the preview can't be started on a group named Officers or Launchpad, or one already
// holding rules that aren't plain emails; the reason names the group and its size.
func TestPreviewRefusesTheWrongGroup(t *testing.T) {
	for name, raw := range map[string]string{
		"Officers":  `{"name":"Officers","include":[{"email":{"email":"me@x.org"}}]}`,
		"Launchpad": `{"name":" launchpad ","include":[]}`,
		"rules":     `{"name":"Officers (dashboard)","include":[{"email_domain":{"domain":"x.org"}},{"email":{"email":"me@x.org"}}]}`,
	} {
		g, _ := ParseGroup([]byte(raw))
		in := &Input{Wanted: map[string]Person{}, Members: map[string]store.AccessMember{}, OwnerEmails: map[string]bool{}, ActiveUsers: 1, ActiveOwners: 1, GroupID: testGroup, Group: g}
		p := Build(in)
		var h *Hold
		for i := range p.Holds {
			if p.Holds[i].Guard == "group" {
				h = &p.Holds[i]
			}
		}
		if h == nil || h.Approvable || !strings.Contains(h.Reason, g.Name) || !strings.Contains(h.Reason, "("+strconv.Itoa(len(g.Include))+" entries") {
			t.Errorf("%s: hold %+v", name, h)
		}
		if add, rm, _ := p.Decide(&p.Fingerprint); len(add)+len(rm) != 0 {
			t.Errorf("%s: an approval could start it", name)
		}
	}
	g, _ := ParseGroup([]byte(`{"name":"Officers (dashboard)","include":[]}`))
	if p := Build(&Input{Wanted: map[string]Person{}, Members: map[string]store.AccessMember{}, OwnerEmails: map[string]bool{}, ActiveUsers: 1, ActiveOwners: 1, GroupID: testGroup, Group: g}); has(holdsOf(p), "group") {
		t.Fatal("a new, empty group was refused")
	}
}

// F-17: a preview for a different group says what is dropped and what the old group keeps.
func TestNewGroupPreviewSaysWhatIsDropped(t *testing.T) {
	in := planInput()
	old := "aaaaaaaa-0000-4000-8000-000000000001"
	in.State.GroupID = &old
	in.QueuedRevocations = 2
	p := Build(in)
	if len(p.Holds) == 0 || !strings.Contains(p.Holds[len(p.Holds)-1].Reason, "drops 2 queued session endings") || !strings.Contains(p.Holds[len(p.Holds)-1].Reason, "old group keeps its emails") {
		t.Fatalf("holds %+v", p.Holds)
	}
}

// F-19: the token never shows when a Config is printed, logged or encoded.
func TestConfigNeverShowsItsToken(t *testing.T) {
	tok := secretToken()
	c := Config{Token: tok, AccountID: testAccount, GroupID: testGroup}
	var outs []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		outs = append(outs, fmt.Sprintf(verb, c), fmt.Sprintf(verb, &c))
	}
	outs = append(outs, fmt.Sprint(c), fmt.Sprintln(c), fmt.Sprintf("%v", []Config{c}), fmt.Sprintf("%+v", struct{ C Config }{c}))
	var b bytes.Buffer
	slog.New(slog.NewTextHandler(&b, nil)).Info("x", "cfg", c, "ptr", &c)
	slog.New(slog.NewJSONHandler(&b, nil)).Info("x", "cfg", c)
	outs = append(outs, b.String())
	raw, _ := json.Marshal(c)
	outs = append(outs, string(raw))
	for _, o := range outs {
		if strings.Contains(o, tok) {
			t.Fatalf("the token shows in %q", o)
		}
	}
	if !strings.Contains(outs[0], testGroup) {
		t.Fatalf("the redacted form lost the rest: %s", outs[0])
	}
}

// F-20: a pending invite with no expiry counts as expired seven days after it was created.
func TestInviteWithNoExpiryExpiresAfterSevenDays(t *testing.T) {
	created := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	snap := &store.AccessSnapshot{Invites: []store.AccessInvite{{InviteID: "i", Name: "Old", Email: "old@x.org", CreatedAt: created}}}
	g, _ := ParseGroup([]byte(`{"name":"G","include":[]}`))
	if in := InputFrom(snap, testGroup, g, created+6*24*3600*1000); len(in.Wanted) != 1 {
		t.Fatal("a six-day-old invite with no expiry should still be wanted")
	}
	if in := InputFrom(snap, testGroup, g, created+8*24*3600*1000); len(in.Wanted) != 0 {
		t.Fatal("an eight-day-old invite with no expiry is still wanted")
	}
}

// F-21, as decided in round 2 (N-1): an email removed within ten minutes of being added still
// has its session ended, and the quick removal is alerted.
func TestQuickRemovalEndsTheSessionAndAlerts(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.setEmail("user-marcus", "someone.else@example.org")
	_ = e.pass()
	e.later(time.Minute)
	e.exec(`UPDATE users SET access_email=NULL WHERE id='user-marcus'`)
	_ = e.pass()
	if has(e.fake.Emails(), "someone.else@example.org") {
		t.Fatal("not removed")
	}
	if !has(e.fake.Revoked(), "someone.else@example.org") || !e.alerts.has("access-sync-quick-removal") {
		t.Fatalf("revoked %v alerts %v", e.fake.Revoked(), e.alerts.keys())
	}
	if a := e.audits("access.removed"); len(a) == 0 || !strings.Contains(a[len(a)-1], "quickRemoval") {
		t.Fatalf("audit %v", a)
	}
	// Ten minutes or more later the session ending goes out as usual (a day on, so the
	// 24-hour removal count doesn't hold it).
	e.later(25 * time.Hour)
	e.setEmail("user-marcus", "marcus@example.org")
	_ = e.pass()
	e.later(11 * time.Minute)
	e.exec(`UPDATE users SET access_email=NULL WHERE id='user-marcus'`)
	_ = e.pass()
	if !has(e.fake.Revoked(), "marcus@example.org") {
		t.Fatalf("revoked %v", e.fake.Revoked())
	}
}

// F-22 (M6): a session ending still queued when the person is turned back on is cancelled.
func TestQueuedRevokeIsCancelledWhenTurnedBackOn(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.Fail(accessfake.Failure{Op: "revoke", Status: 502})
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	_ = e.pass()
	if n := e.scalar(`SELECT count(*) FROM access_sync_revocations`); n != int64(1) {
		t.Fatalf("setup: queued %v", n)
	}
	e.exec(`UPDATE users SET active=1 WHERE id='user-priya'`)
	e.later(2 * time.Hour)
	e.fake.Reset()
	_ = e.pass()
	if len(e.fake.Revoked()) != 0 || len(e.audits("access.revoke_cancelled")) != 1 {
		t.Fatalf("revoked %v", e.fake.Revoked())
	}
	if !has(e.fake.Emails(), "priya@example.org") {
		t.Fatal("not added back")
	}
}

// F-22 (M16): G2 from a real database row. An owner row the API can't produce (turned off
// but still an owner, as after a bad restore) keeps its recorded email in the group.
func TestOwnerEmailFromTheDatabaseIsNeverRemoved(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	// A second owner first, so the last-owner trigger allows the bad row below.
	e.exec(`UPDATE users SET role='leadership' WHERE id='user-director'`)
	e.exec(`UPDATE users SET is_owner=1 WHERE id='user-director'`)
	if _, err := e.db.W.Exec(`PRAGMA ignore_check_constraints=1`); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET active=0 WHERE id='user-leadership'`)
	if _, err := e.db.W.Exec(`PRAGMA ignore_check_constraints=0`); err != nil {
		t.Fatal(err)
	}
	if v := e.scalar(`SELECT is_owner FROM users WHERE id='user-leadership'`); v != int64(1) {
		t.Fatalf("setup: is_owner=%v", v)
	}
	_ = e.pass()
	if !has(e.fake.Emails(), "owner@example.org") {
		t.Fatalf("the owner's email was removed: %v", e.fake.Emails())
	}
	p, _ := e.svc.LastPlan()
	if !has(emailsOf(p.Kept), "owner@example.org") {
		t.Fatalf("kept = %v", p.Kept)
	}
}

// F-2: an approval counts only while it names the plan that is held now. A stored approval
// whose fingerprint matches the next plan, but not the held one (written outside the approve
// endpoint, or left over from a race), lifts nothing.
func TestAnApprovalMustNameTheHeldPlan(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE users SET active=0 WHERE id IN ('user-priya','user-ava')`)
	_ = e.pass()
	fp := HeldFingerprint(e.state().HeldPlan)
	if fp == "" {
		t.Fatal("setup: nothing held")
	}
	e.exec(`UPDATE access_sync_state SET held_plan=NULL, approved_fingerprint=?`, fp)
	e.fake.Reset()
	_ = e.pass()
	if got := methods(e.fake.Calls()); got != "GET" || !has(e.heldGuards(), "G3") {
		t.Fatalf("calls %q held %v: an approval not bound to the held plan lifted it", got, e.heldGuards())
	}
}

// An unmanaged email whose audit row couldn't be saved is still reported by the next pass, once.
func TestAnUnmanagedEmailIsReportedAfterAFailedBookkeepingWrite(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandAdd(`{"email":{"email":"stranger@example.org"}}`)
	e.svc.hook = func(step string) error {
		if step == "bookkeeping" {
			return errors.New("disk full")
		}
		return nil
	}
	if err := e.pass(); err == nil || e.alerts.has("access-sync-unmanaged") {
		t.Fatalf("err = %v, alerts = %v: want a failed write and no alert", err, e.alerts.keys())
	}
	e.svc.hook = nil
	for range 2 {
		if err := e.pass(); err != nil {
			t.Fatal(err)
		}
	}
	alerted := 0
	for _, k := range e.alerts.keys() {
		if k == "access-sync-unmanaged" {
			alerted++
		}
	}
	if n := len(e.audits("access.unmanaged")); alerted != 1 || n != 1 {
		t.Fatalf("%d alerts and %d audit rows, want one of each", alerted, n)
	}
}
