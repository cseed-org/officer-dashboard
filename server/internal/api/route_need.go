package api

import "officerdashboard/internal/auth"

// need records what a route requires, beside its registration. Nothing reads it to decide: the
// handler and withAuth check the caller. The tests in route_need_test.go compare it with ENDPOINTS
// and with real answers.
type need struct {
	// auth is who may call, in the words of ENDPOINTS: "officer", "owner", a permission, "portal",
	// "portal:<kind>", "token:<scope>" or "public".
	auth string
	by   credential
	// scopes are the service token scopes that work, one of them being enough.
	scopes []string
	// browser: an agent acting for the officer is refused.
	browser bool
	// signedOut: a caller without a session gets an answer of their own, not a refusal.
	signedOut bool
	// varies: auth is not all that decides who gets what. The rest depends on another permission,
	// whose record it is, a code in the request, or on refusing part of it to an agent.
	varies bool
}

// credential is what proves who is calling.
type credential string

const (
	bySession   credential = "session" // the officer cookie, or an MCP tool call acting for the officer
	byToken     credential = "service token"
	byPortal    credential = "portal session"
	byMCP       credential = "MCP access token"
	bySignature credential = "signature" // the sender's, on a webhook
	byNothing   credential = "none"
)

var (
	officer  = need{auth: "officer", by: bySession}
	owner    = need{auth: "owner", by: bySession}
	public   = need{auth: "public", by: byNothing}
	webhook  = need{auth: "public", by: bySignature}
	mcpAgent = need{auth: "officer", by: byMCP}
)

func holds(p auth.Permission) need { return need{auth: string(p), by: bySession} }

func serviceToken(scope string) need {
	return need{auth: "token:" + scope, by: byToken, scopes: []string{scope}}
}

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
