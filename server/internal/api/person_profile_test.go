package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/store"
)

// timeline reads a profile's events as "name term tags".
func timeline(r reply) []string {
	out := []string{}
	for i := range r.list("events") {
		line := r.str("events", i, "name") + " " + r.str("events", i, "term")
		for _, tag := range []string{"rsvp", "attended", "hosted", "noShow", "beforeJoining", "upcoming", "cancelled"} {
			if r.at("events", i, tag) == true {
				line += " " + tag
			}
		}
		out = append(out, line)
	}
	return out
}

func figures(r reply) string {
	return fmt.Sprintf("%d %d %d %d/%d", r.num("figures", "rsvp"), r.num("figures", "attended"), r.num("figures", "hosted"), r.num("figures", "rate", "attended"), r.num("figures", "rate", "of"))
}

func emails(r reply) string {
	out := []string{}
	for i := range r.list("emails") {
		out = append(out, r.str("emails", i, "source")+":"+r.str("emails", i, "email"))
	}
	return strings.Join(out, " ")
}

func profileEnv(t *testing.T) *testEnv {
	e := newEnv(t)
	withD1(t, e)
	e.clock = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	for _, ev := range []struct{ id, name, at, status string }{
		{"p-1", "Autumn", "2025-12-31T23:30:00-08:00", "completed"}, // a day before the year ends in the club's zone
		{"p-2", "Walk-in", "2026-03-01T18:00:00-08:00", "completed"},
		{"p-3", "Missed", "2026-10-01T18:00:00-07:00", "completed"},
		{"p-4", "No door list", "2026-10-02T18:00:00-07:00", "completed"},
		{"p-5", "Called off", "2026-10-03T18:00:00-07:00", "cancelled"},
		{"p-6", "Soon", "2026-12-01T18:00:00-08:00", "published"},
	} {
		e.exec(`INSERT INTO events(id,name,starts_at,status,created_at,updated_at) VALUES(?,?,?,?,1,1)`, ev.id, ev.name, ev.at, ev.status)
	}
	guest := func(id, event, email, name, status string, member any, checked any) {
		if member == nil {
			e.exec(`INSERT INTO attendees(id,email,name,first_seen_at,created_at) VALUES('a-'||?1,?1,?2,1,1) ON CONFLICT DO NOTHING`, email, name)
			e.exec(`INSERT INTO event_guests(id,event_id,email,name,approval_status,checked_in_at,attendee_id,created_at) VALUES(?1,?2,?3,?4,?5,?6,'a-'||?3,1)`, id, event, email, name, status, checked)
			return
		}
		e.exec(`INSERT INTO event_guests(id,event_id,email,name,approval_status,checked_in_at,member_id,match,created_at) VALUES(?,?,?,?,?,?,?,'email',1)`, id, event, email, name, status, checked, member)
	}
	const priya, sam = "priya@uw.example", "sam@mail.example"
	guest("g1", "p-1", priya, "Priya Member", "approved", "m-priya", 5)
	guest("g2", "p-2", priya, "Priya Member", "waitlist", "m-priya", 5)
	guest("g3", "p-3", priya, "Priya Member", "approved", "m-priya", nil)
	guest("g4", "p-3", sam, "Sam Ray", "approved", nil, 5)
	guest("g5", "p-4", priya, "Priya Member", "approved", "m-priya", nil)
	guest("g6", "p-5", priya, "Priya Member", "approved", "m-priya", nil)
	guest("g7", "p-6", priya, "Priya Member", "approved", "m-priya", nil)
	return e
}

var priyaTimeline = []string{
	"Soon Fall 2026 rsvp upcoming", "Called off Fall 2026 rsvp cancelled", "No door list Fall 2026 rsvp", "Missed Fall 2026 rsvp noShow",
	"Walk-in Spring 2026 rsvp attended", "Autumn Fall 2025 rsvp attended beforeJoining",
}

func TestPersonProfileOfAMember(t *testing.T) {
	t.Parallel()
	e := profileEnv(t)
	expectStatus(t, "anonymous", e.get("/api/people/m-priya", anon), 401)
	r := e.mustOK(e.get("/api/people/m-priya", e.officer()))
	if r.str("kind") != "member" || r.str("name") != "Priya Member" || r.str("joinedTerm") != "Spring 2026" || r.str("member", "major") != "Design" || r.at("member", "demographics") != nil || strings.Contains(string(r.Raw), "private") {
		t.Errorf("facts: %s", r.Raw)
	}
	if got := timeline(r); strings.Join(got, "\n") != strings.Join(priyaTimeline, "\n") {
		t.Errorf("timeline\n%s", strings.Join(got, "\n"))
	}
	// Five registrations are left without the cancelled event; four of those have started. The
	// walk-in counts as registered, as on Home.
	if got := figures(r); got != "5 2 0 2/4" {
		t.Errorf("figures %s", got)
	}
	if got := emails(r); got != "uw:priya@uw.example cs:priya@cs.example personal:priya@home.example" {
		t.Errorf("emails %s", got)
	}
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Error("cached")
	}
}

func TestPersonProfileOfAnAttendee(t *testing.T) {
	t.Parallel()
	e := profileEnv(t)
	r := e.mustOK(e.get("/api/people/a-sam@mail.example", e.officer()))
	if r.str("kind") != "attendee" || r.str("name") != "Sam Ray" || r.at("member") != nil || figures(r) != "1 1 0 1/1" || emails(r) != "luma:sam@mail.example" || timeline(r)[0] != "Missed Fall 2026 rsvp attended" {
		t.Errorf("attendee: %s", r.Raw)
	}
	expectStatus(t, "nobody", e.get("/api/people/nobody", e.officer()), 404)
	// A file without registration times says when it was imported, which is later than the event.
	const seen = `UPDATE attendees SET first_seen_at=? WHERE id='a-sam@mail.example'`
	e.exec(seen, e.clock.UnixMilli())
	if r := e.mustOK(e.get("/api/people/a-sam@mail.example", e.officer())); r.str("firstSeenAt") != "2026-10-02T01:00:00.000Z" {
		t.Errorf("first seen at the event: %s", r.str("firstSeenAt"))
	}
	e.exec(seen, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli())
	if r := e.mustOK(e.get("/api/people/a-sam@mail.example", e.officer())); r.str("firstSeenAt") != "2026-09-01T00:00:00.000Z" {
		t.Errorf("first seen when they registered: %s", r.str("firstSeenAt"))
	}
}

// What they will host counts like what they have RSVP'd to, and a cancelled event like neither.
func TestPersonProfileCountsUpcomingHosting(t *testing.T) {
	t.Parallel()
	e := profileEnv(t)
	for _, id := range []string{"p-3", "p-5", "p-6"} {
		e.exec(`INSERT INTO event_luma_hosts(event_id,host_id,email,name) VALUES(?,'h-1','priya@uw.example','Priya Member')`, id)
	}
	r := e.mustOK(e.get("/api/people/m-priya", e.officer()))
	if got := figures(r); got != "5 2 2 2/4" {
		t.Errorf("figures %s", got)
	}
	if got := timeline(r)[0]; got != "Soon Fall 2026 rsvp hosted upcoming" {
		t.Errorf("newest %s", got)
	}
}

func TestPersonProfileOfARemovedMember(t *testing.T) {
	t.Parallel()
	e := profileEnv(t)
	owner, officer := e.owner(), e.officer()
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	// As in the directory, only people who can act on a removal see one.
	hidden := e.get("/api/people/m-priya", officer)
	expectStatus(t, "officer", hidden, 404)
	// The answer is the one for an address nobody ever had, so it doesn't say who was removed.
	if why := hidden.str("error", "message"); why != "This page isn't available to you." || string(e.get("/api/people/nobody", officer).Raw) != string(hidden.Raw) {
		t.Errorf("officer: %s", hidden.Raw)
	}
	if r := e.get("/api/people/nobody", owner); !strings.Contains(r.str("error", "message"), "who was deleted has no profile") {
		t.Errorf("owner: %s", r.Raw)
	}
	r := e.mustOK(e.get("/api/people/m-priya", owner))
	if r.str("kind") != "removed" || r.str("removal", "state") != "removed" || figures(r) != "5 2 0 2/4" || len(timeline(r)) != 6 {
		t.Errorf("removed: %s", r.Raw)
	}
	e.mustOK(e.do("PUT", "/api/members/m-priya/potential-alum", map[string]any{"note": "ask in spring"}, owner))
	if r := e.mustOK(e.get("/api/people/m-priya", owner)); r.str("potentialAlum", "note") != "ask in spring" {
		t.Errorf("alum: %s", r.Raw)
	}
	// The mark keeps the name after 30 days, for Admin alone.
	e.clock = e.clock.Add(31 * 24 * time.Hour)
	if err := e.srv.expireRemovedMembers(t.Context()); err != nil {
		t.Fatal(err)
	}
	owner = e.owner()
	r = e.mustOK(e.get("/api/people/m-priya", owner))
	if r.str("kind") != "removed" || r.str("name") != "Priya Member" || r.at("member") != nil || r.str("past", "personId") != "m-priya" || len(r.list("emails")) != 0 {
		t.Errorf("past: %s", r.Raw)
	}
	expectStatus(t, "an editor who isn't Admin", e.get("/api/people/m-priya", e.director()), 404)
}

func TestPotentialAlumMarkIsForAdminOnly(t *testing.T) {
	t.Parallel()
	e := profileEnv(t)
	e.mustOK(e.do("PUT", "/api/members/m-priya/potential-alum", map[string]any{}, e.owner()))
	if r := e.mustOK(e.get("/api/people/m-priya", e.owner())); r.at("potentialAlum") == nil {
		t.Errorf("owner: %s", r.Raw)
	}
	for name, who := range map[string]actor{"officer": e.officer(), "director": e.director()} {
		if r := e.mustOK(e.get("/api/people/m-priya", who)); r.at("potentialAlum") != nil {
			t.Errorf("%s: %s", name, r.Raw)
		}
	}
}

func TestUndoItsThemFromTheProfile(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.member("m-jordan", "Jordan", "Lee", "jordan@uw.example")
	e.mustOK(e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...))
	reviews := e.mustOK(e.get("/api/people/reviews", e.officer()))
	guest := reviews.str("matches", 0, "attendeeId")
	if r := e.mustOK(e.get("/api/people/"+guest, e.officer())); r.str("kind") != "attendee" {
		t.Fatalf("guest: %s", r.Raw)
	}
	e.mustOK(e.post("/api/people/reviews/"+reviews.str("matches", 0, "id"), map[string]any{"decision": "confirm"}, e.director()))
	// An old link to the guest opens the member.
	r := e.mustOK(e.get("/api/people/"+guest, e.officer()))
	if r.str("id") != "m-jordan" || emails(r) != "uw:jordan@uw.example confirmed:jlee.dev@mail.example" || r.str("emails", 1, "confirmedBy") == "" || len(r.list("merges")) != 1 || r.num("merges", 0, "events") != 1 || r.at("merges", 0, "blocked") != nil {
		t.Fatalf("member: %s", r.Raw)
	}
	undo := "/api/people/merges/" + r.str("merges", 0, "id") + "/undo"
	// The next file arrives before anyone notices.
	e.mustOK(e.importCSV(lumaCSV(t, "demo-day.csv"), "lumaEventId", "evt-demo", "eventName", "Demo day", "eventStartsAt", "2026-10-29T18:00:00-07:00"))
	expectStatus(t, "a plain officer", e.post(undo, map[string]any{}, e.officer()), 403)
	done := e.mustOK(e.post(undo, map[string]any{}, e.director()))
	if done.num("events") != 2 || done.str("personId") != guest || done.at("member") != nil {
		t.Errorf("undone: %s", done.Raw)
	}
	if r := e.mustOK(e.get("/api/people/"+guest, e.officer())); r.str("kind") != "attendee" || len(r.list("events")) != 2 {
		t.Errorf("the guest again: %s", r.Raw)
	}
	if r := e.mustOK(e.get("/api/people/m-jordan", e.officer())); len(r.list("events")) != 0 || len(r.list("merges")) != 0 || emails(r) != "uw:jordan@uw.example" {
		t.Errorf("the member: %s", r.Raw)
	}
	if r := e.mustOK(e.get("/api/people/reviews", e.officer())); len(r.list("matches")) != 0 {
		t.Errorf("asked again: %s", r.Raw)
	}
	expectStatus(t, "twice", e.post(undo, map[string]any{}, e.director()), 409)
}

func TestUndoItsThemSaysWhyItCannot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustOK(e.importCSV(lumaCSV(t, "hack-night.csv"), hackNight...))
	e.member("m-lena", "Lena", "T.", "lena.torres@mail.example")
	// The record has the email, so a sync gives it to the member.
	if err := e.db.Write(t.Context(), func(q *store.Queries) error {
		_, err := q.MergeAttendees(t.Context(), store.AuditEntry{CreatedAt: 1})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r := e.mustOK(e.get("/api/people/m-lena", e.officer()))
	if len(r.list("merges")) != 1 || !strings.Contains(r.str("merges", 0, "blocked"), "on their member record") || r.at("merges", 0, "answer") != false {
		t.Fatalf("merges: %s", r.Raw)
	}
	refusal := e.post("/api/people/merges/"+r.str("merges", 0, "id")+"/undo", map[string]any{}, e.director())
	expectStatus(t, "undo", refusal, 409)
	if !strings.Contains(refusal.str("error", "message"), "Nothing was changed. This email is on their member record") {
		t.Errorf("why: %s", refusal.Raw)
	}
}
