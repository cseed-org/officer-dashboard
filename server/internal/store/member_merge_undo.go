package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"officerdashboard/internal/cloudflare"
)

// Taking back the dashboard's side of a member merge (member_merge_move.go). A row goes back to what
// it was only while it is what the merge made of it. One that somebody has changed since stays, and
// is in the list that an officer sees before they confirm the undo.

// ErrMergeEdited means the potential alum mark was changed since the merge. It has one note, so
// neither the old marks nor the new one can be put on both members.
var ErrMergeEdited = errors.New("the alum mark was edited since the member merge")

// MergeBack is the undo of a merge as D1 has it.
type MergeBack struct {
	// Merged is the kept record as the merge left it, Kept and Extra are the two as they are now.
	Merged, Kept, Extra cloudflare.Person
	// Submissions are all of both, each with its owner.
	Submissions []cloudflare.Submission
	By          *string // who asked for it, for the log; nil when nobody did just now
	Now         int64
	// Made: D1 has the undo already. An address that it now has on two records is nobody's, as
	// after any sync, also when it was somebody else's in the meantime.
	Made bool
	// Moved is what MoveMerged returned.
	Moved MergeLocal
}

// MergeStay is something the undo doesn't put back as it was: a row of a section of MergeLocal. It
// stays with the kept member, but for ToExtra. A key can have an address in it, so never log it.
type MergeStay struct {
	Section, Key string
	// Unclear: a visit that can't be shown to be one member's. Otherwise somebody changed the row.
	Unclear bool
	// ToExtra: an unclear visit that goes to the extra member, who has its address after the undo.
	ToExtra bool
}

type mergeBack struct {
	*Queries
	MergeBack
	now   map[string]map[string]json.RawMessage
	stays []MergeStay
}

// MoveBack gives each member back what was theirs, and returns what it couldn't, sorted. The caller
// has the write transaction.
func (q *Queries) MoveBack(ctx context.Context, m MergeBack) ([]MergeStay, error) {
	b := &mergeBack{Queries: q, MergeBack: m}
	both := jsonList([]string{m.Kept.ID, m.Extra.ID})
	emails := memberKeys(m.Merged, m.Kept, m.Extra)
	for _, name := range []string{"confirmed", "reviews", "attendees"} {
		s, _, err := m.Moved.Section(name)
		if err != nil {
			return nil, err
		}
		for key, raw := range s.Original {
			row := struct{ Email string }{key} // a confirmed address is its own key
			if err := json.Unmarshal(raw, &row); err != nil {
				return nil, err
			}
			emails = append(emails, row.Email)
		}
	}
	owners, err := q.mergeOwners(ctx, both)
	if err != nil {
		return nil, err
	}
	if b.now, err = q.mergeRowsNow(ctx, both, jsonList(emails)); err != nil {
		return nil, err
	}
	if err := q.saveRecords(ctx, both, m.Submissions, m.Kept, m.Extra); err != nil {
		return nil, err
	}
	for _, step := range []func(context.Context) error{b.rows, b.visits, b.answers, q.settleOfficerLinks} {
		if err := step(ctx); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(b.stays, func(x, y MergeStay) int {
		return cmp.Or(cmp.Compare(x.Section, y.Section), cmp.Compare(x.Key, y.Key))
	})
	if m.Made {
		if err := b.allowTies(ctx, both, owners); err != nil {
			return nil, err
		}
	}
	ours := []string{m.Kept.ID, m.Extra.ID, ""}
	return b.stays, q.checkOwners(ctx, both, owners, func(from, to string) bool {
		return from == to || slices.Contains(ours[:2], from) && slices.Contains(ours, to) || from == "" && slices.Contains(ours, to)
	}, nil)
}

// allowTies takes out of what was somebody else's the addresses that are nobody's now because one
// of the two members has them too, and the officer accounts that were theirs by such an address.
func (b *mergeBack) allowTies(ctx context.Context, both string, was mergeOwned) error {
	is, err := b.mergeOwners(ctx, both)
	if err != nil {
		return err
	}
	tied := slices.DeleteFunc(memberKeys(b.Kept, b.Extra), func(e string) bool { return was.emails[e] == "" || is.emails[e] != "" })
	accounts, err := b.texts(ctx, `SELECT user_id FROM officer_address WHERE email IN (SELECT value FROM json_each(?))`, jsonList(tied))
	if err != nil {
		return err
	}
	for _, e := range tied {
		delete(was.emails, e)
	}
	for _, id := range accounts {
		if is.officers[id] == "" {
			delete(was.officers, id)
		}
	}
	return nil
}

func (b *mergeBack) stay(section, key string, unclear bool) {
	b.stays = append(b.stays, MergeStay{Section: section, Key: key, Unclear: unclear})
}

func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

func isNull(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }

// restore runs fn for every row of a section that is still as the merge left it, with the row from
// before (JSON null: there was none). fn returns how many rows it changed; with none, something else
// has the place, and the row counts as changed since. Rows the merge deleted come last: their place
// may be free only then.
func (b *mergeBack) restore(section string, fn func(key, was string) (int, error)) error {
	s, _, err := b.Moved.Section(section)
	if err != nil {
		return err
	}
	keys := slices.Sorted(maps.Keys(s.Original))
	slices.SortStableFunc(keys, func(x, y string) int {
		return map[bool]int{true: 1}[isNull(s.Intended[x])] - map[bool]int{true: 1}[isNull(s.Intended[y])]
	})
	for _, key := range keys {
		was, made, is := s.Original[key], s.Intended[key], b.now[section][key]
		if is == nil {
			is = json.RawMessage("null")
		}
		if sameJSON(was, made) || sameJSON(is, was) {
			continue
		}
		n := 0
		if sameJSON(is, made) {
			if n, err = fn(key, string(was)); err != nil {
				return err
			}
		}
		if n == 0 {
			b.stay(section, key, false)
		}
	}
	return nil
}

// put is a restore that runs one statement: ?1 is the key and ?2 the row from before.
func (b *mergeBack) put(ctx context.Context, section, update, insert string) error {
	s, _, err := b.Moved.Section(section)
	if err != nil {
		return err
	}
	return b.restore(section, func(key, was string) (int, error) {
		query := update
		if isNull(s.Intended[key]) {
			query = insert
		}
		return b.execCount(ctx, query, key, was)
	})
}

// rows puts back all but visits and what hangs on them.
func (b *mergeBack) rows(ctx context.Context) error {
	if err := b.restore("confirmed", func(email, was string) (int, error) {
		if was == "null" {
			return b.execCount(ctx, `DELETE FROM member_emails WHERE email=?`, email)
		}
		return b.execCount(ctx, `UPDATE member_emails SET person_id=json_extract(?2,'$.member') WHERE email=?1`, email, was)
	}); err != nil {
		return err
	}
	edited := len(b.stays)
	if err := b.restore("alum", func(id, was string) (int, error) {
		if was == "null" {
			return b.execCount(ctx, `DELETE FROM member_flags WHERE person_id=?`, id)
		}
		return b.execCount(ctx, `INSERT OR REPLACE INTO member_flags(person_id,potential_alum_at,potential_alum_by,note,name)
		 VALUES(?1,json_extract(?2,'$.at'),json_extract(?2,'$.by'),json_extract(?2,'$.note'),json_extract(?2,'$.name'))`, id, was)
	}); err != nil {
		return err
	}
	if len(b.stays) > edited {
		return ErrMergeEdited
	}
	if err := b.put(ctx, "builders", `UPDATE buildspace_launchpad_people SET member_id=json_extract(?2,'$.member') WHERE id=?1`, ""); err != nil {
		return err
	}
	if err := b.put(ctx, "links", `UPDATE officer_links SET person_id=json_extract(?2,'$.member'),join_date=json_extract(?2,'$.joined'),paused=json_extract(?2,'$.paused'),
	 paused_at=json_extract(?2,'$.pausedAt'),revision=`+newRevision+` WHERE user_id=?1`, ""); err != nil {
		return err
	}
	// A link made or changed since stays with the kept member, whose join date may go back.
	if err := b.Exec(ctx, `UPDATE officer_links SET join_date=?1,revision=`+newRevision+` WHERE person_id=?2 AND join_date=?3 AND ?1<>?3 AND paused IS NOT 'registered_again'`,
		b.Kept.JoinDate, b.Kept.ID, b.Merged.JoinDate); err != nil {
		return err
	}
	if err := b.put(ctx, "dismissals", `UPDATE OR IGNORE duplicate_dismissals SET a_id=json_extract(?2,'$.a'),b_id=json_extract(?2,'$.b') WHERE id=?1`,
		`INSERT OR IGNORE INTO duplicate_dismissals(id,pair,a_id,b_id,reason,decided_by,decided_at) SELECT ?1,json_extract(?2,'$.pair'),json_extract(?2,'$.a'),json_extract(?2,'$.b'),
		 json_extract(?2,'$.reason'),(SELECT id FROM users WHERE id=json_extract(?2,'$.by')),json_extract(?2,'$.at')
		 WHERE NOT EXISTS (SELECT 1 FROM audit_log WHERE entity_type='member' AND action='member.deleted' AND entity_id IN (json_extract(?2,'$.a'),json_extract(?2,'$.b')))`); err != nil {
		return err
	}
	return b.restore("merged", func(key, was string) (int, error) {
		if was == "null" {
			return b.execCount(ctx, `DELETE FROM merged_members WHERE old_id||'/'||old_joined=?`, key)
		}
		return b.execCount(ctx, `UPDATE merged_members SET person_id=json_extract(?2,'$.member'),person_joined=json_extract(?2,'$.joined') WHERE old_id||'/'||old_joined=?1`, key, was)
	})
}

// forgiveSyncs takes a question about a guest as untouched when only a sync changed it: it closes one
// that has no reason any more, and drops the guest once they have no visits.
func (b *mergeBack) forgiveSyncs() error {
	s, _, err := b.Moved.Section("reviews")
	if err != nil {
		return err
	}
	for id, made := range s.Intended {
		var was, is map[string]any
		if isNull(made) || b.now["reviews"][id] == nil {
			continue
		}
		if err := errors.Join(json.Unmarshal(made, &was), json.Unmarshal(b.now["reviews"][id], &is)); err != nil {
			return err
		}
		is["attendee"] = was["attendee"]
		if was["status"] == "pending" && is["status"] == "superseded" && is["by"] == nil {
			is["status"], is["at"] = was["status"], was["at"]
		}
		if reflect.DeepEqual(was, is) {
			b.now["reviews"][id] = made
		}
	}
	return nil
}

// answers puts back the questions about guests, once the guests are there again, and Luma's list.
func (b *mergeBack) answers(ctx context.Context) error {
	if err := b.forgiveSyncs(); err != nil {
		return err
	}
	if err := b.put(ctx, "reviews", `UPDATE OR IGNORE match_reviews SET candidate_person_id=json_extract(?2,'$.member'),attendee_id=(SELECT id FROM attendees WHERE id=json_extract(?2,'$.attendee')),
	 status=json_extract(?2,'$.status'),decided_by=(SELECT id FROM users WHERE id=json_extract(?2,'$.by')),decided_at=json_extract(?2,'$.at') WHERE id=?1`,
		`INSERT OR IGNORE INTO match_reviews(id,attendee_id,email,guest_name,candidate_person_id,reason,status,decided_by,decided_at,batch_id,created_at)
		 VALUES(?1,(SELECT id FROM attendees WHERE id=json_extract(?2,'$.attendee')),json_extract(?2,'$.email'),json_extract(?2,'$.name'),json_extract(?2,'$.member'),json_extract(?2,'$.reason'),
		 json_extract(?2,'$.status'),(SELECT id FROM users WHERE id=json_extract(?2,'$.by')),json_extract(?2,'$.at'),(SELECT id FROM import_batches WHERE id=json_extract(?2,'$.batch')),json_extract(?2,'$.created'))`); err != nil {
		return err
	}
	// Luma's list follows the addresses, so a change since is nobody's decision.
	listed := len(b.stays)
	if err := b.put(ctx, "luma", `UPDATE luma_guests SET member_id=json_extract(?2,'$.member') WHERE event_id=substr(?1,1,instr(?1,'/')-1) AND guest_id=substr(?1,instr(?1,'/')+1)`, ""); err != nil {
		return err
	}
	b.stays = b.stays[:listed]
	if err := b.Exec(ctx, `UPDATE luma_guests SET member_id=?1 WHERE member_id=?2 AND lower(trim(email)) IN (SELECT email FROM member_email WHERE person_id=?1)`, b.Extra.ID, b.Kept.ID); err != nil {
		return err
	}
	// A guest who was asked about is so again only while the question is open.
	s, _, err := b.Moved.Section("guests")
	if err != nil {
		return err
	}
	for id, raw := range s.Original {
		if !strings.Contains(string(raw), `"name_pending"`) {
			continue
		}
		if err := b.Exec(ctx, `UPDATE event_guests SET match=CASE WHEN EXISTS (SELECT 1 FROM match_reviews r WHERE r.attendee_id=event_guests.attendee_id AND r.status='pending') THEN 'name_pending' ELSE 'none' END
		 WHERE id=? AND attendee_id IS NOT NULL`, id); err != nil {
			return err
		}
	}
	return nil
}
