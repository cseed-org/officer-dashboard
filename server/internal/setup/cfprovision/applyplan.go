package cfprovision

import (
	"fmt"
	"io"
	"net/mail"
	"slices"
	"strings"

	"officerdashboard/internal/setup/plan"
	"officerdashboard/internal/setup/sinkbundle"
)

// Options are the apply engine's choices. The command fills them; nothing here is read
// from the environment.
type Options struct {
	// GroupEmails are the members of each Access group setup creates, by plan group key
	// (plan.GroupOfficers, plan.GroupLaunchpad). Cloudflare needs at least one include
	// rule to create a group, and cloudflare.md §2 says "add every officer's email,
	// including your own". The members of an existing group are never read or changed.
	GroupEmails map[string][]string
	// ServiceTokenDuration is the "officer-dashboard services" token's lifetime, a Go
	// duration or "forever". Empty means "forever": cloudflare.md §5.1 says "Service Token
	// Duration: the longest offered", and the reference allows "the special value
	// `forever` for non-expiring tokens". It is then a non-expiring credential.
	ServiceTokenDuration string
	// AllowBotFightModeOff lets setup turn Bot Fight Mode off. It is zone-wide, so without
	// it setup prints the manual step; with it, the plan lists the zone's other hostnames.
	AllowBotFightModeOff bool
	// AllowOrgSessionWrite lets setup set the Zero Trust organization's global session
	// duration when it is unset. The organization holds account-wide Access settings and
	// no write to it has been tried on real Cloudflare, so by default setup prints the
	// dashboard step instead.
	AllowOrgSessionWrite bool
	// StateDir is where setup keeps restore records: the old values saved before a write
	// that replaces existing settings, kept when the write did damage or could not be
	// checked. It is required for every apply, so that a
	// record left by any earlier run is always found: the command must always pass the
	// same directory (the install's deploy directory). A run removes a record
	// whose write did no damage and refuses to start while any other is there.
	StateDir string
	// Bundle is the backup Worker the image carries (sinkbundle.Embedded). Without it the
	// Worker and its migration are never created: a run that needs them is blocked.
	Bundle *sinkbundle.Bundle
}

// StepKind is what one apply step does.
type StepKind string

const (
	StepSession      StepKind = "session"
	StepIdP          StepKind = "idp"
	StepGroup        StepKind = "group"
	StepServiceToken StepKind = "service_token"
	StepApp          StepKind = "app"
	// StepPolicyInclude adds the sign-in group to the site application's allow policy.
	StepPolicyInclude StepKind = "policy_include"
	StepRule          StepKind = "rule"
	StepTunnel        StepKind = "tunnel"
	StepTunnelToken   StepKind = "tunnel_token"
	StepRoute         StepKind = "route"
	StepDNS           StepKind = "dns"
	StepBotFightMode  StepKind = "bot_fight_mode"
	// The backup Worker's pieces.
	StepD1              StepKind = "d1"
	StepMigration       StepKind = "d1_migration"
	StepWorker          StepKind = "worker"
	StepWorkerWebhook   StepKind = "worker_webhook"
	StepWorkerSubdomain StepKind = "worker_subdomain"
	StepWorkerDomain    StepKind = "worker_domain"
)

// Step is one write (or, for StepTunnelToken, one secret fetch) the engine performs,
// in order. ActionID is the plan action it fulfils; its read-back must make that action
// ok. Needs are the actions that must be ok, or be created by an earlier step, first.
type Step struct {
	Kind     StepKind `json:"kind"`
	ActionID string   `json:"action"`
	Key      string   `json:"key,omitempty"`
	Title    string   `json:"title"`
	Needs    []string `json:"needs,omitempty"`
	// Fulfils are other plan actions the same step creates (the Worker upload also sets
	// its secret, its revision label and its workers.dev switches).
	Fulfils []string `json:"fulfils,omitempty"`
}

// ApplyPlan is what an apply run will do, and why it may refuse to start.
type ApplyPlan struct {
	Hostname string
	Steps    []Step
	// Blockers stop the run before the first write.
	Blockers []string
	// Warnings are printed loudly before the steps.
	Warnings []string
	// Manual are steps a person must do.
	Manual []string
	// Covers are the plan lines a Manual step stands for, so a report lists each once.
	Covers []string `json:"-"`
}

// Facts are what PlanApply needs beyond the plan: things the engine reads from the host
// or from Cloudflare outside discovery.
type Facts struct {
	// TunnelTokenKept is true when the host already holds the tunnel token.
	TunnelTokenKept bool
	// ServicesSecretKept is true when the host already holds the services client secret.
	ServicesSecretKept bool
	// OtherHostnames are the zone's DNS record names other than the dashboard's, shown
	// before Bot Fight Mode is turned off for the whole zone.
	OtherHostnames []string
	// PendingRestores are restore records left by an earlier run in Options.StateDir.
	PendingRestores []string
	// RateLimitRules is the number of rules in the zone's http_ratelimit phase;
	// RateLimitUnknown says why it could not be read.
	RateLimitRules   int
	RateLimitUnknown string
	// BackupsSecretKept is true when the host already holds the backup token's client secret.
	BackupsSecretKept bool
	// BearerKept is true when secrets/backup/bearer exists; BearerProblem says why its
	// value cannot be uploaded.
	BearerKept    bool
	BearerProblem string
	// BackupWebhookKept is true when the optional host Discord URL is available.
	BackupWebhookKept bool
	// D1Count and ScriptCount are the account's D1 databases and Workers, read only when
	// one is to be created, to check the Free-plan limits first.
	D1Count, ScriptCount               int
	D1CountUnknown, ScriptCountUnknown string
	// SignInPolicyShared says, when the site's allow policy must gain the sign-in group, why
	// setup will not edit it: it is a reusable policy other applications use too.
	SignInPolicyShared string
}

// Free-plan limits: "Free: 10" D1 databases per account
// (https://developers.cloudflare.com/d1/platform/limits/) and "Workers per account | 100"
// (https://developers.cloudflare.com/workers/platform/limits/). Workers Paid allows more,
// but the token cannot tell the account's Workers plan, so setup stops at the Free limit
// and says how to go on.
const (
	freeD1Databases = 10
	freeWorkers     = 100
)

// freeLimits are the rule slots per phase by zone plan, from the product pages quoted
// in the spike report: custom rules "5 | 20 | 100 | 1,000"
// (https://developers.cloudflare.com/waf/custom-rules/), cache rules "10 | 25 | 50 | 300"
// (https://developers.cloudflare.com/cache/how-to/cache-rules/), configuration rules
// "10 | 25 | 50 | 300" (https://developers.cloudflare.com/rules/configuration-rules/).
var ruleLimits = map[string]map[string]int{
	"http_request_firewall_custom": {"free": 5, "pro": 20, "business": 100, "enterprise": 1000},
	"http_request_cache_settings":  {"free": 10, "pro": 25, "business": 50, "enterprise": 300},
	"http_config_settings":         {"free": 10, "pro": 25, "business": 50, "enterprise": 300},
}

// PlanApply decides the steps for the create actions, in an order that never publishes
// the hostname before its Access applications exist, and lists every reason to refuse.
// It is pure: the engine runs it on a fresh discovery.
func PlanApply(d plan.Desired, o plan.Observed, actions []plan.Action, opt Options, f Facts) ApplyPlan {
	p := ApplyPlan{Hostname: d.Hostname}
	by := map[string]plan.Action{}
	for _, a := range actions {
		by[a.ID] = a
	}
	kind := func(id string) plan.Kind { return by[id].Kind }

	// Everything lives in the zone and its account; the setup token must work.
	for _, id := range []string{"zone", "token", "zero_trust"} {
		a, ok := by[id]
		switch {
		case !ok:
			p.Blockers = append(p.Blockers, fmt.Sprintf("the plan has no %q line; run the preview again", id))
		case a.Kind != plan.OK:
			p.Blockers = append(p.Blockers, fmt.Sprintf("%s is %s%s; setup needs it ok before it changes anything. Its line above says what to do", a.Resource, a.Kind, firstDetail(a)))
		}
		if id == "zone" && a.Kind != plan.OK {
			return p // nothing else was read
		}
	}

	add := func(s Step) { p.Steps = append(p.Steps, s) }
	creating := func(id string) bool { return kind(id) == plan.Create }

	for _, file := range f.PendingRestores {
		p.Blockers = append(p.Blockers, "an earlier run changed Cloudflare settings it should not have, or could not check its write; their old values are in "+file+
			". Compare them in the dashboard and restore what differs, then delete that file and run setup again")
	}
	if opt.StateDir == "" {
		p.Blockers = append(p.Blockers, "Options.StateDir is required: it is where setup finds the restore records of earlier runs")
	}

	// 1. Identities. None of these publishes anything.
	if creating("access.idp") {
		add(Step{Kind: StepIdP, ActionID: "access.idp", Title: "add the One-time PIN identity provider"})
	}
	for _, g := range d.Groups {
		id := "access.group." + g.Key
		if !creating(id) {
			continue
		}
		if g.Key == plan.GroupSignIn {
			// The dashboard's sync fills this group; setup gives it only the placeholder
			// Cloudflare needs to create a group at all.
			add(Step{Kind: StepGroup, ActionID: id, Key: g.Key, Title: "create Access group " + g.Name + " for the dashboard's sync, holding only the placeholder " + plan.SignInPlaceholderEmail})
			continue
		}
		add(Step{Kind: StepGroup, ActionID: id, Key: g.Key, Title: "create Access group " + g.Name})
		emails := opt.GroupEmails[g.Key]
		if len(emails) == 0 {
			flag := "--officers-email"
			if g.Key == plan.GroupLaunchpad {
				flag = "--launchpad-email"
			}
			p.Blockers = append(p.Blockers, fmt.Sprintf("Access group %q must be created, and Cloudflare needs at least one member, but no email was given for it. "+
				"Run setup again with %s <email> for each member (repeatable); docs/deploy/cloudflare.md step 2 says to include your own", g.Name, flag))
		}
		for _, e := range emails {
			if a, err := mail.ParseAddress(e); err != nil || a.Address != e {
				p.Blockers = append(p.Blockers, fmt.Sprintf("%q is not a plain email address (group %s): give it as name@domain only, without a display name or angle brackets", e, g.Name))
			}
		}
	}
	tokenID := "access.service_token." + plan.TokenServices
	if creating(tokenID) {
		add(Step{Kind: StepServiceToken, ActionID: tokenID, Key: plan.TokenServices, Title: "create service token " + nameOf(d, plan.TokenServices)})
	}
	backupTokenID := "access.service_token." + plan.TokenBackups
	if creating(backupTokenID) {
		add(Step{Kind: StepServiceToken, ActionID: backupTokenID, Key: plan.TokenBackups, Title: "create service token " + nameOf(d, plan.TokenBackups) + " for the backup service"})
	}

	// 2. The Access applications, each with its reusable policy.
	// The agents (bypass) and services apps carve paths out of the site app, so they
	// wait for it: it must be ok already, or created and read back earlier in this run.
	siteID := "access.app." + plan.AppSite
	backupAppID := "access.app." + plan.AppBackups
	appNeeds := map[string][]string{plan.AppSite: {"access.idp"}, plan.AppAgents: {siteID}, plan.AppServices: {tokenID, siteID}, plan.AppBackups: {backupTokenID}}
	for _, g := range d.Groups {
		appNeeds[plan.AppSite] = append(appNeeds[plan.AppSite], "access.group."+g.Key)
	}
	publishNeeds := []string{"tunnel"}
	for _, spec := range d.Apps {
		id := "access.app." + spec.Key
		if id != backupAppID { // the backup app guards the backup hostname, not the dashboard's
			publishNeeds = append(publishNeeds, id)
		}
		if creating(id) {
			add(Step{Kind: StepApp, ActionID: id, Key: spec.Key, Title: "create Access application " + spec.Name + " with policy " + spec.Policy.Name, Needs: appNeeds[spec.Key]})
		}
	}

	// The sign-in group in an allow policy that already exists: the one change setup makes
	// to an Access policy, and only an addition. A policy other applications share is left
	// to the admin, because the group would be let into those applications too.
	if creating(plan.SignInPolicyID) {
		a := by[plan.SignInPolicyID]
		if f.SignInPolicyShared != "" {
			p.Covers = append(p.Covers, plan.SignInPolicyID)
			p.Manual = append(p.Manual, f.SignInPolicyShared)
		} else {
			add(Step{Kind: StepPolicyInclude, ActionID: plan.SignInPolicyID, Title: "add Access group " + a.Name + ", to its allow policy, keeping every rule it has",
				Needs: []string{"access.group." + plan.GroupSignIn}})
		}
	}

	// 3. Zone rules: they change only requests to the dashboard hostname.
	for _, spec := range d.Rules {
		id := "rule." + spec.Key
		if !creating(id) {
			continue
		}
		r := o.Rules[spec.Key]
		how := "append it to the existing ruleset"
		if r.PhaseEmpty {
			how = "create the phase's ruleset with it"
		}
		add(Step{Kind: StepRule, ActionID: id, Key: spec.Key, Title: fmt.Sprintf("add rule %q to %s (%s)", spec.Description, spec.Phase, how)})
		limit, ok := ruleLimits[spec.Phase][o.Zone.Plan]
		switch {
		case !ok:
			p.Blockers = append(p.Blockers, fmt.Sprintf("cannot count the free %s rule slots: Cloudflare did not return a known zone plan (%q), and setup adds a rule only when it knows there is room. "+
				"Add the rule %q by hand as docs/deploy/cloudflare.md describes, then run setup again: it adopts it", spec.Phase, o.Zone.Plan, spec.Description))
		case r.Count+1 > limit:
			p.Blockers = append(p.Blockers, fmt.Sprintf("the %s phase already has %d of the %d rules the %s plan allows, so the rule %q does not fit, and setup never removes a rule. "+
				"Move the zone to a plan with more rules, or remove a rule you no longer need from that phase (deleting a rule is permanent: note its expression first), then run setup again",
				spec.Phase, r.Count, limit, o.Zone.Plan, spec.Description))
		}
	}

	// 4. The backup storage: the D1 database, its tables and the Worker. None of these is
	// on a hostname yet; the Worker's custom domain comes with the publication steps.
	if creating("d1") {
		add(Step{Kind: StepD1, ActionID: "d1", Title: "create D1 database " + d.D1Database})
		switch {
		case f.D1CountUnknown != "":
			p.Blockers = append(p.Blockers, "cannot count the account's D1 databases before creating one ("+f.D1CountUnknown+")")
		case f.D1Count >= freeD1Databases:
			p.Blockers = append(p.Blockers, fmt.Sprintf("the account has %d D1 databases, the Workers Free plan's limit of %d; delete one you do not use, "+
				"or, on Workers Paid, create %s in the dashboard yourself (docs/deploy/fresh-install.md step 4.2) and run setup again: it adopts it", f.D1Count, freeD1Databases, d.D1Database))
		}
	}
	if creating("d1.migrations") {
		add(Step{Kind: StepMigration, ActionID: "d1.migrations", Title: "create the backup tables in " + d.D1Database + " (the Worker's migrations, recorded in d1_migrations)", Needs: []string{"d1"}})
		if opt.Bundle == nil {
			p.Blockers = append(p.Blockers, noBundle)
		}
	}
	if creating("worker") {
		title := fmt.Sprintf("upload Worker %s (revision %d) bound to %s", d.Worker.Script, d.Worker.Revision, d.D1Database)
		if f.BackupWebhookKept {
			title += " with its Discord webhook secret"
		}
		add(Step{Kind: StepWorker, ActionID: "worker", Title: title + ", then turn off its workers.dev and preview URLs",
			Needs: []string{"d1", "d1.migrations"}, Fulfils: []string{"worker.secret", "worker.version", "worker.subdomain"}})
		switch {
		case opt.Bundle == nil:
			p.Blockers = append(p.Blockers, noBundle)
		case !f.BearerKept:
			p.Blockers = append(p.Blockers, "secrets/backup/bearer is missing: run `scripts/setup host --yes` first, which generates the backup bearer; "+
				"setup uploads that file's value with the Worker and never makes one itself")
		case f.BearerProblem != "":
			p.Blockers = append(p.Blockers, f.BearerProblem)
		}
		switch {
		case f.ScriptCountUnknown != "":
			p.Blockers = append(p.Blockers, "cannot count the account's Workers before creating one ("+f.ScriptCountUnknown+")")
		case f.ScriptCount >= freeWorkers:
			p.Blockers = append(p.Blockers, fmt.Sprintf("the account has %d Workers, the Workers Free plan's limit of %d; delete one you do not use first", f.ScriptCount, freeWorkers))
		}
	} else if kind("worker") == plan.OK {
		if f.BackupWebhookKept && !slices.Contains(o.Worker.Secrets, backupWebhookBinding) {
			if o.Worker.SecretsUnknown != "" {
				p.Blockers = append(p.Blockers, "cannot check whether the backup Worker already has its Discord webhook secret: "+o.Worker.SecretsUnknown)
			} else {
				add(Step{Kind: StepWorkerWebhook, ActionID: "worker", Title: "set the backup Worker's Discord webhook secret from secrets/backup/discord-webhook-url"})
			}
		}
		if creating("worker.subdomain") {
			add(Step{Kind: StepWorkerSubdomain, ActionID: "worker.subdomain", Title: "turn off the workers.dev and preview URLs of Worker " + d.Worker.Script + " (an earlier run left them on)"})
		}
		if creating("worker.secret") {
			p.Covers = append(p.Covers, "worker.secret")
			p.Manual = append(p.Manual, fmt.Sprintf("Worker %s has no %s. Setup sends the bearer only in the upload that creates the Worker, so set it yourself "+
				"to the value in secrets/backup/bearer: in server/deploy/backup-sink, npx wrangler secret put %s (docs/deploy/fresh-install.md step 4.5)", d.Worker.Script, d.Worker.Secret, d.Worker.Secret))
		}
	}

	// 5. Publication last: the tunnel, its route and the DNS record that put the
	// hostname on the internet, only once every Access application exists.
	if creating("tunnel") {
		add(Step{Kind: StepTunnel, ActionID: "tunnel", Title: "create tunnel " + d.Tunnel.Name + " and keep its token"})
		if d.TunnelID != "" {
			p.Blockers = append(p.Blockers, fmt.Sprintf("the host's tunnel token names tunnel %s, which is not in this account, so a new tunnel would not match it, and setup never replaces that file. "+
				"Check that the setup token is for the account that holds tunnel %s. If that tunnel is gone, move secrets/tunnel-token aside (keep it until the dashboard works), then run setup again: it creates the tunnel and writes its token", d.TunnelID, d.TunnelID))
		}
		if o.Tunnel.CNAMEID != "" {
			p.Blockers = append(p.Blockers, fmt.Sprintf("the hostname's CNAME points at tunnel %s, which is not in this account; setup will not create another tunnel beside that record, and never edits or deletes a record. "+
				"Check that the setup token is for the account that holds tunnel %s. If that tunnel is gone and nothing uses the record, delete it (your domain → DNS → Records; the hostname does not answer until setup finishes), then run setup again", o.Tunnel.CNAMEID, o.Tunnel.CNAMEID))
		}
	} else if kind("tunnel") == plan.OK && !f.TunnelTokenKept {
		add(Step{Kind: StepTunnelToken, ActionID: "tunnel", Needs: []string{"tunnel"}, Title: "fetch the token of tunnel " + by["tunnel"].ExistingID + " (the host has none)"})
	}
	if creating("tunnel.route") {
		add(Step{Kind: StepRoute, ActionID: "tunnel.route", Title: "route " + d.Hostname + " to " + d.Tunnel.Service + " in the tunnel, keeping every other route", Needs: publishNeeds})
	}
	if creating("dns") {
		add(Step{Kind: StepDNS, ActionID: "dns", Title: "create the proxied CNAME " + d.Hostname + " → <tunnel>.cfargotunnel.com", Needs: append([]string{"tunnel.route"}, publishNeeds...)})
	}
	// The backup hostname goes public only behind its Access application, read back ok.
	if creating("worker.domain") {
		add(Step{Kind: StepWorkerDomain, ActionID: "worker.domain", Title: "attach the custom domain " + d.Worker.Hostname + " to Worker " + d.Worker.Script,
			Needs: []string{backupAppID, "worker"}})
	}
	if a := by["worker.domain"]; a.Kind == plan.Manual {
		p.Blockers = append(p.Blockers, fmt.Sprintf("%s %s cannot be created%s", a.Resource, a.Name, firstDetail(a)))
	}

	// 6. Opt-in writes to account-wide and zone-wide settings, last of all: neither
	// protects the hostname, so a refused or damaging write never delays what does.
	// The dry run reports an unset global session as manual; only the option writes it.
	sessionStep := false
	if a := by["zero_trust.session"]; a.Kind == plan.Manual && o.Org.Found && o.Org.Unknown == "" && o.Org.SessionDuration == "" && opt.AllowOrgSessionWrite {
		add(Step{Kind: StepSession, ActionID: "zero_trust.session", Title: "set the global session duration to " + d.OrgSessionDuration + " (keeping every other organization setting)"})
		sessionStep = true
	}
	if bfm := by["zone.bot_fight_mode"]; bfm.Kind == plan.Drift && o.BotFightMode.On != nil && *o.BotFightMode.On {
		if opt.AllowBotFightModeOff {
			add(Step{Kind: StepBotFightMode, ActionID: "zone.bot_fight_mode", Title: "turn Bot Fight Mode off for the whole zone (keeping every other bot setting)"})
			others := "none"
			if len(f.OtherHostnames) > 0 {
				others = strings.Join(f.OtherHostnames, ", ")
			}
			p.Warnings = append(p.Warnings, "Bot Fight Mode is zone-wide: turning it off also affects the zone's other hostnames: "+others)
		} else {
			p.Covers = append(p.Covers, "zone.bot_fight_mode")
			p.Manual = append(p.Manual, "Bot Fight Mode is on for the whole zone. Setup leaves it, because it also affects the zone's other hostnames. "+
				"In the Cloudflare dashboard, open the domain → Security → Settings → filter Bot traffic → Bot Fight Mode → Off (docs/deploy/cloudflare.md step 6.1); "+
				"or run setup again with --allow-bot-fight-mode-off, which lists the zone's other hostnames before it turns it off")
		}
	}

	// Every need must be ok already, or be created by an earlier step.
	done := map[string]bool{}
	for _, s := range p.Steps {
		for _, n := range s.Needs {
			a, ok := by[n]
			switch {
			case !ok:
				p.Blockers = append(p.Blockers, fmt.Sprintf("%s needs %q, which the plan does not list", s.Title, n))
			case a.Kind == plan.OK:
			case a.Kind == plan.Create && done[n]:
			default:
				p.Blockers = append(p.Blockers, fmt.Sprintf("%s needs %s %q, which is %s%s. Resolve that line first; its steps are listed with it", s.Title, a.Resource, a.Name, a.Kind, firstDetail(a)))
			}
		}
		done[s.ActionID] = true
		for _, id := range s.Fulfils {
			done[id] = true
		}
	}

	// The live account's state: published, but no Access application in front of it.
	if creating(siteID) && (kind("tunnel.route") == plan.OK || kind("dns") == plan.OK) {
		n := 0
		for i, s := range p.Steps {
			if s.ActionID == siteID {
				n = i + 1
			}
		}
		p.Warnings = append(p.Warnings, fmt.Sprintf("%s is already published (tunnel route or DNS record exists) but no Access application protects it. "+
			"Setup changes nothing that publishes the hostname, and creates its Access application at step %d; the hostname stays unprotected until that step reads back ok. "+
			"Do not start cloudflared until this run reports done.", d.Hostname, n))
		if creating("access.group." + plan.GroupOfficers) {
			// Review F-7 of #134: the group decides who still gets in to a live hostname.
			count := func(key string) string {
				if k := len(opt.GroupEmails[key]); k != 1 {
					return fmt.Sprintf("%d emails", k)
				}
				return "1 email"
			}
			p.Warnings = append(p.Warnings, fmt.Sprintf("People sign in to %s today. The Officers group will hold %s and the Launchpad group %s, as given: "+
				"everyone else is locked out at the email-code step once Access is in front. Stop now and add --officers-email or --launchpad-email for each person who signs in today if any is missing. "+
				"Right after this run, give each bot and agent the services token from secrets/admin/ (docs/deploy/cloudflare.md step 5), or they are refused.",
				d.Hostname, count(plan.GroupOfficers), count(plan.GroupLaunchpad)))
		}
	}

	// cloudflare.md §6.2 also asks the skip rule to cover "All rate limiting rules" when
	// the zone has them; setup's rule does not, so that stays a manual step.
	const rateLimitStep = "docs/deploy/cloudflare.md step 6.2 says the skip rule should also tick \"All rate limiting rules\" if you have them. " +
		"In the domain: Security → Security rules → Agents and services: skip bot checks → Edit → tick All rate limiting rules → Save"
	phases, _ := o.Rules[plan.RuleSkip].Params["phases"].([]any)
	switch {
	case slices.Contains(phases, any("http_ratelimit")): // ticked already
	case f.RateLimitUnknown != "":
		p.Manual = append(p.Manual, "setup could not read the zone's rate limiting rules ("+f.RateLimitUnknown+"). If it has any: "+rateLimitStep)
	case f.RateLimitRules > 0:
		p.Manual = append(p.Manual, fmt.Sprintf("the zone has %d rate limiting rules. %s", f.RateLimitRules, rateLimitStep))
	}

	for _, a := range actions {
		if a.Kind == plan.Manual && !(a.ID == "zero_trust.session" && sessionStep) && a.ID != "worker.domain" {
			p.Covers = append(p.Covers, a.ID)
			p.Manual = append(p.Manual, a.Resource+" "+a.Name+firstDetail(a))
		}
	}
	if kind(tokenID+".secret") == plan.Unknowable && kind(tokenID) == plan.OK && !f.ServicesSecretKept {
		p.Covers = append(p.Covers, tokenID+".secret")
		p.Manual = append(p.Manual, "the host has no client secret for service token "+nameOf(d, plan.TokenServices)+
			" (Cloudflare shows it once, when the token is made, and it was made outside setup). If the bots and agents that call the dashboard still have it, nothing is wrong. "+
			"If it is lost, rotate it: Zero Trust → Access controls → Service credentials → Service Tokens → "+nameOf(d, plan.TokenServices)+" → Rotate; this replaces the secret, so give the new one to every bot")
	}
	if kind(backupTokenID+".secret") == plan.Unknowable && kind(backupTokenID) == plan.OK && !f.BackupsSecretKept {
		p.Covers = append(p.Covers, backupTokenID+".secret")
		p.Manual = append(p.Manual, "the host has no client secret for service token "+nameOf(d, plan.TokenBackups)+" in secrets/backup/access-client-secret; "+
			"if it is lost, rotate it: Zero Trust → Access controls → Service credentials → Service Tokens → "+nameOf(d, plan.TokenBackups)+
			" → Rotate, then write the new secret and its Client ID to secrets/backup/access-client-secret and secrets/backup/access-client-id (owner 10001, mode 0400)")
	}
	return p
}

// noBundle blocks a run that would create the Worker or its tables in a build without the
// embedded bundle.
const noBundle = "this build of setup carries no backup Worker bundle (it was built without the embedsink tag), so it cannot create the Worker or its tables: run setup from the release image (scripts/setup)"

func nameOf(d plan.Desired, tokenKey string) string {
	for _, t := range d.ServiceTokens {
		if t.Key == tokenKey {
			return t.Name
		}
	}
	return tokenKey
}

func firstDetail(a plan.Action) string {
	if len(a.Detail) == 0 {
		return ""
	}
	return " (" + a.Detail[0] + ")"
}

// WriteText prints the plan: warnings first, then the numbered steps, manual steps,
// skipped creates and any blocker.
func (p ApplyPlan) WriteText(w io.Writer) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Cloudflare apply plan for %s\n\n", p.Hostname)
	for _, s := range p.Warnings {
		fmt.Fprintf(&b, "  WARNING: %s\n", s)
	}
	if len(p.Warnings) > 0 {
		b.WriteByte('\n')
	}
	if len(p.Steps) == 0 {
		b.WriteString("  Nothing to create.\n")
	}
	for i, s := range p.Steps {
		fmt.Fprintf(&b, "  %2d. %s\n", i+1, s.Title)
	}
	for _, s := range p.Manual {
		fmt.Fprintf(&b, "  manual: %s\n", s)
	}
	if len(p.Blockers) > 0 {
		b.WriteString("\n  Setup will not start, and has changed nothing:\n")
		for _, s := range p.Blockers {
			fmt.Fprintf(&b, "    - %s\n", s)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
