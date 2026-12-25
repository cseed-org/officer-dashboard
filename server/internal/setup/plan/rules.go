package plan

import (
	"reflect"
	"slices"
	"sort"
)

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
