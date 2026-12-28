package api

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"officerdashboard/internal/store"
)

// discordOf reads the Discord accounts on a person's page: "none" when it has no such line.
func discordOf(r reply) string {
	if r.at("discord") == nil {
		return "none"
	}
	out := []string{}
	for i := range r.list("discord") {
		out = append(out, r.str("discord", i, "username")+"/"+r.str("discord", i, "id"))
	}
	return strings.Join(out, " ")
}

// linkedDiscordEnv has two members: Priya with an account, whose name is a spreadsheet formula, and Plain without.
func linkedDiscordEnv(t *testing.T) (*testEnv, *fakeD1) {
	t.Helper()
	e := newEnv(t)
	d1 := newFakeD1(t)
	d1.exec(`CREATE TABLE Member_discord(discord_id TEXT PRIMARY KEY NOT NULL, person_id TEXT NOT NULL REFERENCES People(person_id), username TEXT NOT NULL)`)
	d1.exec(`INSERT INTO Member_discord VALUES(?,?,?)`, keptAccount, "m-priya", "=zebra()")
	return e, connectD1(t, e, d1)
}

// The account leaves the dashboard on the person's page, to a search that finds its member, in the CSV,
// and in the three agent tools for those. Nothing else that carries a member says it.
func TestDiscordAccountWaysOut(t *testing.T) {
	t.Parallel()
	e, _ := linkedDiscordEnv(t)
	owner, officer := e.owner(), e.officer()
	if r := e.mustOK(e.get("/api/people/m-priya", officer)); discordOf(r) != "=zebra()/"+keptAccount {
		t.Errorf("the page: %s", r.Raw)
	}
	if r := e.mustOK(e.get("/api/people/m-plain", officer)); r.at("discord") == nil || discordOf(r) != "" {
		t.Errorf("the page of a member who isn't linked: %s", r.Raw)
	}
	expectStatus(t, "the page, signed out", e.get("/api/people/m-priya", anon), 401)

	found := e.mustOK(e.get("/api/members?rows=members&q=ZEBRA", officer))
	if listed(found) != "m-priya" {
		t.Errorf("the search found %q", listed(found))
	}
	expectStatus(t, "the CSV for an officer", e.get("/api/members/export", officer), 403)
	file := e.get("/api/members/export", owner)
	expectStatus(t, "the CSV", file, 200)
	rows, err := csv.NewReader(strings.NewReader(string(file.Raw))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, row := range rows {
		got[row[0]] = strings.Join(row[len(row)-2:], "|")
	}
	if got["Person ID"] != "Discord username|Discord ID" || got["m-priya"] != "'=zebra()|'"+keptAccount || got["m-plain"] != "|" {
		t.Errorf("the CSV has %q", got)
	}

	for what, body := range map[string]string{
		"the list":            string(found.Raw),
		"the member's detail": string(e.mustOK(e.get("/api/members/m-priya", owner)).Raw),
		"the global search":   string(e.mustOK(e.get("/api/search?q=zebra", owner)).Raw),
		"the audit log":       fmt.Sprint(e.scalar(`SELECT group_concat(coalesce(before_json,'')||coalesce(after_json,'')) FROM audit_log`)),
	} {
		if strings.Contains(body, "zebra") || strings.Contains(body, keptAccount) {
			t.Errorf("%s has the account: %s", what, body)
		}
	}
}

func TestDiscordAccountForAgents(t *testing.T) {
	t.Parallel()
	e, _ := linkedDiscordEnv(t)
	_, tokens := connectAgent(t, e, "user-leadership", "Member agent")
	for tool, c := range map[string]struct {
		args map[string]any
		has  bool
	}{
		"get_person":         {map[string]any{"id": "m-priya"}, true},
		"export_members_csv": {map[string]any{}, true},
		"get_member":         {map[string]any{"id": "m-priya"}, false},
		"list_members":       {map[string]any{"q": "zebra"}, false},
		"search":             {map[string]any{"q": "zebra"}, false},
	} {
		if said, failed := toolCall(e, tokens.str("access_token"), tool, c.args); failed || strings.Contains(said, keptAccount) != c.has {
			t.Errorf("%s: %s", tool, said)
		}
	}
}

// Without a complete list the last copy stays, and the members are copied all the same.
func TestDiscordCopyOutlivesABadRead(t *testing.T) {
	t.Parallel()
	const have = "=zebra()/" + keptAccount
	for name, c := range map[string]struct {
		do   func(d1 *fakeD1)
		want string
	}{
		"no table":       {func(d1 *fakeD1) { d1.exec(`DROP TABLE Member_discord`) }, have},
		"D1 refuses":     {func(d1 *fakeD1) { d1.refuse, d1.reason = "FROM Member_discord", "D1 is overloaded" }, have},
		"a lost answer":  {func(d1 *fakeD1) { d1.lose = "FROM Member_discord" }, have},
		"another column": {func(d1 *fakeD1) { d1.exec(`ALTER TABLE Member_discord RENAME COLUMN username TO name`) }, have},
		// The second page is lost: the first one alone would take everybody after it off.
		"half of it": {func(d1 *fakeD1) {
			d1.exec(`DELETE FROM Member_discord`)
			d1.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<250) INSERT INTO Member_discord SELECT printf('1%017d',i+1000),'m-plain','x' FROM n`)
			d1.exec(`INSERT INTO Member_discord VALUES('200000000000000001','m-plain','x')`)
			d1.exec(`ALTER TABLE Member_discord RENAME TO Whole`)
			d1.exec(`CREATE VIEW Member_discord AS SELECT discord_id, person_id, CASE WHEN discord_id<'2' THEN username ELSE abs(-9223372036854775808) END AS username FROM Whole`)
		}, have},
		"nobody is linked any more": {func(d1 *fakeD1) { d1.exec(`DELETE FROM Member_discord`) }, ""},
		"a new name":                {func(d1 *fakeD1) { d1.exec(`UPDATE Member_discord SET username='new'`) }, "new/" + keptAccount},
		"rows of unknown members": {func(d1 *fakeD1) {
			d1.exec(`PRAGMA foreign_keys=OFF`)
			d1.exec(`INSERT INTO Member_discord VALUES('100000000000000067','m-nobody','ghost')`)
		}, have},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, d1 := linkedDiscordEnv(t)
			d1.exec(`UPDATE People SET major='Copied' WHERE person_id='m-priya'`)
			c.do(d1)
			syncMembers(t, e)
			r := e.mustOK(e.get("/api/people/m-priya", e.officer()))
			if discordOf(r) != c.want || r.str("member", "major") != "Copied" {
				t.Errorf("want %q: %s", c.want, r.Raw)
			}
			if n := e.scalar(`SELECT count(*) FROM member_discord WHERE person_id<>'m-priya'`); n != int64(0) {
				t.Errorf("%v rows of others", n)
			}
		})
	}
}

// The page is right at once, without a sync.
func TestDiscordLineFollowsRemoveAndUndo(t *testing.T) {
	t.Parallel()
	e, _ := linkedDiscordEnv(t)
	owner := e.owner()
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	if r := e.mustOK(e.get("/api/people/m-priya", owner)); discordOf(r) != "none" || strings.Contains(string(r.Raw), keptAccount) {
		t.Errorf("removed: %s", r.Raw)
	}
	if n := e.scalar(`SELECT count(*) FROM member_discord`); n != int64(0) {
		t.Errorf("%v rows after Remove", n)
	}
	syncMembers(t, e)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if r := e.mustOK(e.get("/api/people/m-priya", owner)); discordOf(r) != "=zebra()/"+keptAccount {
		t.Errorf("put back: %s", r.Raw)
	}
}

func TestDiscordLineFollowsAMergeAndItsUndo(t *testing.T) {
	t.Parallel()
	const kept, extra = "rowan/" + keptAccount, "rowan.alt/" + extraAccount
	setUp := func(t *testing.T) (*mergeLab, func(when, want string)) {
		t.Parallel()
		l := discordLab(t, keptID, extraID)
		syncMembers(t, l.testEnv)
		page := func(when, want string) {
			t.Helper()
			if got := discordOf(l.mustOK(l.get("/api/people/"+keptID, l.owner()))); got != want {
				t.Errorf("%s: %q, want %q", when, got, want)
			}
		}
		page("before", kept)
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		page("merged", kept+" "+extra)
		syncMembers(t, l.testEnv)
		page("merged and synced", kept+" "+extra)
		return l, page
	}
	undone := func(t *testing.T, l *mergeLab, page func(when, want string)) {
		t.Helper()
		if err := l.undo(); err != nil {
			t.Fatal(err)
		}
		page("undone", kept)
		if got := discordOf(l.mustOK(l.get("/api/people/"+extraID, l.owner()))); got != extra {
			t.Errorf("undone, the other one has %q", got)
		}
	}
	t.Run("nothing came since", func(t *testing.T) {
		l, page := setUp(t)
		undone(t, l, page)
	})
	for _, name := range []string{"rowan", "rowan.new"} {
		t.Run("the bot sent the kept account as "+name, func(t *testing.T) {
			l, _ := setUp(t)
			l.d1.botSends(keptID, keptAccount, name)
			if err := l.undo(); err != nil {
				t.Fatal(err)
			}
			if l.d1.count(`SELECT count(*) FROM Member_discord WHERE discord_id=? AND person_id=?`, extraAccount, extraID) != 1 || l.d1.count(`SELECT count(*) FROM Member_discord WHERE person_id=? AND username=?`, keptID, name) != 1 {
				t.Errorf("undone, D1 has\n%s", l.d1.dump())
			}
		})
	}
	for name, sent := range map[string][2]string{
		"they verified with a new account, which replaced both": {"100000000000000065", "rowan.third"},
		"the bot sent the other one under a new name":           {extraAccount, "rowan.new"},
	} {
		t.Run(name, func(t *testing.T) {
			l, _ := setUp(t)
			l.d1.botSends(keptID, sent[0], sent[1])
			before := l.d1.dump()
			r := l.get(mergePath+"/undo", l.owner())
			wantRefusal(t, name, r, 409, "The Discord account that came with the other record")
			for _, private := range []string{extraAccount, "rowan.alt"} {
				if strings.Contains(string(r.Raw), private) {
					t.Errorf("the refusal has the account: %s", r.Raw)
				}
			}
			if err := l.undo(); err == nil || l.d1.dump() != before || l.state() != store.MergeMerged {
				t.Fatalf("%v; D1 has\n%s", err, l.d1.dump())
			}
		})
	}
}

// botSends is one link of POST /internal/discord-bot/links with the site's own statements
// (backend/src/discord-bot.js, saveLinks): only an account that is new to the member replaces theirs.
func (f *fakeD1) botSends(member, discord, name string) {
	f.t.Helper()
	raw, err := json.Marshal([]map[string]string{{"memberId": member, "discordId": discord, "username": name}})
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec(`DELETE FROM Member_discord WHERE EXISTS (
         SELECT 1 FROM json_each(?) AS link
         WHERE link.value ->> 'memberId' = Member_discord.person_id
           AND NOT EXISTS (
             SELECT 1 FROM Member_discord AS kept
             WHERE kept.discord_id = link.value ->> 'discordId'
               AND kept.person_id = link.value ->> 'memberId'
           )
       )`, string(raw))
	f.exec(`INSERT INTO Member_discord (discord_id, person_id, username)
       SELECT link.value ->> 'discordId', People.person_id, link.value ->> 'username'
       FROM json_each(?) AS link JOIN People ON People.person_id = link.value ->> 'memberId'
       WHERE true
       ON CONFLICT(discord_id) DO UPDATE
       SET person_id = excluded.person_id, username = excluded.username
       WHERE person_id != excluded.person_id OR username != excluded.username`, string(raw))
}
