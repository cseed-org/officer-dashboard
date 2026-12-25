package cfprovision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"officerdashboard/internal/setup/cfapi"
	"officerdashboard/internal/setup/cfprovision/internal/cfwrite"
	"officerdashboard/internal/setup/plan"
)

// Engine fills the gaps a dry run reports: it runs only the plan's create actions, in an
// order that never publishes the dashboard before its Access applications exist, and it
// reads every write back before the next one, and the whole account again at the end.
//
// The request bodies follow the API reference pages quoted beside each one. The engine
// refuses to start on anything it does not understand, stops at the first surprise, and is
// safe to run again: every run discovers the account first and matches what an earlier,
// interrupted run created.
type Engine struct {
	d     plan.Desired
	read  cfapi.Reader
	write *cfwrite.Client
	sink  SecretSink
	out   *redactor
	opt   Options

	o        plan.Observed // the account as last read
	verified []string      // the plan lines the step before read back; nothing was sent since
	created  map[string]bool
	// tables caches the D1 table listing (a read-only query) per database for one
	// discovery round: Preview and apply each start a new round, and a migration clears it.
	tables  map[string]plan.Tables
	outputs Outputs
}

// Outputs are what an apply run produced. They never hold a secret.
type Outputs struct {
	// UploadedWorker is true once this run's upload created the Worker, carrying the
	// host's bearer as its secret.
	UploadedWorker bool `json:"uploaded_worker,omitempty"`
	// Done lists each completed step and the ID it created or fetched for.
	Done []Done `json:"done"`
	// Unconfirmed is the resource the run created but stopped before reading back as ok.
	Unconfirmed *Done `json:"unconfirmed,omitempty"`
	// Writes lists every write sent, with the API reference page its body follows.
	Writes []Write `json:"writes"`
	// Final is the plan after the run (empty if the run stopped before it).
	Final []plan.Action `json:"final,omitempty"`
}

type Done struct {
	Step string `json:"step"`
	ID   string `json:"id,omitempty"`
}

type Write struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Ref    string `json:"ref"`
}

// Option configures an Engine.
type Option func(*config)

type config struct {
	baseURL string
	retry   []time.Duration
}

// WithAPIBase points both clients at another API root. For tests: the command never
// exposes it, so the token only ever goes to Cloudflare.
func WithAPIBase(u string) Option { return func(c *config) { c.baseURL = u } }

// WithReadRetry sets the read client's retry waits (tests use none).
func WithReadRetry(waits ...time.Duration) Option {
	return func(c *config) { c.retry = append([]time.Duration{}, waits...) }
}

// NewEngine returns an engine for one apply run. out receives progress lines; any
// secret the run obtains is removed from them.
func NewEngine(token string, d plan.Desired, sink SecretSink, out io.Writer, opt Options, opts ...Option) *Engine {
	var c config
	for _, o := range opts {
		o(&c)
	}
	var ro []cfapi.Option
	var wo []cfwrite.Option
	if c.baseURL != "" {
		ro = append(ro, cfapi.WithBaseURL(c.baseURL))
		wo = append(wo, cfwrite.WithBaseURL(c.baseURL))
	}
	if c.retry != nil {
		ro = append(ro, cfapi.WithRetry(c.retry...))
	}
	if opt.ServiceTokenDuration == "" {
		opt.ServiceTokenDuration = "forever"
	}
	return &Engine{d: d, read: cfapi.New(token, ro...), write: cfwrite.New(token, wo...), sink: sink,
		out: &redactor{w: out}, opt: opt, created: map[string]bool{}, tables: map[string]plan.Tables{}}
}

// Reviewed is a plan as Preview computed it: the plan lines and the apply steps the
// person was shown before they confirmed.
type Reviewed struct {
	Actions []plan.Action
	Plan    ApplyPlan
}

// Preview reads the account and the host's secret files and returns what ApplyReviewed would do
// now, blockers included. It changes nothing in Cloudflare and prints nothing.
func (e *Engine) Preview(ctx context.Context) (Reviewed, error) {
	e.tables = map[string]plan.Tables{}
	if err := e.discover(ctx); err != nil {
		return Reviewed{}, e.out.scrubErr(err)
	}
	fresh := plan.Diff(e.d, e.o)
	facts, err := e.facts(ctx, fresh)
	if err != nil {
		return Reviewed{Actions: fresh}, e.out.scrubErr(err)
	}
	ap := PlanApply(e.d, e.o, fresh, e.opt, facts)
	ap.Blockers = e.preflight(ctx, ap)
	return Reviewed{Actions: fresh, Plan: ap}, nil
}

// ApplyReviewed runs the steps of r, the plan the person confirmed after Preview. It
// discovers the account again first: the plan lines, steps and warnings must still be the
// ones they were shown, or the run stops before the first write. It returns what it did
// even when it stops with an error; a run stopped by any error is safe to start again.
//
// The returned error, and every error it wraps, is scrubbed of the secrets the run saw.
// Print the returned error itself: it carries the whole explanation.
func (e *Engine) ApplyReviewed(ctx context.Context, r Reviewed) (Outputs, error) {
	out, err := e.apply(ctx, r)
	return out, e.out.scrubErr(err)
}

func (e *Engine) apply(ctx context.Context, reviewed Reviewed) (Outputs, error) {
	e.tables = map[string]plan.Tables{} // a fresh listing, so a table added since the preview is seen
	if err := e.discover(ctx); err != nil {
		return e.outputs, err
	}
	fresh := plan.Diff(e.d, e.o)
	if changes := planChanges(reviewed.Actions, fresh); len(changes) > 0 {
		return e.outputs, &PlanChangedError{Changes: changes}
	}
	facts, err := e.facts(ctx, fresh)
	if err != nil {
		return e.outputs, err
	}
	ap := PlanApply(e.d, e.o, fresh, e.opt, facts)
	ap.Blockers = e.preflight(ctx, ap)
	if changes := stepChanges(reviewed.Plan, ap); len(changes) > 0 {
		return e.outputs, &PlanChangedError{Changes: changes}
	}
	fmt.Fprintln(e.out, "Cloudflare still matches the plan above.")
	if len(ap.Blockers) > 0 {
		return e.outputs, &BlockedError{Reasons: ap.Blockers}
	}
	for i, s := range ap.Steps {
		fmt.Fprintf(e.out, "\n[%d/%d] %s\n", i+1, len(ap.Steps), s.Title)
		if i > 0 { // the first step follows the full reading
			if err := e.refresh(ctx, append([]string{s.ActionID}, s.Needs...), e.verified); err != nil {
				return e.outputs, fmt.Errorf("%s: not started, because reading what it needs failed: %w", s.Title, err)
			}
		}
		e.verified = nil
		for _, a := range plan.Diff(e.d, e.o) {
			if a.ID == s.ActionID && a.Kind == plan.Unknowable || slices.Contains(s.Needs, a.ID) && a.Kind != plan.OK {
				return e.outputs, fmt.Errorf("%s: not started, because %s %q is %s now%s; run setup again", s.Title, a.Resource, a.Name, a.Kind, firstDetail(a))
			}
		}
		id, err := e.run(ctx, s)
		if err != nil {
			// These two steps name a resource that was there before.
			if id != "" && s.Kind != StepPolicyInclude && s.Kind != StepTunnelToken {
				e.outputs.Unconfirmed = &Done{Step: s.Title, ID: id}
			}
			return e.outputs, err
		}
		e.outputs.Done = append(e.outputs.Done, Done{Step: s.Title, ID: id})
	}
	if len(ap.Steps) > 0 {
		err = e.discover(ctx)
	}
	if err == nil {
		e.outputs.Final = plan.Diff(e.d, e.o)
		err = lastCheck(ap.Steps, fresh, e.outputs.Final)
	}
	if err != nil {
		return e.outputs, fmt.Errorf("all %d steps were written and each read back ok, but the last check of the whole account failed: %w\nSo setup did not write the Access and backup settings on this host. Nothing needs undoing: run setup again, which reads the account first and does only what is missing", len(ap.Steps), err)
	}
	fmt.Fprintf(e.out, "\nDone: %d steps, %d writes.\n", len(ap.Steps), len(e.outputs.Writes))
	return e.outputs, nil
}

// AccessIDs are the non-secret Access identifiers the dashboard's settings name, as the
// last reading of the account showed them ("" for what was not found): the team domain,
// the audience tags of the site and services applications, the sign-in group and the account.
type AccessIDs struct {
	TeamDomain, SiteAUD, ServicesAUD, SignInGroupID, AccountID string
}

// AccessIDs returns them from the last reading of the account.
func (e *Engine) AccessIDs() AccessIDs {
	ids := AccessIDs{TeamDomain: e.o.Org.AuthDomain, SiteAUD: e.o.Apps[plan.AppSite].AUD, ServicesAUD: e.o.Apps[plan.AppServices].AUD, AccountID: e.o.Zone.AccountID}
	if g := e.o.Groups[plan.GroupSignIn]; g.Found && g.Unknown == "" {
		ids.SignInGroupID = g.ID
	}
	return ids
}

// TokenExpiry is each service token's expires_at as Cloudflare listed it in the last
// reading of the account ("" when not found or not given). It is no secret.
func (e *Engine) TokenExpiry() (services, backups string) {
	return e.o.ServiceTokens[plan.TokenServices].ExpiresAt, e.o.ServiceTokens[plan.TokenBackups].ExpiresAt
}

func (e *Engine) discover(ctx context.Context) error {
	o, err := Discover(ctx, e.read, e.d)
	return e.observed(ctx, o, err)
}

// refresh reads again what the plan lines ids are judged by, except what those in skip are.
func (e *Engine) refresh(ctx context.Context, ids, skip []string) error {
	o := e.o
	x := &discovery{api: e.read, d: e.d, zoneID: o.Zone.ID, acct: o.Zone.AccountID}
	err := x.read(ctx, &o, func(p part) bool { return p.shows(ids) && !p.shows(skip) })
	return e.observed(ctx, o, err)
}

// observed makes o the account as last read, unless reading it failed with err.
func (e *Engine) observed(ctx context.Context, o plan.Observed, err error) error {
	if err != nil {
		if cfapi.IsInvalidToken(err) {
			return errors.New("Cloudflare does not accept this API token (code 1000): check it was copied whole and is still active")
		}
		return fmt.Errorf("reading Cloudflare failed: %w", err)
	}
	e.o = o
	// Only the engine lists the backup database's tables: it is a D1 query (a POST that
	// changes nothing), which the dry run's read-only client cannot send.
	e.o.D1Tables = e.d1Tables(ctx)
	return nil
}

// planChanges compares the reviewed plan with a fresh one by ID, kind and existing ID.
func planChanges(reviewed, fresh []plan.Action) []string {
	type key struct {
		kind plan.Kind
		id   string
	}
	f := map[string]key{}
	for _, a := range fresh {
		f[a.ID] = key{a.Kind, a.ExistingID}
	}
	var out []string
	seen := map[string]bool{}
	for _, a := range reviewed {
		seen[a.ID] = true
		got, ok := f[a.ID]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("%s: no longer in the plan", a.ID))
		case got.kind != a.Kind || got.id != a.ExistingID:
			out = append(out, fmt.Sprintf("%s: was %s %s, now %s %s", a.ID, a.Kind, a.ExistingID, got.kind, got.id))
		}
	}
	for _, a := range fresh {
		if !seen[a.ID] {
			out = append(out, fmt.Sprintf("%s: new in the plan (%s)", a.ID, a.Kind))
		}
	}
	if len(reviewed) == 0 {
		out = append(out, "no reviewed plan was given")
	}
	return out
}

// stepChanges compares the steps and warnings the person was shown with fresh ones.
func stepChanges(reviewed, fresh ApplyPlan) []string {
	var out []string
	for i := 0; i < max(len(reviewed.Steps), len(fresh.Steps)); i++ {
		switch {
		case i >= len(fresh.Steps):
			out = append(out, fmt.Sprintf("step %d (%s) is no longer needed", i+1, reviewed.Steps[i].Title))
		case i >= len(reviewed.Steps):
			out = append(out, fmt.Sprintf("step %d (%s) is new", i+1, fresh.Steps[i].Title))
		case !reflect.DeepEqual(reviewed.Steps[i], fresh.Steps[i]):
			out = append(out, fmt.Sprintf("step %d was %q, now %q", i+1, reviewed.Steps[i].Title, fresh.Steps[i].Title))
		}
	}
	if !slices.Equal(reviewed.Warnings, fresh.Warnings) {
		out = append(out, "the warnings changed; now: "+strings.Join(fresh.Warnings, "; "))
	}
	return out
}

func (e *Engine) facts(ctx context.Context, actions []plan.Action) (Facts, error) {
	var f Facts
	var err error
	if f.TunnelTokenKept, err = e.sink.Has(ctx, SecretTunnelToken); err != nil {
		return f, fmt.Errorf("cannot check the host's secret files: %w", err)
	}
	if f.ServicesSecretKept, err = e.sink.Has(ctx, SecretServicesToken); err != nil {
		return f, fmt.Errorf("cannot check the host's secret files: %w", err)
	}
	if f.BackupsSecretKept, err = e.sink.Has(ctx, SecretBackupsToken); err != nil {
		return f, fmt.Errorf("cannot check the host's secret files: %w", err)
	}
	if err := e.bearerFacts(ctx, &f); err != nil {
		return f, err
	}
	if e.o.Worker.Found && e.o.Worker.Unknown == "" && !slices.Contains(e.o.Worker.Secrets, backupWebhookBinding) ||
		slices.ContainsFunc(actions, func(a plan.Action) bool { return a.ID == "worker" && a.Kind == plan.Create }) {
		webhook, err := e.loadBackupWebhook(ctx)
		if err != nil {
			return f, err
		}
		f.BackupWebhookKept = webhook != ""
	}
	if f.PendingRestores, err = pendingRestores(e.opt.StateDir); err != nil {
		return f, err
	}
	// The record of an unchecked write that turns out to have done no damage is done with.
	f.PendingRestores = slices.DeleteFunc(f.PendingRestores, func(file string) bool {
		return e.undamaged(ctx, file) && os.Remove(file) == nil
	})
	if e.o.Zone.ID != "" {
		f.RateLimitRules, f.RateLimitUnknown = e.rateLimitRules(ctx)
	}
	for _, a := range actions {
		if a.ID == "d1" && a.Kind == plan.Create {
			e.d1Count(ctx, &f)
		}
		if a.ID == plan.SignInPolicyID && a.Kind == plan.Create {
			if f.SignInPolicyShared, err = e.signInShared(ctx); err != nil {
				return f, err
			}
		}
	}
	if e.opt.AllowBotFightModeOff && e.o.BotFightMode.On != nil && *e.o.BotFightMode.On {
		// GET /zones/{zone_id}/dns_records: every record name, to show what else the
		// zone-wide switch affects.
		// https://developers.cloudflare.com/api/resources/dns/subresources/records/methods/list/
		type rec struct{ Name string }
		recs, err := cfapi.ListAll[rec](ctx, e.read, e.zonePath("/dns_records"), nil)
		if err != nil {
			return f, e.readErr("DNS Read", "GET", e.zonePath("/dns_records"), err)
		}
		seen := map[string]bool{}
		for _, r := range recs {
			n := strings.ToLower(strings.TrimSuffix(r.Name, "."))
			if n != e.d.Hostname && !seen[n] {
				seen[n] = true
				f.OtherHostnames = append(f.OtherHostnames, n)
			}
		}
		sort.Strings(f.OtherHostnames)
	}
	return f, nil
}

func (e *Engine) accountPath(p string) string {
	return "/accounts/" + url.PathEscape(e.o.Zone.AccountID) + p
}
func (e *Engine) zonePath(p string) string { return "/zones/" + url.PathEscape(e.o.Zone.ID) + p }

// preflight reads, before any write, everything the steps will read later, so a missing
// read permission or an unexpected state stops the run while nothing has changed. It
// returns the plan's blockers and its own, each problem and missing permission once.
func (e *Engine) preflight(ctx context.Context, ap ApplyPlan) []string {
	var out []string
	seen := map[string]bool{}
	block := func(err error) {
		if err == nil {
			return
		}
		key := err.Error()
		var pe *PermissionError
		if errors.As(err, &pe) {
			key = pe.Permission
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, err.Error())
		}
	}
	for _, b := range ap.Blockers {
		block(errors.New(b))
	}
	if slices.ContainsFunc(ap.Steps, func(s Step) bool { return s.Kind == StepApp }) {
		all, err := e.policies(ctx)
		block(err)
		for _, s := range ap.Steps {
			if s.Kind == StepApp && err == nil {
				if _, problem := e.reusablePolicy(all, e.app(s.Key)); problem != "" {
					block(errors.New(problem))
				}
			}
		}
	}
	for _, s := range ap.Steps {
		var err error
		switch s.Kind {
		case StepPolicyInclude:
			if t, ok := e.signInTarget(); ok {
				_, err = e.rawPolicy(ctx, t)
			}
		case StepRoute:
			if e.o.Tunnel.Found { // else an earlier step creates it: it has no routes yet
				_, err = e.tunnelConfig(ctx)
			}
		case StepSession:
			_, err = e.rawObject(ctx, "Access: Organizations Read", e.accountPath("/access/organizations"))
		case StepBotFightMode:
			_, err = e.rawObject(ctx, "Bot Management Read", e.zonePath("/bot_management"))
		}
		block(err)
	}
	return out
}

func (e *Engine) app(key string) plan.AppSpec {
	for _, a := range e.d.Apps {
		if a.Key == key {
			return a
		}
	}
	return plan.AppSpec{}
}

func (e *Engine) rule(key string) plan.RuleSpec {
	for _, r := range e.d.Rules {
		if r.Key == key {
			return r
		}
	}
	return plan.RuleSpec{}
}

func (e *Engine) group(key string) plan.GroupSpec {
	for _, g := range e.d.Groups {
		if g.Key == key {
			return g
		}
	}
	return plan.GroupSpec{}
}

// run performs one step and verifies it. It returns the ID it created.
func (e *Engine) run(ctx context.Context, s Step) (string, error) {
	switch s.Kind {
	case StepSession:
		return "", e.session(ctx, s)
	case StepIdP:
		return e.idp(ctx, s)
	case StepGroup:
		return e.createGroup(ctx, s)
	case StepServiceToken:
		return e.serviceToken(ctx, s)
	case StepApp:
		return e.createApp(ctx, s)
	case StepPolicyInclude:
		return e.o.Groups[plan.GroupSignIn].ID, e.signInInclude(ctx, s)
	case StepRule:
		return e.createRule(ctx, s)
	case StepTunnel:
		return e.createTunnel(ctx, s)
	case StepTunnelToken:
		return e.o.Tunnel.ID, e.fetchTunnelToken(ctx, s, e.o.Tunnel.ID)
	case StepRoute:
		return "", e.route(ctx, s)
	case StepDNS:
		return e.dns(ctx, s)
	case StepBotFightMode:
		return "", e.botFightMode(ctx, s)
	case StepD1:
		return e.createD1(ctx, s)
	case StepMigration:
		return "", e.migrate(ctx, s)
	case StepWorker:
		return e.uploadWorker(ctx, s)
	case StepWorkerWebhook:
		return "", e.installBackupWebhook(ctx, s)
	case StepWorkerSubdomain:
		return "", e.workerSubdomain(ctx, s)
	case StepWorkerDomain:
		return e.workerDomain(ctx, s)
	}
	return "", fmt.Errorf("unknown step %q", s.Kind)
}

// send performs one write and maps its failure to a typed error.
func (e *Engine) send(ctx context.Context, s Step, method, path, ref, perm string, body, out any) error {
	e.outputs.Writes = append(e.outputs.Writes, Write{Method: method, Path: path, Ref: ref})
	fmt.Fprintf(e.out, "  %s %s\n", method, path)
	var err error
	if method == "PUT" {
		err = e.write.Put(ctx, path, body, out)
	} else {
		err = e.write.Post(ctx, path, body, out)
	}
	return e.writeErr(s, method, path, perm, err)
}

// writeErr maps a write's failure to a typed error (nil stays nil).
func (e *Engine) writeErr(s Step, method, path, perm string, err error) error {
	if err == nil {
		return nil
	}
	var ce *cfapi.Error
	switch {
	case cfapi.IsInvalidToken(err):
		return errors.New("Cloudflare does not accept this API token (code 1000); nothing after the previous step was changed")
	case cfapi.IsForbidden(err):
		return &PermissionError{Permission: perm, Method: method, Path: path, Cause: err.Error()}
	case errors.As(err, &ce) && ce.Status >= 400 && ce.Status < 500 && ce.Status != 429:
		return &RejectedError{Step: s.Title, Method: method, Path: path, Cause: err.Error()}
	}
	// A 5xx, a 429, a transport failure, or success:false inside a 2xx: the write may
	// have taken effect.
	return &UncertainError{Step: s.Title, Method: method, Path: path, Cause: err.Error()}
}

func (e *Engine) readErr(perm, method, path string, err error) error {
	if cfapi.IsForbidden(err) {
		return &PermissionError{Permission: perm, Method: method, Path: path, Cause: err.Error()}
	}
	return fmt.Errorf("reading %s failed: %w", path, err)
}

// verify reads what the step wrote again and requires the step's action to be ok, and to
// be the resource the step created (when the step knows its ID). The also lines (other
// actions the same step fulfils) must be ok too.
func (e *Engine) verify(ctx context.Context, s Step, createdID string, also ...string) error {
	e.verified = append([]string{s.ActionID}, also...)
	if err := e.refresh(ctx, e.verified, nil); err != nil {
		what := ""
		if createdID != "" {
			what = " of " + createdID
		}
		return fmt.Errorf("%s: the write%s succeeded, but reading it back failed: %w", s.Title, what, err)
	}
	actions := plan.Diff(e.d, e.o)
	for _, a := range actions {
		if !slices.Contains(also, a.ID) || a.Kind == plan.OK {
			continue
		}
		got := []string{fmt.Sprintf("%s %s %q [%s]", a.Kind, a.Resource, a.Name, a.ExistingID)}
		for _, d := range a.Detail {
			got = append(got, "- "+d)
		}
		return &VerifyError{Step: s.Title, ResourceID: createdID, Expected: "the " + a.Resource + " line to be ok", Got: got}
	}
	for _, a := range actions {
		if a.ID != s.ActionID {
			continue
		}
		if a.Kind == plan.OK && (createdID == "" || a.ExistingID == createdID) {
			fmt.Fprintf(e.out, "  read back: ok %s\n", a.ExistingID)
			return nil
		}
		got := []string{fmt.Sprintf("%s %s %q [%s]", a.Kind, a.Resource, a.Name, a.ExistingID)}
		for _, d := range a.Detail {
			got = append(got, "- "+d)
		}
		want := "the " + a.Resource + " line to be ok"
		if createdID != "" {
			want += " for " + createdID
		}
		return &VerifyError{Step: s.Title, ResourceID: createdID, Expected: want, Got: got}
	}
	return &VerifyError{Step: s.Title, ResourceID: createdID, Expected: "a " + s.ActionID + " line in the plan", Got: []string{"no such line"}}
}

// keepSecret hands a secret to the sink before any other API call.
func (e *Engine) keepSecret(ctx context.Context, sec Secret, recovery string) error {
	e.out.add(sec.Value)
	if err := e.sink.Store(ctx, sec); err != nil {
		var nip *NotInPlaceError
		if errors.As(err, &nip) {
			return &NotInPlaceError{Secret: sec.Name, ResourceID: sec.ResourceID, Detail: e.out.scrub(nip.Detail)}
		}
		var inc *IncompleteSecretError
		if errors.As(err, &inc) {
			return &IncompleteSecretError{Secret: sec.Name, ResourceID: sec.ResourceID, Detail: e.out.scrub(inc.Detail)}
		}
		return &SinkError{Secret: sec.Name, ResourceID: sec.ResourceID, Cause: e.out.scrub(err.Error()), Recovery: recovery}
	}
	fmt.Fprintf(e.out, "  kept the %s on the host\n", sec.Name)
	return nil
}

func (e *Engine) rawObject(ctx context.Context, perm, path string) (map[string]json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := e.read.Get(ctx, path, nil, &m); err != nil {
		return nil, e.readErr(perm, "GET", path, err)
	}
	return m, nil
}
