package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/lumasync"
	"officerdashboard/internal/lumasync/lumamock"
)

// What Delete, Undo and the 30 days do with a member's past events (#244's tables).

const zeldaRow = `INSERT INTO People(person_id,uw_email,first_name,last_name,preferred_name,cs_email,personal_email,join_date,agreed_to_membership_agreement) VALUES
 ('m-zelda','zelda@uw.example','Zelda','Quillfeather','Zee','zelda@cs.example','zelda@home.example','2026-01-04',1),
 ('m-ben','ben@uw.example','Ben','Ferrow',NULL,NULL,'ben@home.example','2026-01-05',1)`

const guestHead = "api_id,name,email,approval_status,checked_in_at\n"

// zeldaEnv has two more members, Zelda and Ben. Nothing else in the seed has their names.
func zeldaEnv(t *testing.T, e *testEnv) *fakeD1 {
	t.Helper()
	d1 := withD1(t, e)
	d1.exec(zeldaRow)
	syncMembers(t, e)
	return d1
}

// event imports a guest list as a Luma event of its own and returns the event's id.
func (e *testEnv) lumaEvent(n int, guests string) string {
	e.t.Helper()
	r := e.mustOK(e.importCSV(guestHead+guests, "lumaEventId", fmt.Sprintf("evt-%d", n), "eventName", fmt.Sprintf("Evening %d", n), "eventStartsAt", fmt.Sprintf("2026-10-%02dT18:00:00-07:00", n)))
	if r.str("eventId") == "" {
		e.t.Fatalf("no event: %s", r.Raw)
	}
	return r.str("eventId")
}

func (e *testEnv) survey(event, rows string) reply {
	e.t.Helper()
	return e.mustOK(e.importCSV("email,timestamp\n"+rows, "kind", "reflections", "eventId", event))
}

// found lists every table and column with one of these texts anywhere in the dashboard's database.
func (e *testEnv) found(texts ...string) []string {
	e.t.Helper()
	out := []string{}
	names := strings.Split(e.scalar(`SELECT group_concat(name) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).(string), ",")
	for _, table := range names {
		for _, column := range strings.Split(fmt.Sprint(e.scalar(`SELECT group_concat(name) FROM pragma_table_info(?)`, table)), ",") {
			for _, text := range texts {
				if n := e.scalar(`SELECT count(*) FROM "`+table+`" WHERE instr(lower(CAST("`+column+`" AS TEXT)), lower(?))>0`, text); n != int64(0) {
					out = append(out, fmt.Sprintf("%s.%s has %q in %v rows", table, column, text, n))
				}
			}
		}
	}
	return out
}

// totals are every event's own figures, and the guest counts Luma's tab shows.
func (e *testEnv) totals() string {
	e.t.Helper()
	var b strings.Builder
	for _, id := range strings.Split(e.scalar(`SELECT group_concat(id) FROM (SELECT id FROM events ORDER BY id)`).(string), ",") {
		fmt.Fprintf(&b, "%s %s\n", id, e.mustOK(e.get("/api/events/"+id+"/metrics", e.owner())).Raw)
	}
	fmt.Fprint(&b, e.scalar(`SELECT coalesce(group_concat(line),'') FROM (SELECT event_id||status||count(*)||count(checked_in_at) AS line FROM luma_guests GROUP BY event_id,status)`))
	return b.String()
}

// history is which events a member was at, and what each says.
func (e *testEnv) history(id string) string {
	e.t.Helper()
	return fmt.Sprint(e.scalar(`SELECT coalesce(group_concat(line,' '),'none') FROM (SELECT v.name||':'||p.rsvp||p.attended AS line FROM person_events p JOIN events v ON v.id=p.event_id WHERE p.person_kind='member' AND p.person_id=? ORDER BY v.starts_at)`, id))
}

func deleteZelda(e *testEnv) reply {
	return e.deleteMember("m-zelda", map[string]any{"confirmName": "Zelda Quillfeather"}, e.owner())
}

func TestMemberDeleteErasesEveryTable(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"a member", "removed first", "after 30 days"} {
		t.Run(how, func(t *testing.T) {
			e, mock, _ := lumaEnv(t)
			d1 := zeldaEnv(t, e)
			owner := e.owner()
			ctx := context.Background()

			// Two of her addresses at one event, both with a survey answer, and Ben.
			both := "gst-1a,Zelda Quillfeather,zelda@uw.example,approved,2026-10-11T02:00:00Z\ngst-1b,Zee Quillfeather,zelda@home.example,waitlist,\ngst-1c,Ben Ferrow,ben@uw.example,approved,2026-10-11T02:00:00Z\n"
			one := e.lumaEvent(10, both)
			e.survey(one, "zelda@uw.example,2026-10-11T05:00:00Z\nzelda@home.example,2026-10-11T06:00:00Z\nben@uw.example,2026-10-11T05:00:00Z\n")
			// A guest who changed her address on Luma, after answering the survey under the first.
			changed := "gst-2,Zelda Quillfeather,zelda.old@mail.example,approved,2026-10-12T02:00:00Z\n"
			two := e.lumaEvent(11, "gst-2,Zelda Quillfeather,zelda@uw.example,approved,2026-10-12T02:00:00Z\n")
			e.survey(two, "zelda@uw.example,2026-10-12T05:00:00Z\n")
			e.mustOK(e.importCSV(guestHead+changed, "eventId", two))
			// The same address elsewhere: an attendee, with a question nobody has answered.
			asked := "gst-3,Zelda Quillfeather,zelda.old@mail.example,approved,\n"
			three := e.lumaEvent(12, asked)
			// An address an officer confirmed.
			four := e.lumaEvent(13, "gst-4,Zelda Quillfeather,zelda.alias@mail.example,approved,2026-10-14T02:00:00Z\n")
			review := e.scalar(`SELECT id FROM match_reviews WHERE email='zelda.alias@mail.example'`).(string)
			e.mustOK(e.post("/api/people/reviews/"+review, map[string]any{"decision": "confirm"}, owner))
			// A visit that moved from Ben to her, when his record had her address by mistake.
			d1.exec(`UPDATE People SET cs_email='zshare@mail.example' WHERE person_id='m-ben'`)
			syncMembers(t, e)
			five := e.lumaEvent(14, "gst-5,Zelda Quillfeather,zshare@mail.example,approved,2026-10-15T02:00:00Z\n")
			d1.exec(`UPDATE People SET cs_email=NULL WHERE person_id='m-ben'`)
			d1.exec(`UPDATE People SET cs_email='zshare@mail.example' WHERE person_id='m-zelda'`)
			syncMembers(t, e)
			// A guest list and a survey that wait for an answer.
			again := []string{"lumaEventId", "evt-copy", "eventName", "Evening 10", "eventStartsAt", "2026-10-10T18:00:00-07:00"}
			e.mustOK(e.importCSV(guestHead+"gst-6,Zelda Quillfeather,zelda@uw.example,approved,\ngst-7,Lena Torres,lena@mail.example,approved,\n", again...))
			e.mustOK(e.importCSV("email,timestamp\nzelda@home.example,2026-10-11T05:00:00Z\nlena@mail.example,2026-10-11T05:00:00Z\n", append([]string{"kind", "reflections"}, again...)...))
			if n := e.scalar(`SELECT count(*) FROM import_batches WHERE held_json LIKE '%zelda%'`); n != int64(2) {
				t.Fatalf("held files: %v", n)
			}
			// Luma Plus has the first event, with her as a guest and a host.
			e.mustOK(e.do("PUT", lumaSettingsPath, map[string]any{"plan": "plus"}, owner))
			e.mustOK(e.do("PUT", lumaSettingsPath+"/key", map[string]any{"apiKey": "secret-key-1"}, owner))
			mock.AddEvent(lumamock.Event{ID: "evt-10", Name: "Evening 10", StartAt: "2026-11-20T02:00:00.000Z", EndAt: "2026-11-20T04:00:00.000Z", Timezone: "America/Los_Angeles", Hosts: []lumamock.Host{{ID: "usr-z", Email: "zelda@uw.example", Name: "Zelda Quillfeather"}, {ID: "usr-b", Email: "ben@uw.example", Name: "Ben Ferrow"}}}, "")
			mock.AddGuest("evt-10", lumamock.Guest{ID: "gst-1a", Email: "zelda@uw.example", Name: "Zelda Quillfeather", Status: "approved", RegisteredAt: "2026-10-01T10:00:00Z", CheckedInAt: "2026-10-11T02:00:00Z"})
			mock.AddGuest("evt-10", lumamock.Guest{ID: "gst-1b", Email: "zelda@home.example", Name: "Zee Quillfeather", Status: "waitlist", RegisteredAt: "2026-10-01T10:00:00Z"})
			mock.AddGuest("evt-10", lumamock.Guest{ID: "gst-1c", Email: "ben@uw.example", Name: "Ben Ferrow", Status: "approved", RegisteredAt: "2026-10-01T10:00:00Z", CheckedInAt: "2026-10-11T02:00:00Z"})
			e.exec(`INSERT INTO luma_links(event_id,luma_event_id) VALUES(?,'evt-10') ON CONFLICT(event_id) DO UPDATE SET luma_event_id='evt-10'`, one)
			check := func() {
				t.Helper()
				e.clock = e.clock.Add(2 * time.Minute)
				if err := e.srv.luma.Refresh(ctx, one); err != nil {
					t.Fatal(err)
				}
				if msg := e.scalar(`SELECT coalesce(error,'')||coalesce(guests_error,'') FROM luma_status WHERE event_id=?`, one); msg != "" {
					t.Fatalf("Luma check: %v", msg)
				}
			}
			check()
			if e.scalar(`SELECT count(*) FROM event_luma_hosts`) != int64(2) || e.scalar(`SELECT count(*) FROM luma_guests WHERE member_id='m-zelda'`) != int64(2) {
				t.Fatal("the Luma fixture isn't there")
			}
			want := "Evening 10:11 Evening 11:11 Evening 13:11 Evening 14:11"
			if got := e.history("m-zelda"); got != want {
				t.Fatalf("her history: %s", got)
			}
			ben := e.history("m-ben")
			moved := e.scalar(`SELECT count(*) FROM audit_log WHERE action='attendance.moved' AND entity_id='m-ben' AND after_json LIKE '%zelda%'`)
			if moved != int64(1) {
				t.Fatalf("moved entries: %v", moved)
			}
			totals := e.totals()

			switch how {
			case "removed first":
				e.mustOK(e.post("/api/members/m-zelda/remove", map[string]any{}, owner))
				syncMembers(t, e)
			case "after 30 days":
				e.mustOK(e.post("/api/members/m-zelda/remove", map[string]any{}, owner))
				syncMembers(t, e)
				e.clock = e.clock.Add(31 * 24 * time.Hour)
				e.srv.MemberUpkeep(ctx)
				owner = e.owner()
			}
			confirm := "Zelda Quillfeather"
			if how == "after 30 days" {
				confirm = "m-zelda"
			}
			r := e.mustOK(e.deleteMember("m-zelda", map[string]any{"confirmName": confirm}, owner))
			if len(r.list("attendanceKept")) != 0 {
				t.Errorf("left: %s", r.Raw)
			}
			gone := func(when string) {
				t.Helper()
				for _, f := range e.found("zelda", "quillfeather", "zshare") {
					t.Errorf("%s: %s", when, f)
				}
			}
			// The id stays in the audit log, on purpose.
			e.exec(`DROP TRIGGER audit_log_no_update`)
			e.exec(`UPDATE audit_log SET entity_id='m-z' WHERE entity_id='m-zelda'`)
			gone("after Delete")
			if got := e.totals(); got != totals {
				t.Errorf("event totals moved:\n%s\n%s", totals, got)
			}
			if got := e.history("m-ben"); got != ben {
				t.Errorf("Ben's history: %s, was %s", got, ben)
			}
			if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action IN ('attendance.moved','attendee.merged','match_review.confirmed') AND after_json IS NULL`); n.(int64) < 3 {
				t.Errorf("entries about her that were kept but blanked: %v", n)
			}

			// Nothing that arrives from Luma later brings her back.
			for i, f := range map[string]string{one: both, two: changed, three: asked, four: "gst-4,Zelda Quillfeather,zelda.alias@mail.example,approved,2026-10-14T02:00:00Z\n", five: "gst-5,Zelda Quillfeather,zshare@mail.example,approved,2026-10-15T02:00:00Z\n"} {
				r := e.mustOK(e.importCSV(guestHead+f+"gst-n,Noor Haddad,noor@mail.example,waitlist,\n", "eventId", i))
				if want := int64(strings.Count(f, "\n") - strings.Count(f, "Ben")); r.num("people", "erased") != want {
					t.Errorf("guests left out of the list: %v, want %d", r.at("people", "erased"), want)
				}
			}
			gone("after importing the lists again")
			tok := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "t", "scopes": []string{"ingest:luma"}}, owner)).str("plaintext")
			e.mustOK(e.post("/api/ingest/luma", map[string]any{"event": map[string]any{"lumaId": "evt-11", "name": "Evening 11", "startsAt": "2026-10-11T18:00:00-07:00"}, "guests": []any{
				map[string]any{"email": "zelda.old@mail.example", "name": "Zelda Quillfeather", "lumaGuestId": "gst-2", "approvalStatus": "approved", "checkedInAt": "2026-10-12T02:00:00Z"}}}, bearer(tok)))
			gone("after an ingest")
			check()
			gone("after a full Luma check")
			mux := http.NewServeMux()
			e.srv.luma.Routes(mux)
			srv := httptest.NewServer(mux)
			defer srv.Close()
			res, err := mock.Hook(srv.URL+lumasync.HookPath, "msg-z", "guest.updated", map[string]any{"id": "gst-1a", "user_email": "zelda@uw.example", "user_name": "Zelda Quillfeather", "approval_status": "approved",
				"registered_at": "2026-10-01T10:00:00Z", "checked_in_at": "2026-10-11T02:00:00Z", "event_tickets": []any{map[string]any{"checked_in_at": "2026-10-11T02:00:00Z"}}, "event": map[string]any{"id": "evt-10"}}, e.clock)
			if err != nil || res.StatusCode != 200 {
				t.Fatalf("webhook: %v %v", res, err)
			}
			gone("after a webhook")
			hold := e.scalar(`SELECT id FROM event_holds WHERE status='pending' AND kind='luma_guests'`).(string)
			e.mustOK(e.post("/api/people/holds/"+hold, map[string]any{"decision": "different"}, e.officer()))
			gone("after the waiting files are imported")
			if n := e.scalar(`SELECT count(*) FROM event_guests WHERE email='lena@mail.example'`); n != int64(1) {
				t.Errorf("Lena was in the waiting file too: %v", n)
			}
			// A new list adds only who is new on it; the totals are otherwise what they were.
			e.exec(`DELETE FROM event_guests WHERE email IN ('noor@mail.example','lena@mail.example')`)
			e.exec(`DELETE FROM reflections WHERE email='lena@mail.example'`)
			for _, line := range strings.Split(totals, "\n") {
				if !strings.Contains(e.totals(), line) {
					t.Errorf("a total moved after the imports: %s", line)
				}
			}
			e.mustOK(e.get("/api/people/reviews", e.officer()))
		})
	}
}

// Another member with one of her addresses loses nothing: what is theirs goes back to them.
func TestMemberDeleteGivesSharedAddressesBack(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	// Her CS address beats his personal one, so her record has taken his visits.
	d1.exec(`UPDATE People SET cs_email='both@mail.example' WHERE person_id='m-zelda'`)
	d1.exec(`UPDATE People SET personal_email='both@mail.example' WHERE person_id='m-ben'`)
	syncMembers(t, e)
	his := e.lumaEvent(10, "gst-1,Ben Ferrow,both@mail.example,approved,2026-10-11T02:00:00Z\n")
	e.survey(his, "both@mail.example,2026-10-11T05:00:00Z\n")
	hers := e.lumaEvent(11, "gst-2,Zelda Quillfeather,both@mail.example,approved,2026-10-12T02:00:00Z\n")
	e.lumaEvent(12, "gst-3,,both@mail.example,approved,\n")
	// One event with a registration of each, combined under her.
	mixed := e.lumaEvent(13, "gst-4,Ben Ferrow,both@mail.example,approved,\ngst-5,Zelda Quillfeather,zelda@uw.example,approved,2026-10-14T02:00:00Z\n")
	if got := e.history("m-zelda"); got != "Evening 10:11 Evening 11:11 Evening 12:10 Evening 13:11" {
		t.Fatalf("the fixture: %s", got)
	}
	r := e.mustOK(deleteZelda(e))
	if got := e.history("m-ben"); got != "Evening 10:11 Evening 12:10 Evening 13:10" {
		t.Errorf("his history: %s", got)
	}
	if got := e.found("zelda@", "quillfeather"); len(got) != 0 {
		t.Errorf("hers is still here: %v", got)
	}
	if e.scalar(`SELECT count(*) FROM event_guests WHERE event_id=? AND email LIKE '%@removed.invalid' AND name IS NULL`, hers) != int64(1) {
		t.Error("her own visit under the shared address was left")
	}
	if e.scalar(`SELECT count(*) FROM reflections r JOIN event_guests g ON g.event_id=r.event_id AND g.email=r.email WHERE r.event_id=? AND g.member_id='m-ben'`, his) != int64(1) {
		t.Error("his survey answer was taken")
	}
	if n := e.scalar(`SELECT count(*) FROM event_guests WHERE event_id=?`, mixed); n != int64(2) {
		t.Errorf("the combined row: %v", n)
	}
	if len(r.list("attendanceKept")) != 1 || r.str("attendanceKept", 0, "reason") != "in_use" || r.num("attendanceKept", 0, "rows") != 4 {
		t.Errorf("not said: %s", r.Raw)
	}
}

// A guest who gave her address up to Ben on Luma stays Ben's: only her address goes from his row.
func TestMemberDeleteLeavesAnotherMembersRow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	zeldaEnv(t, e)
	event := e.lumaEvent(10, "gst-1,Ben Ferrow,zelda@uw.example,approved,2026-10-11T02:00:00Z\n")
	e.survey(event, "zelda@uw.example,2026-10-11T05:00:00Z\n")
	e.mustOK(e.importCSV(guestHead+"gst-1,Ben Ferrow,ben@uw.example,approved,2026-10-11T02:00:00Z\n", "eventId", event))
	totals := e.totals()
	if got := e.history("m-ben"); got != "Evening 10:11" {
		t.Fatalf("the fixture: %s", got)
	}
	e.mustOK(deleteZelda(e))
	if got := e.history("m-ben"); got != "Evening 10:11" {
		t.Errorf("his visit: %s", got)
	}
	if got := e.found("zelda@", "quillfeather"); len(got) != 0 {
		t.Errorf("hers is still here: %v", got)
	}
	if got := e.totals(); got != totals {
		t.Errorf("the survey answer lost its guest:\n%s\n%s", totals, got)
	}
}

func TestMemberUndoBringsTheWholeHistoryBack(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	owner := e.owner()
	e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@home.example,approved,2026-10-11T02:00:00Z\n")
	e.lumaEvent(11, "gst-2,Zelda Quillfeather,zelda.alias@mail.example,approved,\n")
	review := e.scalar(`SELECT id FROM match_reviews`).(string)
	e.mustOK(e.post("/api/people/reviews/"+review, map[string]any{"decision": "confirm"}, owner))
	e.exec(`INSERT INTO luma_guests(event_id,guest_id,email,name,status,member_id,updated_at) SELECT id,'gst-1','zelda@home.example','Zelda Quillfeather','approved',NULL,1 FROM events WHERE luma_id='evt-10'`)
	before := e.history("m-zelda")
	if before != "Evening 10:11 Evening 11:10" {
		t.Fatalf("the fixture: %s", before)
	}
	e.mustOK(e.post("/api/members/m-zelda/remove", map[string]any{}, owner))
	// While she is away Ben's record gets one of her addresses, and she keeps coming.
	d1.exec(`UPDATE People SET cs_email='zelda@home.example' WHERE person_id='m-ben'`)
	syncMembers(t, e)
	if got := e.history("m-ben"); got != "none" {
		t.Fatalf("her history went to another member while she was away: %s", got)
	}
	d1.exec(`UPDATE People SET cs_email=NULL WHERE person_id='m-ben'`)
	syncMembers(t, e)
	e.lumaEvent(12, "gst-3,Zelda Quillfeather,zelda@uw.example,approved,2026-10-13T02:00:00Z\n")
	e.lumaEvent(13, "gst-4,Zelda Quillfeather,zelda.alias@mail.example,approved,\n")
	e.mustOK(e.post("/api/members/m-zelda/restore", map[string]any{}, owner))
	want := before + " Evening 12:11 Evening 13:10"
	if got := e.history("m-zelda"); got != want {
		t.Errorf("after Undo: %s, want %s", got, want)
	}
	if n := e.scalar(`SELECT count(*) FROM attendees WHERE email LIKE 'zelda%'`); n != int64(0) {
		t.Errorf("still an attendee: %v", n)
	}
	if got := e.scalar(`SELECT member_id FROM luma_guests WHERE guest_id='gst-1'`); got != "m-zelda" {
		t.Errorf("Luma's list: %v", got)
	}
	syncMembers(t, e)
	if got := e.history("m-zelda"); got != want {
		t.Errorf("after a sync: %s", got)
	}
}

// An officer sees what Delete will erase, with the name and email on each row, before doing it.
func TestMemberDeletePreview(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	path := "/api/members/m-zelda/delete-preview"
	e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@uw.example,approved,2026-10-11T02:00:00Z\ngst-2,Zee Quillfeather,zelda@home.example,approved,\n")
	e.lumaEvent(11, "gst-3,Grace Okafor,zelda@uw.example,approved,\n")
	e.survey(e.lumaEvent(12, "gst-4,Ben Ferrow,ben@uw.example,approved,\n"), "zelda@cs.example,2026-10-13T05:00:00Z\n")
	// Nobody has said whether this guest is her.
	e.lumaEvent(13, "gst-5,Zelda Quillfeather,unknown@mail.example,approved,\n")
	before := fmt.Sprint(e.scalar(`SELECT count(*)||group_concat(email) FROM event_guests`), e.scalar(`SELECT count(*) FROM audit_log`))
	r := e.mustOK(e.get(path, owner))
	if after := fmt.Sprint(e.scalar(`SELECT count(*)||group_concat(email) FROM event_guests`), e.scalar(`SELECT count(*) FROM audit_log`)); after != before {
		t.Error("looking changed something")
	}
	got := []string{}
	for i := range r.list("erased") {
		got = append(got, fmt.Sprintf("%s %s %v %v %v", r.str("erased", i, "eventName"), r.str("erased", i, "kind"), r.at("erased", i, "names"), r.at("erased", i, "emails"), r.at("erased", i, "otherName")))
	}
	want := []string{"Evening 12 survey [] [zelda@cs.example] false", "Evening 11 guest [Grace Okafor] [zelda@uw.example] true", "Evening 10 guest [Zelda Quillfeather Zee Quillfeather] [zelda@uw.example zelda@home.example] false"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("the list:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(r.list("kept")) != 1 || r.str("kept", 0, "email") != "unknown@mail.example" || r.str("kept", 0, "reason") != "unanswered" || r.str("kept", 0, "names", 0) != "Zelda Quillfeather" {
		t.Errorf("left: %s", r.Raw)
	}
	expectStatus(t, "an officer who can't delete", e.get(path, e.officer()), 403)
	expectStatus(t, "nobody", e.get("/api/members/nobody/delete-preview", owner), 404)
	p.on(func(w http.ResponseWriter, b string, pass func()) bool { panic(http.ErrAbortHandler) })
	expectStatus(t, "D1 doesn't answer", e.get(path, owner), 502)
	p.on(nil)
	done := e.mustOK(deleteZelda(e))
	if len(done.list("attendanceKept")) != 1 || e.scalar(`SELECT count(*) FROM event_guests WHERE email='unknown@mail.example' AND attendee_id IS NOT NULL`) != int64(1) {
		t.Errorf("a guest who may be someone else: %s", done.Raw)
	}
	if n := e.scalar(`SELECT count(*) FROM match_reviews`); n != int64(0) {
		t.Errorf("a question about a deleted member is left: %v", n)
	}
}

// An address that only turns up on a row to erase can be a member's the directory doesn't have yet.
func TestMemberDeleteAsksAboutEveryAddress(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	owner := e.owner()
	e.mustOK(e.post("/api/members/m-zelda/remove", map[string]any{}, owner))
	event := e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@uw.example,approved,2026-10-11T02:00:00Z\n")
	e.mustOK(e.importCSV(guestHead+"gst-1,Zelda Quillfeather,cleo@uw.example,approved,2026-10-11T02:00:00Z\n", "eventId", event))
	// With her name, from while she was away: nobody has been asked whether it is her.
	e.lumaEvent(11, "gst-2,Zelda Quillfeather,unknown@mail.example,approved,\n")
	d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-cleo','cleo@uw.example','Cleo','Marsh','2026-12-01',1)`)
	r := e.mustOK(deleteZelda(e))
	if n := e.scalar(`SELECT count(*) FROM event_guests WHERE email='cleo@uw.example'`); n != int64(1) {
		t.Errorf("a new member's visit was erased: %s", r.Raw)
	}
	if len(r.list("attendanceKept")) != 2 || r.str("attendanceKept", 0, "reason") != "in_use" || r.str("attendanceKept", 1, "email") != "unknown@mail.example" || r.str("attendanceKept", 1, "reason") != "same_name" {
		t.Errorf("left: %s", r.Raw)
	}
	if got := e.found("zelda@"); len(got) != 0 {
		t.Errorf("still here: %v", got)
	}
}

// And one that an import brings while D1 is deleting: nothing is erased here until D1 was asked.
func TestMemberDeleteStopsAtAnAddressItDidNotAskAbout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	p := proxyD1(t, e, d1)
	event := e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@uw.example,approved,2026-10-11T02:00:00Z\n")
	d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-cleo','cleo@uw.example','Cleo','Marsh','2026-12-01',1)`)
	changed := false
	p.on(func(w http.ResponseWriter, b string, pass func()) bool {
		if strings.Contains(b, "DELETE FROM") && !changed {
			changed = true
			e.mustOK(e.importCSV(guestHead+"gst-1,Cleo Marsh,cleo@uw.example,approved,2026-10-11T02:00:00Z\n", "eventId", event))
		}
		return false
	})
	r := deleteZelda(e)
	if !changed || r.Status != 409 {
		t.Fatalf("changed %v: %d %s", changed, r.Status, r.Raw)
	}
	if n := e.scalar(`SELECT count(*) FROM event_guests WHERE name='Cleo Marsh' AND email='cleo@uw.example'`); n != int64(1) {
		t.Fatal("erased a visit D1 wasn't asked about")
	}
	p.on(nil)
	e.mustOK(deleteZelda(e))
	if n := e.scalar(`SELECT count(*) FROM event_guests WHERE name='Cleo Marsh' AND email='cleo@uw.example' AND member_id IS NULL AND attendee_id IS NOT NULL`); n != int64(1) {
		t.Error("another member's visit is gone")
	}
	if got := e.found("zelda@", "quillfeather"); len(got) != 0 {
		t.Errorf("still here: %v", got)
	}
}

// After 30 days only the rows say whose they are, so they have to be right by then.
func TestMemberDeleteAfterThirtyDaysFindsWhatMoved(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	zeldaEnv(t, e)
	owner := e.owner()
	e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@uw.example,approved,2026-10-11T02:00:00Z\n")
	// A stranger's visit, kept under her by an address her record once had by mistake.
	e.mustOK(e.do("PATCH", "/api/members/m-zelda", map[string]any{"personal_email": "grace@mail.example", "auditNote": "typo"}, owner))
	stranger := e.lumaEvent(11, "gst-2,Grace Okafor,grace@mail.example,approved,2026-10-12T02:00:00Z\n")
	e.mustOK(e.do("PATCH", "/api/members/m-zelda", map[string]any{"personal_email": "zelda@home.example", "auditNote": "fixed"}, owner))
	e.mustOK(e.post("/api/members/m-zelda/remove", map[string]any{}, owner))
	// From while she was away, one of them joining a row she has.
	first := e.scalar(`SELECT id FROM events WHERE luma_id='evt-10'`).(string)
	e.mustOK(e.importCSV(guestHead+"gst-3,Zelda Quillfeather,zelda@home.example,approved,\n", "eventId", first))
	e.lumaEvent(12, "gst-4,,zelda@cs.example,approved,2026-10-13T02:00:00Z\n")
	e.clock = e.clock.Add(31 * 24 * time.Hour)
	e.srv.MemberUpkeep(context.Background())
	if n := e.scalar(`SELECT count(*) FROM event_guests WHERE member_id='m-zelda'`); n != int64(2) {
		t.Fatalf("filed under her once the copy is gone: %v", n)
	}
	// And one that arrives after that, under an address a row still has.
	e.lumaEvent(14, "gst-6,,zelda@cs.example,approved,\n")
	owner = e.owner()
	r := e.mustOK(e.get("/api/members/m-zelda/delete-preview", owner))
	if len(r.list("erased")) != 3 {
		t.Errorf("the list: %s", r.Raw)
	}
	e.mustOK(e.deleteMember("m-zelda", map[string]any{"confirmName": "m-zelda"}, owner))
	if got := e.found("zelda@", "quillfeather"); len(got) != 0 {
		t.Errorf("left: %v", got)
	}
	if got := e.scalar(`SELECT g.name||coalesce(a.name,'') FROM event_guests g JOIN attendees a ON a.id=g.attendee_id WHERE g.event_id=?`, stranger); got != "Grace OkaforGrace Okafor" {
		t.Errorf("a stranger's visit: %v", got)
	}
}

// The exception to the append-only log covers the entries a deletion names, and only those kinds.
func TestMemberDeleteBlanksOnlyEntriesItNames(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, q := range []string{
		`INSERT INTO audit_log(id,action,entity_type,entity_id,after_json) VALUES('x-named','attendance.moved','member','m-ben','{"memberId":"m-gone"}'),('x-other','attendance.moved','member','m-ben','{"memberId":"m-cara"}'),('x-kind','event.updated','event','ev','{"memberId":"m-gone"}')`,
	} {
		e.exec(q)
	}
	blank := func(id string) error {
		_, err := e.db.W.Exec(`UPDATE audit_log SET before_json=NULL,after_json=NULL WHERE id=?`, id)
		return err
	}
	if blank("x-named") == nil {
		t.Fatal("blanked before the deletion is in the log")
	}
	e.exec(`INSERT INTO audit_log(id,action,entity_type,entity_id,after_json) VALUES('x-del','member.deleted','member','m-gone','{"alsoBlanked":["x-named","x-kind","x-del"]}')`)
	for id, ok := range map[string]bool{"x-named": true, "x-other": false, "x-kind": false, "x-del": false} {
		if err := blank(id); (err == nil) != ok {
			t.Errorf("%s: %v", id, err)
		}
	}
}
