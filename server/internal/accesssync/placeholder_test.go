package accesssync

import (
	"context"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/accesssync/accessfake"
	"officerdashboard/internal/store"
)

// The group `dashboard setup` made, holding only the placeholder, three pending invites, and a
// sync token that may not end sessions (403 on revoke_user).

const placeholderGroup = `{"id":"` + testGroup + `","name":"Officer Dashboard sign-in emails","include":[{"email":{"email":"` + SetupPlaceholderEmail + `"}}],"exclude":[],"require":[],"is_default":false,"created_at":"2026-11-01T00:00:00Z","updated_at":"2026-11-01T00:00:00Z"}`

func placeholderEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.fake.SetGroup(placeholderGroup)
	e.started(five)
	e.group(append([]string{SetupPlaceholderEmail}, values(five)...)...)
	return e
}

func values(m map[string]string) []string {
	out := []string{}
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// Proves the write path with the fake: invite emails reach a group that holds the placeholder,
// a refused revoke in the same pass changes nothing about the write, and the placeholder stays.
func TestInviteEmailsReachAGroupHoldingOnlyThePlaceholderWhileRevokeIsRefused(t *testing.T) {
	e := placeholderEnv(t)
	e.fake.Fail(accessfake.Failure{Op: "revoke", Status: 403, Times: 5})
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`) // queues a revoke the token can't send
	exp := e.clock.Add(7 * 24 * time.Hour)
	e.invite("inv-1", "100000000000000901", "invitee1@example.org", exp)
	e.invite("inv-2", "100000000000000902", "invitee2@example.org", exp)
	e.invite("inv-3", "100000000000000903", "invitee3@example.org", exp)
	e.mustPass()

	want := []string{SetupPlaceholderEmail, "owner@example.org", "director@example.org", "ava@example.org", "riley@example.org",
		"invitee1@example.org", "invitee2@example.org", "invitee3@example.org"}
	e.group(want...)
	for _, m := range []string{"invitee1@example.org", "invitee2@example.org", "invitee3@example.org"} {
		if e.members()[m] != StateAdded {
			t.Fatalf("members = %v: %s not recorded as added", e.members(), m)
		}
	}
	if st := e.state(); st.Failures != 0 || st.LastError != nil || st.Paused {
		t.Fatalf("a refused revoke made the pass fail: %+v", st)
	}
	// The next pass reads the same group and has nothing to do.
	e.fake.Reset()
	e.mustPass()
	if p, _ := e.svc.LastPlan(); len(p.Adds)+len(p.Removes)+len(p.Missing) != 0 {
		t.Fatalf("next pass = %+v", p)
	}
	e.group(want...)
}

// The placeholder is not a person and the sync never removes it (plan.go), so the take-over list
// must not offer it, let alone mark it "Would be removed at the next pass".
func TestTakeOverNeverOffersTheSetupPlaceholder(t *testing.T) {
	e := placeholderEnv(t)
	e.mustPass()
	l := e.takeOverList()
	if c := e.candidate(l, SetupPlaceholderEmail); c != nil {
		t.Fatalf("the placeholder is a take-over candidate: %+v", *c)
	}
	if len(l.Candidates) != 0 {
		t.Fatalf("candidates = %+v", l.Candidates)
	}
	if _, err := e.svc.PreviewTakeOver(context.Background(), []string{SetupPlaceholderEmail}, l.Fingerprint); code(err) != "placeholder" {
		t.Fatalf("previewing the placeholder: %v", err)
	}
}

// The preview's holds list is always a list (the web contract refuses null), even when what made
// it "held" has no hold of its own.
func TestTakeOverPreviewHoldsIsNeverNil(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.handAdded("stranger@example.org")
	p, err := e.preview("stranger@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if p.Holds == nil {
		t.Fatal("holds is nil")
	}
	// The shape that sent "holds": null: a "removed" candidate the plan has no removal for (the
	// placeholder, which Build skips), with no guard holding anything.
	g, err := ParseGroup([]byte(placeholderGroup))
	if err != nil {
		t.Fatal(err)
	}
	gid := testGroup
	v := &takeOverView{byEmail: map[string]TakeOverCandidate{SetupPlaceholderEmail: {Email: SetupPlaceholderEmail, Match: MatchNobody, Outcome: OutcomeRemoved}},
		in: &Input{Wanted: map[string]Person{}, Members: map[string]store.AccessMember{}, Group: g, GroupID: testGroup,
			State: store.AccessSyncState{GroupID: &gid}, ActiveOwners: 1, ActiveUsers: 1}}
	if got := v.preview([]string{SetupPlaceholderEmail}); got.Holds == nil {
		t.Fatalf("preview = %+v", got)
	}
}

// A 403 on revoke_user is expected (the sync token is Groups Edit only): it leaves no standing
// warning, no alert and no state, only an info log line and the audit row.
func TestRevokeRefusedIsExpectedAndRaisesNoNotice(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.Fail(accessfake.Failure{Op: "revoke", Status: 403})
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	e.mustPass()
	if has(e.fake.Emails(), "priya@example.org") {
		t.Fatal("not removed")
	}
	if e.alerts.has("access-revoke-refused") {
		t.Fatalf("alerts = %v", e.alerts.keys())
	}
	if n := e.scalar(`SELECT count(*) FROM access_sync_revocations`); n != int64(0) {
		t.Fatal("a refused revoke is retried")
	}
	if n := e.scalar(`SELECT count(*) FROM access_sync_state WHERE revoke_refused_at IS NOT NULL`); n != int64(0) {
		t.Fatal("a refused revoke was recorded as a standing notice")
	}
	if len(e.audits("access.revoke_skipped")) != 1 {
		t.Fatal("the skipped revoke isn't audited")
	}
	if !strings.Contains(e.logs.String(), "level=INFO") || !strings.Contains(e.logs.String(), "revoke_user") {
		t.Fatalf("no info line: %s", e.logs.String())
	}
	if strings.Count(methods(e.fake.Calls()), "REVOKE") != 1 {
		t.Fatalf("calls = %q", methods(e.fake.Calls()))
	}
}

// Dropping the revoke notice hides nothing about the writes that matter: a refused add still
// fails the pass, counts, and alerts.
func TestGroupWriteFailuresStillSurfaceAfterARefusedRevoke(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.Fail(accessfake.Failure{Op: "revoke", Status: 403})
	e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
	e.mustPass()
	e.later(25 * time.Hour)
	e.fake.Fail(accessfake.Failure{Op: "put", Status: 403})
	e.setEmail("user-marcus", "marcus@example.org")
	if err := e.pass(); err == nil {
		t.Fatal("a refused group write passed")
	}
	st := e.state()
	if st.Failures != 1 || st.LastError == nil || !strings.Contains(*st.LastError, "group write: HTTP 403") {
		t.Fatalf("state = %+v", st)
	}
	if !e.alerts.has("access-token-rejected") {
		t.Fatalf("alerts = %v", e.alerts.keys())
	}
	if has(e.fake.Emails(), "marcus@example.org") {
		t.Fatal("added anyway")
	}
}
