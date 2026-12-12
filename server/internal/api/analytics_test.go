package api

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/store"
)

// The club of TestAnalytics, small enough to count by hand. Today is Saturday October 31, 2026.
//
//	             Mixer  Demo   BBQ    Kickoff  Hack
//	             Apr 10 May 31 Jul 10 Sep 25   Oct 23   joined
//	ana    member  x      x      x      x        x      Oct 1, 2025
//	ben    member  x      x             x        x      Apr 10, 2026 (the day of his first event)
//	cat    member  x             x                      Jul 20, 2026
//	dan    member  x                    x        r      Sep 28, 2026
//	eve    member         w                             Sep 30, 2026
//	fay    member         r                             Feb 1, 2024
//	gus    member                x      x        x      Sep 1, 2026, an active officer
//	hal    removed x      x      x
//	xan    attendee x     x             r
//	yun    attendee x     x      x               r
//	zoe    attendee r                   x        x
//	nobody deleted x
//
// x checked in, r registered and did not come, w waitlisted (not a registration).
// The Demo started at 11:30 PM on May 31, which is June in UTC and Spring for the club.
// Besides these: Panel (Oct 9) has two registrations and no check-ins, Talk is in November,
// and Offsite was cancelled.
func analyticsClub(t testing.TB) (*testEnv, actor, actor) {
	e, owner := newBareEnv(t)
	ctx := context.Background()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.db.W.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	for _, u := range [][3]string{{"u-gus", "Gus Officer", "gus@uw.example"}, {"u-plain", "Plain Officer", "plain@uw.example"}} {
		if err := e.db.Write(ctx, func(q *store.Queries) error {
			return q.InsertUser(ctx, store.User{ID: u[0], DiscordID: "9000000000000000" + fmt.Sprint(len(u[0])) + "1", Name: u[1], SchoolEmail: &u[2], Role: "officer", Active: true})
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range [][2]string{{"ana", "2025-10-01"}, {"ben", "2026-04-10"}, {"cat", "2026-07-20"}, {"dan", "2026-09-28"}, {"eve", "2026-09-30"}, {"fay", "2024-02-01"}, {"gus", "2026-09-01"}} {
		exec(`INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES(?,?,?,?,?,0,'{}')`,
			"m-"+m[0], strings.ToUpper(m[0][:1])+m[0][1:], "Member", m[0]+"@uw.example", m[1])
	}
	for _, a := range []string{"xan", "yun", "zoe"} {
		exec(`INSERT INTO attendees(id,email,name,first_seen_at,created_at) VALUES(?,?,?,1,1)`, "a-"+a, a+"@mail.example", strings.ToUpper(a[:1])+a[1:]+" Guest")
	}
	event := func(id, name, starts, status string, guests string) {
		t.Helper()
		if err := e.db.Write(ctx, func(q *store.Queries) error {
			return q.InsertEvent(ctx, store.Event{ID: id, Name: name, StartsAt: starts, Status: status})
		}); err != nil {
			t.Fatal(err)
		}
		at, err := time.Parse(time.RFC3339, starts)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range strings.Fields(guests) {
			who, how, _ := strings.Cut(g, ":")
			var member, attendee, in any
			switch {
			case strings.Contains("ana ben cat dan eve fay gus hal", who):
				member = "m-" + who
			case who != "nobody":
				attendee = "a-" + who
			}
			status := "approved"
			if how == "w" {
				status = "waitlist"
			}
			if how == "" {
				in = at.Add(5 * time.Minute).UnixMilli()
			}
			exec(`INSERT INTO event_guests(id,event_id,email,name,approval_status,checked_in_at,member_id,attendee_id,created_at) VALUES(?,?,?,?,?,?,?,?,1)`,
				id+"-"+who, id, who+"@guest.example", who, status, in, member, attendee)
		}
	}
	event("mixer", "Mixer", "2026-04-10T18:00:00-07:00", "published", "ana ben cat dan hal xan yun nobody zoe:r")
	event("demo", "Demo", "2026-05-31T23:30:00-07:00", "published", "ana ben hal xan yun eve:w fay:r")
	event("bbq", "BBQ", "2026-07-10T12:00:00-07:00", "published", "ana cat gus hal yun")
	event("kickoff", "Kickoff", "2026-09-25T18:00:00-07:00", "completed", "ana ben dan gus zoe xan:r")
	event("panel", "Panel", "2026-10-09T18:00:00-07:00", "published", "zoe:r xan:r")
	event("hack", "Hack Night", "2026-10-23T18:00:00-07:00", "published", "ana ben gus zoe dan:r yun:r")
	event("talk", "Talk", "2026-11-20T18:00:00-08:00", "published", "ana:r zoe:r")
	event("offsite", "Offsite", "2026-10-02T18:00:00-07:00", "cancelled", "ana:r ben:r")
	for i, g := range []string{"ana@guest.example", "zoe@guest.example", "dan@guest.example", "stranger@guest.example"} {
		exec(`INSERT INTO reflections(id,event_id,email,submitted_at,created_at) VALUES(?,'hack',?,1,1)`, fmt.Sprint("r", i), g)
	}
	exec(`INSERT INTO event_host_officers(event_id,user_id,position) VALUES('hack','u-gus',0),('hack','u-plain',1)`)
	exec(`INSERT INTO event_luma_hosts(event_id,host_id,email,name) VALUES('hack','h1','gus@uw.example','Gus on Luma'),('hack','h2','xan@mail.example','Xan on Luma'),('hack','h3','nobody@else.example','Somebody')`)
	return e, e.as(owner), e.as("u-plain")
}

func wantJSON(t *testing.T, r reply, path string, want any) {
	t.Helper()
	keys := []any{}
	for _, k := range strings.Split(path, ".") {
		var i int
		if _, err := fmt.Sscanf(k, "%d", &i); err == nil && fmt.Sprint(i) == k {
			keys = append(keys, i)
		} else {
			keys = append(keys, k)
		}
	}
	got := r.at(keys...)
	if f, ok := got.(float64); ok {
		var w float64
		switch v := want.(type) {
		case int:
			w = float64(v)
		case float64:
			w = v
		default:
			t.Errorf("%s = %v, want %v", path, got, want)
			return
		}
		if math.Abs(f-w) > 1e-9 {
			t.Errorf("%s = %v, want %v", path, f, w)
		}
		return
	}
	if got != want {
		t.Errorf("%s = %v, want %v", path, got, want)
	}
}

// termRow is the index of a term in a part's "terms".
func termRow(t *testing.T, r reply, term string) string {
	t.Helper()
	for i := range r.list("terms") {
		if r.str("terms", i, "term") == term {
			return fmt.Sprintf("terms.%d.", i)
		}
	}
	t.Fatalf("no %s in %s", term, r.Raw)
	return ""
}

func TestAnalyticsAttendanceByHand(t *testing.T) {
	e, _, plain := analyticsClub(t)
	r := e.mustOK(e.get("/api/analytics/attendance", plain))
	wantJSON(t, r, "scope.term", "fall-2026")
	wantJSON(t, r, "scope.firstCheckInOn", "2026-04-10")
	wantJSON(t, r, "scope.erasedCheckIns", 1)
	wantJSON(t, r, "scope.termEvents", 3) // Kickoff, Panel, Hack Night
	wantJSON(t, r, "scope.termCheckedIn", 2)
	wantJSON(t, r, "scope.officersLeftOut", nil)

	// View 1: active people per term.
	for term, want := range map[string][2]int{"spring-2026": {5, 2}, "summer-2026": {4, 1}, "fall-2026": {4, 1}, "fall-2025": {0, 0}} {
		wantJSON(t, r, termRow(t, r, term)+"members", want[0])
		wantJSON(t, r, termRow(t, r, term)+"attendees", want[1])
	}
	// View 2: term-to-term retention.
	su, fa, sp := termRow(t, r, "summer-2026")+"returned.", termRow(t, r, "fall-2026")+"returned.", termRow(t, r, "spring-2026")+"returned."
	wantJSON(t, r, su+"members.n", 3) // ana, cat, hal of ana, ben, cat, dan, hal
	wantJSON(t, r, su+"members.rate", 3.0/5)
	wantJSON(t, r, su+"everyone.n", 4) // and yun of xan, yun
	wantJSON(t, r, su+"everyone.rate", 4.0/7)
	wantJSON(t, r, fa+"members.n", 2)      // ana, gus of ana, cat, gus, hal
	wantJSON(t, r, fa+"members.of", 4)     // too few for a share
	wantJSON(t, r, fa+"members.rate", nil) //
	wantJSON(t, r, fa+"everyone.rate", 2.0/5)
	wantJSON(t, r, sp+"everyone.of", 0) // nobody to come back: not 0%
	wantJSON(t, r, sp+"everyone.rate", nil)
	// View 3: visit frequency, in Fall and in Spring.
	for i, want := range [][2]int{{1, 0}, {3, 1}, {0, 0}, {0, 0}} { // dan · ana, ben, gus and zoe
		wantJSON(t, r, fmt.Sprintf("frequency.%d.members", i), want[0])
		wantJSON(t, r, fmt.Sprintf("frequency.%d.attendees", i), want[1])
	}
	spring := e.mustOK(e.get("/api/analytics/attendance?term=spring-2026", plain))
	for i, want := range [][2]int{{2, 0}, {3, 2}, {0, 0}, {0, 0}} { // cat, dan · ana, ben, hal and xan, yun
		wantJSON(t, spring, fmt.Sprintf("frequency.%d.members", i), want[0])
		wantJSON(t, spring, fmt.Sprintf("frequency.%d.attendees", i), want[1])
	}
	// View 4: lapsed regulars. hal came as often and was removed, so is nobody to follow up.
	wantJSON(t, r, "lapsed.total", 1)
	wantJSON(t, r, "lapsed.people.0.name", "Yun Guest")
	wantJSON(t, r, "lapsed.people.0.visits", 3)
	wantJSON(t, r, "lapsed.people.0.lastVisit", "2026-07-10T19:00:00.000Z")
}

func TestAnalyticsGrowthByHand(t *testing.T) {
	e, _, plain := analyticsClub(t)
	r := e.mustOK(e.get("/api/analytics/growth", plain))
	// View 5: members over time. hal was removed and is in none of it.
	wantJSON(t, r, "members", 7)
	if n := len(r.list("terms")); n != 9 {
		t.Fatalf("%d terms from Spring 2024", n)
	}
	for i, want := range [][2]int{{1, 1}, {0, 1}, {0, 1}, {0, 1}, {0, 1}, {1, 2}, {1, 3}, {1, 4}, {3, 7}} {
		wantJSON(t, r, fmt.Sprintf("terms.%d.newMembers", i), want[0])
		wantJSON(t, r, fmt.Sprintf("terms.%d.members", i), want[1])
	}
	wantJSON(t, r, termRow(t, r, "fall-2026")+"cameFirst", 2) // dan and gus, not eve
	// View 6: attendee to member, by the term of the first check-in.
	sp, su, fa := termRow(t, r, "spring-2026"), termRow(t, r, "summer-2026"), termRow(t, r, "fall-2026")
	wantJSON(t, r, sp+"converted.n", 2) // ben and cat; dan joined a term too late
	wantJSON(t, r, sp+"converted.of", 6)
	wantJSON(t, r, sp+"converted.rate", 2.0/6)
	wantJSON(t, r, sp+"alreadyMembers", 1) // ana
	wantJSON(t, r, sp+"openUntil", nil)
	wantJSON(t, r, su+"converted.n", 1) // gus
	wantJSON(t, r, su+"converted.rate", nil)
	wantJSON(t, r, su+"openUntil", "2026-12-31")
	wantJSON(t, r, fa+"converted.of", 1) // zoe
	wantJSON(t, r, fa+"openUntil", "2027-05-31")
	// View 7: members who never came, by the term they joined.
	wantJSON(t, r, "neverCame.n", 2) // eve and fay
	wantJSON(t, r, "neverCame.rate", 2.0/7)
	wantJSON(t, r, fa+"neverCame", 1)
	wantJSON(t, r, "terms.0.neverCame", 1)
}

func TestAnalyticsEventsByHand(t *testing.T) {
	e, _, plain := analyticsClub(t)
	r := e.mustOK(e.get("/api/analytics/events", plain))
	// View 8: the scorecard, newest first. Not the cancelled event, nor next month's.
	if n := len(r.list("events")); n != 3 {
		t.Fatalf("%d events: %s", n, r.Raw)
	}
	for i, want := range []map[string]any{
		{"id": "hack", "registered": 6, "attended": 4, "showUpRate": 4.0 / 6, "firstTimers": 0, "memberShare": 3.0 / 4, "reflected": 2, "reflectionRate": 2.0 / 4},
		{"id": "panel", "registered": 2, "attended": 0, "showUpRate": nil, "firstTimers": 0, "memberShare": nil, "reflectionRate": nil},
		{"id": "kickoff", "registered": 6, "attended": 5, "showUpRate": 5.0 / 6, "firstTimers": 1, "memberShare": 4.0 / 5, "reflectionRate": nil},
	} {
		for k, v := range want {
			wantJSON(t, r, fmt.Sprintf("events.%d.%s", i, k), v)
		}
	}
	// gus hosts through the dashboard and on Luma: once. The third Luma host is nobody known.
	if n := len(r.list("events", 0, "hosts")); n != 3 {
		t.Fatalf("hosts %v", r.at("events", 0, "hosts"))
	}
	wantJSON(t, r, "events.0.hosts.0.id", "m-gus")
	wantJSON(t, r, "events.0.hosts.1.name", "Plain Officer")
	wantJSON(t, r, "events.0.hosts.1.id", nil)
	wantJSON(t, r, "events.0.hosts.2.name", "Xan Guest")
	// View 9: the show-up trend, oldest first. The Panel has no check-ins, so no share.
	wantJSON(t, r, "showUpLine", 0.72)
	if n := len(r.list("trend")); n != 5 {
		t.Fatalf("trend %s", r.Raw)
	}
	for i, want := range []float64{8.0 / 9, 5.0 / 6, 1, 5.0 / 6, 4.0 / 6} {
		wantJSON(t, r, fmt.Sprintf("trend.%d.showUpRate", i), want)
	}
	wantJSON(t, r, "showUp.events", 2)
	wantJSON(t, r, "showUp.rate", 9.0/12)
	// An earlier term's scorecard: the deleted guest is in the totals and is nobody's share.
	sp := e.mustOK(e.get("/api/analytics/events?term=spring-2026", plain))
	wantJSON(t, sp, "events.1.id", "mixer")
	wantJSON(t, sp, "events.1.attended", 8)
	wantJSON(t, sp, "events.1.registered", 9)
	wantJSON(t, sp, "events.1.firstTimers", 7)
	wantJSON(t, sp, "events.1.memberShare", 5.0/7)
	if n := len(sp.list("trend")); n != 2 {
		t.Errorf("the trend goes past the term: %d", n)
	}
}

func TestAnalyticsLeavesOutOfficers(t *testing.T) {
	e, _, plain := analyticsClub(t)
	r := e.mustOK(e.get("/api/analytics/attendance?officers=out", plain))
	wantJSON(t, r, "scope.officersLeftOut", 1)
	wantJSON(t, r, termRow(t, r, "fall-2026")+"members", 3)
	wantJSON(t, r, "frequency.1.members", 2)
	g := e.mustOK(e.get("/api/analytics/growth?officers=out", plain))
	wantJSON(t, g, "members", 6)
	wantJSON(t, g, termRow(t, g, "fall-2026")+"newMembers", 2)
	ev := e.mustOK(e.get("/api/analytics/events?officers=out", plain))
	wantJSON(t, ev, "events.0.registered", 5)
	wantJSON(t, ev, "events.0.attended", 3)
	wantJSON(t, ev, "events.0.memberShare", 2.0/3)
	wantJSON(t, ev, "events.0.reflected", 2)
	// Deactivated, gus is an officer no more.
	if _, err := e.db.W.Exec(`UPDATE users SET active = 0 WHERE id = 'u-gus'`); err != nil {
		t.Fatal(err)
	}
	wantJSON(t, e.mustOK(e.get("/api/analytics/attendance?officers=out", plain)), "scope.officersLeftOut", 0)
}

// Every number opens the people behind it, and the list is as long as the number.
func TestAnalyticsPeopleBehindEachNumber(t *testing.T) {
	e, owner, plain := analyticsClub(t)
	for _, c := range []struct {
		query string
		total int
		names string
		rest  [2]int // removed, deleted
	}{
		{"list=active&term=spring-2026", 7, "Ana Ben Cat Dan Xan Yun", [2]int{1, 0}},
		{"list=active&term=spring-2026&kind=attendee", 2, "Xan Yun", [2]int{}},
		{"list=returned&term=summer-2026", 4, "Ana Cat Yun", [2]int{1, 0}},
		{"list=not-returned&term=summer-2026&kind=member", 2, "Ben Dan", [2]int{}},
		{"list=visits&visits=2&term=fall-2026", 4, "Ana Ben Gus Zoe", [2]int{}},
		{"list=lapsed", 1, "Yun", [2]int{}},
		{"list=joined&term=fall-2026", 3, "Eve Dan Gus", [2]int{}}, // the newest first
		{"list=came-first&term=fall-2026", 2, "Dan Gus", [2]int{}},
		{"list=members&term=fall-2025", 2, "Ana Fay", [2]int{}},
		{"list=first-visit&term=spring-2026", 6, "Ana Ben Cat Dan Xan Yun", [2]int{}},
		{"list=first-visit&term=spring-2026&outcome=joined", 2, "Ben Cat", [2]int{}},
		{"list=first-visit&term=spring-2026&outcome=already", 1, "Ana", [2]int{}},
		{"list=first-visit&term=spring-2026&outcome=not", 3, "Dan Xan Yun", [2]int{}},
		{"list=never-came", 2, "Eve Fay", [2]int{}},
		{"list=never-came&joined=spring-2024", 1, "Fay", [2]int{}},
		{"list=never-came&joined=unknown", 0, "", [2]int{}},
		{"list=event-registered&event=mixer", 9, "Ana Ben Cat Dan Xan Yun Zoe", [2]int{1, 1}},
		{"list=event-attended&event=mixer", 8, "Ana Ben Cat Dan Xan Yun", [2]int{1, 1}},
		{"list=event-attended&event=mixer&kind=member", 5, "Ana Ben Cat Dan", [2]int{1, 0}},
		{"list=event-no-show&event=mixer", 1, "Zoe", [2]int{}},
		{"list=event-first-timers&event=kickoff", 1, "Zoe", [2]int{}},
		{"list=event-reflected&event=hack", 2, "Ana Zoe", [2]int{}},
		{"list=event-attended&event=hack&officers=out", 3, "Ana Ben Zoe", [2]int{}},
	} {
		r := e.mustOK(e.get("/api/analytics/people?"+c.query, plain))
		names := []string{}
		for i := range r.list("items") {
			names = append(names, strings.Fields(r.str("items", i, "name"))[0])
			if r.at("items", i, "potentialAlum") != nil {
				t.Errorf("%s: an officer without Admin sees a potential alum mark", c.query)
			}
		}
		if got := strings.Join(names, " "); got != c.names || int(r.num("total")) != c.total || int(r.num("removed")) != c.rest[0] || int(r.num("erased")) != c.rest[1] {
			t.Errorf("%s: %d %q, removed %d, deleted %d", c.query, r.num("total"), got, r.num("removed"), r.num("erased"))
		}
		if strings.Contains(string(r.Raw), "m-hal") || strings.Contains(string(r.Raw), "\"hal\"") {
			t.Errorf("%s names a removed member", c.query)
		}
	}
	// The mark: Admin only, and only a member can have it.
	e.mustOK(e.do("PUT", "/api/members/m-ana/potential-alum", map[string]any{}, owner))
	r := e.mustOK(e.get("/api/analytics/people?list=active&term=spring-2026", owner))
	wantJSON(t, r, "items.0.potentialAlum", true)
	wantJSON(t, r, "items.1.potentialAlum", false)
	wantJSON(t, r, "items.4.potentialAlum", nil) // an attendee
	wantJSON(t, r, "items.0.joinedOn", "2025-10-01")
	wantJSON(t, r, "items.0.visits", 5)
	wantJSON(t, r, "items.0.termVisits", 2)
	// Paging leaves a trace, as on Members.
	p := e.mustOK(e.get("/api/analytics/people?list=active&term=spring-2026&limit=2&offset=2", plain))
	if len(p.list("items")) != 2 || p.num("named") != 6 {
		t.Errorf("page %s", p.Raw)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='members.paged'`); n != int64(1) {
		t.Errorf("%v paging entries", n)
	}
}

func TestAnalyticsSaysWhatIsNotKnown(t *testing.T) {
	e, owner, _ := analyticsClub(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.db.W.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// A name match an officer has not answered: an attendee until then.
	exec(`INSERT INTO match_reviews(id,attendee_id,email,guest_name,candidate_person_id,created_at) VALUES('q1','a-yun','yun@mail.example','Yun Guest','m-eve',1)`)
	// A check-in at an event without a date, and a member whose join date says nothing.
	exec(`UPDATE events SET starts_at=NULL, starts_at_ms=NULL, tentative_from='2026-11-01', tentative_to='2026-11-30' WHERE id='talk'`)
	exec(`UPDATE event_guests SET checked_in_at=? WHERE id='talk-zoe'`, testNow.UnixMilli())
	exec(`UPDATE members_mirror SET join_date='soon' WHERE person_id='m-eve'`)
	r := e.mustOK(e.get("/api/analytics/attendance", owner))
	wantJSON(t, r, "scope.pendingMatches", 1)
	wantJSON(t, r, "scope.undatedCheckIns", 1)
	wantJSON(t, r, "lapsed.people.0.mayBeMember", true)
	wantJSON(t, r, "frequency.1.attendees", 1) // zoe still has two in Fall
	g := e.mustOK(e.get("/api/analytics/growth", owner))
	wantJSON(t, g, "noJoinDate", 1)
	wantJSON(t, g, "neverCameNoDate", 1)
	wantJSON(t, g, termRow(t, g, "fall-2026")+"members", 6)

	// A new club: nothing to count is null, never 0%.
	bare, first := newBareEnv(t)
	who := bare.as(first)
	a := bare.mustOK(bare.get("/api/analytics/attendance", who))
	wantJSON(t, a, "scope.firstCheckInOn", nil)
	wantJSON(t, a, "terms.0.returned.everyone.rate", nil)
	n := bare.mustOK(bare.get("/api/analytics/growth", who))
	wantJSON(t, n, "neverCame.rate", nil)
	wantJSON(t, n, "members", 0)
	v := bare.mustOK(bare.get("/api/analytics/events", who))
	wantJSON(t, v, "showUp.rate", nil)
	// Members and no check-ins yet: nobody could have come.
	exec(`DELETE FROM event_guests`)
	wantJSON(t, e.mustOK(e.get("/api/analytics/growth", owner)), "neverCame.rate", nil)
}

func TestAnalyticsAccessAndBadQuestions(t *testing.T) {
	e, _, plain := analyticsClub(t)
	for _, part := range []string{"attendance", "growth", "events", "people?list=lapsed"} {
		expectStatus(t, part, e.get("/api/analytics/"+part, anon), 401)
	}
	for _, q := range []string{"attendance?term=winter-2026", "attendance?officers=in", "people", "people?list=everyone", "people?list=visits", "people?list=event-attended", "people?list=never-came&joined=2024"} {
		expectStatus(t, q, e.get("/api/analytics/"+q, plain), 400)
	}
	expectStatus(t, "unknown event", e.get("/api/analytics/people?list=event-attended&event="+url.QueryEscape("no such"), plain), 404)
}

// 5,000 people (2,000 members, 3,000 attendees) and 300 events with 100 guests each, over six
// years: docs/api.md has the numbers.
func BenchmarkAnalytics(b *testing.B) {
	e, owner := newBareEnv(b)
	ctx := context.Background()
	tx, err := e.db.W.BeginTx(ctx, nil)
	if err != nil {
		b.Fatal(err)
	}
	exec := func(query string, args ...any) {
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			b.Fatal(err)
		}
	}
	for i := range 2000 {
		joined := testNow.AddDate(0, 0, -i).Format(time.DateOnly)
		exec(`INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES(?,?,?,?,?,0,'{}')`, fmt.Sprint("m", i), fmt.Sprint("Member", i), "Example", fmt.Sprintf("m%d@uw.example", i), joined)
	}
	for i := range 3000 {
		exec(`INSERT INTO attendees(id,email,name,first_seen_at,created_at) VALUES(?,?,?,1,1)`, fmt.Sprint("a", i), fmt.Sprintf("a%d@mail.example", i), fmt.Sprint("Guest ", i))
	}
	for i := range 300 {
		at := testNow.AddDate(0, 0, -7*i-1)
		id := fmt.Sprint("e", i)
		exec(`INSERT INTO events(id,name,starts_at,starts_at_ms,status,created_at,updated_at) VALUES(?,?,?,?,'published',1,1)`, id, fmt.Sprint("Event ", i), isoMs(at.UnixMilli()), at.UnixMilli())
		for g := range 100 {
			p := (i*37 + g*53 + g*g) % 5000
			var member, attendee, in any
			if p < 2000 {
				member = fmt.Sprint("m", p)
			} else {
				attendee = fmt.Sprint("a", p-2000)
			}
			if g%10 < 7 {
				in = at.UnixMilli()
			}
			email := fmt.Sprintf("g%d-%d@guest.example", g, i)
			exec(`INSERT INTO event_guests(id,event_id,email,approval_status,checked_in_at,member_id,attendee_id,created_at) VALUES(?,?,?,'approved',?,?,?,1)`, fmt.Sprint(id, "-", g), id, email, in, member, attendee)
			if g%20 == 0 {
				exec(`INSERT INTO reflections(id,event_id,email,submitted_at,created_at) VALUES(?,?,?,1,1)`, fmt.Sprint(id, "-", g), id, email)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	who := e.as(owner)
	for _, path := range []string{"attendance", "growth", "events", "people?list=active&limit=50", "people?list=members&limit=50", "people?list=event-attended&event=e1", "attendance?officers=out"} {
		b.Run(path, func(b *testing.B) {
			for range b.N {
				if r := e.get("/api/analytics/"+path, who); r.Status != 200 {
					b.Fatalf("%d %s", r.Status, r.Raw)
				}
			}
		})
	}
}
