package plan

import (
	"reflect"
	"slices"
)

// The Discord bot that gives Launchpad roles is optional (cloudflare.md §5.2). Its path and its
// own service token are accepted on the services application, and setup never asks for either.

// roleBotDestination is the one destination the services application may have besides its own.
func roleBotDestination(d Desired) string { return d.Hostname + "/api/bot" }

// RoleBotTokenName is the name the docs give the bot's own Access service token.
func RoleBotTokenName(d Desired) string { return d.NamePrefix + "officer-dashboard Discord roles" }

// HasRoleBotPath reports whether app is open to the bot. Only then is its token looked up.
func HasRoleBotPath(d Desired, app App) bool {
	return app.Found && slices.Contains(app.Destinations, roleBotDestination(d))
}

// extraDestinations are app's destinations that the docs don't ask for or allow.
func extraDestinations(d Desired, spec AppSpec, app App) []string {
	return slices.DeleteFunc(slices.Clone(app.Destinations), func(dest string) bool {
		return slices.Contains(spec.Destinations, dest) || spec.Key == AppServices && dest == roleBotDestination(d)
	})
}

// withRoleBot is the index of the policy that is the docs' one plus a single include, the bot's
// own token, or -1. The token is known by its ID, which discovery read by the documented name.
func withRoleBot(d Desired, spec AppSpec, app App, want includes) int {
	if spec.Key != AppServices || !HasRoleBotPath(d, app) || app.RoleBotToken.ID == "" {
		return -1
	}
	bot := Include{Type: "service_token", ID: app.RoleBotToken.ID}
	return slices.IndexFunc(app.Policies, func(p Policy) bool {
		i := slices.Index(p.Include, bot)
		return i >= 0 && p.Decision == spec.Policy.Decision &&
			reflect.DeepEqual(includeKeys(slices.Delete(slices.Clone(p.Include), i, i+1)), want.keys)
	})
}
