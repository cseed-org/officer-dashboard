package api

import (
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Delete erases exactly the list an officer approved, never somebody else's visit, and names
// whatever stays.

// deleteMember deletes as the page does: it reads the list of what goes and approves that.
func (e *testEnv) deleteMember(id string, body map[string]any, who actor) reply {
	e.t.Helper()
	seen := e.get("/api/members/"+id+"/delete-preview", who).str("fingerprint")
	if seen == "" {
		seen = "none"
	}
	return e.approve(id, body, seen, who)
}

// act is Remove or Delete.
func (e *testEnv) act(id, action string, body map[string]any, who actor) reply {
	e.t.Helper()
	if action == "delete" {
		return e.deleteMember(id, body, who)
	}
	return e.post("/api/members/"+id+"/"+action, body, who)
}

func (e *testEnv) approve(id string, body map[string]any, seen string, who actor) reply {
	e.t.Helper()
	with := map[string]any{"fingerprint": seen}
	for k, v := range body {
		with[k] = v
	}
	return e.post("/api/members/"+id+"/delete", with, who)
}

func (e *testEnv) preview(id string) reply {
	e.t.Helper()
	return e.mustOK(e.get("/api/members/"+id+"/delete-preview", e.owner()))
}

// said is what a list says about an email: "erased", "erased, different name", or why it stays.
func said(r reply, email string) []string {
	out := []string{}
	for i := range r.list("erased") {
		if slices.Contains(r.list("erased", i, "emails"), any(email)) {
			line := "erased"
			if r.at("erased", i, "otherName") == true {
				line += ", different name"
			}
			out = append(out, line)
		}
	}
	for i := range r.list("kept") {
		if r.str("kept", i, "email") == email {
			out = append(out, fmt.Sprintf("%s %d", r.str("kept", i, "reason"), r.num("kept", i, "rows")))
		}
	}
	return out
}

func wantSaid(t *testing.T, r reply, email string, want ...string) {
	t.Helper()
	if got := said(r, email); !slices.Equal(got, want) {
		t.Errorf("the list says %q about %s, want %q\n%s", got, email, want, r.Raw)
	}
}

// removeZelda removes her, and with days lets that much time pass.
func removeZelda(t *testing.T, e *testEnv, days int) {
	t.Helper()
	e.mustOK(e.post("/api/members/m-zelda/remove", map[string]any{}, e.owner()))
	syncMembers(t, e)
	if days > 0 {
		e.clock = e.clock.Add(time.Duration(days) * 24 * time.Hour)
		e.srv.MemberUpkeep(t.Context())
	}
}

// Her father uses a family address she once registered with. His visit is his, however long ago
// she was removed, and her own rows don't read as somebody else's.
func TestMemberDeleteLeavesSomeoneElseUnderAnOldAddress(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"a member", "removed", "30 days"} {
		for _, how := range []string{"changed on Luma", "taken off the record"} {
			t.Run(mode+"/"+how, func(t *testing.T) {
				e := newEnv(t)
				d1 := zeldaEnv(t, e)
				if how == "changed on Luma" {
					e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@uw.example,approved,\n")
					e.lumaEvent(11, "gst-2,Zelda Quillfeather,zelda@home.example,approved,\n")
					e.lumaEvent(11, "gst-2,Zelda Quillfeather,family@mail.example,approved,\n")
				} else {
					d1.exec(`UPDATE People SET personal_email='family@mail.example' WHERE person_id='m-zelda'`)
					syncMembers(t, e)
					e.lumaEvent(11, "gst-2,Zelda Quillfeather,family@mail.example,approved,\n")
					d1.exec(`UPDATE People SET personal_email=NULL WHERE person_id='m-zelda'`)
					syncMembers(t, e)
				}
				e.lumaEvent(12, "gst-3,Paul Quillfeather,family@mail.example,approved,2026-10-13T02:00:00Z\n")
				confirm := "Zelda Quillfeather"
				switch mode {
				case "removed":
					removeZelda(t, e, 0)
				case "30 days":
					removeZelda(t, e, 31)
					confirm = "m-zelda"
				}
				wantSaid(t, e.preview("m-zelda"), "family@mail.example", "erased", "other_name 1")
				e.mustOK(e.deleteMember("m-zelda", map[string]any{"confirmName": confirm}, e.owner()))
				if n := e.scalar(`SELECT count(*) FROM event_guests WHERE name='Paul Quillfeather' AND email='family@mail.example' AND checked_in_at IS NOT NULL`); n != int64(1) {
					t.Error("his visit was erased")
				}
				if got := e.found("zelda quillfeather"); len(got) != 0 {
					t.Errorf("hers is still here: %v", got)
				}
			})
		}
	}
}

// When the copy goes, only rows with her name or none are filed under her: the names on those are
// all that says who she is afterwards.
func TestMemberExpiryFilesOnlyTheirOwnNames(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	zeldaEnv(t, e)
	e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@uw.example,approved,2026-10-11T02:00:00Z\n")
	e.lumaEvent(11, "gst-2,Paul Quillfeather,zelda@uw.example,approved,2026-10-12T02:00:00Z\n")
	// A visit that was hers until Paul took it over on Luma.
	e.lumaEvent(12, "gst-3,Zelda Quillfeather,zelda@home.example,approved,\n")
	e.lumaEvent(12, "gst-3,Paul Quillfeather,paul@mail.example,approved,2026-10-13T02:00:00Z\n")
	e.mustOK(e.post("/api/members/m-zelda/remove", map[string]any{}, e.owner()))
	e.lumaEvent(13, "gst-4,,zelda@uw.example,approved,\n")
	e.lumaEvent(14, "gst-5,Paul Quillfeather,zelda@uw.example,approved,2026-10-15T02:00:00Z\n")
	e.clock = e.clock.Add(31 * 24 * time.Hour)
	e.srv.MemberUpkeep(t.Context())
	filed := `SELECT coalesce(group_concat(line,' '),'') FROM (SELECT v.name||':'||coalesce(g.name,'-') AS line FROM event_guests g JOIN events v ON v.id=g.event_id WHERE g.member_id='m-zelda' ORDER BY v.starts_at)`
	if got := e.scalar(filed); got != "Evening 10:Zelda Quillfeather Evening 13:-" {
		t.Errorf("filed under her: %v", got)
	}
	if n := e.scalar(`SELECT count(*) FROM event_guest_addresses WHERE email='zelda@home.example'`); n != int64(0) {
		t.Error("a stranger's row kept her old address")
	}
	// A later list can't give her a name either: gst-1 is Paul's on it.
	e.lumaEvent(10, "gst-1,Paul Quillfeather,zelda@uw.example,approved,2026-10-11T02:00:00Z\n")
	wantSaid(t, e.preview("m-zelda"), "zelda@uw.example", "erased", "erased", "other_name 2")
	e.mustOK(e.deleteMember("m-zelda", map[string]any{"confirmName": "m-zelda"}, e.owner()))
	if n := e.scalar(`SELECT count(*) FROM event_guests WHERE name='Paul Quillfeather'`); n != int64(3) {
		t.Errorf("Paul's visits: %v of 3", n)
	}
}

// A guest list that a removed member's visit is on stays known by its email, whoever's name it has.
func TestMemberDeleteNamesOwnAddressAfterThirtyDays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	zeldaEnv(t, e)
	e.lumaEvent(10, "gst-1,Z. Quill,zelda@uw.example,approved,\n")
	removeZelda(t, e, 31)
	wantSaid(t, e.preview("m-zelda"), "zelda@uw.example", "other_name 1")
}

// An address an officer once confirmed doesn't say whose a later guest is either.
func TestMemberDeleteConfirmedAddressAfterThirtyDays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	zeldaEnv(t, e)
	e.lumaEvent(10, "gst-1,Zelda Quillfeather,zal@mail.example,approved,\n")
	review := e.scalar(`SELECT id FROM match_reviews WHERE email='zal@mail.example'`).(string)
	e.mustOK(e.post("/api/people/reviews/"+review, map[string]any{"decision": "confirm"}, e.owner()))
	removeZelda(t, e, 31)
	e.lumaEvent(12, "gst-2,Rowan Tamsin,zal@mail.example,approved,\n")
	wantSaid(t, e.preview("m-zelda"), "zal@mail.example", "erased", "other_name 1")
	e.mustOK(e.deleteMember("m-zelda", map[string]any{"confirmName": "m-zelda"}, e.owner()))
	if e.scalar(`SELECT count(*) FROM event_guests WHERE name='Rowan Tamsin' AND email='zal@mail.example'`) != int64(1) {
		t.Error("Rowan's visit was erased")
	}
}

// Somebody took another Zelda for her, and it was undone. Whatever happens to her afterwards, the
// other one keeps their visits.
func TestMemberDeleteAfterUndoItsThem(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"a member", "removed", "30 days"} {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t)
			zeldaEnv(t, e)
			e.lumaEvent(10, "gst-1,Zelda Quillfeather,zal@mail.example,approved,2026-10-11T02:00:00Z\n")
			e.lumaEvent(11, "gst-2,Zelda Quillfeather,zelda@uw.example,approved,2026-10-12T02:00:00Z\n")
			review := e.scalar(`SELECT id FROM match_reviews WHERE email='zal@mail.example'`).(string)
			e.mustOK(e.post("/api/people/reviews/"+review, map[string]any{"decision": "confirm"}, e.owner()))
			merge := e.mustOK(e.get("/api/people/m-zelda", e.owner())).str("merges", 0, "id")
			e.mustOK(e.post("/api/people/merges/"+merge+"/undo", map[string]any{}, e.owner()))
			confirm := "Zelda Quillfeather"
			switch mode {
			case "removed":
				removeZelda(t, e, 0)
			case "30 days":
				removeZelda(t, e, 31)
				confirm = "m-zelda"
			}
			r := e.preview("m-zelda")
			wantSaid(t, r, "zal@mail.example")
			wantSaid(t, r, "zelda@uw.example", "erased")
			e.mustOK(e.deleteMember("m-zelda", map[string]any{"confirmName": confirm}, e.owner()))
			// The next list has them again, under the same guest id.
			e.lumaEvent(10, "gst-1,Zelda Quillfeather,zal@mail.example,approved,2026-10-11T02:00:00Z\n")
			if n := e.scalar(`SELECT count(*) FROM event_guests g JOIN attendees a ON a.id=g.attendee_id WHERE g.email='zal@mail.example' AND g.name='Zelda Quillfeather' AND g.checked_in_at IS NOT NULL AND a.name='Zelda Quillfeather'`); n != int64(1) {
				t.Errorf("the other Zelda's visits: %v of 1", n)
			}
			if n := e.scalar(`SELECT count(*) FROM event_guests WHERE email='zelda@uw.example'`); n != int64(0) {
				t.Error("hers is still here")
			}
		})
	}
}

// Their record has no name, so no name on a row can be called a different one.
func TestMemberDeleteMarksNoNameWithoutOneToCompare(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	d1.exec(`UPDATE People SET first_name='', last_name='', preferred_name=NULL WHERE person_id='m-zelda'`)
	syncMembers(t, e)
	e.lumaEvent(10, "gst-1,Grace Okafor,zelda@uw.example,approved,\n")
	r := e.preview("m-zelda")
	if len(r.list("erased")) != 1 || r.at("erased", 0, "otherName") != false {
		t.Errorf("the list: %s", r.Raw)
	}
}

// Her old address becomes somebody else's after the 30 days. Her visit doesn't become his with it,
// and Delete still finds it.
func TestMemberExpiredRowsStayWhenTheAddressMoves(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@uw.example,approved,\n")
	removeZelda(t, e, 31)
	d1.exec(`UPDATE People SET personal_email='zelda@uw.example' WHERE person_id='m-ben'`)
	syncMembers(t, e)
	if got := e.history("m-ben"); got != "none" {
		t.Errorf("his history: %s", got)
	}
	wantSaid(t, e.preview("m-zelda"), "zelda@uw.example", "erased")
}

// Someone removed long ago shares her address, and nobody knows any more what they were called.
func TestMemberDeleteSharedWithANameNobodyKnows(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	d1.exec(`UPDATE People SET personal_email='flat@mail.example' WHERE person_id IN ('m-zelda','m-ben')`)
	syncMembers(t, e)
	e.lumaEvent(10, "gst-1,Zelda Quillfeather,flat@mail.example,approved,\n")
	e.mustOK(e.post("/api/members/m-ben/remove", map[string]any{}, e.owner()))
	wantSaid(t, e.preview("m-zelda"), "flat@mail.example", "erased")
	e.clock = e.clock.Add(31 * 24 * time.Hour)
	e.srv.MemberUpkeep(t.Context())
	wantSaid(t, e.preview("m-zelda"), "flat@mail.example", "earlier_removal 1")
}

func TestMemberDeleteNeedsTheListItShowed(t *testing.T) {
	t.Parallel()
	body := map[string]any{"confirmName": "Zelda Quillfeather"}
	setup := func(t *testing.T) (*testEnv, *fakeD1) {
		e := newEnv(t)
		d1 := zeldaEnv(t, e)
		d1.exec(`UPDATE People SET personal_email='flat@mail.example' WHERE person_id IN ('m-zelda','m-ben')`)
		syncMembers(t, e)
		e.lumaEvent(10, "gst-1,Ben Ferrow,flat@mail.example,approved,2026-10-11T02:00:00Z\n")
		e.lumaEvent(11, "gst-2,Grace Okafor,flat@mail.example,approved,2026-10-12T02:00:00Z\n")
		return e, d1
	}
	untouched := func(t *testing.T, e *testEnv, d1 *fakeD1, sent int, r reply) {
		t.Helper()
		expectStatus(t, "an unapproved Delete", r, 409)
		if !strings.Contains(r.str("error", "message"), "changed") {
			t.Errorf("why: %s", r.Raw)
		}
		if d1.person("m-zelda") != 1 || slices.ContainsFunc(d1.seen[sent:], func(s string) bool { return strings.HasPrefix(s, "DELETE") }) {
			t.Error("D1 was asked to delete them")
		}
		if e.scalar(`SELECT count(*) FROM event_guests WHERE name IN ('Ben Ferrow','Grace Okafor')`) != int64(2) || e.scalar(`SELECT count(*) FROM member_status`) != int64(0) {
			t.Error("something was erased here")
		}
	}

	t.Run("without one", func(t *testing.T) {
		e, d1 := setup(t)
		r := e.post("/api/members/m-zelda/delete", body, e.owner())
		expectStatus(t, "no fingerprint", r, 400)
		if d1.person("m-zelda") != 1 || !strings.Contains(string(r.Raw), "fingerprint") {
			t.Errorf("refused: %s", r.Raw)
		}
		untouched(t, e, d1, len(d1.seen), e.approve("m-zelda", body, "made-up", e.owner()))
	})

	t.Run("an address became hers alone", func(t *testing.T) {
		e, d1 := setup(t)
		shown := e.preview("m-zelda")
		wantSaid(t, shown, "flat@mail.example", "in_use 2")
		if same := e.preview("m-zelda"); same.str("fingerprint") != shown.str("fingerprint") || same.str("fingerprint") == "" {
			t.Errorf("the same list, another fingerprint: %v %v", same.at("fingerprint"), shown.at("fingerprint"))
		}
		d1.exec(`UPDATE People SET personal_email=NULL WHERE person_id='m-ben'`)
		syncMembers(t, e)
		untouched(t, e, d1, len(d1.seen), e.approve("m-zelda", body, shown.str("fingerprint"), e.owner()))
		now := e.preview("m-zelda")
		if now.str("fingerprint") == shown.str("fingerprint") {
			t.Error("a new list, the same fingerprint")
		}
		// Grace is in no member list, so only the mark says the row can be somebody else's.
		wantSaid(t, now, "flat@mail.example", "erased, different name", "other_name 1")
		e.mustOK(e.approve("m-zelda", body, now.str("fingerprint"), e.owner()))
	})

	t.Run("an import added a visit", func(t *testing.T) {
		e, d1 := setup(t)
		shown := e.preview("m-zelda")
		e.lumaEvent(12, "gst-3,Ida Moss,zelda@uw.example,approved,2026-10-13T02:00:00Z\n")
		untouched(t, e, d1, len(d1.seen), e.approve("m-zelda", body, shown.str("fingerprint"), e.owner()))
		if e.scalar(`SELECT count(*) FROM event_guests WHERE name='Ida Moss'`) != int64(1) {
			t.Error("a visit that was never on the list is gone")
		}
	})

	// Her record gets Ida's address in D1, so Ida's visit would go with her.
	gets := `UPDATE People SET personal_email='ida@mail.example' WHERE person_id='m-zelda'`
	t.Run("her record changed in D1", func(t *testing.T) {
		e, d1 := setup(t)
		e.lumaEvent(12, "gst-3,Ida Moss,ida@mail.example,approved,2026-10-13T02:00:00Z\n")
		shown := e.preview("m-zelda")
		d1.exec(gets)
		untouched(t, e, d1, len(d1.seen), e.approve("m-zelda", body, shown.str("fingerprint"), e.owner()))
		wantSaid(t, e.preview("m-zelda"), "ida@mail.example", "erased, different name")
	})

	t.Run("her record changed just before D1 deletes it", func(t *testing.T) {
		e, d1 := setup(t)
		e.lumaEvent(12, "gst-3,Ida Moss,ida@mail.example,approved,2026-10-13T02:00:00Z\n")
		p := proxyD1(t, e, d1)
		shown, changed := e.preview("m-zelda"), false
		p.on(func(w http.ResponseWriter, b string, pass func()) bool {
			if strings.Contains(b, "DELETE FROM") && !changed {
				changed = true
				d1.exec(gets)
			}
			return false
		})
		r := e.approve("m-zelda", body, shown.str("fingerprint"), e.owner())
		expectStatus(t, "changed meanwhile", r, 409)
		if !changed || !strings.Contains(r.str("error", "message"), "Cloudflare D1 no longer has") {
			t.Errorf("why: %s", r.Raw)
		}
		if e.scalar(`SELECT count(*) FROM event_guests WHERE name='Ida Moss'`) != int64(1) {
			t.Error("a visit that was never on the list is gone")
		}
		now := e.preview("m-zelda")
		wantSaid(t, now, "ida@mail.example", "erased, different name")
		e.mustOK(e.approve("m-zelda", body, now.str("fingerprint"), e.owner()))
	})

	t.Run("an import while D1 deletes", func(t *testing.T) {
		e, d1 := setup(t)
		p := proxyD1(t, e, d1)
		shown, changed := e.preview("m-zelda"), false
		p.on(func(w http.ResponseWriter, b string, pass func()) bool {
			if strings.Contains(b, "DELETE FROM") && !changed {
				changed = true
				e.lumaEvent(12, "gst-3,Ida Moss,zelda@uw.example,approved,2026-10-13T02:00:00Z\n")
			}
			return false
		})
		r := e.approve("m-zelda", body, shown.str("fingerprint"), e.owner())
		expectStatus(t, "changed meanwhile", r, 409)
		if !changed || !strings.Contains(r.str("error", "message"), "Cloudflare D1 no longer has") {
			t.Errorf("why: %s", r.Raw)
		}
		if e.scalar(`SELECT count(*) FROM event_guests WHERE name='Ida Moss'`) != int64(1) || e.scalar(`SELECT count(*) FROM member_status WHERE snapshot_json LIKE '%Quillfeather%'`) != int64(1) {
			t.Error("half of it was done")
		}
		expectStatus(t, "the old list again", e.approve("m-zelda", body, shown.str("fingerprint"), e.owner()), 409)
		e.mustOK(e.approve("m-zelda", body, e.preview("m-zelda").str("fingerprint"), e.owner()))
		if got := e.found("quillfeather", "zelda@"); len(got) != 0 {
			t.Errorf("left: %v", got)
		}
	})
}

// Wherever their name stays, the page says so before Delete, and the answer says it after.
func TestMemberDeleteSaysWhereTheirNameStays(t *testing.T) {
	t.Parallel()
	waiting := []string{"lumaEventId", "evt-copy", "eventName", "Evening 10", "eventStartsAt", "2026-10-10T18:00:00-07:00"}
	for _, tc := range []struct {
		name, email, want string
		days              int
		setup             func(t *testing.T, e *testEnv, d1 *fakeD1, event string)
	}{
		{"a waiting file, shared with someone of the same name", "flat@mail.example", "in_use 1", 0, func(t *testing.T, e *testEnv, d1 *fakeD1, _ string) {
			d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,personal_email,join_date,agreed_to_membership_agreement) VALUES('m-zelda-2','zq2@uw.example','Zelda','Quillfeather','flat@mail.example','2026-01-06',1)`)
			d1.exec(`UPDATE People SET personal_email='flat@mail.example' WHERE person_id='m-zelda'`)
			syncMembers(t, e)
			e.mustOK(e.importCSV(guestHead+"gst-9,Zelda Quillfeather,flat@mail.example,approved,\n", waiting...))
		}},
		{"a waiting file, unknown address", "zq@mail.example", "same_name 1", 0, func(t *testing.T, e *testEnv, _ *fakeD1, _ string) {
			e.mustOK(e.importCSV(guestHead+"gst-9,Zelda Quillfeather,zq@mail.example,approved,\n", waiting...))
		}},
		{"a host", "zq@mail.example", "same_name 1", 0, func(t *testing.T, e *testEnv, _ *fakeD1, event string) {
			e.exec(`INSERT INTO event_luma_hosts VALUES(?,'usr-z','zq@mail.example','Zelda Quillfeather')`, event)
		}},
		{"the Luma list", "zq@mail.example", "same_name 1", 0, func(t *testing.T, e *testEnv, _ *fakeD1, event string) {
			e.exec(`INSERT INTO luma_guests(event_id,guest_id,email,name,status,updated_at) VALUES(?,'gst-z','ZQ@mail.example','Zee Quillfeather','approved',1)`, event)
		}},
		{"a guest, when the newest one there has another name", "house@mail.example", "same_name 1", 0, func(t *testing.T, e *testEnv, _ *fakeD1, _ string) {
			e.lumaEvent(12, "gst-8,Zee Quillfeather,house@mail.example,approved,\n")
			e.lumaEvent(13, "gst-9,Ida Moss,house@mail.example,approved,\n")
		}},
		{"a guest somebody has to answer about", "zq@mail.example", "unanswered 1", 0, func(t *testing.T, e *testEnv, _ *fakeD1, _ string) {
			e.lumaEvent(12, "gst-8,Zelda Quillfeather,zq@mail.example,approved,\n")
		}},
		{"the audit log", "zq@mail.example", "audit_log 1", 0, func(t *testing.T, e *testEnv, d1 *fakeD1, _ string) {
			// Ben gets the address, and the visit that had her name goes to him.
			e.lumaEvent(12, "gst-8,Zee Quillfeather,zq@mail.example,approved,\n")
			e.lumaEvent(12, "gst-8,Ben Ferrow,zq@mail.example,approved,\n")
			e.exec(`UPDATE attendees SET name='Zee Quillfeather' WHERE email='zq@mail.example'`)
			d1.exec(`UPDATE People SET cs_email='zq@mail.example' WHERE person_id='m-ben'`)
			syncMembers(t, e)
		}},
		{"a guest, after 30 days", "zq@mail.example", "same_name 1", 31, func(t *testing.T, e *testEnv, _ *fakeD1, _ string) {
			e.lumaEvent(12, "gst-8,Zelda Quillfeather,zq@mail.example,approved,\n")
		}},
		{"a host, after 30 days", "zq@mail.example", "same_name 1", 31, func(t *testing.T, e *testEnv, _ *fakeD1, event string) {
			e.exec(`INSERT INTO event_luma_hosts VALUES(?,'usr-z','zq@mail.example','Zelda Quillfeather')`, event)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			d1 := zeldaEnv(t, e)
			event := e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@uw.example,approved,\n")
			tc.setup(t, e, d1, event)
			confirm := "Zelda Quillfeather"
			if tc.days > 0 {
				removeZelda(t, e, tc.days)
				confirm = "m-zelda"
			}
			wantSaid(t, e.preview("m-zelda"), tc.email, tc.want)
			r := e.mustOK(e.deleteMember("m-zelda", map[string]any{"confirmName": confirm}, e.owner()))
			if len(r.list("attendanceKept")) != 1 || r.str("attendanceKept", 0, "email") != tc.email {
				t.Errorf("the answer: %s", r.Raw)
			}
			if got := e.found("quillfeather"); len(got) == 0 {
				t.Error("the fixture: nothing of hers stayed")
			}
		})
	}
}

// Two members' addresses changed places in D1. Ben's checked-in visit is under hers now, with his
// name on it: it stays, and the list says so.
func TestMemberDeleteKeepsARowNamedAfterAnotherMember(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	swap := func(zelda, ben string) {
		d1.exec(`UPDATE People SET personal_email=? WHERE person_id='m-zelda'`, zelda)
		d1.exec(`UPDATE People SET personal_email=? WHERE person_id='m-ben'`, ben)
		syncMembers(t, e)
	}
	swap("x1@mail.example", "x2@mail.example")
	e.lumaEvent(10, "gst-1,Zelda Quillfeather,x1@mail.example,approved,\ngst-2,Ben Ferrow,x2@mail.example,approved,2026-10-11T02:00:00Z\n")
	event := e.lumaEvent(11, "gst-3,Noor Haddad,noor@mail.example,approved,\n")
	e.survey(event, "x2@mail.example,2026-10-12T05:00:00Z\n")
	e.exec(`INSERT INTO event_luma_hosts VALUES(?,'usr-b','x2@mail.example','Ben Ferrow')`, event)
	swap("x2@mail.example", "x1@mail.example")
	wantSaid(t, e.preview("m-zelda"), "x2@mail.example", "other_name 3")
	e.mustOK(deleteZelda(e))
	if n := e.scalar(`SELECT count(*) FROM event_guests WHERE name='Ben Ferrow' AND email='x2@mail.example' AND checked_in_at IS NOT NULL`); n != int64(1) {
		t.Error("his visit was erased")
	}
	if e.scalar(`SELECT count(*) FROM reflections WHERE email='x2@mail.example'`) != int64(1) || e.scalar(`SELECT count(*) FROM event_luma_hosts`) != int64(1) {
		t.Error("his survey answer or his name as a host was erased")
	}
	if got := e.found("quillfeather"); len(got) != 0 {
		t.Errorf("hers: %v", got)
	}
}

// An address two members share: the row says who it is. Hers go, Ben's are his, and a third
// person's stays but isn't put in his history, then or at the next sync.
func TestMemberDeleteUnderASharedAddress(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"a member", "removed", "30 days"} {
		for _, whose := range []string{"nobody's", "his", "hers"} {
			t.Run(mode+"/"+whose, func(t *testing.T) {
				e := newEnv(t)
				d1 := zeldaEnv(t, e)
				zelda, ben := "personal_email", "personal_email"
				if whose == "hers" {
					zelda = "cs_email"
				} else if whose == "his" {
					ben = "cs_email"
				}
				d1.exec(`UPDATE People SET ` + zelda + `='flat@mail.example' WHERE person_id='m-zelda'`)
				d1.exec(`UPDATE People SET ` + ben + `='flat@mail.example' WHERE person_id='m-ben'`)
				syncMembers(t, e)
				hers := e.lumaEvent(10, "gst-1,Zelda Quillfeather,flat@mail.example,approved,2026-10-11T02:00:00Z\ngst-1b,Ben Ferrow,ben@uw.example,approved,\n")
				e.survey(hers, "flat@mail.example,2026-10-11T05:00:00Z\n")
				e.lumaEvent(11, "gst-2,Ben Ferrow,flat@mail.example,approved,2026-10-12T02:00:00Z\n")
				grace := "gst-3,Grace Okafor,flat@mail.example,approved,2026-10-13T02:00:00Z\n"
				e.lumaEvent(12, grace)
				e.lumaEvent(13, "gst-4,Zelda Quillfeather,zelda@uw.example,approved,\n")
				registered := `SELECT sum(rsvp)||' '||sum(attended) FROM guest_rsvp`
				totals := e.scalar(registered)
				confirm := "Zelda Quillfeather"
				switch mode {
				case "removed":
					removeZelda(t, e, 0)
				case "30 days":
					removeZelda(t, e, 31)
					syncMembers(t, e)
					confirm = "m-zelda"
				}
				before := e.preview("m-zelda")
				if got := said(before, "flat@mail.example"); len(got) < 2 || got[0] != "erased" || !strings.HasPrefix(got[len(got)-1], "in_use") || slices.Contains(got, "erased, different name") {
					t.Errorf("the list says %q\n%s", got, before.Raw)
				}
				e.mustOK(e.deleteMember("m-zelda", map[string]any{"confirmName": confirm}, e.owner()))
				check := func(when string) {
					t.Helper()
					if got := e.found("quillfeather"); len(got) != 0 {
						t.Errorf("%s, hers: %v", when, got)
					}
					if got, want := e.history("m-ben"), "Evening 10:10 Evening 11:11"; got != want && !(whose == "his" && got == want+" Evening 12:11") {
						t.Errorf("%s, his history: %s", when, got)
					}
					if n := e.scalar(`SELECT count(*) FROM event_guests WHERE name='Grace Okafor' AND checked_in_at IS NOT NULL`); n != int64(1) {
						t.Errorf("%s, Grace's visits: %v", when, n)
					}
				}
				check("after Delete")
				syncMembers(t, e)
				e.lumaEvent(12, grace)
				check("after a sync and the same list again")
				if n := e.scalar(`SELECT count(*) FROM reflections r JOIN event_guests g ON g.event_id=r.event_id AND g.email=r.email WHERE r.event_id=? AND r.email LIKE '%@removed.invalid'`, hers); n != int64(1) {
					t.Error("her survey answer lost its guest")
				}
				if got := e.scalar(registered); whose != "his" && got != totals {
					t.Errorf("totals: %v, was %v", got, totals)
				}
				// Grace joins, with that address: the visit is hers.
				d1.exec(`UPDATE People SET ` + ben + `=NULL WHERE person_id='m-ben'`)
				d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,personal_email,join_date,agreed_to_membership_agreement) VALUES('m-grace','grace@uw.example','Grace','Okafor','flat@mail.example','2026-12-01',1)`)
				syncMembers(t, e)
				if got := e.history("m-grace"); !strings.Contains(got, "Evening 12:11") {
					t.Errorf("Grace's history: %s", got)
				}
			})
		}
	}
}

// Once Zelda is deleted, the address is Ben's alone. Delete knew that Grace isn't Ben, so deleting
// him later leaves her visit, and everything else with her name under that address, and says so.
func TestMemberDeleteKeepsWhoWasSetApart(t *testing.T) {
	t.Parallel()
	for _, days := range []int{0, 31} {
		t.Run(fmt.Sprint(days, " days"), func(t *testing.T) {
			e := newEnv(t)
			d1 := zeldaEnv(t, e)
			d1.exec(`UPDATE People SET personal_email='flat@mail.example' WHERE person_id IN ('m-zelda','m-ben')`)
			syncMembers(t, e)
			event := e.lumaEvent(10, "gst-1,Grace Okafor,flat@mail.example,approved,2026-10-11T02:00:00Z\ngst-2,Ben Ferrow,ben@uw.example,approved,\n")
			e.lumaEvent(11, "gst-3,Ben Ferrow,flat@mail.example,approved,\n")
			e.exec(`INSERT INTO luma_guests(event_id,guest_id,email,name,status,updated_at) VALUES(?,'gst-1','flat@mail.example','Grace Okafor','approved',1)`, event)
			e.mustOK(e.deleteMember("m-zelda", map[string]any{"confirmName": "Zelda Quillfeather"}, e.owner()))
			syncMembers(t, e)
			confirm := "Ben Ferrow"
			if days > 0 {
				confirm = "m-ben"
				e.mustOK(e.post("/api/members/m-ben/remove", map[string]any{}, e.owner()))
				e.clock = e.clock.Add(time.Duration(days) * 24 * time.Hour)
				e.srv.MemberUpkeep(t.Context())
			}
			r := e.preview("m-ben")
			wantSaid(t, r, "flat@mail.example", "erased", "other_name 2")
			if got := fmt.Sprint(r.at("kept", 0, "names")); got != "[Grace Okafor]" {
				t.Errorf("who stays: %s", got)
			}
			e.mustOK(e.deleteMember("m-ben", map[string]any{"confirmName": confirm}, e.owner()))
			for _, table := range []string{"event_guests", "luma_guests", "attendees"} {
				if n := e.scalar(`SELECT count(*) FROM ` + table + ` WHERE name='Grace Okafor' AND email='flat@mail.example'`); n != int64(1) {
					t.Errorf("Grace in %s: %v", table, n)
				}
			}
			if got := e.found("ferrow"); len(got) != 0 {
				t.Errorf("his: %v", got)
			}
		})
	}
}

// "Left as they are" names everybody whose rows stay under an address.
func TestMemberDeleteNamesWhoStays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	d1.exec(`UPDATE People SET personal_email='flat@mail.example' WHERE person_id IN ('m-zelda','m-ben')`)
	syncMembers(t, e)
	e.lumaEvent(10, "gst-1,Grace Okafor,flat@mail.example,approved,\n")
	e.lumaEvent(11, "gst-2,Ben Ferrow,flat@mail.example,approved,\n")
	e.lumaEvent(12, "gst-3,Ben Ferrow,flat@mail.example,approved,\n")
	e.lumaEvent(13, "gst-4,,flat@mail.example,approved,\n")
	r := e.preview("m-zelda")
	wantSaid(t, r, "flat@mail.example", "in_use 4")
	if got := fmt.Sprint(r.at("kept", 0, "names")); got != "[Ben Ferrow Grace Okafor]" {
		t.Errorf("who stays: %s", got)
	}
}

// Long after Zelda was removed, Luma has Paul on her registration, with his own address. It is
// his now: Delete leaves it, and the event shows his name.
func TestMemberExpiredRegistrationPassedOn(t *testing.T) {
	t.Parallel()
	const paul = "Paul Moss,paul@mail.example,approved,2026-10-11T02:00:00Z\n"
	for _, tc := range []struct{ name, before, after, filed string }{
		{"hers alone", "gst-1,Zelda Quillfeather,zelda@home.example,approved,\n", "gst-1," + paul, ""},
		{"he was there already", "gst-1,Zelda Quillfeather,zelda@home.example,approved,\ngst-2," + paul, "gst-1," + paul, ""},
		{"one of her two", "gst-1,Zelda Quillfeather,zelda@home.example,approved,\ngst-3,Zelda Quillfeather,zelda@uw.example,approved,\n", "gst-1," + paul, "Zelda Quillfeather <zelda@uw.example>"},
		{"only a new address", "gst-1,Zelda Quillfeather,zelda@home.example,approved,\n", "gst-1,Zelda Quillfeather,new@mail.example,approved,\n", "Zelda Quillfeather <new@mail.example>"},
	} {
		for _, member := range []bool{false, true} {
			t.Run(fmt.Sprint(tc.name, ", a member ", member), func(t *testing.T) {
				e := newEnv(t)
				d1 := zeldaEnv(t, e)
				if member {
					d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,personal_email,join_date,agreed_to_membership_agreement) VALUES('m-paul','paul@uw.example','Paul','Moss','paul@mail.example','2026-01-06',1)`)
					syncMembers(t, e)
				}
				e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@cs.example,approved,\n") // she changed it before
				e.lumaEvent(10, tc.before)
				removeZelda(t, e, 31)
				e.lumaEvent(10, tc.after)
				if got := e.scalar(`SELECT coalesce(group_concat(name||' <'||email||'>'),'') FROM event_guests WHERE member_id='m-zelda'`); got != tc.filed {
					t.Errorf("filed under her: %v, want %v", got, tc.filed)
				}
				passed := strings.Contains(tc.after, "Paul")
				check := func(when string) {
					t.Helper()
					if n := e.scalar(`SELECT count(*) FROM event_guests WHERE name='Paul Moss' AND email='paul@mail.example' AND checked_in_at IS NOT NULL`); passed && n != int64(1) {
						t.Errorf("%s, Paul's visits: %v", when, n)
					}
					if got := e.history("m-paul"); member && passed && got != "Evening 10:11" {
						t.Errorf("%s, his history: %s", when, got)
					}
				}
				check("after the import")
				e.mustOK(e.deleteMember("m-zelda", map[string]any{"confirmName": "m-zelda"}, e.owner()))
				check("after Delete")
				if got := e.found("quillfeather", "zelda@"); len(got) != 0 {
					t.Errorf("hers: %v", got)
				}
			})
		}
	}
}

// Before the 30 days are over Undo can still bring her back, so the visit stays hers as it always did.
func TestMemberRemovedRegistrationPassedOn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	zeldaEnv(t, e)
	e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@home.example,approved,\n")
	removeZelda(t, e, 5)
	e.lumaEvent(10, "gst-1,Paul Moss,paul@mail.example,approved,2026-10-11T02:00:00Z\n")
	e.mustOK(e.post("/api/members/m-zelda/restore", map[string]any{}, e.owner()))
	if got := e.history("m-zelda"); got != "Evening 10:11" {
		t.Errorf("her history: %s", got)
	}
}

// A person who registers again under a new ID, long after being removed, gets their visits back.
func TestMemberExpiredHistoryFollowsThePerson(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	e.lumaEvent(10, "gst-1,Zee Quillfeather,zelda@uw.example,approved,2026-10-11T02:00:00Z\n")
	removeZelda(t, e, 31)
	d1.exec(strings.Replace(strings.Split(zeldaRow, ",\n")[0], "'m-zelda'", "'m-zelda-2'", 1))
	syncMembers(t, e)
	if got := e.history("m-zelda-2"); got != "Evening 10:11" {
		t.Errorf("their history: %s", got)
	}
}

// A survey answer has a line of its own, also beside a guest row with the same email.
func TestMemberDeleteListsSurveyAnswers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	zeldaEnv(t, e)
	event := e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@uw.example,approved,\n")
	e.survey(event, "zelda@uw.example,2026-10-11T05:00:00Z\n")
	r := e.preview("m-zelda")
	if len(r.list("erased")) != 2 || r.str("erased", 0, "kind") != "guest" || r.str("erased", 1, "kind") != "survey" || r.str("erased", 1, "emails", 0) != "zelda@uw.example" {
		t.Errorf("the list: %s", r.Raw)
	}
}

// The way out the dialog names: take the email off the record, then delete.
func TestMemberDeleteAfterTakingAnEmailOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	zeldaEnv(t, e)
	e.lumaEvent(10, "gst-1,Grace Okafor,zelda@home.example,approved,2026-10-11T02:00:00Z\ngst-2,Zelda Quillfeather,zelda@uw.example,approved,\n")
	e.lumaEvent(11, "gst-3,Zelda Quillfeather,zelda@home.example,approved,\n")
	wantSaid(t, e.preview("m-zelda"), "zelda@home.example", "erased", "erased, different name")
	e.mustOK(e.do("PATCH", "/api/members/m-zelda", map[string]any{"personal_email": nil, "auditNote": "not theirs"}, e.owner()))
	wantSaid(t, e.preview("m-zelda"), "zelda@home.example", "erased", "other_name 1")
	e.mustOK(deleteZelda(e))
	if n := e.scalar(`SELECT count(*) FROM event_guests WHERE name='Grace Okafor' AND checked_in_at IS NOT NULL`); n != int64(1) {
		t.Error("a stranger's visit was erased")
	}
	if got := e.found("quillfeather"); len(got) != 0 {
		t.Errorf("hers: %v", got)
	}
}

// everyRow is each place with a person in it: event, kind, email, name.
const everyRow = `SELECT event_id AS ev,'guest' AS kind,email,name FROM event_guests g WHERE NOT EXISTS (SELECT 1 FROM event_guest_addresses a WHERE a.guest_row_id=g.id AND a.former=0)
 UNION ALL SELECT event_id,'guest',email,name FROM event_guest_addresses WHERE former=0
 UNION ALL SELECT event_id,'former',email,NULL FROM event_guest_addresses WHERE former=1
 UNION ALL SELECT event_id,'luma',email,name FROM luma_guests
 UNION ALL SELECT event_id,'host',email,name FROM event_luma_hosts
 UNION ALL SELECT event_id,'survey',email,NULL FROM reflections
 UNION ALL SELECT '','attendee',email,name FROM attendees
 UNION ALL SELECT '','file',json_extract(j.value,'$.email'),json_extract(j.value,'$.name') FROM import_batches b, json_each(b.held_json,'$.guests') j WHERE b.held_json IS NOT NULL
 UNION ALL SELECT '','file',json_extract(j.value,'$.email'),NULL FROM import_batches b, json_each(b.held_json,'$.survey') j WHERE b.held_json IS NOT NULL`

type place struct{ event, kind, email, name string }

func (e *testEnv) places() []place {
	e.t.Helper()
	s := fmt.Sprint(e.scalar(`SELECT coalesce(group_concat(l,char(10)),'') FROM (SELECT ev||char(9)||kind||char(9)||email||char(9)||coalesce(name,'') AS l FROM (` + everyRow + `) ORDER BY l)`))
	var out []place
	for _, l := range strings.Split(s, "\n") {
		if f := strings.Split(l, "\t"); len(f) == 4 {
			out = append(out, place{f[0], f[1], f[2], f[3]})
		}
	}
	return out
}

// Random histories of two members and two strangers who share addresses, with something changing
// between the list and Delete. MEMBER_DELETE_SEEDS runs more of them.
func TestMemberDeleteRandomHistories(t *testing.T) {
	t.Parallel()
	seeds := 24
	if n, err := strconv.Atoi(os.Getenv("MEMBER_DELETE_SEEDS")); err == nil {
		seeds = n
	}
	outdated := 0
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			if randomHistory(t, seed) {
				outdated++
			}
		})
	}
	if outdated == 0 {
		t.Error("no list was ever out of date: the histories don't test that")
	}
	t.Logf("%d of %d lists were out of date", outdated, seeds)
}

func randomHistory(t *testing.T, seed int) (outdated bool) {
	rng := rand.New(rand.NewSource(int64(seed)))
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	pool := []string{"s1@mail.example", "s2@mail.example", "s3@mail.example", "s4@mail.example"}
	own := map[string][]string{"Zelda Quillfeather": {"zelda@uw.example", "zelda@home.example"}, "Zee Quillfeather": {"zelda@uw.example", "zelda@cs.example"}, "Ben Ferrow": {"ben@uw.example", "ben@home.example"}}
	names := []string{"Zelda Quillfeather", "Zee Quillfeather", "Ben Ferrow", "Noor Haddad", "Paul Quillfeather", ""}
	events := map[int]string{}
	trace := []string{}
	step := func() {
		n, name, email := 10+rng.Intn(3), names[rng.Intn(len(names))], pool[rng.Intn(len(pool))]
		if list := own[name]; list != nil && rng.Intn(3) == 0 {
			email = list[rng.Intn(2)]
		}
		row := fmt.Sprintf("gst-%d-%d,%s,%s,%s,%s\n", n, rng.Intn(5), name, email, []string{"approved", "waitlist"}[rng.Intn(2)], []string{"", "2026-10-13T02:00:00Z"}[rng.Intn(2)])
		kind := rng.Intn(12)
		trace = append(trace, fmt.Sprintf("%d %s", kind, strings.TrimSpace(row)))
		event, fields := events[n], []string{"eventName", fmt.Sprint("Evening ", n), "eventStartsAt", fmt.Sprintf("2026-10-%02dT18:00:00-07:00", n)}
		switch {
		case kind < 2:
			id, col, v := []string{"m-zelda", "m-ben"}[rng.Intn(2)], []string{"cs_email", "personal_email"}[rng.Intn(2)], append([]string{""}, pool...)[rng.Intn(5)]
			trace = append(trace, id+" "+col+"="+v)
			d1.exec(`UPDATE People SET `+col+`=nullif(?,'') WHERE person_id=?`, v, id)
			syncMembers(t, e)
		case kind == 2 && event != "":
			e.survey(event, email+",2026-10-13T05:00:00Z\n")
		case kind == 3 && event != "":
			e.exec(`INSERT OR IGNORE INTO event_luma_hosts VALUES(?,?,?,nullif(?,''))`, event, fmt.Sprint("usr-", rng.Intn(4)), email, name)
		case kind == 4 && event != "":
			e.exec(`INSERT OR IGNORE INTO luma_guests(event_id,guest_id,email,name,status,member_id,updated_at) VALUES(?,?,?,nullif(?,''),'approved',(SELECT person_id FROM member_email WHERE email=?),1)`, event, fmt.Sprintf("gst-%d-%d", n, rng.Intn(5)), email, name, email)
		case kind == 5 && event != "":
			e.importCSV(guestHead+row, append([]string{"lumaEventId", "evt-copy"}, fields...)...)
		case kind == 6:
			if id := e.scalar(`SELECT coalesce((SELECT id FROM match_reviews WHERE status='pending' ORDER BY email LIMIT 1),'')`).(string); id != "" {
				e.post("/api/people/reviews/"+id, map[string]any{"decision": []string{"confirm", "reject"}[rng.Intn(2)]}, e.owner())
			}
		default:
			if r := e.importCSV(guestHead+row, append([]string{"lumaEventId", fmt.Sprint("evt-", n)}, fields...)...); r.Status == 200 && r.str("eventId") != "" {
				events[n] = r.str("eventId")
			}
		}
	}
	for range 14 {
		step()
	}
	body := map[string]any{"confirmName": "Zelda Quillfeather"}
	mode := []string{"a member", "a member", "removed", "30 days"}[rng.Intn(4)]
	switch mode {
	case "removed":
		removeZelda(t, e, 0)
		step()
	case "30 days":
		removeZelda(t, e, 31)
		step()
		body["confirmName"] = "m-zelda"
	}

	list := e.preview("m-zelda")
	for range rng.Intn(4) {
		step()
	}
	before, log := e.places(), e.scalar(`SELECT count(*) FROM audit_log`)
	// Somebody said these guests aren't her.
	rejected := strings.Split(e.scalar(`SELECT coalesce(group_concat(email),'') FROM match_reviews WHERE status='rejected' AND candidate_person_id='m-zelda'`).(string), ",")
	failed := func(format string, args ...any) {
		t.Helper()
		t.Errorf("%s, %s\n  steps %s\n  list %s", mode, fmt.Sprintf(format, args...), strings.Join(trace, "\n        "), list.Raw)
	}
	r := e.approve("m-zelda", body, list.str("fingerprint"), e.owner())
	if r.Status == 409 {
		outdated = true
		if !slices.Equal(e.places(), before) || e.scalar(`SELECT count(*) FROM audit_log`) != log || mode == "a member" && d1.person("m-zelda") != 1 {
			failed("refused, but something changed")
		}
		old := list
		if list = e.preview("m-zelda"); list.str("fingerprint") == old.str("fingerprint") {
			failed("refused for a list that is the same")
		}
		r = e.approve("m-zelda", body, list.str("fingerprint"), e.owner())
	}
	if r.Status != 200 {
		failed("Delete: %d %s", r.Status, r.Raw)
		return
	}
	after := e.places()

	onList := func(x place) bool {
		for i := range list.list("erased") {
			if event := list.str("erased", i, "eventId"); (event == x.event || x.event == "") && slices.Contains(list.list("erased", i, "emails"), any(x.email)) && (x.name == "" || slices.Contains(list.list("erased", i, "names"), any(x.name))) {
				return true
			}
		}
		return false
	}
	for _, x := range before {
		if slices.Contains(after, x) || x.kind == "former" {
			continue
		}
		if x.kind == "attendee" { // deleted once their visits have moved: those are checked themselves
			continue
		}
		// The Luma list and a waiting file can repeat a registration of hers, by its guest id.
		copied := x.kind == "luma" || x.kind == "file"
		if !onList(x) {
			failed("erased, not on the list: %+v", x)
		}
		if x.name == "Ben Ferrow" && !copied || x.name != "" && !strings.HasPrefix(x.name, "Z") && mode == "30 days" && !copied {
			failed("erased somebody else's: %+v", x)
		}
	}
	// After 30 days only the names on the rows still filed under her are known.
	known := func(name string) bool {
		return mode != "30 days" || slices.ContainsFunc(before, func(x place) bool { return x.name == name && x.kind == "guest" && onList(x) })
	}
	for _, x := range after {
		hers := strings.HasPrefix(x.name, "Z") && known(x.name) || x.email == "zelda@uw.example" && mode != "30 days"
		if hers && !slices.ContainsFunc(list.list("kept"), func(k any) bool { return k.(map[string]any)["email"] == x.email }) && !slices.Contains(rejected, x.email) {
			failed("left without a word: %+v", x)
		}
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE (before_json LIKE '%"Ze%Quillfeather%' OR after_json LIKE '%"Ze%Quillfeather%')`); n != int64(0) && len(list.list("kept")) == 0 && mode != "30 days" && rejected[0] == "" {
		failed("her name is in the audit log, and nothing says so")
	}
	return
}
