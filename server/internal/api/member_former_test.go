package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/auth"
)

const plainMark = "/api/members/m-plain/former-officer"

// wantMark compares D1 and the directory.
func wantMark(t *testing.T, e *testEnv, d1 *fakeD1, what string, inD1, here int) {
	t.Helper()
	if got := d1.count(`SELECT has_been_cseed_officer FROM People WHERE person_id='m-plain'`); got != inD1 {
		t.Errorf("%s: D1 has %d, want %d", what, got, inD1)
	}
	if got := e.scalar(`SELECT has_been_officer FROM members_mirror WHERE person_id='m-plain'`); got != int64(here) {
		t.Errorf("%s: the directory has %v, want %d", what, got, here)
	}
}

func TestMarkMemberFormer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	director := e.director()
	expectStatus(t, "officer", e.do("PUT", plainMark, nil, e.officer()), 403)
	expectStatus(t, "nobody", e.do("PUT", "/api/members/nope/former-officer", nil, director), 404)
	expectStatus(t, "clear what isn't marked", e.do("DELETE", plainMark, nil, director), 409)
	users := e.scalar(`SELECT group_concat(id||active||is_owner) FROM users`)
	r := e.mustOK(e.do("PUT", plainMark, nil, director))
	if r.num("member", "has_been_cseed_officer") != 1 || strings.Contains(string(r.Raw), "private") {
		t.Errorf("answer %s", r.Raw)
	}
	wantMark(t, e, d1, "marked", 1, 1)
	expectStatus(t, "again", e.do("PUT", plainMark, nil, director), 409)
	if d1.count(`SELECT count(*) FROM People WHERE person_id='m-plain' AND site_only IS NULL AND first_name='Plain'`) != 1 || d1.count(`SELECT has_been_cseed_officer FROM People WHERE person_id='m-priya'`) != 0 {
		t.Error("something else changed in D1")
	}
	syncMembers(t, e)
	wantMark(t, e, d1, "after a sync", 1, 1)
	e.mustOK(e.do("DELETE", plainMark, nil, director))
	wantMark(t, e, d1, "cleared", 0, 0)
	if e.scalar(`SELECT group_concat(id||active||is_owner) FROM users`) != users {
		t.Error("a mark changed an account")
	}
	if got := e.scalar(`SELECT group_concat(action,' ') FROM (SELECT action FROM audit_log WHERE entity_type='member' AND entity_id='m-plain' ORDER BY rowid)`); got != "member.update_requested member.former_marked member.update_requested member.former_cleared" {
		t.Errorf("audit: %v", got)
	}
}

// What D1 has wins: the directory never shows a mark that D1 doesn't have.
func TestMarkMemberFormerKeepsWhatD1Has(t *testing.T) {
	t.Parallel()
	const update = "UPDATE People"
	refuse := func(w http.ResponseWriter, _ func()) bool {
		w.WriteHeader(400)
		_, _ = fmt.Fprint(w, `{"success":false,"result":null,"errors":[{"code":7500,"message":"read-only"}]}`)
		return true
	}
	drop := func(http.ResponseWriter, func()) bool { panic(http.ErrAbortHandler) }
	for name, c := range map[string]struct {
		first     string // in D1, after the last sync
		on        string
		then      func(w http.ResponseWriter, pass func()) bool
		status    int
		says      string
		d1, local int
		audit     string
	}{
		"refused":              {on: update, then: refuse, status: 502, says: "read-only", audit: "member.update_failed"},
		"never arrives":        {on: update, then: drop, status: 502, says: "did not confirm", audit: "member.update_unconfirmed"},
		"arrives, answer lost": {on: update, then: func(_ http.ResponseWriter, pass func()) bool { pass(); panic(http.ErrAbortHandler) }, status: 200, d1: 1, local: 1, audit: "member.former_marked"},
		"can't be read back":   {on: "SELECT * FROM People WHERE person_id=? AND", then: refuse, status: 502, says: "did not confirm", d1: 1, audit: "member.update_unconfirmed"},
		"marked there already": {first: `UPDATE People SET has_been_cseed_officer=1 WHERE person_id='m-plain'`, status: 200, d1: 1, local: 1, audit: "member.former_marked"},
		"D1 changes it back": {first: `CREATE TRIGGER back AFTER UPDATE ON People BEGIN UPDATE People SET has_been_cseed_officer=0, major='New' WHERE person_id=NEW.person_id; END`,
			status: 409, says: "something else", audit: "member.update_failed"},
		"registered again": {first: `UPDATE People SET join_date='2026-11-01' WHERE person_id='m-plain'`, status: 409, says: "no longer has this registration", audit: "member.update_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			d1 := withD1(t, e)
			p := proxyD1(t, e, d1)
			if c.first != "" {
				d1.exec(c.first)
			}
			p.on(func(w http.ResponseWriter, body string, pass func()) bool {
				return c.on != "" && strings.Contains(body, c.on) && c.then(w, pass)
			})
			r := e.do("PUT", plainMark, nil, e.director())
			if r.Status != c.status || !strings.Contains(string(r.Raw), c.says) {
				t.Errorf("%d %s, want %d with %q", r.Status, r.Raw, c.status, c.says)
			}
			wantMark(t, e, d1, name, c.d1, c.local)
			if got := e.scalar(`SELECT action FROM audit_log WHERE entity_id='m-plain' ORDER BY rowid DESC LIMIT 1`); got != c.audit {
				t.Errorf("audit %v, want %s", got, c.audit)
			}
			if major := e.scalar(`SELECT coalesce(json_extract(record_json,'$.major'),'') FROM members_mirror WHERE person_id='m-plain'`); name == "D1 changes it back" && major != "New" {
				t.Errorf("the directory doesn't show what D1 has: %v", major)
			}
		})
	}
}

func TestMarkMemberFormerRefusals(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	e.linkOfficer("user-priya", "m-plain")
	wantRefusal(t, "a current officer, by link", e.do("PUT", plainMark, nil, owner), 409, "current officer")
	e.mustOK(e.do("PATCH", "/api/admin/users/user-priya", map[string]any{"active": false}, owner))
	const merge = `INSERT INTO member_merges(id,kept_id,extra_id,state,started_at,undo_until,plan_json,local_json) VALUES('mg','m-plain','m-9','merging',1,2,'{}','{}')`
	e.exec(merge)
	wantRefusal(t, "a merge under way", e.do("PUT", plainMark, nil, owner), 409, "merge")
	e.exec(`DELETE FROM member_merges`)
	// The account is off, so the mark is allowed, and turns nothing on.
	e.mustOK(e.do("PUT", plainMark, nil, owner))
	if e.scalar(`SELECT active FROM users WHERE id='user-priya'`) != int64(0) {
		t.Error("a mark turned an account on")
	}
	p.loseDelete()
	expectStatus(t, "a removal nobody confirmed", e.post("/api/members/m-plain/remove", map[string]any{}, owner), 502)
	p.on(nil)
	wantRefusal(t, "removal not confirmed", e.do("DELETE", plainMark, nil, owner), 409, "Nothing was changed")
	e.mustOK(e.post("/api/members/m-plain/remove", map[string]any{"registeredAgain": true}, owner))
	wantRefusal(t, "removed", e.do("DELETE", plainMark, nil, owner), 409, "removed")
}

// lines are the former officers as "reason name accounts member".
func (e *testEnv) formerLines(who actor) string {
	e.t.Helper()
	r := e.mustOK(e.get("/api/officers", who))
	out := []string{}
	for i := range r.list("formerPeople") {
		accounts := []string{}
		for j := range r.list("formerPeople", i, "accounts") {
			accounts = append(accounts, r.str("formerPeople", i, "accounts", j))
		}
		out = append(out, strings.TrimSpace(fmt.Sprintf("%s %s [%s] %s", r.str("formerPeople", i, "reason"), r.str("formerPeople", i, "name"), strings.Join(accounts, " "), r.str("formerPeople", i, "memberId"))))
	}
	return strings.Join(out, "; ")
}

func TestFormerPeopleAreOneLineEach(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	owner := e.owner()
	want := func(what, lines string) {
		t.Helper()
		if got := e.formerLines(owner); got != lines {
			t.Errorf("%s:\n got %s\nwant %s", what, got, lines)
		}
	}
	off := func(id string, active bool) {
		t.Helper()
		e.mustOK(e.do("PATCH", "/api/admin/users/"+id, map[string]any{"active": active}, owner))
	}
	want("nobody", "")
	e.mustOK(e.do("PUT", plainMark, nil, owner))
	want("a mark", "marked Plain O'Member [] m-plain")
	e.linkOfficer("user-priya", "m-plain")
	want("their account is on", "")
	off("user-priya", false)
	want("off, and marked", "account_off Priya Shah [user-priya] m-plain")
	// A second account of the same person: one line, and none while either is on.
	e.linkOfficer("user-marcus", "m-plain")
	want("another account is on", "")
	e.mustOK(e.post("/api/officers/user-marcus/make-former", sawTeams(true, "team-operations"), owner))
	want("both off", "former Marcus Chen [user-marcus user-priya] m-plain")
	// Without the link the accounts are nobody's: each has its own line, and the mark too.
	e.exec(`DELETE FROM officer_links`)
	want("no match", "former Marcus Chen [user-marcus]; account_off Priya Shah [user-priya]; marked Plain O'Member [] m-plain")
	e.mustOK(e.post("/api/members/m-plain/remove", map[string]any{}, owner))
	want("removed", "former Marcus Chen [user-marcus]; account_off Priya Shah [user-priya]")
	e.mustOK(e.post("/api/members/m-plain/restore", map[string]any{}, owner))
	want("brought back", "former Marcus Chen [user-marcus]; account_off Priya Shah [user-priya]; marked Plain O'Member [] m-plain")
}

func TestFormerPeopleAreForEditOfficers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	e.mustOK(e.do("PUT", plainMark, nil, e.owner()))
	_, tokens := connectAgent(t, e, "user-ava", "An owner's agent")
	if text, failed := toolCall(e, tokens.str("access_token"), "list_officers", map[string]any{}); failed || !strings.Contains(text, "Priya Shah") || strings.Contains(text, "formerPeople") {
		t.Errorf("an agent gets the list: %.200s", text)
	}
	e.exec(`DELETE FROM team_permissions WHERE subteam_id='team-operations'`)
	for name, who := range map[string]actor{"an officer": e.officer(), "Deactivate accounts": grant(t, e, auth.DeactivateAccounts)} {
		if r := e.mustOK(e.get("/api/officers", who)); strings.Contains(string(r.Raw), "formerPeople") || strings.Contains(string(r.Raw), "O'Member") {
			t.Errorf("%s gets the list", name)
		}
	}
}

// An account whose addresses, or an address and the link, name two members is nobody's in the
// directory; an address that both have can leave it to one or to none. While it is on, neither of
// the two is a former officer.
func TestMarkMemberFormerWithAnAccountOfTwoMembers(t *testing.T) {
	t.Parallel()
	const unplaced = "account_off Officer 1 [u-1]; marked First Sample [] m-1; marked Second Sample [] m-2"
	for name, c := range map[string]struct {
		matchCase
		off string // the list once the account is off
	}{
		"one personal email on both": {matchCase{one: [3]string{matchSchool, "", matchHome}, two: [3]string{"second@uw.example", "", " " + strings.ToUpper(matchHome)}, accounts: []matchAccount{{personal: matchHome}}}, unplaced},
		"one's UW email, the other's personal": {matchCase{one: [3]string{matchSchool}, two: [3]string{"", "", matchSchool}, accounts: []matchAccount{{school: matchSchool}}},
			"account_off Officer 1 [u-1] m-1; marked Second Sample [] m-2"},
		"two emails, two members": {matchCase{one: [3]string{matchSchool}, two: [3]string{"", "", matchHome}, accounts: []matchAccount{{school: matchSchool, personal: matchHome}}}, unplaced},
		"an email and the link":   {matchCase{one: [3]string{matchSchool}, two: [3]string{"second@uw.example"}, accounts: []matchAccount{{school: matchSchool}}, link: "m-2"}, unplaced},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, who := matchEnv(t, c.matchCase)
			for _, id := range []string{"m-1", "m-2"} {
				wantRefusal(t, id, e.do("PUT", "/api/members/"+id+"/former-officer", nil, who), 409, "current officer")
			}
			// Marked in D1 already, as the last sync found it.
			e.exec(`UPDATE members_mirror SET has_been_officer=1 WHERE person_id IN ('m-1','m-2')`)
			if got := e.formerLines(who); got != "" {
				t.Errorf("a current officer is listed: %s", got)
			}
			e.exec(`UPDATE users SET active=0 WHERE id='u-1'`)
			if got := e.formerLines(who); got != c.off {
				t.Errorf("off: %s, want %s", got, c.off)
			}
		})
	}
}

// D1 saves the mark and its answer never comes: the read-back has time of its own.
func TestWriteFormerMarkReadsBackAfterAHang(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	p := proxyD1(t, e, d1)
	p.on(func(_ http.ResponseWriter, body string, _ func()) bool {
		if !strings.Contains(body, "UPDATE People") {
			return false
		}
		d1.later(body)
		time.Sleep(600 * time.Millisecond)
		return true
	})
	seen, err := e.db.Read().Member(context.Background(), "m-plain")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	after, err := writeFormerMark(ctx, e.srv.cfg.Cloudflare.Client, seen, 1)
	if err != nil || after == nil || after.HasBeenOfficer != 1 {
		t.Errorf("after a write that hung: %v, %v", after, err)
	}
}

func TestFormerPeopleHaveAnAddressAndPreferredName(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d1 := withD1(t, e)
	d1.exec(`UPDATE People SET uw_email=NULL,personal_email='plain@home.example',preferred_name='Plainy' WHERE person_id='m-plain'`)
	syncMembers(t, e)
	e.mustOK(e.do("PUT", plainMark, nil, e.owner()))
	r := e.mustOK(e.get("/api/officers", e.owner()))
	if r.str("formerPeople", 0, "email") != "plain@home.example" || r.str("formerPeople", 0, "preferredName") != "Plainy" {
		t.Errorf("%v", r.at("formerPeople"))
	}
}
