package cfprovision

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"officerdashboard/internal/setup/cfapi"
	"officerdashboard/internal/setup/plan"
)

// createTunnel: POST /accounts/{account_id}/cfd_tunnel {"name", "config_src":"cloudflare"}
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/methods/create/
// (config_src: "If `cloudflare`, manage the tunnel on the Zero Trust dashboard."; the
// reference: "After creation, retrieve its token". The response schema lists no token,
// but the API guide's example response has one; either way it goes to the sink first.)
func (e *Engine) createTunnel(ctx context.Context, s Step) (string, error) {
	body := map[string]any{"name": e.d.Tunnel.Name, "config_src": "cloudflare"}
	var r struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := e.send(ctx, s, "POST", e.accountPath("/cfd_tunnel"),
		"https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/methods/create/",
		"Cloudflare Tunnel Edit", body, &r); err != nil {
		return "", err
	}
	if r.ID == "" {
		e.out.add(r.Token)
		return "", &ShapeError{Step: s.Title, Missing: "the tunnel id", Recovery: "Run setup again: it finds the tunnel by name"}
	}
	e.created[r.ID] = true
	if r.Token != "" {
		if err := e.keepSecret(ctx, Secret{Name: SecretTunnelToken, ResourceID: r.ID, Value: r.Token}, tunnelRecovery(e.d.Tunnel.Name)); err != nil {
			return r.ID, err
		}
	} else if err := e.fetchTunnelToken(ctx, s, r.ID); err != nil {
		return r.ID, err
	}
	return r.ID, e.verify(ctx, s, r.ID)
}

func tunnelRecovery(name string) string {
	return "The tunnel exists and Cloudflare can return its token again: fix the host's secret files and run setup again, " +
		"or open Zero Trust → Networks → Tunnels → " + name + " and copy the token"
}

// fetchTunnelToken: GET /accounts/{account_id}/cfd_tunnel/{tunnel_id}/token
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/subresources/token/methods/get/
// ("result: string"; it accepts only Write permissions, so it needs Cloudflare Tunnel Edit).
func (e *Engine) fetchTunnelToken(ctx context.Context, s Step, id string) error {
	path := e.accountPath("/cfd_tunnel/" + url.PathEscape(id) + "/token")
	var tok string
	if err := e.read.Get(ctx, path, nil, &tok); err != nil {
		if cfapi.IsForbidden(err) {
			return &PermissionError{Permission: "Cloudflare Tunnel Edit", Method: "GET", Path: path, Cause: err.Error()}
		}
		return fmt.Errorf("%s: fetching the tunnel token failed (%v). %s", s.Title, err, tunnelRecovery(e.d.Tunnel.Name))
	}
	if tok == "" {
		return &ShapeError{Step: s.Title, ResourceID: id, Missing: "the tunnel token", Recovery: tunnelRecovery(e.d.Tunnel.Name)}
	}
	return e.keepSecret(ctx, Secret{Name: SecretTunnelToken, ResourceID: id, Value: tok}, tunnelRecovery(e.d.Tunnel.Name))
}

func (e *Engine) tunnelConfigPath() string {
	return e.accountPath("/cfd_tunnel/" + url.PathEscape(e.o.Tunnel.ID) + "/configurations")
}

// tunnelConfig reads the tunnel's whole remote configuration, keeping every field.
// GET /accounts/{account_id}/cfd_tunnel/{tunnel_id}/configurations
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/subresources/configurations/methods/get/
// A PUT replaces the configuration, so setup writes one only when it could read it. A
// 404 counts as "no configuration yet" only for a tunnel this run created, or one with
// the doc name that has never had a connection (one left by an interrupted run).
func (e *Engine) tunnelConfig(ctx context.Context) (map[string]json.RawMessage, error) {
	id := e.o.Tunnel.ID
	path := e.tunnelConfigPath()
	var res struct {
		Config map[string]json.RawMessage `json:"config"`
	}
	err := e.read.Get(ctx, path, nil, &res)
	switch {
	case err == nil:
	case cfapi.IsNotFound(err):
		fresh, ferr := e.neverConnected(ctx, id)
		if ferr != nil {
			return nil, ferr
		}
		if !e.created[id] && !fresh {
			return nil, fmt.Errorf("Cloudflare answered 404 for the configuration of tunnel %s, which has been used before; a route is added by replacing the whole configuration, so setup will not write one it could not read (%v)", id, err) //nolint:staticcheck // Cloudflare is a name
		}
	default:
		return nil, e.readErr("Cloudflare Tunnel Read", "GET", path, err)
	}
	if res.Config == nil {
		res.Config = map[string]json.RawMessage{}
	}
	return res.Config, nil
}

// neverConnected reports whether the tunnel has the doc name and no recorded connection
// (conns_active_at null), from GET /accounts/{account_id}/cfd_tunnel?uuid=…
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/methods/list/
func (e *Engine) neverConnected(ctx context.Context, id string) (bool, error) {
	type tun struct {
		ID            string  `json:"id"`
		Name          string  `json:"name"`
		ConnsActiveAt *string `json:"conns_active_at"`
	}
	path := e.accountPath("/cfd_tunnel")
	all, err := cfapi.ListAll[tun](ctx, e.read, path, url.Values{"uuid": {id}, "is_deleted": {"false"}})
	if err != nil {
		return false, e.readErr("Cloudflare Tunnel Read", "GET", path, err)
	}
	for _, t := range all {
		if strings.EqualFold(t.ID, id) {
			return t.Name == e.d.Tunnel.Name && t.ConnsActiveAt == nil, nil
		}
	}
	return false, nil
}

// route adds the dashboard's ingress rule, keeping every other rule, every other config
// field and the catch-all last. It goes before a wildcard that covers the hostname:
// cloudflared uses the first rule that matches.
// PUT /accounts/{account_id}/cfd_tunnel/{tunnel_id}/configurations {"config": {…}}
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/subresources/configurations/methods/update/
// ("Replaces the configuration for a remotely managed Cloudflare Tunnel, including its
// ingress rules and origin request settings."; ingress items {hostname, service, path,
// originRequest}). The catch-all {"service":"http_status:404"} is the API guide's
// https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/get-started/create-remote-tunnel-api/
func (e *Engine) route(ctx context.Context, s Step) error {
	path := e.tunnelConfigPath()
	cfg, err := e.tunnelConfig(ctx)
	if err != nil {
		return err
	}
	var ingress []map[string]json.RawMessage
	if raw, ok := cfg["ingress"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &ingress); err != nil {
			return &RejectedError{Step: s.Title, Method: "PUT", Path: path, Cause: "the tunnel's ingress rules have a shape setup does not know"}
		}
	}
	ours := map[string]json.RawMessage{"hostname": jsonString(e.d.Hostname), "service": jsonString(e.d.Tunnel.Service)}
	catchAll := map[string]json.RawMessage{"service": jsonString("http_status:404")}
	var next []map[string]json.RawMessage
	switch {
	case len(ingress) == 0:
		next = []map[string]json.RawMessage{ours, catchAll}
	case isCatchAll(ingress[len(ingress)-1]):
		at := slices.IndexFunc(ingress, func(r map[string]json.RawMessage) bool {
			return plan.Ingress{Hostname: stringField(r, "hostname")}.WildcardCovers(e.d.Hostname) // whatever its path
		})
		if at < 0 {
			at = len(ingress) - 1
		}
		next = slices.Insert(slices.Clone(ingress), at, ours)
	default:
		return &RejectedError{Step: s.Title, Method: "PUT", Path: path, Cause: "the tunnel's last ingress rule is not a catch-all; setup will not edit routes it does not understand"}
	}
	for _, r := range ingress {
		if h := stringField(r, "hostname"); strings.EqualFold(h, e.d.Hostname) && strings.Trim(stringField(r, "path"), "/") == "" {
			return &RejectedError{Step: s.Title, Method: "PUT", Path: path, Cause: "the tunnel already routes " + e.d.Hostname}
		}
	}
	newCfg := map[string]any{}
	for k, v := range cfg {
		newCfg[k] = v
	}
	newCfg["ingress"] = next
	wantIngress, err := json.Marshal(next)
	if err != nil {
		return err
	}
	// The GET and this PUT are milliseconds apart and the PUT carries no version
	// precondition (none is documented), so an edit made in the dashboard in between
	// would be lost. That risk is accepted; the read-back below catches it for every key
	// the GET returned.
	saved, err := e.savedPut(ctx, s, path,
		"https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/subresources/configurations/methods/update/",
		"Cloudflare Tunnel Edit", "tunnel-configuration", cfg, map[string]json.RawMessage{"ingress": wantIngress}, "ingress", map[string]any{"config": newCfg})
	if err != nil {
		return err
	}
	after, err := e.tunnelConfig(ctx)
	if err != nil {
		return fmt.Errorf("%s: the write succeeded, but reading it back failed (old values saved to %s): %w", s.Title, saved, err)
	}
	// A key Cloudflare adds on its own (a fresh tunnel's warp-routing default, say) is
	// reported, not failed; a key that was there before must be unchanged.
	changed, added := changedKeys(cfg, after, "ingress")
	for _, k := range added {
		fmt.Fprintf(e.out, "  note: Cloudflare now also returns config.%s = %s\n", k, after[k])
	}
	if !jsonEqual(after["ingress"], next) {
		changed = append(changed, "ingress")
	}
	if len(changed) > 0 {
		got := []string{}
		for _, k := range changed {
			got = append(got, fmt.Sprintf("config.%s: was %s, now %s", k, orMissing(cfg[k]), orMissing(after[k])))
		}
		got = append(got, "old values saved to "+saved+"; the next run compares them with Cloudflare and stops if anything is still wrong")
		return &VerifyError{Step: s.Title, ResourceID: e.o.Tunnel.ID, Expected: "the previous routes in order, with " + e.d.Hostname + " added before the catch-all or the wildcard that covers it, and nothing else to change", Got: got}
	}
	if err := os.Remove(saved); err != nil {
		return err
	}
	return e.verify(ctx, s, "")
}

func isCatchAll(r map[string]json.RawMessage) bool {
	return stringField(r, "hostname") == "" && stringField(r, "path") == "" && stringField(r, "service") != ""
}

// dns: POST /zones/{zone_id}/dns_records
// {"type":"CNAME","name":<host>,"content":"<tunnel-id>.cfargotunnel.com","proxied":true,"ttl":1}
// https://developers.cloudflare.com/api/resources/dns/subresources/records/methods/create/
// (content "A valid hostname"; ttl "Setting to 1 means 'automatic'"). The API does not
// create this record with the route, unlike the dashboard's "Add route":
// https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/get-started/create-remote-tunnel-api/
func (e *Engine) dns(ctx context.Context, s Step) (string, error) {
	body := map[string]any{"type": "CNAME", "name": e.d.Hostname, "content": e.o.Tunnel.ID + ".cfargotunnel.com", "proxied": true, "ttl": 1}
	var r struct {
		ID string `json:"id"`
	}
	if err := e.send(ctx, s, "POST", e.zonePath("/dns_records"),
		"https://developers.cloudflare.com/api/resources/dns/subresources/records/methods/create/", "DNS Edit", body, &r); err != nil {
		return "", err
	}
	return r.ID, e.verify(ctx, s, r.ID)
}
