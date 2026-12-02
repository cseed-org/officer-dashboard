package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

func TestDiscordMessageSettingsDefaultsAndDelivery(t *testing.T) {
	e := newEnv(t)
	e.srv.Alerts().SetURL(e.cfg.Notifier.(*notify.Discord).URL)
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
					e.srv.Alerts().AlertFor(ctx, id, fmt.Sprintf("test-%d", len(e.webhooks.all())), "synthetic alert")
				}
			}
			before := len(e.webhooks.all())
			emit(m.ID)
			if len(e.webhooks.all()) != before+1 {
				t.Fatal("default should send")
			}
			if m.Locked != "" {
				expectStatus(t, "locked alert", e.do("PUT", discordSettingsPath, discordSettingsBody(map[string]bool{m.ID: false}), e.owner()), 400)
				return
			}
			setDiscordSettings(e, map[string]bool{m.ID: false})
			emit(m.ID)
			if len(e.webhooks.all()) != before+1 {
				t.Fatal("disabled message sent")
			}
			other := "request.held"
			if m.ID == other {
				other = "request.submitted"
			}
			emit(other)
			if len(e.webhooks.all()) != before+2 {
				t.Fatal("disabling a message also suppressed another")
			}
			setDiscordSettings(e, map[string]bool{m.ID: true})
			emit(m.ID)
			if len(e.webhooks.all()) != before+3 {
				t.Fatal("re-enabling did not restore sending")
			}
		})
	}
}

func TestDiscordSettingsRejectLockedAndMalformedChangesAtomically(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"host.backup.blocked", "host.update.rollback-failed", "unknown-key"} {
		body := discordSettingsBody(map[string]bool{"request.submitted": false, id: false})
		expectStatus(t, id, e.do("PUT", discordSettingsPath, body, e.owner()), 400)
	}
	expectStatus(t, "null setting", e.do("PUT", discordSettingsPath, map[string]any{"messages": map[string]any{"request.submitted": nil}}, e.owner()), 400)
	if n := e.scalar("SELECT count(*) FROM discord_message_settings"); n != int64(0) {
		t.Fatal("a rejected setting was written")
	}
	setDiscordSettings(e, map[string]bool{"request.submitted": false, discordInvite: false})
	setDiscordSettings(e, map[string]bool{discordInvite: false})
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE entity_type='discord_message' AND actor_user_id='user-leadership'
		AND json_extract(before_json,'$.enabled')=1 AND json_extract(after_json,'$.enabled')=0`); n != int64(2) {
		t.Fatalf("expected two changed settings audited by the owner, got %v", n)
	}
}

func TestDiscordChannelTestSendsOneLabeledSample(t *testing.T) {
	var messages webhookLog
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		messages.add(body)
		if r.Method != "POST" || r.URL.Query().Get("wait") != "true" {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"test-message"}`)
	}))
	defer hook.Close()
	e := newEnv(t, func(c *Config) { c.Alerts = notify.NewAlerter(hook.URL, nil) })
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
	purchaseAction("deny")
	if len(dm.sent) != 1 {
		t.Fatal("turning on approved also enabled declined")
	}
	setTeam("team-events", "team-design")
	checkDM(1, "added to Design", "handle design requests", "/settings#teams")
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
	checkDM(4, "removed from Design", "handle design requests", "/settings#teams")
	dm.err = &notify.DMError{Status: 403, Code: 50007, Msg: "private response"}
	purchaseAction("approve")
	if len(dm.sent) != 5 {
		t.Fatal("failed DM affected other deliveries")
	}
}

func TestDiscordInvitationsCanFallBackToLinkAndNotifyInviterOnlyOnce(t *testing.T) {
	dm := &fakeDM{}
	e := discordEnv(t, `{"id":"`+inviteeID+`","username":"alex","global_name":"Alex"}`, nil)
	e.cfg.DM = dm
	e.srv = New(e.cfg)
	e.h = e.srv.Handler()
	setDiscordSettings(e, map[string]bool{discordInvite: false, discordInviteAccepted: true})
	invite := e.mustOK(e.post("/api/invites", inviteBody("dm"), e.director()))
	if invite.str("dm", "status") != "skipped" || invite.str("link") == "" || len(dm.sent) != 0 {
		t.Fatal("disabling invite DMs should leave link delivery available")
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
