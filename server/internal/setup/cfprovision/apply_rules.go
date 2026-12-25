package cfprovision

import (
	"context"
	"encoding/json"
	"net/url"

	"officerdashboard/internal/setup/cfapi"
)

// createRule adds one rule to its phase.
//
// Empty phase (404 with code 10003): POST /zones/{zone_id}/rulesets
// {"kind":"zone","name":"default","phase":…,"rules":[rule]}
// https://developers.cloudflare.com/api/resources/rulesets/methods/create/ ("kind":
// "managed" | "custom" | "root" | "zone"); the guide: "If the entry point ruleset does
// not exist … create it using the Create a zone ruleset operation."
// https://developers.cloudflare.com/waf/custom-rules/create-api/
//
// Non-empty phase: POST /zones/{zone_id}/rulesets/{ruleset_id}/rules
// https://developers.cloudflare.com/api/resources/rulesets/subresources/rules/methods/create/
// ("Adds a new rule to an account or zone ruleset. The rule will be added to the end of
// the existing list of rules in the ruleset by default."; position {"index": n}, "where
// index 1 is the first rule"). Existing rules are never sent, so they are kept.
//
// Rule fields: description, expression, action, action_parameters, enabled (rulesets
// create page); the skip rule's "logging": {"enabled": true} and products from
// https://developers.cloudflare.com/waf/custom-rules/skip/options/.
func (e *Engine) createRule(ctx context.Context, s Step) (string, error) {
	spec := e.rule(s.Key)
	r := e.o.Rules[spec.Key]
	rule := map[string]any{"description": spec.Description, "expression": spec.Expression, "action": spec.Action,
		"action_parameters": spec.Params, "enabled": true}
	if spec.Action == "skip" {
		rule["logging"] = map[string]any{"enabled": true} // cloudflare.md §6.2: "Keep Log matching requests on."
	}
	perm := map[string]string{"http_request_firewall_custom": "Zone WAF Edit", "http_request_cache_settings": "Cache Rules Edit",
		"http_config_settings": "Config Rules Edit"}[spec.Phase]
	var res struct {
		ID    string `json:"id"`
		Rules []struct {
			ID          string `json:"id"`
			Description string `json:"description"`
		} `json:"rules"`
	}
	switch {
	case r.PhaseEmpty:
		body := map[string]any{"kind": "zone", "name": "default", "phase": spec.Phase, "rules": []any{rule}}
		if err := e.send(ctx, s, "POST", e.zonePath("/rulesets"), "https://developers.cloudflare.com/api/resources/rulesets/methods/create/", perm, body, &res); err != nil {
			return "", err
		}
	case r.RulesetID != "":
		if spec.Position == "first" {
			rule["position"] = map[string]any{"index": 1}
		}
		if err := e.send(ctx, s, "POST", e.zonePath("/rulesets/"+url.PathEscape(r.RulesetID)+"/rules"),
			"https://developers.cloudflare.com/api/resources/rulesets/subresources/rules/methods/create/", perm, rule, &res); err != nil {
			return "", err
		}
	default:
		return "", &RejectedError{Step: s.Title, Method: "POST", Path: e.zonePath("/rulesets"), Cause: "the phase's ruleset state is not known"}
	}
	// The rule create response is not confirmed by the reference; if the rule is not in
	// it, the read-back still finds it by description.
	id := ""
	for _, x := range res.Rules {
		if x.Description == spec.Description {
			id = x.ID
		}
	}
	return id, e.verify(ctx, s, id)
}

// botWritable are the BotFightModeConfiguration request body fields of
// https://developers.cloudflare.com/api/resources/bot_management/methods/update/
// without the two the page calls "A read-only field" (stale_zone_configuration,
// using_latest_model).
var botWritable = []string{"ai_agents", "ai_bots_migration_opt_out", "ai_bots_protection", "ai_search", "ai_training",
	"ai_user", "bot_preference_sync_enabled", "cf_robots_variant", "content_bots_protection", "crawler_protection",
	"enable_js", "fight_mode", "is_robots_txt_managed", "jsd_api_results_enabled"}

// botFightMode: PUT /zones/{zone_id}/bot_management, only with
// Options.AllowBotFightModeOff.
// https://developers.cloudflare.com/api/resources/bot_management/methods/update/
// ("fight_mode: optional boolean" "Whether to enable Bot Fight Mode."). The reference
// does not say whether omitted fields are kept, so the body is a read-modify-write of
// the BotFightModeConfiguration fields the zone has now, with fight_mode false.
func (e *Engine) botFightMode(ctx context.Context, s Step) error {
	path := e.zonePath("/bot_management")
	before, err := e.rawObject(ctx, "Bot Management Read", path)
	if err != nil {
		return err
	}
	body := writable(before, botWritable)
	body["fight_mode"] = json.RawMessage("false")
	return e.readModifyWrite(ctx, s, path, "Bot Management Read", "Bot Management Edit",
		"https://developers.cloudflare.com/api/resources/bot_management/methods/update/", "bot-management", before, body, "fight_mode")
}

// rateLimitRules counts the rules in the zone's http_ratelimit phase:
// GET /zones/{zone_id}/rulesets/phases/http_ratelimit/entrypoint
// https://developers.cloudflare.com/api/resources/rulesets/subresources/phases/methods/get/
// A 404 with code 10003 means the phase has no rules; the live zone had this ruleset.
func (e *Engine) rateLimitRules(ctx context.Context) (int, string) {
	var rs struct {
		Rules []json.RawMessage `json:"rules"`
	}
	err := e.read.Get(ctx, e.zonePath("/rulesets/phases/http_ratelimit/entrypoint"), nil, &rs)
	switch {
	case err == nil:
		return len(rs.Rules), ""
	case cfapi.IsNotFound(err) && cfapi.HasCode(err, codeNoEntrypoint):
		return 0, ""
	}
	return 0, err.Error()
}
