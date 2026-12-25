// Package plan compares what a dashboard needs from Cloudflare (Desired) with what an
// account has (Observed) and lists the difference as Actions. It is pure: no network,
// no files. cfprovision fills Observed; the setup command renders the actions.
package plan

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// check collects findings for one action; its Kind is the worst of them.
type check struct {
	a                     Action
	drift, unknown, notes []string
	create, manual        bool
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
