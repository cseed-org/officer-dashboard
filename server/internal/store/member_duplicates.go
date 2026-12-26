package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strings"

	"officerdashboard/internal/auth"
)

// Member records that may be one person twice (Members → Needs review), and the pairs an officer
// said are two people (migration 0064). This is only a list of questions: none of it decides who
// signs in, whose an address is or what Delete erases.

// Why two records may be one person.
const (
	DuplicateUWEmail   = "uw_email"       // one UW address, or one NetID under UW's domains
	DuplicateEmail     = "email"          // another address on both
	DuplicateName      = "name"           // the same first and last name
	DuplicatePreferred = "preferred_name" // the same only with a name one of them goes by
)

// duplicateReasons is every reason, the strongest first. A reason's rank is its place here.
var duplicateReasons = [...]string{DuplicateUWEmail, DuplicateEmail, DuplicateName, DuplicatePreferred}

// duplicateGroupMax is how many records may share a name or an address before that stops making
// pairs: ten make 45 pairs, and more say that the name is common, not that it is one person. A pair
// that something else makes keeps its strongest reason, however many share that.
const duplicateGroupMax = 10

// DuplicateMember is what the list needs of a member.
type DuplicateMember struct {
	ID, FirstName, LastName, PreferredName string
	UWEmail, CSEmail, PersonalEmail        string
	JoinDate                               string
	// Officer is set when this is an officer account beside a member (officer_pairs.go).
	Officer *PairOfficer

	keys [len(duplicateReasons)][]duplicateKey
	sort string
}

// duplicateKey is something a record can share: as it is compared, and as the record has it.
type duplicateKey struct{ key, written string }

// DuplicatePair is two member records that may be one person. A joined first.
type DuplicatePair struct {
	Reason string // the strongest one
	A, B   *DuplicateMember
	// Shared is what they share, as it is compared: an address, or a name's match key.
	Shared string
}

// CrowdedGroup is a name or an address on too many records to make pairs.
type CrowdedGroup struct {
	Reason, Value string // as one of the records has it
	Members       int
}

// uwDomains are where one NetID gets its mail.
var uwDomains = []string{"uw.edu", "u.washington.edu", "washington.edu"}

// DuplicateEmailKey is an address as the duplicates list compares it: any case, no spaces around it,
// and a NetID's addresses as one. uw says it is a NetID's. "" is no address.
func DuplicateEmailKey(email string) (key string, uw bool) {
	key = emailKey(email)
	name, domain, ok := strings.Cut(key, "@")
	if !ok || name == "" || domain == "" {
		return "", false
	}
	if slices.Contains(uwDomains, domain) {
		return name + "@" + uwDomains[0], true
	}
	return key, false
}

// addKey adds what a record can share for the reason with this rank, once.
func (m *DuplicateMember) addKey(rank int, key, written string) {
	if key != "" && !slices.ContainsFunc(m.keys[rank], func(k duplicateKey) bool { return k.key == key }) {
		m.keys[rank] = append(m.keys[rank], duplicateKey{key, strings.TrimSpace(written)})
	}
}

// compare works out what the record can share, and where it goes in the list.
func (m *DuplicateMember) compare() {
	for i, e := range []string{m.UWEmail, m.CSEmail, m.PersonalEmail} {
		key, uw := DuplicateEmailKey(e)
		if uw || i == 0 {
			m.addKey(0, key, e)
		}
		m.addKey(1, key, e)
	}
	last, first, called := MatchKey(m.LastName), MatchKey(m.FirstName), MatchKey(m.PreferredName)
	m.sort = last + " " + first
	if last != "" && first != "" {
		m.addKey(2, first+" "+last, m.FirstName+" "+m.LastName)
		m.addKey(3, first+" "+last, m.FirstName+" "+m.LastName)
	}
	if last != "" && called != "" {
		m.addKey(3, called+" "+last, m.PreferredName+" "+m.LastName)
	}
}

// shares lists what two records share, the strongest first, with the rank of the reason.
func (m *DuplicateMember) shares(o *DuplicateMember, each func(rank int, key string) (more bool)) {
	for rank := range m.keys {
		for _, k := range m.keys[rank] {
			if slices.ContainsFunc(o.keys[rank], func(b duplicateKey) bool { return b.key == k.key }) && !each(rank, k.key) {
				return
			}
		}
	}
}

// pair is the two as they are listed, with their strongest reason; nil when they share nothing.
func (m *DuplicateMember) pair(o *DuplicateMember) (p *DuplicatePair, rank int) {
	m.shares(o, func(r int, key string) bool {
		p, rank = &DuplicatePair{Reason: duplicateReasons[r], A: m, B: o, Shared: key}, r
		return false
	})
	if p != nil && (o.JoinDate < m.JoinDate || o.JoinDate == m.JoinDate && o.ID < m.ID) {
		p.A, p.B = o, m
	}
	return p, rank
}

// duplicateMembers reads the members in the directory by ID, each worked out for comparing. One
// whose removal or undo isn't settled is left out: what is on file may be about to go, or to change.
func (q *Queries) duplicateMembers(ctx context.Context, where string, args ...any) ([]*DuplicateMember, error) {
	out := []*DuplicateMember{}
	err := iter(q.q.QueryContext(ctx, `SELECT person_id, first_name, last_name, coalesce(json_extract(record_json,'$.preferred_name'),''), coalesce(uw_email,''),
 coalesce(json_extract(record_json,'$.cs_email'),''), coalesce(json_extract(record_json,'$.personal_email'),''), join_date FROM members_mirror m
 WHERE NOT EXISTS (SELECT 1 FROM member_status s WHERE s.person_id = m.person_id AND s.state <> 'expired')`+where+` ORDER BY person_id`, args...)).each(func(rows *sql.Rows) error {
		var m DuplicateMember
		err := rows.Scan(&m.ID, &m.FirstName, &m.LastName, &m.PreferredName, &m.UWEmail, &m.CSEmail, &m.PersonalEmail, &m.JoinDate)
		m.compare()
		out = append(out, &m)
		return err
	})
	return out, err
}

type duplicateGroup struct {
	written string
	people  []int // where they are in the list of members
}

// duplicateGroups gathers the records by what they could share, for each reason.
func duplicateGroups(people []*DuplicateMember) (groups [len(duplicateReasons)]map[string]*duplicateGroup) {
	for rank := range groups {
		groups[rank] = make(map[string]*duplicateGroup, len(people))
		for i, m := range people {
			for _, k := range m.keys[rank] {
				g := groups[rank][k.key]
				if g == nil {
					g = &duplicateGroup{written: k.written}
					groups[rank][k.key] = g
				}
				g.people = append(g.people, i)
			}
		}
	}
	return groups
}

// The two kinds of pair in duplicate_dismissals.
const (
	PairMembers       = "members"        // two members, the lower ID first
	PairOfficerMember = "officer_member" // an account, then a member
)

// dismissedDuplicates maps each pair of this kind answered "not the same person" to the rank of the
// strongest reason it was answered for. where narrows it.
func (q *Queries) dismissedDuplicates(ctx context.Context, kind, where string, args ...any) (map[[2]string]int, error) {
	out := map[[2]string]int{}
	err := iter(q.q.QueryContext(ctx, `SELECT a_id, b_id, reason FROM duplicate_dismissals WHERE pair = ?`+where, append([]any{kind}, args...)...)).each(func(rows *sql.Rows) error {
		var ids [2]string
		var reason string
		if err := rows.Scan(&ids[0], &ids[1], &reason); err != nil {
			return err
		}
		rank := slices.Index(duplicateReasons[:], reason)
		if was, ok := out[ids]; !ok || rank < was {
			out[ids] = rank
		}
		return nil
	})
	return out, err
}

// DuplicateMembers lists the pairs that wait for an officer, the strongest reason first and then by
// name, each pair once. Pairs answered "not the same person" come back only for a stronger reason.
// officers are accounts to look for beside the members: those that are no member yet.
func (q *Queries) DuplicateMembers(ctx context.Context, officers ...*DuplicateMember) ([]*DuplicatePair, []CrowdedGroup, error) {
	pairs, crowded := []*DuplicatePair{}, []CrowdedGroup{}
	people, err := q.duplicateMembers(ctx, "")
	if err != nil {
		return nil, nil, err
	}
	answered, err := q.dismissedDuplicates(ctx, PairMembers, "")
	if err != nil {
		return nil, nil, err
	}
	seen := map[[2]int]bool{}
	add := func(i, j int) {
		if seen[[2]int{i, j}] {
			return
		}
		seen[[2]int{i, j}] = true
		pair, rank := people[i].pair(people[j])
		if was, ok := answered[[2]string{people[i].ID, people[j].ID}]; !ok || rank < was {
			pairs = append(pairs, pair)
		}
	}
	groupsOf := duplicateGroups(people)
	beside, err := q.officerPairs(ctx, people, groupsOf, officers)
	if err != nil {
		return nil, nil, err
	}
	pairs = append(pairs, beside...)
	said := map[string]int{}
	for rank, groups := range groupsOf {
		maps.DeleteFunc(groups, func(_ string, g *duplicateGroup) bool { return len(g.people) < 2 })
		for _, key := range slices.Sorted(maps.Keys(groups)) {
			g := groups[key]
			if n := len(g.people); n > duplicateGroupMax {
				if said[key] != n { // a UW address is grouped again as an address, a name again with preferred names
					crowded = append(crowded, CrowdedGroup{Reason: duplicateReasons[rank], Value: g.written, Members: n})
				}
				said[key] = n
				continue
			}
			for i, a := range g.people {
				for _, b := range g.people[i+1:] {
					add(a, b)
				}
			}
		}
	}
	slices.SortFunc(pairs, func(x, y *DuplicatePair) int {
		return cmp.Or(
			cmp.Compare(slices.Index(duplicateReasons[:], x.Reason), slices.Index(duplicateReasons[:], y.Reason)),
			cmp.Compare(x.A.sort, y.A.sort), cmp.Compare(x.A.ID, y.A.ID), cmp.Compare(x.B.ID, y.B.ID))
	})
	return pairs, crowded, nil
}

// WaitingDuplicate is the pair DuplicateMembers would list for these two members, or nil. It reads
// only the two, and the size of what they share, so an answer doesn't keep the writer long.
func (q *Queries) WaitingDuplicate(ctx context.Context, one, other string) (*DuplicatePair, error) {
	two, err := q.duplicateMembers(ctx, ` AND person_id IN (?,?)`, one, other)
	if err != nil || len(two) != 2 {
		return nil, err
	}
	pair, rank := two[0].pair(two[1])
	if pair == nil {
		return nil, nil
	}
	answered, err := q.dismissedDuplicates(ctx, PairMembers, ` AND a_id = ? AND b_id = ?`, two[0].ID, two[1].ID)
	if err != nil {
		return nil, err
	}
	if was, ok := answered[[2]string{two[0].ID, two[1].ID}]; ok && was <= rank {
		return nil, nil
	}
	listed := false
	two[0].shares(two[1], func(rank int, key string) bool {
		var n int
		n, err = q.duplicateCrowd(ctx, rank, key)
		listed = err == nil && n <= duplicateGroupMax
		return err == nil && !listed
	})
	if err != nil || !listed {
		return nil, err
	}
	return pair, nil
}

// duplicateCrowd counts the members who share this. For an address it reads only the records that
// have its first part.
func (q *Queries) duplicateCrowd(ctx context.Context, rank int, key string) (int, error) {
	where, args := "", []any{}
	if name, _, ok := strings.Cut(key, "@"); ok {
		where = ` AND instr(fold(coalesce(uw_email,'')||' '||coalesce(json_extract(record_json,'$.cs_email'),'')||' '||coalesce(json_extract(record_json,'$.personal_email'),'')),?) > 0`
		args = append(args, name+"@")
	}
	some, err := q.duplicateMembers(ctx, where, args...)
	n := 0
	for _, m := range some {
		if slices.ContainsFunc(m.keys[rank], func(k duplicateKey) bool { return k.key == key }) {
			n++
		}
	}
	return n, err
}

// DismissDuplicate remembers that two records are two people, and for which reason they were listed.
// id is this answer, for UndoDismissal.
func (q *Queries) DismissDuplicate(ctx context.Context, p *DuplicatePair, by *string, now int64) (id string, err error) {
	id = auth.UUID()
	kind, a, b := PairMembers, min(p.A.ID, p.B.ID), max(p.A.ID, p.B.ID)
	if p.A.Officer != nil {
		kind, a, b = PairOfficerMember, p.A.ID, p.B.ID
	}
	return id, q.Exec(ctx, `INSERT INTO duplicate_dismissals(id,pair,a_id,b_id,reason,decided_by,decided_at) VALUES(?,?,?,?,?,?,?)`, id, kind, a, b, p.Reason, by, now)
}

// DuplicateAnswer is a saved "not the same person". A and B are as in duplicate_dismissals.
type DuplicateAnswer struct{ Kind, A, B, Reason string }

// UndoDismissal takes back one answer and says which it was. An earlier one, for a weaker reason,
// stands. ErrOutdated: it was taken back already, a member was deleted, or the pair was answered
// again since, which takes a stronger reason.
func (q *Queries) UndoDismissal(ctx context.Context, id string) (DuplicateAnswer, error) {
	var d DuplicateAnswer
	err := q.q.QueryRowContext(ctx, `SELECT pair, a_id, b_id, reason FROM duplicate_dismissals WHERE id = ?`, id).Scan(&d.Kind, &d.A, &d.B, &d.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrOutdated
	}
	if err != nil {
		return d, err
	}
	answered, err := q.dismissedDuplicates(ctx, d.Kind, ` AND a_id = ? AND b_id = ?`, d.A, d.B)
	if err != nil {
		return d, err
	}
	if duplicateReasons[answered[[2]string{d.A, d.B}]] != d.Reason {
		return d, ErrOutdated
	}
	return d, q.Exec(ctx, `DELETE FROM duplicate_dismissals WHERE id = ?`, id)
}

// PlanDuplicateAnswers adds to a deletion the audit entries about pairs with this member. Those
// filed under the other member name this one, so the deletion has to name them to blank them.
func (q *Queries) PlanDuplicateAnswers(ctx context.Context, p *ErasePlan) error {
	return iter(q.q.QueryContext(ctx, `SELECT id, entity_id IS ?1 FROM audit_log WHERE action IN ('member.duplicate_dismissed','member.duplicate_dismissal_undone')
 AND after_json IS NOT NULL AND ((entity_id IS ?1 OR json_extract(after_json,'$.otherId') = ?1) AND created_at >= ?2
  OR entity_id IN (SELECT value FROM json_each(?3)) OR json_extract(after_json,'$.otherId') IN (SELECT value FROM json_each(?3))) ORDER BY created_at, id`, p.t.PersonID, p.t.Merged.Blank, jsonList(p.t.Merged.Erased()))).each(func(rows *sql.Rows) error {
		var id string
		var own bool
		if err := rows.Scan(&id, &own); err != nil {
			return err
		}
		p.pairs = append(p.pairs, id)
		if !own {
			p.audit = append(p.audit, id)
		}
		return nil
	})
}

// DuplicateAnswers are the entries PlanDuplicateAnswers found. They are part of what the officer
// approves: an answer given after that is a new list.
func (p *ErasePlan) DuplicateAnswers() []string { return p.pairs }

// ForgetMemberMarks erases what officers noted about a member who is deleted: the potential alum
// mark, the answers that name them in a pair, and the links of officer accounts to them.
func (q *Queries) ForgetMemberMarks(ctx context.Context, personID string) error {
	if err := q.ForgetOfficerLinks(ctx, personID); err != nil {
		return err
	}
	if err := q.Exec(ctx, `DELETE FROM duplicate_dismissals WHERE b_id=?1 OR (pair='members' AND a_id=?1)`, personID); err != nil {
		return err
	}
	return q.DeleteMemberFlag(ctx, personID)
}
