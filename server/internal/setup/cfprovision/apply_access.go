package cfprovision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"officerdashboard/internal/setup/cfapi"
	"officerdashboard/internal/setup/plan"
)

// --- Steps. Each body is built from the API reference page quoted beside it. ---

// session: PUT /accounts/{account_id}/access/organizations, only with
// Options.AllowOrgSessionWrite.
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/organizations/methods/update/
// ("Updates the configuration for your Zero Trust organization."; all 20 body fields
// are optional; session_duration "Must be in the format `300ms` or `2h45m`.")
// The reference does not say whether a PUT resets the fields it omits, so the body is a
// read-modify-write: every documented writable field the organization has now, with
// session_duration set. The old values are saved to a restore record before the write,
// and every field is compared after it; a difference keeps a record, which stops later
// runs until it is dealt with.
func (e *Engine) session(ctx context.Context, s Step) error {
	path := e.accountPath("/access/organizations")
	before, err := e.rawObject(ctx, "Access: Organizations Read", path)
	if err != nil {
		return err
	}
	if v, ok := before["session_duration"]; ok && string(v) != `""` && string(v) != "null" {
		return &RejectedError{Step: s.Title, Method: "PUT", Path: path, Cause: "the organization now has a global session duration; setup never changes one that is set"}
	}
	body := writable(before, orgWritable)
	body["session_duration"] = jsonString(e.d.OrgSessionDuration)
	return e.readModifyWrite(ctx, s, path, "Access: Organizations Read", "Access: Organizations Edit",
		"https://developers.cloudflare.com/api/resources/zero_trust/subresources/organizations/methods/update/",
		"zero-trust-organization", before, body, "session_duration", "updated_at")
}

// orgWritable are the request body fields of the organization update, in the order of
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/organizations/methods/update/
var orgWritable = []string{"allow_authenticate_via_warp", "auth_domain", "auto_redirect_to_identity", "custom_pages",
	"deny_unmatched_requests", "deny_unmatched_requests_exempted_zone_names", "disable_end_user_app_creation",
	"is_ui_read_only", "login_design", "mfa_config", "mfa_piv_key_requirements", "mfa_required_for_all_apps", "name",
	"service_token_inactivity", "session_duration", "strict_service_token_auth", "ui_read_only_toggle_reason",
	"user_seat_expiration_inactive_time", "warp_auth_non_browser_401", "warp_auth_session_duration"}

// idp: POST /accounts/{account_id}/access/identity_providers
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/identity_providers/methods/create/
// (fields name, type, config; "onetimepin" is a type value). The body is the guide's:
// {"name":"One-time PIN login","type":"onetimepin","config":{}}
// https://developers.cloudflare.com/cloudflare-one/integrations/identity-providers/one-time-pin/
func (e *Engine) idp(ctx context.Context, s Step) (string, error) {
	body := map[string]any{"name": "One-time PIN login", "type": e.d.IdentityProvider, "config": map[string]any{}}
	var r struct {
		ID string `json:"id"`
	}
	if err := e.send(ctx, s, "POST", e.accountPath("/access/identity_providers"),
		"https://developers.cloudflare.com/api/resources/zero_trust/subresources/identity_providers/methods/create/",
		"Access: Identity Providers Edit", body, &r); err != nil {
		return "", err
	}
	return r.ID, e.verify(ctx, s, r.ID)
}

// createGroup: POST /accounts/{account_id}/access/groups
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/groups/methods/create/
// (name; "include: array of AccessRule"; "EmailRule object { email }" → {"email":{"email":…}})
func (e *Engine) createGroup(ctx context.Context, s Step) (string, error) {
	g := e.group(s.Key)
	members := e.opt.GroupEmails[s.Key]
	if s.Key == plan.GroupSignIn {
		// The dashboard's sync fills this group. The placeholder is there only because a
		// group needs one include rule; it is at a domain that cannot receive mail.
		members = []string{plan.SignInPlaceholderEmail}
	}
	var include []any
	for _, m := range members {
		include = append(include, map[string]any{"email": map[string]any{"email": m}})
	}
	body := map[string]any{"name": g.Name, "include": include}
	var r struct {
		ID string `json:"id"`
	}
	if err := e.send(ctx, s, "POST", e.accountPath("/access/groups"),
		"https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/groups/methods/create/",
		"Access: Groups Edit", body, &r); err != nil {
		return "", err
	}
	return r.ID, e.verify(ctx, s, r.ID)
}

// serviceToken: POST /accounts/{account_id}/access/service_tokens {"name", "duration"}
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/service_tokens/methods/create/
// (only name is required; duration "Must be in the format `300ms` or `2h45m`, or the
// special value `forever`"; the response has id, client_id, client_secret.)
// The client secret goes to the sink before any other API call.
func (e *Engine) serviceToken(ctx context.Context, s Step) (string, error) {
	name := plan.TokenName(e.d, s.Key)
	body := map[string]any{"name": name, "duration": e.opt.ServiceTokenDuration}
	var r struct {
		ID           string `json:"id"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := e.send(ctx, s, "POST", e.accountPath("/access/service_tokens"),
		"https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/service_tokens/methods/create/",
		"Access: Service Tokens Edit", body, &r); err != nil {
		return "", err
	}
	rotate := fmt.Sprintf("Rotate its client secret: Zero Trust → Access controls → Service credentials → Service Tokens → %s → Rotate "+
		"(API: POST %s), then give the new secret to %s. This version of setup does not rotate it for you", name, e.accountPath("/access/service_tokens/"+orNone(r.ID)+"/rotate"), tokenUser[s.Key])
	if r.ID == "" || r.ClientID == "" || r.ClientSecret == "" {
		e.out.add(r.ClientSecret)
		return r.ID, &ShapeError{Step: s.Title, ResourceID: r.ID, Missing: "id, client_id and client_secret", Recovery: rotate}
	}
	if err := e.keepSecret(ctx, Secret{Name: tokenSecrets[s.Key], ResourceID: r.ID, ClientID: r.ClientID, Value: r.ClientSecret}, rotate); err != nil {
		return r.ID, err
	}
	return r.ID, e.verify(ctx, s, r.ID)
}

// tokenUser is who needs each service token's client secret.
var tokenUser = map[string]string{plan.TokenServices: "the bots",
	plan.TokenBackups: "the backup service (secrets/backup/access-client-secret, owner 10001, mode 0400)"}

// tokenSecrets names the secret each service token's client secret is kept as.
var tokenSecrets = map[string]SecretName{plan.TokenServices: SecretServicesToken, plan.TokenBackups: SecretBackupsToken}

// policyBody is a reusable Access policy:
// POST /accounts/{account_id}/access/policies {"name", "decision", "include"}
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/policies/methods/create/
// (decision "allow" | "deny" | "non_identity" | "bypass"; include rules
// {"group":{"id"}}, {"everyone":{}}, {"service_token":{"token_id"}}).
func (e *Engine) policyBody(p plan.PolicySpec) (map[string]any, []string) {
	var include []any
	var keys []string
	if p.Everyone {
		include = append(include, map[string]any{"everyone": map[string]any{}})
		keys = append(keys, "everyone")
	}
	for _, g := range p.Groups {
		id := e.o.Groups[g].ID
		include = append(include, map[string]any{"group": map[string]any{"id": id}})
		keys = append(keys, "group:"+id)
	}
	if p.ServiceToken != "" {
		id := e.o.ServiceTokens[p.ServiceToken].ID
		include = append(include, map[string]any{"service_token": map[string]any{"token_id": id}})
		keys = append(keys, "service_token:"+id)
	}
	sort.Strings(keys)
	return map[string]any{"name": p.Name, "decision": p.Decision, "include": include}, keys
}

type listedPolicy struct {
	ID       string                       `json:"id"`
	Name     string                       `json:"name"`
	Decision string                       `json:"decision"`
	Include  []map[string]json.RawMessage `json:"include"`
	Require  []json.RawMessage            `json:"require"`
	Exclude  []json.RawMessage            `json:"exclude"`
	AppCount *int                         `json:"app_count"`
}

// policies lists the account's reusable policies:
// GET /accounts/{account_id}/access/policies (no name filter)
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/policies/methods/list/
func (e *Engine) policies(ctx context.Context) ([]listedPolicy, error) {
	path := e.accountPath("/access/policies")
	all, err := cfapi.ListAll[listedPolicy](ctx, e.read, path, nil)
	if err != nil {
		return nil, e.readErr("Access: Policies Read", "GET", path, err)
	}
	return all, nil
}

// reusablePolicy looks in all for a policy with the spec's policy name, left by an earlier
// interrupted run. It returns the ID to reuse when one matches exactly and no application
// uses it, or a problem when a same-named policy exists that setup must not take over.
func (e *Engine) reusablePolicy(all []listedPolicy, spec plan.AppSpec) (id, problem string) {
	_, want := e.policyBody(spec.Policy)
	var hits []listedPolicy
	for _, p := range all {
		if p.Name == spec.Policy.Name {
			hits = append(hits, p)
		}
	}
	switch {
	case len(hits) == 0:
		return "", ""
	case len(hits) > 1:
		return "", fmt.Sprintf("%d reusable Access policies are named %q; setup will not pick one. Rename the extra ones", len(hits), spec.Policy.Name)
	}
	p := hits[0]
	var got []string
	for _, rule := range p.Include {
		in := parseInclude(rule)
		if in.ID == "" {
			got = append(got, in.Type)
		} else {
			got = append(got, in.Type+":"+in.ID)
		}
	}
	sort.Strings(got)
	switch {
	case p.AppCount == nil || *p.AppCount != 0:
		return "", fmt.Sprintf("a reusable Access policy named %q (%s) already exists and is used by applications; setup will not reuse or change it. Rename it, then run setup again", p.Name, p.ID)
	case p.Decision != spec.Policy.Decision || !reflect.DeepEqual(got, want) || len(p.Require) > 0 || len(p.Exclude) > 0:
		return "", fmt.Sprintf("a reusable Access policy named %q (%s) already exists with other rules (%s, %s); setup will not reuse or change it. Rename it, then run setup again", p.Name, p.ID, p.Decision, strings.Join(got, ", "))
	}
	return p.ID, ""
}

// createApp creates (or reuses, after an interrupted run) the app's reusable policy,
// then the app with it.
//
// POST /accounts/{account_id}/access/apps
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/applications/methods/create/
// Self-hosted body: type "self_hosted"; name ("The name of the application."); domain
// ("The primary hostname and path secured by Access", unmarked on the self-hosted
// variant, so it is sent); destinations [{"type":"public","uri":"<host>[/<path>]"}]
// ("The public hostname and optional path to secure."); session_duration;
// allowed_idps; auto_redirect_to_identity ("You must specify only one identity provider
// in allowed_idps."); service_auth_401_redirect; policies [{"id","precedence"}]
// (AccessAppPolicyLink). A live list returned destinations, session_duration,
// allowed_idps, auto_redirect_to_identity, aud and the embedded policies with precedence.
func (e *Engine) createApp(ctx context.Context, s Step) (string, error) {
	spec := e.app(s.Key)
	all, err := e.policies(ctx)
	if err != nil {
		return "", err
	}
	polID, problem := e.reusablePolicy(all, spec)
	if problem != "" {
		return "", &RejectedError{Step: s.Title, Method: "POST", Path: e.accountPath("/access/policies"), Cause: problem}
	}
	pbody, want := e.policyBody(spec.Policy)
	if polID != "" {
		fmt.Fprintf(e.out, "  reusing policy %s, left unused by an earlier run\n", polID)
	} else {
		var r struct {
			ID string `json:"id"`
		}
		if err := e.send(ctx, s, "POST", e.accountPath("/access/policies"),
			"https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/policies/methods/create/",
			"Access: Policies Edit", pbody, &r); err != nil {
			return "", err
		}
		if r.ID == "" {
			return "", &ShapeError{Step: s.Title, Missing: "the policy id", Recovery: "Run setup again: it reuses an unused policy with this name"}
		}
		polID = r.ID
		// The policy exists from here: until the application does too, a failure names it.
		e.outputs.Unconfirmed = &Done{Step: "create reusable policy " + spec.Policy.Name, ID: polID}
		// Read the policy back before an application depends on it.
		all, err := e.policies(ctx)
		if err != nil {
			return "", err
		}
		id, problem := e.reusablePolicy(all, spec)
		if id != polID {
			return "", &VerifyError{Step: s.Title, ResourceID: polID, Expected: fmt.Sprintf("one unused reusable policy %q, %s, including %s", spec.Policy.Name, spec.Policy.Decision, strings.Join(want, ", ")),
				Got: []string{orNone(problem)}}
		}
	}
	var dests []any
	for _, d := range spec.Destinations {
		dests = append(dests, map[string]any{"type": "public", "uri": d})
	}
	body := map[string]any{
		"type":         "self_hosted",
		"name":         spec.Name,
		"domain":       spec.Destinations[0],
		"destinations": dests,
		"policies":     []any{map[string]any{"id": polID, "precedence": 1}},
	}
	if spec.SessionDuration != "" {
		body["session_duration"] = spec.SessionDuration
	}
	if spec.OnlyIdP {
		body["allowed_idps"] = []any{e.o.IdP.ID}
	}
	if spec.AutoRedirect {
		body["auto_redirect_to_identity"] = true
	}
	if spec.ServiceAuth401 {
		body["service_auth_401_redirect"] = true
	}
	var r struct {
		ID string `json:"id"`
	}
	if err := e.send(ctx, s, "POST", e.accountPath("/access/apps"),
		"https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/applications/methods/create/",
		"Access: Apps Edit", body, &r); err != nil {
		return "", err
	}
	e.outputs.Unconfirmed = nil
	// From here the application exists. A bypass application that is not exactly what
	// setup asked for may open the dashboard, and setup cannot delete it, so any failure
	// now leads with what the person must check.
	afterPost := func(err error) error {
		if err == nil || spec.Policy.Decision != "bypass" {
			return err
		}
		return &bypassAppError{AppID: orNone(r.ID), Paths: spec.Destinations, Err: err}
	}
	if r.ID == "" {
		return "", afterPost(&ShapeError{Step: s.Title, Missing: "the application id", Recovery: "Run setup again: it finds the application by its hostname and paths"})
	}
	return r.ID, afterPost(e.verify(ctx, s, r.ID))
}

// bypassAppError is any failure after a bypass application was created: the person must
// check the new application at once, because it skips the sign-in.
type bypassAppError struct {
	AppID string
	Paths []string
	Err   error
}

func (e *bypassAppError) Error() string {
	cause := e.Err.Error()
	var amb *AmbiguousError
	if errors.As(e.Err, &amb) {
		// Not the ambiguity's own advice: renaming would leave the bypass in place.
		cause = fmt.Sprintf("Cloudflare now lists more than one %s for %q (%s)", amb.Resource, amb.Name, strings.Join(amb.IDs, ", "))
	}
	return fmt.Sprintf("Access application %s was just created and skips the sign-in, but setup could not confirm it is what it asked for. "+
		"Open it now in Zero Trust → Access controls → Applications and check its destinations: if they are wider than %s, delete it at once. "+
		"Setup cannot delete it.\nWhat went wrong: %s", e.AppID, strings.Join(e.Paths, ", "), cause)
}

func (e *bypassAppError) Unwrap() error { return e.Err }
