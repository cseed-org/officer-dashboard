package api

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"testing"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/notify"
)

type fakeDM struct {
	mu   sync.Mutex
	sent []struct{ to, content string }
	err  error
}

func (f *fakeDM) SendDM(_ context.Context, to, content string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, struct{ to, content string }{to, content})
	return nil
}

type fakeMailer struct {
	mu   sync.Mutex
	msgs []calendar.Message
}

func (f *fakeMailer) From() string { return "dashboard@cseed.test" }
func (f *fakeMailer) Send(_ context.Context, m calendar.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, m)
	return nil
}
func (f *fakeMailer) all() []calendar.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]calendar.Message(nil), f.msgs...)
}

const inviteeID = "100000000000000777"

// inviteeEmail is the sign-in email every test invite for inviteeID carries.
const inviteeEmail = "alex.chen@signin.example"

func inviteBody(method string) map[string]any {
	return map[string]any{"name": "Alex Chen", "discordId": inviteeID, "subteamIds": []string{"team-events"}, "method": method, "schoolEmail": inviteeEmail}
}

func TestInviteDMSentFallbackAndFailure(t *testing.T) {
	t.Parallel()
	dm := &fakeDM{}
	e := newEnv(t, func(c *Config) { c.DM = dm })
	r := e.mustOK(e.post("/api/invites", inviteBody("both"), e.director()))
	if r.str("dm", "status") != "sent" || r.str("dm", "sentAt") == "" || r.str("invite", "dmSentAt") == "" {
		t.Fatalf("dm %s", r.Raw)
	}
	link := r.str("link")
	if !strings.HasPrefix(link, "http://localhost:8090/login?invite=") || r.str("invite", "status") != "pending" || r.str("invite", "subteams", 0, "name") != "Events" {
		t.Fatalf("invite %s", r.Raw)
	}
	if len(dm.sent) != 1 || dm.sent[0].to != inviteeID || !strings.Contains(dm.sent[0].content, link) || !strings.Contains(dm.sent[0].content, "Events") {
		t.Fatalf("dm %+v", dm.sent)
	}
	// Inviting the same Discord ID again re-issues the pending invite with a new token.
	again := e.mustOK(e.post("/api/invites", inviteBody("link"), e.director()))
	if again.at("reinvited") != true || again.str("invite", "id") != r.str("invite", "id") || again.str("token") == r.str("token") || again.at("invite", "dmSentAt") != nil {
		t.Fatalf("reinvite %s", again.Raw)
	}
	if n := e.scalar(`SELECT count(*) FROM invites WHERE discord_id=?`, inviteeID); n != int64(1) {
		t.Fatalf("invites %v", n)
	}
	// A Discord refusal is reported, and the link is still returned.
	dm.err = &notify.DMError{Status: 403, Code: 50007, Msg: "closed DMs"}
	failed := e.mustOK(e.post("/api/invites", inviteBody("dm"), e.director()))
	if failed.str("dm", "status") != "failed" || failed.str("dm", "message") != "closed DMs" || failed.str("link") == "" || failed.str("invite", "dmError") != "closed DMs" {
		t.Fatalf("failed %s", failed.Raw)
	}
	list := e.mustOK(e.get("/api/invites", e.director()))
	if len(list.list("invites")) != 1 || list.at("dmConfigured") != true {
		t.Fatalf("list %s", list.Raw)
	}
	if strings.Contains(string(list.Raw), "token") {
		t.Fatal("token leaked in list")
	}
	expectStatus(t, "officer list", e.get("/api/invites", e.officer()), 403)
}

func TestInviteWithoutBotIsLinkOnlyAndExistingAccountsAreRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.mustOK(e.post("/api/invites", inviteBody("dm"), e.director()))
	if r.str("dm", "status") != "not_configured" || !strings.Contains(r.str("dm", "message"), "aren't set up") || r.str("link") == "" {
		t.Fatalf("no bot %s", r.Raw)
	}
	taken := e.post("/api/invites", map[string]any{"name": "Priya", "discordId": "100000000000000002", "schoolEmail": "u100000000000000002@signin.example", "subteamIds": []string{"team-events"}}, e.director())
	expectStatus(t, "existing user", taken, 409)
	if !strings.Contains(taken.str("error", "message"), "already belongs") {
		t.Errorf("message %s", taken.Raw)
	}
	e.mustOK(e.do("PATCH", "/api/admin/users/user-ava", map[string]any{"active": false}, e.director()))
	inactive := e.post("/api/invites", map[string]any{"name": "Ava", "discordId": e.scalar(`SELECT discord_id FROM users WHERE id='user-ava'`), "subteamIds": []string{"team-events"}}, e.director())
	expectStatus(t, "inactive user", inactive, 409)
	if !strings.Contains(inactive.str("error", "message"), "Reactivate") {
		t.Errorf("message %s", inactive.Raw)
	}
	// Revoke a pending invite; accepted ones cannot be revoked.
	e.mustOK(e.do("DELETE", "/api/invites/"+r.str("invite", "id"), nil, e.director()))
	expectStatus(t, "gone", e.do("DELETE", "/api/invites/"+r.str("invite", "id"), nil, e.director()), 404)
}

// signInAsInvitee runs the Discord callback for the invitee's account.
func signInAsInvitee(t *testing.T, e *testEnv, query string) reply {
	t.Helper()
	r := e.get("/auth/login?"+query, anon)
	if r.Status != 302 {
		t.Fatalf("login %d", r.Status)
	}
	loc, _ := url.Parse(r.Header.Get("Location"))
	return e.get("/auth/callback?code=good-code&state="+loc.Query().Get("state"), actor{cookies: setCookies(r)})
}

func TestInviteeSignInOnboardingAndProfile(t *testing.T) {
	t.Parallel()
	dm := &fakeDM{}
	e := discordEnv(t, `{"id":"`+inviteeID+`","username":"alex","global_name":"Alex"}`, nil)
	e.cfg.DM = dm
	e.srv = New(e.cfg)
	e.h = e.srv.Handler()
	// Without an invite, the account is refused; through an invite link it sees "unavailable".
	if cb := signInAsInvitee(t, e, "invite=x"); cb.Header.Get("Location") != "/onboarding?unavailable=1" {
		t.Fatalf("no invite → %s", cb.Header.Get("Location"))
	}
	if cb := signInAsInvitee(t, e, ""); cb.Header.Get("Location") != "/login?error=not_allowlisted" {
		t.Fatalf("no invite → %s", cb.Header.Get("Location"))
	}
	inv := e.mustOK(e.post("/api/invites", inviteBody("link"), e.director()))
	token := inv.str("token")
	cb := signInAsInvitee(t, e, "invite="+token+"&next=/")
	if cb.Header.Get("Location") != "/onboarding" {
		t.Fatalf("invitee → %s", cb.Header.Get("Location"))
	}
	alex := actor{cookie: cookieNamed(setCookies(cb), e.srv.sessionCookieName())}
	me := e.mustOK(e.get("/api/me", alex))
	if me.str("user", "role") != "officer" || me.str("user", "name") != "Alex Chen" || me.num("onboarding", "step") != 1 || me.str("onboarding", "subteams", 0, "id") != "team-events" {
		t.Fatalf("me %s", me.Raw)
	}
	if e.scalar(`SELECT count(*) FROM audit_log WHERE action IN ('user.created','invite.accepted') AND actor_user_id=?`, me.str("user", "id")) != int64(2) {
		t.Error("acceptance not audited")
	}
	// Finish later saves the step; the next sign-in resumes onboarding.
	e.mustOK(e.do("PUT", "/api/me/onboarding", map[string]any{"step": 3}, alex))
	if again := signInAsInvitee(t, e, "next=/finance"); again.Header.Get("Location") != "/onboarding" {
		t.Fatalf("resume → %s", again.Header.Get("Location"))
	}
	expectStatus(t, "finish without profile", e.post("/api/me/onboarding/complete", nil, alex), 409)
	// Profile: required fields, month-day birthday, and the invite's subteam.
	bad := e.do("PUT", "/api/me/profile", map[string]any{"phone": "12", "birthday": "2004-02-30", "linkedin": "https://evil.example/in/x", "personalEmail": "nope"}, alex)
	expectStatus(t, "invalid profile", bad, 400)
	for _, f := range []string{"phone", "birthday", "linkedin", "personalEmail"} {
		if !strings.Contains(string(bad.Raw), `"`+f+`"`) {
			t.Errorf("no %s error: %s", f, bad.Raw)
		}
	}
	expectStatus(t, "other subteam", e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0100", "birthday": "02-29", "subteamIds": []string{"team-build"}}, alex), 403)
	p := e.mustOK(e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0100", "birthday": "02-29", "pronouns": "they/them", "personalEmail": "Alex@Example.org"}, alex))
	if p.str("profile", "subteams", 0, "id") != "team-events" || p.str("profile", "birthday") != "02-29" || p.str("profile", "personalEmail") != "alex@example.org" {
		t.Fatalf("profile %s", p.Raw)
	}
	if strings.Contains(e.scalar(`SELECT after_json FROM audit_log WHERE action='profile.updated' ORDER BY created_at DESC LIMIT 1`).(string), "0100") {
		t.Error("phone in audit log")
	}
	e.mustOK(e.post("/api/me/onboarding/complete", nil, alex))
	e.mustOK(e.post("/api/me/onboarding/complete", nil, alex)) // idempotent
	if me := e.mustOK(e.get("/api/me", alex)); me.at("onboarding") != nil {
		t.Fatalf("still onboarding %s", me.Raw)
	}
	if after := signInAsInvitee(t, e, "next=/finance"); after.Header.Get("Location") != "/finance" {
		t.Fatalf("after onboarding → %s", after.Header.Get("Location"))
	}
	// An account already past the flow completing again changes nothing.
	e.mustOK(e.post("/api/me/onboarding/complete", nil, e.officer()))
}

func TestOfficersDirectoryPhoneVisibilityAndSubteamEdits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	officerView := e.mustOK(e.get("/api/officers", e.officer()))
	if strings.Contains(string(officerView.Raw), `"phone"`) || officerView.at("canManage") != false {
		t.Fatalf("officer sees phone: %s", officerView.Raw)
	}
	if !strings.Contains(string(officerView.Raw), `"birthday":"01-15"`) {
		t.Error("birthday should be visible to officers")
	}
	dirView := e.mustOK(e.get("/api/officers", e.director()))
	if !strings.Contains(string(dirView.Raw), `"phone":"+1206555`) || dirView.at("canManage") != true {
		t.Fatalf("director view %s", dirView.Raw)
	}
	detail := e.mustOK(e.get("/api/officers/user-priya", e.officer()))
	if detail.at("officer", "phone") != nil || detail.str("officer", "subteams", 0, "id") != "team-events" {
		t.Fatalf("detail %s", detail.Raw)
	}
	expectStatus(t, "officer edit", e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": []string{"team-build"}}, e.officer()), 403)
	up := e.mustOK(e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": []string{"team-build"}, "title": "Build lead"}, e.director()))
	if up.str("officer", "subteams", 0, "id") != "team-build" || up.str("officer", "title") != "Build lead" {
		t.Fatalf("update %s", up.Raw)
	}
	expectStatus(t, "director edits leadership", e.do("PATCH", "/api/officers/user-leadership", map[string]any{"title": "x"}, e.director()), 403)
	expectStatus(t, "unknown subteam", e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": []string{"nope"}}, e.director()), 400)
	expectStatus(t, "own subteam change", e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0100", "birthday": "01-15", "subteamIds": []string{"team-events"}}, e.officer()), 403)
}

func TestReissuedInviteLinkReplacesTheOldOne(t *testing.T) {
	t.Parallel()
	dm := &fakeDM{}
	e := discordEnv(t, `{"id":"`+inviteeID+`","username":"alex","global_name":"Alex"}`, nil)
	e.cfg.DM = dm
	e.srv = New(e.cfg)
	e.h = e.srv.Handler()
	old := e.mustOK(e.post("/api/invites", inviteBody("link"), e.director())).str("token")
	fresh := e.mustOK(e.post("/api/invites", inviteBody("link"), e.director())).str("token")
	if cb := signInAsInvitee(t, e, "invite="+old); cb.Header.Get("Location") != "/onboarding?unavailable=1" {
		t.Fatalf("old link → %s", cb.Header.Get("Location"))
	}
	if e.scalar(`SELECT count(*) FROM users WHERE discord_id=?`, inviteeID) != int64(0) {
		t.Fatal("old link created an account")
	}
	cb := signInAsInvitee(t, e, "invite="+fresh)
	if cb.Header.Get("Location") != "/onboarding" {
		t.Fatalf("new link → %s", cb.Header.Get("Location"))
	}
}

func TestDeactivatePermissionAndReactivationEmail(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	second := e.mustOK(e.post("/api/admin/users", map[string]any{"name": "Second Director", "discordId": "100000000000000555", "schoolEmail": "u100000000000000555@signin.example", "subteamIds": []string{"team-coordination"}}, e.as("user-leadership"))).str("user", "id")
	e.mustOK(e.do("PATCH", "/api/admin/users/user-marcus", map[string]any{"active": false}, e.director()))
	// Marcus predates the sign-in email rule and has no school email: he needs one to come back.
	if r := e.do("PATCH", "/api/admin/users/user-marcus", map[string]any{"active": true}, e.director()); r.Status != 400 || !strings.Contains(string(r.Raw), "schoolEmail") {
		t.Fatalf("reactivating someone with no school email → %d %s, want a 400 on schoolEmail", r.Status, r.Raw)
	}
	e.mustOK(e.do("PATCH", "/api/admin/users/user-marcus", map[string]any{"active": true, "schoolEmail": "marcus@signin.example"}, e.director()))
	expectStatus(t, "can deactivate other permission holders", e.do("PATCH", "/api/admin/users/"+second, map[string]any{"active": false}, e.director()), 200)
	expectStatus(t, "director deactivates leadership", e.do("PATCH", "/api/admin/users/user-leadership", map[string]any{"active": false}, e.director()), 403)
	e.mustOK(e.do("PATCH", "/api/admin/users/"+second, map[string]any{"active": false}, e.as("user-leadership")))
	expectStatus(t, "can reactivate other permission holders", e.do("PATCH", "/api/admin/users/"+second, map[string]any{"active": true}, e.director()), 200)
	// Changing your own title is still fine with Edit officers.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-director", map[string]any{"title": "ED"}, e.director()))
}

func TestOfficerActivityStatsAndVisibility(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.mustOK(e.get("/api/officers/user-priya/activity", e.officer()))
	// Priya requested two open design requests and has one submitted purchase (req-0005).
	if r.num("stats", "openDesign") != 2 || r.num("stats", "openPurchases") != 1 {
		t.Fatalf("stats %s", r.Raw)
	}
	kinds := map[string]bool{}
	for _, it := range r.list("items") {
		m := it.(map[string]any)
		kinds[m["kind"].(string)] = true
		if m["kind"] == "design" && m["role"] != "requested" {
			t.Errorf("Priya requested every design item: %v", m)
		}
		if !strings.HasPrefix(m["href"].(string), "/") {
			t.Errorf("href %v", m["href"])
		}
	}
	if !kinds["design"] || !kinds["purchase"] || !kinds["event"] {
		t.Errorf("want event, design and purchase items: %s", r.Raw)
	}
	riley := e.mustOK(e.get("/api/officers/user-riley/activity", e.officer()))
	if riley.num("stats", "openDesign") != 2 || !strings.Contains(string(riley.Raw), `"role":"designing"`) {
		t.Fatalf("riley %s", riley.Raw)
	}
	// Drafts stay private to their requester.
	marcus := e.mustOK(e.get("/api/officers/user-marcus/activity", e.director()))
	if strings.Contains(string(marcus.Raw), "Hack Night prizes") || strings.Contains(string(marcus.Raw), `"status":"draft"`) {
		t.Fatalf("draft leaked: %s", marcus.Raw)
	}
	expectStatus(t, "unknown officer", e.get("/api/officers/nope/activity", e.officer()), 404)
	// Ex-officers need Edit officers, like their profile.
	e.mustOK(e.do("PATCH", "/api/admin/users/user-marcus", map[string]any{"active": false}, e.director()))
	expectStatus(t, "officer reads ex-officer", e.get("/api/officers/user-marcus/activity", e.officer()), 404)
	e.mustOK(e.get("/api/officers/user-marcus/activity", e.director()))
}

func TestLoadOfficerKeepsDatabaseErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c := &Ctx{S: e.srv}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.loadOfficer(ctx, e.db.Read(), "user-priya", false); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled read: %v", err)
	}
	expectStatus(t, "unknown officer", e.get("/api/officers/nope", e.officer()), 404)
}
