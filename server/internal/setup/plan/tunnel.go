package plan

import "strings"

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
