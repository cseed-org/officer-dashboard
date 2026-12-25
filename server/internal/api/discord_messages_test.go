package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/notify"
)

const discordSettingsPath = "/api/settings/discord-messages"

func discordSettingsBody(settings map[string]bool) map[string]any {
	return map[string]any{"messages": settings}
}

func setDiscordSettings(e *testEnv, settings map[string]bool) {
	e.t.Helper()
	e.mustOK(e.do("PUT", discordSettingsPath, discordSettingsBody(settings), e.owner()))
}

// discordHook is a Discord webhook that records only real deliveries: POSTs with
// wait=true. Other local processes sometimes probe loopback ports with HEAD /, and
// those must not count as messages.
func discordHook(t *testing.T) (*webhookLog, string) {
	t.Helper()
	var messages webhookLog
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Query().Get("wait") != "true" {
			w.WriteHeader(400)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		messages.add(body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"test-message"}`)
	}))
	t.Cleanup(hook.Close)
	return &messages, hook.URL
}

func TestDiscordMessageSettingsDefaultsAndDelivery(t *testing.T) {
	t.Parallel()
	hooks, url := discordHook(t)
	e := newEnv(t, func(c *Config) { c.Notifier = notify.NewDiscord(url) })
	e.srv.Alerts().SetURL(url)
	ctx := context.Background()
	route := e.mustOK(e.get(discordSettingsPath, e.owner()))
	seen := map[string]bool{}
	for _, item := range route.list("messages") {
		m := item.(map[string]any)
		id := m["id"].(string)
		on := m["enabled"].(bool)
		if seen[id] || on == (strings.HasSuffix(id, ".dm") && id != discordInvite) {
			t.Fatalf("duplicate or wrong default for %s: %v", id, on)
		}
		seen[id] = true
	}

	for _, message := range discordMessages {
		if message.Destination != "channel" {
			continue
		}
		t.Run(message.ID, func(t *testing.T) {
			m := message
			emit := func(id string) {
				if strings.HasPrefix(id, "request.") {
					e.srv.sendPurchaseNotice(ctx, id, notify.Event{Type: id}, "http://localhost:8090/finance")
				} else {
					// Distinct cooldown keys let each send exercise the settings gate.
					e.srv.Alerts().AlertFor(ctx, id, fmt.Sprintf("test-%d", len(hooks.all())), "synthetic alert")
				}
			}
			before := len(hooks.all())
			emit(m.ID)
			if len(hooks.all()) != before+1 {
				t.Fatal("default should send")
			}
			setDiscordSettings(e, map[string]bool{m.ID: false})
			emit(m.ID)
			if len(hooks.all()) != before+1 {
				t.Fatal("disabled message sent")
			}
			other := "request.held"
			if m.ID == other {
				other = "request.submitted"
			}
			emit(other)
			if len(hooks.all()) != before+2 {
				t.Fatal("disabling a message also suppressed another")
			}
			setDiscordSettings(e, map[string]bool{m.ID: true})
			emit(m.ID)
			if len(hooks.all()) != before+3 {
				t.Fatal("re-enabling did not restore sending")
			}
		})
	}
}

func TestDiscordSettingsRejectMalformedChangesAtomically(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	body := discordSettingsBody(map[string]bool{"request.submitted": false, "unknown-key": false})
	expectStatus(t, "unknown-key", e.do("PUT", discordSettingsPath, body, e.owner()), 400)
	expectStatus(t, "null setting", e.do("PUT", discordSettingsPath, map[string]any{"messages": map[string]any{"request.submitted": nil}}, e.owner()), 400)
	if n := e.scalar("SELECT count(*) FROM discord_message_settings"); n != int64(0) {
		t.Fatal("a rejected setting was written")
	}
	setDiscordSettings(e, map[string]bool{"request.submitted": false, "request.held": false})
	setDiscordSettings(e, map[string]bool{"request.held": false})
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE entity_type='discord_message' AND actor_user_id='user-leadership'
		AND json_extract(before_json,'$.enabled')=1 AND json_extract(after_json,'$.enabled')=0`); n != int64(2) {
		t.Fatalf("expected two changed settings audited by the owner, got %v", n)
	}
	if name := e.scalar(`SELECT json_extract(after_json,'$.name') FROM audit_log WHERE entity_type='discord_message' AND entity_id='request.held'`); name != "Purchase held" {
		t.Fatalf("the audit entry names the message %v", name)
	}
}

func TestDiscordChannelTestSendsOneLabeledSample(t *testing.T) {
	t.Parallel()
	messages, url := discordHook(t)
	e := newEnv(t, func(c *Config) { c.Alerts = notify.NewAlerter(url, nil) })
	setDiscordSettings(e, map[string]bool{"request.submitted": false})
	r := e.mustOK(e.post(discordSettingsPath+"/request.submitted/test", nil, e.owner()))
	got := messages.all()
	if r.at("ok") != true || len(got) != 1 || !strings.HasPrefix(got[0]["content"].(string), "TEST: Purchase submitted") {
		t.Fatalf("test response=%s messages=%v", r.Raw, got)
	}
	expectStatus(t, "DM test", e.post(discordSettingsPath+"/"+discordInvite+"/test", nil, e.owner()), 404)
	expectStatus(t, "host test", e.post(discordSettingsPath+"/host.backup.blocked/test", nil, e.owner()), 404)
}

func TestDiscordOptionalPurchaseAndTeamDMs(t *testing.T) {
	t.Parallel()
	dm := &fakeDM{}
	e := newEnv(t, func(c *Config) { c.DM = dm })
	priya := e.officer()
	lead := e.owner()
	wantRecipient := e.scalar("SELECT discord_id FROM users WHERE id='user-priya'")
	purchaseAction := func(action string) string {
		id := e.mustOK(e.post("/api/requests", with(purchase, "submit", true), priya)).str("request", "id")
		e.mustOK(e.post("/api/requests/"+id+"/"+action, map[string]any{"comment": "comment stays in the dashboard"}, e.director()))
		e.srv.WaitBackground()
		return id
	}
	setTeam := func(teams ...string) {
		e.mustOK(e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": teams}, lead))
		e.srv.WaitBackground()
	}
	checkDM := func(index int, parts ...string) {
		t.Helper()
		if len(dm.sent) != index+1 || dm.sent[index].to != wantRecipient {
			t.Fatalf("unexpected recipients or count: %v", dm.sent)
		}
		for _, part := range parts {
			if !strings.Contains(dm.sent[index].content, part) {
				t.Fatalf("message missing %q: %s", part, dm.sent[index].content)
			}
		}
		if strings.Contains(dm.sent[index].content, "comment stays in the dashboard") {
			t.Fatal("decision comment leaked")
		}
	}

	purchaseAction("approve")
	setTeam("team-events")
	if len(dm.sent) != 0 {
		t.Fatal("optional messages must default off")
	}

	setDiscordSettings(e, map[string]bool{discordPurchaseOK: true, discordTeamAdded: true})
	approved := purchaseAction("approve")
	checkDM(0, "was approved", requestPage(approved))
	// Sending a request back from fulfilling to approved is not a new decision.
	e.mustOK(e.post("/api/requests/"+approved+"/transition", map[string]any{"to": "fulfilling"}, e.director()))
	e.mustOK(e.post("/api/requests/"+approved+"/transition", map[string]any{"to": "approved"}, e.director()))
	e.srv.WaitBackground()
	if len(dm.sent) != 1 {
		t.Fatalf("moving back to approved sent another DM: %v", dm.sent)
	}
	purchaseAction("deny")
	if len(dm.sent) != 1 {
		t.Fatal("turning on approved also enabled declined")
	}
	setTeam("team-events", "team-design")
	checkDM(1, "added to Design", "handle design requests", "/settings#profile")
	setTeam("team-events", "team-design")
	if len(dm.sent) != 2 {
		t.Fatal("unchanged team sent another message")
	}
	setTeam("team-events")
	if len(dm.sent) != 2 {
		t.Fatal("turning on added also enabled removed")
	}

	setDiscordSettings(e, map[string]bool{discordPurchaseNo: true, discordTeamRemoved: true})
	declined := purchaseAction("deny")
	checkDM(2, "was declined", requestPage(declined))
	setTeam("team-events", "team-design")
	setTeam("team-events")
	checkDM(4, "removed from Design", "handle design requests", "/settings#profile")
	// Declining your own request is allowed, but it is not news to you.
	own := e.mustOK(e.post("/api/requests", with(purchase, "submit", true), e.director())).str("request", "id")
	e.mustOK(e.post("/api/requests/"+own+"/deny", map[string]any{"comment": "withdrawn"}, e.director()))
	e.srv.WaitBackground()
	if len(dm.sent) != 5 {
		t.Fatalf("declining your own request sent a DM: %v", dm.sent[5:])
	}
	dm.err = &notify.DMError{Status: 403, Code: 50007, Msg: "private response"}
	purchaseAction("approve")
	if len(dm.sent) != 5 {
		t.Fatal("failed DM affected other deliveries")
	}
}

func TestDiscordInvitationsCanFallBackToLinkAndNotifyInviterOnlyOnce(t *testing.T) {
	t.Parallel()
	dm := &fakeDM{}
	e := discordEnv(t, `{"id":"`+inviteeID+`","username":"alex","global_name":"Alex"}`, nil)
	e.cfg.DM = dm
	e.srv = New(e.cfg)
	e.h = e.srv.Handler()
	// The invitation switch also accepts muting; link delivery remains available.
	setDiscordSettings(e, map[string]bool{discordInvite: false})
	setDiscordSettings(e, map[string]bool{discordInviteAccepted: true})
	invite := e.mustOK(e.post("/api/invites", inviteBody("link"), e.director()))
	if invite.str("dm", "status") != "skipped" || invite.str("link") == "" || len(dm.sent) != 0 {
		t.Fatal("link delivery should not send an invitation DM")
	}
	for range 2 {
		signInAsInvitee(t, e, "invite="+invite.str("token"))
		e.srv.WaitBackground()
	}
	wantRecipient := e.scalar("SELECT discord_id FROM users WHERE id='user-director'")
	if len(dm.sent) != 1 || dm.sent[0].to != wantRecipient ||
		!strings.Contains(dm.sent[0].content, "Alex Chen accepted") ||
		!strings.Contains(dm.sent[0].content, "/officers") ||
		strings.Contains(dm.sent[0].content, invite.str("token")) {
		t.Fatalf("incorrect recipient, content or count for invite acceptance (%d messages)", len(dm.sent))
	}
}

func TestMutedInvitationDMFallsBackToLink(t *testing.T) {
	t.Parallel()
	dm := &fakeDM{}
	e := discordEnv(t, `{"id":"`+inviteeID+`","username":"alex","global_name":"Alex"}`, nil)
	e.cfg.DM = dm
	e.srv = New(e.cfg)
	e.h = e.srv.Handler()
	setDiscordSettings(e, map[string]bool{discordInvite: false})
	invite := e.mustOK(e.post("/api/invites", inviteBody("dm"), e.director()))
	if invite.str("dm", "status") != "skipped" || invite.str("link") == "" || len(dm.sent) != 0 {
		t.Fatal("muted invitation did not fall back to link")
	}
}

func TestDiscordTeamDMsCompareStoredTeamsAndSkipSelfChanges(t *testing.T) {
	t.Parallel()
	dm := &fakeDM{}
	e := newEnv(t, func(c *Config) { c.DM = dm })
	setDiscordSettings(e, map[string]bool{discordTeamAdded: true, discordTeamRemoved: true})
	ctx := context.Background()
	q := e.db.Read()
	priya, err := q.UserByID(ctx, "user-priya")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := q.UserByID(ctx, "user-leadership")
	if err != nil {
		t.Fatal(err)
	}

	// Someone assigned Events before Priya ever saved a profile.
	e.exec(`DELETE FROM officer_profiles WHERE user_id='user-priya'`)
	e.exec(`DELETE FROM officer_subteams WHERE user_id='user-priya'`)
	e.exec(`INSERT INTO officer_subteams(user_id, subteam_id) VALUES('user-priya','team-events')`)
	c := &Ctx{S: e.srv, R: httptest.NewRequest("PUT", "/api/me/profile", nil), User: owner}
	got, err := c.savedTeamDMs(q, priya, []string{"team-events"})
	if err != nil || len(got) != 0 {
		t.Fatalf("first save with the assigned team: %v %v", got, err)
	}
	got, err = c.savedTeamDMs(q, priya, []string{"team-events", "team-design"})
	if err != nil || len(got) != 1 || !strings.Contains(got[0].content, "added to Design") {
		t.Fatalf("only the new team should be announced: %v %v", got, err)
	}

	// The first profile save itself sends nothing for teams Priya already had.
	e.mustOK(e.do("PUT", "/api/me/profile", map[string]any{"phone": "2065550100", "birthday": "01-15", "subteamIds": []string{"team-events"}}, e.officer()))
	e.srv.WaitBackground()
	if len(dm.sent) != 0 {
		t.Fatalf("first profile save sent %v", dm.sent)
	}

	// An officer who changes their own teams is not told about it.
	self := &Ctx{S: e.srv, R: httptest.NewRequest("PATCH", "/api/officers/user-priya", nil), User: priya}
	if got := self.teamChangeDMs(q, priya.DiscordID, []string{"team-events"}, []string{"team-design"}); len(got) != 0 {
		t.Fatalf("self change built DMs: %v", got)
	}
	e.mustOK(e.do("PATCH", "/api/officers/user-leadership", map[string]any{"subteamIds": []string{"team-design"}}, e.owner()))
	e.srv.WaitBackground()
	if len(dm.sent) != 0 {
		t.Fatalf("owner's change to their own teams sent %v", dm.sent)
	}
	// Someone else's change still notifies.
	e.mustOK(e.do("PATCH", "/api/officers/user-priya", map[string]any{"subteamIds": []string{"team-events", "team-design"}}, e.owner()))
	e.srv.WaitBackground()
	if len(dm.sent) != 1 || dm.sent[0].to != priya.DiscordID {
		t.Fatalf("change by another officer: %v", dm.sent)
	}
}

func TestDiscordSettingReadErrorFallsBackToDefault(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	e.exec(`DROP TABLE discord_message_settings`)
	if !e.srv.discordEnabled(ctx, "request.submitted") {
		t.Error("a read error muted a default-on message")
	}
	if !e.srv.discordEnabled(ctx, "drive-quota") {
		t.Error("a read error muted a default-on alert")
	}
	if e.srv.discordEnabled(ctx, discordPurchaseOK) {
		t.Error("a read error opted someone in to an optional DM")
	}
}

func TestEveryDiscordMessageCanBeMuted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, m := range discordMessages {
		setDiscordSettings(e, map[string]bool{m.ID: false})
		if e.srv.discordEnabled(context.Background(), m.ID) {
			t.Errorf("%s still enabled", m.ID)
		}
		setDiscordSettings(e, map[string]bool{m.ID: true})
		if !e.srv.discordEnabled(context.Background(), m.ID) {
			t.Errorf("%s still muted", m.ID)
		}
	}
}

func TestDiscordTeamDeleteDMsAreBuiltBeforeTheDeleteAndSentOnlyAfterCommit(t *testing.T) {
	t.Parallel()
	dm := &fakeDM{}
	e := newEnv(t, func(c *Config) { c.DM = dm })
	setDiscordSettings(e, map[string]bool{discordTeamAdded: true, discordTeamRemoved: true})
	priya := e.scalar("SELECT discord_id FROM users WHERE id='user-priya'").(string)
	director := e.scalar("SELECT discord_id FROM users WHERE id='user-director'").(string)
	// Priya's only team is Design; user-director is also on Events.
	e.exec(`DELETE FROM officer_subteams WHERE subteam_id='team-design' OR user_id IN ('user-priya','user-director')`)
	e.exec(`INSERT INTO officer_subteams(user_id, subteam_id) VALUES('user-priya','team-design'),('user-director','team-design'),('user-director','team-events')`)

	// A delete that fails sends nothing, although the messages were already built.
	if r := e.do("DELETE", "/api/subteams/team-design", nil, e.owner()); r.Status < 400 {
		t.Fatalf("deleting a team with people and no reassignment: %d %s", r.Status, r.Raw)
	}
	e.srv.WaitBackground()
	if len(dm.sent) != 0 {
		t.Fatalf("a failed delete sent %v", dm.sent)
	}

	expectStatus(t, "delete", e.do("DELETE", "/api/subteams/team-design?reassignTo=team-events", nil, e.owner()), 204)
	e.srv.WaitBackground()
	got := map[string][]string{}
	for _, m := range dm.sent {
		got[m.to] = append(got[m.to], m.content)
	}
	has := func(to, part string) bool {
		return slices.ContainsFunc(got[to], func(c string) bool { return strings.Contains(c, part) })
	}
	// Design's permissions are only readable before the delete, so they show the DMs were built first.
	if len(got[priya]) != 2 || !has(priya, "removed from Design (handle design requests)") || !has(priya, "added to Events") {
		t.Fatalf("Priya, whose only team was Design: %v", got[priya])
	}
	if len(got[director]) != 1 || !has(director, "removed from Design (handle design requests)") {
		t.Fatalf("the director, who keeps Events: %v", got[director])
	}
	if len(dm.sent) != 3 {
		t.Fatalf("unexpected recipients: %v", dm.sent)
	}
}

// The alert is about emails an owner took over, not the group (accesssync TakeOver).
func TestTheTakeOverMessageIsAboutEmails(t *testing.T) {
	t.Parallel()
	m, ok := discordMessageByID("access-sync-taken-over")
	if !ok || !strings.Contains(m.Label, "emails") || strings.Contains(m.Label+m.Description, "took over the configured") {
		t.Fatalf("message = %+v", m)
	}
}
