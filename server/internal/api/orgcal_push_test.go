package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Google push notifications: channels on the four org calendars and the org
// account's own calendar, a public hook
// that only marks calendars dirty, and renewal before the week-long channels expire.

func pushEnv(t *testing.T) (*testEnv, *orgFake) {
	t.Helper()
	e, f := orgGoogleEnv(t, func(c *Config) { c.AppURL = "https://dash.example.org" })
	e.srv.orgHookDebounce = time.Millisecond
	e.syncOrg(0)
	return e, f
}

// hook POSTs a push message the way Google does: headers only, no body.
func (e *testEnv) hook(method string, headers map[string]string) int {
	e.t.Helper()
	r := httptest.NewRequest(method, orgHookPath, nil)
	r.RemoteAddr = "203.0.113.7:443"
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	e.srv.WaitBackground()
	return w.Code
}

// channel returns cal's current channel: its id and what Google would send on it.
func (e *testEnv) channel(f *orgFake, cal string) (id string, w orgWatch) {
	e.t.Helper()
	id, _ = e.scalar(`SELECT channel_id FROM org_cal_channels WHERE calendar_ref=?`, cal).(string)
	f.mu.Lock()
	defer f.mu.Unlock()
	return id, f.watched[id]
}

func msg(id string, w orgWatch, state string) map[string]string {
	return map[string]string{"X-Goog-Channel-ID": id, "X-Goog-Resource-ID": w.Resource, "X-Goog-Channel-Token": w.Token, "X-Goog-Resource-State": state, "X-Goog-Message-Number": "1"}
}

func TestOrgPushOpensOneChannelPerCalendar(t *testing.T) {
	t.Parallel()
	e, f := pushEnv(t)
	f.mu.Lock()
	n := len(f.watched)
	for _, w := range f.watched {
		if w.Address != "https://dash.example.org/api/hooks/google-calendar" || len(w.Token) < 40 {
			t.Error("channel", w)
		}
	}
	f.mu.Unlock()
	if n != 5 {
		t.Fatal("channels:", n)
	}
	if got := e.scalar(`SELECT count(*) FROM org_cal_channels WHERE token_hash<>'' AND resource_id LIKE 'res-%'`).(int64); got != 5 {
		t.Fatal("stored:", got)
	}
	// The token is stored only as a hash.
	_, w := e.channel(f, "internal")
	if got := e.scalar(`SELECT count(*) FROM org_cal_channels WHERE token_hash=?`, w.Token).(int64); got != 0 {
		t.Fatal("token stored in the clear")
	}
	// A second pass opens nothing new.
	f.clear()
	e.syncOrg(time.Minute)
	if len(f.writes("POST", "/events/watch")) != 0 {
		t.Fatal("re-watched a live channel")
	}
	s := e.mustOK(e.get("/api/settings/org-google/status", e.owner()))
	if s.at("push", "enabled") != true || s.at("push", "reason") != nil || len(s.list("push", "channels")) != 5 {
		t.Fatal(string(s.Raw))
	}
}

func TestOrgPushHookVerifiesAndPullsOnlyThatCalendar(t *testing.T) {
	t.Parallel()
	e, f := pushEnv(t)
	id, w := e.channel(f, "internal")
	f.clear()
	if c := e.hook("POST", msg(id, w, "sync")); c != 204 {
		t.Fatal("sync:", c)
	}
	if e.scalar(`SELECT confirmed_at IS NOT NULL FROM org_cal_channels WHERE calendar_ref='internal'`).(int64) != 1 {
		t.Fatal("sync did not confirm the channel")
	}
	if n := len(f.writes("GET", "/events")); n != 0 {
		t.Fatal("a sync message pulled", n)
	}
	if c := e.hook("POST", msg(id, w, "exists")); c != 204 {
		t.Fatal("exists:", c)
	}
	if n := len(f.writes("GET", "/calendars/internal/events")); n != 1 {
		t.Fatal("dirty calendar not pulled:", n)
	}
	if n := len(f.writes("GET", "/calendars/external/events")); n != 0 {
		t.Fatal("pulled a clean calendar:", n)
	}
	if e.scalar(`SELECT last_message_at IS NOT NULL FROM org_cal_channels WHERE calendar_ref='internal'`).(int64) != 1 {
		t.Fatal("last message not recorded")
	}
}

func TestOrgPushHookRefusesForgeriesQuietly(t *testing.T) {
	t.Parallel()
	e, f := pushEnv(t)
	id, w := e.channel(f, "internal")
	f.clear()
	bad := map[string]map[string]string{
		"wrong token":    msg(id, orgWatch{Resource: w.Resource, Token: w.Token + "x"}, "exists"),
		"wrong resource": msg(id, orgWatch{Resource: "res-external", Token: w.Token}, "exists"),
		"unknown id":     msg("odcal-nope", w, "exists"),
		"no token":       msg(id, orgWatch{Resource: w.Resource}, "exists"),
	}
	for name, h := range bad {
		if c := e.hook("POST", h); c != 204 {
			t.Errorf("%s: %d", name, c)
		}
	}
	if c := e.hook("POST", map[string]string{}); c != 400 {
		t.Error("no headers:", c)
	}
	if c := e.hook("GET", msg(id, w, "exists")); c != 405 {
		t.Error("GET:", c)
	}
	f.mu.Lock()
	n := len(f.requests)
	f.mu.Unlock()
	if n != 0 {
		t.Fatal("a forged message reached Google", n)
	}
	if e.scalar(`SELECT count(*) FROM org_cal_channels WHERE last_message_at IS NOT NULL OR confirmed_at IS NOT NULL`).(int64) != 0 {
		t.Fatal("a forged message changed stored data")
	}
}

func TestOrgPushRenewsWithOverlapThenStopsTheOld(t *testing.T) {
	t.Parallel()
	e, f := pushEnv(t)
	oldID, oldW := e.channel(f, "events")
	f.clear()
	e.syncOrg(6*24*time.Hour + time.Hour) // under a day left
	newID, newW := e.channel(f, "events")
	if newID == oldID || newW.Token == oldW.Token || len(f.writes("POST", "/events/watch")) != 5 {
		t.Fatal("not renewed", newID, oldID)
	}
	// Both are accepted during the overlap.
	f.clear()
	if e.hook("POST", msg(oldID, oldW, "exists")) != 204 || len(f.writes("GET", "/calendars/events/events")) != 1 {
		t.Fatal("old channel refused during the overlap")
	}
	e.syncOrg(6 * time.Minute)
	f.mu.Lock()
	stopped := strings.Join(f.stopped, ",")
	f.mu.Unlock()
	if !strings.Contains(stopped, oldID) {
		t.Fatal("old channel not stopped:", stopped)
	}
	f.clear()
	e.hook("POST", msg(oldID, oldW, "exists"))
	if len(f.writes("GET", "/calendars/events/events")) != 0 {
		t.Fatal("a stopped channel still pulls")
	}
}

func TestOrgPushFailureKeepsPullingAndIsReported(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t, func(c *Config) { c.AppURL = "https://dash.example.org" })
	f.failWatch = "push.webhookUrlUnauthorized"
	e.syncOrg(0)
	s := e.mustOK(e.get("/api/settings/org-google/status", e.owner()))
	if s.at("push", "reason") != "unverified_domain" || s.at("lastSyncError") != nil {
		t.Fatal(string(s.Raw))
	}
	if len(f.writes("GET", "/calendars/internal/events")) == 0 {
		t.Fatal("the pull stopped")
	}
}

func TestOrgPushOffOnLocalOrWhenDisabled(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	e.syncOrg(0)
	if len(f.writes("POST", "/events/watch")) != 0 {
		t.Fatal("watched with a localhost APP_URL")
	}
	if r := e.mustOK(e.get("/api/settings/org-google/status", e.owner())); r.at("push", "enabled") != false || r.at("push", "reason") != "local" {
		t.Fatal(string(r.Raw))
	}
	e2, f2 := orgGoogleEnv(t, func(c *Config) { c.AppURL, c.OrgCalendarPushOff = "https://dash.example.org", true })
	e2.syncOrg(0)
	if len(f2.writes("POST", "/events/watch")) != 0 {
		t.Fatal("watched with ORG_CALENDAR_PUSH=off")
	}
	if r := e2.mustOK(e2.get("/api/settings/org-google/status", e2.owner())); r.at("push", "reason") != "off" {
		t.Fatal(string(r.Raw))
	}
}

func TestOrgPushAddressChangeReopensChannels(t *testing.T) {
	t.Parallel()
	e, f := pushEnv(t)
	old, _ := e.channel(f, "internal")
	e.srv.cfg.AppURL = "https://officers.example.org"
	e.syncOrg(time.Minute)
	id, w := e.channel(f, "internal")
	if id == old || w.Address != "https://officers.example.org/api/hooks/google-calendar" {
		t.Fatal("not re-created for the new address", w)
	}
}

func TestOrgPushDisconnectStopsChannelsFirst(t *testing.T) {
	t.Parallel()
	e, f := pushEnv(t)
	e.mustOK(e.do("DELETE", "/api/settings/org-google", nil, e.owner()))
	f.mu.Lock()
	n, left := len(f.stopped), len(f.watched)
	f.mu.Unlock()
	if n != 5 || left != 0 {
		t.Fatal("stopped", n, "left", left)
	}
	if e.scalar(`SELECT count(*) FROM org_cal_channels`).(int64) != 0 {
		t.Fatal("channels kept after disconnect")
	}
}

func TestRobotsAndHookPassCloudflareAccess(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]bool{orgHookPath: true, orgHookPath + "/": true, "/robots.txt": true, "/api/hooks/google-calendar-x": false, "/api/hooks/": false, "/api/hooks": false} {
		if accessBypass(p) != want {
			t.Errorf("accessBypass(%q) = %v", p, !want)
		}
	}
	verifier, err := NewAccessVerifier("test-team.cloudflareaccess.com", "expected-aud", "service-aud")
	if err != nil {
		t.Fatal(err)
	}
	verifier.client.Transport = accessTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	e := newEnv(t, func(c *Config) { c.Access = verifier })
	if c := e.hook("POST", map[string]string{}); c != 400 {
		t.Fatal("hook behind Access:", c)
	}
	r := httptest.NewRequest("GET", "/robots.txt", nil)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") || !strings.Contains(w.Body.String(), "Allow: /api/hooks/google-calendar") {
		t.Fatal("robots:", w.Code, w.Header(), w.Body.String())
	}
	r = httptest.NewRequest("POST", "/api/hooks/google-calendar-x", nil)
	w = httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("lookalike passed Access:", w.Code)
	}
}
