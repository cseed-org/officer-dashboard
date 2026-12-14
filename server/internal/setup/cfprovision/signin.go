package cfprovision

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strings"

	"officerdashboard/internal/setup/cfapi"
	"officerdashboard/internal/setup/plan"
)

// The sign-in group in the site application's allow policy.
//
// This is the one place setup changes an Access policy that already exists, and it only
// ever adds one include rule, {"group":{"id":<the sign-in group>}}, to the allow policy
// the docs describe. It never removes or rewrites an include, never touches require or
// exclude rules, and never edits the application itself. Everything else about "setup
// never edits an Access application" stands.

// policyWritable are the request body fields of the reusable policy update, from
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/policies/methods/update/
// ("PUT /accounts/{account_id}/access/policies/{policy_id}", "Updates a Access reusable
// policy."; decision, include and name are required, the rest optional).
var policyWritable = []string{"name", "decision", "include", "exclude", "require", "approval_groups", "approval_required",
	"connection_rules", "isolation_required", "mfa_config", "purpose_justification_prompt", "purpose_justification_required", "session_duration"}

// appPolicyWritable are the body fields of the update of a policy that belongs to one
// application, which also carries its precedence:
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/applications/subresources/policies/methods/update/
// ("PUT /accounts/{account_id}/access/apps/{app_id}/policies/{policy_id}", "Updates an
// Access policy specific to an application. To update a reusable policy, use the
// /account or zones/{account or zone_id}/policies/{uid} endpoint.").
var appPolicyWritable = append([]string{"precedence"}, policyWritable...)

// signInTarget is the policy the sign-in group is added to, and where it is read and written.
type signInTarget struct {
	pol      plan.Policy
	appName  string
	listPath string // the list the policy is read from, before and after
	path     string // the PUT path
	fields   []string
	ref      string
}

func (e *Engine) signInTarget() (signInTarget, bool) {
	app, pol, ok := plan.SignInPolicy(e.d, e.o)
	if !ok || pol.ID == "" {
		return signInTarget{}, false
	}
	t := signInTarget{pol: pol, appName: app.Name}
	if pol.Reusable {
		t.listPath = e.accountPath("/access/policies")
		t.path = t.listPath + "/" + url.PathEscape(pol.ID)
		t.fields = policyWritable
		t.ref = "https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/policies/methods/update/"
	} else {
		t.listPath = e.accountPath("/access/apps/" + url.PathEscape(app.ID) + "/policies")
		t.path = t.listPath + "/" + url.PathEscape(pol.ID)
		t.fields = appPolicyWritable
		t.ref = "https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/applications/subresources/policies/methods/update/"
	}
	return t, true
}

// rawPolicy reads the target policy exactly as Cloudflare lists it:
// GET /accounts/{account_id}/access/policies (reusable policies, each with app_count)
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/policies/methods/list/
// or GET /accounts/{account_id}/access/apps/{app_id}/policies (an application's own)
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/applications/subresources/policies/methods/list/
func (e *Engine) rawPolicy(ctx context.Context, t signInTarget) (map[string]json.RawMessage, error) {
	all, err := cfapi.ListAll[map[string]json.RawMessage](ctx, e.read, t.listPath, nil)
	if err != nil {
		return nil, e.readErr("Access: Policies Read", "GET", t.listPath, err)
	}
	var hit map[string]json.RawMessage
	n := 0
	for _, p := range all {
		if stringField(p, "id") == t.pol.ID {
			hit = p
			n++
		}
	}
	if n != 1 {
		return nil, fmt.Errorf("reading %s: expected exactly one policy %s, found %d", t.listPath, t.pol.ID, n)
	}
	return hit, nil
}

// includeKeysOf are the include rules of a raw policy as sorted "type:id" keys.
func includeKeysOf(raw json.RawMessage) ([]json.RawMessage, []string, error) {
	var rules []json.RawMessage
	if err := json.Unmarshal(raw, &rules); err != nil {
		return nil, nil, err
	}
	keys := []string{}
	for _, r := range rules {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(r, &m); err != nil {
			return nil, nil, err
		}
		in := parseInclude(m)
		if in.ID == "" {
			keys = append(keys, in.Type)
		} else {
			keys = append(keys, in.Type+":"+in.ID)
		}
	}
	sort.Strings(keys)
	return rules, keys, nil
}

func planIncludeKeys(inc []plan.Include) []string {
	keys := []string{}
	for _, in := range inc {
		if in.ID == "" {
			keys = append(keys, in.Type)
		} else {
			keys = append(keys, in.Type+":"+in.ID)
		}
	}
	sort.Strings(keys)
	return keys
}

// signInShared says why setup will not add the sign-in group to the site's allow policy
// ("" when it will): a reusable policy that other applications use too would let the
// group into those applications as well.
func (e *Engine) signInShared(ctx context.Context) (string, error) {
	t, ok := e.signInTarget()
	if !ok || !t.pol.Reusable {
		return "", nil
	}
	raw, err := e.rawPolicy(ctx, t)
	if err != nil {
		return "", err
	}
	var count *int
	if v, ok := raw["app_count"]; ok {
		_ = json.Unmarshal(v, &count)
	}
	if count != nil && *count == 1 {
		return "", nil
	}
	used := "Cloudflare did not say how many applications use it"
	if count != nil {
		used = fmt.Sprintf("%d applications use it", *count)
	}
	group := e.group(plan.GroupSignIn).Name
	return fmt.Sprintf("the allow policy %q of %q is a reusable policy, and %s, so adding the sign-in group to it would let those people into the other applications too. Setup leaves it. "+
		"In Zero Trust → Access controls → Applications → %q → Policies, add a second Allow policy that includes only the Rule group %q, or edit %q yourself if that is what you want; "+
		"then run setup again (docs/deploy/cloudflare.md step 11)", t.pol.Name, t.appName, used, t.appName, group, t.pol.Name), nil
}

// signInInclude adds the sign-in group to the allow policy by read-modify-write: every
// writable field goes back exactly as it was read, and include gains one rule at its end,
// {"group":{"id":…}} ("GroupRule object { group }: Matches an Access group."). The policy
// is saved to a restore record first, read back and compared field by field; any other
// difference keeps a record, which stops later runs until it is dealt with.
func (e *Engine) signInInclude(ctx context.Context, s Step) error {
	t, ok := e.signInTarget()
	gid := e.o.Groups[plan.GroupSignIn].ID
	if !ok || gid == "" {
		return &RejectedError{Step: s.Title, Method: "PUT", Path: e.accountPath("/access/policies"),
			Cause: "the application's allow policy or the sign-in group is no longer as the plan showed; nothing was sent. Run setup again"}
	}
	before, err := e.rawPolicy(ctx, t)
	if err != nil {
		return err
	}
	if t.pol.Reusable {
		var count *int
		_ = json.Unmarshal(before["app_count"], &count)
		if count == nil || *count != 1 {
			return &RejectedError{Step: s.Title, Method: "PUT", Path: t.path, Cause: "other applications use this reusable policy now; nothing was sent. Run setup again: it says what to do by hand"}
		}
	}
	rules, keys, err := includeKeysOf(before["include"])
	if err != nil || !reflect.DeepEqual(keys, planIncludeKeys(t.pol.Include)) {
		return &RejectedError{Step: s.Title, Method: "PUT", Path: t.path, Cause: "the policy's include rules are not the ones the plan showed; nothing was sent. Run setup again"}
	}
	rule, _ := json.Marshal(map[string]any{"group": map[string]any{"id": gid}})
	wantInclude, _ := json.Marshal(append(rules, rule))
	body := writable(before, t.fields)
	body["include"] = wantInclude
	// Cloudflare's policy PUT has no precondition (no ETag, If-Match or version on either
	// endpoint; API reference read 2026-12-01), so a rule someone adds in the dashboard
	// after the read above would be overwritten by this write and the read-back below would
	// not notice. Read once more just before writing and refuse on any difference. This
	// narrows the window to the time between this read and the PUT; it does not close it.
	again, err := e.rawPolicy(ctx, t)
	if err != nil {
		return err
	}
	if changed, added := changedKeys(before, again); len(changed) > 0 || len(added) > 0 {
		return &RejectedError{Step: s.Title, Method: "PUT", Path: t.path,
			Cause: fmt.Sprintf("the policy changed in Cloudflare while setup was preparing its write (%s); nothing was sent. Check the change, then run setup again", strings.Join(append(changed, added...), ", "))}
	}
	read := func() (map[string]json.RawMessage, error) { return e.rawPolicy(ctx, t) }
	after, err := e.modifyAndCompare(ctx, s, t.path, read, "Access: Policies Edit", t.ref, "access-policy", before, body, "include", "updated_at")
	if err != nil {
		return err
	}
	if !jsonEqual(after["include"], json.RawMessage(wantInclude)) {
		file, ferr := e.saveRestore("access-policy", t.path, before, after, []string{"include"})
		got := []string{"the policy's include rules are not the old ones plus the sign-in group:",
			fmt.Sprintf("  include: was %s, now %s", orMissing(before["include"]), orMissing(after["include"]))}
		if ferr != nil {
			got = append(got, "the restore record could not be saved ("+ferr.Error()+"); copy the old value above")
		} else {
			got = append(got, "old values saved to "+file+"; setup will not run again until you have checked the policy and deleted that file")
		}
		return &VerifyError{Step: s.Title, ResourceID: t.pol.ID, Expected: "the include rules as they were, with the sign-in group added", Got: got}
	}
	return e.verify(ctx, s, "")
}
