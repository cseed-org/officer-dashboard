package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/store"
)

const (
	linksPath  = "/api/people/officer-links"
	unlinkPath = linksPath + "/unlink"
)

// linkOfficer writes a link past the checks of the API.
func (e *testEnv) linkOfficer(user, member string) {
	e.t.Helper()
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		_, err := q.SaveOfficerLink(context.Background(), user, member, nil, 1)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) linkPreview(user, member string, who actor) reply {
	return e.get(linksPath+"/preview?userId="+user+"&memberId="+member, who)
}

func linkBody(user, member string, preview reply) map[string]any {
	return map[string]any{"userId": user, "memberId": member, "fingerprint": preview.str("fingerprint")}
}

func (e *testEnv) linkedTo(user string) string {
	return fmt.Sprint(e.scalar(`SELECT coalesce((SELECT person_id||coalesce(' '||paused,'') FROM officer_links WHERE user_id=?),'none')`, user))
}

func (e *testEnv) wantLinked(when, user, want string) {
	e.t.Helper()
	if got := e.linkedTo(user); got != want {
		e.t.Errorf("%s: %s is linked to %q, want %q", when, user, got, want)
	}
}

func wantRefusal(t *testing.T, what string, r reply, code int, says string) {
	t.Helper()
	if r.Status != code || !strings.Contains(string(r.Raw), says) {
		t.Errorf("%s: %d %s, want %d with %q", what, r.Status, r.Raw, code, says)
	}
}

// plainLink is an account and two members with nothing in common.
var plainLink = matchCase{one: [3]string{"first@uw.example"}, two: [3]string{"second@uw.example"}, accounts: []matchAccount{{school: matchSchool, personal: matchHome, legacy: matchOld}}}

func TestLinkAndUnlink(t *testing.T) {
	t.Parallel()
	e, who := matchEnv(t, plainLink)
	p := e.mustOK(e.linkPreview("u-1", "m-1", who))
	if p.str("officer", "name") != "Officer 1" || p.str("member", "name") != "First Sample" || p.str("remove") != "stays" || p.num("hostedEvents") != 1 || p.at("link") != nil {
		t.Errorf("preview %s", p.Raw)
	}
	if strings.Contains(string(p.Raw), matchOld) {
		t.Errorf("the old sign-in email isn't shown elsewhere: %s", p.Raw)
	}
	before := e.scalar(`SELECT group_concat(id||active||is_owner||coalesce(school_email,'')||coalesce(personal_email,'')||coalesce(email,'')||coalesce(access_email,'')||updated_at) FROM users`)
	revision := e.mustOK(e.post(linksPath, linkBody("u-1", "m-1", p), who)).str("revision")
	e.wantLinked("linked", "u-1", "m-1")
	if after := e.scalar(`SELECT group_concat(id||active||is_owner||coalesce(school_email,'')||coalesce(personal_email,'')||coalesce(email,'')||coalesce(access_email,'')||updated_at) FROM users`); after != before {
		t.Errorf("the accounts changed: %v, were %v", after, before)
	}
	if n := e.scalar(`SELECT count(*) FROM member_emails`); n != int64(0) {
		t.Errorf("a link made %v confirmed addresses", n)
	}
	if got := e.matchAnswers(plainLink, who); got.directory != "m-1" || got.hosted != "m-1" || got.analytics != "m-1" || got.profiles != "m-1:u-1" {
		t.Errorf("linked: %+v", got)
	}
	wantRefusal(t, "linked twice", e.post(linksPath, linkBody("u-1", "m-1", p), who), 409, "already linked")
	wantRefusal(t, "linked to another", e.linkPreview("u-1", "m-2", who), 409, "already linked")
	wantRefusal(t, "an old revision", e.post(unlinkPath, map[string]any{"userId": "u-1", "revision": "old"}, who), 409, "since you saw it")
	e.wantLinked("refused", "u-1", "m-1")
	e.mustOK(e.post(unlinkPath, map[string]any{"userId": "u-1", "revision": revision}, who))
	e.wantLinked("unlinked", "u-1", "none")
	wantRefusal(t, "unlinked twice", e.post(unlinkPath, map[string]any{"userId": "u-1", "revision": revision}, who), 409, "since you saw it")
	if got := e.matchAnswers(plainLink, who); got.directory != "own" || got.hosted != "nobody" || got.profiles != "none" {
		t.Errorf("unlinked: %+v", got)
	}
	if got := e.scalar(`SELECT group_concat(action||' '||entity_id||' '||after_json, '; ') FROM (SELECT * FROM audit_log WHERE action LIKE 'member.officer_%' ORDER BY created_at, rowid)`); got != `member.officer_linked m-1 {"accountId":"u-1"}; member.officer_unlinked m-1 {"accountId":"u-1"}` {
		t.Errorf("audit log: %v", got)
	}
}

func TestWhatCannotBeLinked(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		what, change, says string
		code               int
	}{
		{"the account is off", `UPDATE users SET active=0 WHERE id='u-1'`, "turned off", 409},
		{"no such account", `UPDATE users SET id='u-9' WHERE id='u-1'`, "not found", 404},
		{"no such member", `DELETE FROM members_mirror WHERE person_id='m-1'`, "isn't in the directory", 409},
		// The same words: a link doesn't tell that somebody is being removed.
		{"a removal isn't finished", `INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('m-1','removing',1,2,'{}')`, "isn't in the directory", 409},
		{"the member has the email", `UPDATE members_mirror SET uw_email='one@uw.example' WHERE person_id='m-1'`, "one line already", 409},
		{"another member has the email", `UPDATE members_mirror SET uw_email='one@uw.example' WHERE person_id='m-2'`, "email of another member", 409},
		{"it is confirmed for another member", `INSERT INTO member_emails(email,person_id,confirmed_at) VALUES('one@home.example','m-2',1)`, "email of another member", 409},
		{"two members have the emails", `UPDATE members_mirror SET uw_email=CASE person_id WHEN 'm-1' THEN 'one@uw.example' ELSE 'one@home.example' END WHERE person_id IN ('m-1','m-2')`, "two member records", 409},
		{"a name changed", `UPDATE members_mirror SET last_name='Changed',record_json=json_set(record_json,'$.last_name','Changed') WHERE person_id='m-1'`, "changed since", 409},
		{"an address changed", `UPDATE users SET personal_email='new@home.example' WHERE id='u-1'`, "changed since", 409},
		{"registered again", `UPDATE members_mirror SET join_date='2026-02-02',record_json=json_set(record_json,'$.join_date','2026-02-02') WHERE person_id='m-1'`, "changed since", 409},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			e, who := matchEnv(t, plainLink)
			p := e.mustOK(e.linkPreview("u-1", "m-1", who))
			if strings.Contains(c.change, "SET id=") {
				e.exec(`DELETE FROM event_host_officers`)
			}
			e.exec(c.change)
			wantRefusal(t, "link", e.post(linksPath, linkBody("u-1", "m-1", p), who), c.code, c.says)
			if c.says != "changed since" {
				wantRefusal(t, "preview", e.linkPreview("u-1", "m-1", who), c.code, c.says)
			}
			e.wantLinked("refused", "u-1", "none")
		})
	}
}

func TestWhoMayLink(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.member("m-1", "First", "Sample", "first@uw.example")
	try := func(who actor, user string) (preview, link, unlink reply) {
		preview = e.linkPreview(user, "m-1", who)
		seen := e.mustOK(e.linkPreview(user, "m-1", e.owner()))
		return preview, e.post(linksPath, linkBody(user, "m-1", seen), who), e.post(unlinkPath, map[string]any{"userId": user, "revision": "x"}, who)
	}
	for _, c := range []struct {
		what, user, says string
		who              actor
		code             int
	}{
		{"an officer without Edit officers", "user-priya", "permission", e.plainOfficer(), 403},
		{"Edit officers, an owner's account", "user-leadership", "only an owner", e.director(), 403},
		{"nobody", "user-priya", "ign in", actor{}, 401},
	} {
		a, b, d := try(c.who, c.user)
		for i, r := range []reply{a, b, d} {
			wantRefusal(t, fmt.Sprint(c.what, " ", i), r, c.code, c.says)
		}
		e.wantLinked(c.what, c.user, "none")
	}
	_, linked, _ := try(e.owner(), "user-leadership")
	e.mustOK(linked)
	wantRefusal(t, "unlinking an owner", e.post(unlinkPath, map[string]any{"userId": "user-leadership", "revision": linked.str("revision")}, e.director()), 403, "only an owner")
	_, linked, _ = try(e.director(), "user-priya")
	e.mustOK(linked)
	e.mustOK(e.post(unlinkPath, map[string]any{"userId": "user-priya", "revision": linked.str("revision")}, e.director()))
}

// Linking again takes the place of a paused link, wherever it pointed.
func TestLinkAgain(t *testing.T) {
	t.Parallel()
	e, who := matchEnv(t, plainLink)
	e.linkOfficer("u-1", "m-1")
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		return q.Exec(context.Background(), `UPDATE members_mirror SET join_date='2026-02-02' WHERE person_id='m-1'`)
	}); err != nil {
		t.Fatal(err)
	}
	e.wantLinked("registered again", "u-1", "m-1 registered_again")
	p := e.mustOK(e.linkPreview("u-1", "m-2", who))
	if p.str("link", "memberId") != "m-1" || p.str("link", "paused") != "registered_again" {
		t.Errorf("preview %s", p.Raw)
	}
	// Somebody ends the paused link meanwhile.
	e.mustOK(e.post(unlinkPath, map[string]any{"userId": "u-1", "revision": p.str("link", "revision")}, who))
	wantRefusal(t, "the link changed", e.post(linksPath, linkBody("u-1", "m-2", p), who), 409, "changed since")
	e.linkOfficer("u-1", "m-1")
	e.exec(`UPDATE officer_links SET paused='returned',paused_at=1`)
	e.mustOK(e.post(linksPath, linkBody("u-1", "m-2", e.mustOK(e.linkPreview("u-1", "m-2", who))), who))
	e.wantLinked("linked again", "u-1", "m-2")
	if got := e.scalar(`SELECT group_concat(action||' '||entity_id, '; ') FROM (SELECT * FROM audit_log WHERE action LIKE 'member.officer_%' ORDER BY created_at, rowid)`); got != "member.officer_unlinked m-1; member.officer_unlinked m-1; member.officer_linked m-2" {
		t.Errorf("audit log: %v", got)
	}
}

// Through the real Remove, Undo, Delete and sync, with D1 behind them.
func TestALinkThroughRemoveAndUndo(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		what, meanwhile, after string
	}{
		{"undone", "", "m-1"},
		{"the officer has another member's email by now", `UPDATE users SET school_email='second@uw.example' WHERE id='u-1'`, "m-1 emails"},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			e, who := matchEnv(t, plainLink)
			e.linkOfficer("u-1", "m-1")
			e.mustOK(e.post("/api/members/m-1/remove", map[string]any{}, who))
			e.wantLinked("removed", "u-1", "m-1 removed")
			syncMembers(t, e)
			e.wantLinked("removed and synced", "u-1", "m-1 removed")
			if c.meanwhile != "" {
				e.exec(c.meanwhile)
			}
			e.mustOK(e.post("/api/members/m-1/restore", map[string]any{}, who))
			e.wantLinked("undone", "u-1", c.after)
			syncMembers(t, e)
			e.wantLinked("undone and synced", "u-1", c.after)
		})
	}
	for _, how := range []string{"deleted", "deleted after a removal", "expired"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			e, who := matchEnv(t, plainLink)
			e.mustOK(e.post(linksPath, linkBody("u-1", "m-1", e.mustOK(e.linkPreview("u-1", "m-1", who))), who))
			if how != "deleted" {
				e.mustOK(e.post("/api/members/m-1/remove", map[string]any{}, who))
			}
			if how == "expired" {
				e.clock = e.clock.Add(31 * 24 * time.Hour)
				if err := e.srv.expireRemovedMembers(context.Background()); err != nil {
					t.Fatal(err)
				}
			} else {
				e.mustOK(e.act("m-1", "delete", map[string]any{"confirmName": "First Sample"}, who))
				if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='member.officer_linked' AND after_json IS NOT NULL`); n != int64(0) {
					t.Error("the entry of the link is not blanked")
				}
			}
			e.wantLinked(how, "u-1", "none")
			if on := e.scalar(`SELECT active FROM users WHERE id='u-1'`); on != int64(1) {
				t.Error("the linked account is off")
			}
		})
	}
}

func TestAgentsDoNotLink(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c := &Ctx{S: e.srv, Agent: "agent", R: &http.Request{}}
	if err := c.linkAccess(e.db.Read()); err == nil || !strings.Contains(err.Error(), "agent") {
		t.Errorf("an agent may link: %v", err)
	}
}
