package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// What a member merge compares: the rows about the two members, and whose things are.

// mergeTables read the rows about two members (?1), or with an address of theirs (?2), as a key that
// stays the same whatever the merge does and the row. Guests have their own reader. The names are
// the sections of MergeLocal.
var mergeTables = map[string]string{
	"confirmed": `SELECT email, json_object('member',person_id,'by',confirmed_by,'at',confirmed_at) FROM member_emails
	 WHERE person_id IN (SELECT value FROM json_each(?1)) OR email IN (SELECT value FROM json_each(?2))`,
	"alum": `SELECT person_id, json_object('at',potential_alum_at,'by',potential_alum_by,'note',note,'name',name) FROM member_flags
	 WHERE person_id IN (SELECT value FROM json_each(?1)) AND ?2 <> ''`,
	"builders": `SELECT id, json_object('member',member_id) FROM buildspace_launchpad_people WHERE member_id IN (SELECT value FROM json_each(?1)) AND ?2 <> ''`,
	"links": `SELECT user_id, json_object('member',person_id,'joined',join_date,'by',linked_by,'at',linked_at,'paused',paused,'pausedAt',paused_at,'revision',revision) FROM officer_links
	 WHERE person_id IN (SELECT value FROM json_each(?1)) AND ?2 <> ''`,
	"dismissals": `SELECT id, json_object('pair',pair,'a',a_id,'b',b_id,'reason',reason,'by',decided_by,'at',decided_at) FROM duplicate_dismissals
	 WHERE (b_id IN (SELECT value FROM json_each(?1)) OR pair='members' AND a_id IN (SELECT value FROM json_each(?1))) AND ?2 <> ''`,
	"reviews": `SELECT id, json_object('attendee',attendee_id,'email',email,'name',guest_name,'member',candidate_person_id,'reason',reason,'status',status,'by',decided_by,'at',decided_at,'batch',batch_id,'created',created_at) FROM match_reviews
	 WHERE candidate_person_id IN (SELECT value FROM json_each(?1)) OR email IN (SELECT value FROM json_each(?2))`,
	"attendees": `SELECT id, json_object('email',email,'name',name,'firstSeenAt',first_seen_at,'createdAt',created_at) FROM attendees
	 WHERE email IN (SELECT value FROM json_each(?2)) AND ?1 <> ''`,
	"luma": `SELECT event_id||'/'||guest_id, json_object('member',member_id) FROM luma_guests
	 WHERE member_id IN (SELECT value FROM json_each(?1)) OR email IN (SELECT value FROM json_each(?2))`,
	"merged": `SELECT old_id||'/'||old_joined, json_object('member',person_id,'joined',person_joined,'merge',merge_id) FROM merged_members
	 WHERE person_id IN (SELECT value FROM json_each(?1)) AND ?2 <> ''`,
}

func (q *Queries) mergeRowsNow(ctx context.Context, both, emails string) (map[string]map[string]json.RawMessage, error) {
	out := map[string]map[string]json.RawMessage{}
	for name, query := range mergeTables {
		found := map[string]json.RawMessage{}
		if err := iter(q.q.QueryContext(ctx, query, both, emails)).each(func(rows *sql.Rows) error {
			var key, row string
			err := rows.Scan(&key, &row)
			found[key] = json.RawMessage(row)
			return err
		}); err != nil {
			return nil, err
		}
		out[name] = found
	}
	// Every registration of a row is in it, so a joined one still says which came from whom.
	guests, err := q.guestRows(ctx, `(member_id IN (SELECT value FROM json_each(?1)) OR email IN (SELECT value FROM json_each(?2)))`, both, emails)
	if err != nil {
		return nil, err
	}
	apart, err := q.texts(ctx, `SELECT guest_row_id FROM guests_apart`)
	if err != nil {
		return nil, err
	}
	out["guests"] = map[string]json.RawMessage{}
	for _, g := range guests {
		row := g.snapshot()
		row["eventId"], row["apart"] = g.EventID, slices.Contains(apart, g.ID)
		if out["guests"][g.ID], err = json.Marshal(row); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// changedRows are the rows that differ, and those in always; null stands for no row.
func changedRows(before, after map[string]json.RawMessage, always []string) MergeSection {
	out := MergeSection{Original: map[string]json.RawMessage{}, Intended: map[string]json.RawMessage{}}
	keys := maps.Clone(before)
	maps.Copy(keys, after)
	for key := range keys {
		was, is := before[key], after[key]
		if string(was) == string(is) && !slices.Contains(always, key) {
			continue
		}
		if was == nil {
			was = json.RawMessage("null")
		}
		if is == nil {
			is = json.RawMessage("null")
		}
		out.Original[key], out.Intended[key] = was, is
	}
	return out
}

// mergeOwned says whose things are: addresses and officer accounts by member, and why each officer
// link is paused. An account whose addresses name different members has "" as its member. visits are
// those of others under an address of the two members (both), by row and address.
type mergeOwned struct {
	emails                   map[string]emailOwner
	officers, paused, visits map[string]string
	// written are the addresses of the officer accounts, each as account and address.
	written [][2]string
}

func (q *Queries) mergeOwners(ctx context.Context, both string) (o mergeOwned, err error) {
	if o.emails, err = q.emailOwners(ctx); err != nil {
		return o, err
	}
	if err = o.readOfficers(ctx, q); err != nil {
		return o, err
	}
	if o.paused, err = q.textPairs(ctx, `SELECT user_id, coalesce(paused,'') FROM officer_links`); err != nil {
		return o, err
	}
	var two, theirs []string
	if err := json.Unmarshal([]byte(both), &two); err != nil {
		return o, err
	}
	for email, of := range o.emails {
		if slices.Contains(two, of.person) {
			theirs = append(theirs, email)
		}
	}
	o.visits, err = q.textPairs(ctx, `WITH theirs AS MATERIALIZED (SELECT value FROM json_each(?2)), two AS MATERIALIZED (SELECT value FROM json_each(?1))
	 SELECT id||'/'||email, member_id FROM event_guests WHERE email IN theirs AND member_id NOT IN two
	 UNION ALL SELECT g.id||'/'||a.email, g.member_id FROM event_guest_addresses a JOIN event_guests g ON g.id = a.guest_row_id
	 WHERE a.former = 0 AND a.email IN theirs AND g.member_id NOT IN two`, both, jsonList(theirs))
	return o, err
}

// recordEmails are the addresses on every member's record, as the member_email view writes them.
const recordEmails = `SELECT m.person_id, lower(trim(e.value, char(9,10,13,32))) AS email FROM members_mirror m,
 json_each(json_array(m.uw_email, json_extract(m.record_json, '$.cs_email'), json_extract(m.record_json, '$.personal_email'))) e WHERE e.value IS NOT NULL`

// dropDecided takes out of both what D1's records decide by themselves, once D1 has the merge or its
// undo: an address on a third member's record that is another member's now, or nobody's because two
// have it, with the visits under it, and an officer account that has such an address, or another of a
// third member. The next sync would do the same. An address that somebody has only because it is
// confirmed for them isn't decided there, and neither is an account that changes by one.
func (q *Queries) dropDecided(ctx context.Context, both string, was, is mergeOwned) error {
	var two, open []string
	if err := json.Unmarshal([]byte(both), &two); err != nil {
		return err
	}
	changed := map[string]bool{}
	for _, o := range []mergeOwned{was, is} {
		for e := range o.emails {
			if was.emails[e].person != is.emails[e].person && !changed[e] {
				changed[e] = true
				if !is.emails[e].alias() {
					open = append(open, e)
				}
			}
		}
	}
	decided, err := q.textSet(ctx, `SELECT DISTINCT value FROM json_each(?1)
	 WHERE value IN (SELECT email FROM (`+recordEmails+`) WHERE person_id NOT IN (SELECT value FROM json_each(?2)))`, jsonList(open), both)
	if err != nil {
		return err
	}
	drop, keep := map[string]bool{}, map[string]bool{}
	for _, w := range is.written {
		of, owned := is.emails[w[1]]
		drop[w[0]] = drop[w[0]] || decided[w[1]] || owned && !slices.Contains(two, of.person)
		keep[w[0]] = keep[w[0]] || of.alias() && changed[w[1]]
	}
	account := func(id, _ string) bool { return drop[id] && !keep[id] }
	for _, o := range []mergeOwned{was, is} {
		maps.DeleteFunc(o.emails, func(e string, _ emailOwner) bool { return decided[e] })
		maps.DeleteFunc(o.officers, account)
		maps.DeleteFunc(o.paused, account)
		maps.DeleteFunc(o.visits, func(key, _ string) bool {
			_, email, _ := strings.Cut(key, "/")
			return decided[email]
		})
	}
	return nil
}

// checkOwners compares that with before a merge or its undo. fine says which changes of a thing's
// member ("" for none) are only between the two members (both). gains, for a merge, is the member who
// also gets what was nobody's because both records had it, if nobody else claims it in any way.
// made: D1 has it already, see dropDecided.
func (q *Queries) checkOwners(ctx context.Context, both string, was mergeOwned, made bool, fine func(from, to string) bool, gains *string) error {
	is, err := q.mergeOwners(ctx, both)
	if err != nil {
		return err
	}
	if made {
		if err := q.dropDecided(ctx, both, was, is); err != nil {
			return err
		}
	}
	var things mergeThings
	if err := json.Unmarshal([]byte(both), &things.both); err != nil {
		return err
	}
	gained := []string{}
	compare := func(kind, key, from, to string) {
		switch {
		case fine(from, to):
		case from != "" || gains == nil || to != *gains:
			things.add(kind, key, from, to)
		default:
			gained = append(gained, key)
		}
	}
	for email, of := range is.emails {
		compare("address", email, was.emails[email].person, of.person)
	}
	for email, of := range was.emails {
		if _, still := is.emails[email]; !still {
			compare("address", email, of.person, "")
		}
	}
	for id, member := range is.officers {
		compare("officer", id, was.officers[id], member)
	}
	for id, member := range was.officers {
		if _, still := is.officers[id]; !still {
			compare("officer", id, member, "")
		}
	}
	pauses := maps.Clone(was.paused)
	maps.Copy(pauses, is.paused)
	for id := range pauses {
		before, had := was.paused[id]
		if now, has := is.paused[id]; had != has || before != now {
			things.add("officer", id)
		}
	}
	if len(gained) > 0 {
		// Also a claim that was too weak to count, and that of a member who was removed: before D1 has it.
		others, err := q.OtherEmailHolders(ctx, *gains)
		if err != nil {
			return err
		}
		for _, h := range others {
			if (!made || !h.Removed) && slices.Contains(gained, emailKey(h.Email)) {
				things.add("address", emailKey(h.Email))
			}
		}
	}
	// The next sync would take these visits from another member. One that was there before is not the
	// merge's doing: a member who was removed keeps theirs.
	for key, member := range is.visits {
		if _, before := was.visits[key]; !before {
			_, email, _ := strings.Cut(key, "/")
			things.add("visit", email, member)
		}
	}
	return things.err()
}

// mergeThings collects what a merge would change of somebody else.
type mergeThings struct {
	both []string // the two members
	list []MergeThing
}

// add notes a thing once, with the first of these members who is neither of the two.
func (t *mergeThings) add(kind, key string, members ...string) {
	thing := MergeThing{Kind: kind, Key: key}
	for _, id := range members {
		if thing.PersonID == "" && id != "" && !slices.Contains(t.both, id) {
			thing.PersonID = id
		}
	}
	if !slices.ContainsFunc(t.list, func(o MergeThing) bool { return o.Kind == kind && o.Key == key }) {
		t.list = append(t.list, thing)
	}
}

func (t *mergeThings) err() error {
	if len(t.list) == 0 {
		return nil
	}
	slices.SortFunc(t.list, func(a, b MergeThing) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Key, b.Key))
	})
	return &MergeAffects{t.list}
}
