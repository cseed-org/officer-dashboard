package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/auth"
)

// pairsEnv has two officers who have the name of a member: u-1 with the member's NetID at the other
// UW address, u-2 with another address. m-3 and m-4 are two members with one name.
func pairsEnv(t *testing.T) (*testEnv, actor) {
	t.Helper()
	e, owner := matchEnv(t, matchCase{one: [3]string{"marlo@uw.edu"}, two: [3]string{"wren@uw.edu"}, accounts: []matchAccount{{school: "marlo@u.washington.edu"}, {school: "wren.t@mail.example", legacy: "wren.old@mail.example"}}})
	e.member("m-1", "Marlo", "Placeholder", "marlo@uw.edu")
	e.member("m-2", "Wren", "Testerly", "wren@uw.edu")
	e.member("m-3", "Rowan", "Sampleton", "rowan@uw.edu")
	e.member("m-4", "Rowan", "Sampleton", "r.sampleton@mail.example")
	e.exec(`UPDATE users SET name='Marlo Placeholder',title='VP Events' WHERE id='u-1'`)
	e.exec(`UPDATE users SET name='wren  Testerly' WHERE id='u-2'`)
	return e, owner
}

// pairList is the list as "u-1+m-1 uw_email; ...".
func pairList(r reply) string {
	out := []string{}
	for i := range r.list("items") {
		out = append(out, r.str("items", i, "people", 0, "id")+"+"+r.str("items", i, "people", 1, "id")+" "+r.str("items", i, "reason"))
	}
	return strings.Join(out, "; ")
}

func (e *testEnv) wantPairs(when string, who actor, want string) reply {
	e.t.Helper()
	r := e.mustOK(e.get(duplicatesPath, who))
	if got := pairList(r); got != want {
		e.t.Errorf("%s: %q, want %q", when, got, want)
	}
	if n := strings.Count(want, "+"); r.num("total") != int64(n) {
		e.t.Errorf("%s: total %d, want %d", when, r.num("total"), n)
	}
	return r
}

func officerAnswer(r reply, i int) map[string]any {
	return with(notSame(r, i), "kind", "officer_member")
}

func TestOfficersAreSuggestedBesideMembers(t *testing.T) {
	t.Parallel()
	e, who := pairsEnv(t)
	const all = "u-1+m-1 uw_email; m-3+m-4 name; u-2+m-2 name"
	r := e.wantPairs("both kinds, the strongest reason first", who, all)
	if got := fmt.Sprint(r.at("items", 0, "people", 0)); got != "map[email:marlo@u.washington.edu id:u-1 isOwner:false joinDate:<nil> kind:officer name:Marlo Placeholder preferredName:<nil> title:VP Events]" {
		t.Errorf("the officer: %s", got)
	}
	if got := r.str("items", 0, "people", 1, "kind"); got != "member" {
		t.Errorf("the member is a %q", got)
	}

	e.linkOfficer("u-1", "m-1")
	e.wantPairs("linked", who, "m-3+m-4 name; u-2+m-2 name")
	e.exec(`UPDATE officer_links SET paused='returned',paused_at=1`)
	e.wantPairs("a paused link waits by itself", who, "m-3+m-4 name; u-2+m-2 name")
	e.exec(`DELETE FROM officer_links`)
	e.wantPairs("unlinked", who, all)
	e.exec(`UPDATE users SET active=0 WHERE id='u-1'`)
	e.wantPairs("the account is off", who, "m-3+m-4 name; u-2+m-2 name")
	e.exec(`UPDATE users SET active=1,school_email='marlo@uw.edu' WHERE id='u-1'`)
	e.wantPairs("one line by the email", who, "m-3+m-4 name; u-2+m-2 name")
	e.exec(`UPDATE users SET school_email='marlo@u.washington.edu' WHERE id='u-1'`)
	e.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('m-1','removing',1,2,'{}')`)
	e.wantPairs("the member is being removed", who, "m-3+m-4 name; u-2+m-2 name")
}

// Another officer gets the pair for a reason they can see, or not at all.
func TestAPairShowsNoHiddenEmail(t *testing.T) {
	t.Parallel()
	e, who := pairsEnv(t)
	plain := e.plainOfficer()
	r := e.wantPairs("without a profile the school email is hidden", plain, "u-1+m-1 name; m-3+m-4 name; u-2+m-2 name")
	if strings.Contains(string(r.Raw), "u.washington.edu") || strings.Contains(string(r.Raw), "wren.t@") {
		t.Errorf("a hidden email: %s", r.Raw)
	}
	e.exec(`UPDATE users SET name='Somebody Else' WHERE id='u-1'`)
	e.wantPairs("only the hidden email says it", plain, "m-3+m-4 name; u-2+m-2 name")
	e.wantPairs("only the hidden email says it, for Edit officers", who, "u-1+m-1 uw_email; m-3+m-4 name; u-2+m-2 name")
	e.exec(`INSERT INTO officer_profiles(user_id,phone,birthday) VALUES('u-1','+1 206 555 0100','01-02')`)
	e.wantPairs("with a profile everybody sees it", plain, "u-1+m-1 uw_email; m-3+m-4 name; u-2+m-2 name")
}

func TestAnswerAnOfficerPair(t *testing.T) {
	t.Parallel()
	e, who := pairsEnv(t)
	r := e.wantPairs("before", who, "u-1+m-1 uw_email; m-3+m-4 name; u-2+m-2 name")
	old := officerAnswer(r, 2)
	expectStatus(t, "as if they were two members", e.post(dismissPath, notSame(r, 2), who), 409)
	refused(t, "an officer without the permission", e.post(dismissPath, old, e.plainOfficer()), "edit_officers")
	expectStatus(t, "another member", e.post(dismissPath, with(old, "personIds", []string{"u-2", "m-1"}), who), 409)
	expectStatus(t, "nobody's account", e.post(dismissPath, with(old, "personIds", []string{"u-9", "m-2"}), who), 404)
	e.exec(`UPDATE users SET school_email='wren.new@mail.example' WHERE id='u-2'`)
	expectStatus(t, "an email changed", e.post(dismissPath, old, who), 409)
	if n := e.scalar(`SELECT count(*) FROM duplicate_dismissals`); n != int64(0) {
		t.Fatalf("%v answers were saved", n)
	}

	r = e.wantPairs("again", who, "u-1+m-1 uw_email; m-3+m-4 name; u-2+m-2 name")
	answer := map[string]any{"answerId": e.mustOK(e.post(dismissPath, officerAnswer(r, 2), who)).str("answerId")}
	e.wantPairs("answered", who, "u-1+m-1 uw_email; m-3+m-4 name")
	if got := e.scalar(`SELECT pair||' '||a_id||' '||b_id||' '||reason FROM duplicate_dismissals`); got != "officer_member u-2 m-2 name" {
		t.Errorf("saved %v", got)
	}
	expectStatus(t, "answered already", e.post(dismissPath, officerAnswer(r, 2), who), 409)
	e.exec(`UPDATE users SET school_email='wren@u.washington.edu' WHERE id='u-2'`)
	e.wantPairs("a stronger reason", who, "u-1+m-1 uw_email; u-2+m-2 uw_email; m-3+m-4 name")
	e.exec(`UPDATE users SET school_email='wren.new@mail.example' WHERE id='u-2'`)
	e.mustOK(e.post(duplicatesPath+"/undo", answer, who))
	e.wantPairs("undone", who, "u-1+m-1 uw_email; m-3+m-4 name; u-2+m-2 name")
	expectStatus(t, "undone twice", e.post(duplicatesPath+"/undo", answer, who), 409)
	if got := e.scalar(`SELECT group_concat(action||' '||entity_id||' '||after_json, '; ') FROM (SELECT * FROM audit_log WHERE action LIKE 'member.officer_%' ORDER BY rowid)`); got != `member.officer_pair_dismissed m-2 {"accountId":"u-2"}; member.officer_pair_dismissal_undone m-2 {"accountId":"u-2"}` {
		t.Errorf("audit log: %v", got)
	}

	e.mustOK(e.post(dismissPath, officerAnswer(e.mustOK(e.get(duplicatesPath, who)), 2), who))
	e.mustOK(e.act("m-2", "delete", map[string]any{"confirmName": "Wren Testerly"}, who))
	if n := e.scalar(`SELECT count(*) FROM duplicate_dismissals`); n != int64(0) {
		t.Error("the answer about a deleted member is still there")
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action LIKE 'member.officer_pair%' AND after_json IS NOT NULL`); n != int64(0) {
		t.Errorf("%v entries still name the account", n)
	}
}

// An owner's account takes an owner, also for the answer and its Undo.
func TestOnlyAnOwnerAnswersForAnOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	name := strings.Fields(fmt.Sprint(e.scalar(`SELECT name FROM users WHERE id='user-leadership'`)))
	e.member("m-1", strings.Join(name[:len(name)-1], " "), name[len(name)-1], "first@uw.example")
	r := e.wantPairs("shown to all", e.director(), "user-leadership+m-1 name")
	if r.at("items", 0, "people", 0, "isOwner") != true {
		t.Errorf("not marked as an owner's: %s", r.Raw)
	}
	wantRefusal(t, "answer", e.post(dismissPath, officerAnswer(r, 0), e.director()), 403, "only an owner")
	answer := map[string]any{"answerId": e.mustOK(e.post(dismissPath, officerAnswer(r, 0), e.owner())).str("answerId")}
	wantRefusal(t, "undo", e.post(duplicatesPath+"/undo", answer, e.director()), 403, "only an owner")
	e.mustOK(e.post(duplicatesPath+"/undo", answer, e.owner()))
}

func TestWhatNeedsAnotherLook(t *testing.T) {
	t.Parallel()
	e, who := matchEnv(t, plainLink)
	refused(t, "an officer without the permission", e.get(linksPath, e.plainOfficer()), "edit_officers")
	expectStatus(t, "nobody", e.get(linksPath, anon), 401)
	look := func(when, conflicts, paused string) reply {
		t.Helper()
		r := e.mustOK(e.get(linksPath, who))
		got := map[string]string{}
		for _, part := range []string{"conflicts", "paused"} {
			for i := range r.list(part) {
				got[part] += r.str(part, i, "id")
				for j := range r.list(part, i, "claims") {
					got[part] += fmt.Sprint(" ", r.at(part, i, "claims", j, "field"), "=", r.at(part, i, "claims", j, "email"), ">", r.at(part, i, "claims", j, "member", "id"))
				}
			}
		}
		if got["conflicts"] != conflicts || got["paused"] != paused {
			t.Errorf("%s: %v", when, got)
		}
		return r
	}
	look("nothing", "", "")
	e.exec(`INSERT INTO member_emails(email,person_id,confirmed_at) VALUES(?,'m-1',1),(?,'m-2',1)`, matchSchool, matchOld)
	look("the old sign-in email isn't shown", "u-1 school="+matchSchool+">m-1 sign_in=<nil>>m-2", "")
	e.exec(`UPDATE users SET active=0 WHERE id='u-1'`)
	look("off", "", "")
	e.exec(`UPDATE users SET active=1 WHERE id='u-1'`)
	e.exec(`DELETE FROM member_emails`)

	e.linkOfficer("u-1", "m-1")
	look("a link that counts", "", "")
	e.exec(`UPDATE officer_links SET paused='emails',paused_at=1`)
	e.exec(`UPDATE users SET school_email='second@uw.example' WHERE id='u-1'`)
	r := look("the email is another member's", "", "u-1 school=second@uw.example>m-2")
	if r.str("paused", 0, "member", "id") != "m-1" || r.str("paused", 0, "link", "paused") != "emails" {
		t.Errorf("paused: %s", r.Raw)
	}
	e.exec(`UPDATE users SET active=0 WHERE id='u-1'`)
	look("paused, and the account is off", "", "u-1 school=second@uw.example>m-2")
	e.exec(`UPDATE users SET active=1 WHERE id='u-1'`)
	e.exec(`UPDATE users SET school_email=? WHERE id='u-1'`, matchSchool)
	e.exec(`UPDATE officer_links SET paused='registered_again'`)
	look("registered again", "", "u-1")
	e.exec(`UPDATE officer_links SET paused='removed'`)
	e.exec(`DELETE FROM members_mirror WHERE person_id='m-1'`)
	if r := look("the member vanished", "", "u-1"); r.at("paused", 0, "member") != nil {
		t.Errorf("a member who is gone: %s", r.Raw)
	}
	e.exec(`INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('m-1','removed',1,?,'{"person":{"person_id":"m-1","first_name":"First","last_name":"Sample"},"submissions":[]}')`, e.clock.Add(time.Hour).UnixMilli())
	r = look("a removal's Undo settles it, and it can be ended meanwhile", "", "u-1")
	if r.at("paused", 0, "member") != nil || r.str("paused", 0, "removal", "name") != "First Sample" {
		t.Errorf("a removed member: %s", r.Raw)
	}
	// Only a removal that Cloudflare confirmed runs out, and takes the link with it.
	for _, state := range []string{"removed", "removing", "restored"} {
		e.exec(`UPDATE member_status SET state=?`, state)
		if r := e.mustOK(e.get(linksPath, who)); r.str("paused", 0, "removal", "state") != state {
			t.Errorf("a member who is %s: %v", state, r.at("paused", 0, "removal"))
		}
	}
}

// Whatever paused a link and whatever the emails say, the list has it, with what ends it.
func TestEveryPausedLinkIsListedAndCanBeEnded(t *testing.T) {
	t.Parallel()
	for emails, change := range map[string]string{
		"name nobody":            `school_email='nobody@uw.example',personal_email=NULL,email=NULL`,
		"name another member":    `school_email='second@uw.example',personal_email=NULL,email=NULL`,
		"name the same member":   `school_email='first@uw.example',personal_email=NULL,email=NULL`,
		"name two members":       `school_email='first@uw.example',personal_email='second@uw.example',email=NULL`,
		"are off, and nobody's":  `active=0,school_email='nobody@uw.example',personal_email=NULL,email=NULL`,
		"are off, and another's": `active=0,school_email='second@uw.example',personal_email=NULL,email=NULL`,
	} {
		for _, paused := range []string{"emails", "removed", "registered_again", "returned"} {
			if paused == "removed" && strings.Contains(emails, "another") {
				continue // becomes "emails" when that is written, as the member is listed here
			}
			t.Run(paused+", the emails "+emails, func(t *testing.T) {
				t.Parallel()
				e, who := matchEnv(t, plainLink)
				e.linkOfficer("u-1", "m-1")
				e.exec(`UPDATE users SET ` + change + ` WHERE id='u-1'`)
				e.exec(`UPDATE officer_links SET paused=?,paused_at=1`, paused)
				r := e.mustOK(e.get(linksPath, who))
				if len(r.list("paused")) != 1 || len(r.list("conflicts")) != 0 {
					t.Fatalf("listed: %s", r.Raw)
				}
				match := map[string]string{"name the same member": "m-1", "name another member": "m-2", "are off, and another's": "m-2"}[emails]
				if paused == "emails" && match == "m-2" { // the emails and the link disagree
					match = ""
				}
				if got := r.str("paused", 0, "match", "id"); got != match {
					t.Errorf("one line with %q, want %q", got, match)
				}
				e.mustOK(e.post(unlinkPath, map[string]any{"userId": "u-1", "revision": r.str("paused", 0, "link", "revision")}, who))
				if r := e.mustOK(e.get(linksPath, who)); len(r.list("paused")) != 0 {
					t.Errorf("after Unlink: %s", r.Raw)
				}
			})
		}
	}
}

// Each permission by itself: only Edit officers learns of a link, or of an email through one.
func TestOnlyEditOfficersLearnsOfALink(t *testing.T) {
	t.Parallel()
	const hidden = "desk@mail.example"
	e, _ := matchEnv(t, matchCase{one: [3]string{matchSchool}, two: [3]string{"second@uw.example"}, accounts: []matchAccount{{school: hidden}, {school: "other.desk@mail.example"}}, link: "m-1"})
	e.exec(`INSERT INTO officer_links(user_id,person_id,join_date,linked_by,linked_at,revision,paused,paused_at) SELECT 'u-2','m-2',join_date,NULL,1,'waiting','returned',1 FROM members_mirror WHERE person_id='m-2' ON CONFLICT(user_id) DO UPDATE SET paused='returned',paused_at=1`)
	for _, held := range auth.Permissions() {
		id := "only-" + string(held)
		e.exec(`INSERT INTO users(id,discord_id,name) VALUES(?,?,?)`, id, id, id)
		e.exec(`INSERT INTO subteams(id,name) VALUES(?,?)`, id, id)
		e.exec(`INSERT INTO officer_subteams(user_id,subteam_id) VALUES(?,?)`, id, id)
		e.exec(`INSERT INTO team_permissions(subteam_id,permission) VALUES(?,?)`, id, held)
		who, editor := e.as(id), held == auth.EditOfficers
		member := e.mustOK(e.get("/api/members/m-1", who))
		if got := len(member.list("linkedAccounts")); (got == 1) != editor {
			t.Errorf("%s: %d linked accounts", held, got)
		}
		profile := e.mustOK(e.get("/api/people/m-1", who))
		if got := profile.at("officers", 0, "match") != nil; got != editor {
			t.Errorf("%s: says how the account matches: %v", held, got)
		}
		status := 403
		if editor {
			status = 200
		}
		expectStatus(t, string(held)+", the list", e.get(linksPath, who), status)
		if editor {
			continue
		}
		for _, path := range []string{"/api/members/m-1", "/api/people/m-1", "/api/members", duplicatesPath} {
			if raw := string(e.mustOK(e.get(path, who)).Raw); strings.Contains(raw, "desk@mail.example") || strings.Contains(raw, "revision") {
				t.Errorf("%s learns of the link from %s: %s", held, path, raw)
			}
		}
	}
}

func TestMembersWithoutTheOfficerRows(t *testing.T) {
	t.Parallel()
	e, who := pairsEnv(t)
	r := e.mustOK(e.get("/api/members?q=marlo&limit=1", who))
	if len(r.list("items")) != 0 || len(r.list("officerRows")) != 1 || r.num("total") != 2 {
		t.Fatalf("setup, the officer comes first: %s", r.Raw)
	}
	r = e.mustOK(e.get("/api/members?q=marlo&limit=1&rows=members", who))
	if len(r.list("items")) != 1 || len(r.list("officerRows")) != 0 || r.num("total") != 1 || r.str("items", 0, "person_id") != "m-1" {
		t.Errorf("members only: %s", r.Raw)
	}
}

// How an account is a member's, on the profile, and what Remove says about it.
func TestAProfileSaysHowAnAccountMatches(t *testing.T) {
	t.Parallel()
	e, who := matchEnv(t, matchCase{one: [3]string{matchSchool}, two: [3]string{"second@uw.example"}, accounts: []matchAccount{{school: matchSchool}, {school: "desk@mail.example"}}, link: "m-2"})
	e.exec(`DELETE FROM officer_links`)
	p := e.mustOK(e.linkPreview("u-2", "m-1", who))
	revision := e.mustOK(e.post(linksPath, linkBody("u-2", "m-1", p), who)).str("revision")
	r := e.mustOK(e.get("/api/people/m-1", who))
	if len(r.list("officers")) != 2 {
		t.Fatalf("officers: %s", r.Raw)
	}
	a, b := r.at("officers", 0, "match").(map[string]any), r.at("officers", 1, "match").(map[string]any)
	if a["byEmail"] != true || a["email"] != matchSchool || a["link"] != nil || a["remove"] != "turns_off" {
		t.Errorf("by the email: %v", a)
	}
	if b["byEmail"] != false || b["email"] != nil || b["remove"] != "stays" || fmt.Sprint(b["hostedEvents"]) != "1" || r.str("officers", 1, "match", "link", "revision") != revision {
		t.Errorf("by the link: %v", b)
	}
	d := e.mustOK(e.get("/api/members/m-1", who))
	if len(d.list("accounts")) != 1 || fmt.Sprint(d.at("linkedAccounts")) != "[map[email:desk@mail.example id:u-2 name:Officer 2 paused:false]]" {
		t.Errorf("for Remove: %s", d.Raw)
	}
	e.exec(`UPDATE officer_links SET paused='returned',paused_at=1`)
	if d := e.mustOK(e.get("/api/members/m-1", who)); d.at("linkedAccounts", 0, "paused") != true {
		t.Errorf("for Delete, a paused link: %s", d.Raw)
	}
	e.exec(`UPDATE officer_links SET paused=NULL,paused_at=NULL`)
	plain := e.plainOfficer()
	e.exec(`UPDATE users SET active=0 WHERE id='u-2'`)
	if r := e.mustOK(e.get("/api/people/m-1", who)); len(r.list("officers")) != 1 || r.str("offOfficers", 0, "id") != "u-2" || r.str("offOfficers", 0, "match", "link", "revision") != revision {
		t.Errorf("the linked account is off: %s", r.Raw)
	}
	if r := e.mustOK(e.get("/api/people/m-1", plain)); len(r.list("offOfficers")) != 0 {
		t.Errorf("an account that is off, without the permission: %s", r.Raw)
	}
	e.exec(`UPDATE users SET active=1 WHERE id='u-2'`)
	if r := e.mustOK(e.get("/api/people/m-1", plain)); len(r.list("officers")) != 2 || r.at("officers", 0, "match") != nil || r.at("officers", 1, "match") != nil {
		t.Errorf("without the permission: %s", r.Raw)
	}
	if d := e.mustOK(e.get("/api/members/m-1", plain)); len(d.list("linkedAccounts")) != 0 {
		t.Errorf("without the permission: %s", d.Raw)
	}
}

func TestThePreviewSaysWhy(t *testing.T) {
	t.Parallel()
	e, who := pairsEnv(t)
	for _, c := range [][3]string{{"u-1", "m-1", "uw_email"}, {"u-2", "m-2", "name"}, {"u-1", "m-2", ""}} {
		if got := e.mustOK(e.linkPreview(c[0], c[1], who)).str("reason"); got != c[2] {
			t.Errorf("%s and %s: %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
