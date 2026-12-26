package store

import (
	"context"
	"slices"
	"strings"
)

// An officer account beside a member record that may be the same person. It is the list of
// member_duplicates.go, by the same reasons and answers; what there is to do about a pair is to
// link the two (officer_links.go).

// PairOfficer is what a DuplicateMember has more when it is an officer account.
type PairOfficer struct {
	Title   *string
	Emails  []string // those the reader of the list may see
	IsOwner bool
}

// NewPairOfficer is an account to look for beside the members. It is compared only by what is given
// here, so that a pair, or its reason, never tells more than its reader sees elsewhere. The school
// email goes first when there is one.
func NewPairOfficer(id, name, called string, o PairOfficer) *DuplicateMember {
	m := &DuplicateMember{ID: id, FirstName: name, PreferredName: called, Officer: &o}
	for _, e := range o.Emails {
		key, uw := DuplicateEmailKey(e)
		if uw {
			m.addKey(0, key, e)
		}
		m.addKey(1, key, e)
	}
	whole := MatchKey(name)
	at := strings.LastIndexByte(whole, ' ')
	if at < 0 { // one word says too little
		m.sort = whole
		return m
	}
	last := whole[at+1:]
	m.sort = last + " " + whole[:at]
	m.addKey(2, whole, name)
	m.addKey(3, whole, name)
	if called = MatchKey(called); called != "" {
		m.addKey(3, called+" "+last, called)
		m.addKey(3, called, called) // some write their whole name there
	}
	return m
}

// officerPairs are the pairs of these accounts and the members that wait for an answer.
func (q *Queries) officerPairs(ctx context.Context, people []*DuplicateMember, groups [len(duplicateReasons)]map[string]*duplicateGroup, officers []*DuplicateMember) ([]*DuplicatePair, error) {
	if len(officers) == 0 {
		return nil, nil
	}
	answered, err := q.dismissedDuplicates(ctx, PairOfficerMember, "")
	if err != nil {
		return nil, err
	}
	out := []*DuplicatePair{}
	for _, o := range officers {
		seen := []int{}
		for rank := range o.keys {
			for _, k := range o.keys[rank] {
				g := groups[rank][k.key]
				if g == nil || len(g.people) >= duplicateGroupMax { // the officer is one more
					continue
				}
				for _, i := range g.people {
					if slices.Contains(seen, i) {
						continue
					}
					seen = append(seen, i)
					pair, rank := o.pair(people[i])
					if was, ok := answered[[2]string{o.ID, people[i].ID}]; !ok || rank < was {
						out = append(out, pair)
					}
				}
			}
		}
	}
	return out, nil
}

// WaitingOfficerPair is the pair the list would have for this account and this member, or nil.
func (q *Queries) WaitingOfficerPair(ctx context.Context, officer *DuplicateMember, memberID string) (*DuplicatePair, error) {
	members, err := q.duplicateMembers(ctx, ` AND person_id = ?`, memberID)
	if err != nil || len(members) == 0 {
		return nil, err
	}
	pair, rank := officer.pair(members[0])
	if pair == nil {
		return nil, nil
	}
	answered, err := q.dismissedDuplicates(ctx, PairOfficerMember, ` AND a_id = ? AND b_id = ?`, officer.ID, memberID)
	if err != nil {
		return nil, err
	}
	if was, ok := answered[[2]string{officer.ID, memberID}]; ok && was <= rank {
		return nil, nil
	}
	listed := false
	officer.shares(members[0], func(rank int, key string) bool {
		var n int
		n, err = q.duplicateCrowd(ctx, rank, key)
		listed = err == nil && n < duplicateGroupMax
		return err == nil && !listed
	})
	if err != nil || !listed {
		return nil, err
	}
	return pair, nil
}

// OfficerLinks are the links of every account, by account.
func (q *Queries) OfficerLinks(ctx context.Context) (map[string]OfficerLink, error) {
	links, err := q.officerLinks(ctx, "")
	out := make(map[string]OfficerLink, len(links))
	for _, l := range links {
		out[l.UserID] = l
	}
	return out, err
}

// PairReason is why this account and this member may be one person, answered or not; "" for no reason.
func (q *Queries) PairReason(ctx context.Context, officer *DuplicateMember, memberID string) (string, error) {
	members, err := q.duplicateMembers(ctx, ` AND person_id = ?`, memberID)
	if err != nil || len(members) == 0 {
		return "", err
	}
	if pair, _ := officer.pair(members[0]); pair != nil {
		return pair.Reason, nil
	}
	return "", nil
}
