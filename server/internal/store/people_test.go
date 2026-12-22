package store

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/luma"
)

type peopleEnv struct {
	t   *testing.T
	db  *DB
	ctx context.Context
}

func newPeopleEnv(t *testing.T) *peopleEnv {
	t.Helper()
	db, err := OpenReady(t.TempDir() + "/people.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	e := &peopleEnv{t, db, context.Background()}
	e.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,email) VALUES('u-priya','100000000000000001','Priya','officer',0,1,'priya@uw.example')`)
	for i, id := range []string{"ev-1", "ev-2", "ev-3"} {
		e.write(func(q *Queries) error {
			return q.InsertEvent(e.ctx, Event{ID: id, Name: "Event " + id, StartsAt: fmt.Sprintf("2026-11-0%dT18:00:00-08:00", i+1), Status: "published"})
		})
	}
	return e
}

func (e *peopleEnv) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.db.W.Exec(query, args...); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
}

func (e *peopleEnv) write(fn func(q *Queries) error) {
	e.t.Helper()
	if err := e.db.Write(e.ctx, fn); err != nil {
		e.t.Fatal(err)
	}
}

func (e *peopleEnv) member(id, first, last, uw, personal string) {
	e.t.Helper()
	p := cloudflare.Person{ID: id, FirstName: first, LastName: last, JoinDate: "2026-01-01"}
	if uw != "" {
		p.UWEmail = &uw
	}
	if personal != "" {
		p.PersonalEmail = &personal
	}
	e.write(func(q *Queries) error { return q.SaveMember(e.ctx, p) })
}

func (e *peopleEnv) attach(event string, guests ...GuestIn) AttachResult {
	e.t.Helper()
	var res AttachResult
	e.write(func(q *Queries) (err error) {
		res, err = q.AttachGuests(e.ctx, event, guests, GuestSource{Kind: SourceCSV}, 1000)
		return err
	})
	return res
}

func (e *peopleEnv) merge() int {
	e.t.Helper()
	n := 0
	e.write(func(q *Queries) (err error) {
		n, err = q.MergeAttendees(e.ctx, AuditEntry{CreatedAt: 2000})
		return err
	})
	return n
}

// rows reads a query as "a|b|c" lines.
func (e *peopleEnv) rows(query string, args ...any) []string {
	e.t.Helper()
	out := []string{}
	if err := iter(e.db.R.Query(query, args...)).each(func(r *sql.Rows) error {
		cols, _ := r.Columns()
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := r.Scan(ptrs...); err != nil {
			return err
		}
		s := make([]string, len(vals))
		for i, v := range vals {
			s[i] = fmt.Sprint(v)
			if v == nil {
				s[i] = "-"
			}
		}
		out = append(out, strings.Join(s, "|"))
		return nil
	}); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *peopleEnv) want(what string, want []string, query string, args ...any) {
	e.t.Helper()
	if got := e.rows(query, args...); !reflect.DeepEqual(got, want) {
		e.t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func guest(email, name, gid string, checkedIn int64) GuestIn {
	g := GuestIn{Email: email}
	if name != "" {
		g.Name = &name
	}
	if gid != "" {
		g.LumaGuestID = &gid
	}
	if checkedIn > 0 {
		g.CheckedInAt = &checkedIn
	}
	status := "approved"
	g.ApprovalStatus = &status
	return g
}

const guestOwners = `SELECT email, member_id, attendee_id IS NOT NULL, match FROM event_guests WHERE event_id = ? ORDER BY email`

func TestMatchKeyIgnoresCaseAccentsAndPunctuation(t *testing.T) {
	t.Parallel()
	for _, group := range [][]string{
		{"Zoë Müller", "ZOE MULLER", " zoe  muller ", "Zoe\u0308 Mu\u0308ller"},
		{"Nguyễn Văn Đức", "nguyen van duc"},
		{"Conan O'Brien", "conan o’brien", "Conan OBrien"},
		{"Hack Night", "HACK-NIGHT!", "hack night 🎉"},
	} {
		for _, s := range group[1:] {
			if MatchKey(s) != MatchKey(group[0]) {
				t.Errorf("%q (%q) differs from %q (%q)", s, MatchKey(s), group[0], MatchKey(group[0]))
			}
		}
	}
	if MatchKey("Hack Night 2") == MatchKey("Hack Night") || MatchKey("🎉") != "" || MatchKey("李 小龙") != "李 小龙" {
		t.Error("distinct names share a key")
	}
}

func TestAttachGuestsDecidesWhoEachGuestIs(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-ada", "Ada", "Osei", "Ada@UW.example", "ada@home.example")
	e.member("m-jo", "Jordan", "Lee", "jordan@uw.example", "")
	e.member("m-sam1", "Sam", "Kim", "sam1@uw.example", "")
	e.member("m-sam2", "Sam", "Kim", "sam2@uw.example", "")
	e.exec(`INSERT INTO member_emails VALUES('old-ada@mail.example','m-jo',NULL,1), ('ada@home.example','m-jo',NULL,1)`)

	res := e.attach("ev-1",
		guest(" ADA@home.example ", "Someone Else", "g1", 5), // D1 wins over the confirmed alias
		guest("old-ada@mail.example", "", "g2", 0),
		guest("jlee@mail.example", "JORDAN LÉE", "g3", 5), // one member has this name
		guest("sam@mail.example", "Sam Kim", "g4", 0),     // two members do
		guest("jordan@mail.example", "Jordan", "g5", 0),   // not a full name
	)
	if res.Created != 5 || res.Updated != 0 || res.Members != 2 || res.Reviews != 1 || res.AttendeesNew != 2 || res.AttendeesKnown != 0 || res.AlreadyImported != 0 {
		t.Fatalf("groups %+v", res)
	}
	if len(res.Matches) != 1 || res.Matches[0].MemberID != "m-jo" || res.Matches[0].Email != "jlee@mail.example" || res.Matches[0].Events != 0 && res.Matches[0].Events != 1 {
		t.Fatalf("matches %+v", res.Matches)
	}
	e.want("owners", []string{
		"ada@home.example|m-ada|0|email", "jlee@mail.example|-|1|name_pending", "jordan@mail.example|-|1|none",
		"old-ada@mail.example|m-jo|0|alias", "sam@mail.example|-|1|none",
	}, guestOwners, "ev-1")
	// Until an officer says yes, the visit is the attendee's and not the member's.
	e.want("history", []string{"attendee|1|1", "attendee|1|0", "attendee|1|0"}, `SELECT person_kind, rsvp, attended FROM person_events WHERE person_kind = 'attendee' ORDER BY attended DESC`)

	res = e.attach("ev-2", guest("jlee@mail.example", "Jordan Lee", "h1", 0), guest("sam@mail.example", "", "h2", 0))
	if res.Reviews != 1 || res.AttendeesKnown != 1 || res.AttendeesNew != 0 {
		t.Fatalf("second event %+v", res)
	}
	e.want("one question per pair", []string{"1"}, `SELECT count(*) FROM match_reviews`)
}

func TestAttachGuestsTwiceChangesNothing(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-ada", "Ada", "Osei", "ada@uw.example", "ada@home.example")
	guests := []GuestIn{
		guest("ada@uw.example", "Ada Osei", "g1", 0), guest("ada@home.example", "Ada", "g2", 7), // one person, two addresses
		guest("lena@mail.example", "Lena Torres", "g3", 9),
	}
	first := e.attach("ev-1", guests...)
	if first.Created != 2 || first.Updated != 1 {
		t.Fatalf("first %+v", first)
	}
	all := `SELECT email, name, luma_guest_id, approval_status, checked_in_at, member_id, attendee_id, match FROM event_guests ORDER BY email`
	before := e.rows(all)
	for range 2 {
		if again := e.attach("ev-1", guests...); again.Created != 0 || again.Updated != 3 || again.AlreadyImported != 3 {
			t.Fatalf("again %+v", again)
		}
		e.want("rows after a repeat", before, all)
	}
	e.want("Ada attended once", []string{"member|m-ada|1|1|0"}, `SELECT person_kind, person_id, rsvp, attended, hosted FROM person_events WHERE person_kind = 'member'`)
}

func TestAttachGuestsFollowsAGuestWhoChangesAddress(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-ada", "Ada", "Osei", "ada@uw.example", "")
	e.attach("ev-1", guest("typo@mail.example", "Ada Osei", "g1", 5))
	e.want("a question about the old address", []string{"pending"}, `SELECT status FROM match_reviews`)
	e.attach("ev-1", guest("ada@uw.example", "Ada Osei", "g1", 0))
	e.want("the same row, now the member's", []string{"ada@uw.example|m-ada|0|email"}, guestOwners, "ev-1")
	e.want("no attendee without a visit", []string{"0"}, `SELECT count(*) FROM attendees`)
	e.want("no question without an attendee", []string{"0"}, `SELECT count(*) FROM match_reviews`)

	// The new address already has its own row: one is kept.
	e.attach("ev-2", guest("a@mail.example", "", "x1", 5), guest("b@mail.example", "", "x2", 0))
	e.attach("ev-2", guest("b@mail.example", "", "x1", 0))
	e.want("one row", []string{"b@mail.example|x1|5"}, `SELECT email, luma_guest_id, checked_in_at FROM event_guests WHERE event_id = 'ev-2'`)
}

func TestMemberWhoLeftKeepsTheirRows(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-ada", "Ada", "Osei", "ada@uw.example", "")
	e.attach("ev-1", guest("ada@uw.example", "Ada Osei", "g1", 5))
	e.write(func(q *Queries) error { return q.ReplaceMembers(e.ctx, nil, nil, 1) })
	e.merge()
	e.attach("ev-1", guest("ada@uw.example", "Ada Osei", "g1", 5))
	e.want("still the member's", []string{"ada@uw.example|m-ada|0|email"}, guestOwners, "ev-1")
}

func TestMergeMovesAttendeeHistoryToTheMember(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.attach("ev-1", guest("lena@mail.example", "Lena Torres", "g1", 50))
	e.attach("ev-2", guest("lena@mail.example", "Lena Torres", "g2", 60), guest("lena@uw.example", "Lena Torres", "g3", 0), guest("other@mail.example", "Other Person", "g4", 0))
	e.exec(`UPDATE event_guests SET registered_at = 10 WHERE luma_guest_id = 'g2'`)
	e.exec(`UPDATE event_guests SET registered_at = 20 WHERE luma_guest_id = 'g3'`)
	e.exec(`INSERT INTO reflections(id,event_id,email,submitted_at) VALUES('r1','ev-2','lena@mail.example',99)`)
	e.exec(`INSERT INTO luma_guests(event_id,guest_id,email,status,updated_at) VALUES('ev-1','g1','lena@mail.example','approved',1)`)
	before := e.rows(`SELECT (SELECT count(*) FROM attendees)`)
	if before[0] != "3" {
		t.Fatalf("attendees %v", before)
	}

	// She joins with both addresses: two attendees become one member.
	e.member("m-lena", "Lena", "Torres", "lena@uw.example", "lena@mail.example")
	if n := e.merge(); n != 2 {
		t.Fatalf("%d events moved, want 2: both registrations for ev-2 are one", n)
	}
	e.want("attendees", []string{"other@mail.example"}, `SELECT email FROM attendees`)
	e.want("first event", []string{"lena@mail.example|m-lena|0|email"}, guestOwners, "ev-1")
	e.want("two rows became one, with the earliest registration and the check-in", []string{"m-lena|10|60", "-|-|-"},
		`SELECT member_id, registered_at, checked_in_at FROM event_guests WHERE event_id = 'ev-2' ORDER BY member_id IS NULL`)
	e.counts("ev-2", 2, 1, 1, 1) // the survey answer still matches
	e.want("Luma's copy", []string{"m-lena"}, `SELECT member_id FROM luma_guests`)
	e.want("history", []string{"ev-1|1|1", "ev-2|1|1"}, `SELECT event_id, rsvp, attended FROM person_events WHERE person_id = 'm-lena' ORDER BY event_id`)
	e.want("audited", []string{"2"}, `SELECT count(*) FROM audit_log WHERE action = 'attendee.merged' AND after_json LIKE '%m-lena%'`)
	e.want("the dropped row is in the audit entry", []string{"1"}, `SELECT count(*) FROM audit_log WHERE after_json LIKE '%"kept":{%'`)
	if n := e.merge(); n != 0 {
		t.Fatalf("merged again %d", n)
	}
}

func TestMergeRollsBackAsOne(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.attach("ev-1", guest("lena@mail.example", "Lena Torres", "g1", 50))
	e.exec(`CREATE TRIGGER refuse BEFORE DELETE ON attendees BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	email := "lena@mail.example"
	err := e.db.Write(e.ctx, func(q *Queries) error {
		if err := q.SaveMember(e.ctx, cloudflare.Person{ID: "m-lena", FirstName: "Lena", LastName: "Torres", JoinDate: "2026-01-01", PersonalEmail: &email}); err != nil {
			return err
		}
		_, err := q.MergeAttendees(e.ctx, AuditEntry{CreatedAt: 2000})
		return err
	})
	if err == nil {
		t.Fatal("the merge should have failed")
	}
	e.want("nothing moved", []string{"lena@mail.example|-|1|none"}, guestOwners, "ev-1")
	e.want("no member, no audit", []string{"0|0"}, `SELECT (SELECT count(*) FROM members_mirror), (SELECT count(*) FROM audit_log)`)
}

func TestNameMatchAnswers(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	officer := "u-priya"
	who := AuditEntry{ActorUserID: &officer, CreatedAt: 3000}
	decide := func(id string, yes bool) error {
		return e.db.Write(e.ctx, func(q *Queries) error { return q.DecideReview(e.ctx, id, yes, who) })
	}
	e.member("m-jo", "Jordan", "Lee", "jordan@uw.example", "")
	e.member("m-ada", "Ada", "Osei", "ada@uw.example", "")
	e.attach("ev-1", guest("jlee@mail.example", "Jordan Lee", "g1", 5), guest("ada@mail.example", "Ada Osei", "g2", 5))
	ids := map[string]string{}
	rs, err := e.db.Read().PendingReviews(e.ctx)
	if err != nil || len(rs) != 2 {
		t.Fatalf("pending %+v %v", rs, err)
	}
	for _, r := range rs {
		ids[r.MemberID] = r.ID
	}

	// Not them: an attendee for good, whatever arrives later.
	if err := decide(ids["m-jo"], false); err != nil {
		t.Fatal(err)
	}
	if res := e.attach("ev-2", guest("jlee@mail.example", "Jordan Lee", "g3", 5)); res.Reviews != 0 || res.AttendeesKnown != 1 {
		t.Fatalf("asked again %+v", res)
	}
	e.merge()
	e.want("rejected stays rejected", []string{"rejected"}, `SELECT status FROM match_reviews WHERE candidate_person_id = 'm-jo'`)
	e.want("plain attendee", []string{"none", "none"}, `SELECT match FROM event_guests WHERE email = 'jlee@mail.example'`)

	// It's them: the address becomes hers and the visit moves.
	if err := decide(ids["m-ada"], true); err != nil {
		t.Fatal(err)
	}
	e.want("alias", []string{"ada@mail.example|m-ada|u-priya"}, `SELECT email, person_id, confirmed_by FROM member_emails`)
	e.want("moved", []string{"ada@mail.example|m-ada|0|alias", "jlee@mail.example|-|1|none"}, guestOwners, "ev-1")
	if res := e.attach("ev-2", guest("ada@mail.example", "A.O.", "g4", 5)); res.Members != 1 {
		t.Fatalf("the next import matches by email: %+v", res)
	}
	for id, want := range map[string]error{ids["m-ada"]: ErrDecided, ids["m-jo"]: ErrDecided, "nope": ErrNotFound} {
		if err := decide(id, true); err != want {
			t.Errorf("decide %s again: %v, want %v", id, err, want)
		}
	}
}

func TestNameIsAskedAboutWhenAnAttendeeJoinsWithAnotherAddress(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.attach("ev-1", guest("lena@mail.example", "Lena Torres", "g1", 5))
	e.member("m-lena", "Lena", "Torres", "ltorres@uw.example", "")
	e.merge()
	e.want("asked", []string{"pending|m-lena"}, `SELECT status, candidate_person_id FROM match_reviews`)
	e.want("still an attendee", []string{"lena@mail.example|-|1|name_pending"}, guestOwners, "ev-1")
	// The member leaves: the question closes, and returns with them.
	e.write(func(q *Queries) error { return q.ReplaceMembers(e.ctx, nil, nil, 1) })
	e.merge()
	e.want("closed", []string{"superseded|none"}, `SELECT r.status, g.match FROM match_reviews r, event_guests g`)
	e.member("m-lena", "Lena", "Torres", "ltorres@uw.example", "")
	e.merge()
	e.want("asked again", []string{"pending|name_pending"}, `SELECT r.status, g.match FROM match_reviews r, event_guests g`)
}

func TestPersonEventsCountsHostingOnce(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.member("m-priya", "Priya", "Shah", "priya@uw.example", "")
	e.exec(`INSERT INTO event_host_officers(event_id,user_id) VALUES('ev-1','u-priya'),('ev-2','u-priya')`)
	e.attach("ev-1", guest("guest@mail.example", "Guest Host", "g1", 5), guest("priya@uw.example", "Priya Shah", "g2", 5))
	e.write(func(q *Queries) error {
		if err := q.SetLumaHosts(e.ctx, "ev-1", []LumaHost{{"old", "gone@mail.example", ""}}); err != nil {
			return err
		}
		if err := q.SetLumaHosts(e.ctx, "ev-1", []LumaHost{{"h1", "PRIYA@uw.example", "Priya"}, {"h2", "guest@mail.example", "Guest"}, {"h3", "stranger@mail.example", ""}, {"h4", "", "No email"}}); err != nil {
			return err
		}
		return q.SetLumaHosts(e.ctx, "ev-3", []LumaHost{{"h1", "priya@uw.example", "Priya"}})
	})
	e.want("member", []string{"ev-1|1|1|1", "ev-2|0|0|1", "ev-3|0|0|1"}, `SELECT event_id, rsvp, attended, hosted FROM person_events WHERE person_id = 'm-priya' ORDER BY event_id`)
	e.want("attendee who hosted", []string{"ev-1|1|1|1"}, `SELECT event_id, rsvp, attended, hosted FROM person_events WHERE person_kind = 'attendee'`)
}

// The view's SQL and luma.IsRegistered are two spellings of one rule.
func TestPersonEventsRSVPFollowsIsRegistered(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	statuses := []string{"approved", "Approved", "going", "", "declined", "Rejected", "waitlist", "waitlisted", "pending", "pending_approval", "Pending Approval", "pending-approval",
		"pending - approval", " invited ", "cancelled", "canceled", "session"}
	for i, s := range statuses {
		for _, checked := range []bool{false, true} {
			g := GuestIn{Email: fmt.Sprintf("g%d-%v@mail.example", i, checked), ApprovalStatus: &s}
			at := int64(5)
			if checked {
				g.CheckedInAt = &at
			}
			e.attach("ev-1", g)
			want := "0"
			if luma.IsRegistered(&s, checked) {
				want = "1"
			}
			e.want(fmt.Sprintf("%q checked in %v", s, checked), []string{want}, `SELECT rsvp FROM person_events JOIN attendees a ON a.id = person_id WHERE a.email = ?`, g.Email)
		}
	}
}

func TestLikelyDuplicateComparesTitleAndClubDay(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	e.write(func(q *Queries) error {
		// The clocks go back on November 1: 24 hours and 50 minutes in one day.
		if err := q.InsertEvent(e.ctx, Event{ID: "late", Name: "Late night", StartsAt: "2026-11-01T23:55:00-08:00", Status: "published"}); err != nil {
			return err
		}
		// 10 pm on the 13th in Seattle is already the 14th in UTC.
		return q.InsertEvent(e.ctx, Event{ID: "hack", Name: "Hack night", StartsAt: "2026-11-14T06:00:00Z", Status: "published"})
	})
	if got, err := e.db.Read().LikelyDuplicates(e.ctx, "Late night", "2026-11-01T00:05:00-07:00", la); err != nil || len(got) != 1 {
		t.Errorf("on the longest day: %v %v", got, err)
	}
	for _, c := range []struct {
		name, starts string
		want         bool
	}{
		{" HACK-NIGHT! ", "2026-11-13T18:00:00-08:00", true},
		{"Hack Night", "2026-11-14T18:00:00-08:00", false},
		{"Hack Night 2", "2026-11-13T18:00:00-08:00", false},
		{"🎉", "2026-11-13T18:00:00-08:00", false},
	} {
		got, err := e.db.Read().LikelyDuplicates(e.ctx, c.name, c.starts, la)
		if err != nil || c.want != (len(got) == 1 && got[0].ID == "hack") || !c.want && len(got) != 0 {
			t.Errorf("%q on %s: %v %v", c.name, c.starts, got, err)
		}
	}
}

func TestEveryLikelyDuplicateIsListedButNotCancelledOnes(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	for i, status := range []string{"cancelled", "published", "draft"} {
		e.write(func(q *Queries) error {
			return q.InsertEvent(e.ctx, Event{ID: "w-" + status, Name: "Workshop", StartsAt: fmt.Sprintf("2026-11-13T1%d:00:00-08:00", i), Status: status, CreatedAt: Ms(i)})
		})
	}
	got, err := e.db.Read().LikelyDuplicates(e.ctx, "Workshop", "2026-11-13T12:00:00-08:00", la)
	if err != nil || len(got) != 2 || got[0].ID != "w-published" || got[1].ID != "w-draft" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestEventGuestsRefusesTwoOwnersAndRepeatedLumaGuests(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.attach("ev-1", guest("a@mail.example", "", "g1", 0))
	for what, query := range map[string]string{
		"a member and an attendee at once": `UPDATE event_guests SET member_id = 'm-1'`,
		"the same Luma guest twice":        `INSERT INTO event_guests(id,event_id,email,luma_guest_id) VALUES('x','ev-1','b@mail.example','g1')`,
		"deleting an attendee with visits": `DELETE FROM attendees`,
	} {
		if _, err := e.db.W.Exec(query); err == nil {
			t.Errorf("allowed %s", what)
		}
	}
	e.exec(`DELETE FROM events WHERE id = 'ev-1'`)
	e.want("an event takes its guests with it", []string{"0"}, `SELECT count(*) FROM event_guests`)
}

// Migration 0058 sorts the guests a dashboard already has.
func TestPeopleMigrationSortsStoredGuests(t *testing.T) {
	t.Parallel()
	db, must := before0058(t)
	must(`INSERT INTO events(id,name,starts_at) VALUES('ev-1','One','2026-12-01T19:00:00Z'),('ev-2','Two','2026-12-02T19:00:00Z')`)
	must(`INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES
		('m-1','Ada','Osei','ADA@uw.example ','2026-01-01',0,'{"personal_email":"ada@home.example"}'), ('m-2','No','Email',NULL,'2026-01-01',0,'{}')`)
	must(`INSERT INTO event_guests(id,event_id,email,name,luma_guest_id,registered_at,created_at) VALUES
		('a','ev-1','ada@uw.example','Ada','g1',5,100), ('b','ev-2','ada@home.example','Ada','',6,100),
		('c','ev-1','lena@mail.example',NULL,'dup',30,100), ('d','ev-2','lena@mail.example','Lena Torres','g2',20,90),
		('e','ev-1','new@mail.example','New','dup',NULL,200)`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT group_concat(line, ' ') FROM (SELECT g.id || ':' || coalesce(g.member_id, a.email) || ':' || g.match || ':' || coalesce(g.luma_guest_id, '-') AS line FROM event_guests g LEFT JOIN attendees a ON a.id = g.attendee_id ORDER BY g.id)`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "a:m-1:email:g1 b:m-1:email:- d:lena@mail.example:none:g2 e:new@mail.example:none:dup"; got != want {
		t.Errorf("guests\n got %s\nwant %s", got, want)
	}
	if err := db.QueryRow(`SELECT group_concat(line, ' ') FROM (SELECT email || ':' || name || ':' || first_seen_at AS line FROM attendees ORDER BY email)`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "lena@mail.example:Lena Torres:20 new@mail.example:New:30"; got != want {
		t.Errorf("attendees\n got %s\nwant %s", got, want)
	}
}
