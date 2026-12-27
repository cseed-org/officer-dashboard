package api

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const (
	botSettingsPath   = "/api/bot/settings"
	ownerSettingsPath = "/api/settings/discord-bot"
	nothingSaved      = `{"revision":0,"settings":{}}`
)

func botID(n int) string { return fmt.Sprintf("1000000000000000%02d", n) }

func botSettingsToken(e *testEnv, by actor, scopes ...string) (id string, bot actor) {
	e.t.Helper()
	r := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "Discord bot", "scopes": append(scopes, "bot:settings"), "expiresInDays": 30}, by))
	return r.str("token", "id"), bearer(r.str("plaintext"))
}

func (e *testEnv) wantBotSettings(when, want string, bot actor) {
	e.t.Helper()
	if got := strings.TrimSpace(string(e.mustOK(e.get(botSettingsPath, bot)).Raw)); got != want {
		e.t.Errorf("%s: got %s, want %s", when, got, want)
	}
}

func (e *testEnv) saveBot(revision int, settings any, who actor) reply {
	e.t.Helper()
	return e.do("PUT", ownerSettingsPath, map[string]any{"revision": revision, "settings": settings}, who)
}

func TestBotSettingsSavedAndRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tokenID, bot := botSettingsToken(e, e.owner())
	e.wantBotSettings("never saved", nothingSaved, bot)
	if r := e.mustOK(e.get(ownerSettingsPath, e.owner())); r.Body["updatedAt"] != nil || r.Body["updatedBy"] != nil {
		t.Errorf("never saved, yet: %s", r.Raw)
	}

	all := map[string]any{"memberRoleId": botID(1), "builderRoleId": botID(2), "mentorRoleId": botID(3), "officerRoleId": botID(4), "officerChannelId": botID(5),
		"officerChannelViewerIds": []string{botID(6)}, "mentionChannelIds": []string{botID(7), botID(8)}, "practiceMode": true}
	r := e.mustOK(e.saveBot(0, all, e.owner()))
	if r.Body["revision"] != float64(1) || r.Body["updatedAt"] == nil || r.str("updatedBy") == "" {
		t.Errorf("first save: %s", r.Raw)
	}
	e.wantBotSettings("all of them", `{"revision":1,"settings":{"memberRoleId":"`+botID(1)+`","builderRoleId":"`+botID(2)+`","mentorRoleId":"`+botID(3)+`","officerRoleId":"`+botID(4)+
		`","officerChannelId":"`+botID(5)+`","officerChannelViewerIds":["`+botID(6)+`"],"mentionChannelIds":["`+botID(7)+`","`+botID(8)+`"],"practiceMode":true}}`, bot)

	// Null and missing are the same; an empty list and a clear false are values. Fields nobody knows are dropped.
	some := map[string]any{"memberRoleId": nil, "mentionChannelIds": []string{}, "officerChannelViewerIds": nil, "practiceMode": false, "guildId": botID(9), "token": "sample"}
	e.mustOK(e.saveBot(1, some, e.owner()))
	const second = `{"revision":2,"settings":{"mentionChannelIds":[],"practiceMode":false}}`
	e.wantBotSettings("some of them", second, bot)

	// The same again is no change.
	audits := e.scalar(`SELECT count(*) FROM audit_log`)
	e.mustOK(e.saveBot(2, some, e.owner()))
	e.wantBotSettings("saved again", second, bot)
	if n := e.scalar(`SELECT count(*) FROM audit_log`); n != audits {
		t.Errorf("a save without a change left an audit entry")
	}

	e.mustOK(e.saveBot(2, map[string]any{}, e.owner()))
	e.wantBotSettings("back to setup", `{"revision":3,"settings":{}}`, bot)
	if used := e.scalar(`SELECT last_used_at FROM service_tokens WHERE id=?`, tokenID); used != nil {
		t.Errorf("a read stamped last_used_at: %v", used)
	}
}

func TestBotSettingsAudit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustOK(e.saveBot(0, map[string]any{"memberRoleId": botID(1)}, e.owner()))
	e.mustOK(e.saveBot(1, map[string]any{"memberRoleId": botID(2)}, e.owner()))
	const which = ` FROM audit_log WHERE action='discord_bot_settings.updated' AND actor_user_id='user-leadership'`
	if n := e.scalar(`SELECT count(*)` + which); n != int64(2) {
		t.Fatalf("%v audit entries, want 2", n)
	}
	last := which + ` AND json_extract(after_json,'$.revision')=2`
	if v := e.scalar(`SELECT json_extract(before_json,'$.settings.memberRoleId')` + last); v != botID(1) {
		t.Errorf("old value %v", v)
	}
	if v := e.scalar(`SELECT json_extract(after_json,'$.settings.memberRoleId')` + last); v != botID(2) {
		t.Errorf("new value %v", v)
	}
}

// Two owners with the page open: the second save is refused and changes nothing.
func TestBotSettingsOldRevision(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, bot := botSettingsToken(e, e.owner())
	e.mustOK(e.saveBot(0, map[string]any{"practiceMode": true}, e.owner()))
	for _, revision := range []int{0, 2} {
		expectStatus(t, fmt.Sprintf("revision %d", revision), e.saveBot(revision, map[string]any{"practiceMode": false}, e.owner()), 409)
	}
	e.wantBotSettings("the first save stays", `{"revision":1,"settings":{"practiceMode":true}}`, bot)
}

func TestBotSettingsRefusesBadValues(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, bot := botSettingsToken(e, e.owner())
	many := func(n int) []string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = botID(i + 10)
		}
		return ids
	}
	for name, settings := range map[string]any{
		"no object":               nil,
		"a list":                  []string{},
		"too short":               map[string]any{"memberRoleId": "1234567890123456"},
		"too long":                map[string]any{"memberRoleId": "123456789012345678901"},
		"more than 64 bits":       map[string]any{"memberRoleId": "18446744073709551616"},
		"zero":                    map[string]any{"memberRoleId": "00000000000000000"},
		"letters":                 map[string]any{"officerChannelId": "10000000000000000a"},
		"a number":                map[string]any{"officerChannelId": 100000000000000001},
		"empty":                   map[string]any{"officerRoleId": ""},
		"one role twice":          map[string]any{"memberRoleId": botID(1), "officerRoleId": botID(1)},
		"a bad ID in a list":      map[string]any{"mentionChannelIds": []string{botID(1), "general"}},
		"an ID twice in a list":   map[string]any{"officerChannelViewerIds": []string{botID(1), botID(2), botID(1)}},
		"21 IDs in a list":        map[string]any{"mentionChannelIds": many(21)},
		"a list that is a string": map[string]any{"mentionChannelIds": botID(1)},
		"a null in a list":        map[string]any{"mentionChannelIds": []any{nil}},
		"practice mode as text":   map[string]any{"practiceMode": "false"},
	} {
		expectStatus(t, name, e.saveBot(0, settings, e.owner()), 400)
	}
	expectStatus(t, "no settings", e.do("PUT", ownerSettingsPath, map[string]any{"revision": 0}, e.owner()), 400)
	expectStatus(t, "no revision", e.do("PUT", ownerSettingsPath, map[string]any{"settings": map[string]any{}}, e.owner()), 400)
	e.wantBotSettings("nothing was saved", nothingSaved, bot)
	// The largest ID, a full list, and one ID as both a role and a viewer are fine.
	e.mustOK(e.saveBot(0, map[string]any{"memberRoleId": "18446744073709551615", "mentionChannelIds": many(20), "officerChannelViewerIds": []string{"18446744073709551615"}}, e.owner()))
}

func TestBotSettingsPageIsForOwners(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, bot := botSettingsToken(e, e.owner())
	e.mustOK(e.do("PUT", "/api/subteams/team-coordination/permissions/manage_connections", nil, e.owner()))
	for name, c := range map[string]struct {
		who  actor
		want int
	}{
		"nobody": {anon, 401}, "an officer": {e.officer(), 403}, "Manage connections": {e.director(), 403},
		"the bot": {bot, 401}, "a builder": {e.portalLogin("lp-account-alex"), 401},
	} {
		expectStatus(t, name+" reads", e.get(ownerSettingsPath, c.who), c.want)
		expectStatus(t, name+" saves", e.saveBot(0, map[string]any{"practiceMode": false}, c.who), c.want)
	}
	for _, tool := range mcpTools {
		if strings.HasPrefix(tool.Path, ownerSettingsPath) || strings.HasPrefix(tool.Path, botSettingsPath) {
			t.Errorf("%s is a tool for agents", tool.Name)
		}
	}
	e.wantBotSettings("nothing was saved", nothingSaved, bot)
}

func TestBotSettingsTokenRefusals(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const permission = "/api/subteams/team-coordination/permissions/manage_connections"
	expectStatus(t, "a creator without Manage connections", e.post("/api/admin/tokens", map[string]any{"name": "Discord bot", "scopes": []string{"bot:settings"}}, e.director()), 403)
	e.mustOK(e.do("PUT", permission, nil, e.owner()))
	_, bot := botSettingsToken(e, e.director())
	for _, scope := range serviceScopes {
		if scope == "bot:settings" {
			continue
		}
		other := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": scope, "scopes": []string{scope}}, e.owner()))
		expectStatus(t, "a token for "+scope, e.get(botSettingsPath, bearer(other.str("plaintext"))), 403)
	}
	_, agent := connectAgent(t, e, "user-leadership", "Claude")
	expectStatus(t, "no token", e.get(botSettingsPath, anon), 401)
	expectStatus(t, "an unknown token", e.get(botSettingsPath, bearer("cseed_unknown")), 401)
	expectStatus(t, "an owner's session", e.get(botSettingsPath, e.owner()), 401)
	expectStatus(t, "a connected agent", e.get(botSettingsPath, bearer(agent.str("access_token"))), 401)
	expectStatus(t, "the role list without its scope", e.get(rolesPath, bot), 403)
	_, both := botSettingsToken(e, e.director(), "bot:launchpad-roles")
	e.wantBotSettings("a token with both scopes", nothingSaved, both)
	e.wantRoles("a token with both scopes", seededRoles, both)

	expectStatus(t, "take Manage connections away", e.do("DELETE", permission, nil, e.owner()), 204)
	expectStatus(t, "creator without Manage connections", e.get(botSettingsPath, bot), 403)
	e.mustOK(e.do("PUT", permission, nil, e.owner()))
	e.wantBotSettings("permission back", nothingSaved, bot)

	id, revoked := botSettingsToken(e, e.director())
	e.mustOK(e.do("DELETE", "/api/admin/tokens/"+id, nil, e.director()))
	expectStatus(t, "a revoked token", e.get(botSettingsPath, revoked), 401)
	e.clock = e.clock.Add(30*24*time.Hour + time.Second)
	expectStatus(t, "an expired token", e.get(botSettingsPath, bot), 401)
}

// The bot must never take a failure for "nothing is changed".
func TestBotSettingsDatabaseError(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, bot := botSettingsToken(e, e.owner())
	e.exec(`ALTER TABLE discord_bot_settings RENAME COLUMN settings TO gone`)
	r := e.get(botSettingsPath, bot)
	expectStatus(t, "broken query", r, 500)
	if _, ok := r.Body["settings"]; ok || r.Body["error"] == nil {
		t.Errorf("a database error answered %s", r.Raw)
	}
}
