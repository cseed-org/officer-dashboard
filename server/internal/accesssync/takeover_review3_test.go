package accesssync

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Review 3 of #135, R3-1, pinned as the guard behaves (unchanged): G3's 24-hour hold is worked out
// afresh at each pass, so a held take-over goes as soon as fewer removals fall within the last 24
// hours: here 4 hours after the most recent earlier removal, not 24. The hold's reason, the alert
// and the dialog now say so.
func TestATwentyFourHourHoldLiftsWhenEarlierRemovalsAgeOut(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	for i := 1; i <= 16; i++ { // 21 emails, so only "over 3 within 24 hours" binds, not the quarter
		e.exec(`INSERT INTO users(id,discord_id,name,role,active,access_email,created_at,updated_at) VALUES(?,?,?,'officer',1,?,0,0)`,
			fmt.Sprintf("user-u%d", i), fmt.Sprintf("1000000000000009%02d", i), fmt.Sprintf("U%d", i), fmt.Sprintf("u%d@example.org", i))
	}
	_ = e.pass() // 16 additions: held (G3, over 10)
	e.approve()
	if err := e.pass(); err != nil || len(e.fake.Emails()) != 21 {
		t.Fatalf("setup: %v %v", err, e.fake.Emails())
	}
	e.later(time.Hour)
	t0 := e.clock
	for i, at := range []time.Duration{0, 10 * time.Hour, 20 * time.Hour} {
		e.clock = t0.Add(at)
		e.exec(`UPDATE users SET active=0 WHERE id=?`, fmt.Sprintf("user-u%d", i+1))
		_ = e.pass()
		if has(e.fake.Emails(), fmt.Sprintf("u%d@example.org", i+1)) {
			t.Fatalf("setup: removal %d held: %v", i+1, e.heldGuards())
		}
	}
	e.clock = t0.Add(23 * time.Hour)
	e.handAdded("s1@example.org")
	e.driftAcknowledged()
	p, err := e.takeOver("s1@example.org")
	if err != nil || !p.Held || len(p.Holds) != 1 || p.Holds[0].Guard != "G3" {
		t.Fatalf("setup: %v %+v", err, p)
	}
	if !strings.Contains(p.Holds[0].Reason, "or until earlier removals are more than 24 hours old") {
		t.Fatalf("the hold's reason doesn't say it lapses: %q", p.Holds[0].Reason)
	}
	var alert string
	for _, a := range e.alerts.list {
		if strings.HasPrefix(a, "access-sync-taken-over-") {
			alert = a
		}
	}
	if !strings.Contains(alert, "at the latest 24 hours after the most recent one, which can be within hours") {
		t.Fatalf("alert = %q", alert)
	}
	_ = e.pass()
	if !has(e.fake.Emails(), "s1@example.org") {
		t.Fatal("removed at the first pass, while the hold applied")
	}
	e.clock = t0.Add(24*time.Hour + 5*time.Minute) // only the first earlier removal is now 24 hours old
	_ = e.pass()
	if has(e.fake.Emails(), "s1@example.org") || len(e.audits("access.approved")) != 0 {
		t.Fatalf("the hold didn't lift when an earlier removal aged out: group has s1=%v approvals %d", has(e.fake.Emails(), "s1@example.org"), len(e.audits("access.approved")))
	}
}

// R3-3: a taken-over row says who holds the email now: the panel and Release rely on it.
func TestTakenOverRowsSayWhoHoldsTheEmail(t *testing.T) {
	e := newEnv(t)
	e.started(five)
	e.fake.HandAdd(`{"email":{"email":"marcus@example.org"}}`)
	e.setEmail("user-marcus", "marcus@example.org")
	e.handAdded("stranger@example.org")
	e.driftAcknowledged()
	if _, err := e.takeOver("marcus@example.org", "stranger@example.org"); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, x := range e.takeOverList().TakenOver {
		got[x.Email] = x.Match
	}
	if got["marcus@example.org"] != MatchActive || got["stranger@example.org"] != MatchNobody {
		t.Fatalf("matches = %v", got)
	}
}
