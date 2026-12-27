package accesssync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/store"
)

// planInput is a started sync whose group holds five emails, all the dashboard's, all wanted,
// with a@x.org the owner's. Each scenario changes one thing.
func planInput(extra ...string) *Input {
	emails := []string{"a@x.org", "b@x.org", "c@x.org", "d@x.org", "e@x.org"}
	rules := []string{}
	for _, e := range emails {
		rules = append(rules, string(EmailRule(e)))
	}
	rules = append(rules, extra...)
	g, err := ParseGroup([]byte(`{"id":"` + testGroup + `","name":"G","include":[` + strings.Join(rules, ",") + `],"exclude":[]}`))
	if err != nil {
		panic(err)
	}
	gid, fp := testGroup, g.Fingerprint()
	in := &Input{Wanted: map[string]Person{}, Members: map[string]store.AccessMember{}, OwnerEmails: map[string]bool{"a@x.org": true},
		ActiveUsers: 5, ActiveOwners: 1, GroupID: testGroup, Group: g, State: store.AccessSyncState{GroupID: &gid, GroupFingerprint: &fp}}
	for _, e := range emails {
		in.Wanted[e] = Person{Email: e, Name: e, Source: SourceAccount}
		in.Members[e] = store.AccessMember{Email: e, State: StateAdded}
	}
	return in
}

func emailsOf(items []Item) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.Email)
	}
	return out
}

func holdsOf(p *Plan) []string {
	out := []string{}
	for _, h := range p.Holds {
		out = append(out, h.Guard)
	}
	return out
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Each scenario returns an error when its guard did not do its job. The tests below call
// them; mutation_test.go calls them again with each guard replaced, and expects an error.
var scenarios = map[string]func() error{
	"G1": func() error {
		in := planInput(string(EmailRule("hand@x.org")), `{"email_domain":{"domain":"x.org"}}`)
		p := Build(in)
		if has(emailsOf(p.Removes), "hand@x.org") {
			return errors.New("G1: removed an email the dashboard never added")
		}
		if !has(p.Unrecorded, "hand@x.org") {
			return errors.New("G1: the unrecorded email isn't listed")
		}
		return nil
	},
	"G2": func() error {
		in := planInput()
		delete(in.Wanted, "a@x.org") // the owner turned off, or a database that says so
		p := Build(in)
		if has(emailsOf(p.Removes), "a@x.org") || !has(emailsOf(p.Kept), "a@x.org") {
			return errors.New("G2: planned to remove an owner's email")
		}
		return nil
	},
	"G3": func() error {
		in := planInput()
		for _, e := range []string{"b@x.org", "c@x.org"} { // 2 of 5: over a quarter
			delete(in.Wanted, e)
		}
		if !g3HoldsAll(Build(in)) {
			return errors.New("G3: removing 2 of 5 in one pass wasn't held as a whole")
		}
		in = planInput()
		for i := 0; i < 11; i++ {
			e := fmt.Sprintf("n%d@x.org", i)
			in.Wanted[e] = Person{Email: e, Source: SourceInvite}
		}
		if !has(holdsOf(Build(in)), "G3") {
			return errors.New("G3: 11 additions weren't held")
		}
		in = planInput()
		for i := 0; i < 16; i++ {
			e := fmt.Sprintf("m%d@x.org", i)
			in.Wanted[e], in.Members[e] = Person{Email: e}, store.AccessMember{Email: e, State: StateAdded}
		}
		in.Group, _ = ParseGroup(in.Group.WithInclude(in.Group.Change(emailsOfWanted(in, "m"), nil)))
		for i := 0; i < 4; i++ { // 4 of 21: under a quarter, but over 3
			delete(in.Wanted, fmt.Sprintf("m%d@x.org", i))
		}
		if !g3HoldsAll(Build(in)) {
			return errors.New("G3: 4 removals in one pass weren't held as a whole")
		}
		return nil
	},
	"G3 groups": func() error {
		in := planInput()
		addWanted(in, "g", 6, "group-1")
		addWanted(in, "s", 4, "") // invited on their own
		in.RecentGroupAdds = 4
		if p := Build(in); len(p.Holds) != 0 {
			return fmt.Errorf("G3 groups: ten in 24 hours were held: %v", p.Holds)
		}
		in.RecentGroupAdds = 5
		addWanted(in, "t", 5, "") // 15 additions, 9 of them on their own
		delete(in.Wanted, "e@x.org")
		p := Build(in)
		add, remove, held := p.Decide(nil)
		if len(held) != 1 || held[0].Scope != "group_adds" || !held[0].Approvable {
			return fmt.Errorf("G3 groups: the eleventh in 24 hours wasn't held on its own: %v", held)
		}
		if len(add) != 9 || has(add, "g0@x.org") || !has(remove, "e@x.org") {
			return fmt.Errorf("G3 groups: only the group's people should wait: adds %v, removes %v", add, remove)
		}
		if add, _, _ := p.Decide(&p.Fingerprint); len(add) != 15 {
			return errors.New("G3 groups: an approval of the plan should let everyone in")
		}
		// The limit of one pass still holds the others, and by their own number alone.
		addWanted(in, "u", 2, "")
		if add, _, _ := Build(in).Decide(nil); len(add) != 0 {
			return errors.New("G3 groups: 11 single invites next to a waiting group weren't held")
		}
		in = planInput()
		addWanted(in, "g", 10, "group-1")
		addWanted(in, "s", 10, "")
		if p := Build(in); len(p.Holds) != 0 {
			return fmt.Errorf("G3 groups: a group within its limit held others within theirs: %v", p.Holds)
		}
		return nil
	},
	"G4": func() error {
		in := planInput()
		in.ActiveOwners = 0
		in.Wanted["new@x.org"] = Person{Email: "new@x.org"}
		if !has(holdsOf(Build(in)), "G4") {
			return errors.New("G4: a database with no active owner wasn't held")
		}
		in = planInput()
		in.ActiveUsers, in.ActiveOwners = 0, 0
		in.Wanted = map[string]Person{}
		p := Build(in)
		if !has(holdsOf(p), "G4") {
			return errors.New("G4: emptying the group from an empty database wasn't held")
		}
		return nil
	},
	"G5": func() error {
		in := planInput()
		other := "changed-by-hand"
		in.State.GroupFingerprint = &other
		delete(in.Wanted, "e@x.org")
		in.Wanted["new@x.org"] = Person{Email: "new@x.org"}
		p := Build(in)
		if !p.Drift || !has(holdsOf(p), "G5") {
			return errors.New("G5: a removal after drift wasn't held")
		}
		add, remove, _ := p.Decide(nil)
		if len(remove) != 0 || !has(add, "new@x.org") {
			return errors.New("G5: should hold the removal and let the addition through")
		}
		return nil
	},
	"G6": func() error {
		in := planInput()
		in.Group, _ = ParseGroup(in.Group.WithInclude(in.Group.Change(nil, []string{"c@x.org"})))
		p := Build(in)
		if has(emailsOf(p.Adds), "c@x.org") || !has(emailsOf(p.Missing), "c@x.org") {
			return errors.New("G6: planned to put back an email removed by hand")
		}
		in.Members["c@x.org"] = store.AccessMember{Email: "c@x.org", State: StateMissing}
		if has(emailsOf(Build(in).Adds), "c@x.org") {
			return errors.New("G6: planned to put back an email already flagged missing")
		}
		return nil
	},
	"G7": func() error {
		in := planInput()
		in.State.GroupID = nil
		in.Wanted["new@x.org"] = Person{Email: "new@x.org"}
		p := Build(in)
		if add, _, _ := p.Decide(nil); !p.Preview || !has(holdsOf(p), "G7") || len(add) != 0 {
			return errors.New("G7: the first pass wasn't a held preview")
		}
		other := "aaaaaaaa-0000-4000-8000-000000000099"
		in.State.GroupID = &other
		if !has(holdsOf(Build(in)), "G7") {
			return errors.New("G7: a newly configured group wasn't a preview")
		}
		return nil
	},
	"group": func() error {
		g, _ := ParseGroup([]byte(`{"name":"Officers","include":[{"email":{"email":"me@x.org"}}]}`))
		in := &Input{Wanted: map[string]Person{"a@x.org": {Email: "a@x.org"}}, Members: map[string]store.AccessMember{}, OwnerEmails: map[string]bool{}, ActiveUsers: 1, ActiveOwners: 1, GroupID: testGroup, Group: g}
		p := Build(in)
		if add, _, _ := p.Decide(&p.Fingerprint); len(add) != 0 || !has(holdsOf(p), "group") {
			return errors.New("group: a preview on the Officers group could be started")
		}
		return nil
	},
	"limit": func() error {
		in := planInput()
		rules := []string{}
		for i := 0; i < MaxRules-5; i++ {
			rules = append(rules, fmt.Sprintf(`{"ip":{"ip":"10.0.%d.%d/32"}}`, i/250, i%250))
		}
		in = planInput(rules...)
		in.Wanted["new@x.org"] = Person{Email: "new@x.org"}
		if p := Build(in); !has(holdsOf(p), "limit") || p.Holds[0].Approvable {
			return errors.New("limit: going past 900 rules wasn't refused")
		}
		return nil
	},
}

// People of group invites don't fill the group: a pass that removes everyone else is still held,
// whether they wait, go in or are in it.
func TestG4DoesNotCountGroupPeople(t *testing.T) {
	in := planInput()
	in.OwnerEmails, in.Wanted = map[string]bool{}, map[string]Person{}
	src := MemberFromInvite
	for e, m := range in.Members {
		m.Source = &src // no removal limit of G3
		in.Members[e] = m
	}
	addWanted(in, "g", 3, "group-1")
	for _, step := range []string{"they go in", "they wait", "some are in it"} {
		switch step {
		case "they wait":
			in.RecentGroupAdds = HoldAdditions
		case "some are in it":
			addInList(in, "gin", 2, "group-1")
		}
		p := Build(in)
		if _, remove, _ := p.Decide(nil); !has(holdsOf(p), "G4") || len(remove) != 0 {
			t.Fatalf("%s: everybody else would leave: removes %v, holds %v", step, remove, p.Holds)
		}
	}
}

// People of group invites in the list don't make a quarter of it larger.
func TestGroupPeopleDoNotCountInTheQuarter(t *testing.T) {
	in := planInput()
	addInList(in, "g", 10, "group-1")
	delete(in.Wanted, "d@x.org")
	delete(in.Wanted, "e@x.org") // 2 of the 5 others
	if !g3HoldsAll(Build(in)) {
		t.Fatalf("2 of 5 officers' emails left without an approval: %v", Build(in).Holds)
	}
}

// People of group invites who wait, or would go past the 900 rules, stop nobody else.
func TestGroupPeopleWhoWaitDoNotCountTowardTheRules(t *testing.T) {
	for _, recent := range []int{0, HoldAdditions} { // room for them by their own limit, and none
		in := planInput(ipRules(MaxRules - 7)...)
		in.RecentGroupAdds = recent
		in.Wanted["new@x.org"] = Person{Email: "new@x.org"}
		delete(in.Wanted, "e@x.org")
		addWanted(in, "g", 5, "group-1")
		p := Build(in)
		for _, approved := range []*string{nil, &p.Fingerprint} {
			add, remove, held := p.Decide(approved)
			if !slices.Equal(add, []string{"new@x.org"}) || !slices.Equal(remove, []string{"e@x.org"}) || len(held) == 0 {
				t.Errorf("recent %d, approved %v: adds %v, removes %v, held %v", recent, approved != nil, add, remove, held)
			}
		}
	}
}

// Whatever a group invite does, everybody else in a plan is decided as if it weren't there, which is
// how main decides without group invites: the same changes, the same holds, the same words.
func TestGroupInvitesChangeNothingForOthers(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	others := func(emails []string) []string {
		return slices.DeleteFunc(emails, func(e string) bool { return strings.HasPrefix(e, "g") })
	}
	type outcome struct{ Add, Remove, AddApproved, RemoveApproved, Holds []string }
	for round := range 2000 {
		seed, recent, singles, removals := r.Intn(7), r.Intn(12), r.Intn(14), r.Intn(6)
		waiting, inList, leaving := r.Intn(15), r.Intn(15), r.Intn(4)
		var rules []string
		full := round%10 == 0
		if full { // near the 900 rules, where people already in the list do take a place
			rules, inList, leaving = ipRules(MaxRules-5-r.Intn(16)), 0, 0
		}
		build := func(withGroup bool) outcome {
			in := planInput(rules...)
			in.RecentRemovals = seed % 4
			if seed == 0 {
				in.OwnerEmails = map[string]bool{}
			}
			addWanted(in, "s", singles, "")
			for _, e := range []string{"b@x.org", "c@x.org", "d@x.org", "e@x.org", "a@x.org"}[:removals] {
				delete(in.Wanted, e)
			}
			if seed%3 == 1 { // invited on their own
				src := MemberFromInvite
				in.Members["b@x.org"] = store.AccessMember{Email: "b@x.org", State: StateAdded, Source: &src}
			}
			if withGroup {
				addInList(in, "gin", inList, "group-1")
				addLeaving(in, "gout", leaving, "group-2")
				addWanted(in, "gwait", waiting, "group-1")
				in.RecentGroupAdds = recent
			}
			if seed > 4 { // edited by hand
				other := "changed-by-hand"
				in.State.GroupFingerprint = &other
			}
			p := Build(in)
			var o outcome
			o.Add, o.Remove, _ = p.Decide(nil)
			o.AddApproved, o.RemoveApproved, _ = p.Decide(&p.Fingerprint)
			for _, l := range []*[]string{&o.Add, &o.Remove, &o.AddApproved, &o.RemoveApproved} {
				*l = others(append([]string{}, *l...))
			}
			for _, h := range p.Holds {
				// A hold on what only the group does isn't about the others.
				mine := removals+singles == 0 || h.Guard == "G5" && len(o.RemoveApproved) == 0
				if h.Scope != "group_adds" && !mine {
					o.Holds = append(o.Holds, fmt.Sprintf("%+v", h))
				}
			}
			return o
		}
		if a, b := build(false), build(true); !reflect.DeepEqual(a, b) {
			t.Fatalf("round %d (seed %d, full %v): %d singles, %d removals; group %d waiting, %d in the list, %d leaving\nwith    %+v\nwithout %+v", round, seed, full, singles, removals, waiting, inList, leaving, b, a)
		}
	}
}

func ipRules(n int) []string {
	rules := []string{}
	for i := range n {
		rules = append(rules, fmt.Sprintf(`{"ip":{"ip":"10.0.%d.%d/32"}}`, i/250, i%250))
	}
	return rules
}

// addInList puts n people of a group invite in the Access group, as the dashboard's last write did.
func addInList(in *Input, prefix string, n int, groupID string) {
	addWanted(in, prefix, n, groupID)
	src, emails := MemberFromInvite, []string{}
	for i := range n {
		e := fmt.Sprintf("%s%d@x.org", prefix, i)
		in.Members[e] = store.AccessMember{Email: e, State: StateAdded, Source: &src, Group: &store.GroupRef{GroupID: groupID, PersonID: e}}
		emails = append(emails, e)
	}
	in.Group, _ = ParseGroup(in.Group.WithInclude(in.Group.Change(emails, nil)))
	fp := in.Group.Fingerprint()
	in.State.GroupFingerprint = &fp
}

// addLeaving is addInList for a group that was turned off since.
func addLeaving(in *Input, prefix string, n int, groupID string) {
	addInList(in, prefix, n, groupID)
	for i := range n {
		delete(in.Wanted, fmt.Sprintf("%s%d@x.org", prefix, i))
	}
}

// addWanted invites n people, in the group invite groupID or ("") each on their own.
func addWanted(in *Input, prefix string, n int, groupID string) {
	for i := range n {
		e := fmt.Sprintf("%s%d@x.org", prefix, i)
		in.Wanted[e] = Person{Email: e, Source: SourceInvite, GroupID: groupID}
	}
}

// g3HoldsAll: a G3 hold of scope "all" (a per-pass trip holds everything, additions too).
func g3HoldsAll(p *Plan) bool {
	for _, h := range p.Holds {
		if h.Guard == "G3" && h.Scope == "all" {
			return true
		}
	}
	return false
}

func emailsOfWanted(in *Input, prefix string) []string {
	out := []string{}
	for e := range in.Wanted {
		if strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	return out
}

func TestEachGuardDoesItsJob(t *testing.T) {
	for name, run := range scenarios {
		if err := run(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, run := range serviceScenarios {
		if err := run(t); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOrdinaryChangesAreNotHeld(t *testing.T) {
	in := planInput()
	delete(in.Wanted, "e@x.org")
	in.Wanted["new@x.org"] = Person{Email: "new@x.org"}
	p := Build(in)
	add, remove, held := p.Decide(nil)
	if len(held) != 0 || !has(add, "new@x.org") || !has(remove, "e@x.org") {
		t.Fatalf("held=%v add=%v remove=%v", held, add, remove)
	}
}

func TestApprovalLiftsOnlyThatPlanAndNeverTheLimit(t *testing.T) {
	in := planInput()
	for _, e := range []string{"b@x.org", "c@x.org"} {
		delete(in.Wanted, e)
	}
	p := Build(in)
	if _, rm, _ := p.Decide(&p.Fingerprint); len(rm) != 2 {
		t.Fatal("approval didn't lift G3")
	}
	stale := "not-this-plan"
	if _, rm, _ := p.Decide(&stale); len(rm) != 0 {
		t.Fatal("another plan's approval lifted this one")
	}
	p.Holds = append(p.Holds, Hold{Guard: "limit", Scope: "all"})
	if add, rm, _ := p.Decide(&p.Fingerprint); len(add)+len(rm) != 0 {
		t.Fatal("approval lifted the size limit")
	}
}

func TestPreviewFlagsInvitesAliasesAndHandAddedPeople(t *testing.T) {
	in := planInput(string(EmailRule("byhand@x.org")))
	in.State.GroupID = nil
	in.Wanted["byhand@x.org"] = Person{Email: "byhand@x.org", Source: SourceAccount}
	in.Wanted["s.am+club@x.org"] = Person{Email: "s.am+club@x.org", Source: SourceInvite, InviteID: "inv-9", InvitedByName: "Dana"}
	in.Wanted["sam@x.org"] = Person{Email: "sam@x.org", Source: SourceExpiredInvite}
	p := Build(in)
	byEmail := map[string]Item{}
	for _, it := range p.Adds {
		byEmail[it.Email] = it
	}
	if it := byEmail["s.am+club@x.org"]; it.Source != SourceInvite || it.InviteID != "inv-9" || it.InvitedBy != "Dana" || !has(it.AliasOf, "sam@x.org") {
		t.Errorf("invite item = %+v", it)
	}
	if it := byEmail["sam@x.org"]; it.Source != SourceExpiredInvite || !has(it.AliasOf, "s.am+club@x.org") {
		t.Errorf("carried item = %+v", it)
	}
	if !has(p.ByHand, "byhand@x.org") || has(emailsOf(p.Adds), "byhand@x.org") {
		t.Errorf("hand-added person: byHand=%v", p.ByHand)
	}
}

// For random databases and groups, a pass never removes an email the dashboard didn't add,
// never removes an owner's email, never puts back a hand-removed one, and sends every other
// rule back byte for byte.
func TestPlanPropertiesOnRandomDatabases(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	states := []string{"", StateAdding, StateAdded, StateRemoving, StateMissing}
	for round := 0; round < 3000; round++ {
		in := &Input{Wanted: map[string]Person{}, Members: map[string]store.AccessMember{}, OwnerEmails: map[string]bool{},
			ActiveUsers: r.Intn(3), ActiveOwners: r.Intn(2), GroupID: testGroup, RecentRemovals: r.Intn(4)}
		rules := []string{}
		for i := 0; i < 12; i++ {
			e := fmt.Sprintf("p%d@x.org", i)
			if r.Intn(2) == 0 {
				rules = append(rules, string(EmailRule(e)))
			}
			if r.Intn(2) == 0 {
				in.Wanted[e] = Person{Email: e}
			}
			if s := states[r.Intn(len(states))]; s != "" {
				m := store.AccessMember{Email: e, State: s}
				if r.Intn(3) == 0 {
					src := MemberFromInvite
					m.Source = &src
				}
				in.Members[e] = m
			}
			if r.Intn(5) == 0 {
				in.OwnerEmails[e] = true
			}
			if r.Intn(2) == 0 {
			}
			if r.Intn(4) == 0 {
				rules = append(rules, fmt.Sprintf(`{"other_%d": {"v": [%d, "p%d@x.org"]}}`, i, i, i))
			}
		}
		g, err := ParseGroup([]byte(`{"name":"G","include":[` + strings.Join(rules, " , ") + `],"x":{"a":1}}`))
		if err != nil {
			t.Fatal(err)
		}
		in.Group = g
		gid := testGroup
		if r.Intn(4) > 0 {
			in.State.GroupID = &gid
		}
		fp := g.Fingerprint()
		if r.Intn(3) > 0 {
			in.State.GroupFingerprint = &fp
		}
		p := Build(in)
		add, remove, _ := p.Decide(&p.Fingerprint) // even with every approvable hold lifted
		for _, e := range remove {
			m, ok := in.Members[e]
			if !ok || m.State == StateMissing {
				t.Fatalf("round %d: removes %s, which the dashboard never recorded as its own (%+v)", round, e, m)
			}
			if in.OwnerEmails[e] {
				t.Fatalf("round %d: removes the owner's %s", round, e)
			}
		}
		for _, e := range add {
			if m, ok := in.Members[e]; ok && (m.State == StateAdded || m.State == StateMissing) {
				t.Fatalf("round %d: puts back %s, removed by hand", round, e)
			}
		}
		body := g.WithInclude(g.Change(add, remove))
		for _, rule := range rules {
			if emailOf([]byte(rule)) == "" && !bytes.Contains(body, []byte(rule)) {
				t.Fatalf("round %d: rule %s changed", round, rule)
			}
		}
		if !bytes.HasSuffix(body, []byte(`],"x":{"a":1}}`)) {
			t.Fatalf("round %d: the other fields changed: %s", round, body)
		}
	}
}

// Service-level guards: G8 (verify after every write) and G9 (a paused sync calls nothing).
var serviceScenarios = map[string]func(t *testing.T) error{
	"G8": func(t *testing.T) error {
		e := newEnv(t)
		e.started(five)
		e.fake.DropOnPut = "require"
		e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
		_ = e.pass()
		if st := e.state(); !st.Paused || st.PausedReason == nil || *st.PausedReason != "verify" {
			return errors.New("G8: a write that dropped a field was accepted")
		}
		if len(e.fake.Revoked()) != 0 {
			return errors.New("G8: revoked after an unverified write")
		}
		return nil
	},
	"G9": func(t *testing.T) error {
		e := newEnv(t)
		e.started(five)
		e.exec(`UPDATE access_sync_state SET paused=1, paused_reason='owner'`)
		e.exec(`UPDATE users SET active=0 WHERE id='user-priya'`)
		_ = e.svc.RunPass(context.Background())
		if len(e.fake.Calls()) != 0 {
			return errors.New("G9: a paused sync called Cloudflare")
		}
		return nil
	},
}

// G4's "would leave the group empty" check, on its own: G3's quarter rule holds most such passes
// too, so this calls the check directly. It must hold even if the size thresholds change.
func TestG4HoldsAPassThatWouldEmptyTheGroup(t *testing.T) {
	in := planInput()
	p := &Plan{Removes: []Item{{Email: "a@x.org"}}, RulesAfter: 0}
	if h := g4Empty(in, p); h == nil || h.Guard != "G4" || h.Scope != "all" {
		t.Fatalf("emptying the group wasn't held: %+v", h)
	}
	p.RulesAfter = 1
	if h := g4Empty(in, p); h != nil {
		t.Fatalf("held a pass that leaves a rule: %+v", h)
	}
}

// The setup placeholder lets nobody in, so a group left with only it counts as empty.
func TestG4HoldsAPassThatWouldLeaveOnlyThePlaceholder(t *testing.T) {
	build := func(emails ...string) *Plan {
		in := planInput()
		g := &Group{Include: []Rule{{Email: SetupPlaceholderEmail}}}
		for _, e := range emails {
			g.Include = append(g.Include, Rule{Email: e})
		}
		fp := g.Fingerprint()
		in.Group, in.State.GroupFingerprint = g, &fp
		delete(in.Wanted, "b@x.org")
		for e := range in.Members {
			if !has(emails, e) {
				delete(in.Members, e)
				delete(in.Wanted, e)
			}
		}
		return Build(in)
	}
	if p := build("b@x.org"); len(p.Removes) != 1 || !has(holdsOf(p), "G4") {
		t.Fatalf("removing the last person wasn't held: removes %v, holds %v", emailsOf(p.Removes), holdsOf(p))
	}
	if p := build("b@x.org", "c@x.org"); len(p.Removes) != 1 || len(p.Holds) != 0 {
		t.Fatalf("held a pass that leaves a person: removes %v, holds %v", emailsOf(p.Removes), holdsOf(p))
	}
}

func TestParseHeldReadsOnlyAUsablePlan(t *testing.T) {
	str := func(s string) *string { return &s }
	for _, raw := range []*string{nil, str(""), str("not json"), str("{}"), str(`{"plan":null,"holds":[]}`)} {
		if h := ParseHeld(raw); h != nil {
			t.Errorf("read %+v", h)
		}
	}
	if h := ParseHeld(str(`{"plan":{"fingerprint":"f1"},"holds":[{"guard":"G3"}]}`)); h == nil || h.Plan.Fingerprint != "f1" || len(h.Holds) != 1 {
		t.Errorf("read %+v", h)
	}
}

// Held plans and approvals already stored are compared by this value: it must never change.
func TestPlanFingerprintIsStable(t *testing.T) {
	p := &Plan{Adds: []Item{{Email: "a@x.org"}, {Email: "b@x.org"}}, GroupFingerprint: "g1", Preview: true}
	if got := planFingerprint(p); got != "fe22942915638c78095cfdd453de79f4" {
		t.Fatalf("fingerprint = %s", got)
	}
}
