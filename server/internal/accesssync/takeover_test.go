package accesssync

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/store"
)

// asOwner authorizes a take-over or release as the seeded owner, inside the write.
func asOwner(*store.Queries) (string, error) { return "user-leadership", nil }

func (e *env) takeOverList() *TakeOverList {
	e.t.Helper()
	l, err := e.svc.TakeOverList(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return l
}

func (e *env) candidate(l *TakeOverList, email string) *TakeOverCandidate {
	for i := range l.Candidates {
		if l.Candidates[i].Email == email {
			return &l.Candidates[i]
		}
	}
	return nil
}

// takeOver previews, then takes over with the phrase the preview asked for.
func (e *env) takeOver(emails ...string) (*TakeOverPreview, error) {
	e.t.Helper()
	l := e.takeOverList()
	p, err := e.svc.PreviewTakeOver(context.Background(), emails, l.Fingerprint)
	if err != nil {
		return nil, err
	}
	return e.svc.TakeOver(context.Background(), TakeOverRequest{Emails: emails, Fingerprint: l.Fingerprint, PreviewFingerprint: p.PreviewFingerprint, Confirm: p.ConfirmPhrase}, asOwner)
}

func code(err error) string {
	var te *TakeOverError
	if errors.As(err, &te) {
		return te.Code
	}
	if err != nil {
		return "other: " + err.Error()
	}
	return ""
}

// restoredAndTurnedOff is the #132 review's sequence: started, a backup, Marcus added, the
// database restored from the backup (as the updater's rollback does), his email typed again,
// then Marcus turned off. His email is in the group and the dashboard has no record of it.
func restoredAndTurnedOff(t *testing.T) *env {
	t.Helper()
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
	e.setEmail("user-marcus", "marcus@example.org")
	_ = e.pass()
	e.later(time.Hour)
	e.exec(`UPDATE users SET active=0 WHERE id='user-marcus'`)
	_ = e.pass()
	if !has(e.fake.Emails(), "marcus@example.org") {
		t.Fatal("setup: the dashboard removed an email it never recorded (G1)")
	}
	return e
}

// The restore-then-turn-off sequence ends with Marcus removed, and his session ended, only after
// an owner took his email over and then approved the held removal; never before.
func TestRestoreThenTurnOffEndsWithTheEmailRemovedAfterTakeOverAndApproval(t *testing.T) {
	e := restoredAndTurnedOff(t)
	email := "marcus@example.org"
	l := e.takeOverList()
	c := e.candidate(l, email)
	if !l.Allowed || c == nil || c.Match != MatchTurnedOff || c.Outcome != OutcomeRemoved || c.Name == "" {
		t.Fatalf("list = %+v, candidate %+v", l, c)
	}

	e.fake.Reset()
	p, err := e.takeOver(email)
	if err != nil {
		t.Fatal(err)
	}
	// Spelled out before confirming: one removal, held for approval (the group changed behind the
	// dashboard's back when the database was restored).
	if len(p.Removed) != 1 || p.Removed[0].Email != email || !p.Held || len(p.Stays)+len(p.Kept) != 0 {
		t.Fatalf("preview = %+v", p)
	}
	if calls := e.fake.Calls(); len(calls) != 0 {
		t.Fatalf("the take-over called Cloudflare: %s", methods(calls))
	}
	if !has(e.fake.Emails(), email) {
		t.Fatal("removed by the take-over itself")
	}
	if e.members()[email] != StateAdded {
		t.Fatalf("not recorded: %v", e.members())
	}
	// Held: the worker is asked for a pass at once, so the held plan shows for approval.
	if len(e.svc.kick) != 1 {
		t.Fatal("a held take-over didn't ask for a pass")
	}

	// The next pass holds the removal: still in the group, nothing ended.
	_ = e.pass()
	if !has(e.fake.Emails(), email) || len(e.fake.Revoked()) != 0 {
		t.Fatalf("removed before approval: group %v revoked %v", e.fake.Emails(), e.fake.Revoked())
	}
	if !has(e.heldGuards(), "G5") {
		t.Fatalf("held = %v", e.heldGuards())
	}
	var h HeldPlan
	_ = jsonUnmarshal([]byte(*e.state().HeldPlan), &h)
	if len(h.Plan.Removes) != 1 || h.Plan.Removes[0].Email != email || !h.Plan.Removes[0].TakenOver || !h.Plan.Removes[0].Account {
		t.Fatalf("held removes = %+v", h.Plan.Removes)
	}

	// An owner approves: the next pass removes it and ends the session.
	e.approve()
	_ = e.pass()
	if has(e.fake.Emails(), email) || !has(e.fake.Revoked(), email) {
		t.Fatalf("after approval: group %v revoked %v", e.fake.Emails(), e.fake.Revoked())
	}
	removed := e.audits("access.removed")
	if last := removed[len(removed)-1]; !strings.Contains(last, `"takenOver":true`) || !strings.Contains(last, `"account":true`) || strings.Contains(last, "quickRemoval") {
		t.Fatalf("removal audit = %s", last)
	}
}
