package accesssync

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"officerdashboard/internal/store"
)

// Where an email in the wanted set comes from. Invite emails grant Cloudflare access before
// anyone has signed in with the invited Discord account, so they are marked wherever they
// are shown, audited when granted, and count toward the additions hold (PR 1 review, F-5).
const (
	SourceAccount       = "account"
	SourceInvite        = "invite"
	SourceExpiredInvite = "expired_invite" // an account added over an expired invite kept its email
)

// Member states (access_sync_members.state).
const (
	StateAdding   = "adding"
	StateAdded    = "added"
	StateRemoving = "removing"
	StateMissing  = "missing" // the dashboard added it and someone removed it by hand
)

// Limits and thresholds.
const (
	MaxRules       = 900 // Cloudflare allows 1,000 rules per group; refuse to go past 900
	HoldRemovals   = 3   // more removals than this in one pass are held
	HoldAdditions  = 10  // more additions than this in one pass are held
	HoldQuarterDen = 4   // more than a quarter of the dashboard's emails removed is held
	// HoldQuarterFloor: the quarter rule counts at least this many emails, so a club with
	// one to three emails can still turn one person off without an approval (F-11). Emptying
	// the group is still held, by G4.
	HoldQuarterFloor = 4
	// HoldWindow is how far back removals and the additions of group invites count toward G3,
	// besides this pass's (F-10).
	HoldWindow = 24 * time.Hour
)

// SetupPlaceholderEmail is the one member `dashboard setup` creates the sync's group with
// (internal/setup/plan.SignInPlaceholderEmail): Cloudflare refuses an empty group, and a
// reserved .invalid address can never receive a code. The sync leaves it where it is and
// never reports it: it is not a person, not "unrecorded", and nothing to remove by hand.
const SetupPlaceholderEmail = "nobody@officer-dashboard.invalid"

// Person is one email that should be in the group.
type Person struct {
	Email, Name, Source      string
	UserID, InviteID         string
	GroupID, PersonID        string // the group invite they wait in, and who they are in it
	InvitedBy, InvitedByName string
	Owner                    bool
}

// Input is everything one plan is made from.
type Input struct {
	Wanted  map[string]Person
	Members map[string]store.AccessMember
	// OwnerEmails are the access emails of every owner account, active or not, and the
	// addresses those owners had before changing them.
	OwnerEmails map[string]bool
	// RecentRemovals is how many account emails the dashboard removed in the last HoldWindow.
	RecentRemovals int
	// RecentGroupAdds is how many emails of group invites it added in that time without an approval.
	RecentGroupAdds int
	// QueuedRevocations is how many session endings are still waiting to be sent.
	QueuedRevocations int
	ActiveUsers       int
	ActiveOwners      int
	State             store.AccessSyncState
	GroupID           string // configured
	Group             *Group
}

// Item is one email in a plan, as the status panel and the CLI show it.
type Item struct {
	Email     string   `json:"email"`
	Name      string   `json:"name,omitempty"`
	Source    string   `json:"source,omitempty"`
	InviteID  string   `json:"inviteId,omitempty"`
	GroupID   string   `json:"groupId,omitempty"`
	InvitedBy string   `json:"invitedBy,omitempty"`
	AliasOf   []string `json:"aliasOf,omitempty"`
	Note      string   `json:"note,omitempty"`
	// Account: a removal of an email the dashboard added for an account (counts toward G3; see
	// FromAccount).
	Account bool `json:"account,omitempty"`
	// TakenOver: an owner took this email over (it was in the group with no record).
	TakenOver bool `json:"takenOver,omitempty"`
}

// Hold is a guard that stopped (part of) a pass.
type Hold struct {
	Guard  string `json:"guard"`
	Reason string `json:"reason"`
	// Scope is "all" (nothing is written), "removals" (additions still go through),
	// "account_removals" (only removals of account emails wait) or "group_adds" (only the
	// additions of group invites wait).
	Scope string `json:"scope"`
	// Approvable: someone with Approve sign-in changes can approve this exact plan. The size limit can't be approved.
	Approvable bool `json:"approvable"`
}

// Plan is what one pass would do.
type Plan struct {
	Adds    []Item `json:"adds"`
	Removes []Item `json:"removes"`
	// Kept are removals G2 refused (an owner's email).
	Kept []Item `json:"kept"`
	// Missing are wanted emails someone removed by hand; G6 never puts them back.
	Missing []Item `json:"missing"`
	// NewMissing are the emails this pass found removed by hand for the first time.
	NewMissing []string `json:"-"`
	// Claims are in the group and wanted, and become "added" (a write that landed, or a
	// removed-by-hand email someone put back).
	Claims []string `json:"-"`
	// Finalize are removals that already landed: forget the row and queue the revoke.
	Finalize []string `json:"-"`
	// Forget are rows for emails neither wanted nor in the group: an add that never landed, or a
	// removal made by hand, which then gets its revoke queued.
	Forget []string `json:"-"`
	// ByHand are wanted and in the group, but the dashboard didn't put them there.
	ByHand []string `json:"byHand"`
	// Unrecorded are in the group but not recorded as the dashboard's: never touched (G1).
	Unrecorded []string `json:"unrecorded"`
	Holds      []Hold   `json:"holds"`
	// Drift: the group changed since the dashboard's last write (or a restored database).
	Drift bool `json:"drift"`
	// Preview: the sync hasn't been started for this group yet (G7).
	Preview          bool   `json:"preview"`
	RulesBefore      int    `json:"rulesBefore"`
	RulesAfter       int    `json:"rulesAfter"`
	GroupFingerprint string `json:"groupFingerprint"`
	// Fingerprint names this exact plan; the approval quotes it.
	Fingerprint string `json:"fingerprint"`
	// People of group invites, whom the limits of everybody else leave out: those in the Access group
	// who stay, the removals among Removes, and those the last write added without an approval, but
	// whose access.added entry isn't written yet.
	groupStay, groupRemoves, groupLanded int
	// NonEmailRules counts the include rules that aren't plain emails, which no list here names.
	NonEmailRules int `json:"nonEmailRules"`
}

// The guards. Each is its own function so a test can prove it matters by replacing it with
// one that always allows (mutation_test.go). Filters (G1, G2, G6) decide per email; holds
// (G3, G4, G5, G7, size) return a Hold or nil.
var (
	// G1: only an email the dashboard recorded as its own may be removed.
	g1Ours = func(m store.AccessMember, recorded bool) bool {
		return recorded && (m.State == StateAdded || m.State == StateAdding || m.State == StateRemoving)
	}
	// G2: never remove an owner's access email, whatever else the database says.
	g2Owner = func(in *Input, email string) bool { return in.OwnerEmails[email] }
	// G6: never put back an email the dashboard added and someone removed by hand.
	g6RemovedByHand = func(m store.AccessMember, recorded bool) bool {
		return recorded && (m.State == StateAdded || m.State == StateMissing)
	}
	// G3: hold a pass with many changes.
	g3Size = func(in *Input, p *Plan, managed int) *Hold {
		// Only removals of account emails count (review R-3).
		// People of group invites have their own, stricter limit (g3Groups) and stop nothing else.
		r, a := 0, len(p.Adds)-groupAdds(p)
		for _, it := range p.Removes {
			if it.Account {
				r++
			}
		}
		atLeast := func(n int) int {
			if n < HoldQuarterFloor {
				return HoldQuarterFloor
			}
			return n
		}
		// This pass on its own: everything waits for someone with Approve sign-in changes.
		if (r > 0 && (r > HoldRemovals || r*HoldQuarterDen > atLeast(managed))) || a > HoldAdditions {
			return &Hold{Guard: "G3", Scope: "all", Approvable: true,
				Reason: "This pass would add " + strconv.Itoa(a) + " and remove " + strconv.Itoa(r) + " at once, over the limit (3 removals or a quarter of the dashboard's emails, or 10 additions). It waits for someone with Approve sign-in changes."}
		}
		// Counted over the last 24 hours as well, so turning people off one at a time is held at
		// the same point. Only those removals wait: additions and invite emails leaving go on.
		window := r + in.RecentRemovals
		if r > 0 && (window > HoldRemovals || window*HoldQuarterDen > atLeast(managed+in.RecentRemovals)) {
			return &Hold{Guard: "G3", Scope: "account_removals", Approvable: true,
				Reason: countNoun(r, "removal is", "removals are") + " waiting for approval: " + strconv.Itoa(window) + " in 24 hours would pass the limit (3, or a quarter of the dashboard's emails). Someone with Approve sign-in changes can approve " + pick(r, "it", "them") + ", or " + pick(r, "it goes", "they go") + " through once earlier removals are 24 hours old."}
		}
		return nil
	}
	// G3 for group invites: one person can add many with them, so their additions are also counted
	// over the last 24 hours, across groups and inviters. Only they wait.
	g3Groups = func(in *Input, p *Plan) *Hold {
		n, recent := groupAdds(p), in.RecentGroupAdds+p.groupLanded
		if n == 0 || n+recent <= HoldAdditions {
			return nil
		}
		reason := countNoun(n, "person", "people") + " from group invites " + pick(n, "waits", "wait") + " for someone with Approve sign-in changes: "
		if recent == 0 {
			reason += "more than " + strconv.Itoa(HoldAdditions) + " at once need an approval."
		} else {
			reason += "with the " + strconv.Itoa(recent) + " added without an approval in the last 24 hours, that is over the limit of " + strconv.Itoa(HoldAdditions) + "."
		}
		return &Hold{Guard: "G3", Scope: "group_adds", Approvable: true, Reason: reason}
	}
	// G4: hold a pass that would empty the group (the setup placeholder aside), or runs on a database with no active owner or account.
	g4Empty = func(in *Input, p *Plan) *Hold {
		left := p.RulesAfter
		if limit := gLimit(in, p); g3Groups(in, p) != nil || limit != nil && limit.Scope == "group_adds" {
			left -= groupAdds(p) // they wait, so they don't fill the group
		}
		if in.Group.Emails()[SetupPlaceholderEmail] {
			left--
		}
		// Nor do people of group invites when it would lose everybody else.
		others := p.RulesAfter - groupAdds(p) - p.groupStay
		if in.Group.Emails()[SetupPlaceholderEmail] {
			others--
		}
		if len(p.Removes) > 0 && left == 0 || len(p.Removes) > p.groupRemoves && others == 0 {
			return &Hold{Guard: "G4", Scope: "all", Approvable: true, Reason: "This pass would leave the dashboard's Access group empty."}
		}
		if len(p.Adds)+len(p.Removes) > 0 && (in.ActiveOwners == 0 || in.ActiveUsers == 0) {
			return &Hold{Guard: "G4", Scope: "all", Approvable: true, Reason: "The database has no active owner or no active accounts, so it may be empty or wrong."}
		}
		return nil
	}
	// G5: hold removals while the group has changed behind the dashboard's back.
	g5Drift = func(in *Input, p *Plan) *Hold {
		if p.Drift && len(p.Removes) > 0 {
			return &Hold{Guard: "G5", Scope: "removals", Approvable: true,
				Reason: "The Access group changed outside the dashboard (a hand edit or a restored database). Removals wait for someone with Approve sign-in changes."}
		}
		return nil
	}
	// G7: the first pass for a group is a preview someone with Approve sign-in changes starts.
	g7Preview = func(in *Input, p *Plan) *Hold {
		if p.Preview {
			reason := "The sync hasn't started for this group yet. Review who it would add, then press Start syncing."
			if in.State.GroupID != nil && *in.State.GroupID != in.GroupID {
				reason += " This is a new group: starting drops " + strconv.Itoa(in.QueuedRevocations) +
					" queued session endings, and the old group keeps its emails until you remove them by hand."
			}
			return &Hold{Guard: "G7", Scope: "all", Approvable: true, Reason: reason}
		}
		return nil
	}
	// Size: never take the group past MaxRules.
	// The configured group must be the dashboard's own, new group (F-16): never start on a
	// group named Officers or Launchpad, or one already holding rules that aren't plain emails.
	gWrongGroup = func(in *Input, p *Plan) *Hold {
		if !p.Preview {
			return nil
		}
		name := strings.ToLower(strings.TrimSpace(in.Group.Name))
		if name == "officers" || name == "launchpad" || p.NonEmailRules > 0 {
			return &Hold{Guard: "group", Scope: "all", Approvable: false,
				Reason: "The configured group \"" + in.Group.Name + "\" isn't the sync's own (" + strconv.Itoa(len(in.Group.Include)) + " entries, " + strconv.Itoa(p.NonEmailRules) +
					" not plain emails). Set the group ID in dashboard.env to a new group, never Officers or Launchpad."}
		}
		return nil
	}
	gLimit = func(in *Input, p *Plan) *Hold {
		n := groupAdds(p)
		if n > 0 && p.RulesAfter > MaxRules && (p.RulesAfter-n <= MaxRules || len(p.Adds) == n) {
			return &Hold{Guard: "limit", Scope: "group_adds", Approvable: false,
				Reason: "The people from group invites who aren't in the Access group yet would take it past " + strconv.Itoa(MaxRules) + " rules (Cloudflare's limit is 1,000), so they wait. Remove rules by hand first."}
		}
		if p.RulesAfter > MaxRules && len(p.Adds) > 0 {
			return &Hold{Guard: "limit", Scope: "all", Approvable: false,
				Reason: "This would take the Access group past " + strconv.Itoa(MaxRules) + " rules (Cloudflare's limit is 1,000). Remove rules by hand first."}
		}
		return nil
	}
)

// Build makes the plan. It reads nothing and writes nothing.
func Build(in *Input) *Plan {
	p := &Plan{Adds: []Item{}, Removes: []Item{}, Kept: []Item{}, Missing: []Item{}, Unrecorded: []string{}, ByHand: []string{}, Holds: []Hold{}}
	present := in.Group.Emails()
	p.GroupFingerprint = in.Group.Fingerprint()
	p.RulesBefore = len(in.Group.Include)
	p.Preview = in.State.GroupID == nil || *in.State.GroupID != in.GroupID
	st := in.State
	p.Drift = !p.Preview && (st.DriftAt != nil || st.GroupFingerprint != nil && *st.GroupFingerprint != p.GroupFingerprint &&
		(st.PendingFingerprint == nil || *st.PendingFingerprint != p.GroupFingerprint))
	aliases := aliasIndex(in.Wanted)
	item := func(email string) Item {
		w, ok := in.Wanted[email]
		if !ok {
			return Item{Email: email}
		}
		it := Item{Email: email, Name: w.Name, Source: w.Source, InviteID: w.InviteID, GroupID: w.GroupID, InvitedBy: w.InvitedByName}
		for _, other := range aliases[aliasKey(email)] {
			if other != email {
				it.AliasOf = append(it.AliasOf, other)
			}
		}
		return it
	}

	for _, email := range sortedKeys(in.Wanted) {
		m, recorded := in.Members[email]
		switch {
		case present[email] && !recorded:
			// In the group but not by the dashboard's hand: someone added it there, or a
			// newer database did. It stays the hand's (G1 never removes it).
			p.ByHand = append(p.ByHand, email)
		case present[email]:
			if m.State != StateAdded {
				p.Claims = append(p.Claims, email)
			}
		case g6RemovedByHand(m, recorded):
			it := item(email)
			it.Note = "Removed in Cloudflare by hand. Someone with Approve sign-in changes can press Restore access."
			p.Missing = append(p.Missing, it)
			if m.State == StateAdded {
				p.NewMissing = append(p.NewMissing, email)
			}
		default:
			p.Adds = append(p.Adds, item(email))
		}
	}
	managed := 0
	for _, email := range sortedKeys(present) {
		if email == SetupPlaceholderEmail {
			continue
		}
		m, recorded := in.Members[email]
		w, wanted := in.Wanted[email]
		inGroup := w.GroupID != "" || !wanted && m.Group != nil && !FromAccount(m)
		if g1Ours(m, recorded) && !inGroup {
			managed++
		}
		if m.State == StateAdding && m.Group != nil && !m.GroupApproved {
			p.groupLanded++
		}
		if wanted {
			if inGroup {
				p.groupStay++
			}
			continue
		}
		switch {
		case !g1Ours(m, recorded):
			p.Unrecorded = append(p.Unrecorded, email)
		case g2Owner(in, email):
			it := item(email)
			it.Note = "An owner's email: the sync never removes it. Remove it by hand if you mean to."
			it.TakenOver = m.TakenOverAt != nil
			p.Kept = append(p.Kept, it)
		default:
			it := item(email)
			it.Account = FromAccount(in.Members[email])
			if inGroup {
				p.groupRemoves++
			}
			it.TakenOver = m.TakenOverAt != nil
			p.Removes = append(p.Removes, it)
		}
	}
	for _, email := range sortedKeys(in.Members) {
		if present[email] {
			continue
		}
		if _, wanted := in.Wanted[email]; wanted {
			continue
		}
		if in.Members[email].State == StateRemoving {
			p.Finalize = append(p.Finalize, email)
		} else {
			p.Forget = append(p.Forget, email)
		}
	}
	removed := 0
	drop := map[string]bool{}
	for _, it := range p.Removes {
		drop[it.Email] = true
	}
	for _, r := range in.Group.Include {
		if r.Email == "" {
			p.NonEmailRules++
		} else if drop[r.Email] {
			removed++
		}
	}
	p.RulesAfter = p.RulesBefore - removed + len(p.Adds)

	for _, h := range []*Hold{gWrongGroup(in, p), gLimit(in, p), g3Size(in, p, managed), g3Groups(in, p), g4Empty(in, p), g5Drift(in, p), g7Preview(in, p)} {
		if h != nil {
			p.Holds = append(p.Holds, *h)
		}
	}
	p.Fingerprint = planFingerprint(p)
	return p
}

// groupAdds is how many of a plan's additions are people waiting in group invites.
func groupAdds(p *Plan) int {
	n := 0
	for _, it := range p.Adds {
		if it.GroupID != "" {
			n++
		}
	}
	return n
}

// FromAccount reports whether the dashboard added this email for an account, judged by where
// it came from when added, not by who holds it now: an officer's cleared or changed email still
// counts toward G3, an invite's doesn't. A row with no recorded source counts as an account's,
// the cautious side (review R-4).
func FromAccount(m store.AccessMember) bool {
	return m.Source == nil || *m.Source != MemberFromInvite
}

// Member sources (access_sync_members.source).
const (
	MemberFromAccount = "account"
	MemberFromInvite  = "invite"
)

// memberSource is the source recorded when the dashboard adds a wanted email.
func memberSource(p Person) *string {
	s := MemberFromAccount
	if p.Source == SourceInvite {
		s = MemberFromInvite
	}
	return &s
}

// Decide applies the holds no one has approved: what this pass may write.
func (p *Plan) Decide(approved *string) (add, remove []string, held []Hold) {
	lifted := approved != nil && *approved == p.Fingerprint
	all, removals, accounts, groups := false, false, false, false
	for _, h := range p.Holds {
		if lifted && h.Approvable {
			continue
		}
		held = append(held, h)
		switch h.Scope {
		case "removals":
			removals = true
		case "account_removals":
			accounts = true
		case "group_adds":
			groups = true
		default:
			all = true
		}
	}
	if !all {
		for _, it := range p.Adds {
			if groups && it.GroupID != "" {
				continue
			}
			add = append(add, it.Email)
		}
		if !removals {
			for _, it := range p.Removes {
				if accounts && it.Account {
					continue
				}
				remove = append(remove, it.Email)
			}
		}
	}
	return add, remove, held
}

// HeldPlan is what access_sync_state.held_plan stores.
type HeldPlan struct {
	Plan  *Plan  `json:"plan"`
	Holds []Hold `json:"holds"`
}

// Refused is why nobody can approve this plan ("" when someone can). People of group invites who
// can't go in don't keep the rest from being approved: they stay out.
func (h *HeldPlan) Refused() string {
	reason := ""
	for _, x := range h.Holds {
		if !x.Approvable && x.Scope != "group_adds" {
			return x.Reason
		}
		if !x.Approvable {
			reason = x.Reason
		}
	}
	add, remove, _ := h.Plan.Decide(nil)
	add2, remove2, _ := h.Plan.Decide(&h.Plan.Fingerprint)
	if h.Plan.Preview || len(add2)+len(remove2) > len(add)+len(remove) {
		return ""
	}
	return reason
}

// ParseHeld reads a stored held plan: nil for none, or one it can't read.
func ParseHeld(raw *string) *HeldPlan {
	if raw == nil {
		return nil
	}
	var h HeldPlan
	if json.Unmarshal([]byte(*raw), &h) != nil || h.Plan == nil {
		return nil
	}
	return &h
}

// HeldFingerprint reads the fingerprint of a stored held plan ("" for none).
func HeldFingerprint(raw *string) string {
	if h := ParseHeld(raw); h != nil {
		return h.Plan.Fingerprint
	}
	return ""
}

func planFingerprint(p *Plan) string {
	var adds, removes []string
	for _, it := range p.Adds {
		adds = append(adds, it.Email)
	}
	for _, it := range p.Removes {
		removes = append(removes, it.Email)
	}
	return shortHash(map[string]any{"add": adds, "remove": removes, "group": p.GroupFingerprint, "preview": p.Preview})
}

// shortHash names a value by its JSON. Stored held plans and approvals are compared by it, so its
// output must never change.
func shortHash(v any) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

// aliasKey folds the address variants one inbox can receive: a +suffix, and dots in the
// local part. Cloudflare treats them as different identities, so they are only flagged.
func aliasKey(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	if !ok {
		return email
	}
	if i := strings.IndexByte(local, '+'); i >= 0 {
		local = local[:i]
	}
	return strings.ReplaceAll(local, ".", "") + "@" + domain
}

// aliasIndex groups wanted emails that are variants of one another, for different people.
func aliasIndex(wanted map[string]Person) map[string][]string {
	byKey := map[string][]string{}
	for _, email := range sortedKeys(wanted) {
		k := aliasKey(email)
		byKey[k] = append(byKey[k], email)
	}
	for k, list := range byKey {
		if len(list) < 2 {
			delete(byKey, k)
		}
	}
	return byKey
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// countNoun writes n with the singular or plural phrase after it ("1 removal is", "2 removals are").
func countNoun(n int, one, many string) string { return strconv.Itoa(n) + " " + pick(n, one, many) }

// pick returns one when n is 1, otherwise many.
func pick(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
