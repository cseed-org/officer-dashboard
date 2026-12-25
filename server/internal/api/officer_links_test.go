package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

// Undo with a newer registration kept: the same ID and join date, and somebody else's details.
func TestAnUndoThatKeepsANewerRegistrationPausesTheLink(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	e.linkOfficer("user-ava", "m-priya")
	joined := e.scalar(`SELECT join_date FROM members_mirror WHERE person_id='m-priya'`)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, e.owner()))
	e.wantLinked("removed", "user-ava", "m-priya removed")
	d1.exec(strings.Replace(priyaElsewhere, "2026-11-01", fmt.Sprint(joined), 1))
	expectStatus(t, "without accepting it", e.post("/api/members/m-priya/restore", map[string]any{}, e.owner()), 409)
	e.wantLinked("refused", "user-ava", "m-priya removed")
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{"registeredAgain": true}, e.owner()))
	if now := e.scalar(`SELECT join_date FROM members_mirror WHERE person_id='m-priya'`); now != joined {
		t.Fatalf("joined %v, want the same date %v", now, joined)
	}
	e.wantLinked("undone", "user-ava", "m-priya registered_again")
	syncMembers(t, e)
	e.wantLinked("synced", "user-ava", "m-priya registered_again")
}

// D1 can run a delete it never answered after the Undo, so the officer undoes a second time. What
// they find by then decides about the link again, and is what the audit log says was kept.
func TestASecondUndoLooksAtWhatIsThereNow(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		what, link string
		newer      bool
	}{
		{"the record itself", "m-priya", false},
		{"somebody registered since, with the same join date", "m-priya registered_again", true},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			d1 := withD1(t, e)
			p := proxyD1(t, e, d1)
			e.linkOfficer("user-ava", "m-priya")
			joined := e.scalar(`SELECT join_date FROM members_mirror WHERE person_id='m-priya'`)
			undo := func(what string, accept bool, status int) {
				t.Helper()
				expectStatus(t, what, e.post("/api/members/m-priya/restore", map[string]any{"registeredAgain": accept}, e.owner()), status)
			}
			gone := func() {
				d1.exec(`DELETE FROM Membership_submissions WHERE person_id='m-priya'`)
				d1.exec(`DELETE FROM People WHERE person_id='m-priya'`)
			}
			p.loseDelete()
			expectStatus(t, "unheard", e.post("/api/members/m-priya/remove", map[string]any{}, e.owner()), 502)
			p.on(nil)
			undo("first Undo", false, 200)
			e.wantLinked("first Undo", "user-ava", "m-priya")
			if e.scalar(`SELECT count(*) FROM member_status WHERE person_id='m-priya' AND state='restored'`) != int64(1) {
				t.Fatal("setup: the first Undo is settled")
			}
			gone()
			syncMembers(t, e)
			e.wantLinked("deleted late", "user-ava", "m-priya removed")
			if c.newer {
				d1.exec(strings.Replace(priyaElsewhere, "2026-11-01", fmt.Sprint(joined), 1))
				d1.exec(`INSERT INTO Membership_submissions VALUES('s1','m-priya','{"q":"another answer"}','2026-01-02')`)
				undo("without accepting it", false, 409)
			}
			undo("second Undo", true, 200)
			e.wantLinked("second Undo", "user-ava", c.link)
			if kept := e.scalar(`SELECT after_json->>'$.keptNewer' FROM audit_log WHERE action='member.restored' ORDER BY rowid DESC LIMIT 1`); (kept == int64(1)) != c.newer {
				t.Errorf("the audit log says keptNewer=%v, want %v", kept, c.newer)
			}
			syncMembers(t, e)
			e.wantLinked("synced", "user-ava", c.link)
		})
	}
}

// The newer registration is gone again when the officer accepts it: the saved one is back, and so is
// its link.
func TestAnUndoThatFindsNoNewerRegistrationRestoresTheLink(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	e.linkOfficer("user-ava", "m-priya")
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, e.owner()))
	d1.exec(priyaElsewhere)
	expectStatus(t, "without accepting it", e.post("/api/members/m-priya/restore", map[string]any{}, e.owner()), 409)
	d1.exec(`DELETE FROM People WHERE person_id='m-priya'`)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{"registeredAgain": true}, e.owner()))
	e.wantLinked("undone", "user-ava", "m-priya")
	syncMembers(t, e)
	e.wantLinked("synced", "user-ava", "m-priya")
}

// The number in the dialogs is what the profile gains: neither has drafts or events without a date.
func TestHostedEventsAreThoseTheProfileLists(t *testing.T) {
	t.Parallel()
	e, who := matchEnv(t, plainLink)
	e.linkOfficer("u-1", "m-1")
	for what, c := range map[string]struct {
		change string
		want   int
	}{"dated": {"status='published'", 1}, "a draft": {"status='draft'", 0}, "without a date": {"status='published',starts_at=NULL,ends_at=NULL,tentative_from='2026-01-05',tentative_to='2026-01-06'", 0}} {
		e.exec(`UPDATE events SET starts_at='2026-01-05T18:00:00Z'`)
		e.exec(`UPDATE events SET ` + c.change)
		n := e.mustOK(e.get(linksPath+"/current?userId=u-1", who)).num("hostedEvents")
		if listed := len(e.mustOK(e.get("/api/people/m-1", who)).list("events")); int(n) != c.want || listed != c.want {
			t.Errorf("%s: counts %v, the profile lists %d, want %d", what, n, listed, c.want)
		}
	}
}

// Whatever state a link is in, whoever may end it finds its revision, and ends it.
func TestEveryLinkCanBeEnded(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ what, change, paused, member string }{
		{"it counts, after a reload", ``, "", "m-1"},
		{"the account is off", `UPDATE users SET active=0 WHERE id='u-1'`, "", "m-1"},
		{"the email is another member's", `UPDATE users SET school_email='second@uw.example' WHERE id='u-1'`, "emails", "m-1"},
		{"the emails are on two members", `UPDATE users SET school_email='second@uw.example',personal_email='first@uw.example' WHERE id='u-1'`, "emails", "m-1"},
		{"the member is gone", `DELETE FROM members_mirror WHERE person_id='m-1'`, "removed", ""},
		{"registered again", `UPDATE members_mirror SET join_date='2026-02-02',record_json=json_set(record_json,'$.join_date','2026-02-02') WHERE person_id='m-1'`, "registered_again", "m-1"},
		{"the member came back", `UPDATE officer_links SET paused='returned',paused_at=1`, "returned", "m-1"},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			e, who := matchEnv(t, plainLink)
			e.linkOfficer("u-1", "m-1")
			if c.change != "" {
				if err := e.db.Write(context.Background(), func(q *store.Queries) error { return q.Exec(context.Background(), c.change) }); err != nil {
					t.Fatal(err)
				}
			}
			r := e.mustOK(e.get(linksPath+"/current?userId=u-1", who))
			if r.str("link", "paused") != c.paused || r.str("link", "memberId") != "m-1" || r.str("member", "id") != c.member || r.num("hostedEvents") != 1 {
				t.Errorf("current: %s", r.Raw)
			}
			e.mustOK(e.post(unlinkPath, map[string]any{"userId": "u-1", "revision": r.str("link", "revision")}, who))
			if r := e.mustOK(e.get(linksPath+"/current?userId=u-1", who)); r.at("link") != nil || r.at("member") != nil {
				t.Errorf("after Unlink: %s", r.Raw)
			}
		})
	}
	t.Run("who may read it", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		refused(t, "without Edit officers", e.get(linksPath+"/current?userId=user-priya", e.plainOfficer()), "edit_officers")
		wantRefusal(t, "an owner's", e.get(linksPath+"/current?userId=user-leadership", e.director()), 403, "only an owner")
		expectStatus(t, "nobody's", e.get(linksPath+"/current?userId=nope", e.owner()), 404)
		expectStatus(t, "signed out", e.get(linksPath+"/current?userId=user-priya", anon), 401)
	})
}

// Two officers look at the same two. One links them and thinks better of it: the other's answer is
// from before that.
func TestAConfirmationFromBeforeALinkIsRefused(t *testing.T) {
	t.Parallel()
	e, who := matchEnv(t, plainLink)
	mine, theirs := e.mustOK(e.linkPreview("u-1", "m-1", who)), e.mustOK(e.linkPreview("u-1", "m-1", who))
	revision := e.mustOK(e.post(linksPath, linkBody("u-1", "m-1", mine), who)).str("revision")
	e.mustOK(e.post(unlinkPath, map[string]any{"userId": "u-1", "revision": revision}, who))
	wantRefusal(t, "an old confirmation", e.post(linksPath, linkBody("u-1", "m-1", theirs), who), 409, "changed since")
	e.wantLinked("refused", "u-1", "none")
	e.mustOK(e.post(linksPath, linkBody("u-1", "m-1", e.mustOK(e.linkPreview("u-1", "m-1", who))), who))
}

// While a merge of the linked member isn't settled, their link stays as it is.
func TestAnUnsettledMergeKeepsTheLink(t *testing.T) {
	t.Parallel()
	const merge = `INSERT INTO member_merges(id,kept_id,extra_id,state,started_at,undo_until,plan_json,local_json) VALUES('mg','m-1','m-9','merging',1,2,'{}','{}')`
	e, who := matchEnv(t, plainLink)
	revision := e.mustOK(e.post(linksPath, linkBody("u-1", "m-1", e.mustOK(e.linkPreview("u-1", "m-1", who))), who)).str("revision")
	e.exec(merge)
	wantRefusal(t, "unlink", e.post(unlinkPath, map[string]any{"userId": "u-1", "revision": revision}, who), 409, "merge")
	e.exec(`DELETE FROM member_merges`)
	e.exec(`UPDATE officer_links SET paused='returned',paused_at=1`)
	seen := e.mustOK(e.linkPreview("u-1", "m-2", who))
	e.exec(merge)
	wantRefusal(t, "link to another", e.post(linksPath, linkBody("u-1", "m-2", seen), who), 409, "merge")
	wantRefusal(t, "preview", e.linkPreview("u-1", "m-2", who), 409, "merge")
	e.wantLinked("refused", "u-1", "m-1 returned")
}

// What each pause makes of the officer, and what the preview says about either member then. The
// link is to m-1; the officer's address is nobody's, m-1's or m-2's.
func TestWhatAPausedLinkLeaves(t *testing.T) {
	t.Parallel()
	const own, oneLine, others, look = "", "one line already", "email of another member", "needs a look"
	for _, c := range []struct {
		paused, address string
		directory       string // whose line the officer is on
		first, second   string // the refusal for m-1 and for m-2; "" when they can be linked
	}{
		{"emails", "x@uw.example", "own", own, own},
		{"emails", "first@uw.example", "m-1", oneLine, others},
		{"emails", "second@uw.example", "own", others, look},
		{"returned", "x@uw.example", "own", own, own},
		{"returned", "first@uw.example", "m-1", oneLine, others},
		{"returned", "second@uw.example", "m-2", others, oneLine},
		{"registered_again", "x@uw.example", "own", own, own},
		{"registered_again", "second@uw.example", "m-2", others, oneLine},
	} {
		t.Run(c.paused+" "+c.address, func(t *testing.T) {
			t.Parallel()
			e, who := matchEnv(t, plainLink)
			e.linkOfficer("u-1", "m-1")
			e.exec(`UPDATE officer_links SET paused=?,paused_at=1`, c.paused)
			e.exec(`UPDATE users SET school_email=? WHERE id='u-1'`, c.address)
			if got := e.matchAnswers(plainLink, who).directory; got != c.directory {
				t.Errorf("the officer is on %q, want %q", got, c.directory)
			}
			for member, says := range map[string]string{"m-1": c.first, "m-2": c.second} {
				if r := e.linkPreview("u-1", member, who); says == "" {
					e.mustOK(r)
				} else {
					wantRefusal(t, member, r, 409, says)
				}
			}
			e.wantLinked("looking changes nothing", "u-1", "m-1 "+c.paused)
		})
	}
}

// Expiry leaves the entries of a link in the audit log, as it does the member's other ones.
func TestExpiryLeavesTheAuditLog(t *testing.T) {
	t.Parallel()
	e, who := matchEnv(t, plainLink)
	e.mustOK(e.post(linksPath, linkBody("u-1", "m-1", e.mustOK(e.linkPreview("u-1", "m-1", who))), who))
	e.mustOK(e.post("/api/members/m-1/remove", map[string]any{}, who))
	const entries = `SELECT group_concat(action||coalesce(before_json,'')||coalesce(after_json,''), '; ') FROM (SELECT * FROM audit_log WHERE entity_type='member' AND entity_id='m-1' ORDER BY rowid)`
	before := e.scalar(entries)
	e.clock = e.clock.Add(31 * 24 * time.Hour)
	if err := e.srv.expireRemovedMembers(context.Background()); err != nil {
		t.Fatal(err)
	}
	if after := e.scalar(entries); after != before || !strings.Contains(fmt.Sprint(after), `member.officer_linked{"accountId":"u-1"}`) {
		t.Errorf("after the 30 days: %v, before: %v", after, before)
	}
}

func TestAgentsAndServicesDoNotLink(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.member("m-1", "First", "Sample", "first@uw.example")
	token := bearer(e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "link-test", "scopes": []string{"agent:jobs"}}, e.owner())).str("plaintext"))
	owner, err := e.db.Read().UserByID(context.Background(), "user-leadership")
	if err != nil {
		t.Fatal(err)
	}
	seen := e.mustOK(e.linkPreview("user-priya", "m-1", e.owner()))
	mux := http.NewServeMux()
	e.srv.routes(mux)
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{"GET", linksPath, nil},
		{"GET", linksPath + "/current?userId=user-priya", nil},
		{"GET", linksPath + "/preview?userId=user-priya&memberId=m-1", nil},
		{"POST", linksPath, linkBody("user-priya", "m-1", seen)},
		{"POST", unlinkPath, map[string]any{"userId": "user-priya", "revision": "x"}},
	} {
		expectStatus(t, "service token "+call.path, e.do(call.method, call.path, call.body, token), 401)
		raw, _ := json.Marshal(call.body)
		req := httptest.NewRequest(call.method, "http://localhost:8090"+call.path, bytes.NewReader(raw))
		req = req.WithContext(context.WithValue(req.Context(), principalKey{}, principal{user: owner, agentID: "grant-1"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), "agent") {
			t.Errorf("an agent of an owner, %s: %d %s", call.path, rec.Code, rec.Body)
		}
	}
	e.wantLinked("refused", "user-priya", "none")
}
