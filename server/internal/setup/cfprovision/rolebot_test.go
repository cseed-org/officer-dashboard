package cfprovision

import (
	"context"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/setup/cfapi"
	"officerdashboard/internal/setup/cffake"
	"officerdashboard/internal/setup/plan"
)

// The Discord role bot adds one path and one token to the services application. Both are a note;
// whatever else differs there is still drift.
func TestRoleBotOnTheServicesApplication(t *testing.T) {
	type obj = map[string]any
	const line = "access.app." + plan.AppServices
	firstPolicy := func(app obj) obj { return app["policies"].([]any)[0].(obj) }
	include := func(rules ...any) func(obj) {
		return func(app obj) { p := firstPolicy(app); p["include"] = append(p["include"].([]any), rules...) }
	}
	otherToken := obj{"service_token": obj{"token_id": "st-other"}}
	for _, tc := range []struct {
		name   string
		base   func() map[string]cffake.Response
		edit   func(app obj)
		kind   plan.Kind
		detail string
	}{
		{"without the bot", cffake.Complete, nil, plan.OK, ""},
		{"path and token", cffake.WithRoleBot, nil, plan.OK, "Discord role bot's service token"},
		{"path only", cffake.Complete, func(app obj) { cffake.AddDestinations(app, cffake.RoleBotPath) }, plan.OK, "also covers " + cffake.RoleBotPath},
		{"another path", cffake.Complete, func(app obj) { cffake.AddDestinations(app, cffake.Host+"/api/orgcal") }, plan.Drift, "along with " + cffake.Host + "/api/orgcal;"},
		{"another path as well", cffake.WithRoleBot, func(app obj) { cffake.AddDestinations(app, cffake.Host+"/api/orgcal") }, plan.Drift, "along with " + cffake.Host + "/api/orgcal;"},
		{"a longer path", cffake.Complete, func(app obj) { cffake.AddDestinations(app, cffake.RoleBotPath+"/launchpad-roles") }, plan.Drift, "along with"},
		{"a lookalike path", cffake.Complete, func(app obj) { cffake.AddDestinations(app, cffake.RoleBotPath+"s") }, plan.Drift, "along with"},
		{"the path on another host", cffake.Complete, func(app obj) { cffake.AddDestinations(app, "other.example.org/api/bot") }, plan.Drift, "along with"},
		{"the path instead of a documented one", cffake.WithRoleBot, func(app obj) {
			app["destinations"] = app["destinations"].([]any)[1:]
		}, plan.Drift, "matched by its name"},
		{"token without the path", cffake.WithRoleBot, func(app obj) {
			app["destinations"] = app["destinations"].([]any)[:2]
		}, plan.Drift, "service token " + cffake.RoleBotTokenID},
		{"a token of another name", cffake.WithRoleBot, func(app obj) {
			p := firstPolicy(app)
			p["include"] = []any{p["include"].([]any)[0], otherToken}
		}, plan.Drift, "service token st-other"},
		{"a third token", cffake.WithRoleBot, include(otherToken), plan.Drift, "service token st-other"},
		{"the bot's token instead of the services one", cffake.WithRoleBot, func(app obj) {
			firstPolicy(app)["include"] = []any{cffake.RoleBotToken()}
		}, plan.Drift, "docs ask for service token"},
		{"Everyone", cffake.WithRoleBot, include(obj{"everyone": obj{}}), plan.Drift, "Everyone"},
		{"a group", cffake.WithRoleBot, include(obj{"group": obj{"id": "g-officers"}}), plan.Drift, "group g-officers"},
		{"any valid token", cffake.WithRoleBot, include(obj{"any_valid_service_token": obj{}}), plan.Drift, "another selector"},
		{"an Allow policy", cffake.WithRoleBot, func(app obj) { firstPolicy(app)["decision"] = "allow" }, plan.Drift, "no non_identity policy"},
		{"a Bypass policy", cffake.WithRoleBot, func(app obj) { firstPolicy(app)["decision"] = "bypass" }, plan.Drift, "no non_identity policy"},
		{"a policy of its own", cffake.WithRoleBot, func(app obj) {
			p := firstPolicy(app)
			p["include"] = p["include"].([]any)[:1]
			app["policies"] = append(app["policies"].([]any), obj{"id": "pol-bot", "name": "Discord role bot", "decision": "non_identity", "include": []any{cffake.RoleBotToken()}})
		}, plan.Drift, "extra policy \"Discord role bot\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			routes := tc.base()
			if tc.edit != nil {
				cffake.EditServices(routes, tc.edit)
			}
			d := desired(t, "")
			o, err := discover(t, routes, d)
			if err != nil {
				t.Fatal(err)
			}
			a := action(t, d, o, line)
			expect(t, a, tc.kind, tc.detail)
			if tc.kind == plan.Drift && !a.Reach {
				t.Error("the drift does not hold the stack")
			}
			if tc.name == "without the bot" && strings.Contains(strings.Join(a.Detail, " "), "Discord") {
				t.Errorf("the bot is mentioned: %v", a.Detail)
			}
		})
	}
}

// On the bypass application the bot's path would skip Access, so there it is drift like any other.
func TestRoleBotPathOnTheBypassApplicationIsDrift(t *testing.T) {
	for name, base := range map[string]func() map[string]cffake.Response{
		"only there": cffake.Complete, "and on the services application": cffake.WithRoleBot,
	} {
		t.Run(name, func(t *testing.T) {
			routes := base()
			cffake.EditApp(routes, "app-agents", func(app map[string]any) { cffake.AddDestinations(app, cffake.RoleBotPath) })
			d := desired(t, "")
			o, err := discover(t, routes, d)
			if err != nil {
				t.Fatal(err)
			}
			a := action(t, d, o, "access.app."+plan.AppAgents)
			expect(t, a, plan.Drift, "along with "+cffake.RoleBotPath)
			if !a.Reach {
				t.Error("the drift does not hold the stack")
			}
		})
	}
}

// Two tokens of the documented name: which one is the bot's is unknown, so neither passes, and
// the rest of the account is still read.
func TestTwoRoleBotTokensAreDrift(t *testing.T) {
	routes := cffake.WithRoleBot()
	cffake.AddServiceToken(routes, "st-roles-2", "officer-dashboard Discord roles")
	d := desired(t, "")
	o, err := discover(t, routes, d)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, action(t, d, o, "access.app."+plan.AppServices), plan.Drift, "could not be read")
}

func TestRoleBotTokenIsReadOnlyWithItsPath(t *testing.T) {
	for name, tc := range map[string]struct {
		routes map[string]cffake.Response
		extra  int
	}{"without the bot": {cffake.Complete(), 0}, "with it": {cffake.WithRoleBot(), 1}} {
		srv := cffake.Start(tc.routes)
		t.Cleanup(srv.Close)
		d := desired(t, "")
		if _, err := Discover(context.Background(), cfapi.New("test-token", cfapi.WithBaseURL(srv.URL), cfapi.WithRetry()), d); err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, r := range slices.Clone(srv.Requests()) {
			if strings.HasSuffix(r.Path, "/access/service_tokens") {
				n++
			}
		}
		if want := len(d.ServiceTokens) + tc.extra; n != want {
			t.Errorf("%s: %d service token requests, want %d", name, n, want)
		}
	}
}
