package cffake

// The Discord role bot's optional pieces (cloudflare.md step 5): its path and its own token.
const (
	RoleBotPath    = Host + "/api/bot"
	RoleBotTokenID = "st-roles"
)

// RoleBotToken is the bot's service token as an include rule.
func RoleBotToken() any { return token(RoleBotTokenID) }

// EditServices changes the services application of Complete, and its policies, in place.
func EditServices(r map[string]Response, edit func(app map[string]any)) {
	EditApp(r, "app-services", edit)
}

// EditApp changes one application of Complete in place.
func EditApp(r map[string]Response, id string, edit func(app map[string]any)) {
	for _, a := range r[acct("/access/apps")].Result.([]any) {
		if m := a.(map[string]any); m["id"] == id {
			edit(m)
		}
	}
}

// AddDestinations adds public hostnames to an application.
func AddDestinations(app map[string]any, uris ...string) {
	app["destinations"] = append(app["destinations"].([]any), pub(uris...)...)
	app["self_hosted_domains"] = append(app["self_hosted_domains"].([]any), toAny(uris)...)
}

// AddServiceToken adds a service token to the account.
func AddServiceToken(r map[string]Response, id, name string) {
	p := acct("/access/service_tokens")
	r[p] = Response{Result: append(r[p].Result.([]any), serviceToken(id, name, "2027-12-20T00:00:00Z"))}
}

// WithRoleBot is Complete with the Discord role bot set up as the docs say.
func WithRoleBot() map[string]Response {
	r := Complete()
	AddServiceToken(r, RoleBotTokenID, "officer-dashboard Discord roles")
	EditServices(r, func(app map[string]any) {
		AddDestinations(app, RoleBotPath)
		p := app["policies"].([]any)[0].(map[string]any)
		p["include"] = append(p["include"].([]any), RoleBotToken())
	})
	return r
}
