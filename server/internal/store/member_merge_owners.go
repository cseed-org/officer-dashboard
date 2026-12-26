package store

import (
	"context"
	"database/sql"
)

// Whose each address and officer account is, for a member merge, which asks several times. The rule
// is that of the views member_email and officer_member. The first compares every confirmed address
// with every address of the directory, which takes seconds in a large club; this reads the directory
// once instead. TestMergeOwnersFollowTheViews holds the two together: change them in one go.

// emailOwner is the member an address belongs to. rank is where it is written: 1 to 3 on their
// record, 4 only confirmed for them.
type emailOwner struct {
	person string
	rank   uint8
	shared bool // while reading: several members have it in this rank
}

const aliasRank = 4

func (o emailOwner) alias() bool { return o.rank == aliasRank }

func (o emailOwner) match() MemberMatch {
	switch o.rank {
	case 0:
		return MemberMatch{}
	case aliasRank:
		return MemberMatch{o.person, "alias"}
	}
	return MemberMatch{o.person, "email"}
}

// emailOwners is the member_email view: an address is that member's who has it in the first of the
// three fields that anybody has it in. One that is nobody's that way is whose it is confirmed for.
func (q *Queries) emailOwners(ctx context.Context) (map[string]emailOwner, error) {
	out := map[string]emailOwner{}
	if err := iter(q.q.QueryContext(ctx, `SELECT person_id, lower(trim(uw_email, char(9,10,13,32))), lower(trim(json_extract(record_json, '$.cs_email'), char(9,10,13,32))),
	 lower(trim(json_extract(record_json, '$.personal_email'), char(9,10,13,32))) FROM members_mirror`)).each(func(rows *sql.Rows) error {
		var person string
		var emails [3]sql.NullString
		if err := rows.Scan(&person, &emails[0], &emails[1], &emails[2]); err != nil {
			return err
		}
		for i, e := range emails {
			if e.String == "" {
				continue
			}
			rank := uint8(i + 1) //nolint:gosec // 1 to 3
			if o, ok := out[e.String]; !ok || rank < o.rank {
				out[e.String] = emailOwner{person: person, rank: rank}
			} else if rank == o.rank && person != o.person {
				o.shared = true
				out[e.String] = o
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	for email, o := range out {
		if o.shared {
			delete(out, email)
		}
	}
	return out, iter(q.q.QueryContext(ctx, `SELECT email, person_id FROM member_emails WHERE person_id IN (SELECT person_id FROM members_mirror)`)).each(func(rows *sql.Rows) error {
		var email, person string
		err := rows.Scan(&email, &person)
		if _, ok := out[email]; !ok {
			out[email] = emailOwner{person: person, rank: aliasRank}
		}
		return err
	})
}

// visitOwners is MemberMatches for the visits of a merge: whose an address is, however it is written.
func (q *Queries) visitOwners(ctx context.Context) (func(email string) MemberMatch, error) {
	owners, err := q.emailOwners(ctx)
	if err != nil {
		return nil, err
	}
	for email := range owners {
		if Fold(email) != email { // SQLite's lower() only knows ASCII
			all, err := q.MemberMatches(ctx)
			return func(email string) MemberMatch { return all[Fold(email)] }, err
		}
	}
	return func(email string) MemberMatch { return owners[Fold(email)].match() }, nil
}

// readOfficers is the officer_member view: the one member that an account's addresses name, unless
// its link says otherwise, or else the member of its link.
func (o *mergeOwned) readOfficers(ctx context.Context, q *Queries) error {
	if err := iter(q.q.QueryContext(ctx, `SELECT user_id, email FROM officer_address`)).each(func(rows *sql.Rows) error {
		var w [2]string
		err := rows.Scan(&w[0], &w[1])
		o.written = append(o.written, w)
		return err
	}); err != nil {
		return err
	}
	links, err := q.LinkClaims(ctx)
	if err != nil {
		return err
	}
	o.officers = map[string]string{}
	for _, w := range o.written {
		of, owned := o.emails[w[1]]
		if !owned {
			continue
		}
		if member, seen := o.officers[w[0]]; seen && member != of.person {
			of.person = ""
		}
		o.officers[w[0]] = of.person
	}
	for user, link := range links {
		if member, named := o.officers[user]; named && member != link.MemberID {
			o.officers[user] = ""
		} else if !named && link.Active {
			o.officers[user] = link.MemberID
		}
	}
	return nil
}
