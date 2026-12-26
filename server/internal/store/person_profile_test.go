package store

import (
	"errors"
	"reflect"
	"testing"
)

func (e *peopleEnv) merges(person string) []PersonMerge {
	e.t.Helper()
	out, err := e.db.Read().PersonMerges(e.ctx, person)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *peopleEnv) undo(id string) (MergeUndone, error) {
	by := "u-priya"
	var res MergeUndone
	err := e.db.Write(e.ctx, func(q *Queries) (err error) {
		res, err = q.UndoMerge(e.ctx, id, AuditEntry{ActorUserID: &by, CreatedAt: 9000})
		return err
	})
	return res, err
}

func (e *peopleEnv) mustUndo(person string) MergeUndone {
	e.t.Helper()
	list := e.merges(person)
	if len(list) != 1 || list[0].Blocked != "" {
		e.t.Fatalf("merges %+v", list)
	}
	res, err := e.undo(list[0].ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

const rowOwners = `SELECT event_id, email, coalesce(member_id, 'attendee'), approval_status, registered_at, checked_in_at, match FROM event_guests ORDER BY event_id, member_id IS NULL, email`

// The visits go back as they were, the address is forgotten, and nobody is asked again.
func TestUndoMergePutsEverythingBack(t *testing.T) {
	t.Parallel()
	e := wrongYes(t)
	e.exec(`INSERT INTO luma_guests(event_id,guest_id,email,status,member_id,updated_at) VALUES('ev-2','g3','jlee@mail.example','approved','m-jo',1)`)
	var attendee string
	if err := e.db.R.QueryRow(`SELECT entity_id FROM audit_log WHERE action = 'attendee.merged'`).Scan(&attendee); err != nil {
		t.Fatal(err)
	}
	list := e.merges("m-jo")
	if len(list) != 1 || list[0].Email != "jlee@mail.example" || *list[0].Name != "Jordan Lee" || *list[0].By != "u-priya" || list[0].Events != 2 || list[0].Blocked != "" {
		t.Fatalf("merges %+v", list)
	}
	res := e.mustUndo("m-jo")
	if res.AttendeeID != attendee || res.MemberID != "" || res.Events != 2 {
		t.Errorf("undone %+v, want attendee %s", res, attendee)
	}
	back := []string{
		"ev-1|jordan@uw.example|m-jo|declined|100|-|email",
		"ev-1|jlee@mail.example|attendee|approved|10|50|none",
		"ev-2|jlee@mail.example|attendee|approved|-|60|none",
	}
	e.want("rows", back, rowOwners)
	e.want("the attendee", []string{attendee + "|jlee@mail.example|Jordan Lee"}, `SELECT id, email, name FROM attendees`)
	e.want("address, review, luma", []string{"0|rejected|-"}, `SELECT (SELECT count(*) FROM member_emails), (SELECT status FROM match_reviews), (SELECT member_id FROM luma_guests)`)
	e.want("no address or name in the new entry", []string{"attendee|u-priya|0"},
		`SELECT entity_type, actor_user_id, instr(coalesce(before_json,'') || coalesce(after_json,''), 'mail') + instr(coalesce(before_json,'') || coalesce(after_json,''), 'Jordan') FROM audit_log WHERE action = 'attendee.unmerged'`)
	e.merge() // the next sync changes nothing
	e.want("rows after a sync", back, rowOwners)
	if len(e.pending()) != 0 || len(e.merges("m-jo")) != 0 {
		t.Errorf("asked again %v, or listed again %v", e.pending(), e.merges("m-jo"))
	}
	if _, err := e.undo(list[0].ID); !errors.Is(err, ErrDecided) {
		t.Errorf("twice: %v", err)
	}
	e.counts("ev-1", 1, 1, 1, 1)
}

// Imports after the yes: a check-in on a moved visit, and an event nobody had then.
func TestUndoMergeKeepsWhatArrivedSince(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-jo", "Jordan", "Lee", "jordan@uw.example", "")
	e.attach("ev-1", guest("jlee@mail.example", "Jordan Lee", "g1", 0))
	if err := e.decide(e.pending()[0].ID, true); err != nil {
		t.Fatal(err)
	}
	e.attach("ev-1", guest("jlee@mail.example", "Jordan Lee", "g1", 70), guest("jordan@uw.example", "Jordan Lee", "g2", 80))
	e.attach("ev-3", guest("jlee@mail.example", "Jordan Lee", "g3", 90), guest("jordan@uw.example", "Jordan Lee", "g4", 0))
	if res := e.mustUndo("m-jo"); res.Events != 2 {
		t.Errorf("events %d", res.Events)
	}
	e.want("rows", []string{
		"ev-1|jordan@uw.example|m-jo|approved|-|80|email", "ev-1|jlee@mail.example|attendee|approved|-|70|none",
		"ev-3|jordan@uw.example|m-jo|approved|-|-|email", "ev-3|jlee@mail.example|attendee|approved|-|90|none",
	}, rowOwners)
	// The address is a guest's from now on.
	e.attach("ev-2", guest("jlee@mail.example", "Jordan Lee", "g5", 0))
	e.want("a later import", []string{"1|0"}, `SELECT count(*), (SELECT count(*) FROM match_reviews WHERE status = 'pending') FROM event_guests WHERE event_id = 'ev-2' AND attendee_id IS NOT NULL`)
}

func TestUndoMergeSaysWhyItCannot(t *testing.T) {
	t.Parallel()
	t.Run("the address is on their record", func(t *testing.T) {
		e := wrongYes(t)
		e.memberCS("m-jo", "Jordan", "Lee", "jordan@uw.example", "", "jlee@mail.example", "2025-01-01")
		e.merge()
		list := e.merges("m-jo")
		if len(list) != 1 || list[0].Blocked != MergeOnRecord {
			t.Fatalf("merges %+v", list)
		}
		if _, err := e.undo(list[0].ID); !errors.Is(err, ErrMergeBlocked) {
			t.Errorf("undo: %v", err)
		}
		// Corrected, it can be undone.
		e.memberCS("m-jo", "Jordan", "Lee", "jordan@uw.example", "", "", "2025-01-01")
		e.merge()
		e.mustUndo("m-jo")
	})
	t.Run("a record gave it, and was corrected", func(t *testing.T) {
		e := newPeopleEnv(t)
		e.attach("ev-1", guest("sam@mail.example", "Sam Ray", "g1", 5))
		e.member("m-jo", "Jordan", "Lee", "jordan@uw.example", "sam@mail.example")
		e.merge()
		if list := e.merges("m-jo"); len(list) != 1 || list[0].Blocked != MergeOnRecord {
			t.Fatalf("merges %+v", list)
		}
		e.member("m-jo", "Jordan", "Lee", "jordan@uw.example", "")
		e.merge()
		e.mustUndo("m-jo")
		e.want("rows", []string{"ev-1|sam@mail.example|attendee|approved|-|5|none"}, rowOwners)
	})
	t.Run("they were removed", func(t *testing.T) {
		e := wrongYes(t)
		e.exec(`DELETE FROM members_mirror`)
		if list := e.merges("m-jo"); len(list) != 1 || list[0].Blocked != MergeMemberAway {
			t.Fatalf("merges %+v", list)
		}
	})
	t.Run("the visits went to someone else", func(t *testing.T) {
		e := wrongYes(t)
		e.memberCS("m-jo2", "Jordan", "Lee", "", "", "jlee@mail.example", "2026-12-01")
		e.merge()
		if list := e.merges("m-jo"); len(list) != 1 || list[0].Blocked != MergeMovedOn {
			t.Fatalf("merges %+v", list)
		}
	})
	t.Run("the entry was erased", func(t *testing.T) {
		e := wrongYes(t)
		id := e.merges("m-jo")[0].ID
		e.exec(`INSERT INTO audit_log(id,action,entity_type,entity_id,after_json,created_at) VALUES('del','member.deleted','member','m-x',json_object('alsoBlanked',json_array(?)),1)`, id)
		e.exec(`UPDATE audit_log SET before_json = NULL, after_json = NULL WHERE id = ?`, id)
		if list := e.merges("m-jo"); len(list) != 0 {
			t.Errorf("merges %+v", list)
		}
		if _, err := e.undo(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("undo: %v", err)
		}
	})
}

// The address is another member's by now, and no sync has moved the visits yet.
func TestUndoMergeGivesVisitsToTheNewOwner(t *testing.T) {
	t.Parallel()
	e := wrongYes(t)
	e.memberCS("m-jo2", "Jordan", "Lee", "", "", "jlee@mail.example", "2026-12-01")
	res := e.mustUndo("m-jo")
	if res.MemberID != "m-jo2" || res.AttendeeID != "" || res.Events != 2 {
		t.Errorf("undone %+v", res)
	}
	e.want("rows", []string{"ev-1|m-jo|declined|-", "ev-1|m-jo2|approved|50", "ev-2|m-jo2|approved|60"},
		`SELECT event_id, member_id, approval_status, checked_in_at FROM event_guests ORDER BY event_id, member_id`)
	e.want("what moved is in the log", []string{"merge_undone|m-jo2"}, `SELECT json_extract(after_json,'$.cause'), json_extract(after_json,'$.memberId') FROM audit_log WHERE action = 'attendance.moved'`)
	e.want("no attendee", []string{"0"}, `SELECT count(*) FROM attendees`)
}

// Someone who had left held the address before the yes took it over.
func TestUndoMergeReturnsTheAddressToItsHolder(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-jo", "Jordan", "Lee", "jordan@uw.example", "")
	e.exec(`INSERT INTO member_emails(email,person_id,confirmed_by,confirmed_at) VALUES('jlee@mail.example','m-old','u-priya',77)`)
	e.attach("ev-1", guest("jlee@mail.example", "Jordan Lee", "g1", 5))
	if err := e.decide(e.pending()[0].ID, true); err != nil {
		t.Fatal(err)
	}
	e.mustUndo("m-jo")
	e.want("the holder", []string{"jlee@mail.example|m-old|u-priya|77"}, `SELECT email, person_id, confirmed_by, confirmed_at FROM member_emails`)
}

func TestPersonEventsAreOnePersonsTimeline(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-jo", "Jordan", "Lee", "jordan@uw.example", "")
	e.exec(`UPDATE users SET email = 'jordan@uw.example' WHERE id = 'u-priya'`)
	e.exec(`INSERT INTO event_host_officers(event_id,user_id) VALUES('ev-3','u-priya')`)
	declined := "declined"
	no := guest("jordan@uw.example", "Jordan Lee", "g3", 0)
	no.ApprovalStatus = &declined
	e.attach("ev-1", guest("jordan@uw.example", "Jordan Lee", "g1", 50))
	e.attach("ev-2", guest("jordan@uw.example", "Jordan Lee", "g2", 0), guest("sam@mail.example", "Sam Ray", "g4", 9))
	e.attach("ev-3", no)
	e.write(func(q *Queries) error {
		return q.InsertEvent(e.ctx, Event{ID: "ev-0", Name: "Draft", StartsAt: "2026-11-09T18:00:00-08:00", Status: "draft"})
	})
	e.attach("ev-0", guest("jordan@uw.example", "Jordan Lee", "g9", 0))
	accounts := []string{}
	read := func(emails ...string) (out []PersonEvent) {
		t.Helper()
		onRecord, err := e.db.Read().MemberIDsByEmail(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		out, err = e.db.Read().PersonEvents(e.ctx, "member", "m-jo", emails, accounts, onRecord)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	short := func(list []PersonEvent) (out []string) {
		for _, v := range list {
			s := v.ID
			for _, f := range []struct {
				on  bool
				tag string
			}{{v.RSVP, " rsvp"}, {v.Attended, " attended"}, {v.Hosted, " hosted"}, {v.CheckIns, " checkins"}} {
				if f.on {
					s += f.tag
				}
			}
			out = append(out, s)
		}
		return out
	}
	want := []string{"ev-3 hosted", "ev-2 rsvp checkins", "ev-1 rsvp attended checkins"}
	if got := short(read()); !reflect.DeepEqual(got, want) {
		t.Errorf("events\n got %q\nwant %q", got, want)
	}
	// Removed: the record is gone from the mirror, so an officer's hosting is found by their accounts.
	e.exec(`DELETE FROM members_mirror`)
	accounts = []string{"u-priya"}
	if got := short(read("jordan@uw.example")); !reflect.DeepEqual(got, want) {
		t.Errorf("removed\n got %q\nwant %q", got, want)
	}
}

func TestMergedAttendeesForwardToTheirMember(t *testing.T) {
	t.Parallel()
	e := wrongYes(t)
	var attendee string
	if err := e.db.R.QueryRow(`SELECT entity_id FROM audit_log WHERE action = 'attendee.merged'`).Scan(&attendee); err != nil {
		t.Fatal(err)
	}
	if to, err := e.db.Read().MergedInto(e.ctx, attendee); err != nil || to != "m-jo" {
		t.Errorf("merged into %q, %v", to, err)
	}
	if _, err := e.db.Read().MergedInto(e.ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("nobody: %v", err)
	}
}

// After an Undo the guest is somebody else, with the member's name: Delete leaves them alone, as
// after a plain "Not them".
func TestDeleteAfterUndoLeavesTheGuest(t *testing.T) {
	t.Parallel()
	guests := []string{"ev-1|jlee@mail.example|Jordan Lee|50", "ev-2|jlee@mail.example|Jordan Lee|60"}
	const theirs = `SELECT event_id, email, name, checked_in_at FROM event_guests WHERE attendee_id IS NOT NULL ORDER BY event_id`
	former := func(e *peopleEnv) []string {
		out, err := e.db.Read().MemberAuditEmails(e.ctx, "m-jo", 0)
		if err != nil {
			e.t.Fatal(err)
		}
		return out
	}
	check := func(t *testing.T, e *peopleEnv, p *ErasePlan) {
		t.Helper()
		if len(p.Visits) != 1 || len(p.Kept) != 0 {
			t.Errorf("plan: %+v %+v", p.Visits, p.Kept)
		}
		e.want("the guest", guests, theirs)
		e.want("the attendee", []string{"jlee@mail.example|Jordan Lee"}, `SELECT email, name FROM attendees`)
		e.want("only the member is never imported again", []string{"g1"}, `SELECT luma_guest_id FROM erased_guests`)
		e.want("the survey answer", []string{"jlee@mail.example"}, `SELECT email FROM reflections`)
	}
	trace := MemberTrace{PersonID: "m-jo", Own: []string{"jordan@uw.example"}, Record: []string{"jordan@uw.example"}, Names: []string{"Jordan Lee"}}

	t.Run("a member", func(t *testing.T) {
		e := wrongYes(t)
		e.mustUndo("m-jo")
		tr := trace
		if tr.Former = former(e); len(tr.Former) != 1 {
			t.Fatalf("former %v", tr.Former)
		}
		check(t, e, e.erase(tr))
	})
	t.Run("once on their record", func(t *testing.T) {
		e := wrongYes(t)
		e.mustUndo("m-jo")
		// A version that an undone removal took still has it.
		tr := trace
		tr.Own, tr.Former = []string{"jordan@uw.example", "jlee@mail.example"}, former(e)
		check(t, e, e.erase(tr))
	})
	t.Run("30 days", func(t *testing.T) {
		e := wrongYes(t)
		e.mustUndo("m-jo")
		tr := trace
		tr.Former = former(e)
		e.write(func(q *Queries) error {
			if err := q.DeleteMember(e.ctx, "m-jo"); err != nil {
				return err
			}
			return q.SettleAttendance(e.ctx, tr, 2500)
		})
		e.want("after the 30 days", guests, theirs)
		check(t, e, e.erase(MemberTrace{PersonID: "m-jo", Former: former(e), Settled: true}))
	})
	t.Run("on their record again", func(t *testing.T) {
		e := wrongYes(t)
		e.mustUndo("m-jo")
		e.memberCS("m-jo", "Jordan", "Lee", "jordan@uw.example", "", "jlee@mail.example", "2025-01-01")
		e.merge()
		tr := trace
		tr.Own = []string{"jordan@uw.example", "jlee@mail.example"}
		tr.Record = tr.Own
		e.erase(tr)
		e.want("it was theirs after all", []string{"0|0"}, `SELECT (SELECT count(*) FROM event_guests WHERE name IS NOT NULL), (SELECT count(*) FROM attendees)`)
	})
}
