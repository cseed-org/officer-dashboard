package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/accesssync"
	"officerdashboard/internal/accesssync/accessfake"
	"officerdashboard/internal/notify"
)

const apiSyncGroup = "3f2c1a9e-0000-4000-8000-00000000abcd"

// apiSyncAccount is a made-up 32-character account ID, built at run time so no
// secret-looking literal sits in the repository.
var apiSyncAccount = strings.Repeat("0123456789abcdef", 2)

type refuseTransport struct {
	t    *testing.T
	mu   sync.Mutex
	seen []string
}

func (r *refuseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.seen = append(r.seen, req.Method+" "+req.URL.Host+req.URL.Path)
	r.mu.Unlock()
	r.t.Errorf("an outbound request was attempted with the Access sync off: %s %s", req.Method, req.URL.Host)
	return nil, http.ErrHandlerTimeout
}

// Off means off: without the settings there is no worker, and every flow that changes who
// should have access (set, change and clear an access email, invite, turn off and on) makes
// no outbound request at all. The status says so and the owner actions refuse.
func TestAccessSyncOffMakesNoRequestAndChangesNothing(t *testing.T) {
	rt := &refuseTransport{t: t}
	old := http.DefaultTransport
	http.DefaultTransport = rt
	defer func() { http.DefaultTransport = old }()
	e := newEnv(t)
	if e.srv.cfg.AccessSync != nil {
		t.Fatal("a server without settings has an Access sync")
	}
	d, owner := e.director(), e.as("user-leadership")
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya@example.org"}, d))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"schoolEmail": "priya.new@example.org"}, d))
	e.mustOK(e.post("/api/invites", map[string]any{"name": "Sam Lee", "discordId": "100000000000000777", "subteamIds": []string{"team-events"}, "schoolEmail": "sam@example.org"}, d))
	// With the sync off an invite still needs its sign-in email: it is stored for the day the sync is on.
	if r := e.post("/api/invites", map[string]any{"name": "No Email", "discordId": "100000000000000778", "subteamIds": []string{"team-events"}}, d); r.Status != 400 || !strings.Contains(string(r.Raw), "schoolEmail") {
		t.Fatalf("invite without an email, sync off: %d %s", r.Status, r.Raw)
	}
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": false}, d))
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": true}, d))
	e.srv.kickAccessSync()
	e.srv.StartAccessSync(context.Background())
	st := e.mustOK(e.get("/api/admin/access-sync", d))
	if st.at("configured") != false || st.at("plan") != nil || st.at("held") != nil {
		t.Fatalf("status = %s", st.Raw)
	}
	for _, path := range []string{"approve", "pause", "resume"} {
		r := e.post("/api/admin/access-sync/"+path, map[string]any{"fingerprint": "x"}, owner)
		if r.Status != 409 || r.str("error", "code") != "not_configured" {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
	list := e.mustOK(e.get("/api/officers", d))
	if !strings.Contains(string(list.Raw), `"state":"sync_off"`) || strings.Contains(string(list.Raw), `"state":"has_access"`) {
		t.Fatalf("officers: %s", list.Raw)
	}
	if n := e.scalar(`SELECT count(*) FROM access_sync_members`); n != int64(0) {
		t.Fatal("records written with the sync off")
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action LIKE 'access.%'`); n != int64(0) {
		t.Fatal("sync audit rows with the sync off")
	}
	if len(rt.seen) != 0 {
		t.Fatalf("requests: %v", rt.seen)
	}
}

type syncEnv struct {
	*testEnv
	fake   *accessfake.Fake
	svc    *accesssync.Service
	alerts *webhookLog
}

// later moves the clock on (removals are counted over 24 hours, and one within ten minutes of
// its add also raises the quick-removal alert), then signs the test's people in again.
func (s *syncEnv) later(d time.Duration) { s.clock = s.clock.Add(d) }

func newSyncEnv(t *testing.T) *syncEnv {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	tok := "cfat_" + hex.EncodeToString(b)
	fake := accessfake.New(apiSyncAccount, apiSyncGroup, tok)
	t.Cleanup(fake.Close)
	var svc *accesssync.Service
	alerts := &webhookLog{}
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		alerts.add(m)
		w.WriteHeader(204)
	}))
	t.Cleanup(hook.Close)
	e := newEnv(t, func(c *Config) {
		c.Alerts = notify.NewAlerter(hook.URL, nil)
		svc = accesssync.New(accesssync.Config{Token: tok, AccountID: apiSyncAccount, GroupID: apiSyncGroup}, c.DB, c.Log, c.Alerts)
		svc.Client.BaseURL = fake.URL
		c.AccessSync = svc
	})
	svc.Now = e.cfg.Now
	return &syncEnv{testEnv: e, fake: fake, svc: svc, alerts: alerts}
}

func (s *syncEnv) pass() {
	s.t.Helper()
	_ = s.svc.RunPass(context.Background())
}

func TestAccessSyncThroughTheAPI(t *testing.T) {
	t.Parallel()
	s := newSyncEnv(t)
	d, owner, officer := s.director(), s.as("user-leadership"), s.officer()
	s.mustOK(s.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "owner@example.org"}, owner))
	for id, email := range map[string]string{"user-priya": "priya@example.org", "user-ava": "ava@example.org", "user-riley": "riley@example.org", "user-marcus": "marcus@example.org"} {
		s.mustOK(s.do("PATCH", "/api/admin/users/"+id, map[string]any{"schoolEmail": email}, d))
	}
	s.pass()

	// The switch-on preview: seeing and starting it need Approve sign-in changes.
	st := s.mustOK(s.get("/api/admin/access-sync", d))
	if st.at("configured") != true || st.at("canManage") != true || st.str("held", "holds", 0, "guard") != "G7" || st.at("started") != false {
		t.Fatalf("director status = %s", st.Raw)
	}
	fp := st.str("held", "fingerprint")
	refused(t, "officer cannot approve", s.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": fp}, officer), "approve_sign_in_changes")
	refused(t, "officer reads status", s.get("/api/admin/access-sync", officer), "approve_sign_in_changes")
	if r := s.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": "stale"}, owner); r.Status != 409 {
		t.Fatalf("a stale fingerprint: %d %s", r.Status, r.Raw)
	}
	s.mustOK(s.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": fp}, owner))
	s.pass()
	if got := s.fake.Emails(); len(got) != 5 {
		t.Fatalf("group after start = %v", got)
	}
	if s.scalar(`SELECT count(*) FROM audit_log WHERE action='access.approved' AND actor_user_id='user-leadership'`) != int64(1) {
		t.Fatal("approval not audited with the owner")
	}

	// Edit officers shows each officer's state; without it there is no access field at all.
	list := s.mustOK(s.get("/api/officers", d))
	if !strings.Contains(string(list.Raw), `"access":{"email":"priya@example.org","state":"has_access"}`) {
		t.Fatalf("officers (director): %s", list.Raw)
	}
	if raw := string(s.mustOK(s.get("/api/officers", officer)).Raw); strings.Contains(raw, `"access"`) || strings.Contains(raw, "@example.org\",\"state") {
		t.Fatalf("officers (officer) carries access state: %s", raw)
	}

	// An invite always needs the email; with it, the invitee gets access,
	// audited as an invite grant.
	if r := s.post("/api/invites", map[string]any{"name": "No Email", "discordId": "100000000000000778", "subteamIds": []string{"team-events"}}, d); r.Status != 400 || !strings.Contains(string(r.Raw), "schoolEmail") {
		t.Fatalf("invite without an email: %d %s", r.Status, r.Raw)
	}
	inv := s.mustOK(s.post("/api/invites", map[string]any{"name": "Sam Lee", "discordId": "100000000000000777", "subteamIds": []string{"team-events"}, "schoolEmail": "sam@example.org"}, d))
	s.pass()
	if !strings.Contains(strings.Join(s.fake.Emails(), ","), "sam@example.org") {
		t.Fatalf("invite email not granted: %v", s.fake.Emails())
	}
	grant := s.scalar(`SELECT after_json FROM audit_log WHERE action='access.added' AND entity_id='sam@example.org'`).(string)
	if !strings.Contains(grant, `"source":"invite"`) || !strings.Contains(grant, inv.str("invite", "id")) || !strings.Contains(grant, `"invitedBy":"user-director"`) {
		t.Fatalf("invite grant audit = %s", grant)
	}
	invites := s.mustOK(s.get("/api/invites", d))
	if !strings.Contains(string(invites.Raw), `"access":{"email":"sam@example.org","state":"has_access"}`) || invites.at("accessSync") != true {
		t.Fatalf("invites: %s", invites.Raw)
	}

	// The invite is listed as a grant made before anyone signed in; a reissue is audited as
	// extending the grant, and an invite kept alive past 14 days is flagged.
	st = s.mustOK(s.get("/api/admin/access-sync", d))
	if st.str("inviteGrants", 0, "email") != "sam@example.org" || st.at("inviteGrants", 0, "reissues") != float64(0) || st.at("inviteGrants", 0, "longLived") != false {
		t.Fatalf("invite grants: %s", st.Raw)
	}
	s.later(15 * 24 * time.Hour)
	d, owner = s.director(), s.as("user-leadership")
	s.mustOK(s.post("/api/invites", map[string]any{"name": "Sam Lee", "discordId": "100000000000000777", "subteamIds": []string{"team-events"}}, d))
	if a := s.scalar(`SELECT after_json FROM audit_log WHERE action='access.grant_extended'`).(string); !strings.Contains(a, `"email":"sam@example.org"`) || !strings.Contains(a, inv.str("invite", "id")) {
		t.Fatalf("grant_extended audit = %s", a)
	}
	s.pass()
	st = s.mustOK(s.get("/api/admin/access-sync", d))
	if st.at("inviteGrants", 0, "reissues") != float64(1) || st.at("inviteGrants", 0, "longLived") != true {
		t.Fatalf("after a reissue 15 days on: %s", st.Raw)
	}

	// Revoking the invite removes it and ends the session.
	s.mustOK(s.do("DELETE", "/api/invites/"+inv.str("invite", "id"), nil, d))
	s.pass()
	if strings.Contains(strings.Join(s.fake.Emails(), ","), "sam@example.org") || !strings.Contains(strings.Join(s.fake.Revoked(), ","), "sam@example.org") {
		t.Fatalf("revoked invite: group %v revoked %v", s.fake.Emails(), s.fake.Revoked())
	}

	// Pause stops every call, survives in the database, and only an owner can do it. (A day
	// on, so this removal isn't held with the invite's in the 24-hour count.)
	s.later(25 * time.Hour)
	d, owner = s.director(), s.as("user-leadership")
	refused(t, "officer cannot pause", s.post("/api/admin/access-sync/pause", nil, s.officer()), "approve_sign_in_changes")
	s.mustOK(s.post("/api/admin/access-sync/pause", nil, owner))
	s.fake.Reset()
	s.mustOK(s.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": false}, d))
	s.pass()
	if len(s.fake.Calls()) != 0 {
		t.Fatalf("a paused sync called Cloudflare: %v", s.fake.Calls())
	}
	if !strings.Contains(string(s.mustOK(s.get("/api/officers", d)).Raw), `"state":"paused"`) {
		t.Fatal("no paused state")
	}
	s.mustOK(s.post("/api/admin/access-sync/resume", nil, owner))
	s.pass()
	if strings.Contains(strings.Join(s.fake.Emails(), ","), "priya@example.org") {
		t.Fatal("resume didn't catch up")
	}

	// Removed by hand in Cloudflare: flagged, left removed, and back only on Restore access.
	s.fake.HandRemove("ava@example.org")
	s.pass()
	if !strings.Contains(string(s.mustOK(s.get("/api/officers/user-ava", d)).Raw), `"state":"removed_by_hand"`) {
		t.Fatal("hand removal not shown")
	}
	refused(t, "officer restores", s.post("/api/admin/access-sync/restore", map[string]any{"accessEmail": "ava@example.org"}, s.as("user-riley")), "approve_sign_in_changes")
	if r := s.post("/api/admin/access-sync/restore", map[string]any{"accessEmail": "riley@example.org"}, d); r.Status != 409 {
		t.Fatalf("restoring someone not removed by hand: %d", r.Status)
	}
	before := len(s.alerts.all())
	s.mustOK(s.post("/api/admin/access-sync/restore", map[string]any{"accessEmail": "ava@example.org"}, d))
	// Owners hear about it, with no email in the alert (F-4).
	restoredAlert := ""
	for _, a := range s.alerts.all()[before:] {
		if c, _ := a["content"].(string); strings.Contains(c, "Restore access") {
			restoredAlert = c
		}
	}
	if restoredAlert == "" || strings.Contains(restoredAlert, "@") {
		t.Fatalf("restore alert = %q (alerts %v)", restoredAlert, s.alerts.all()[before:])
	}
	// A second restore within the hour is alerted too (N-5).
	s.pass()
	s.fake.HandRemove("riley@example.org")
	s.pass()
	before = len(s.alerts.all())
	s.mustOK(s.post("/api/admin/access-sync/restore", map[string]any{"accessEmail": "riley@example.org"}, d))
	second := 0
	for _, a := range s.alerts.all()[before:] {
		if c, _ := a["content"].(string); strings.Contains(c, "Restore access") {
			second++
		}
	}
	if second != 1 {
		t.Fatalf("a second restore within the hour wasn't alerted: %v", s.alerts.all()[before:])
	}
	s.pass()
	if !strings.Contains(strings.Join(s.fake.Emails(), ","), "ava@example.org") {
		t.Fatalf("not restored: %v", s.fake.Emails())
	}
	// The owner's own email can only be restored by an owner (same rule as setting it).
	s.fake.HandRemove("owner@example.org")
	s.pass()
	refused(t, "director restores the owner", s.post("/api/admin/access-sync/restore", map[string]any{"accessEmail": "owner@example.org"}, d), "Requires dashboard owner")

	// The status never carries the token.
	raw := string(s.mustOK(s.get("/api/admin/access-sync", owner)).Raw)
	if strings.Contains(raw, s.fake.Token) {
		t.Fatal("the token is in the status")
	}
}

// Add account grants access at once; turning off an owner (by another owner) removes theirs
// and ends the session, because they stop being an owner in the same transaction.
func TestAccessSyncAddAccountAndOwnerTurnedOffByAnotherOwner(t *testing.T) {
	t.Parallel()
	s := newSyncEnv(t)
	d, owner := s.director(), s.as("user-leadership")
	s.mustOK(s.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "owner@example.org"}, owner))
	s.mustOK(s.post("/api/admin/owners/user-director", nil, owner))
	s.mustOK(s.do("PATCH", "/api/admin/users/user-director", map[string]any{"schoolEmail": "second.owner@example.org"}, owner))
	for id, email := range map[string]string{"user-priya": "priya@example.org", "user-ava": "ava@example.org", "user-riley": "riley@example.org"} {
		s.mustOK(s.do("PATCH", "/api/admin/users/"+id, map[string]any{"schoolEmail": email}, owner))
	}
	s.pass()
	st := s.mustOK(s.get("/api/admin/access-sync", owner))
	s.mustOK(s.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": st.str("held", "fingerprint")}, owner))
	s.pass()
	if len(s.fake.Emails()) != 5 {
		t.Fatalf("group = %v", s.fake.Emails())
	}

	created := s.mustOK(s.post("/api/admin/users", map[string]any{"discordId": "100000000000000901", "name": "Noor Ali", "subteamIds": []string{"team-events"}, "schoolEmail": "noor@example.org"}, d))
	s.pass()
	if !strings.Contains(strings.Join(s.fake.Emails(), ","), "noor@example.org") {
		t.Fatalf("add account didn't grant access: %v", s.fake.Emails())
	}
	if a := s.scalar(`SELECT after_json FROM audit_log WHERE action='access.added' AND entity_id='noor@example.org'`).(string); !strings.Contains(a, `"source":"account"`) || !strings.Contains(a, created.str("user", "id")) {
		t.Fatalf("audit = %s", a)
	}

	s.later(time.Hour) // not a quick removal
	owner = s.as("user-leadership")
	s.mustOK(s.do("PATCH", "/api/admin/users/user-director", map[string]any{"active": false}, owner))
	s.pass()
	if strings.Contains(strings.Join(s.fake.Emails(), ","), "second.owner@example.org") || !strings.Contains(strings.Join(s.fake.Revoked(), ","), "second.owner@example.org") {
		t.Fatalf("turned-off owner: group %v revoked %v", s.fake.Emails(), s.fake.Revoked())
	}
	if !strings.Contains(strings.Join(s.fake.Emails(), ","), "owner@example.org") {
		t.Fatal("the remaining owner lost access")
	}
}

// N-4: the chip uses the worker's rule for a live invite. An old invite with no expiry lapses
// seven days after it was created, so it isn't shown as being added forever.
func TestInviteChipUsesTheWorkersExpiryRule(t *testing.T) {
	t.Parallel()
	s := newSyncEnv(t)
	d := s.director()
	created := s.clock.Add(-8 * 24 * time.Hour).UnixMilli()
	s.exec(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,expires_at,access_email,created_at)
 VALUES('inv-old','Old Invite','100000000000000780','user-director','link','h-old',NULL,'old.invite@example.org',?)`, created)
	s.pass() // the switch-on preview: a plan exists
	raw := string(s.mustOK(s.get("/api/invites", d)).Raw)
	if !strings.Contains(raw, `"access":{"email":"old.invite@example.org","state":"none"}`) {
		t.Fatalf("an eight-day-old invite with no expiry: %s", raw)
	}
}

// "I have checked it": for Approve sign-in changes only, and only for the group that person saw.
func TestAccessSyncDriftCheckedThroughTheAPI(t *testing.T) {
	t.Parallel()
	s := newSyncEnv(t)
	d, owner := s.director(), s.as("user-leadership")
	s.mustOK(s.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"schoolEmail": "owner@example.org"}, owner))
	s.pass()
	s.mustOK(s.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": s.mustOK(s.get("/api/admin/access-sync", owner)).str("held", "fingerprint")}, owner))
	s.pass()
	s.fake.HandAdd(`{"email":{"email":"stranger@example.org"}}`)
	s.fake.HandAdd(`{"everyone":{}}`)
	s.pass()
	st := s.mustOK(s.get("/api/admin/access-sync", d))
	if st.at("drift") != true || st.at("held") != nil {
		t.Fatalf("setup: %s", st.Raw)
	}
	if n := st.at("plan", "nonEmailRules"); n != float64(1) {
		t.Fatalf("the everyone rule isn't counted: %v", n)
	}
	seen := map[string]any{"fingerprint": st.str("plan", "groupFingerprint")}
	refused(t, "officer", s.post("/api/admin/access-sync/drift-checked", seen, s.officer()), "approve_sign_in_changes")
	expectStatus(t, "another group", s.post("/api/admin/access-sync/drift-checked", map[string]any{"fingerprint": "stale"}, d), 409)
	s.mustOK(s.post("/api/admin/access-sync/drift-checked", seen, d))
	if st := s.mustOK(s.get("/api/admin/access-sync", d)); st.at("drift") != false {
		t.Fatalf("after the check: %s", st.Raw)
	}
	if n := s.scalar(`SELECT count(*) FROM audit_log WHERE action='access.drift_checked' AND actor_user_id='user-director'`); n != int64(1) {
		t.Fatalf("%v audit rows", n)
	}
	expectStatus(t, "twice", s.post("/api/admin/access-sync/drift-checked", seen, d), 409)
}
