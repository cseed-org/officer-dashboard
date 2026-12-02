package accesssync

import (
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/store"
)

func TestSummarizeEachState(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	ms := func(t time.Time) *int64 { v := t.UnixMilli(); return &v }
	str := func(s string) *string { return &s }
	started := func(s store.AccessSyncState) store.AccessSyncState { s.GroupID = str("g-1"); return s }
	soon := now.Add(10 * 24 * time.Hour)
	later := now.Add(200 * 24 * time.Hour)
	for _, c := range []struct {
		name       string
		configured bool
		st         store.AccessSyncState
		token      *TokenInfo
		tokenErr   string
		want, word string
	}{
		{"not configured", false, store.AccessSyncState{}, nil, "", SummaryOff, "by hand"},
		{"not started", true, store.AccessSyncState{}, nil, "", SummaryNotStarted, "waiting for someone with Approve sign-in changes to start"},
		{"started for another group", true, store.AccessSyncState{GroupID: str("g-old")}, nil, "", SummaryNotStarted, "waiting for someone with Approve sign-in changes to start"},
		{"paused", true, started(store.AccessSyncState{Paused: true, PausedReason: str("more than three removals")}), nil, "", SummaryPaused, "more than three removals"},
		{"held", true, started(store.AccessSyncState{HeldPlan: str("{}")}), nil, "", SummaryHeld, "held for someone with Approve sign-in changes to approve"},
		{"failing 20 minutes", true, started(store.AccessSyncState{FailingSince: ms(now.Add(-20 * time.Minute)), LastError: str("HTTP 503")}), nil, "", SummaryFailing, "HTTP 503"},
		{"failing 5 minutes is still running", true, started(store.AccessSyncState{FailingSince: ms(now.Add(-5 * time.Minute))}), nil, "", SummaryRunning, "Running"},
		{"drift", true, started(store.AccessSyncState{DriftAt: ms(now)}), nil, "", SummaryDrift, "by hand"},
		{"token refused", true, started(store.AccessSyncState{}), nil, "HTTP 401", SummaryToken, "refuses"},
		{"token expires soon", true, started(store.AccessSyncState{}), &TokenInfo{Status: "active", ExpiresOn: &soon}, "", SummaryToken, "2026-12-09"},
		{"running", true, started(store.AccessSyncState{LastSuccessAt: ms(now.Add(-time.Minute))}), &TokenInfo{Status: "active", ExpiresOn: &later}, "", SummaryRunning, "last success 2026-11-29 11:59 UTC"},
	} {
		got := Summarize(c.configured, c.st, "g-1", c.token, c.tokenErr, now)
		if got.State != c.want || !strings.Contains(got.Detail, c.word) {
			t.Errorf("%s: %+v, want %s with %q", c.name, got, c.want, c.word)
		}
		if strings.Contains(got.Detail, "HTTP 401") {
			t.Errorf("%s: the token error text is shown", c.name)
		}
	}
}
