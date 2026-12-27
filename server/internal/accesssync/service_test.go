package accesssync

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"officerdashboard/internal/accesssync/accessfake"
	"officerdashboard/internal/store"
)

// The five seeded accounts the flow tests start with; one removal is a fifth, under the
// quarter hold, so ordinary turnover goes through on its own.
var five = map[string]string{
	"user-leadership": "owner@example.org", "user-director": "director@example.org",
	"user-priya": "priya@example.org", "user-ava": "ava@example.org", "user-riley": "riley@example.org",
}

func methods(calls []accessfake.Call) string {
	out := []string{}
	for _, c := range calls {
		op := c.Method
		switch {
		case strings.HasSuffix(c.Path, "/revoke_user"):
			op = "REVOKE"
		case strings.HasSuffix(c.Path, "/tokens/verify"):
			op = "VERIFY"
		}
		out = append(out, op)
	}
	return strings.Join(out, " ")
}

func TestSwitchOnIsAPreviewAnOwnerStarts(t *testing.T) {
	e := newEnv(t)
	e.setEmail("user-leadership", "owner@example.org")
	e.setEmail("user-priya", "priya@example.org")
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if got := methods(e.fake.Calls()); got != "GET" {
		t.Fatalf("the preview pass sent %q, want one GET and no write", got)
	}
	if g := e.heldGuards(); !sameSet(g, "G7") {
		t.Fatalf("held = %v, want the G7 preview", g)
	}
	if len(e.fake.Emails()) != 0 || len(e.members()) != 0 {
		t.Fatal("the preview changed something")
	}
	// Approval names the plan; a pass then starts the sync and writes it.
	e.approve()
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if got := e.fake.Emails(); !sameSet(got, "owner@example.org", "priya@example.org") {
		t.Fatalf("group = %v", got)
	}
	st := e.state()
	if st.GroupID == nil || *st.GroupID != testGroup || st.HeldPlan != nil || st.ApprovedFingerprint != nil || st.GroupFingerprint == nil {
		t.Fatalf("state after start: %+v", st)
	}
	if m := e.members(); m["owner@example.org"] != StateAdded || m["priya@example.org"] != StateAdded {
		t.Fatalf("members = %v", m)
	}
	if a := e.audits("access.added"); len(a) != 2 || !strings.Contains(a[0]+a[1], `"source":"account"`) {
		t.Fatalf("access.added audits = %v", a)
	}
	if got := methods(e.fake.Calls()); got != "GET GET GET PUT GET" {
		t.Fatalf("calls = %q, want the preview GET, then GET, PUT and the verify GET", got)
	}
}

func TestTurnOffRemovesFromTheGroupThenRevokesAndTurnOnAddsBack(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if got := e.fake.Emails(); has(got, "priya@example.org") || len(got) != 4 {
		t.Fatalf("group = %v", got)
	}
	if got := methods(e.fake.Calls()); got != "GET GET PUT GET REVOKE" {
		t.Fatalf("calls = %q: the removal must be written and verified before the revoke", got)
	}
	if r := e.fake.Revoked(); !sameSet(r, "priya@example.org") {
		t.Fatalf("revoked = %v", r)
	}
	if _, ok := e.members()["priya@example.org"]; ok {
		t.Fatal("the removed email is still recorded")
	}
	if n := e.scalar(`SELECT count(*) FROM access_sync_revocations`); n != int64(0) {
		t.Fatalf("revocations left: %v", n)
	}
	if len(e.audits("access.removed")) != 1 || len(e.audits("access.revoked")) != 1 {
		t.Fatal("removal and revoke not audited")
	}
	e.fake.Reset()
	e.exec(`UPDATE users SET active=1 WHERE id='user-priya'`)
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if got := methods(e.fake.Calls()); got != "GET GET PUT GET" {
		t.Fatalf("turning back on sent %q: an add, never a revoke", got)
	}
	if !sameSet(e.fake.Emails(), "owner@example.org", "director@example.org", "priya@example.org", "ava@example.org", "riley@example.org") {
		t.Fatalf("group = %v", e.fake.Emails())
	}
}

func TestInviteEmailsGrantAccessAuditedAsInvitesAndExpire(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	exp := e.clock.Add(7 * 24 * time.Hour).UnixMilli()
	e.exec(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 SELECT 'inv-1','Sam Lee','100000000000000777','user-director','link','h1',?,'sam@example.org',?`, exp, e.clock.UnixMilli())
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if !sameSet(e.fake.Emails(), "owner@example.org", "director@example.org", "priya@example.org", "ava@example.org", "riley@example.org", "sam@example.org") {
		t.Fatalf("group = %v", e.fake.Emails())
	}
	a := e.audits("access.added")
	last := a[len(a)-1]
	for _, want := range []string{`"source":"invite"`, `"inviteId":"inv-1"`, `"invitedBy":"user-director"`, `"email":"sam@example.org"`} {
		if !strings.Contains(last, want) {
			t.Errorf("invite grant audit %s lacks %s", last, want)
		}
	}
	// It expires: the hourly pass removes it and ends the session.
	e.fake.Reset()
	e.clock = e.clock.Add(8 * 24 * time.Hour)
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if has(e.fake.Emails(), "sam@example.org") || len(e.fake.Emails()) != 5 {
		t.Fatalf("expired invite still in the group: %v", e.fake.Emails())
	}
	if !sameSet(e.fake.Revoked(), "sam@example.org") {
		t.Fatalf("revoked = %v", e.fake.Revoked())
	}
}

func TestHandRemovalIsLeftRemovedFlaggedAndRestoredOnlyOnRequest(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandRemove("priya@example.org")
	e.fake.Reset()
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if got := methods(e.fake.Calls()); got != "GET" {
		t.Fatalf("calls = %q: a hand removal must not be put back", got)
	}
	if e.members()["priya@example.org"] != StateMissing {
		t.Fatalf("members = %v", e.members())
	}
	if !e.alerts.has("access-sync-drift") || len(e.audits("access.drift")) == 0 {
		t.Fatal("hand removal not alerted and audited")
	}
	// Further passes leave it alone too.
	_ = e.pass()
	if has(e.fake.Emails(), "priya@example.org") {
		t.Fatal("re-added")
	}
	// Restore access (the API deletes the missing row): the next pass adds it.
	e.exec(`DELETE FROM access_sync_members WHERE email='priya@example.org' AND state='missing'`)
	e.fake.Reset()
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(e.fake.Emails(), ","), "priya@example.org") {
		t.Fatalf("not restored: %v", e.fake.Emails())
	}
}

func TestGroupChangedBehindOurBackHoldsRemovalsButNotAdditions(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandAdd(`{"email":{"email":"stranger@example.org"}}`)
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	e.setEmail("user-marcus", "marcus@example.org")
	_ = e.pass()
	g := e.fake.Emails()
	if !strings.Contains(strings.Join(g, ","), "marcus@example.org") {
		t.Fatalf("the addition didn't go through: %v", g)
	}
	if !strings.Contains(strings.Join(g, ","), "priya@example.org") || !strings.Contains(strings.Join(g, ","), "stranger@example.org") {
		t.Fatalf("a removal went through after drift, or the hand-added rule was touched: %v", g)
	}
	if h := e.heldGuards(); !sameSet(h, "G5") {
		t.Fatalf("held = %v", h)
	}
	if len(e.fake.Revoked()) != 0 {
		t.Fatal("revoked while held")
	}
	// The hold survives further passes until an owner approves the exact plan.
	_ = e.pass()
	if !sameSet(e.heldGuards(), "G5") {
		t.Fatal("the hold went away on its own")
	}
	e.approve()
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if g := strings.Join(e.fake.Emails(), ","); strings.Contains(g, "priya@example.org") || !strings.Contains(g, "stranger@example.org") {
		t.Fatalf("after approval: %v", g)
	}
	if e.state().DriftAt != nil || e.state().HeldPlan != nil {
		t.Fatal("approval didn't clear the drift hold")
	}
}

func TestBigChangesAreHeldUntilAnOwnerApprovesThatExactPlan(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	for _, id := range []string{"user-priya", "user-ava"} {
		e.exec(`UPDATE users SET active=0 WHERE id=?`, id)
	}
	_ = e.pass()
	if got := methods(e.fake.Calls()); got != "GET" {
		t.Fatalf("calls = %q: a held pass writes nothing", got)
	}
	if !sameSet(e.heldGuards(), "G3") || !e.alerts.has("access-sync-held") {
		t.Fatalf("held = %v, alerts %v", e.heldGuards(), e.alerts.keys())
	}
	// A stale approval (the plan changed since) does nothing.
	fp := HeldFingerprint(e.state().HeldPlan)
	e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
	e.exec(`UPDATE access_sync_state SET approved_fingerprint=?`, fp)
	_ = e.pass()
	if len(e.fake.Emails()) != 5 {
		t.Fatal("a stale approval let the changed plan through")
	}
	e.approve()
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if !sameSet(e.fake.Emails(), "owner@example.org", "director@example.org") {
		t.Fatalf("group = %v", e.fake.Emails())
	}
	if !sameSet(e.fake.Revoked(), "priya@example.org", "ava@example.org", "riley@example.org") {
		t.Fatalf("revoked = %v", e.fake.Revoked())
	}
}

func TestPausedMakesNoCloudflareCallAtAll(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`UPDATE access_sync_state SET paused=1, paused_reason='owner'`)
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	e.exec(`INSERT INTO access_sync_revocations(email,queued_at) VALUES('queued@example.org',0)`)
	_ = e.pass()
	e.svc.checkToken(context.Background())
	if c := e.fake.Calls(); len(c) != 0 {
		t.Fatalf("a paused sync called Cloudflare: %q", methods(c))
	}
}

func TestCloudflareFailuresBackOffAndCatchUp(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.Fail(accessfake.Failure{Op: "get", Status: 503})
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	if err := e.pass(); err == nil {
		t.Fatal("no error from a 503")
	}
	st := e.state()
	if st.Failures != 1 || st.FailingSince == nil || st.LastError == nil || !strings.Contains(*st.LastError, "HTTP 503") {
		t.Fatalf("state after a failure: %+v", st)
	}
	// Inside the backoff nothing is sent.
	e.fake.Reset()
	_ = e.pass()
	if len(e.fake.Calls()) != 0 {
		t.Fatal("retried inside the backoff")
	}
	e.later(61 * time.Second)
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if has(e.fake.Emails(), "priya@example.org") || e.state().Failures != 0 || e.state().FailingSince != nil {
		t.Fatalf("did not catch up: %v %+v", e.fake.Emails(), e.state())
	}

	// 429 waits for retry-after.
	e.fake.Fail(accessfake.Failure{Op: "get", Status: 429, RetryAfter: 600})
	e.exec(`UPDATE users SET active=1 WHERE id='user-priya'`)
	_ = e.pass()
	e.later(5 * time.Minute)
	e.fake.Reset()
	_ = e.pass()
	if len(e.fake.Calls()) != 0 {
		t.Fatal("retried before retry-after")
	}
	e.later(6 * time.Minute)
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}

	// Three failures in a row alert once and audit failing, then recovered.
	for i := 0; i < 3; i++ {
		e.fake.Fail(accessfake.Failure{Op: "get", Status: 502})
		e.exec(`UPDATE users SET title=? WHERE id='user-priya'`, i)
		e.exec(`UPDATE access_sync_state SET generation=generation+1`)
		_ = e.pass()
		e.later(2 * time.Hour)
	}
	if !e.alerts.has("access-sync-failing") || len(e.audits("access.failing")) != 1 {
		t.Fatalf("alerts %v, failing audits %d", e.alerts.keys(), len(e.audits("access.failing")))
	}
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if len(e.audits("access.recovered")) != 1 {
		t.Fatal("recovery not audited")
	}
}

func TestRejectedTokenAlertsAndRetriesHourly(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.Fail(accessfake.Failure{Op: "get", Status: 403})
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	_ = e.pass()
	if !e.alerts.has("access-token-rejected") || e.state().Paused {
		t.Fatalf("alerts %v paused %v", e.alerts.keys(), e.state().Paused)
	}
	e.later(30 * time.Minute)
	e.fake.Reset()
	_ = e.pass()
	if len(e.fake.Calls()) != 0 {
		t.Fatal("retried sooner than hourly")
	}
	e.later(31 * time.Minute)
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
}

func TestMissingGroupAndRejectedWritePause(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.Fail(accessfake.Failure{Op: "get", Status: 404})
	_ = e.pass()
	if st := e.state(); !st.Paused || st.PausedReason == nil || *st.PausedReason != "group_missing" || !e.alerts.has("access-group-missing") {
		t.Fatalf("state %+v alerts %v", st, e.alerts.keys())
	}
	e.exec(`UPDATE access_sync_state SET paused=0, paused_reason=NULL`)
	e.fake.Fail(accessfake.Failure{Op: "put", Status: 400})
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	_ = e.pass()
	if st := e.state(); !st.Paused || *st.PausedReason != "rejected_write" {
		t.Fatalf("a 400 on the write didn't pause: %+v", st)
	}
	if len(e.fake.Revoked()) != 0 {
		t.Fatal("revoked after a refused removal")
	}
}

func TestVerifyFailurePausesAndNeverWritesAgain(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.DropOnPut = "is_default" // a PUT that silently drops a field
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	_ = e.pass()
	if st := e.state(); !st.Paused || *st.PausedReason != "verify" {
		t.Fatalf("not paused after a surprising write: %+v", st)
	}
	if got := methods(e.fake.Calls()); got != "GET GET PUT GET" {
		t.Fatalf("calls = %q: one write, one verify read, nothing more", got)
	}
	if len(e.fake.Revoked()) != 0 || !e.alerts.has("access-sync-paused") {
		t.Fatal("revoked after an unverified removal, or no alert")
	}
	e.fake.Reset()
	_ = e.pass()
	if len(e.fake.Calls()) != 0 {
		t.Fatal("a paused sync called again")
	}
}

func TestAWriteThatLandedButTimedOutIsSettledByTheNextRead(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.Fail(accessfake.Failure{Op: "put", ApplyThenFail: true}) // applied, then the connection drops
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	if err := e.pass(); err == nil {
		t.Fatal("no error")
	}
	if e.members()["priya@example.org"] != StateRemoving {
		t.Fatalf("the intent wasn't kept: %v", e.members())
	}
	e.later(2 * time.Minute)
	e.fake.Reset()
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if got := methods(e.fake.Calls()); got != "GET REVOKE" {
		t.Fatalf("calls = %q: the landed write needs no second write, only its revoke", got)
	}
	if e.state().DriftAt != nil || e.state().HeldPlan != nil {
		t.Fatal("our own landed write was taken for a hand edit")
	}
}

func TestRevokeFailuresRetryWithBackoff(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.Fail(accessfake.Failure{Op: "revoke", Status: 502})
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	_ = e.pass()
	if n := e.scalar(`SELECT attempts FROM access_sync_revocations WHERE email='priya@example.org'`); n != int64(1) {
		t.Fatalf("attempts = %v", n)
	}
	e.later(2 * time.Minute)
	e.exec(`UPDATE access_sync_state SET generation=generation+1`)
	_ = e.pass()
	if !sameSet(e.fake.Revoked(), "priya@example.org") {
		t.Fatalf("revoked = %v", e.fake.Revoked())
	}
}

// A pass stopped at each step (as a crash would) recovers on the next run with a fresh
// worker: nothing is lost, nothing is written twice, the revoke still follows the removal.
func TestCrashAtEveryStepRecovers(t *testing.T) {
	for _, step := range []string{"start", "intents", "put", "verify", "recorded", "revoke"} {
		t.Run(step, func(t *testing.T) {
			e := newEnv(t)
			e.started(five)
			e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
			e.setEmail("user-marcus", "marcus@example.org")
			crash := errors.New("crash")
			e.svc.hook = func(s string) error {
				if s == step {
					return crash
				}
				return nil
			}
			_ = e.svc.RunPass(context.Background())
			e.svc = e.service() // restart
			e.later(2 * time.Hour)
			if err := e.pass(); err != nil {
				t.Fatal(err)
			}
			g := strings.Join(e.fake.Emails(), ",")
			if strings.Contains(g, "priya@example.org") || !strings.Contains(g, "marcus@example.org") {
				t.Fatalf("group = %s", g)
			}
			if m := e.members(); m["marcus@example.org"] != StateAdded || m["priya@example.org"] != "" {
				t.Fatalf("members = %v", m)
			}
			if r := e.fake.Revoked(); !sameSet(r, "priya@example.org") && !(step == "revoke" && sameSet(r, "priya@example.org", "priya@example.org")) {
				t.Fatalf("revoked = %v", r)
			}
			if e.state().DriftAt != nil || e.state().Paused {
				t.Fatalf("recovery left drift or a pause: %+v", e.state())
			}
			// Every revoke came after the write that removed the email.
			calls := e.fake.Calls()
			lastPut := -1
			for i, c := range calls {
				if c.Method == "PUT" && !strings.Contains(string(c.Body), "priya@example.org") {
					lastPut = i
					break
				}
			}
			for i, c := range calls {
				if strings.HasSuffix(c.Path, "/revoke_user") && (lastPut < 0 || i < lastPut) {
					t.Fatalf("revoke at call %d before the removal at %d", i, lastPut)
				}
			}
		})
	}
}

// The token never leaves the Authorization header: not in a log line, an error, an audit
// row, the database file (which is what backups copy) or an alert. Emails stay out of logs.
func TestTokenAndEmailsStayOutOfLogsErrorsAuditAndTheDatabase(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	for _, x := range []accessfake.Failure{{Op: "get", Status: 503}, {Op: "put", Status: 0}, {Op: "revoke", Status: 403}} {
		e.fake.Fail(x)
	}
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	var errs []string
	for i := 0; i < 4; i++ {
		if err := e.pass(); err != nil {
			errs = append(errs, err.Error())
		}
		e.later(2 * time.Hour)
	}
	e.svc.checkToken(context.Background())
	if _, err := (&Client{token: e.token, accountID: testAccount, groupID: testGroup, BaseURL: "http://127.0.0.1:1"}).GetGroup(context.Background()); err != nil {
		errs = append(errs, err.Error())
	}
	e.db.Close()
	dbBytes, _ := os.ReadFile(e.db.Path)
	wal, _ := os.ReadFile(e.db.Path + "-wal")
	logs := e.logs.String()
	everywhere := map[string]string{"logs": logs, "errors": strings.Join(errs, "\n"), "database": string(dbBytes) + string(wal), "alerts": strings.Join(e.alerts.list, "\n")}
	for where, text := range everywhere {
		if strings.Contains(text, e.token) {
			t.Errorf("the token is in the %s", where)
		}
	}
	for _, email := range []string{"priya@example.org", "owner@example.org", "example.org"} {
		if strings.Contains(logs, email) || strings.Contains(strings.Join(e.alerts.list, "\n"), email) {
			t.Errorf("an email (%s) is in the logs or alerts", email)
		}
	}
	if len(errs) == 0 || logs == "" {
		t.Fatal("the test produced no errors or logs to check")
	}
	for _, c := range e.fake.Calls() {
		if c.Auth != "Bearer "+e.token || strings.Contains(string(c.Body), e.token) {
			t.Fatal("the token went somewhere other than the Authorization header")
		}
	}
}

// Someone taken out of the group by hand and then turned off is removed like anyone else, but
// doesn't count toward the 24-hour hold. An add that never landed has nothing to finish.
func TestFinishRemovalsMadeByHand(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	// Recorded "added" until the pass that finds both changes.
	e.fake.HandRemove("priya@example.org")
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	// Marked "missing" by a pass first, then turned off.
	e.fake.HandRemove("ava@example.org")
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if e.members()["ava@example.org"] != StateMissing {
		t.Fatalf("members = %v", e.members())
	}
	e.exec(`INSERT INTO access_sync_members(email,state,changed_at) VALUES('never@example.org','adding',0)`)
	e.exec(`UPDATE users SET active=0 WHERE id='user-ava'`)
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	if got := e.fake.Revoked(); !sameSet(got, "priya@example.org", "ava@example.org") {
		t.Fatalf("revoked = %v", got)
	}
	if got := e.audits("access.removed"); len(got) != 2 || strings.Contains(got[0]+got[1], `"account"`) {
		t.Fatalf("access.removed audits = %v", got)
	}
	if m := e.members(); len(m) != 3 {
		t.Fatalf("members = %v", m)
	}
}

// After a verified write the changes it made are no longer "next".
func TestThePlanAfterAWriteLeavesOutWhatWasWritten(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandAdd(`{"email":{"email":"stranger@example.org"}}`)
	e.setEmail("user-marcus", "marcus@example.org")
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	p, _ := e.svc.LastPlan()
	if p.Adds == nil || p.Removes == nil || len(p.Adds)+len(p.Removes) != 0 {
		t.Fatalf("still next: adds %v, removes %v", p.Adds, p.Removes)
	}
	if !sameSet(p.Unrecorded, "stranger@example.org") {
		t.Fatalf("unrecorded = %v", p.Unrecorded)
	}
	// A write that fails leaves them listed.
	e.fake.Fail(accessfake.Failure{Op: "put", Status: 503})
	e.setEmail("user-marcus", "marcus.new@example.org")
	_ = e.pass()
	if p, _ := e.svc.LastPlan(); len(p.Adds) != 1 {
		t.Fatalf("adds after a failed write = %v", p.Adds)
	}
}

// The worker wakes for a queued revoke's own retry time, with nothing else to wake it.
func TestTheWorkerRetriesARevokeAtItsOwnTime(t *testing.T) {
	// The worker's clock runs behind until the revoke has failed, so its one-minute backoff ends a
	// second later, or while that run is still busy.
	for _, late := range []time.Duration{59 * time.Second, time.Minute} {
		t.Run(late.String(), func(t *testing.T) {
			e := newEnv(t)
			e.started(five)
			var behind atomic.Int64
			behind.Store(int64(late))
			e.svc.Now = func() time.Time { return time.Now().Add(-time.Duration(behind.Load())) }
			e.svc.hook = func(step string) error {
				if step == "revoke" {
					behind.Store(0)
				}
				return nil
			}
			e.fake.Fail(accessfake.Failure{Op: "revoke", Status: 502})
			e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go e.svc.Run(ctx)
			for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
				if sameSet(e.fake.Revoked(), "priya@example.org") {
					return
				}
			}
			t.Fatalf("not retried; revoked = %v, attempts = %v", e.fake.Revoked(), e.scalar(`SELECT attempts FROM access_sync_revocations`))
		})
	}
}

// Pause pressed during a pass: nothing more is sent, but a write already made is read back.
func TestPauseStopsAPassThatIsRunning(t *testing.T) {
	for _, c := range []struct{ at, calls, after string }{
		{"intents", "GET GET", "GET GET PUT GET REVOKE REVOKE"},
		{"put", "GET GET PUT GET", "GET REVOKE REVOKE"},
		{"revoke", "GET GET PUT GET REVOKE", "GET REVOKE"},
	} {
		t.Run(c.at, func(t *testing.T) {
			e := newEnv(t)
			e.started(five)
			e.exec(`INSERT INTO access_sync_revocations(email,queued_at) VALUES('queued@example.org',0)`)
			e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
			e.svc.hook = func(step string) error {
				if step == c.at {
					e.exec(`UPDATE access_sync_state SET paused=1, paused_reason='owner'`)
				}
				return nil
			}
			if err := e.pass(); err != nil {
				t.Fatal(err)
			}
			if got := methods(e.fake.Calls()); got != c.calls {
				t.Fatalf("calls = %q, want %q", got, c.calls)
			}
			e.svc.hook = nil
			e.fake.Reset()
			e.exec(`UPDATE access_sync_state SET paused=0, paused_reason=NULL`)
			if err := e.pass(); err != nil {
				t.Fatal(err)
			}
			if got := methods(e.fake.Calls()); got != c.after || has(e.fake.Emails(), "priya@example.org") {
				t.Fatalf("after the resume: calls = %q, want %q; group %v", got, c.after, e.fake.Emails())
			}
		})
	}
}

// An approval covers its exact plan until the write is verified: a failed write is retried
// without asking again, and nothing else is.
func TestAnApprovalLastsUntilItsWriteIsVerified(t *testing.T) {
	held := func(t *testing.T) *env {
		e := newEnv(t)
		e.started(five)
		e.exec(`UPDATE users SET active=0 WHERE id IN ('user-priya','user-ava')`)
		_ = e.pass()
		e.approve()
		return e
	}
	spent := func(t *testing.T, e *env) {
		t.Helper()
		if st := e.state(); st.ApprovedFingerprint != nil {
			t.Fatal("the approval was kept")
		}
	}
	for _, op := range []accessfake.Failure{{Op: "put", Status: 503}, {Op: "put", ApplyThenFail: true}} {
		t.Run("the same plan", func(t *testing.T) {
			e := held(t)
			e.fake.Fail(op)
			if err := e.pass(); err == nil {
				t.Fatal("no error")
			}
			e.later(2 * time.Minute)
			if err := e.pass(); err != nil {
				t.Fatal(err)
			}
			if g := e.fake.Emails(); len(g) != 3 || e.state().HeldPlan != nil {
				t.Fatalf("group %v, held %v", g, e.heldGuards())
			}
			spent(t, e)
			if a := e.audits("access.approval_expired"); len(a) != 0 {
				t.Fatalf("a used approval was audited as expired: %v", a)
			}
		})
	}
	t.Run("another plan", func(t *testing.T) {
		e := held(t)
		e.fake.Fail(accessfake.Failure{Op: "put", Status: 503})
		_ = e.pass()
		e.exec(`UPDATE users SET active=0 WHERE id='user-riley'`)
		e.later(2 * time.Minute)
		_ = e.pass()
		if len(e.fake.Emails()) != 5 || !has(e.heldGuards(), "G3") {
			t.Fatalf("group %v, held %v", e.fake.Emails(), e.heldGuards())
		}
		spent(t, e)
		// Back to the plan that was approved: it needs a new approval.
		e.exec(`UPDATE users SET active=1 WHERE id='user-riley'`)
		_ = e.pass()
		if len(e.fake.Emails()) != 5 || !has(e.heldGuards(), "G3") {
			t.Fatalf("group %v, held %v", e.fake.Emails(), e.heldGuards())
		}
	})
	t.Run("starting", func(t *testing.T) {
		e := newEnv(t)
		e.setEmail("user-leadership", "owner@example.org")
		for i := range HoldAdditions + 1 {
			e.exec(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 VALUES(?,'New',?,'user-director','link',?,?,?,?)`, "inv-"+strconv.Itoa(i), "10000000000000090"+strconv.Itoa(i), "hash-"+strconv.Itoa(i), e.clock.Add(24*time.Hour).UnixMilli(), "new"+strconv.Itoa(i)+"@example.org", e.clock.UnixMilli())
		}
		_ = e.pass()
		e.approve()
		e.fake.Fail(accessfake.Failure{Op: "put", Status: 503})
		_ = e.pass()
		e.later(2 * time.Minute)
		if err := e.pass(); err != nil {
			t.Fatal(err)
		}
		if n := len(e.fake.Emails()); n != HoldAdditions+2 || e.state().HeldPlan != nil {
			t.Fatalf("%d emails in the group, held %v", n, e.heldGuards())
		}
		spent(t, e)
	})
}

// An approved batch of a group invite is recorded as approved, also when the write landed without an
// answer and the next read confirms it, so it doesn't count toward the next batch.
func TestApprovedGroupAdditionsDoNotCountTowardTheNext(t *testing.T) {
	for _, op := range []accessfake.Failure{{}, {Op: "put", Status: 503}, {Op: "put", ApplyThenFail: true}} {
		e := newEnv(t)
		e.started(five)
		e.exec(`INSERT INTO invite_groups(id,created_by,token_hash,sealed_token,expires_at,created_at) VALUES('g1','user-director','hash','sealed',?,?)`, e.clock.Add(48*time.Hour).UnixMilli(), e.clock.UnixMilli())
		wait := func(prefix string, n int) {
			for i := range n {
				id := prefix + strconv.Itoa(i)
				e.exec(`INSERT INTO invite_group_people(id,group_id,name,email,created_at) VALUES(?,'g1','New',?,?)`, id, id+"@example.org", e.clock.UnixMilli())
			}
			_ = e.pass()
		}
		wait("first", HoldAdditions+1)
		if len(e.fake.Emails()) != 5 {
			t.Fatalf("%+v: a batch over the limit wasn't held: %v", op, e.fake.Emails())
		}
		e.approve()
		if op.Op != "" {
			e.fake.Fail(op)
			if e.pass() == nil {
				t.Fatalf("%+v: no error", op)
			}
			e.later(2 * time.Minute)
		}
		if err := e.pass(); err != nil {
			t.Fatal(err)
		}
		wait("next", HoldAdditions)
		if n := len(e.fake.Emails()); n != 5+2*HoldAdditions+1 {
			t.Errorf("%+v: %d emails after the next batch, held %v", op, n, e.heldGuards())
		}
		wait("last", 1)
		if h := ParseHeld(e.state().HeldPlan); h == nil || h.Holds[0].Scope != "group_adds" {
			t.Errorf("%+v: one more than ten nobody approved wasn't held", op)
		}
	}
}

// A group invite's people whose write landed without an answer are counted as they were added, also
// when they joined, or the group was turned off, before the next read, and before that read is recorded.
func TestGroupAdditionsOfALostAnswerAreCounted(t *testing.T) {
	join := func(e *env) {
		for i := range HoldAdditions + 1 {
			n := strconv.Itoa(i)
			e.exec(`UPDATE invite_group_people SET joined_at=1, name=NULL, email=NULL WHERE id=?`, "first"+n)
			e.exec(`INSERT INTO users(id,discord_id,name,access_email,school_email) SELECT 'new-'||?1,'9000000000000000'||?1,'New','first'||?1||'@example.org','first'||?1||'@example.org' WHERE EXISTS (SELECT 1 FROM invite_group_people WHERE id='first'||?1)`, n)
		}
	}
	turnOff := func(e *env) {
		e.exec(`DELETE FROM invite_group_people WHERE group_id='g1'`)
		e.exec(`UPDATE invite_groups SET ended_at=1, end_reason='turned_off', sealed_token=NULL WHERE id='g1'`)
	}
	for _, c := range []struct {
		name     string
		approved bool
		between  func(e *env)
		read     bool // a pass reads the group before the next batch
	}{
		{"joined", false, join, true},
		{"turned off", false, turnOff, true},
		{"nothing else", false, func(*env) {}, true},
		{"joined, the next batch first", false, join, false},
		{"turned off, the next batch first", false, turnOff, false},
		{"approved, then joined", true, join, true},
		{"approved, then turned off", true, turnOff, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.started(five)
			group := func(id, prefix string, n int) {
				e.exec(`INSERT INTO invite_groups(id,created_by,token_hash,sealed_token,expires_at,created_at) VALUES(?,'user-director',?,'sealed',?,?)`, id, id, e.clock.Add(48*time.Hour).UnixMilli(), e.clock.UnixMilli())
				for i := range n {
					p := prefix + strconv.Itoa(i)
					e.exec(`INSERT INTO invite_group_people(id,group_id,name,email,created_at) VALUES(?,?,'New',?,?)`, p, id, p+"@example.org", e.clock.UnixMilli())
				}
			}
			n := HoldAdditions
			if c.approved {
				n++
			}
			group("g1", "first", n)
			if c.approved {
				_ = e.pass()
				e.approve()
			}
			e.fake.Fail(accessfake.Failure{Op: "put", ApplyThenFail: true})
			if e.pass() == nil || len(e.fake.Emails()) != 5+n {
				t.Fatalf("setup: the write should land without an answer: %v", e.fake.Emails())
			}
			e.later(2 * time.Minute)
			c.between(e)
			if c.read {
				_ = e.pass()
			}
			group("g2", "next", HoldAdditions)
			_ = e.pass()
			_ = e.pass()
			if in := has(e.fake.Emails(), "next0@example.org"); in != c.approved {
				t.Errorf("the next ten are in: %v, held %v", in, e.heldGuards())
			}
			if got := e.scalar(`SELECT count(*) FROM audit_log WHERE action='access.added' AND json_extract(after_json,'$.groupId')='g1'`); got != int64(n) {
				t.Errorf("%v additions of the first group in the audit log, want %d", got, n)
			}
			if got := e.scalar(`SELECT count(*) FROM audit_log WHERE action='access.added' AND json_extract(after_json,'$.groupId')='g1' AND json_extract(after_json,'$.approved')=1`); (got != int64(0)) != c.approved {
				t.Errorf("%v of them recorded as approved", got)
			}
			if got := e.scalar(`SELECT count(*) FROM audit_log WHERE instr(coalesce(entity_id,'')||coalesce(before_json,'')||coalesce(after_json,''),'@example.org')>0 AND action='access.added' AND json_extract(after_json,'$.groupId') IS NOT NULL`); got != int64(0) {
				t.Errorf("%v entries about the group's people have an email", got)
			}
		})
	}
}

// An approval given while a pass replaces the plan it names is never left for a later pass.
func TestAnApprovalGivenDuringAPassIsNotKeptForAnotherPlan(t *testing.T) {
	during := func(e *env, change string) {
		e.exec(change)
		e.svc.hook = func(step string) error {
			if step == "start" {
				e.svc.hook = nil
				e.approve()
			}
			return nil
		}
		_ = e.pass()
		e.later(2 * time.Minute)
	}
	t.Run("approved while another plan's write fails", func(t *testing.T) {
		e := newEnv(t)
		e.started(five)
		e.exec(`UPDATE users SET active=0 WHERE id IN ('user-priya','user-ava')`)
		_ = e.pass()
		e.fake.Fail(accessfake.Failure{Op: "put", Status: 503})
		during(e, `UPDATE users SET active=1 WHERE id='user-ava'`)
		if st := e.state(); st.PendingFingerprint == nil || st.HeldPlan != nil {
			t.Fatalf("setup: %+v", st)
		}
		e.exec(`UPDATE users SET active=0 WHERE id='user-ava'`)
		_ = e.pass()
		if len(e.fake.Emails()) != 5 || !has(e.heldGuards(), "G3") {
			t.Fatalf("group %v, held %v", e.fake.Emails(), e.heldGuards())
		}
	})
	t.Run("approved while nothing is left to write", func(t *testing.T) {
		e := newEnv(t)
		e.started(five)
		e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
		_ = e.pass()
		// The addition is written, and fails; the removal waits.
		e.setEmail("user-marcus", "marcus@example.org")
		e.exec(`UPDATE users SET active=0 WHERE id='user-ava'`)
		e.fake.Fail(accessfake.Failure{Op: "put", Status: 503})
		_ = e.pass()
		e.later(2 * time.Minute)
		during(e, `UPDATE users SET active=CASE id WHEN 'user-ava' THEN 1 ELSE 0 END WHERE id IN ('user-ava','user-marcus')`)
		if st := e.state(); st.PendingFingerprint == nil || st.HeldPlan != nil {
			t.Fatalf("setup: %+v", st)
		}
		e.exec(`UPDATE users SET active=CASE id WHEN 'user-ava' THEN 0 ELSE 1 END WHERE id IN ('user-ava','user-marcus')`)
		_ = e.pass()
		if !has(e.fake.Emails(), "ava@example.org") || !has(e.heldGuards(), "G3") {
			t.Fatalf("group %v, held %v", e.fake.Emails(), e.heldGuards())
		}
	})
}

// While only account removals wait, an addition and an invite's removal are not "Held for review".
func TestChipsSayHeldOnlyForWhatTheHoldStops(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.exec(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 VALUES('inv-1','Sam','100000000000000777','user-director','link','h1',?,'sam@example.org',?)`, e.clock.Add(24*time.Hour).UnixMilli(), e.clock.UnixMilli())
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	if err := e.pass(); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET active=0 WHERE id='user-ava'`) // the second in 24 hours: held
	e.exec(`DELETE FROM invites WHERE id='inv-1'`)
	e.setEmail("user-marcus", "marcus@example.org")
	e.fake.Fail(accessfake.Failure{Op: "put", Status: 503})
	_ = e.pass()
	if !sameSet(e.heldGuards(), "G3") {
		t.Fatalf("setup: held = %v", e.heldGuards())
	}
	x, err := Index(context.Background(), e.db.Read(), e.svc, e.clock)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		email  string
		wanted bool
		want   string
	}{{"ava@example.org", false, PersonHeld}, {"marcus@example.org", true, PersonWaiting}, {"sam@example.org", false, PersonWaiting}} {
		if got := x.For(&c.email, c.wanted).State; got != c.want {
			t.Errorf("%s: %s, want %s", c.email, got, c.want)
		}
	}
}

// "I have checked it" takes the group as that person saw it for the dashboard's baseline.
func TestDriftChecked(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	drift := func() bool {
		st := e.state()
		return Summarize(true, st, testGroup, nil, "", e.clock).State == SummaryDrift
	}
	allow := func(*store.Queries) (string, error) { return "user-leadership", nil }
	check := func(fp string) error { return e.svc.DriftChecked(context.Background(), fp, allow) }
	seen := func() string { p, _ := e.svc.LastPlan(); return p.GroupFingerprint }

	if err := check(seen()); err == nil {
		t.Fatal("nothing to check, yet accepted")
	}
	e.fake.HandAdd(`{"email":{"email":"stranger@example.org"}}`)
	e.setEmail("user-marcus", "marcus@example.org") // the pass that finds the edit also writes
	if _ = e.pass(); !drift() {
		t.Fatal("setup: no drift")
	}
	before := seen()
	e.fake.HandRemove("stranger@example.org")
	_ = e.pass()
	if err := check(before); err == nil || !drift() {
		t.Fatalf("accepted a group that has changed since: %v", err)
	}
	denied := errors.New("denied")
	if err := e.svc.DriftChecked(context.Background(), seen(), func(*store.Queries) (string, error) { return "", denied }); !errors.Is(err, denied) || !drift() {
		t.Fatalf("not authorized, yet: %v", err)
	}
	if err := check(seen()); err != nil {
		t.Fatal(err)
	}
	if _ = e.pass(); drift() || len(e.audits("access.drift_checked")) != 1 {
		t.Fatalf("still drift, or not audited: %+v", e.state())
	}
	// A removal goes through again, and a later hand edit warns again.
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	if _ = e.pass(); has(e.fake.Emails(), "priya@example.org") {
		t.Fatalf("group = %v, held %v", e.fake.Emails(), e.heldGuards())
	}
	e.fake.HandAdd(`{"email":{"email":"other@example.org"}}`)
	if _ = e.pass(); !drift() {
		t.Fatal("a later hand edit raised nothing")
	}
	// Removals held for the edit wait for Approve, not for this.
	e.later(25 * time.Hour)
	e.exec(`UPDATE users SET active=0 WHERE id='user-ava'`)
	_ = e.pass()
	if err := check(seen()); err == nil || !sameSet(e.heldGuards(), "G5") {
		t.Fatalf("accepted with removals held: %v", e.heldGuards())
	}
}
