package api

import (
	"maps"
	"strings"
	"testing"
	"time"
)

const reportPath = "/api/bot/settings/current"

// botValues are all eight settings, as the bot reports them.
func botValues(over map[string]any) map[string]any {
	v := map[string]any{"memberRoleId": botID(1), "builderRoleId": botID(2), "mentorRoleId": nil, "officerRoleId": botID(4), "officerChannelId": botID(5),
		"officerChannelViewerIds": []string{}, "mentionChannelIds": []string{botID(7)}, "practiceMode": true}
	maps.Copy(v, over)
	return v
}

func botReport(over map[string]any) map[string]any {
	r := map[string]any{"appliedRevision": nil, "refused": nil, "settings": botValues(nil), "setupSettings": botValues(nil)}
	maps.Copy(r, over)
	return r
}

func TestBotReportShownToOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tokenID, bot := botSettingsToken(e, e.owner())
	if r := e.mustOK(e.get(ownerSettingsPath, e.owner())); !strings.Contains(string(r.Raw), `"current":null`) {
		t.Errorf("no report yet: %s", r.Raw)
	}
	e.mustOK(e.saveBot(0, map[string]any{"memberRoleId": botID(9)}, e.owner()))
	audits := e.scalar(`SELECT count(*) FROM audit_log`)

	// What the dashboard doesn't know is neither refused nor kept.
	newer := botReport(map[string]any{"appliedRevision": 1, "settings": botValues(map[string]any{"memberRoleId": botID(9), "newer": "SENTINEL"}), "newer": "SENTINEL"})
	if r := e.mustOK(e.post(reportPath, newer, bot)); strings.TrimSpace(string(r.Raw)) != `{"ok":true}` {
		t.Errorf("answer: %s", r.Raw)
	}
	r := e.mustOK(e.get(ownerSettingsPath, e.owner()))
	const setup = `"builderRoleId":"100000000000000002","mentorRoleId":null,"officerRoleId":"100000000000000004","officerChannelId":"100000000000000005","officerChannelViewerIds":[],"mentionChannelIds":["100000000000000007"],"practiceMode":true}`
	want := `"current":{"appliedRevision":1,"refused":null,"settings":{"memberRoleId":"` + botID(9) + `",` + setup + `,"setupSettings":{"memberRoleId":"` + botID(1) + `",` + setup + `,"reportedAt":"` + isoMs(e.clock.UnixMilli()) + `"}`
	if !strings.Contains(string(r.Raw), want) {
		t.Errorf("got %s\nwant %s", r.Raw, want)
	}
	if n := e.scalar(`SELECT count(*) FROM discord_bot_report WHERE report LIKE '%SENTINEL%'`); n != int64(0) {
		t.Error("an unknown field was stored")
	}
	if used := e.scalar(`SELECT last_used_at FROM service_tokens WHERE id=?`, tokenID); used == nil {
		t.Error("a report didn't stamp last_used_at")
	}

	// The last report wins, and it changes nothing that was saved.
	for setting, shown := range map[string]string{"officerChannelId": `"officerChannelId"`, "somethingNew": "null"} {
		e.mustOK(e.post(reportPath, botReport(map[string]any{"refused": map[string]any{"revision": 1, "setting": setting}}), bot))
		r = e.mustOK(e.get(ownerSettingsPath, e.owner()))
		if want := `"current":{"appliedRevision":null,"refused":{"revision":1,"setting":` + shown + `}`; !strings.Contains(string(r.Raw), want) {
			t.Errorf("got %s\nwant %s", r.Raw, want)
		}
	}
	e.wantBotSettings("after the reports", `{"revision":1,"settings":{"memberRoleId":"`+botID(9)+`"}}`, bot)
	if n := e.scalar(`SELECT count(*) FROM audit_log`); n != audits {
		t.Error("a report left an audit entry")
	}
	if r := e.mustOK(e.saveBot(1, map[string]any{}, e.owner())); r.at("current") == nil {
		t.Errorf("a save lost the report: %s", r.Raw)
	}
}

func TestBotReportRefusals(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, bot := botSettingsToken(e, e.owner())
	without := func(key string) map[string]any { v := botValues(nil); delete(v, key); return v }
	many := make([]string, 21)
	for i := range many {
		many[i] = botID(i + 10)
	}
	for name, body := range map[string]any{
		"empty":                      map[string]any{},
		"a list":                     []string{},
		"a negative revision":        botReport(map[string]any{"appliedRevision": -1}),
		"a refusal without number":   botReport(map[string]any{"refused": map[string]any{"setting": "practiceMode"}}),
		"no settings":                botReport(map[string]any{"settings": nil}),
		"no setup":                   botReport(map[string]any{"setupSettings": "x"}),
		"a missing setting":          botReport(map[string]any{"settings": without("officerRoleId")}),
		"a bad ID":                   botReport(map[string]any{"settings": botValues(map[string]any{"memberRoleId": "@everyone"})}),
		"more than 64 bits":          botReport(map[string]any{"settings": botValues(map[string]any{"memberRoleId": "18446744073709551616"})}),
		"a list that is null":        botReport(map[string]any{"setupSettings": botValues(map[string]any{"mentionChannelIds": nil})}),
		"21 IDs":                     botReport(map[string]any{"setupSettings": botValues(map[string]any{"officerChannelViewerIds": many})}),
		"practice mode that is null": botReport(map[string]any{"settings": botValues(map[string]any{"practiceMode": nil})}),
	} {
		expectStatus(t, name, e.post(reportPath, body, bot), 400)
		e.clock = e.clock.Add(time.Minute)
	}
	if r := e.post(reportPath, botReport(map[string]any{"setupSettings": without("practiceMode")}), bot); !strings.Contains(string(r.Raw), "setupSettings.practiceMode") {
		t.Errorf("the answer doesn't name what is wrong: %s", r.Raw)
	}
	expectStatus(t, "too large", e.post(reportPath, botReport(map[string]any{"newer": strings.Repeat("x", 17<<10)}), bot), 413)

	other := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "roles", "scopes": []string{"bot:launchpad-roles"}}, e.owner()))
	expectStatus(t, "another scope", e.post(reportPath, botReport(nil), bearer(other.str("plaintext"))), 403)
	expectStatus(t, "an owner", e.post(reportPath, botReport(nil), e.owner()), 401)
	expectStatus(t, "nobody", e.post(reportPath, botReport(nil), anon), 401)
	if n := e.scalar(`SELECT count(*) FROM discord_bot_report`); n != int64(0) {
		t.Error("a refused report was stored")
	}
}

func TestBotReportRateLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, bot := botSettingsToken(e, e.owner())
	for range botReportsPerMinute {
		e.mustOK(e.post(reportPath, botReport(nil), bot))
	}
	if r := e.post(reportPath, botReport(nil), bot); r.Status != 429 || r.Header.Get("Retry-After") == "" {
		t.Errorf("one more: %d %s", r.Status, r.Raw)
	}
	e.wantBotSettings("reading goes on", nothingSaved, bot)
	e.clock = e.clock.Add(time.Minute)
	e.mustOK(e.post(reportPath, botReport(nil), bot))
}
