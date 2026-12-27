package plan

import "strings"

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
	RoleBotToken    Seen // the Discord role bot's token, read only when the app has its path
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
