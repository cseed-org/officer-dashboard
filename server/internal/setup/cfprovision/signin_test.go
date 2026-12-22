package cfprovision

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"officerdashboard/internal/setup/cffake"
	"officerdashboard/internal/setup/plan"
)

const (
	acctPolicies = "/accounts/" + cffake.AccountID + "/access/policies"
	acctApps     = "/accounts/" + cffake.AccountID + "/access/apps"
	acctGroups   = "/accounts/" + cffake.AccountID + "/access/groups"
)

// existingRig is a finished install from before setup managed the sign-in group: nothing
// is missing but that group and its place in the site's allow policy. The host holds every
// secret, as it does on a running install.
func existingRig(t *testing.T, routes map[string]cffake.Response) *rig {
	t.Helper()
	r := newRig(t, routes)
	r.opt.GroupEmails = nil // an existing install is re-run without any --officers-email
	for _, s := range []Secret{{Name: SecretTunnelToken, ResourceID: cffake.TunnelID, Value: "kept"},
		{Name: SecretServicesToken, ResourceID: "st-services", ClientID: "id", Value: "kept"},
		{Name: SecretBackupsToken, ResourceID: "st-backups", ClientID: "id", Value: "kept"}} {
		if err := r.sink.Store(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func writesOf(r *rig) []string {
	var out []string
	for _, w := range r.acct.Writes() {
		out = append(out, w.Method+" "+w.Path)
	}
	return out
}

func storedPolicy(t *testing.T, r *rig, listPath, id string) map[string]any {
	t.Helper()
	res, _ := r.acct.Route(listPath)
	list, _ := res.Result.([]any)
	for _, p := range list {
		if m, ok := p.(map[string]any); ok && m["id"] == id {
			return m
		}
	}
	t.Fatalf("no policy %s in %s", id, listPath)
	return nil
}

func groupIDs(t *testing.T, include any) []string {
	t.Helper()
	raw, _ := json.Marshal(include)
	var rules []map[string]struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &rules); err != nil {
		t.Fatalf("include %s: %v", raw, err)
	}
	var ids []string
	for _, r := range rules {
		if len(r) != 1 {
			t.Fatalf("include rule %v is not one selector", r)
		}
		ids = append(ids, r["group"].ID)
	}
	return ids
}

// An existing install gains exactly the two new pieces, and a second run sends nothing.
func TestExistingInstallGainsOnlyTheSignInGroup(t *testing.T) {
	r := existingRig(t, cffake.BeforeSignIn())
	before := storedPolicy(t, r, acctPolicies, "pol-site")
	out, err := r.apply(context.Background())
	if err != nil {
		t.Fatalf("%v\n%s", err, r.out.String())
	}
	want := []string{"POST " + acctGroups, "PUT " + acctPolicies + "/pol-site"}
	if got := writesOf(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("writes = %v, want %v\n%s", got, want, r.out.String())
	}
	gid := out.Done[0].ID
	if len(out.Done) != 2 || gid == "" || out.Done[1].ID != gid {
		t.Fatalf("done = %+v", out.Done)
	}
	// The group holds only the placeholder, a plain email rule at a domain that cannot get mail.
	var group struct {
		Name    string `json:"name"`
		Include []struct {
			Email struct {
				Email string `json:"email"`
			} `json:"email"`
		} `json:"include"`
	}
	if err := json.Unmarshal([]byte(r.acct.Writes()[0].Body), &group); err != nil {
		t.Fatal(err)
	}
	if group.Name != plan.SignInGroupName || len(group.Include) != 1 || group.Include[0].Email.Email != plan.SignInPlaceholderEmail {
		t.Errorf("group body = %s", r.acct.Writes()[0].Body)
	}
	// The PUT sends every writable field back as it was read and only appends the group.
	var body map[string]any
	if err := json.Unmarshal([]byte(r.acct.Writes()[1].Body), &body); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"name", "decision", "exclude", "require", "connection_rules"} {
		if !reflect.DeepEqual(body[k], before[k]) && !jsonEqual(body[k], before[k]) {
			t.Errorf("%s was sent as %v, read as %v", k, body[k], before[k])
		}
	}
	for _, k := range []string{"id", "uid", "app_count", "reusable", "created_at", "updated_at"} {
		if _, sent := body[k]; sent {
			t.Errorf("sent the read-only field %s", k)
		}
	}
	if got := groupIDs(t, body["include"]); !reflect.DeepEqual(got, []string{"g-officers", "g-launchpad", gid}) {
		t.Errorf("include sent = %v", got)
	}
	after := storedPolicy(t, r, acctPolicies, "pol-site")
	if got := groupIDs(t, after["include"]); !reflect.DeepEqual(got, []string{"g-officers", "g-launchpad", gid}) || after["name"] != "Officers and Launchpad" || after["decision"] != "allow" {
		t.Errorf("policy after = %v", after)
	}
	fin := byID(out.Final)
	for _, id := range []string{"access.group.signin", plan.SignInPolicyID, "access.app.site"} {
		if fin[id].Kind != plan.OK {
			t.Errorf("%s after the run: %s %v", id, fin[id].Kind, fin[id].Detail)
		}
	}
	// The by-hand fixture's Worker carries no revision label: that line was unknowable before.
	requireAllOK(t, r.preview(), "worker.version")

	// Idempotent: the second run has no steps and sends no write.
	n := len(r.acct.Writes())
	r.out.Reset()
	out, err = r.apply(context.Background())
	if err != nil || len(out.Done) != 0 || len(r.acct.Writes()) != n || !strings.Contains(r.out.String(), "Nothing to create.") {
		t.Fatalf("second run: err=%v done=%v writes=%v\n%s", err, out.Done, writesOf(r)[n:], r.out.String())
	}
}

// A new install gets the group in the policy when setup creates the policy: no PUT at all.
func TestFreshInstallCreatesThePolicyWithTheSignInGroup(t *testing.T) {
	r := newRig(t, cffake.Fresh())
	out, err := r.apply(context.Background())
	if err != nil {
		t.Fatalf("%v\n%s", err, r.out.String())
	}
	for _, w := range r.acct.Writes() {
		if w.Method == http.MethodPut && strings.Contains(w.Path, "/access/policies") {
			t.Errorf("a new install edited a policy: %s %s", w.Method, w.Path)
		}
	}
	fin := byID(out.Final)
	gid := fin["access.group.signin"].ExistingID
	if gid == "" || fin[plan.SignInPolicyID].Kind != plan.OK || fin[plan.SignInPolicyID].ExistingID != gid {
		t.Fatalf("group %+v, include %+v", fin["access.group.signin"], fin[plan.SignInPolicyID])
	}
	e := NewEngine("test-token", r.d, r.sink, &r.out, r.opt, WithAPIBase(r.acct.URL), WithReadRetry())
	if _, err := e.Preview(context.Background()); err != nil {
		t.Fatal(err)
	}
	ids := e.AccessIDs()
	if ids.SignInGroupID != gid || ids.TeamDomain != "club.cloudflareaccess.com" || ids.SiteAUD == "" || ids.ServicesAUD == "" || ids.SiteAUD == ids.ServicesAUD || ids.AccountID != cffake.AccountID {
		t.Errorf("AccessIDs = %+v", ids)
	}
}

// A reusable policy other applications use too is never edited: the group would be let
// into those applications as well. The group is still created, and the step is manual.
func TestSharedPolicyIsLeftToTheAdmin(t *testing.T) {
	routes := cffake.BeforeSignIn()
	list := routes[acctPolicies].Result.([]any)
	for _, p := range list {
		if m := p.(map[string]any); m["id"] == "pol-site" {
			m["app_count"] = 2
		}
	}
	r := existingRig(t, routes)
	out, err := r.apply(context.Background())
	if err != nil {
		t.Fatalf("%v\n%s", err, r.out.String())
	}
	if got := writesOf(r); !reflect.DeepEqual(got, []string{"POST " + acctGroups}) {
		t.Fatalf("writes = %v", got)
	}
	text := r.out.String()
	for _, want := range []string{"manual: the allow policy \"Officers and Launchpad\"", "2 applications use it", "Setup leaves it", "add a second Allow policy"} {
		if !strings.Contains(text, want) {
			t.Errorf("the plan does not say %q:\n%s", want, text)
		}
	}
	if a := byID(out.Final)[plan.SignInPolicyID]; a.Kind != plan.Create {
		t.Errorf("include line after the run: %s", a.Kind)
	}
}

// A policy that belongs to the application alone (not reusable) is updated on the
// application's own policy path.
func TestApplicationOwnedPolicyGainsTheGroup(t *testing.T) {
	routes := cffake.BeforeSignIn()
	appPolicies := acctApps + "/app-site/policies"
	var kept []any
	for _, p := range routes[acctPolicies].Result.([]any) {
		m := p.(map[string]any)
		if m["id"] != "pol-site" {
			kept = append(kept, p)
			continue
		}
		own := map[string]any{}
		for k, v := range m {
			own[k] = v
		}
		delete(own, "app_count")
		own["reusable"], own["precedence"] = false, 1
		routes[appPolicies] = cffake.Response{Result: []any{own}}
	}
	routes[acctPolicies] = cffake.Response{Result: kept}
	for _, a := range routes[acctApps].Result.([]any) {
		if m := a.(map[string]any); m["id"] == "app-site" {
			m["policies"].([]any)[0].(map[string]any)["reusable"] = false
		}
	}
	r := existingRig(t, routes)
	out, err := r.apply(context.Background())
	if err != nil {
		t.Fatalf("%v\n%s", err, r.out.String())
	}
	if got := writesOf(r); !reflect.DeepEqual(got, []string{"POST " + acctGroups, "PUT " + appPolicies + "/pol-site"}) {
		t.Fatalf("writes = %v", got)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(r.acct.Writes()[1].Body), &body)
	if body["precedence"] != float64(1) {
		t.Errorf("the application's own policy must keep its precedence: %v", body["precedence"])
	}
	if a := byID(out.Final)[plan.SignInPolicyID]; a.Kind != plan.OK {
		t.Errorf("include line: %s %v", a.Kind, a.Detail)
	}
}

// Anything but the include changing with the write is saved with its old value and stops
// every later run.
func TestPolicyWriteThatChangesAnythingElseLeavesARestoreRecord(t *testing.T) {
	for name, damage := range map[string]func(map[string]any){
		"another field changed": func(p map[string]any) { p["decision"] = "bypass" },
		"a field went missing":  func(p map[string]any) { delete(p, "connection_rules") },
		"an include was lost": func(p map[string]any) {
			inc := p["include"].([]any)
			p["include"] = inc[1:]
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := existingRig(t, cffake.BeforeSignIn())
			r.acct.Inject(cffake.Injection{Method: http.MethodPut, Path: acctPolicies + "/pol-site", After: func() {
				res, _ := r.acct.Route(acctPolicies)
				var next []any
				for _, p := range res.Result.([]any) {
					m := p.(map[string]any)
					if m["id"] == "pol-site" {
						c := map[string]any{}
						for k, v := range m {
							c[k] = v
						}
						damage(c)
						p = c
					}
					next = append(next, p)
				}
				r.acct.Set(acctPolicies, cffake.Response{Result: next})
			}})
			_, err := r.apply(context.Background())
			var ve *VerifyError
			if !errors.As(err, &ve) {
				t.Fatalf("err = %v\n%s", err, r.out.String())
			}
			files, _ := filepath.Glob(filepath.Join(r.opt.StateDir, "cloudflare-restore-access-policy-*.json"))
			if len(files) != 1 {
				t.Fatalf("restore records: %v (%v)", files, err)
			}
			raw, _ := os.ReadFile(files[0])
			var rec struct {
				Path    string                     `json:"path"`
				Changed map[string]json.RawMessage `json:"changed"`
				Before  map[string]json.RawMessage `json:"before"`
			}
			if json.Unmarshal(raw, &rec) != nil || rec.Path != acctPolicies+"/pol-site" || len(rec.Changed) != 1 || len(rec.Before["include"]) == 0 {
				t.Errorf("record = %s", raw)
			}
			// The next run refuses to start while the record is there.
			n := len(r.acct.Writes())
			_, err = r.apply(context.Background())
			var blocked *BlockedError
			if !errors.As(err, &blocked) || !strings.Contains(err.Error(), "cloudflare-restore-access-policy-") || len(r.acct.Writes()) != n {
				t.Fatalf("second run: %v", err)
			}
		})
	}
}

// A policy edited between the plan and the step is not written to.
func TestPolicyChangedAfterThePlanIsNotWritten(t *testing.T) {
	r := existingRig(t, cffake.BeforeSignIn())
	r.acct.OnWrite(func(req cffake.Request) {
		if req.Method != http.MethodPost || req.Path != acctGroups {
			return
		}
		// Someone adds another group to the policy while setup runs.
		extra := map[string]any{"group": map[string]any{"id": "g-x"}}
		for _, path := range []string{acctPolicies, acctApps} {
			res, _ := r.acct.Route(path)
			raw, _ := json.Marshal(res.Result)
			var list []any
			_ = json.Unmarshal(raw, &list)
			for _, item := range list {
				m := item.(map[string]any)
				if m["id"] == "pol-site" {
					m["include"] = append(m["include"].([]any), extra)
				}
				if pols, ok := m["policies"].([]any); ok && m["id"] == "app-site" {
					p := pols[0].(map[string]any)
					p["include"] = append(p["include"].([]any), extra)
				}
			}
			r.acct.Set(path, cffake.Response{Result: list})
		}
	})
	_, err := r.apply(context.Background())
	var rej *RejectedError
	if !errors.As(err, &rej) || !strings.Contains(err.Error(), "nothing was sent") {
		t.Fatalf("err = %v\n%s", err, r.out.String())
	}
	if got := writesOf(r); !reflect.DeepEqual(got, []string{"POST " + acctGroups}) {
		t.Fatalf("writes = %v", got)
	}
}

func TestPolicyWriteRefusedNamesThePermission(t *testing.T) {
	r := existingRig(t, cffake.BeforeSignIn())
	r.acct.Inject(cffake.Injection{Method: http.MethodPut, Path: acctPolicies + "/pol-site", Status: http.StatusForbidden, Code: 10000, Message: "Authentication error"})
	_, err := r.apply(context.Background())
	var pe *PermissionError
	if !errors.As(err, &pe) || pe.Permission != "Access: Policies Edit" {
		t.Fatalf("err = %v", err)
	}
	if got := groupIDs(t, storedPolicy(t, r, acctPolicies, "pol-site")["include"]); !reflect.DeepEqual(got, []string{"g-officers", "g-launchpad"}) {
		t.Errorf("the refused write changed the policy: %v", got)
	}
}

// The sign-in group needs no --officers-email: setup gives it the placeholder itself, and
// the other groups' rule (an email is required to create them) is unchanged.
func TestSignInGroupNeedsNoEmails(t *testing.T) {
	p := PlanApply(desired(t, ""), plan.Observed{}, []plan.Action{
		{ID: "zone", Kind: plan.OK}, {ID: "token", Kind: plan.OK}, {ID: "zero_trust", Kind: plan.OK},
		{ID: "access.group.officers", Kind: plan.Create}, {ID: "access.group.launchpad", Kind: plan.OK}, {ID: "access.group.signin", Kind: plan.Create},
	}, Options{StateDir: t.TempDir()}, Facts{})
	var kinds []string
	for _, s := range p.Steps {
		kinds = append(kinds, string(s.Kind)+":"+s.Key)
	}
	sort.Strings(kinds)
	if !reflect.DeepEqual(kinds, []string{"group:officers", "group:signin"}) {
		t.Fatalf("steps = %v", kinds)
	}
	text := strings.Join(p.Blockers, "\n")
	if !strings.Contains(text, "--officers-email") || strings.Contains(text, plan.SignInGroupName) {
		t.Errorf("blockers:\n%s", text)
	}
}

// The update bodies carry only fields the reference lists for each endpoint.
func TestPolicyWritableFieldsFollowTheReference(t *testing.T) {
	for _, required := range []string{"name", "decision", "include"} {
		if !slices.Contains(policyWritable, required) || !slices.Contains(appPolicyWritable, required) {
			t.Errorf("%s is required by both updates", required)
		}
	}
	if slices.Contains(policyWritable, "precedence") || !slices.Contains(appPolicyWritable, "precedence") {
		t.Error("precedence belongs to an application's own policy only")
	}
	for _, readOnly := range []string{"id", "uid", "app_count", "reusable", "created_at", "updated_at"} {
		if slices.Contains(appPolicyWritable, readOnly) {
			t.Errorf("%s is read-only", readOnly)
		}
	}
}

// Review of #151, finding 5: Cloudflare offers no conditional update for Access policies
// (no ETag or If-Match on either PUT endpoint, checked 2026-12-01), so setup reads the
// policy again just before it writes and refuses on any difference. A restriction someone
// adds between setup's first read and that check is never overwritten.
func TestPolicyRestrictionAddedBeforeTheWriteIsNotOverwritten(t *testing.T) {
	r := existingRig(t, cffake.BeforeSignIn())
	armed, reads := false, 0
	r.acct.OnWrite(func(req cffake.Request) {
		if req.Method == http.MethodPost && req.Path == acctGroups {
			armed = true
		}
	})
	r.acct.OnRead(func(req cffake.Request) {
		if !armed || (req.Path != acctPolicies && req.Path != acctApps) {
			return
		}
		reads++
		// Read 1 finds the application, read 2 is the policy setup builds its write from;
		// the change lands before the next read.
		if reads != 3 {
			return
		}
		// An administrator adds a require rule in the Cloudflare dashboard.
		rule := map[string]any{"email_domain": map[string]any{"domain": "example.org"}}
		for _, path := range []string{acctPolicies, acctApps} {
			res, _ := r.acct.Route(path)
			raw, _ := json.Marshal(res.Result)
			var list []any
			_ = json.Unmarshal(raw, &list)
			for _, item := range list {
				m := item.(map[string]any)
				if m["id"] == "pol-site" {
					m["require"] = []any{rule}
				}
				if pols, ok := m["policies"].([]any); ok && m["id"] == "app-site" {
					pols[0].(map[string]any)["require"] = []any{rule}
				}
			}
			r.acct.Set(path, cffake.Response{Result: list})
		}
	})
	_, err := r.apply(context.Background())
	var rej *RejectedError
	if !errors.As(err, &rej) || !strings.Contains(err.Error(), "changed in Cloudflare") {
		t.Fatalf("err = %v\n%s", err, r.out.String())
	}
	for _, w := range writesOf(r) {
		if strings.HasPrefix(w, "PUT ") {
			t.Fatalf("the policy was written over a concurrent change: %v", writesOf(r))
		}
	}
	if got := storedPolicy(t, r, acctPolicies, "pol-site")["require"]; got == nil {
		t.Fatalf("the restriction is gone: %v", storedPolicy(t, r, acctPolicies, "pol-site"))
	}
}
