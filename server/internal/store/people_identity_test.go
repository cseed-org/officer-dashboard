package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"officerdashboard/internal/cloudflare"
)

// Attendance never lands on a person by guesswork. Each test here is a way it once did.

func (e *peopleEnv) memberCS(id, first, last, uw, cs, personal, join string) {
	e.t.Helper()
	p := cloudflare.Person{ID: id, FirstName: first, LastName: last, JoinDate: join}
	for _, v := range []struct {
		dst **string
		val string
	}{{&p.UWEmail, uw}, {&p.CSEmail, cs}, {&p.PersonalEmail, personal}} {
		if v.val != "" {
			*v.dst = &v.val
		}
	}
	e.write(func(q *Queries) error { return q.SaveMember(e.ctx, p) })
}

func (e *peopleEnv) decide(id string, yes bool) error {
	officer := "u-priya"
	return e.db.Write(e.ctx, func(q *Queries) error {
		return q.DecideReview(e.ctx, id, yes, AuditEntry{ActorUserID: &officer, CreatedAt: 3000})
	})
}

func (e *peopleEnv) pending() []MatchReview {
	e.t.Helper()
	rs, err := e.db.Read().PendingReviews(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return rs
}

func (e *peopleEnv) counts(event string, registered, checkedIn, reflections, matched int) {
	e.t.Helper()
	all, err := e.db.Read().EventCounts(e.ctx, event)
	if err != nil {
		e.t.Fatal(err)
	}
	if got, want := *all[event], (Counts{registered, checkedIn, reflections, matched}); got != want {
		e.t.Errorf("counts %+v, want %+v", got, want)
	}
}

func (e *peopleEnv) survey(event string, emails ...string) {
	e.t.Helper()
	in := []ReflectionIn{}
	for _, email := range emails {
		in = append(in, ReflectionIn{ID: "r-" + email, Email: email, SubmittedAt: 9})
	}
	e.write(func(q *Queries) error { return q.UpsertReflections(e.ctx, event, in, 1) })
}

func TestASharedEmailGoesToTheStrongerClaimOrNobody(t *testing.T) {
	t.Parallel()
	const viewOwner = `SELECT person_kind, CASE person_kind WHEN 'member' THEN person_id END FROM person_events WHERE hosted`
	for _, c := range []struct {
		what                         string
		firstUW, firstCS, firstPers  string
		secondUW, secondCS, secondPe string
		owner                        string
	}{
		{"UW beats personal", "x@uw.example", "", "", "", "", "x@uw.example", "m-1"},
		{"UW beats CS, whoever joined first", "", "x@uw.example", "", "x@uw.example", "", "", "m-2"},
		{"CS beats personal", "", "", "x@uw.example", "", "x@uw.example", "", "m-2"},
		{"two UW claims", "x@uw.example", "", "", "X@uw.example ", "", "", ""},
		{"two personal claims", "", "", "x@uw.example", "", "", "x@uw.example", ""},
	} {
		t.Run(c.what, func(t *testing.T) {
			e := newPeopleEnv(t)
			e.memberCS("m-1", "Ava", "Romero", c.firstUW, c.firstCS, c.firstPers, "2025-01-01")
			e.memberCS("m-2", "Zed", "Later", c.secondUW, c.secondCS, c.secondPe, "2026-12-01")
			e.attach("ev-1", guest("x@uw.example", "Ava R", "g1", 5))
			e.merge()
			want, view := "x@uw.example|"+c.owner+"|0|email", "member|"+c.owner
			if c.owner == "" {
				want, view = "x@uw.example|-|1|none", "attendee|-"
			}
			e.want("the matcher", []string{want}, guestOwners, "ev-1")
			e.write(func(q *Queries) error {
				return q.SetLumaHosts(e.ctx, "ev-1", []LumaHost{{"h", "x@uw.example", ""}})
			})
			e.want("person_events", []string{view}, viewOwner)
		})
	}
}

// Someone signs up later with Ava's UW address as their personal email.
func TestALaterSignupCannotTakeAMembersAttendance(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.memberCS("m-ava", "Ava", "Romero", "ava@uw.example", "", "", "2025-01-01")
	g := guest("ava@uw.example", "Ava Romero", "g1", 5)
	e.attach("ev-1", g)
	e.memberCS("m-late", "Zed", "Later", "", "", "ava@uw.example", "2026-12-01")
	e.merge()
	e.attach("ev-1", g) // the next Luma Plus pass
	e.want("still Ava's", []string{"ava@uw.example|m-ava|0|email"}, guestOwners, "ev-1")
}

// An officer can still settle an address two records claim.
func TestAnOfficersAnswerSettlesASharedEmail(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.memberCS("m-ava", "Ava", "Romero", "", "", "shared@mail.example", "2025-01-01")
	e.memberCS("m-bo", "Bo", "Romero", "", "", "shared@mail.example", "2025-01-01")
	e.attach("ev-1", guest("shared@mail.example", "Ava Romero", "g1", 5))
	rs := e.pending()
	if len(rs) != 1 || rs[0].MemberID != "m-ava" {
		t.Fatalf("asked %+v", rs)
	}
	if err := e.decide(rs[0].ID, true); err != nil {
		t.Fatal(err)
	}
	e.merge()
	e.attach("ev-2", guest("shared@mail.example", "A. R.", "g2", 5))
	e.want("both events", []string{"ev-1|m-ava", "ev-2|m-ava"}, `SELECT event_id, member_id FROM event_guests ORDER BY event_id`)
}

// wrongYes: Jordan declined, another Jordan Lee came, and an officer said they are one person.
func wrongYes(t *testing.T) *peopleEnv {
	e := newPeopleEnv(t)
	e.memberCS("m-jo", "Jordan", "Lee", "jordan@uw.example", "", "", "2025-01-01")
	declined, came := guest("jordan@uw.example", "Jordan Lee", "g1", 0), guest("jlee@mail.example", "Jordan Lee", "g2", 50)
	status, later, sooner := "declined", int64(100), int64(10)
	declined.ApprovalStatus, declined.RegisteredAt, came.RegisteredAt = &status, &later, &sooner
	e.attach("ev-1", declined, came)
	e.attach("ev-2", guest("jlee@mail.example", "Jordan Lee", "g3", 60))
	e.survey("ev-1", "jlee@mail.example")
	if err := e.decide(e.pending()[0].ID, true); err != nil {
		t.Fatal(err)
	}
	e.want("one row per event", []string{"ev-1|m-jo|approved|10|50", "ev-2|m-jo|approved|-|60"}, `SELECT event_id, member_id, approval_status, registered_at, checked_in_at FROM event_guests ORDER BY event_id`)
	return e
}

func TestTheMergeAuditHoldsBothRowsAsTheyWere(t *testing.T) {
	t.Parallel()
	e := wrongYes(t)
	var raw string
	if err := e.db.R.QueryRow(`SELECT after_json FROM audit_log WHERE action = 'attendee.merged'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	type row struct {
		ID, Email, ApprovalStatus, LumaGuestID string
		MemberID, AttendeeID                   *string
		RegisteredAt, CheckedInAt              *int64
	}
	var entry struct {
		ReviewID string
		Rows     []struct {
			EventID, GuestRow string
			Was               row
			Kept              *row
		}
	}
	if err := json.Unmarshal([]byte(raw), &entry); err != nil {
		t.Fatal(err)
	}
	if len(entry.Rows) != 2 || entry.ReviewID == "" {
		t.Fatalf("audit %s", raw)
	}
	first := entry.Rows[0]
	if first.EventID != "ev-1" || first.Kept == nil || first.Kept.ID != first.GuestRow || first.Kept.ApprovalStatus != "declined" || first.Kept.CheckedInAt != nil ||
		first.Kept.RegisteredAt == nil || *first.Kept.RegisteredAt != 100 || first.Kept.LumaGuestID != "g1" {
		t.Errorf("what the kept row said before is missing: %s", raw)
	}
	if first.Was.Email != "jlee@mail.example" || first.Was.AttendeeID == nil || first.Was.CheckedInAt == nil || *first.Was.CheckedInAt != 50 {
		t.Errorf("the dropped row is missing: %s", raw)
	}
	if entry.Rows[1].Kept != nil || entry.Rows[1].Was.AttendeeID == nil {
		t.Errorf("a moved row: %s", raw)
	}
	e.want("the survey answer keeps its address", []string{"jlee@mail.example"}, `SELECT email FROM reflections`)
}

// The real owner of the address joins: their events come back to them and Jordan's row says
// declined again.
func TestAWrongYesHealsWhenTheRealOwnerJoins(t *testing.T) {
	t.Parallel()
	e := wrongYes(t)
	e.memberCS("m-jo2", "Jordan", "Lee", "", "", "jlee@mail.example", "2026-12-01")
	for range 2 {
		e.merge()
		e.want("each has their own", []string{"ev-1|m-jo|declined|100|-", "ev-1|m-jo2|approved|10|50", "ev-2|m-jo2|approved|-|60"},
			`SELECT event_id, member_id, approval_status, registered_at, checked_in_at FROM event_guests ORDER BY event_id, member_id`)
		e.want("the answer is withdrawn, once", []string{"0|1|1"}, `SELECT (SELECT count(*) FROM member_emails), (SELECT count(*) FROM audit_log WHERE action = 'member_email.removed'), (SELECT count(*) FROM audit_log WHERE action = 'attendance.moved')`)
	}
	e.counts("ev-1", 1, 1, 1, 1)
}

func TestCorrectingAnEmailMovesTheHistory(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.memberCS("m-x", "Xan", "Wong", "xan@uw.example", "", "shared@mail.example", "2025-01-01")
	// ev-1: only the mistaken address. ev-2: Xan came as well, so the two are combined.
	e.attach("ev-1", guest("shared@mail.example", "Yui Tan", "g1", 50))
	e.attach("ev-2", guest("xan@uw.example", "Xan Wong", "g2", 0), guest("shared@mail.example", "Yui Tan", "g3", 60))
	e.memberCS("m-x", "Xan", "Wong", "xan@uw.example", "", "", "2025-01-01")
	e.merge()
	e.want("nobody's address: the row stays", []string{"shared@mail.example|m-x|0|email"}, guestOwners, "ev-1")
	e.memberCS("m-y", "Yui", "Tan", "", "", "shared@mail.example", "2025-02-01")
	e.merge()
	e.want("moved to Yui", []string{"ev-1|shared@mail.example|m-y|50", "ev-2|shared@mail.example|m-y|60", "ev-2|xan@uw.example|m-x|-"},
		`SELECT event_id, email, member_id, checked_in_at FROM event_guests ORDER BY event_id, email`)
	e.want("audited", []string{"m-x"}, `SELECT entity_id FROM audit_log WHERE action = 'attendance.moved' AND after_json LIKE '%"memberId":"m-y"%' AND after_json LIKE '%shared@mail.example%'`)
}

func TestRegisteringAgainUnderANewIDKeepsTheHistory(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	uw := "xan@uw.example"
	e.memberCS("m-old", "Xan", "Wong", uw, "", "", "2025-01-01")
	e.attach("ev-1", guest(uw, "Xan Wong", "g1", 50))
	e.attach("ev-2", guest(uw, "Xan Wong", "g2", 0))
	e.write(func(q *Queries) error {
		return q.ReplaceMembers(e.ctx, []cloudflare.Person{{ID: "m-new", FirstName: "Xan", LastName: "Wong", UWEmail: &uw, JoinDate: "2026-12-01"}}, nil, 1)
	})
	e.merge()
	e.want("both visits", []string{"ev-1|m-new|50", "ev-2|m-new|-"}, `SELECT event_id, member_id, checked_in_at FROM event_guests ORDER BY event_id`)
}

func TestAQuestionClosesWhenTheNameNoLongerFits(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.memberCS("m-jo", "Jordan", "Lee", "jordan@uw.example", "", "", "2025-01-01")
	e.attach("ev-1", guest("jlee@mail.example", "Jordan Lee", "g1", 50))
	id := e.pending()[0].ID
	e.memberCS("m-jo2", "Jordan", "Lee", "jordan2@uw.example", "", "", "2026-12-01")
	if err := e.decide(id, true); err == nil {
		t.Error("an answer was taken although two members have the name")
	}
	e.merge()
	if rs := e.pending(); len(rs) != 0 {
		t.Errorf("still asked: %+v", rs)
	}
	e.want("a plain attendee", []string{"jlee@mail.example|-|1|none"}, guestOwners, "ev-1")
	// One Jordan again: the question is back. Then Luma says the guest is Pat Stone.
	e.write(func(q *Queries) error { return q.Exec(e.ctx, `DELETE FROM members_mirror WHERE person_id = 'm-jo2'`) })
	e.merge()
	if rs := e.pending(); len(rs) != 1 {
		t.Fatalf("asked %+v", rs)
	}
	e.attach("ev-1", guest("jlee@mail.example", "Pat Stone", "g1", 50))
	if rs := e.pending(); len(rs) != 0 {
		t.Errorf("Pat is still asked to be Jordan: %+v", rs)
	}
	e.want("a plain attendee again", []string{"jlee@mail.example|-|1|none"}, guestOwners, "ev-1")
}

func TestASavedEmailIsIgnoredWhileItsMemberIsGone(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.exec(`INSERT INTO member_emails VALUES('old@mail.example','m-gone',NULL,1)`)
	if res := e.attach("ev-1", guest("old@mail.example", "Old Member", "g1", 50)); res.Members != 0 || res.AttendeesNew != 1 {
		t.Errorf("counted as a member: %+v", res)
	}
	e.want("an attendee", []string{"old@mail.example|-|1|none"}, guestOwners, "ev-1")
	e.memberCS("m-gone", "Old", "Member", "gone@uw.example", "", "", "2025-01-01")
	e.merge()
	e.want("theirs again once they return", []string{"old@mail.example|m-gone|0|alias"}, guestOwners, "ev-1")
}

func TestDeletingAnEventForgetsItsAttendees(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.memberCS("m-jo", "Jordan", "Lee", "jordan@uw.example", "", "", "2025-01-01")
	e.memberCS("m-ada", "Ada", "Osei", "ada@uw.example", "", "", "2025-01-01")
	e.attach("ev-1", guest("jlee@mail.example", "Jordan Lee", "g1", 50), guest("b@mail.example", "Bo Bo", "g2", 50), guest("host@mail.example", "Hana", "g3", 50), guest("ada@mail.example", "Ada Osei", "g4", 0))
	e.attach("ev-2", guest("b@mail.example", "Bo Bo", "g5", 50))
	for _, r := range e.pending() {
		if r.MemberID == "m-ada" {
			if err := e.decide(r.ID, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.write(func(q *Queries) error {
		return q.SetLumaHosts(e.ctx, "ev-3", []LumaHost{{"h", "host@mail.example", "Hana"}})
	})
	e.write(func(q *Queries) error { return q.DeleteEvent(e.ctx, "ev-1") })
	e.want("attendees with another event", []string{"b@mail.example", "host@mail.example"}, `SELECT email FROM attendees ORDER BY email`)
	e.want("only the answer not to ask again", []string{"ada@mail.example|rejected"}, `SELECT email, status FROM match_reviews`)
	e.write(func(q *Queries) error { return q.SetLumaHosts(e.ctx, "ev-3", nil) })
	e.want("no longer a host either", []string{"b@mail.example"}, `SELECT email FROM attendees`)
}

func TestASurveyMatchesAnyAddressTheGuestUsed(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"survey last", "survey first"} {
		t.Run(order, func(t *testing.T) {
			e := newPeopleEnv(t)
			e.memberCS("m-ada", "Ada", "Osei", "ada@uw.example", "", "ada@home.example", "2025-01-01")
			if order == "survey first" {
				e.survey("ev-1", "ada@home.example")
			}
			e.attach("ev-1", guest("ada@uw.example", "Ada", "g1", 0), guest("ada@home.example", "Ada", "g2", 50))
			if order == "survey last" {
				e.survey("ev-1", "ada@home.example")
			}
			e.counts("ev-1", 1, 1, 1, 1)
			e.survey("ev-1", "ada@uw.example") // she answers from the other address as well
			e.counts("ev-1", 1, 1, 1, 1)
		})
	}
	t.Run("address changed on Luma", func(t *testing.T) {
		e := newPeopleEnv(t)
		e.attach("ev-1", guest("typo@mail.example", "Ada", "g1", 50), guest("other@mail.example", "Oth Er", "g2", 0))
		e.survey("ev-1", "typo@mail.example")
		e.attach("ev-1", guest("ada@mail.example", "Ada", "g1", 50))
		e.counts("ev-1", 2, 1, 1, 1)
		// Someone else registers with the old address: the answer is theirs to claim, not Ada's.
		e.attach("ev-1", guest("typo@mail.example", "Ty Po", "g9", 0))
		e.counts("ev-1", 3, 1, 1, 0)
	})
}

func TestTheRegisteredAddressWinsInAnyOrder(t *testing.T) {
	t.Parallel()
	declined, approved := guest("ada@uw.example", "Ada", "g1", 0), guest("ada@home.example", "Ada", "g2", 0)
	status := "declined"
	declined.ApprovalStatus = &status
	for _, order := range [][]GuestIn{{declined, approved}, {approved, declined}} {
		e := newPeopleEnv(t)
		e.memberCS("m-ada", "Ada", "Osei", "ada@uw.example", "", "ada@home.example", "2025-01-01")
		e.attach("ev-1", order...)
		e.counts("ev-1", 1, 0, 0, 0)
		e.attach("ev-1", order[1], order[0])
		e.attach("ev-1", declined) // a webhook brings one guest at a time
		e.counts("ev-1", 1, 0, 0, 0)
		gone := approved
		gone.ApprovalStatus = &status
		e.attach("ev-1", gone)
		e.counts("ev-1", 0, 0, 0, 0)
	}
}

// One of a member's two registrations moves to another member's address, and back.
func TestACombinedRowSplitsWhenOneAddressChanges(t *testing.T) {
	t.Parallel()
	e := newPeopleEnv(t)
	e.memberCS("m-ada", "Ada", "Osei", "ada@uw.example", "", "ada@home.example", "2025-01-01")
	e.memberCS("m-fr", "Fr", "Iend", "", "", "friend@mail.example", "2025-01-01")
	e.attach("ev-1", guest("ada@uw.example", "Ada", "g1", 0), guest("ada@home.example", "Ada", "g2", 50))
	e.attach("ev-1", guest("friend@mail.example", "Fr Iend", "g2", 50))
	e.want("two people", []string{"ada@uw.example|m-ada|-|g1", "friend@mail.example|m-fr|50|g2"}, `SELECT email, member_id, checked_in_at, luma_guest_id FROM event_guests ORDER BY email`)
	e.attach("ev-1", guest("ada@uw.example", "Ada", "g2", 50))
	e.want("and together again", []string{"ada@uw.example|m-ada|50|g2"}, `SELECT email, member_id, checked_in_at, luma_guest_id FROM event_guests`)
	e.want("no attendee left", []string{"0"}, `SELECT count(*) FROM attendees`)
}

func TestHostingCountsTheSameFromBothSources(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"dashboard", "Luma", "both"} {
		t.Run(source, func(t *testing.T) {
			e := newPeopleEnv(t)
			e.attach("ev-1", guest("priya@uw.example", "Priya", "g1", 5))
			if source != "Luma" {
				e.exec(`INSERT INTO event_host_officers(event_id,user_id) VALUES('ev-1','u-priya')`)
			}
			if source != "dashboard" {
				e.write(func(q *Queries) error {
					return q.SetLumaHosts(e.ctx, "ev-1", []LumaHost{{"h", "priya@uw.example", ""}})
				})
			}
			e.want("an attendee who hosts", []string{"attendee|1|1|1"}, `SELECT person_kind, rsvp, attended, hosted FROM person_events`)
		})
	}
}

// before0058 is a database as it was before the people migration.
func before0058(t *testing.T) (*sql.DB, func(string, ...any)) {
	t.Helper()
	db, err := sql.Open(driverName, "file:"+t.TempDir()+"/upgrade.db?_foreign_keys=on")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	must := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("%.80s: %v", query, err)
		}
	}
	must(`CREATE TABLE schema_migrations(name TEXT PRIMARY KEY,applied_at INTEGER NOT NULL)`)
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "0058" {
			continue
		}
		raw, err := migrationFS.ReadFile("migrations/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range strings.Split(string(raw), "--> statement-breakpoint") {
			if strings.TrimSpace(statement) != "" {
				must(statement)
			}
		}
		must(`INSERT INTO schema_migrations VALUES(?,0)`, entry.Name())
	}
	return db, must
}

func TestMigrationFollowsTheSameRules(t *testing.T) {
	t.Parallel()
	db, must := before0058(t)
	must(`INSERT INTO events(id,name,starts_at) VALUES('e','E','2026-12-01T19:00:00Z'),('f','F','2026-12-02T19:00:00Z')`)
	must(`INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES
		('m-ava','Ava','Romero','ava@uw.example','2025-01-01',0,'{}'), ('m-late','Zed','Later',NULL,'2026-12-01',0,'{"personal_email":"ava@uw.example"}'),
		('m-ada','Ada','Osei','ada@uw.example','2025-01-01',0,'{"personal_email":"ada@home.example"}'),
		('m-t1','T','One',NULL,'2025-01-01',0,'{"personal_email":"tie@mail.example"}'), ('m-t2','T','Two',NULL,'2026-01-01',0,'{"personal_email":"tie@mail.example"}')`)
	must(`INSERT INTO event_guests(id,event_id,email,name,luma_guest_id,approval_status,registered_at,checked_in_at,created_at) VALUES
		('ava','e','ava@uw.example','Ava','g0','approved',1,5,1),
		('tie','e','tie@mail.example','Tie','g9','approved',1,5,1),
		('ada1','e','ada@uw.example','Ada','g1','declined',20,NULL,1), ('ada2','e','ada@home.example','Ada','g2','approved',10,6,2),
		('old','e','old@mail.example','Bo','g3','approved',3,7,1), ('new','e','new@mail.example',NULL,'g3','approved',NULL,NULL,2),
		('ada3','f','typo@mail.example','Ada','g4','approved',4,8,1), ('ada4','f','ada@home.example','Ada','g4','approved',NULL,NULL,2), ('ada5','f','ada@uw.example','Ada','g5','approved',9,NULL,3)`)
	must(`INSERT INTO reflections(id,event_id,email,submitted_at) VALUES('r1','e','ada@home.example',9),('r2','e','old@mail.example',9),('r3','f','typo@mail.example',9)`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	e := &peopleEnv{t: t, db: &DB{R: db, W: db}, ctx: context.Background()}
	e.want("guests", []string{
		"e|ada1|m-ada|approved|10|6|g1", "e|ava|m-ava|approved|1|5|g0", "e|new|new@mail.example|approved|3|7|g3", "e|tie|tie@mail.example|approved|1|5|g9",
		"f|ada4|m-ada|approved|4|8|g4",
	}, `SELECT g.event_id, g.id, coalesce(g.member_id, a.email), g.approval_status, g.registered_at, g.checked_in_at, g.luma_guest_id FROM event_guests g LEFT JOIN attendees a ON a.id = g.attendee_id ORDER BY g.event_id, g.id`)
	e.want("Bo keeps the name the old row had", []string{"new@mail.example|Bo|3", "tie@mail.example|Tie|1"}, `SELECT email, name, first_seen_at FROM attendees ORDER BY email`)
	e.want("every registration is kept", []string{"ada1|ada@home.example|0", "ada1|ada@uw.example|0", "ada4|ada@home.example|0", "ada4|ada@uw.example|0", "ada4|typo@mail.example|1", "new|old@mail.example|1"},
		`SELECT guest_row_id, email, former FROM event_guest_addresses ORDER BY 1, 2`)
	e.want("totals and people agree", []string{"e|4|4", "f|1|1"}, `SELECT event_id, count(*), (SELECT count(*) FROM person_events p WHERE p.event_id = g.event_id AND p.attended) FROM event_guests g GROUP BY event_id`)
	e.want("nothing dangles", []string{"0"}, `SELECT count(*) FROM pragma_foreign_key_check`)
	e.want("no leftovers", []string{"0"}, `SELECT count(*) FROM sqlite_schema WHERE name LIKE 'people_fold%'`)
	q := &Queries{q: db}
	for event, want := range map[string]Counts{"e": {4, 4, 2, 2}, "f": {1, 1, 1, 1}} {
		if got, err := q.EventCounts(e.ctx, event); err != nil || *got[event] != want {
			t.Errorf("%s counts %+v %v, want %+v", event, got[event], err, want)
		}
	}
}
