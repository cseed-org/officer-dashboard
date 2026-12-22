// Package plan compares what a dashboard needs from Cloudflare (Desired) with what an
// account has (Observed) and lists the difference as Actions. It is pure: no network,
// no files. cfprovision fills Observed; the setup command renders the actions.
package plan

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Kind says what setup would do about one resource.
type Kind string

const (
	OK         Kind = "ok"         // present and as the docs describe
	Create     Kind = "create"     // missing; setup would create it
	Drift      Kind = "drift"      // present but different; reported, never changed by default
	Unknowable Kind = "unknowable" // cannot be determined from the API (secret, permission, unverified shape)
	Manual     Kind = "manual"     // a person must do this step; setup cannot
)

// Kinds lists every Kind in display order.
var Kinds = []Kind{OK, Create, Drift, Unknowable, Manual}

// Action is one line of the plan.
type Action struct {
	ID         string   `json:"id"`
	Kind       Kind     `json:"kind"`
	Resource   string   `json:"resource"`
	Name       string   `json:"name"`
	ExistingID string   `json:"existing_id,omitempty"`
	Detail     []string `json:"detail,omitempty"`
	// Info marks a drift-free line that needs nothing from the admin (a value Cloudflare
	// never returns, or one only an apply can read): it is listed "for information".
	Info bool `json:"informational,omitempty"`
	// Reach marks a drift or unknowable line with at least one finding that decides who can
	// reach the hostname (whether the Access applications exist, their destinations and
	// policies, the tunnel, route and DNS identity), as opposed to a setting such as a
	// session length that may be left as it is. Not part of the JSON.
	Reach bool `json:"-"`
}

// Seen is the common lookup outcome. When Unknown is set, Found and ID mean nothing.
type Seen struct {
	Found   bool
	ID      string
	Unknown string
}

type Observed struct {
	hostname      string // set by Diff for routed
	Zone          Zone
	Token         Token
	Org           Org
	Tunnel        Tunnel
	DNS           DNS
	IdP           Seen
	Groups        map[string]Seen // by GroupSpec key
	ServiceTokens map[string]ServiceToken
	Apps          map[string]App
	Rules         map[string]Rule
	BotFightMode  BotFightMode
	D1            Seen
	// D1Tables are the backup database's tables. Only an apply fills them: listing them
	// needs a D1 query, which is a POST, so a dry run leaves Read false.
	D1Tables Tables
	Worker   Worker
	// BackupDNS are the DNS records on the backup hostname, read when no Worker custom
	// domain holds it: Cloudflare refuses a custom domain on a hostname with a CNAME.
	BackupDNS DNS
	// OtherApps lists, per hostname (the dashboard's and the backup Worker's), every
	// Access application with a destination on that hostname, bare or with a path, that
	// matched none of the documented applications. Each carries its policies.
	OtherApps map[string][]App
}

type Zone struct {
	Seen
	Name, Status, AccountID string
	// Plan is the zone's plan.legacy_id ("free", "pro", "business", "enterprise"), which a
	// live Free zone returned; empty when Cloudflare did not return it.
	Plan string
}

// Token is the setup token's own status, from Cloudflare's verify endpoint.
type Token struct {
	Seen
	Status, ExpiresOn string
}

type Org struct {
	Seen
	AuthDomain string
	// SessionDuration is the global session duration; empty when the organization does
	// not set one (a live account omitted the key).
	SessionDuration string
}

type Tunnel struct {
	Seen
	Name, ConfigSrc string
	Status          string // inactive, degraded, healthy, down
	MatchedBy       string // "id", "cname" or "name"
	Ingress         []Ingress
	IngressUnknown  string
	// The three matching keys, in order: the tunnel ID from the host's token, the
	// tunnel ID in the hostname's CNAME target, and the doc name. TokenID and CNAMEID
	// are the IDs looked for; ByToken and ByCNAME are the tunnels those keys found in
	// the account ("" for none), and ByName lists every tunnel with the doc name.
	TokenID, CNAMEID string
	ByToken, ByCNAME string
	ByName           []string
}

type Ingress struct{ Hostname, Path, Service string }

// WildcardCovers reports whether the rule's hostname is a wildcard that takes every request
// to host. cloudflared's "*." matches any number of labels.
func (in Ingress) WildcardCovers(host string) bool {
	return strings.HasPrefix(in.Hostname, "*.") && strings.Trim(in.Path, "/") == "" &&
		strings.HasSuffix(strings.ToLower(host), strings.ToLower(in.Hostname[1:]))
}

type DNS struct {
	Unknown string
	Records []DNSRecord
}

type DNSRecord struct {
	ID, Type, Content string
	Proxied           *bool
}

type ServiceToken struct {
	Seen
	ExpiresAt string
}

type App struct {
	Seen
	Name            string
	AUD             string // the application audience tag (aud), which a live list returned
	MatchedBy       string // "destinations" (exact set), "covers" (a superset) or "name"
	Destinations    []string
	SessionDuration string
	AllowedIdPs     []string
	AutoRedirect    *bool
	ServiceAuth401  *bool
	Policies        []Policy
	PoliciesUnknown string
}

type Policy struct {
	ID, Name, Decision string
	Include            []Include
	Reusable           bool
	// Conditions is true when the policy also has require or exclude rules, which
	// setup does not compare (they can only narrow who passes).
	Conditions bool
}

// Include is one include rule: Type "group" or "service_token" with an ID, or
// "everyone", or Type "other" for any selector setup does not use.
type Include struct{ Type, ID string }

type Rule struct {
	Seen
	RulesetID string
	MatchedBy string // "description" or "expression"
	Index     int
	// Count is the number of rules in the phase's entry point ruleset; it is set whether
	// or not the rule was found, so the free rule slots can be counted.
	Count       int
	Description string
	Expression  string
	Action      string
	Enabled     *bool
	Params      map[string]any
	// PhaseEmpty means the zone has no entry point ruleset for the phase yet (404, code
	// 10003 on a live account), so the first write creates the ruleset itself.
	PhaseEmpty bool
}

type BotFightMode struct {
	Seen
	On *bool
}

type Worker struct {
	Seen
	D1BindingID    string
	BindingUnknown string
	Secrets        []string
	SecretsUnknown string
	// WorkersDev and PreviewURLs are the script's workers.dev subdomain switches.
	WorkersDev, PreviewURLs *bool
	SubdomainUnknown        string
	// Revision is the text of the plain-text binding setup uploads with the Worker
	// (sinkbundle.RevisionBinding); "" when setup did not upload it.
	Revision string
	// CompatibilityDate, CompatibilityFlags and HasModules are as the scripts list shows
	// them ("" or nil when it does not).
	CompatibilityDate  string
	CompatibilityFlags []string
	HasModules         *bool
	// SetupUpload is set when the Worker carries the marker binding only setup's own upload
	// sets (sinkbundle.SetupUploadBinding).
	SetupUpload bool
	Domain      WorkerDomain
	Scripts     int // how many Workers the account has
}

// Tables is what a read-only D1 query showed: the names in sqlite_master (Read), or why it
// could not be run (Unknown).
type Tables struct {
	Read     bool
	Names    []string // tables
	Triggers []string
	Unknown  string
	// Definitions are the CREATE statements of those tables and triggers, by name,
	// normalized with sinkbundle.NormalizeSQL ("" when sqlite_master gave none).
	Definitions map[string]string
	// Applied are the names in Wrangler's d1_migrations table, read when it exists;
	// AppliedUnknown says why they could not be read.
	Applied        []string
	AppliedUnknown string
}

type WorkerDomain struct {
	Seen
	Service string
}

// check collects findings for one action; its Kind is the worst of them.
type check struct {
	a                      Action
	drift, unknown, notes  []string
	create, manual, absent bool
	// todo are the ways forward, printed as one "What to do:" line when the action ends up
	// drift, unknowable or manual.
	todo []string
	// info marks the line as needing nothing (see Action.Info), unless it is drift.
	info bool
	// mild counts the drift findings that do not decide who reaches the hostname (mildf).
	mild int
}

// todof adds a way forward, once: two findings that share a step list it once.
func (c *check) todof(f string, a ...any) {
	if t := fmt.Sprintf(f, a...); !slices.Contains(c.todo, t) {
		c.todo = append(c.todo, t)
	}
}

func (c *check) driftf(f string, a ...any) { c.drift = append(c.drift, fmt.Sprintf(f, a...)) }

// mildf is driftf for a setting that does not decide who can reach the hostname, such as a
// session length: the line alone does not hold the stack (review S2-1 of #134).
func (c *check) mildf(f string, a ...any)    { c.driftf(f, a...); c.mild++ }
func (c *check) unknownf(f string, a ...any) { c.unknown = append(c.unknown, fmt.Sprintf(f, a...)) }
func (c *check) notef(f string, a ...any)    { c.notes = append(c.notes, fmt.Sprintf(f, a...)) }

func (c *check) done() Action {
	a := c.a
	switch {
	case c.manual:
		a.Kind = Manual
	case c.create:
		a.Kind = Create
	case len(c.drift) > 0:
		a.Kind = Drift
	case len(c.unknown) > 0:
		a.Kind = Unknowable
	default:
		a.Kind = OK
	}
	a.Detail = append(append(append(a.Detail, c.drift...), c.unknown...), c.notes...)
	if len(c.todo) > 0 && (a.Kind == Drift || a.Kind == Unknowable || a.Kind == Manual) {
		steps := make([]string, len(c.todo))
		for i, t := range c.todo {
			steps[i] = t
			if !strings.HasSuffix(t, ".") {
				steps[i] += "."
			}
		}
		a.Detail = append(a.Detail, "What to do: "+strings.Join(steps, " Or: "))
	}
	a.Info = c.info && a.Kind == Unknowable
	a.Reach = (a.Kind == Drift || a.Kind == Unknowable) && len(c.drift)+len(c.unknown) > c.mild
	return a
}

// seen applies a lookup outcome: unknown, absent (create) or found (note the ID).
// It reports whether the resource was found, so the caller goes on to compare fields.
func (c *check) seen(s Seen) bool {
	switch {
	case s.Unknown != "":
		c.unknownf("%s", s.Unknown)
		return false
	case !s.Found:
		c.create = true
		return false
	}
	c.a.ExistingID = s.ID
	return true
}

// Diff lists one action per desired resource, in a fixed order.
func Diff(d Desired, o Observed) []Action {
	o.hostname = d.Hostname
	var out []Action
	add := func(c *check) { out = append(out, c.done()) }

	zone := &check{a: Action{ID: "zone", Resource: "Zone", Name: d.Hostname}}
	switch {
	case o.Zone.Unknown != "":
		zone.unknownf("%s", o.Zone.Unknown)
	case !o.Zone.Found:
		zone.manual = true
		zone.notef("no zone in this account contains %s: add the domain and move its nameservers (docs/deploy/cloudflare.md step 0)", d.Hostname)
	default:
		zone.a.ExistingID = o.Zone.ID
		zone.a.Name = o.Zone.Name
		if o.Zone.Status != "active" {
			zone.manual = true
			zone.notef("zone is %q, not active: finish moving the nameservers (docs/deploy/cloudflare.md step 0.2)", o.Zone.Status)
		}
	}
	add(zone)
	if !o.Zone.Found || o.Zone.Unknown != "" || o.Zone.Status != "active" {
		// Everything else lives in the zone or its account; nothing more can be checked.
		return out
	}

	tok := &check{a: Action{ID: "token", Resource: "Setup token", Name: "Cloudflare API token"}}
	switch {
	case o.Token.Unknown != "":
		tok.unknownf("%s", o.Token.Unknown)
		tok.todof("check that the token was copied whole and is still active (Cloudflare dashboard → Manage account → Account API tokens), then run setup again")
	case !o.Token.Found:
		tok.unknownf("Cloudflare's verify endpoints did not answer for this token")
		tok.todof("check that the token was copied whole and is still active (Cloudflare dashboard → Manage account → Account API tokens), then run setup again")
	case o.Token.Status != "active":
		tok.driftf("token status is %q; setup needs an active token, and never changes a token itself", o.Token.Status)
		tok.todof("make a new account token (Manage account → Account API tokens) with the permissions docs/deploy/fresh-install.md step C lists, then run setup again with it")
	default:
		tok.a.Name = "active"
		if o.Token.ExpiresOn != "" {
			tok.notef("expires %s; revoke it when setup is done", o.Token.ExpiresOn)
		}
	}
	add(tok)

	org := &check{a: Action{ID: "zero_trust", Resource: "Zero Trust organization", Name: "team"}}
	switch {
	case o.Org.Unknown != "":
		org.unknownf("%s", o.Org.Unknown)
		org.todof("check that the setup token has the permissions `dashboard setup -h` lists, then run setup again")
	case !o.Org.Found:
		org.manual = true
		org.notef("Zero Trust is not set up: open it and choose a team name (docs/deploy/cloudflare.md step 0.3)")
	default:
		org.a.Name = o.Org.AuthDomain
	}
	add(org)

	ses := &check{a: Action{ID: "zero_trust.session", Resource: "Global session duration", Name: d.OrgSessionDuration + " (1 month)"}}
	switch {
	case o.Org.Unknown != "" || !o.Org.Found:
		ses.unknownf("needs the Zero Trust organization")
		ses.todof("resolve the Zero Trust organization line first; this one is read with it")
	case o.Org.SessionDuration == "":
		// The organization holds account-wide Access settings, so setup leaves this to
		// the person unless the apply engine is explicitly allowed to write it.
		ses.manual = true
		ses.notef("not set (Cloudflare's default is 24h). Setup does not write the Zero Trust organization unless allowed. " +
			"In Zero Trust: Access controls → Access settings → Set your global session duration → Edit → 1 month → Save (docs/deploy/cloudflare.md step 3); " +
			"or run `scripts/setup apply --allow-org-session-write`, which sets it only while it is unset")
	case !sameDuration(o.Org.SessionDuration, d.OrgSessionDuration):
		ses.mildf("set to %s; docs ask for %s (1 month). It applies to every Access application in the account, so setup never changes it once it is set",
			o.Org.SessionDuration, d.OrgSessionDuration)
		ses.todof("leave it if %s was chosen on purpose: officers then type a PIN every %s instead of once a month", o.Org.SessionDuration, o.Org.SessionDuration)
		ses.todof("change it yourself: Zero Trust → Access controls → Access settings → Set your global session duration → Edit → 1 month → Save " +
			"(docs/deploy/cloudflare.md step 3); it changes every application in the account")
	}
	add(ses)

	// Tunnel and its route.
	out = append(out, diffTunnel(d, o.Tunnel))

	route := &check{a: Action{ID: "tunnel.route", Resource: "Tunnel route", Name: d.Hostname + " → " + d.Tunnel.Service}}
	switch {
	case o.Tunnel.Unknown != "":
		route.unknownf("tunnel could not be read")
		route.todof("resolve the Tunnel line first; its routes are read with it")
	case !o.Tunnel.Found:
		route.create = true
	case o.Tunnel.ConfigSrc == "local":
		route.unknownf("tunnel is configured by a local cloudflared file; Cloudflare does not hold its routes, so setup can neither read nor add them")
		route.todof("check that the ingress rules in that cloudflared config.yml send %s to %s, which is where compose.cloudflare.yml runs the dashboard", d.Hostname, d.Tunnel.Service)
		route.todof("move the tunnel to remote configuration (Zero Trust → Networking → Tunnels → the tunnel → Migrate), so setup can read its routes")
	case o.Tunnel.IngressUnknown != "":
		route.unknownf("%s", o.Tunnel.IngressUnknown)
		route.todof("check that the setup token has the permissions `dashboard setup -h` lists, then run setup again")
	default:
		found, wildcard := false, Ingress{}
		for _, r := range o.Tunnel.Ingress {
			if wildcard.Hostname == "" && r.WildcardCovers(d.Hostname) {
				wildcard = r
			}
			if strings.EqualFold(r.Hostname, d.Hostname) && strings.Trim(r.Path, "/") == "" {
				found = true
				if wildcard.Hostname != "" && wildcard.Service != d.Tunnel.Service {
					route.driftf("the route of %s comes after %s, which sends its requests to %s: cloudflared uses the first route that matches", d.Hostname, wildcard.Hostname, wildcard.Service)
					route.todof("delete the route of %s (Zero Trust → Networking → Tunnels → the tunnel → Routes) and run setup again: it creates the Access applications first, then adds the route before %s. Deleting it changes nothing for visitors, as %s takes those requests now", d.Hostname, wildcard.Hostname, wildcard.Hostname)
				}
				if r.Service != d.Tunnel.Service {
					route.driftf("routes %s to %s; docs ask for %s, the dashboard container on the tunnel network. Setup keeps every route as it is",
						d.Hostname, r.Service, d.Tunnel.Service)
					route.todof("if %s is another service that should keep this hostname, give the dashboard its own hostname: set APP_URL by hand in .env and dashboard.env (setup never changes a value that is set), register https://<new hostname>/auth/callback in the Discord application, then run setup again", r.Service)
					route.todof("if not, edit the route: Zero Trust → Networking → Tunnels → the tunnel → Routes → %s → Service URL %s (this replaces where the hostname sends requests). Do it only after the Access application lines above read ok (run `scripts/setup apply` first if they say create): this step makes the hostname reach the dashboard",
						d.Hostname, d.Tunnel.Service)
				}
			}
		}
		if !found {
			route.create = true
		}
	}
	add(route)

	dns := &check{a: Action{ID: "dns", Resource: "DNS record", Name: d.Hostname}}
	switch {
	case o.DNS.Unknown != "":
		dns.unknownf("%s", o.DNS.Unknown)
		dns.todof("check that the setup token has DNS Read (`dashboard setup -h` lists every permission), then run setup again")
	case len(o.DNS.Records) == 0:
		dns.create = true
	case o.Tunnel.Unknown != "":
		dns.unknownf("the tunnel could not be read, so the CNAME target cannot be checked")
		dns.todof("resolve the Tunnel line first; the record is checked against it")
	default:
		target := ""
		if o.Tunnel.Found && o.Tunnel.Unknown == "" {
			// A tunnel's public hostname is a proxied CNAME to <tunnel-id>.cfargotunnel.com
			// (https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/routing-to-tunnel/dns/).
			target = o.Tunnel.ID + ".cfargotunnel.com"
		}
		want := "a proxied CNAME to " + target
		if target == "" {
			want = "the proxied CNAME to the tunnel that setup creates with it"
		}
		for _, r := range o.DNS.Records {
			dns.a.ExistingID = r.ID
			switch {
			case r.Type != "CNAME" || target == "" || !strings.EqualFold(strings.TrimSuffix(r.Content, "."), target):
				dns.driftf("a %s record to %s already exists; expected %s. Setup never replaces or deletes a DNS record", r.Type, orNone(r.Content), want)
				dns.todof("if the record serves something else on purpose, give the dashboard its own hostname: set APP_URL by hand in .env and dashboard.env (setup never changes a value that is set), register https://<new hostname>/auth/callback in the Discord application, then run setup again")
				dns.todof("if nothing uses it, delete it (your domain → DNS → Records) and run setup again, which creates the CNAME; the hostname does not answer in between")
			case r.Proxied == nil || !*r.Proxied: // a missing boolean is false
				dns.driftf("the CNAME to the tunnel is DNS only; expected proxied, so that requests pass Cloudflare (Access, the rules) on the way. Setup never edits a DNS record")
				dns.todof("turn the proxy on: your domain → DNS → Records → %s → Edit → Proxy status: Proxied → Save. Do it only after the Access application lines above read ok (run `scripts/setup apply` first if they say create): this step makes the hostname reach the dashboard", d.Hostname)
			}
		}
	}
	add(dns)

	const permissions = "check that the setup token has the permissions `dashboard setup -h` lists, then run setup again"
	idp := &check{a: Action{ID: "access.idp", Resource: "Identity provider", Name: "One-time PIN"}}
	idp.seen(o.IdP)
	idp.todof(permissions)
	add(idp)

	for _, g := range d.Groups {
		c := &check{a: Action{ID: "access.group." + g.Key, Resource: "Access group", Name: g.Name}}
		if c.seen(o.Groups[g.Key]) {
			if g.Key == GroupSignIn {
				c.notef("setup never compares or changes its members: the dashboard's own sync writes them (docs/deploy/cloudflare.md step 11)")
			} else {
				c.notef("membership is never compared or changed")
			}
		}
		c.todof(permissions)
		add(c)
	}

	for _, t := range d.ServiceTokens {
		ot := o.ServiceTokens[t.Key]
		c := &check{a: Action{ID: "access.service_token." + t.Key, Resource: "Service token", Name: t.Name}}
		if t.Key == TokenBackups {
			c.todof("check that the setup token has Access: Service Tokens Edit (dashboard setup -h lists every permission), then run setup again.")
		} else {
			c.todof(permissions)
		}
		found := c.seen(ot.Seen)
		if found && ot.ExpiresAt != "" {
			c.notef("expires %s", ot.ExpiresAt)
		}
		add(c)
		if found {
			s := &check{a: Action{ID: "access.service_token." + t.Key + ".secret", Resource: "Service token secret", Name: t.Name, ExistingID: ot.ID}}
			// A preview mounts no secret directory, so it cannot tell whether the file is
			// there; an apply, which has them, reports it.
			s.unknownf("Cloudflare never returns the client secret, and the preview cannot see the host's secret files: "+
				"an apply reports whether %s holds it. If it is lost, rotate it: Zero Trust → Access controls → Service credentials → Service Tokens → %s → Rotate", t.SecretFile, t.Name)
			s.info = true
			add(s)
		}
	}

	for _, spec := range d.Apps {
		out = append(out, diffApp(d, spec, o))
	}
	if a, ok := diffSignInInclude(d, o); ok {
		out = append(out, a)
	}
	out = append(out, syncTokenLine())

	for _, spec := range d.Rules {
		out = append(out, diffRule(d, spec, o.Rules[spec.Key]))
	}

	bfm := &check{a: Action{ID: "zone.bot_fight_mode", Resource: "Bot Fight Mode", Name: "off"}}
	switch {
	case o.BotFightMode.Unknown != "":
		bfm.unknownf("%s", o.BotFightMode.Unknown)
		bfm.todof("check it in the dashboard: your domain → Security → Settings → filter Bot traffic → Bot Fight Mode must be Off (docs/deploy/cloudflare.md step 6.1)")
	case o.BotFightMode.On == nil:
		bfm.unknownf("Cloudflare did not return fight_mode (the zone may use Super Bot Fight Mode)")
		bfm.todof("check it in the dashboard: your domain → Security → Settings → filter Bot traffic. Bot Fight Mode must be Off; with Super Bot Fight Mode, " +
			"the skip rule must also skip All Super Bot Fight Mode rules (docs/deploy/cloudflare.md step 6)")
	case *o.BotFightMode.On != d.BotFightMode:
		bfm.driftf("Bot Fight Mode is on for the whole zone; expected off, because agents cannot pass its challenges and no rule can skip it (docs/deploy/cloudflare.md step 6.1). " +
			"It also affects the zone's other hostnames, so setup turns it off only when asked")
		bfm.todof("turn it off yourself: your domain → Security → Settings → filter Bot traffic → Bot Fight Mode → Off")
		bfm.todof("run `scripts/setup apply --allow-bot-fight-mode-off`, which lists the zone's other hostnames before it turns it off")
	}
	add(bfm)

	db := &check{a: Action{ID: "d1", Resource: "D1 database", Name: d.D1Database}}
	db.seen(o.D1)
	db.todof("check that the setup token has D1 Edit (dashboard setup -h lists every permission), then run setup again.")
	add(db)

	out = append(out, diffMigrations(d, o))

	w := &check{a: Action{ID: "worker", Resource: "Worker", Name: d.Worker.Script}}
	elsewhere := "" // the database the Worker is bound to instead, which holds its backups
	if w.seen(o.Worker.Seen) {
		switch {
		case o.Worker.BindingUnknown != "":
			w.unknownf("%s", o.Worker.BindingUnknown)
		case o.Worker.D1BindingID == "":
			w.driftf("found no D1 binding named %s; expected %s bound to %s", d.Worker.D1Binding, d.Worker.D1Binding, d.D1Database)
		case o.D1.Unknown != "":
			w.unknownf("the D1 database could not be read, so the %s binding cannot be checked", d.Worker.D1Binding)
		case !o.D1.Found:
			w.driftf("found %s bound to D1 database %s; expected %s, which does not exist", d.Worker.D1Binding, o.Worker.D1BindingID, d.D1Database)
			elsewhere = o.Worker.D1BindingID
		case o.Worker.D1BindingID != o.D1.ID:
			w.driftf("found %s bound to D1 database %s; expected %s (%s)", d.Worker.D1Binding, o.Worker.D1BindingID, d.D1Database, o.D1.ID)
			elsewhere = o.Worker.D1BindingID
		}
		// The rest of what setup would upload (sinkbundle, from wrangler.toml), as the
		// scripts list shows it. A field Cloudflare does not show is not compared.
		if o.Worker.CompatibilityDate != "" && o.Worker.CompatibilityDate != d.Worker.CompatibilityDate {
			w.driftf("found compatibility date %s; expected %s", o.Worker.CompatibilityDate, d.Worker.CompatibilityDate)
		}
		if o.Worker.CompatibilityFlags != nil && !sameSet(o.Worker.CompatibilityFlags, d.Worker.CompatibilityFlags) {
			w.driftf("found compatibility flags %s; expected %s", list(o.Worker.CompatibilityFlags), list(d.Worker.CompatibilityFlags))
		}
		if o.Worker.HasModules != nil && !*o.Worker.HasModules {
			w.driftf("found a service-worker script; expected an ES module Worker with main module %s", d.Worker.MainModule)
		}
		for _, step := range workerFix(d, o, elsewhere) {
			w.todof("%s", step)
		}
	}
	add(w)
	out = append(out, diffWorkerVersion(d, o.Worker))
	out = append(out, diffWorkerSubdomain(o.Worker))

	sec := &check{a: Action{ID: "worker.secret", Resource: "Worker secret", Name: d.Worker.Secret}}
	switch {
	case o.Worker.Unknown != "":
		sec.unknownf("Worker could not be read")
	case !o.Worker.Found:
		sec.create = true
	case o.Worker.SecretsUnknown != "":
		sec.unknownf("%s", o.Worker.SecretsUnknown)
	case slices.Contains(o.Worker.Secrets, d.Worker.Secret):
		sec.unknownf("set, but Cloudflare never returns its value, and the preview cannot see the host's secret files")
		sec.info = true
		sec.todof("nothing while backups work. If the backup service is refused (401), the Worker's value is not the one in secrets/backup/bearer: " +
			"set it with `npx wrangler secret put BACKUP_BEARER_SECRET` in server/deploy/backup-sink and paste that file's value (docs/deploy/fresh-install.md step 4.5).")
	default:
		sec.create = true
	}
	add(sec)

	dom := &check{a: Action{ID: "worker.domain", Resource: "Worker custom domain", Name: d.Worker.Hostname}}
	if dom.seen(o.Worker.Domain.Seen) && o.Worker.Domain.Service != d.Worker.Script {
		dom.driftf("found the hostname serving Worker %q; expected Worker %q. Setup will not move a hostname another Worker uses", o.Worker.Domain.Service, d.Worker.Script)
		dom.todof("if %q no longer needs it, remove the custom domain in the dashboard (Workers & Pages → %s → Settings → Domains & Routes) and run setup again; "+
			"or choose another hostname with --backup-hostname, leaving this one as it is.", o.Worker.Domain.Service, o.Worker.Domain.Service)
	} else if !o.Worker.Domain.Found && o.Worker.Domain.Unknown == "" {
		zone := strings.ToLower(o.Zone.Name)
		switch {
		case d.Worker.Hostname != zone && !strings.HasSuffix(d.Worker.Hostname, "."+zone):
			dom.manual = true
			dom.notef("%s is not in the zone %s, which is the only zone setup works in (a workers.dev URL never is). Every step waits until it is: "+
				"choose a backup hostname in the zone, for example --backup-hostname backups.%s", d.Worker.Hostname, o.Zone.Name, o.Zone.Name)
		case o.BackupDNS.Unknown != "":
			dom.create = false
			dom.unknownf("%s; Cloudflare refuses a Worker custom domain on a hostname with a CNAME record, so setup must read them first", o.BackupDNS.Unknown)
			dom.todof("check that the setup token has DNS Edit (dashboard setup -h lists every permission), then run setup again.")
		case len(o.BackupDNS.Records) > 0:
			// https://developers.cloudflare.com/workers/configuration/routing/custom-domains/:
			// "You cannot create a Custom Domain on a hostname with an existing CNAME DNS record".
			dom.manual = true
			for _, r := range o.BackupDNS.Records {
				dom.notef("%s already has a %s record to %s [%s]. Cloudflare refuses a Worker custom domain on a hostname with an existing CNAME record, "+
					"and setup never removes a record: delete it in the dashboard (your domain → DNS → Records) if nothing uses it, or choose another hostname with --backup-hostname",
					d.Worker.Hostname, r.Type, orNone(r.Content), r.ID)
			}
		}
	}
	add(dom)

	return out
}

// internalTable reports whether a D1 table is SQLite's or Cloudflare's own, not the
// database's content: sqlite_sequence and friends, and D1's _cf_ tables.
func internalTable(name string) bool {
	return strings.HasPrefix(name, "sqlite_") || strings.HasPrefix(name, "_cf_")
}

// wranglerMigrations is the table Wrangler records applied migrations in
// (DEFAULT_MIGRATION_TABLE in packages/wrangler/src/d1/constants.ts, wrangler 4.168.0).
const wranglerMigrations = "d1_migrations"

// diffMigrations decides the backup database's schema line. Setup applies the Worker's
// migrations only to a database with no tables (the D1 list's num_tables is "Deprecated
// … no longer accurate and should not be relied upon", so only a query decides); a
// database that has tables is never altered.
func diffMigrations(d Desired, o Observed) Action {
	mig := &check{a: Action{ID: "d1.migrations", Resource: "D1 migrations", Name: d.D1Database}}
	t := o.D1Tables
	switch {
	case o.D1.Unknown != "":
		mig.unknownf("D1 database could not be read")
	case !o.D1.Found:
		mig.create = true
	case t.Unknown != "":
		mig.unknownf("%s", t.Unknown)
		mig.todof("check that the setup token has D1 Edit, then run setup again.")
		mig.todof("%s", keepDatabaseStep(d, o))
	case !t.Read:
		mig.unknownf("listing its tables needs a D1 query (a POST), which a dry run does not send; an apply lists them first and applies the Worker's migrations only if the database has no tables")
		mig.todof("nothing now: `scripts/setup apply` lists the tables in its preview, shows its plan and changes nothing until you confirm.")
		mig.info = true
	default:
		var have []string
		for _, n := range t.Names {
			if !internalTable(n) {
				have = append(have, n)
			}
		}
		sort.Strings(have)
		// SQLite's and D1's own triggers are not content either (review H-2 of #129).
		var triggers []string
		for _, n := range t.Triggers {
			if !internalTable(n) {
				triggers = append(triggers, n)
			}
		}
		if len(have) == 0 && len(triggers) == 0 {
			mig.create = true
			mig.notef("the database has no tables; setup applies the Worker's migrations and records them in %s as Wrangler does", wranglerMigrations)
			break
		}
		missing := func(want, got []string) []string {
			var out []string
			for _, w := range want {
				if !slices.Contains(got, w) {
					out = append(out, w)
				}
			}
			return out
		}
		// A migration applied only in part (a batch that stopped between statements) leaves
		// some of these out; only all of them is ok.
		var gaps []string
		missingTables := missing(d.D1Tables, have)
		if len(missingTables) > 0 {
			gaps = append(gaps, "tables "+list(missingTables))
		}
		if m := missing(d.D1Triggers, triggers); len(m) > 0 {
			gaps = append(gaps, "triggers "+list(m))
		}
		// A table or trigger of the right name but another shape (columns, types, keys,
		// checks) is not the Worker's either.
		var shapes, undefined []string
		for _, set := range []struct {
			kind  string
			names []string
			want  map[string]string
		}{{"table", have, d.D1TableDefs}, {"trigger", triggers, d.D1TriggerDefs}} {
			for _, name := range set.names {
				want, ok := set.want[name]
				got, has := t.Definitions[name]
				switch {
				case !ok:
				case !has || got == "":
					// D1 sent the row without its CREATE statement: not known, not wrong.
					undefined = append(undefined, set.kind+" "+name)
				case got != want:
					shapes = append(shapes, fmt.Sprintf("%s %s is defined as %q; the Worker's migration defines it as %q", set.kind, name, got, want))
				}
			}
		}
		if len(shapes) > 0 {
			gaps = append(gaps, "the Worker's shape ("+strings.Join(shapes, "; ")+")")
		}
		var extra []string
		for _, n := range have {
			if _, ok := d.D1TableDefs[n]; !ok && n != wranglerMigrations {
				extra = append(extra, n)
			}
		}
		if len(extra) > 0 {
			mig.notef("it also has tables the Worker does not use (%s); setup leaves them as they are", list(extra))
		}
		recorded := slices.Contains(have, wranglerMigrations)
		unreadRecord := false
		var pending []string
		switch {
		case !recorded:
		case t.AppliedUnknown != "":
			mig.unknownf("%s", t.AppliedUnknown)
			unreadRecord = true
		default:
			if pending = missing(d.D1Migrations, t.Applied); len(pending) > 0 {
				gaps = append(gaps, wranglerMigrations+" rows "+list(pending))
			}
		}
		if len(undefined) > 0 {
			mig.unknownf("D1 did not return the definition of %s, so setup cannot check their shape. Setup never alters a database that already has tables, so it cannot lose data",
				strings.Join(undefined, ", "))
		}
		if unreadRecord { // a record has no definition (review H-4 of #129)
			mig.unknownf("setup could not read Wrangler's %s record, so it cannot tell which migrations ran. Setup never alters a database that already has tables, so it cannot lose data",
				wranglerMigrations)
		}
		if len(gaps) > 0 {
			mig.driftf("found tables %s; expected the Worker's schema, but it lacks %s. Setup never alters a database that already has tables, so it cannot lose data",
				list(have), strings.Join(gaps, " and "))
		}
		if len(gaps) == 2 && len(undefined) == 0 && olderRevision(d, missingTables, pending) {
			mig.todof("apply the pending migrations (%s) with `npx wrangler d1 migrations apply %s --remote` (%s)", list(pending), d.D1Database, wranglerHere(o))
			break
		}
		if len(gaps) > 0 || len(undefined) > 0 || unreadRecord {
			mig.todof("%s", keepDatabaseStep(d, o))
			if len(shapes) > 0 {
				mig.todof("%s", rebuildStep(d, o))
			} else if len(gaps) > 0 {
				mig.todof("%s", finishMigrationStep(d, o, recorded, pending))
			}
			mig.todof("%s", deleteDatabaseStep(d, o))
			mig.todof("%s", separateInstall)
			break
		}
		if !recorded {
			mig.notef("no %s table: the tables were made without Wrangler's record, so `wrangler d1 migrations apply` would try them again and fail", wranglerMigrations)
		}
	}
	return mig.done()
}

// olderRevision reports whether a database is an older Worker revision's, intact: the
// pending migrations are the last ones, and the missing tables are exactly theirs.
// Wrangler can then apply them, and they only add tables.
func olderRevision(d Desired, missingTables, pending []string) bool {
	if len(pending) == 0 || len(pending) > len(d.D1Migrations) || !slices.Equal(pending, d.D1Migrations[len(d.D1Migrations)-len(pending):]) {
		return false
	}
	var theirs []string
	for _, m := range pending {
		theirs = append(theirs, d.D1MigrationTables[m]...)
	}
	slices.Sort(theirs)
	got := slices.Clone(missingTables)
	slices.Sort(got)
	return slices.Equal(theirs, got)
}

// The ways forward for a backup database setup will not touch, safest first. Each Wrangler
// command says where to run it: in server/deploy/backup-sink, Wrangler uses the
// database_id in its wrangler.toml, which ships as a placeholder.

// wranglerHere says where a `wrangler d1` command for the backup database runs.
func wranglerHere(o Observed) string {
	return fmt.Sprintf("in server/deploy/backup-sink, after setting database_id in its wrangler.toml to %s and running npm ci", orNone(o.D1.ID))
}

// d1Command is a `wrangler d1 execute` command line for the backup database.
func d1Command(d Desired, sql string) string {
	return fmt.Sprintf("`npx wrangler d1 execute %s --remote --command \"%s\"`", d.D1Database, sql)
}

// keepDatabaseStep leaves the database alone: if its tables are the Worker's after all,
// the admin deploys the Worker, and setup adopts it (the custom domain needs only the
// Worker and the backup app, not this line).
func keepDatabaseStep(d Desired, o Observed) string {
	return fmt.Sprintf("if the tables are the Worker's, leave the database as it is: compare the output of %s (%s) with server/deploy/backup-sink/migrations; "+
		"if they match, deploy the Worker yourself (docs/deploy/fresh-install.md step 4, items 5 and 6) and run setup again: it adopts the Worker and continues.",
		d1Command(d, "SELECT name, sql FROM sqlite_master"), wranglerHere(o))
}

// finishMigrationStep adds only what is missing; it removes nothing.
func finishMigrationStep(d Desired, o Observed, recorded bool, pending []string) string {
	var record []string
	if !recorded {
		record = append(record, d1Command(d, "CREATE TABLE d1_migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE, applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)"))
		pending = d.D1Migrations
	}
	for _, name := range pending {
		record = append(record, d1Command(d, fmt.Sprintf("INSERT INTO d1_migrations (name) VALUES ('%s')", name)))
	}
	step := fmt.Sprintf("to finish it in place, run only the CREATE statements in server/deploy/backup-sink/migrations that the line says are missing, each with %s (%s)",
		d1Command(d, "<the statement>"), wranglerHere(o))
	if len(record) > 0 {
		step += ", then record the migrations with " + strings.Join(record, " and then ")
	}
	return step + ". This only adds; it removes nothing."
}

// rebuildStep: a table of another shape cannot be fixed in place.
func rebuildStep(d Desired, o Observed) string {
	return fmt.Sprintf("a table of another shape can only be rebuilt, which means exporting its data first: `npx wrangler d1 export %s --remote --output %s-export.sql` (%s), "+
		"then replacing the table with the one in its migration and loading back what still fits. Setup never does this.", d.D1Database, d.D1Database, wranglerHere(o))
}

// deleteDatabaseStep is destructive, so it is never first, and it says what it costs.
func deleteDatabaseStep(d Desired, o Observed) string {
	return fmt.Sprintf("only if the database holds no backups: check with %s (%s; an error that snapshots does not exist also means none). "+
		"Deleting a database is permanent: every backup in it is lost, and a Worker bound to it stops working until it is bound to a new one. "+
		"If the count is 0, delete it (Workers & Pages → D1 → %s → Settings → Delete) and run setup again, which creates it afresh.",
		d1Command(d, "SELECT count(*) FROM snapshots"), wranglerHere(o), d.D1Database)
}

// separateInstall is offered last, and says what it does not do.
const separateInstall = "start a separate install with --name-prefix and its own APP_URL and backup hostname: it makes a fresh database and Worker beside these, and does not fix this install's backups."

func nameOfToken(d Desired, key string) string {
	for _, t := range d.ServiceTokens {
		if t.Key == key {
			return t.Name
		}
	}
	return key
}

func sameSet(a, b []string) bool {
	x, y := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	return slices.Equal(x, y)
}

// workerFix is the way forward for an existing Worker that differs from what setup would
// upload: setup itself never uploads over it. elsewhere is the database it is bound to
// instead of the expected one, which holds the backups it has taken. The redeploy comes
// first; deleting is last, with what it costs.
func workerFix(d Desired, o Observed, elsewhere string) []string {
	bind := o.D1.ID
	var steps []string
	if elsewhere != "" {
		bind = elsewhere
		steps = append(steps, fmt.Sprintf("your existing backups are in D1 database %s; keep that binding unless you mean to start the backups over: "+
			"the backup service restores only from the database the Worker is bound to. Kept, this line stays drift and is safe to leave", elsewhere))
	}
	steps = append(steps, fmt.Sprintf("setup never changes an existing Worker, because an upload replaces its whole script, bindings and secrets. "+
		"Redeploy it with Wrangler: %s. That replaces its script and settings and keeps its secret", deployHere(bind, "")))
	lost := "The database and its backups are not touched"
	if elsewhere != "" {
		lost = fmt.Sprintf("The new Worker is bound to %s, so restore no longer sees the backups in %s", d.D1Database, elsewhere)
	}
	steps = append(steps, fmt.Sprintf("delete it only if you mean to replace it. Deleting a Worker is permanent: it detaches the custom domain %s, "+
		"and backups fail until setup runs again and uploads a new one with the bearer in secrets/backup/bearer. %s. "+
		"To delete it: Workers & Pages → %s → Settings → Delete, then run setup again", d.Worker.Hostname, lost, d.Worker.Script))
	return append(steps, separateInstall)
}

// deployHere is the Wrangler deploy of this release's Worker, with where to run it and
// what to set first: wrangler.toml's database_id ships as a placeholder, and is set to the
// database the Worker is bound to, so the backups it holds stay in view.
func deployHere(dbID, extra string) string {
	return fmt.Sprintf("in this release's server/deploy/backup-sink, set database_id in wrangler.toml to %s, run npm ci, then npx wrangler deploy%s "+
		"(docs/deploy/fresh-install.md step 4, item 6)", orNone(dbID), extra)
}

// upgradeStep is how an admin moves an existing Worker to this image's revision.
func upgradeStep(rev int, dbID string) string {
	return fmt.Sprintf("setup never uploads over an existing Worker, because an upload replaces its whole script, bindings and secrets. "+
		"To upgrade it, redeploy it with Wrangler: %s, so setup can read the revision", deployHere(dbID, fmt.Sprintf(" --var %s:%d", WorkerRevisionBinding, rev)))
}

// diffWorkerVersion compares the revision setup labelled the Worker with when it uploaded
// it with the one this image carries.
func diffWorkerVersion(d Desired, w Worker) Action {
	c := &check{a: Action{ID: "worker.version", Resource: "Worker version", Name: fmt.Sprintf("revision %d", d.Worker.Revision)}}
	switch {
	case w.Unknown != "":
		c.unknownf("Worker could not be read")
	case !w.Found:
		c.create = true
	case w.BindingUnknown != "":
		c.unknownf("%s", w.BindingUnknown)
	case w.Revision == "":
		c.unknownf("Cloudflare shows no %s binding on it (it was deployed with Wrangler, or before this version of setup), so its revision is not known here", WorkerRevisionBinding)
		c.info = true
		c.todof("nothing, unless you want setup to see the revision: backups keep working, and the backup service alerts if the Worker is ever too old for it. "+
			"To label it, redeploy it with Wrangler: %s.", deployHere(w.D1BindingID, fmt.Sprintf(" --var %s:%d", WorkerRevisionBinding, d.Worker.Revision)))
	default:
		n, err := strconv.Atoi(w.Revision)
		switch {
		case err != nil:
			c.driftf("its %s binding is %q, which is not a revision", WorkerRevisionBinding, w.Revision)
		case n < d.Worker.Revision:
			c.driftf("it runs revision %d; this image carries revision %d. %s", n, d.Worker.Revision, upgradeStep(d.Worker.Revision, w.D1BindingID))
		case n > d.Worker.Revision:
			c.driftf("it runs revision %d, newer than this image's revision %d: update the image (scripts/update) rather than the Worker", n, d.Worker.Revision)
		}
	}
	return c.done()
}

// diffWorkerSubdomain checks fresh-install.md §4.6: "Keep `workers_dev` and `preview_urls`
// disabled." On a Worker setup uploaded (it carries setup's upload marker, which no
// upgrade step sets), switches still on mean an interrupted run, so turning them off
// completes setup's own create. On any other Worker they are drift.
func diffWorkerSubdomain(w Worker) Action {
	c := &check{a: Action{ID: "worker.subdomain", Resource: "workers.dev and preview URLs", Name: "off"}}
	switch {
	case w.Unknown != "":
		c.unknownf("Worker could not be read")
	case !w.Found:
		c.create = true
	case w.SubdomainUnknown != "":
		c.unknownf("%s", w.SubdomainUnknown)
	default: // a missing boolean is false
		dev := w.WorkersDev != nil && *w.WorkersDev
		prev := w.PreviewURLs != nil && *w.PreviewURLs
		switch {
		case !dev && !prev:
		case w.SetupUpload:
			c.create = true
			c.notef("on (workers.dev %v, preview URLs %v), and setup uploaded this Worker: an interrupted run left them on, so setup turns them off", dev, prev)
		default:
			if dev {
				c.driftf("the workers.dev URL is on; docs ask for workers_dev disabled")
			}
			if prev {
				c.driftf("preview URLs are on; docs ask for preview_urls disabled")
			}
			c.todof("%s", "setup changes switches only on a Worker it uploaded itself. Turn them off in the dashboard: Workers & Pages → the Worker → Settings → "+
				"Domains & Routes → workers.dev → Disable, and Preview URLs → Disable; or redeploy it with Wrangler (its wrangler.toml keeps both off): "+
				deployHere(w.D1BindingID, "")+".")
		}
	}
	return c.done()
}

// diffTunnel matches by the host's token ID, then the hostname's CNAME target, then the
// doc name, and reports any key that points at another tunnel, or at none, as drift.
func diffTunnel(d Desired, t Tunnel) Action {
	c := &check{a: Action{ID: "tunnel", Resource: "Tunnel", Name: d.Tunnel.Name}}
	if !c.seen(t.Seen) {
		if t.Unknown == "" && t.TokenID != "" {
			c.notef("the host's tunnel token names tunnel %s, which is not in this account", t.TokenID)
		}
		if t.Unknown != "" {
			c.todof("check that the setup token has the permissions `dashboard setup -h` lists, then run setup again")
		}
		return c.done()
	}
	by := map[string]string{"id": "the host's tunnel token", "cname": "the hostname's CNAME record", "name": "name"}[t.MatchedBy]
	if t.TokenID != "" && t.ByToken == "" {
		c.driftf("the host's tunnel token names tunnel %s, which is not in this account; tunnel %s was matched by %s instead. "+
			"Expected the token and the tunnel to be the same one; setup never replaces the token file", t.TokenID, t.ID, by)
		c.todof("check that the setup token is for the account that holds tunnel %s; if it is, run setup with that account's token", t.TokenID)
		c.todof("if tunnel %s is gone, move secrets/tunnel-token aside (keep it until the dashboard works again) and run setup again, which fetches the token of tunnel %s", t.TokenID, t.ID)
	}
	if t.CNAMEID != "" && t.ByCNAME == "" {
		c.driftf("the hostname's CNAME points at tunnel %s, which is not in this account; tunnel %s was matched by %s instead. "+
			"Expected the record to point at the tunnel setup uses; setup never edits a DNS record", t.CNAMEID, t.ID, by)
		c.todof("check that the setup token is for the account that holds tunnel %s", t.CNAMEID)
		c.todof("if that tunnel is gone, point the record at %s.cfargotunnel.com: your domain → DNS → Records → %s → Edit (this replaces where the hostname goes). Do it only after the Access application lines above read ok (run `scripts/setup apply` first if they say create): this step makes the hostname reach the dashboard", t.ID, d.Hostname)
	}
	if t.ByCNAME != "" && t.ByCNAME != t.ID {
		c.driftf("the hostname's CNAME points at tunnel %s, not at %s, the tunnel matched by %s; expected both to be the same tunnel", t.ByCNAME, t.ID, by)
		c.todof("if %s is the tunnel cloudflared runs, run setup with --tunnel-id %s so it uses that one. Do it only after the Access application lines above read ok (run `scripts/setup apply` first if they say create): this step makes the hostname reach the dashboard", t.ByCNAME, t.ByCNAME)
		c.todof("if not, point the record at %s.cfargotunnel.com: your domain → DNS → Records → %s → Edit (this replaces where the hostname goes). Do it only after the Access application lines above read ok (run `scripts/setup apply` first if they say create): this step makes the hostname reach the dashboard", t.ID, d.Hostname)
	}
	for _, id := range t.ByName {
		if id != t.ID {
			c.driftf("tunnel %s is also named %q but is not the tunnel matched by %s; expected one tunnel with that name. Setup uses %s and never deletes or renames a tunnel",
				id, d.Tunnel.Name, by, t.ID)
			c.todof("if %s is the tunnel cloudflared runs, run setup with --tunnel-id %s so it uses that one. Do it only after the Access application lines above read ok (run `scripts/setup apply` first if they say create): this step makes the hostname reach the dashboard", id, id)
			c.todof("if %s is unused (no connector), rename it, or delete it, in Zero Trust → Networking → Tunnels (deleting is permanent: its token stops working)", id)
		}
	}
	if t.Name != d.Tunnel.Name {
		c.notef("named %q (matched by %s)", t.Name, by)
		prefixCheck(c, d, t.Name, d.Tunnel.Name)
	}
	if t.Status == "inactive" || t.Status == "down" {
		c.notef("%s: no cloudflared connector is running", t.Status)
	}
	return c.done()
}

// prefixNote marks a resource matched by hostname or expression whose name lacks the
// run's --name-prefix: on the real install's hostname, a prefixed run finds the real install.
const prefixNote = "lacks the name prefix"

// prefixCheck flags name, found by hostname, CNAME or expression for a resource whose
// desired (prefixed) name is want. Besides a missing prefix it catches the real
// install's own name when the prefix happens to begin it: with prefix "officer-" the
// real tunnel "officer-dashboard" starts with the prefix but is the unprefixed name.
func prefixCheck(c *check, d Desired, name, want string) {
	p := d.NamePrefix
	if p != "" && (!strings.HasPrefix(name, p) || name == strings.TrimPrefix(want, p)) {
		c.driftf("matched %q, which %s %q: this hostname belongs to another install; a staging install needs its own hostname", name, prefixNote, d.NamePrefix)
		c.todof("run the staging install from its own deploy directory with its own hostname as well as --name-prefix: give it with `scripts/setup host --app-url` there, or set APP_URL by hand in .env and dashboard.env if it is already set (setup never changes a value that is set), and register its https://<staging hostname>/auth/callback in the Discord application; setup changes nothing of the other install")
	}
}

// PrefixConflict reports whether a --name-prefix run matched resources whose names lack
// the prefix, which means it is looking at another install on the same hostname.
func PrefixConflict(d Desired, actions []Action) bool {
	if d.NamePrefix == "" {
		return false
	}
	for _, a := range actions {
		for _, line := range a.Detail {
			if strings.Contains(line, prefixNote) {
				return true
			}
		}
	}
	return false
}

func diffApp(d Desired, spec AppSpec, o Observed) Action {
	app := o.Apps[spec.Key]
	c := &check{a: Action{ID: "access.app." + spec.Key, Resource: "Access application", Name: spec.Name}}
	if spec.Key == AppBackups {
		c.todof("setup never edits an Access application. Fix it in Zero Trust → Access controls → Applications → the application on %s: "+
			"its only policy should be Service Auth for the service token %s, with no Allow or Bypass policy (docs/deploy/fresh-install.md step 4.4).", spec.Destinations[0], nameOfToken(d, spec.Policy.ServiceToken))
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
		var extra []string
		for _, dest := range app.Destinations {
			if !slices.Contains(spec.Destinations, dest) {
				extra = append(extra, dest)
			}
		}
		c.driftf("%q already covers %s along with %s; docs ask for an application with exactly %s. Setup will not add another application on the same paths", app.Name, list(spec.Destinations), list(extra), list(spec.Destinations))
	case "name":
		c.driftf("matched by its name, it covers %s; docs ask for %s", list(app.Destinations), list(spec.Destinations))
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
		in.labels = append(in.labels, "service token "+nameOfToken(d, p.ServiceToken)+" ("+orNew(o.ServiceTokens[p.ServiceToken].ID)+")")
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

// ruleWhere is where each rule lives in the Cloudflare dashboard, and the
// docs/deploy/cloudflare.md step that describes it.
var ruleWhere = map[string]struct{ menu, step string }{
	RuleSkip:   {"your domain → Security → Security rules", "6.2"},
	RuleCache:  {"your domain → Caching → Cache Rules", "7"},
	RuleConfig: {"your domain → Rules → Overview", "8"},
}

func diffRule(d Desired, spec RuleSpec, r Rule) Action {
	c := &check{a: Action{ID: "rule." + spec.Key, Resource: "Rule (" + spec.Phase + ")", Name: spec.Description}}
	where := ruleWhere[spec.Key]
	if !c.seen(r.Seen) {
		if r.PhaseEmpty {
			c.notef("the zone has no %s ruleset yet; the first write creates it", spec.Phase)
		}
		if r.Unknown != "" {
			c.todof("check that the setup token has the permissions `dashboard setup -h` lists, then run setup again")
		}
		return c.done()
	}
	steps := func() {
		// Setup appends rules one at a time and never edits or removes one, so that no
		// other rule in the phase can change: each fix is the admin's.
		c.todof("setup never edits a rule: open %s → %q → Edit, and set what these lines name as docs/deploy/cloudflare.md step %s shows, then run setup again to check",
			where.menu, r.Description, where.step)
		c.todof("delete that rule there and run setup again, which adds it as documented (until then its requests lose what the rule did)")
	}
	if r.MatchedBy == "expression" {
		c.notef("described as %q (matched by expression)", r.Description)
		prefixCheck(c, d, r.Description, spec.Description)
	}
	if r.Expression != spec.Expression {
		c.driftf("its expression differs from the one docs/deploy/cloudflare.md step %s gives for %s", where.step, d.Hostname)
	}
	if r.Action != spec.Action {
		c.driftf("action is %s, docs ask for %s", orNone(r.Action), spec.Action)
	}
	if r.Enabled != nil && !*r.Enabled {
		c.driftf("rule is disabled; docs ask for it on")
	}
	keys := make([]string, 0, len(spec.Params))
	for k := range spec.Params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		want, got := spec.Params[k], r.Params[k]
		if got == nil {
			c.unknownf("action_parameters.%s not returned, so it cannot be compared with docs/deploy/cloudflare.md step %s", k, where.step)
			continue
		}
		if !paramMatches(want, got) {
			c.driftf("action_parameters.%s is %v, docs ask for %v", k, got, want)
		}
	}
	switch spec.Position {
	case "first":
		if r.Index != 0 {
			c.driftf("rule is number %d of %d; docs ask for it first, so no rule before it acts on these requests", r.Index+1, r.Count)
		}
	case "last":
		if r.Index != r.Count-1 {
			c.driftf("rule is number %d of %d; docs ask for it last, so no later rule overrides it", r.Index+1, r.Count)
		}
	}
	steps()
	return c.done()
}

func paramMatches(want, got any) bool {
	wl, ok := want.([]any)
	if !ok {
		return reflect.DeepEqual(want, got)
	}
	gl, ok := got.([]any)
	if !ok {
		return false
	}
	for _, w := range wl {
		if !slices.ContainsFunc(gl, func(g any) bool { return reflect.DeepEqual(w, g) }) {
			return false
		}
	}
	return true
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

// routed reports whether the tunnel routes the dashboard hostname: by its own route to any
// service, or by a wildcard to the dashboard's.
func routed(o Observed, service string) bool {
	if !o.Tunnel.Found {
		return false
	}
	for _, in := range o.Tunnel.Ingress {
		if in.WildcardCovers(o.hostname) {
			return in.Service == service // cloudflared uses the first route that matches
		}
		if in.Hostname != "" && strings.Trim(in.Path, "/") == "" && strings.EqualFold(in.Hostname, o.hostname) {
			return true
		}
	}
	return false
}

func sameDuration(a, b string) bool {
	if a == b {
		return true
	}
	da, ea := time.ParseDuration(a)
	db, eb := time.ParseDuration(b)
	return ea == nil && eb == nil && da == db
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func list(s []string) string {
	if len(s) == 0 {
		return "(none)"
	}
	return strings.Join(s, ", ")
}

// Summary counts actions by kind.
func Summary(actions []Action) map[Kind]int {
	m := map[Kind]int{}
	for _, k := range Kinds {
		m[k] = 0
	}
	for _, a := range actions {
		m[a.Kind]++
	}
	return m
}

// orNew is a resource ID for a label, or says the resource is still to be created.
func orNew(id string) string {
	if id == "" {
		return "not created yet"
	}
	return id
}
