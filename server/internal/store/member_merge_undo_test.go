package store

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/cloudflare"
)

// Taking back a merge: whatever nobody touched is as it was, and what somebody changed since stays.

func (l *moveLab) back(moved MergeLocal) MergeBack {
	b := MergeBack{By: l.move.By, Now: 7000, Merged: l.move.Kept, Kept: l.move.WasKept, Extra: l.move.WasExtra, Moved: moved}
	for _, row := range l.rows(`SELECT submission_id, person_id, payload_json, received_at FROM members_submissions_mirror WHERE person_id IN ('m-kept','m-extra')`) {
		f := strings.Split(row, "|")
		s := cloudflare.Submission{ID: f[0], PersonID: f[1], Payload: f[2], ReceivedAt: f[3]}
		if strings.HasPrefix(s.ID, "extra-") {
			s.PersonID = "m-extra"
		}
		b.Submissions = append(b.Submissions, s)
	}
	return b
}

// undone takes the merge back, after a trial that says the same and changes nothing.
func (l *moveLab) undone(moved MergeLocal) []MergeStay {
	l.t.Helper()
	l.write(func(*Queries) error { return nil })
	b, before := l.back(moved), l.dump()
	var tried, stays []MergeStay
	l.write(func(q *Queries) error {
		return q.Trial(l.ctx, func() (err error) { tried, err = q.MoveBack(l.ctx, b); return err })
	})
	if after := l.dump(); after != before {
		l.t.Fatalf("the trial left something:\n%s\nwas\n%s", after, before)
	}
	l.write(func(q *Queries) (err error) { stays, err = q.MoveBack(l.ctx, b); return err })
	if !slices.Equal(tried, stays) {
		l.t.Errorf("the trial said %v, and it was %v", tried, stays)
	}
	return stays
}

func (l *moveLab) notUndone(moved MergeLocal, want error) {
	l.t.Helper()
	l.write(func(*Queries) error { return nil })
	before := l.dump()
	if err := l.db.Write(l.ctx, func(q *Queries) error { _, err := q.MoveBack(l.ctx, l.back(moved)); return err }); !errors.Is(err, want) {
		l.t.Errorf("got %v, want %v", err, want)
	}
	if l.dump() != before {
		l.t.Error("something changed")
	}
}

func (l *moveLab) stayed(stays []MergeStay, want ...string) {
	l.t.Helper()
	got := []string{}
	for _, s := range stays {
		got = append(got, s.Section+map[bool]string{true: "?"}[s.Unclear]+map[bool]string{true: ">"}[s.ToExtra])
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		l.t.Errorf("stayed %v, want %v", stays, want)
	}
}

// settled is the dump without what only counts up or logs, and with every link's revision left out.
func (l *moveLab) settled() string {
	l.t.Helper()
	out := []string{}
	for _, line := range strings.Split(l.dump(), "\n") {
		table, _, _ := strings.Cut(line, " ")
		if !slices.Contains([]string{"audit_log", "members_generation", "officer_link_changes", "officer_links", "officer_links_check"}, table) {
			out = append(out, line)
		}
	}
	return regexp.MustCompile(`updated_at\S*`).ReplaceAllString(strings.Join(out, "\n"), "") + strings.Join(l.rows(`SELECT user_id, person_id, join_date, linked_by, linked_at, paused FROM officer_links ORDER BY 1`), "\n")
}

func TestMergeUndoPutsEverythingBack(t *testing.T) {
	t.Parallel()
	l := newMoveLab(t)
	l.exec(`INSERT INTO members_submissions_mirror VALUES('f-kept','m-kept','{}','1'),('extra-1','m-extra','{}','2'),('f-third','m-third','{}','4')`)
	l.move.Submissions = []cloudflare.Submission{{ID: "f-kept", PersonID: "m-kept", Payload: "{}", ReceivedAt: "1"}, {ID: "extra-1", PersonID: "m-kept", Payload: "{}", ReceivedAt: "2"}}
	l.exec(`INSERT INTO member_emails VALUES('old@mail.example','m-extra','u-priya',7),('mine@mail.example','m-kept',NULL,8)`)
	l.exec(`INSERT INTO member_flags VALUES('m-kept',1,'u-priya','a <b> & c',NULL),('m-extra',2,'u-other','theirs',NULL)`)
	l.exec(`INSERT OR IGNORE INTO buildspace_launchpad_cohorts(id,name,starts_on,created_at,updated_at) VALUES('c-1','Test','2026-01-01',1,1)`)
	l.exec(`INSERT INTO buildspace_launchpad_projects(id,name,track,stage,updated_at,cohort_id) VALUES('p-1','Lamp','Software','Building',1,'c-1')`)
	l.exec(`INSERT INTO buildspace_launchpad_people(id,name,member_id,project_id,joined_on,cohort_id) VALUES('b-1','Rowan','m-extra','p-1','2026-01-01','c-1')`)
	l.exec(`INSERT INTO duplicate_dismissals VALUES('d-1','officer_member','u-priya','m-extra','name',NULL,1),('d-2','officer_member','u-x','m-extra','name',NULL,1),('d-3','officer_member','u-x','m-kept','name',NULL,2),
	 ('d-4','members','m-extra','m-kept','name',NULL,1),('d-5','members','m-extra','m-third','name',NULL,1)`)
	l.exec(`INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,status,created_at) VALUES('r-1','old@mail.example','G','m-extra','confirmed',1),('r-2','old@mail.example','G','m-kept','rejected',1),('r-3','x@mail.example','G','m-extra','rejected',1)`)
	l.exec(`INSERT INTO merged_members VALUES('m-older','2024-01-01','m-kept','2026-02-03','op-0',1,'{}'),('m-elder','2024-01-01','m-extra','2025-10-01','op-0',1,'{}')`)
	l.officer("u-a")
	l.officer("u-b")
	l.link("u-a", "m-kept")
	l.link("u-b", "m-extra")
	// One event both were at, one each, and a guest who was nobody's because both had the address.
	l.attach("ev-1", guest("rowan@uw.example", "Rowan Vale", "g-1", 0))
	l.attach("ev-1", guest("vale@uw.example", "Rowan Vale", "g-2", 60), guest("vale@cs.example", "Rowan Vale", "g-3", 0))
	l.attach("ev-2", guest("vale@uw.example", "Rowan Vale", "g-4", 70))
	l.attach("ev-2", guest("shared@home.example", "Rowan Vale", "g-5", 0))
	l.attach("ev-3", guest("rowan@uw.example", "Rowan Vale", "g-6", 0), guest("ida@uw.example", "Ida Moss", "g-7", 0))
	l.exec(`INSERT INTO luma_guests(event_id,guest_id,email,status,member_id,updated_at) VALUES('ev-1','g-2','vale@uw.example','approved','m-extra',1),('ev-1','g-1','rowan@uw.example','approved','m-kept',1)`)
	l.write(func(*Queries) error { return nil })
	before := l.settled()
	l.stayed(l.undone(l.moved()))
	if after := l.settled(); after != before {
		was, is := strings.Split(before, "\n"), strings.Split(after, "\n")
		for i := range min(len(was), len(is)) {
			if was[i] != is[i] {
				t.Errorf("is  %s\nwas %s", is[i], was[i])
			}
		}
	}
	// And the next sync agrees.
	owners := l.rows(`SELECT id, member_id, attendee_id FROM event_guests ORDER BY id`)
	l.merge()
	l.want("after a sync", owners, `SELECT id, member_id, attendee_id FROM event_guests ORDER BY id`)
}

// What happened to visits between the merge and its undo.
func TestMergeUndoSplitsVisits(t *testing.T) {
	t.Parallel()
	const all = `SELECT event_id, email, coalesce(member_id,'guest'), checked_in_at FROM event_guests ORDER BY event_id, email`
	for name, c := range map[string]struct {
		before, since func(l *moveLab)
		want, stays   []string
	}{
		"a check-in and a sign-up since go to whose address it is": {
			before: func(l *moveLab) {
				l.attach("ev-1", guest("rowan@uw.example", "", "g-1", 0))
				l.attach("ev-1", guest("vale@uw.example", "", "g-2", 0))
			},
			since: func(l *moveLab) {
				l.attach("ev-1", guest("vale@uw.example", "", "g-2", 90))
				l.attach("ev-2", guest("vale@cs.example", "", "g-3", 0))
				l.attach("ev-3", guest("rowan@uw.example", "", "g-4", 0))
			},
			want: []string{"ev-1|rowan@uw.example|m-kept|-", "ev-1|vale@uw.example|m-extra|90", "ev-2|vale@cs.example|m-extra|-", "ev-3|rowan@uw.example|m-kept|-"},
		},
		"a new one under the address both have is nobody's": {
			before: func(*moveLab) {},
			since:  func(l *moveLab) { l.attach("ev-1", guest("shared@home.example", "", "g-1", 50)) },
			want:   []string{"ev-1|shared@home.example|m-kept|50"}, stays: []string{"guests?"},
		},
		"the kept member's own guest has the other's address now": {
			before: func(l *moveLab) { l.attach("ev-1", guest("rowan@uw.example", "", "g-1", 50)) },
			since:  func(l *moveLab) { l.attach("ev-1", guest("vale@uw.example", "", "g-1", 50)) },
			want:   []string{"ev-1|vale@uw.example|m-extra|50"}, stays: []string{"guests?>"},
		},
		"the other's guest has the kept member's address now": {
			before: func(l *moveLab) { l.attach("ev-1", guest("vale@uw.example", "", "g-1", 50)) },
			since:  func(l *moveLab) { l.exec(`UPDATE event_guests SET email='rowan@uw.example'`) },
			want:   []string{"ev-1|rowan@uw.example|m-kept|50"}, stays: []string{"guests?"},
		},
		"two registrations became one under the other's address": {
			before: func(l *moveLab) {
				l.attach("ev-1", guest("rowan@uw.example", "", "g-1", 0))
				l.attach("ev-1", guest("vale@uw.example", "", "g-2", 60))
			},
			since: func(l *moveLab) {
				l.exec(`DELETE FROM event_guest_addresses`)
				l.exec(`UPDATE event_guests SET email='vale@uw.example', luma_guest_id='g-1'`)
			},
			want: []string{"ev-1|vale@uw.example|m-extra|60"}, stays: []string{"guests?>"},
		},
		"the other's guest has a new address now": {
			before: func(l *moveLab) { l.attach("ev-1", guest("vale@uw.example", "", "g-1", 50)) },
			since:  func(l *moveLab) { l.exec(`UPDATE event_guests SET email='new@mail.example'`) },
			want:   []string{"ev-1|new@mail.example|m-extra|50"},
		},
		"two registrations became one": {
			before: func(l *moveLab) {
				l.attach("ev-1", guest("rowan@uw.example", "", "g-1", 0))
				l.attach("ev-1", guest("vale@uw.example", "", "g-2", 60))
			},
			since: func(l *moveLab) {
				l.exec(`DELETE FROM event_guest_addresses`)
				l.exec(`UPDATE event_guests SET email='new@mail.example', luma_guest_id='g-1'`)
				l.exec(`INSERT INTO event_guest_addresses(guest_row_id,event_id,email,former) SELECT id,event_id,'vale@uw.example',1 FROM event_guests`)
			},
			want: []string{"ev-1|new@mail.example|m-kept|60"}, stays: []string{"guests?"},
		},
		"an officer gave one to somebody else": {
			before: func(l *moveLab) { l.attach("ev-1", guest("vale@uw.example", "", "g-1", 50)) },
			since:  func(l *moveLab) { l.exec(`UPDATE event_guests SET member_id='m-third', email='ida@uw.example'`) },
			want:   []string{"ev-1|ida@uw.example|m-third|50"}, stays: []string{"guests"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newMoveLab(t)
			c.before(l)
			moved := l.moved()
			c.since(l)
			l.stayed(l.undone(moved), c.stays...)
			l.want("visits", c.want, all)
			l.merge()
			l.want("visits after a sync", c.want, all)
		})
	}
}

// Rows somebody has changed since stay as they are, and are listed.
func TestMergeUndoKeepsLaterDecisions(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		before, since string
		query         string
		want, stays   []string
	}{
		"a confirmation was taken back": {`INSERT INTO member_emails VALUES('old@mail.example','m-extra',NULL,7)`, `DELETE FROM member_emails WHERE email='old@mail.example'`,
			`SELECT email, person_id FROM member_emails`, []string{}, []string{"confirmed"}},
		"a confirmation was made again": {`INSERT INTO member_emails VALUES('old@mail.example','m-extra',NULL,7)`, `UPDATE member_emails SET confirmed_at=99 WHERE email='old@mail.example'`,
			`SELECT email, person_id FROM member_emails`, []string{"old@mail.example|m-kept"}, []string{"confirmed"}},
		"a question was answered": {`INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,created_at) VALUES('r','x@mail.example','G','m-extra',1)`, `UPDATE match_reviews SET status='rejected'`,
			`SELECT candidate_person_id, status FROM match_reviews`, []string{"m-kept|rejected"}, []string{"reviews"}},
		"an answer about duplicates was taken back": {`INSERT INTO duplicate_dismissals VALUES('d','members','m-extra','m-third','name',NULL,1)`, `DELETE FROM duplicate_dismissals`,
			`SELECT id FROM duplicate_dismissals`, []string{}, []string{"dismissals"}},
		// A sync decides nothing for a person.
		"a sync closed a question": {`INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,created_at) VALUES('r','x@mail.example','G','m-extra',1)`, `UPDATE match_reviews SET status='superseded',decided_at=9`,
			`SELECT candidate_person_id, status, decided_at FROM match_reviews`, []string{"m-extra|pending|-"}, nil},
		"the guest of a Not them is gone": {`INSERT INTO attendees(id,email,first_seen_at,created_at) VALUES('a-x','x@mail.example',1,1); INSERT INTO match_reviews(id,attendee_id,email,guest_name,candidate_person_id,status,decided_by,created_at) VALUES('r','a-x','x@mail.example','G','m-extra','rejected','u-priya',1)`, `DELETE FROM attendees`,
			`SELECT candidate_person_id, status, attendee_id FROM match_reviews`, []string{"m-extra|rejected|-"}, nil},
		"an answer about a member who was deleted": {`INSERT INTO duplicate_dismissals VALUES('d-1','members','m-extra','m-third','name',NULL,1),('d-2','members','m-kept','m-third','name',NULL,1)`,
			`DELETE FROM duplicate_dismissals; INSERT INTO audit_log(id,action,entity_type,entity_id) VALUES('del','member.deleted','member','m-third')`,
			`SELECT id FROM duplicate_dismissals`, []string{}, []string{"dismissals"}},
		"the same answer was given again": {`INSERT INTO duplicate_dismissals VALUES('d','members','m-extra','m-kept','name',NULL,1)`, `INSERT INTO duplicate_dismissals VALUES('later','members','m-extra','m-kept','name',NULL,9)`,
			`SELECT id FROM duplicate_dismissals`, []string{"later"}, []string{"dismissals"}},
		"an alum mark that wasn't there before": {``, `INSERT INTO member_flags VALUES('m-kept',5,NULL,'new',NULL)`,
			`SELECT person_id, note FROM member_flags`, []string{"m-kept|new"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newMoveLab(t)
			if c.before != "" {
				l.exec(c.before)
			}
			moved := l.moved()
			l.exec(c.since)
			l.stayed(l.undone(moved), c.stays...)
			l.want("now", c.want, c.query)
		})
	}
	t.Run("officer links", func(t *testing.T) {
		t.Parallel()
		l := newMoveLab(t)
		for _, id := range []string{"u-a", "u-b", "u-new"} {
			l.officer(id)
		}
		l.link("u-a", "m-extra")
		l.link("u-b", "m-extra")
		moved := l.moved()
		l.exec(`DELETE FROM officer_links WHERE user_id='u-a'`) // unlinked
		l.link("u-b", "m-kept")                                 // confirmed again
		l.link("u-new", "m-kept")
		l.stayed(l.undone(moved), "links", "links")
		// They follow the kept member's own join date, so none is paused.
		l.want("links", []string{"u-b|m-kept|2026-02-03|-", "u-new|m-kept|2026-02-03|-"}, `SELECT user_id, person_id, join_date, paused FROM officer_links ORDER BY 1`)
	})
}

func TestMergeUndoRefusesLocally(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		before, since func(l *moveLab)
		want          error
	}{
		"the alum mark was edited": {
			func(l *moveLab) { l.exec(`INSERT INTO member_flags VALUES('m-extra',2,NULL,'theirs',NULL)`) },
			func(l *moveLab) { l.exec(`UPDATE member_flags SET note='edited'`) }, ErrMergeEdited,
		},
		"somebody registered with the other's address": {
			func(*moveLab) {},
			func(l *moveLab) {
				l.memberCS("m-new", "Vera", "Lane", "vera@uw.example", "vale@cs.example", "", "2026-12-01")
			}, ErrMergeAffects,
		},
		"a link made since would be in doubt": {
			func(l *moveLab) {
				l.officer("u-a")
				l.exec(`UPDATE users SET personal_email='vale@cs.example' WHERE id='u-a'`)
			},
			func(l *moveLab) { l.link("u-a", "m-kept") }, ErrMergeAffects,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newMoveLab(t)
			c.before(l)
			moved := l.moved()
			c.since(l)
			l.notUndone(moved, c.want)
		})
	}
}

// Old IDs lead to the member they are now, and to nobody once that is another registration.
func TestMergedMemberReads(t *testing.T) {
	t.Parallel()
	l := newMoveLab(t)
	l.attach("ev-1", guest("x@mail.example", "Guest", "g-1", 50))
	attendee := l.rows(`SELECT id FROM attendees`)[0]
	l.exec(`INSERT INTO match_reviews(id,attendee_id,email,guest_name,candidate_person_id,created_at) VALUES('r',?,'x@mail.example','Rowan Vale','m-extra',1)`, attendee)
	l.exec(`INSERT INTO member_emails VALUES('x@mail.example','m-extra',NULL,1)`)
	l.merge() // the guest is the extra member now
	l.exec(`INSERT INTO merged_members VALUES('m-kept','2023-01-01','m-extra','2025-10-01','op-0',1,'{}')`)
	reads := func(what, wantOld, wantGuest string, merges int) {
		t.Helper()
		q := l.db.Read()
		old, err := q.MergedMember(l.ctx, "m-extra")
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		to, err := q.MergedInto(l.ctx, attendee)
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		list, err := q.PersonMerges(l.ctx, "m-kept")
		if err != nil {
			t.Fatal(err)
		}
		if old != wantOld || to != wantGuest || len(list) != merges {
			t.Errorf("%s: the old ID leads to %q, the guest to %q, and %d guests are listed", what, old, to, len(list))
		}
	}
	reads("before", "", "m-extra", 0)
	moved := l.moved()
	reads("merged", "m-kept", "m-kept", 1)
	if to, err := l.db.Read().MergedMember(l.ctx, "m-kept"); err != nil || to != "m-kept" {
		t.Errorf("the kept member's own earlier registration leads to %q, %v", to, err)
	}
	// The same ID registered again is somebody else, who gets nothing of it.
	l.memberCS("m-extra", "Wren", "Else", "wren@uw.example", "", "", "2026-12-01")
	reads("the old ID again", "m-kept", "m-kept", 1)
	l.exec(`DELETE FROM members_mirror WHERE person_id='m-extra'`)
	l.exec(`UPDATE members_mirror SET join_date='2027-01-01' WHERE person_id='m-kept'`)
	reads("the kept ID again", "", "", 0)
	l.exec(`UPDATE members_mirror SET join_date='2025-10-01' WHERE person_id='m-kept'`)
	// Undoing "It's them" works from the kept member, and what it did stays.
	list, _ := l.db.Read().PersonMerges(l.ctx, "m-kept")
	l.write(func(q *Queries) error {
		_, err := q.UndoMerge(l.ctx, list[0].ID, AuditEntry{CreatedAt: 6000})
		return err
	})
	l.want("a guest again", []string{"x@mail.example|-|1|none"}, guestOwners, "ev-1")
	if stays := l.undone(moved); len(stays) == 0 {
		t.Error("nothing says that the guest was separated")
	}
	l.want("still a guest", []string{"x@mail.example|-|1|none"}, guestOwners, "ev-1")
	reads("undone", "", "m-extra", 0)
}

// A row that three had a part of splits into the three rows it was.
func TestMergeUndoSplitsOneRowInThree(t *testing.T) {
	t.Parallel()
	l := newMoveLab(t)
	l.attach("ev-1", guest("rowan@uw.example", "", "g-1", 0))
	l.attach("ev-1", guest("vale@uw.example", "", "g-2", 60), guest("vale@cs.example", "", "g-3", 0))
	l.attach("ev-1", guest("shared@home.example", "", "g-4", 0))
	const all = `SELECT id, email, coalesce(member_id,'guest'), checked_in_at, match FROM event_guests ORDER BY id`
	before := l.rows(all)
	parts := l.rows(`SELECT * FROM event_guest_addresses ORDER BY email`)
	moved := l.moved()
	l.want("joined", []string{"1"}, `SELECT count(*) FROM event_guests`)
	l.stayed(l.undone(moved))
	l.want("rows", before, all)
	l.want("registrations", parts, `SELECT * FROM event_guest_addresses ORDER BY email`)
}

// A guest with the address both records have becomes the kept member, and comes back: also one the
// merge took only in part, because another visit under that address is known to be somebody else's.
func TestMergeUndoGivesGuestsBack(t *testing.T) {
	t.Parallel()
	for _, partly := range []bool{false, true} {
		l := newMoveLab(t)
		l.attach("ev-2", guest("shared@home.example", "", "g-2", 50))
		if partly {
			l.attach("ev-1", guest("shared@home.example", "Wren Else", "g-1", 60))
			l.exec(`INSERT INTO guests_apart SELECT id FROM event_guests WHERE event_id='ev-1'`)
		}
		const all = `SELECT id, member_id, attendee_id, checked_in_at FROM event_guests ORDER BY event_id`
		before := l.rows(all)
		moved := l.moved()
		l.want("claimed", []string{"m-kept"}, `SELECT member_id FROM event_guests WHERE event_id='ev-2'`)
		if n := len(l.merges("m-kept")); n != 1 {
			t.Fatalf("%d guests are listed as made part of the member", n)
		}
		l.stayed(l.undone(moved))
		l.want("visits", before, all)
		l.merge()
		l.want("visits after a sync", before, all)
		if list := l.merges("m-kept"); len(list) != 0 {
			t.Errorf("partly %v: still listed as made part of the member: %+v", partly, list)
		}
		l.want("the log", []string{"u-priya|1|1|0"}, `SELECT u.actor_user_id, json_extract(u.before_json,'$.mergeId')=m.id, json_array_length(u.after_json,'$.eventIds'), instr(u.before_json||u.after_json,'example')
		 FROM audit_log u, audit_log m WHERE u.action='attendee.unmerged' AND m.action='attendee.merged'`)
	}
}

// A guest comes back as they were, but a visit they gave a new address is that address's guest's, as
// after an import.
func TestMergeUndoGuestWithANewAddress(t *testing.T) {
	t.Parallel()
	l := newMoveLab(t)
	l.attach("ev-1", guest("shared@home.example", "Wren Else", "g-1", 60))
	l.attach("ev-2", guest("shared@home.example", "Wren Else", "g-2", 60))
	moved := l.moved()
	l.exec(`UPDATE event_guests SET email='wren.new@mail.example' WHERE event_id='ev-1'`)
	l.stayed(l.undone(moved))
	const all = `SELECT g.event_id, g.email, a.email, g.checked_in_at FROM event_guests g JOIN attendees a ON a.id=g.attendee_id ORDER BY 1`
	want := []string{"ev-1|wren.new@mail.example|wren.new@mail.example|60", "ev-2|shared@home.example|shared@home.example|60"}
	l.want("visits", want, all)
	if list := l.merges("m-kept"); len(list) != 0 {
		t.Errorf("still listed as made part of the member: %+v", list)
	}
	// Once the new address is a member's, the visit is found.
	l.memberCS("m-wren", "Wren", "Else", "wren.new@mail.example", "", "", "2026-12-01")
	l.merge()
	l.want("the visit of the new member", []string{"ev-1"}, `SELECT event_id FROM event_guests WHERE member_id='m-wren'`)
}

// Two guests of one merge, and one took the other's address since: each has their own visits in the log.
func TestMergeUndoKeepsTwoGuestsApart(t *testing.T) {
	t.Parallel()
	l := newMoveLab(t)
	for _, p := range []*cloudflare.Person{&l.move.WasKept, &l.move.WasExtra, &l.move.Kept} {
		p.CSEmail = ptr("both@cs.example")
	}
	l.write(func(q *Queries) error {
		return errors.Join(q.SaveMember(l.ctx, l.move.WasKept), q.SaveMember(l.ctx, l.move.WasExtra))
	})
	l.attach("ev-1", guest("shared@home.example", "Ann Else", "g-1", 60))
	l.attach("ev-2", guest("both@cs.example", "Bo Else", "g-2", 60))
	l.attach("ev-3", guest("shared@home.example", "Ann Else", "g-3", 60), guest("both@cs.example", "Bo Else", "g-4", 60))
	ids := l.rows(`SELECT id FROM attendees ORDER BY email DESC`) // Ann, Bo
	moved := l.moved()
	l.exec(`UPDATE event_guests SET email='both@cs.example' WHERE event_id='ev-1'`)
	l.stayed(l.undone(moved))
	l.want("visits", []string{"ev-1|both@cs.example", "ev-2|both@cs.example", "ev-3|both@cs.example", "ev-3|shared@home.example"},
		`SELECT g.event_id, a.email FROM event_guests g JOIN attendees a ON a.id=g.attendee_id ORDER BY 1, 2`)
	for i, want := range []string{`["ev-1","ev-3"]`, `["ev-2","ev-3"]`} {
		l.want("the log of guest "+ids[i], []string{want}, `SELECT json_extract(after_json,'$.eventIds') FROM audit_log WHERE action='attendee.unmerged' AND entity_id=?`, ids[i])
	}
}

// A guest who only hosts has no visit to give back, and isn't part of the member any more either.
func TestMergeUndoGivesAHostBack(t *testing.T) {
	t.Parallel()
	l := newMoveLab(t)
	l.exec(`INSERT INTO attendees(id,email,name,first_seen_at,created_at) VALUES('a-host','shared@home.example','Wren Else',1,1)`)
	l.exec(`INSERT INTO event_luma_hosts VALUES('ev-1','h-1','shared@home.example','Wren Else')`)
	moved := l.moved()
	if n := len(l.merges("m-kept")); n != 1 {
		t.Fatalf("%d guests are listed as made part of the member", n)
	}
	l.stayed(l.undone(moved))
	l.want("the guest", []string{"a-host"}, `SELECT id FROM attendees`)
	if list := l.merges("m-kept"); len(list) != 0 {
		t.Errorf("still listed as made part of the member: %+v", list)
	}
}

// Once D1 has undone it, an address that a third record has too is whose D1's records say.
func TestMergeUndoAcceptsWhatD1Made(t *testing.T) {
	t.Parallel()
	l := newMoveLab(t)
	l.exec(`INSERT INTO member_emails VALUES('vale@cs.example','m-extra',NULL,1)`)
	moved := l.moved()
	l.memberCS("m-new", "Vera", "Lane", "vera@uw.example", "vale@cs.example", "", "2026-12-01")
	l.officer("u-new")
	l.exec(`UPDATE users SET personal_email='vale@cs.example' WHERE id='u-new'`)
	l.exec(`DELETE FROM member_emails`)
	l.notUndone(moved, ErrMergeAffects)
	made := l.back(moved)
	made.Made = true
	l.write(func(q *Queries) error { _, err := q.MoveBack(l.ctx, made); return err })
	l.want("owners", []string{"m-extra", "m-new"}, `SELECT person_id FROM members_mirror WHERE person_id IN ('m-extra','m-new') ORDER BY 1`)
	l.want("the address", []string{}, `SELECT person_id FROM member_email WHERE email='vale@cs.example'`)
	// At a lower rank it is the extra member's again, with a visit, and an officer's link is in doubt.
	l = newMoveLab(t)
	moved = l.moved()
	l.memberCS("m-new", "Vera", "Lane", "vera@uw.example", "", "vale@cs.example", "2026-12-01")
	l.officer("u-new")
	l.exec(`UPDATE users SET personal_email='vale@cs.example' WHERE id='u-new'`)
	l.link("u-new", "m-new")
	l.exec(`INSERT INTO event_guests(id,event_id,email,member_id,match) VALUES('g','ev-1','vale@cs.example','m-new','email')`)
	l.exec(`DELETE FROM member_emails`)
	l.notUndone(moved, ErrMergeAffects)
	made = l.back(moved)
	made.Made = true
	l.write(func(q *Queries) error { _, err := q.MoveBack(l.ctx, made); return err })
	l.want("the address", []string{"m-extra"}, `SELECT person_id FROM member_email WHERE email='vale@cs.example'`)
	// Nor does an officer account that is a third member's through one address, and changes through one
	// that only the two have.
	for _, linked := range []bool{false, true} {
		l = newMoveLab(t)
		l.officer("u-new")
		l.exec(`UPDATE users SET school_email='vera@uw.example', personal_email='shared@home.example' WHERE id='u-new'`)
		moved = l.moved()
		l.memberCS("m-new", "Vera", "Lane", "vera@uw.example", "", "", "2026-12-01")
		if linked {
			l.exec(`INSERT INTO officer_links(user_id,person_id,join_date,linked_at,revision) VALUES('u-new','m-new','2026-12-01',1,'r')`)
		}
		l.notUndone(moved, ErrMergeAffects)
		made = l.back(moved)
		made.Made = true
		l.write(func(q *Queries) error { _, err := q.MoveBack(l.ctx, made); return err })
		l.want("the account", []string{"m-new"}, `SELECT person_id FROM officer_member WHERE user_id='u-new'`)
	}
	// Anything else of a third member still counts.
	l = newMoveLab(t)
	l.officer("u-a")
	l.exec(`UPDATE users SET personal_email='vale@cs.example' WHERE id='u-a'`)
	moved = l.moved()
	l.link("u-a", "m-kept")
	made = l.back(moved)
	made.Made = true
	if err := l.db.Write(l.ctx, func(q *Queries) error { _, err := q.MoveBack(l.ctx, made); return err }); !errors.Is(err, ErrMergeAffects) {
		t.Errorf("a link in doubt: %v", err)
	}
}
