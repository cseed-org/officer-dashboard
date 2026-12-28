package api

import "officerdashboard/internal/auth"

// need records what a route requires, beside its registration. Nothing reads it to decide: the
// handler and withAuth check the caller. The tests in route_need_test.go compare it with ENDPOINTS
// and with real answers.
type need struct {
	// auth is who may call, in the words of ENDPOINTS: "officer", "owner", a permission, "portal",
	// "portal:<kind>", "token:<scope>", "token:bot" or "public".
	auth string
	by   credential
	// scopes are the service token scopes that work, one of them being enough.
	scopes []string
	// browser: an agent acting for the officer is refused.
	browser bool
	// signedOut: a caller without a session gets an answer of their own, not a refusal.
	signedOut bool
	// varies: auth is not all that decides who gets what. The rest depends on another permission (a
	// token's creator may need one too), whose record it is, a code in the request, the path, or on
	// refusing part of it to an agent. Not marked: what holds for every route of its kind, such as
	// finished onboarding, and a route that only ever gives callers what is their own.
	varies bool
}

// credential is what proves who is calling.
type credential string

const (
	bySession   credential = "session" // the officer cookie, or an MCP tool call acting for the officer
	byToken     credential = "service token"
	byPortal    credential = "portal session"
	byMCP       credential = "MCP access token"
	bySignature credential = "signature"     // of the message and its time, with a shared secret
	byChannel   credential = "channel token" // the secret and the resource ID of a stored push channel
	byNothing   credential = "none"
)

var (
	officer  = need{auth: "officer", by: bySession}
	owner    = need{auth: "owner", by: bySession}
	public   = need{auth: "public", by: byNothing}
	signed   = need{auth: "public", by: bySignature}
	channel  = need{auth: "public", by: byChannel}
	mcpAgent = need{auth: "officer", by: byMCP}
)

func holds(p auth.Permission) need { return need{auth: string(p), by: bySession} }

// serviceToken is one whose creator holds audit_log_and_tokens, as every service token's must.
func serviceToken(scope string) need {
	return need{auth: "token:" + scope, by: byToken, scopes: []string{scope}}
}

// anyBotToken is a service token with only one bot's scopes, whichever they are (botOf).
func anyBotToken() need { return need{auth: "token:bot", by: byToken, scopes: botScopes()} }

// portalUser is a Launchpad account of one kind, "builder" or "mentor", or of either with "".
func portalUser(kind string) need {
	if kind != "" {
		kind = ":" + kind
	}
	return need{auth: "portal" + kind, by: byPortal}
}

func (n need) orToken(scopes ...string) need { n.scopes = scopes; return n }
func (n need) browserOnly() need             { n.browser = true; return n }
func (n need) orSignedOut() need             { n.signedOut = true; return n }
func (n need) andMore() need                 { n.varies = true; return n }
