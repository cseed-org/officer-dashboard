package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"officerdashboard/internal/cloudflare"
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

// duplicateReasons is every reason, the strongest first.
var duplicateReasons = []string{DuplicateUWEmail, DuplicateEmail, DuplicateName, DuplicatePreferred}

// duplicateGroupMax is how many records may share a name or an address before they stop being
// paired: ten make 45 pairs, and more say that the name is common, not that it is one person.
const duplicateGroupMax = 10

// DuplicatePair is two member records that may be one person. A joined first.
type DuplicatePair struct {
	Reason string // the strongest one
	A, B   cloudflare.Person
	// Shared is what they share, as it is compared: an address, or a name's match key.
	Shared string
}

// CrowdedGroup is a name or an address on too many records to pair them.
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

// duplicateKeys is what a record is grouped by: for each reason, what is compared and how the
// record writes it.
func duplicateKeys(p cloudflare.Person) map[string]map[string]string {
	keys := map[string]map[string]string{}
	add := func(reason, key, written string) {
		if keys[reason] == nil {
			keys[reason] = map[string]string{}
		}
		if keys[reason][key] == "" {
			keys[reason][key] = strings.TrimSpace(written)
		}
	}
	for i, e := range []*string{p.UWEmail, p.CSEmail, p.PersonalEmail} {
		if key, uw := DuplicateEmailKey(deref(e)); key != "" {
			if uw || i == 0 {
				add(DuplicateUWEmail, key, *e)
			}
			add(DuplicateEmail, key, *e)
		}
	}
	if MatchKey(p.LastName) == "" {
		return keys
	}
	for i, first := range []string{p.FirstName, deref(p.PreferredName)} {
		if MatchKey(first) == "" {
			continue
		}
		name := first + " " + p.LastName
		if i == 0 {
			add(DuplicateName, MatchKey(name), name)
		}
		add(DuplicatePreferred, MatchKey(name), name)
	}
	return keys
}

// duplicateCandidates are the members in the directory, by ID. One whose removal or undo isn't
// settled is left out: what is on file may be about to go, or to change.
func (q *Queries) duplicateCandidates(ctx context.Context) ([]cloudflare.Person, error) {
	out := []cloudflare.Person{}
	err := iter(q.q.QueryContext(ctx, `SELECT record_json FROM members_mirror m
 WHERE NOT EXISTS (SELECT 1 FROM member_status s WHERE s.person_id = m.person_id AND s.state <> 'expired') ORDER BY person_id`)).each(func(rows *sql.Rows) error {
		var raw string
		var p cloudflare.Person
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		err := json.Unmarshal([]byte(raw), &p)
		out = append(out, p)
		return err
	})
	return out, err
}

type duplicateGroup struct {
	written string
	people  []cloudflare.Person
}

// duplicateGroups gathers the records by what they could share: by reason, then by what is compared.
func duplicateGroups(people []cloudflare.Person) map[string]map[string]*duplicateGroup {
	groups := map[string]map[string]*duplicateGroup{}
	for _, reason := range duplicateReasons {
		groups[reason] = map[string]*duplicateGroup{}
	}
	for _, p := range people {
		for reason, keys := range duplicateKeys(p) {
			for key, written := range keys {
				g := groups[reason][key]
				if g == nil {
					g = &duplicateGroup{written: written}
					groups[reason][key] = g
				}
				g.people = append(g.people, p)
			}
		}
	}
	return groups
}

// dismissedDuplicates maps each pair of members answered "not the same person", the lower ID first,
// to the reason it was listed for.
func (q *Queries) dismissedDuplicates(ctx context.Context) (map[[2]string]string, error) {
	out := map[[2]string]string{}
	err := iter(q.q.QueryContext(ctx, `SELECT a_id, b_id, reason FROM duplicate_dismissals WHERE pair = 'members'`)).each(func(rows *sql.Rows) error {
		var ids [2]string
		var reason string
		err := rows.Scan(&ids[0], &ids[1], &reason)
		out[ids] = reason
		return err
	})
	return out, err
}

// DuplicateMembers lists the pairs that wait for an officer, the strongest reason first and then by
// name, each pair once. Pairs answered "not the same person" come back only for a stronger reason.
func (q *Queries) DuplicateMembers(ctx context.Context) ([]DuplicatePair, []CrowdedGroup, error) {
	pairs, crowded := []DuplicatePair{}, []CrowdedGroup{}
	people, err := q.duplicateCandidates(ctx)
	if err != nil {
		return nil, nil, err
	}
	groups := duplicateGroups(people)
	answered, err := q.dismissedDuplicates(ctx)
	if err != nil {
		return nil, nil, err
	}
	seen, said := map[[2]string]bool{}, map[string]int{}
	for rank, reason := range duplicateReasons {
		for _, key := range slices.Sorted(maps.Keys(groups[reason])) {
			g := groups[reason][key]
			if n := len(g.people); n > duplicateGroupMax {
				if said[key] != n { // a UW address is grouped again as an address, a name again with preferred names
					crowded = append(crowded, CrowdedGroup{Reason: reason, Value: g.written, Members: n})
				}
				said[key] = n
				continue
			}
			for i, a := range g.people {
				for _, b := range g.people[i+1:] { // by ID, so a's is the lower one
					ids := [2]string{a.ID, b.ID}
					if seen[ids] {
						continue
					}
					seen[ids] = true
					if was, ok := answered[ids]; ok && slices.Index(duplicateReasons, was) <= rank {
						continue
					}
					pair := DuplicatePair{Reason: reason, A: a, B: b, Shared: key}
					if b.JoinDate < a.JoinDate {
						pair.A, pair.B = b, a
					}
					pairs = append(pairs, pair)
				}
			}
		}
	}
	slices.SortFunc(pairs, func(x, y DuplicatePair) int {
		name := func(p cloudflare.Person) string { return MatchKey(p.LastName + " " + p.FirstName) }
		return cmp.Or(
			cmp.Compare(slices.Index(duplicateReasons, x.Reason), slices.Index(duplicateReasons, y.Reason)),
			cmp.Compare(name(x.A), name(y.A)), cmp.Compare(x.A.ID, y.A.ID), cmp.Compare(x.B.ID, y.B.ID))
	})
	return pairs, crowded, nil
}

// DismissDuplicate remembers that two member records are two people, and for which reason they
// were listed.
func (q *Queries) DismissDuplicate(ctx context.Context, p DuplicatePair, by *string, now int64) error {
	a, b := min(p.A.ID, p.B.ID), max(p.A.ID, p.B.ID)
	return q.Exec(ctx, `INSERT INTO duplicate_dismissals(pair,a_id,b_id,reason,decided_by,decided_at) VALUES('members',?,?,?,?,?)
 ON CONFLICT(pair,a_id,b_id) DO UPDATE SET reason=excluded.reason,decided_by=excluded.decided_by,decided_at=excluded.decided_at`, a, b, p.Reason, by, now)
}

// ForgetMemberMarks erases what officers noted about a member who is deleted: the potential alum
// mark, and the answers that name them in a pair.
func (q *Queries) ForgetMemberMarks(ctx context.Context, personID string) error {
	if err := q.Exec(ctx, `DELETE FROM duplicate_dismissals WHERE b_id=?1 OR (pair='members' AND a_id=?1)`, personID); err != nil {
		return err
	}
	return q.DeleteMemberFlag(ctx, personID)
}
