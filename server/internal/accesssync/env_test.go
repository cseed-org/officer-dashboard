package accesssync

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/accesssync/accessfake"
	"officerdashboard/internal/seed"
	"officerdashboard/internal/store"
	"officerdashboard/internal/store/storetest"
)

const testGroup = "3f2c1a9e-0000-4000-8000-00000000abcd"

// testAccount is a made-up 32-character account ID, built at run time so no secret-looking
// literal sits in the repository.
var testAccount = strings.Repeat("0123456789abcdef", 2)

// secretToken is built at run time so no secret-looking literal sits in the repository.
func secretToken() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return "cfat_" + hex.EncodeToString(b)
}

type alerts struct {
	mu   sync.Mutex
	list []string // "key: message"
}

func (a *alerts) AlertFor(_ context.Context, _, key, msg string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.list = append(a.list, key+": "+msg)
	return true
}
func (a *alerts) keys() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []string{}
	for _, s := range a.list {
		k, _, _ := strings.Cut(s, ":")
		out = append(out, k)
	}
	return out
}
func (a *alerts) has(key string) bool {
	for _, k := range a.keys() {
		if k == key {
			return true
		}
	}
	return false
}

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

type env struct {
	t      testing.TB
	db     *store.DB
	fake   *accessfake.Fake
	svc    *Service
	alerts *alerts
	logs   *lockedBuf
	clock  time.Time
	token  string
}

// newEnv is a seeded database (owner user-leadership, director, officers) and a fake
// Cloudflare holding an empty group, with a worker pointed at it.
func newEnv(t testing.TB) *env {
	t.Helper()
	db, err := storetest.Open(t.TempDir() + "/sync.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := seed.Apply(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, db: db, alerts: &alerts{}, logs: &lockedBuf{}, clock: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC), token: secretToken()}
	e.fake = accessfake.New(testAccount, testGroup, e.token)
	t.Cleanup(e.fake.Close)
	e.svc = e.service()
	return e
}

// service builds a fresh worker on the same database and fake (a restart).
func (e *env) service() *Service {
	s := New(Config{Token: e.token, AccountID: testAccount, GroupID: testGroup}, e.db, slog.New(slog.NewTextHandler(e.logs, nil)), e.alerts)
	s.Client.BaseURL = e.fake.URL
	s.Now = func() time.Time { return e.clock }
	s.Debounce = 0
	return s
}

func (e *env) exec(q string, args ...any) {
	e.t.Helper()
	if err := e.db.Write(context.Background(), func(w *store.Queries) error { return w.Exec(context.Background(), q, args...) }); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
}

func (e *env) scalar(q string, args ...any) any {
	e.t.Helper()
	var v any
	if err := e.db.R.QueryRow(q, args...).Scan(&v); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
	return v
}

func (e *env) state() store.AccessSyncState {
	e.t.Helper()
	st, err := e.db.Read().AccessSyncState(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func (e *env) members() map[string]string {
	e.t.Helper()
	ms, err := e.db.Read().AccessMembers(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range ms {
		out[m.Email] = m.State
	}
	return out
}

// pass runs one worker pass, ignoring its error (tests read the outcome from the state).
func (e *env) pass() error { return e.svc.RunPass(context.Background()) }

// later moves the clock past any backoff.
func (e *env) later(d time.Duration) { e.clock = e.clock.Add(d) }

// setEmail gives an account an access email.
func (e *env) setEmail(userID, email string) {
	e.exec(`UPDATE users SET access_email=? WHERE id=?`, email, userID)
}

// approve does what an owner's Approve does: it names the held plan's fingerprint.
func (e *env) approve() {
	e.t.Helper()
	fp := HeldFingerprint(e.state().HeldPlan)
	if fp == "" {
		e.t.Fatal("nothing is held to approve")
	}
	e.exec(`UPDATE access_sync_state SET approved_fingerprint=? WHERE id=1`, fp)
}

// started is a sync an owner has started, with the given accounts' emails in the group.
func (e *env) started(emails map[string]string) {
	e.t.Helper()
	for id, email := range emails {
		e.setEmail(id, email)
	}
	_ = e.pass()
	e.approve()
	if err := e.pass(); err != nil {
		e.t.Fatalf("starting: %v", err)
	}
	if st := e.state(); st.GroupID == nil || st.HeldPlan != nil {
		e.t.Fatalf("not started: %+v", st)
	}
	e.fake.Reset()
	// Real time passes after the start: a removal now isn't a "quick" one (F-21).
	e.later(time.Hour)
}

func (e *env) heldGuards() []string {
	raw := e.state().HeldPlan
	if raw == nil {
		return nil
	}
	var h HeldPlan
	_ = jsonUnmarshal([]byte(*raw), &h)
	out := []string{}
	for _, x := range h.Holds {
		out = append(out, x.Guard)
	}
	return out
}

func (e *env) audits(action string) []string {
	rows, err := e.db.R.Query(`SELECT coalesce(after_json,'') FROM audit_log WHERE action=? ORDER BY created_at, rowid`, action)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

func sameSet(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	m := map[string]int{}
	for _, g := range got {
		m[g]++
	}
	for _, w := range want {
		if m[w] == 0 {
			return false
		}
		m[w]--
	}
	return true
}
