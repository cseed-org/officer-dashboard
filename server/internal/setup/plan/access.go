package plan

import (
	"reflect"
	"slices"
	"sort"
)

func diffApp(d Desired, spec AppSpec, o Observed) Action { //nolint:gocognit // moved as it was from plan.go
	app := o.Apps[spec.Key]
	c := &check{a: Action{ID: "access.app." + spec.Key, Resource: "Access application", Name: spec.Name}}
	if spec.Key == AppBackups {
		c.todof("setup never edits an Access application. Fix it in Zero Trust → Access controls → Applications → the application on %s: "+
			"its only policy should be Service Auth for the service token %s, with no Allow or Bypass policy (docs/deploy/fresh-install.md step 4.4).", spec.Destinations[0], TokenName(d, spec.Policy.ServiceToken))
		c.todof("protect a new hostname instead with --backup-hostname, leaving this application as it is.")
	}
	others := overlapping(spec, o)
	// The ways forward for a dashboard application, added once its lines are known.
	fromOthers, extraPolicy := 0, false
	finish := func() Action {
		if spec.Key != AppBackups {
			appSteps(c, spec, app, others, len(c.drift)-fromOthers > 0, extraPolicy)
		}
		return c.done()
	}
	if !c.seen(app.Seen) {
		if app.Unknown == "" && len(others) > 0 {
			// Another application already decides some of these requests (F-17, F-21):
			// adding a second one would leave two applications on the same paths.
			c.create = false
			c.driftf("setup will not create %q while another application covers the same hostname or paths: two applications would then decide the same requests", spec.Name)
			reportOthers(c, spec, others)
			fromOthers = len(c.drift)
			return finish()
		}
		if spec.Key == AppSite && app.Unknown == "" && routed(o, d.Tunnel.Service) {
			c.notef("WARNING: the tunnel already routes this hostname and no Access application covers it; when cloudflared connects, the dashboard is public without the Access sign-in")
			if !o.Groups[GroupOfficers].Found && o.Groups[GroupOfficers].Unknown == "" {
				// Review F-7 of #134: on a live install, the new group decides who still gets in.
				c.notef("WARNING: people sign in to this hostname today without Access. apply creates the Officers group with only the emails given by --officers-email " +
					"(and Launchpad with --launchpad-email), so everyone not listed is locked out at the email-code step: list every officer, builder and mentor who signs in today. " +
					"Bots and agents calling /api/ingest or /api/agent are refused until they send the services token apply writes to secrets/admin/")
			}
		}
		return finish()
	}
	switch app.MatchedBy {
	case "destinations":
		if app.Name != spec.Name {
			c.notef("named %q (matched by hostname and paths)", app.Name)
		}
	case "covers":
		extra := extraDestinations(d, spec, app)
		if len(extra) == 0 {
			break // only the Discord role bot's path besides the documented ones
		}
		c.driftf("%q already covers %s along with %s; docs ask for an application with exactly %s. Setup will not add another application on the same paths", app.Name, list(spec.Destinations), list(extra), list(spec.Destinations))
	case "name":
		c.driftf("matched by its name, it covers %s; docs ask for %s", list(app.Destinations), list(spec.Destinations))
	}
	if spec.Key == AppServices && HasRoleBotPath(d, app) {
		c.notef("it also covers %s, for the optional Discord role bot; its policy may include that bot's own service token %q", roleBotDestination(d), RoleBotTokenName(d))
	}
	if app.MatchedBy != "name" {
		prefixCheck(c, d, app.Name, spec.Name)
	}
	// Any other application on these destinations decides who reaches them, and the docs
	// list none: they say every other path stays behind the PIN sign-in.
	n := len(c.drift)
	reportOthers(c, spec, others)
	fromOthers = len(c.drift) - n
	if spec.SessionDuration != "" && !sameDuration(app.SessionDuration, spec.SessionDuration) {
		c.mildf("session duration is %s, docs ask for %s", orNone(app.SessionDuration), spec.SessionDuration)
	}
	if spec.OnlyIdP {
		switch {
		case !o.IdP.Found:
			c.mildf("allowed identity providers cannot include One-time PIN until it exists; docs ask for only One-time PIN (setup adds the provider in this run, the Identity provider line)")
		case len(app.AllowedIdPs) != 1 || app.AllowedIdPs[0] != o.IdP.ID:
			c.mildf("allowed identity providers are %s, docs ask for only One-time PIN (%s)", list(app.AllowedIdPs), o.IdP.ID)
		}
	}
	if spec.AutoRedirect && (app.AutoRedirect == nil || !*app.AutoRedirect) {
		c.mildf("instant authentication (auto_redirect_to_identity) is off; docs ask for it on, so people go straight to the email form")
	}
	if spec.ServiceAuth401 && (app.ServiceAuth401 == nil || !*app.ServiceAuth401) {
		c.mildf("401 Response for Service Auth policies (service_auth_401_redirect) is off; docs ask for it on, so a bot with a wrong token gets a plain 401, not the sign-in page")
	}
	if app.PoliciesUnknown != "" {
		c.unknownf("%s", app.PoliciesUnknown)
		return finish()
	}
	// Every policy is checked: Access lets a request through if any one policy admits
	// it, so a single extra policy can open the application.
	want := wantIncludes(d, spec.Policy, o)
	matched := -1
	for i, p := range app.Policies { // the doc's policy, exactly
		if p.Decision == spec.Policy.Decision && reflect.DeepEqual(includeKeys(p.Include), want.keys) {
			matched = i
			break
		}
	}
	if matched < 0 {
		if matched = withRoleBot(d, spec, app, want); matched >= 0 {
			c.notef("policy %q also includes the Discord role bot's service token %q", app.Policies[matched].Name, RoleBotTokenName(d))
		} else if app.RoleBotToken.Unknown != "" {
			c.unknownf("the Discord role bot's service token could not be read: %s", app.RoleBotToken.Unknown)
		}
	}
	if matched < 0 {
		// The doc's policy as it was before setup managed the sign-in group: every other
		// include is there, only that group is missing. It is no drift for a person to fix:
		// the "Sign-in group in the policy" line below adds the group.
		if i := beforeSignIn(d, spec, o); i >= 0 {
			matched = i
			c.notef("policy %q does not include the sign-in group yet; the Sign-in group in the policy line below adds it", app.Policies[i].Name)
		}
	}
	if matched < 0 {
		for i, p := range app.Policies { // else the first with the doc's decision
			if p.Decision == spec.Policy.Decision {
				matched = i
				c.driftf("policy %q includes %s; docs ask for %s", p.Name, list(includeLabels(p.Include)), list(want.labels))
				break
			}
		}
	}
	if matched < 0 {
		c.driftf("no %s policy; docs ask for %q including %s", spec.Policy.Decision, spec.Policy.Name, list(want.labels))
	}
	for i, p := range app.Policies {
		if p.Conditions {
			c.notef("policy %q also has require or exclude rules, which setup does not compare", p.Name)
		}
		if i == matched {
			continue
		}
		extraPolicy = true
		c.driftf("extra policy %q (%s) admits %s; docs ask for only %q", p.Name, p.Decision, list(includeLabels(p.Include)), spec.Policy.Name)
		if slices.Contains(spec.ForbiddenDecisions, p.Decision) {
			c.driftf("policy %q is %s; docs forbid a public %s policy here", p.Name, p.Decision, p.Decision)
		}
		if p.Decision != "deny" && slices.ContainsFunc(p.Include, func(in Include) bool { return in.Type == "everyone" }) {
			c.driftf("policy %q lets Everyone through: the application is public", p.Name)
		}
	}
	return finish()
}

// SignInPolicyID is the plan line for the sign-in group's place in the site policy.
const SignInPolicyID = "access.policy.signin"

// SyncTokenID is the plan line for the narrow token the dashboard's sync uses.
const SyncTokenID = "access.sync_token"

// beforeSignIn returns the index of the app's policy that is the doc's policy without the
// sign-in group (same decision, exactly the other includes), or -1. Only a spec whose
// policy includes that group has one.
func beforeSignIn(d Desired, spec AppSpec, o Observed) int {
	if !slices.Contains(spec.Policy.Groups, GroupSignIn) {
		return -1
	}
	before := spec.Policy
	before.Groups = slices.DeleteFunc(slices.Clone(spec.Policy.Groups), func(g string) bool { return g == GroupSignIn })
	want := wantIncludes(d, before, o)
	for i, p := range o.Apps[spec.Key].Policies {
		if p.Decision == spec.Policy.Decision && reflect.DeepEqual(includeKeys(p.Include), want.keys) {
			return i
		}
	}
	return -1
}

// SignInPolicy is the site application's policy that apply adds the sign-in group to: the
// doc's allow policy, exactly as the docs described it before that group existed. ok is
// false when there is none (the group is already allowed, or the policy differs).
func SignInPolicy(d Desired, o Observed) (app App, pol Policy, ok bool) {
	for _, spec := range d.Apps {
		if spec.Key != AppSite {
			continue
		}
		app = o.Apps[spec.Key]
		if !app.Found || app.Unknown != "" || app.PoliciesUnknown != "" || signInAllowed(app, o) {
			return app, Policy{}, false
		}
		if i := beforeSignIn(d, spec, o); i >= 0 {
			return app, app.Policies[i], true
		}
	}
	return app, Policy{}, false
}

// signInAllowed reports whether an allow policy of the app already includes the sign-in group.
func signInAllowed(app App, o Observed) bool {
	g := o.Groups[GroupSignIn]
	if !g.Found || g.Unknown != "" || g.ID == "" {
		return false
	}
	for _, p := range app.Policies {
		if p.Decision == "allow" && slices.Contains(p.Include, Include{Type: "group", ID: g.ID}) {
			return true
		}
	}
	return false
}

// diffSignInInclude is the line for the sign-in group in the site application's allow
// policy. It is listed once the application exists: an application setup creates gets the
// group in its policy at creation. Adding the group to an existing policy is the one
// change setup makes to an Access policy: it only ever adds this one include, and only to
// the policy the docs describe; any other policy is left to the admin.
func diffSignInInclude(d Desired, o Observed) (Action, bool) {
	var spec AppSpec
	for _, a := range d.Apps {
		if a.Key == AppSite {
			spec = a
		}
	}
	app := o.Apps[AppSite]
	if spec.Key == "" || !slices.Contains(spec.Policy.Groups, GroupSignIn) || !app.Found || app.Unknown != "" {
		return Action{}, false
	}
	name := SignInGroupName
	for _, g := range d.Groups {
		if g.Key == GroupSignIn {
			name = g.Name
		}
	}
	c := &check{a: Action{ID: SignInPolicyID, Resource: "Sign-in group in the policy", Name: name + " in " + app.Name}}
	g := o.Groups[GroupSignIn]
	switch {
	case app.PoliciesUnknown != "":
		c.unknownf("the application's policies could not be read")
		c.mild++
		c.todof("resolve the Access application line first; this one is read with it")
	case g.Unknown != "":
		c.unknownf("the sign-in group could not be read")
		c.mild++
		c.todof("resolve the Access group line first; this one is read with it")
	case signInAllowed(app, o):
		c.a.ExistingID = g.ID
	default:
		if _, pol, ok := SignInPolicy(d, o); ok {
			c.create = true
			c.notef("apply adds the group to policy %q, beside the groups it includes now, and changes nothing else in it; it never removes an include", pol.Name)
			break
		}
		// It decides nothing about who reaches the hostname today, so it does not hold the stack.
		c.mildf("no allow policy of %q includes the sign-in group, and its allow policy is not the one the docs describe, so setup will not add it there: "+
			"the people the dashboard's sync adds would get no sign-in code", app.Name)
		c.todof("add it yourself: Zero Trust → Access controls → Applications → %q → Policies → the Allow policy → Include → add Rule group %q, then run setup again to check "+
			"(docs/deploy/cloudflare.md step 11)", app.Name, name)
	}
	return c.done(), true
}

// syncTokenLine is the narrow API token the dashboard's sync writes the sign-in group
// with. Setup cannot make it (creating a token needs a permission that can create any
// token), and neither Cloudflare nor a preview can show whether the host holds it.
func syncTokenLine() Action {
	c := &check{a: Action{ID: SyncTokenID, Resource: "Access sync token", Name: "secrets/app/cloudflare-access-sync-token"}}
	c.unknownf("a preview cannot see the host's secret files: an apply reports whether the file is there. " +
		"The token is yours to make, with only Access: Groups Edit on this account (docs/deploy/cloudflare.md step 11); " +
		"give it with `scripts/setup apply --access-sync-token-file <file>`. Until then the sign-in emails are not synced")
	c.info = true
	c.mild++ // it decides nothing about who reaches the hostname
	return c.done()
}

// appDocStep is the docs/deploy/cloudflare.md step that describes each dashboard application.
var appDocStep = map[string]int{AppSite: 3, AppAgents: 4, AppServices: 5}

// appSteps adds the ways forward for a dashboard application's drift and unknowable
// lines. Setup never edits or deletes an Access application, because it decides who
// reaches the dashboard, so each step is the admin's; a removal is never the first.
func appSteps(c *check, spec AppSpec, app App, others []App, ownDrift, extraPolicy bool) {
	if len(c.unknown) > 0 {
		c.todof("check that the setup token has the permissions `dashboard setup -h` lists, then run setup again")
	}
	switch {
	case !app.Found && len(others) > 0:
		c.todof("if one of those applications is this one, made by hand, give it exactly the destinations %s and run setup again: setup then adopts it", list(spec.Destinations))
	case app.Found && ownDrift:
		c.todof("setup never edits an Access application, because it decides who reaches the dashboard: change what these lines name in "+
			"Zero Trust → Access controls → Applications → %q → Edit, as docs/deploy/cloudflare.md step %d describes, then run setup again to check", app.Name, appDocStep[spec.Key])
	}
	if extraPolicy {
		c.todof("remove the extra policy only once nobody needs the access it gives (Zero Trust → Access controls → Applications → %q → Policies); removing it locks out whoever only it lets in", app.Name)
	}
	for _, o := range others {
		c.todof("for %q: if nothing needs it on these paths, remove them from its destinations, or delete it in Zero Trust → Access controls → Applications "+
			"(deleting is permanent; either way the access its policies give there ends), then run setup again", o.Name)
	}
}

func includeLabels(inc []Include) []string {
	var out []string
	for _, in := range inc {
		switch in.Type {
		case "everyone":
			out = append(out, "Everyone")
		case "group":
			out = append(out, "group "+in.ID)
		case "service_token":
			out = append(out, "service token "+in.ID)
		default:
			out = append(out, "another selector")
		}
	}
	return out
}

type includes struct{ keys, labels []string }

// wantIncludes resolves a policy's includes to "type:id" keys for comparison and to
// readable labels. A referenced group or token that does not exist yet gets an empty ID,
// so an existing policy can never match it.
func wantIncludes(d Desired, p PolicySpec, o Observed) includes {
	var in includes
	if p.Everyone {
		in.keys = append(in.keys, "everyone")
		in.labels = append(in.labels, "Everyone")
	}
	for _, g := range p.Groups {
		in.keys = append(in.keys, "group:"+o.Groups[g].ID)
		name := g
		for _, spec := range d.Groups {
			if spec.Key == g {
				name = spec.Name
			}
		}
		in.labels = append(in.labels, "group "+name+" ("+orNew(o.Groups[g].ID)+")")
	}
	if p.ServiceToken != "" {
		in.keys = append(in.keys, "service_token:"+o.ServiceTokens[p.ServiceToken].ID)
		in.labels = append(in.labels, "service token "+TokenName(d, p.ServiceToken)+" ("+orNew(o.ServiceTokens[p.ServiceToken].ID)+")")
	}
	sort.Strings(in.keys)
	return in
}

func includeKeys(inc []Include) []string {
	keys := []string{}
	for _, i := range inc {
		if i.ID == "" {
			keys = append(keys, i.Type)
		} else {
			keys = append(keys, i.Type+":"+i.ID)
		}
	}
	sort.Strings(keys)
	return keys
}

// overlapping returns the applications that matched no documented application but have
// a destination overlapping one of spec's: on the same path, above or below it, or
// through a wildcard. For the whole-host specs (site, backups) that is every other
// application on the hostname.
func overlapping(spec AppSpec, o Observed) []App {
	if len(spec.Destinations) == 0 {
		return nil
	}
	host, _ := splitDest(spec.Destinations[0])
	var out []App
	for _, other := range o.OtherApps[host] {
		if len(overlaps(other.Destinations, spec.Destinations)) > 0 {
			out = append(out, other)
		}
	}
	return out
}

// overlaps returns the destinations in have that overlap any destination in want.
func overlaps(have, want []string) []string {
	var out []string
	for _, h := range have {
		if slices.ContainsFunc(want, func(w string) bool { return DestinationsOverlap(h, w) }) {
			out = append(out, h)
		}
	}
	return out
}

// reportOthers adds a drift line for each overlapping application, and for each of its
// policies that would let a request past the sign-in.
func reportOthers(c *check, spec AppSpec, others []App) {
	for _, other := range others {
		dests := overlaps(other.Destinations, spec.Destinations)
		if slices.ContainsFunc(dests, IsWildcard) {
			c.driftf("application %q (%s) has the wildcard destination %s, which may cover %s; Cloudflare's reference does not say which application decides when a wildcard and another application overlap", other.Name, other.ID, list(dests), list(spec.Destinations))
		} else {
			c.driftf("application %q (%s) also covers %s, which the docs do not list; its policies decide who reaches it", other.Name, other.ID, list(dests))
		}
		if other.PoliciesUnknown != "" {
			c.unknownf("%s", other.PoliciesUnknown)
		}
		for _, p := range other.Policies {
			if p.Decision == "bypass" {
				c.driftf("its policy %q is bypass: requests skip the Access sign-in", p.Name)
			}
			if p.Decision != "deny" && slices.ContainsFunc(p.Include, func(in Include) bool { return in.Type == "everyone" }) {
				c.driftf("its policy %q lets Everyone through: those paths may be public", p.Name)
			}
		}
	}
}
