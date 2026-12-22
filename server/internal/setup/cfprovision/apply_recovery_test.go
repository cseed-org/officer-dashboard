package cfprovision

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/setup/cffake"
	"officerdashboard/internal/setup/plan"
)

// damagePolicy changes the stored site policy beyond what setup's PUT asked for.
func damagePolicy(r *rig) func() {
	return func() {
		res, _ := r.acct.Route(acctPolicies)
		raw, _ := json.Marshal(res.Result)
		var list []any
		_ = json.Unmarshal(raw, &list)
		for _, p := range list {
			if m := p.(map[string]any); m["id"] == "pol-site" {
				delete(m, "connection_rules")
				m["session_duration"] = "1h"
			}
		}
		r.acct.Set(acctPolicies, cffake.Response{Result: list})
	}
}

// requireBlockedByRecord fails unless the next run stops, unwritten, on one restore record
// that holds want.
func requireBlockedByRecord(t *testing.T, r *rig, want string) {
	t.Helper()
	files, _ := pendingRestores(r.opt.StateDir)
	if len(files) != 1 {
		t.Fatalf("restore records: %v", files)
	}
	if raw, _ := os.ReadFile(files[0]); !strings.Contains(string(raw), want) {
		t.Errorf("the record lacks the old value %s:\n%s", want, raw)
	}
	n := len(r.acct.Writes())
	_, err := r.apply(context.Background())
	var blocked *BlockedError
	if !errors.As(err, &blocked) || !strings.Contains(err.Error(), files[0]) || len(r.acct.Writes()) != n {
		t.Fatalf("second run: err = %v, %d new writes", err, len(r.acct.Writes())-n)
	}
}

func TestUncheckedPolicyWriteKeepsTheOldValues(t *testing.T) {
	put := acctPolicies + "/pol-site"
	t.Run("the PUT has no clear answer", func(t *testing.T) {
		r := existingRig(t, cffake.BeforeSignIn())
		r.acct.Inject(cffake.Injection{Method: http.MethodPut, Path: put, Status: 504, Apply: true, After: damagePolicy(r)})
		_, err := r.apply(context.Background())
		var ue *UncertainError
		if !errors.As(err, &ue) || !strings.Contains(err.Error(), r.opt.StateDir) {
			t.Fatalf("err = %v", err)
		}
		requireBlockedByRecord(t, r, "connection_rules")
	})
	t.Run("the read-back fails", func(t *testing.T) {
		r := existingRig(t, cffake.BeforeSignIn())
		r.acct.Inject(cffake.Injection{Method: http.MethodPut, Path: put, After: func() {
			damagePolicy(r)()
			r.acct.Inject(cffake.Injection{Method: http.MethodGet, Path: acctPolicies, Status: 503})
		}})
		_, err := r.apply(context.Background())
		if err == nil || !strings.Contains(err.Error(), "reading it back failed") || !strings.Contains(err.Error(), r.opt.StateDir) {
			t.Fatalf("err = %v", err)
		}
		requireBlockedByRecord(t, r, "connection_rules")
	})
}

func TestUncheckedWriteThatDidNoDamageDoesNotBlock(t *testing.T) {
	put := acctPolicies + "/pol-site"
	for name, in := range map[string]cffake.Injection{
		"not applied":     {Status: 504},
		"applied cleanly": {Status: 504, Apply: true},
		"refused":         {Status: 400, Code: 12130, Message: "invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			r := existingRig(t, cffake.BeforeSignIn())
			in.Method, in.Path = http.MethodPut, put
			r.acct.Inject(in)
			if _, err := r.apply(context.Background()); err == nil {
				t.Fatal("run 1 did not stop")
			}
			if files, _ := pendingRestores(r.opt.StateDir); (len(files) == 0) != (in.Status == 400) {
				t.Errorf("records after run 1: %v", files)
			}
			if _, err := r.apply(context.Background()); err != nil {
				t.Fatalf("run 2: %v", err)
			}
			if files, _ := pendingRestores(r.opt.StateDir); len(files) != 0 {
				t.Errorf("records after run 2: %v", files)
			}
			requireAllOK(t, r.preview(), "worker.version")
		})
	}
}

func TestNothingIsSentWhenTheOldValuesCannotBeSaved(t *testing.T) {
	r := existingRig(t, cffake.BeforeSignIn())
	r.opt.StateDir += "/missing"
	_, err := r.apply(context.Background())
	if err == nil || !strings.Contains(err.Error(), "nothing was sent") || writeIndex(r.acct.Writes(), http.MethodPut, "/pol-site") >= 0 {
		t.Fatalf("err = %v, writes %v", err, writesOf(r))
	}
}

// The tunnel's configuration is replaced whole, so its old routes are kept the same way.
func TestRouteDamageIsRecordedAndBlocksReruns(t *testing.T) {
	path := acctPath + "/cfd_tunnel/" + cffake.TunnelID + "/configurations"
	dropWiki := func(cfg map[string]any) { cfg["ingress"] = cfg["ingress"].([]any)[1:] }
	for name, in := range map[string]cffake.Injection{
		"read back":         {},
		"no clear answer":   {Status: 504, Apply: true},
		"other key dropped": {},
	} {
		t.Run(name, func(t *testing.T) {
			routes := cffake.Fresh()
			usedTunnel(routes, map[string]any{"warp-routing": map[string]any{"enabled": true}})
			r := newRig(t, routes)
			in.Method, in.Path, in.After = http.MethodPut, path, setConfig(r, dropWiki)
			want := "wiki.example.org"
			if name == "other key dropped" {
				in.After = setConfig(r, func(cfg map[string]any) { delete(cfg, "warp-routing") })
				want = "warp-routing"
			}
			r.acct.Inject(in)
			_, err := r.apply(context.Background())
			if err == nil || in.Status == 0 && !strings.Contains(err.Error(), want) {
				t.Fatalf("the error does not show the old value %s: %v", want, err)
			}
			requireBlockedByRecord(t, r, want)
			if writeIndex(r.acct.Writes(), http.MethodPost, "/dns_records") >= 0 {
				t.Error("published DNS over a damaged tunnel")
			}
		})
	}
}

func TestUncheckedRouteWriteThatDidNoDamageDoesNotBlock(t *testing.T) {
	for _, applied := range []bool{false, true} {
		routes := cffake.Fresh()
		usedTunnel(routes, nil)
		r := newRig(t, routes)
		r.acct.Inject(cffake.Injection{Method: http.MethodPut, Path: acctPath + "/cfd_tunnel/" + cffake.TunnelID + "/configurations", Status: 504, Apply: applied})
		if _, err := r.apply(context.Background()); err == nil {
			t.Fatal("run 1 did not stop")
		}
		if _, err := r.apply(context.Background()); err != nil {
			t.Fatalf("applied %v: run 2: %v", applied, err)
		}
		if files, _ := pendingRestores(r.opt.StateDir); len(files) != 0 {
			t.Errorf("applied %v: records left: %v", applied, files)
		}
		requireAllOK(t, r.preview())
	}
}

// staleRead makes the read-back after the PUT to put answer as path does now.
func staleRead(t *testing.T, r *rig, put, path string) {
	t.Helper()
	res, _ := r.acct.Route(path)
	raw, _ := json.Marshal(res.Result)
	var old any
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	r.acct.Inject(cffake.Injection{Method: http.MethodPut, Path: put, After: func() {
		r.acct.Inject(cffake.Injection{Method: http.MethodGet, Path: path, Result: old})
	}})
}

// requireStaleReadClears fails unless run 1 stops on the read-back and names its record,
// and run 2 finds nothing wrong, removes it and finishes.
func requireStaleReadClears(t *testing.T, r *rig) {
	t.Helper()
	_, err := r.apply(context.Background())
	var ve *VerifyError
	files, _ := pendingRestores(r.opt.StateDir)
	if !errors.As(err, &ve) || len(files) != 1 || !strings.Contains(err.Error(), files[0]) {
		t.Fatalf("run 1: err = %v, records %v", err, files)
	}
	if _, err := r.apply(context.Background()); err != nil {
		t.Fatalf("run 2: %v", err)
	}
	if files, _ := pendingRestores(r.opt.StateDir); len(files) != 0 {
		t.Errorf("records left: %v", files)
	}
}

func TestStaleRouteReadBackClearsItself(t *testing.T) {
	routes := cffake.Fresh()
	usedTunnel(routes, nil)
	r := newRig(t, routes)
	path := acctPath + "/cfd_tunnel/" + cffake.TunnelID + "/configurations"
	staleRead(t, r, path, path)
	requireStaleReadClears(t, r)
	requireAllOK(t, r.preview())
}

func TestStalePolicyReadBackClearsItself(t *testing.T) {
	r := existingRig(t, cffake.BeforeSignIn())
	staleRead(t, r, acctPolicies+"/pol-site", acctPolicies)
	requireStaleReadClears(t, r)
}

// A read-back that still shows the old setting keeps the record for the next run.
func TestStaleSettingReadBackClearsItself(t *testing.T) {
	for path, allow := range map[string]func(*Options){
		acctPath + "/access/organizations": func(o *Options) { o.AllowOrgSessionWrite = true },
		zonePath + "/bot_management":       func(o *Options) { o.AllowBotFightModeOff = true },
	} {
		t.Run(path, func(t *testing.T) {
			routes := cffake.Fresh()
			if strings.HasSuffix(path, "bot_management") {
				routes = cffake.Live()
			}
			r := newRig(t, routes)
			allow(&r.opt)
			staleRead(t, r, path, path)
			requireStaleReadClears(t, r)
		})
	}
}

func ingressHosts(t *testing.T, r *rig) []string {
	t.Helper()
	res, _ := r.acct.Route(acctPath + "/cfd_tunnel/" + cffake.TunnelID + "/configurations")
	raw, _ := json.Marshal(res.Result)
	var got struct {
		Config struct {
			Ingress []struct{ Hostname string }
		}
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	var hosts []string
	for _, in := range got.Config.Ingress {
		hosts = append(hosts, in.Hostname)
	}
	return hosts
}

// cloudflared takes the first rule that matches, so the dashboard's goes before a wildcard.
func TestRouteGoesBeforeAWildcardThatCoversTheHost(t *testing.T) {
	routes := cffake.Fresh()
	usedTunnel(routes, map[string]any{"ingress": []any{
		map[string]any{"hostname": "wiki.example.org", "service": "http://wiki:80"},
		map[string]any{"hostname": "*.other.org", "service": "http://other:80"},
		map[string]any{"hostname": "*.example.org", "path": "/api", "service": "http://api:80"},
		map[string]any{"hostname": "*.example.org", "service": "http://wiki:80"},
		map[string]any{"service": "http_status:404"}}})
	r := newRig(t, routes)
	if _, err := r.apply(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, r.out.String())
	}
	if got, want := ingressHosts(t, r), []string{"wiki.example.org", "*.other.org", cffake.Host, "*.example.org", "*.example.org", ""}; !slices.Equal(got, want) {
		t.Errorf("ingress %q, want %q", got, want)
	}
	requireAllOK(t, r.preview())
}

// With no Access applications yet, a route behind a wildcard is fixed as its advice says.
func TestARouteBehindAWildcardIsFixedByItsAdvice(t *testing.T) {
	routes := cffake.Fresh()
	usedTunnel(routes, map[string]any{"ingress": []any{
		map[string]any{"hostname": "*.example.org", "service": "http://wiki:80"},
		map[string]any{"hostname": cffake.Host, "service": "http://dashboard:8090"},
		map[string]any{"service": "http_status:404"}}})
	r := newRig(t, routes)
	route := byID(r.preview())["tunnel.route"]
	advice := strings.Join(route.Detail, " ")
	if route.Kind != plan.Drift || !strings.Contains(advice, "delete the route of "+cffake.Host) || strings.Contains(advice, "apply` first") {
		t.Fatalf("route: %s %v", route.Kind, route.Detail)
	}
	if _, err := r.apply(context.Background()); err == nil {
		t.Fatal("applied over a route that goes nowhere")
	}
	setConfig(r, func(cfg map[string]any) {
		in := cfg["ingress"].([]any)
		cfg["ingress"] = []any{in[0], in[2]}
	})()
	if _, err := r.apply(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, r.out.String())
	}
	if got, want := ingressHosts(t, r), []string{cffake.Host, "*.example.org", ""}; !slices.Equal(got, want) {
		t.Errorf("ingress %q, want %q", got, want)
	}
}

// A group list that stops answering mid-run must not turn into an empty group ID.
func TestAStepWaitsForReadableNeeds(t *testing.T) {
	r := newRig(t, cffake.Fresh())
	r.acct.OnWrite(func(req cffake.Request) {
		if strings.HasSuffix(req.Path, "/access/service_tokens") && strings.Contains(req.Body, "backups") {
			r.acct.Inject(cffake.Injection{Method: http.MethodGet, Path: acctGroups, Status: 503})
		}
	})
	_, err := r.apply(context.Background())
	if err == nil || !strings.Contains(err.Error(), `Access group "Officers"`) || !strings.Contains(err.Error(), "run setup again") {
		t.Fatalf("err = %v", err)
	}
	if i := writeIndex(r.acct.Writes(), http.MethodPost, "/access/policies"); i >= 0 {
		t.Errorf("sent %s", r.acct.Writes()[i].Body)
	}
	if _, err := r.apply(context.Background()); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	requireAllOK(t, r.preview())
}

// The token is fetched by the ID of the latest reading, so that reading must have the tunnel.
func TestTheTunnelTokenWaitsForAReadableTunnel(t *testing.T) {
	routes := cffake.Fresh()
	usedTunnel(routes, nil)
	r := newRig(t, routes)
	r.acct.OnWrite(func(cffake.Request) {
		r.acct.Inject(cffake.Injection{Method: http.MethodGet, Path: acctPath + "/cfd_tunnel", Status: 503})
	})
	_, err := r.apply(context.Background())
	if err == nil || !strings.Contains(err.Error(), "fetch the token of tunnel") || !strings.Contains(err.Error(), "not started") {
		t.Fatalf("err = %v", err)
	}
	for _, q := range r.acct.Requests() {
		if strings.Contains(q.Path, "/cfd_tunnel//") {
			t.Errorf("requested %s", q.Path)
		}
	}
}

func TestRateLimitStepGoesAwayOnceTheSkipRuleCoversThem(t *testing.T) {
	r := newRig(t, cffake.Live())
	if _, err := r.apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	entry := zonePath + "/rulesets/phases/http_request_firewall_custom/entrypoint"
	res, _ := r.acct.Route(entry)
	raw, _ := json.Marshal(res.Result)
	var rs map[string]any
	_ = json.Unmarshal(raw, &rs)
	for _, rule := range rs["rules"].([]any) {
		if m := rule.(map[string]any); m["action"] == "skip" {
			m["action_parameters"].(map[string]any)["phases"] = []any{"http_ratelimit"}
		}
	}
	r.acct.Set(entry, cffake.Response{Result: rs})
	r.out.Reset()
	if _, err := r.apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.out.String(), "rate limiting rules") {
		t.Errorf("still asks for what is done:\n%s", r.out.String())
	}
}

func TestAMissingZoneIsTheOnlyBlocker(t *testing.T) {
	routes := cffake.Fresh()
	routes["/zones"] = cffake.Response{Result: []any{}}
	r := newRig(t, routes)
	_, err := r.apply(context.Background())
	var blocked *BlockedError
	if !errors.As(err, &blocked) || len(blocked.Reasons) != 1 || !strings.Contains(blocked.Reasons[0], "no zone in this account") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(r.out.String(), "rate limiting") {
		t.Errorf("output:\n%s", r.out.String())
	}
	for _, q := range r.acct.Requests() {
		if strings.Contains(q.Path, "//") {
			t.Errorf("requested %s", q.Path)
		}
	}
}

func TestACreatedButUnconfirmedResourceIsReported(t *testing.T) {
	r := newRig(t, cffake.Fresh())
	r.acct.OnWrite(func(req cffake.Request) {
		if req.Path == acctPath+"/cfd_tunnel" {
			r.acct.Inject(cffake.Injection{Method: http.MethodGet, Path: acctPath + "/cfd_tunnel", Status: 400})
		}
	})
	out, err := r.apply(context.Background())
	res, _ := r.acct.Route(acctPath + "/cfd_tunnel")
	tunnels := res.Result.([]any)
	id := tunnels[len(tunnels)-1].(map[string]any)["id"].(string)
	if err == nil || !strings.Contains(err.Error(), id) {
		t.Errorf("the error does not name tunnel %s: %v", id, err)
	}
	if out.Unconfirmed == nil || out.Unconfirmed.ID != id || !strings.Contains(out.Unconfirmed.Step, "create tunnel") {
		t.Errorf("unconfirmed = %+v", out.Unconfirmed)
	}
	// A policy that was there before is not reported as created.
	r = existingRig(t, cffake.BeforeSignIn())
	r.acct.Inject(cffake.Injection{Method: http.MethodPut, Path: acctPolicies + "/pol-site", Status: 400})
	if out, err := r.apply(context.Background()); err == nil || out.Unconfirmed != nil {
		t.Errorf("err = %v, unconfirmed = %+v", err, out.Unconfirmed)
	}
}

func TestAPolicyMadeForAFailedApplicationIsReported(t *testing.T) {
	r := newRig(t, cffake.Fresh())
	r.acct.Inject(cffake.Injection{Method: http.MethodPost, Path: acctPath + "/access/apps", Status: 400, Code: 12130, Message: "invalid"})
	out, err := r.apply(context.Background())
	res, _ := r.acct.Route(acctPolicies)
	list := res.Result.([]any)
	if err == nil || len(list) == 0 || out.Unconfirmed == nil || out.Unconfirmed.ID != list[len(list)-1].(map[string]any)["id"] || !strings.Contains(out.Unconfirmed.Step, "policy") {
		t.Errorf("err = %v, unconfirmed = %+v", err, out.Unconfirmed)
	}
}

func TestUploadErrorNeverEchoesTheBearer(t *testing.T) {
	r := newRig(t, cffake.Fresh())
	r.acct.Inject(cffake.Injection{Method: http.MethodPut, Path: acctPath + "/workers/scripts/" + r.d.Worker.Script,
		Status: 400, Code: 10021, Message: strings.Repeat("x", 280) + testBearer})
	_, err := r.apply(context.Background())
	var rej *RejectedError
	if !errors.As(err, &rej) || !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "10021") || !strings.Contains(err.Error(), "message withheld") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(errText(err)+r.out.String(), testBearer[:8]) {
		t.Error("part of the bearer was printed")
	}
}

func TestATokenVerifyServerErrorIsOneUnknowableLine(t *testing.T) {
	r := newRig(t, cffake.Fresh())
	r.acct.Inject(cffake.Injection{Method: http.MethodGet, Path: acctPath + "/tokens/verify", Status: 502})
	m := byID(r.preview())
	if m["token"].Kind != plan.Unknowable || m["access.idp"].Kind != plan.Create {
		t.Errorf("token %s %v, idp %s", m["token"].Kind, m["token"].Detail, m["access.idp"].Kind)
	}
}
