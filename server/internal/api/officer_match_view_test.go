package api

import (
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// foundMembers is who a directory search lists, the lines of officers first, and the total it says.
func (e *testEnv) foundMembers(query string, who actor) string {
	e.t.Helper()
	r := e.mustOK(e.get("/api/members?"+query, who))
	out := []string{}
	for i := range r.list("officerRows") {
		out = append(out, r.str("officerRows", i, "id"))
	}
	for i := range r.list("items") {
		out = append(out, r.str("items", i, "person_id"))
	}
	return fmt.Sprint(strings.Join(out, " "), " of ", r.num("total"))
}

func (e *testEnv) exportedMembers(query string, who actor) string {
	e.t.Helper()
	r := e.mustOK(e.get("/api/members/export?"+query, who))
	rows, err := csv.NewReader(strings.NewReader(string(r.Raw))).ReadAll()
	if err != nil {
		e.t.Fatal(err)
	}
	out := []string{}
	for _, row := range rows[1:] {
		out = append(out, row[0])
	}
	return strings.Join(out, " ")
}

func (e *testEnv) wantText(what, got, want string) {
	e.t.Helper()
	if got != want {
		e.t.Errorf("%s: got %q, want %q", what, got, want)
	}
}

// onlyConfirmed is an account without a profile that is m-1 by a confirmed address alone. Without a
// profile only Edit officers may see the school and personal email.
var onlyConfirmed = matchCase{accounts: []matchAccount{{school: "hidden@uw.example", personal: matchHome, legacy: "shown@old.example"}}, confirmed: map[string]string{matchHome: "m-1"}}

func (e *testEnv) plainOfficer() actor {
	e.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active) VALUES('viewer','910000000000000001','Plain Viewer','officer',0,1)`)
	return e.as("viewer")
}

// Every officer may know that a member is an officer. No answer says by which address, and none has
// an address of the account that they couldn't see before.
func TestAPlainOfficerSeesTheMatchAndNotTheAddress(t *testing.T) {
	t.Parallel()
	e, owner := matchEnv(t, onlyConfirmed)
	who := e.plainOfficer()
	answers := map[string]reply{}
	for _, path := range []string{"/api/members", "/api/members?q=officer+1", "/api/members?officer=yes", "/api/members/m-1", "/api/people/m-1", "/api/officers", "/api/officers/u-1/activity", "/api/events/ev", "/api/analytics/events"} {
		answers[path] = e.mustOK(e.get(path, who))
	}
	for path, r := range answers {
		if strings.Contains(string(r.Raw), "hidden@uw.example") {
			t.Errorf("%s has the school email", path)
		}
		// The member's own page lists the addresses confirmed for them, and did before.
		if path != "/api/people/m-1" && strings.Contains(string(r.Raw), matchHome) {
			t.Errorf("%s has the address that matched", path)
		}
	}
	list := answers["/api/members"]
	for i := range list.list("officers") {
		if list.str("officers", i, "id") == "u-1" {
			e.wantText("the member an old link leads to", list.str("officers", i, "memberId"), "m-1")
			e.wantText("the email shown", list.str("officers", i, "email"), "shown@old.example")
		}
	}
	profile := answers["/api/people/m-1"]
	e.wantText("the account on the profile", profile.str("officers", 0, "id"), "u-1")
	if got := profile.at("officers", 0).(map[string]any); len(got) != 5 || got["match"] != nil {
		t.Errorf("the account on the profile says more than the id, name, title and whether it is an owner's: %s", profile.Raw)
	}
	e.wantText("by the shown email", e.foundMembers("q=shown%40old", who), "m-1 of 1")
	for _, q := range []string{"hidden%40uw", "one%40home"} {
		e.wantText("by an email they may not see, "+q, e.foundMembers("q="+q, who), " of 0")
	}
	expectStatus(t, "export", e.get("/api/members/export", who), 403)
	// Officers shows Edit officers the school and personal email of an account without a profile.
	for _, q := range []string{"hidden%40uw", "one%40home", "shown%40old"} {
		e.wantText("Edit officers, "+q, e.foundMembers("q="+q, owner), "m-1 of 1")
	}
	e.wantText("Edit officers, CSV", e.exportedMembers("q=hidden%40uw", owner), "m-1")
	// With a profile, those are every officer's to see, and the old sign-in email is shown nowhere.
	e.exec(`INSERT INTO officer_profiles(user_id,phone,birthday) VALUES('u-1','+1 206 555 0100','01-02')`)
	check := func(what, line string) {
		for _, viewer := range []actor{who, owner} {
			e.wantText(what+", school", e.foundMembers("q=hidden%40uw", viewer), line+" of 1")
			e.wantText(what+", personal", e.foundMembers("q=one%40home", viewer), line+" of 1")
			e.wantText(what+", old sign-in", e.foundMembers("q=shown%40old", viewer), " of 0")
		}
	}
	check("on a member's line", "m-1")
	e.exec(`DELETE FROM member_emails`)
	check("on a line of their own", "u-1")
	e.exec(`DELETE FROM officer_profiles WHERE user_id='u-1'`)
	e.wantText("own line, no profile, shown", e.foundMembers("q=shown%40old", who), "u-1 of 1")
	e.wantText("own line, no profile, hidden", e.foundMembers("q=hidden%40uw", who), " of 0")
}

// An officer on a member's line is found by the officer's name and email too, on every page and in the CSV.
func TestAnOfficerOnAMembersLineIsFound(t *testing.T) {
	t.Parallel()
	e, who := matchEnv(t, onlyConfirmed)
	e.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active) VALUES('own','910000000000000002','Officer 1b','officer',0,1)`)
	for _, viewer := range []actor{who, e.plainOfficer()} {
		e.wantText("name", e.foundMembers("q=OFFICER+1", viewer), "own m-1 of 2")
		e.wantText("page one", e.foundMembers("q=officer+1&limit=1", viewer), "own of 2")
		e.wantText("page two", e.foundMembers("q=officer+1&limit=1&offset=1", viewer), "m-1 of 2")
		e.wantText("email", e.foundMembers("q=shown%40old.example", viewer), "m-1 of 1")
		e.wantText("the member's own name", e.foundMembers("q=first+sample", viewer), "m-1 of 1")
		e.wantText("with another filter", e.foundMembers("q=officer+1&officer=no", viewer), " of 0")
		e.wantText("nobody", e.foundMembers("q=officer+9", viewer), " of 0")
	}
	e.wantText("CSV by name", e.exportedMembers("q=officer+1", who), "m-1")
	e.wantText("CSV by email", e.exportedMembers("q=shown%40old.example", who), "m-1")
	e.wantText("CSV, nobody", e.exportedMembers("q=officer+9", who), "")
}

// Which rows the Officer filter lists, counts and exports.
func TestTheOfficerFilterFollowsTheMatch(t *testing.T) {
	t.Parallel()
	conflict := matchCase{one: [3]string{matchSchool}, two: [3]string{"", "", matchHome}, accounts: []matchAccount{{school: matchSchool, personal: matchHome}}}
	for _, c := range []struct {
		what                   string
		of                     matchCase
		was                    string // the member record says they were an officer
		yes, no, csvYes, csvNo string
	}{
		// m-plain and m-priya are the stand-in's own.
		{"a confirmed address", onlyConfirmed, "", "m-1 of 1", "m-2 m-plain m-priya of 3", "m-1", "m-2 m-plain m-priya"},
		{"two members", conflict, "", "u-1 of 1", "m-1 m-2 m-plain m-priya of 4", "", "m-1 m-2 m-plain m-priya"},
		{"two members, one an officer on record", conflict, "m-1", "u-1 m-1 of 2", "m-2 m-plain m-priya of 3", "m-1", "m-2 m-plain m-priya"},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			e, who := matchEnv(t, c.of)
			e.exec(`UPDATE users SET active=0 WHERE id NOT LIKE 'u-%' AND NOT is_owner`)
			e.exec(`UPDATE members_mirror SET has_been_officer=1 WHERE person_id=?`, c.was)
			owner := fmt.Sprint(e.scalar(`SELECT id FROM users WHERE is_owner`)) + " "
			// The owner has a line of their own here; leave it out, and out of the total.
			list := func(q string) string {
				got := e.foundMembers(q, who)
				if rest, ok := strings.CutPrefix(got, owner); ok {
					i := strings.LastIndex(rest, "of ")
					n, err := strconv.Atoi(rest[i+3:])
					if err != nil {
						t.Fatal(err)
					}
					return fmt.Sprint(rest[:i+3], n-1)
				}
				return got
			}
			e.wantText("yes", list("officer=yes"), c.yes)
			e.wantText("no", list("officer=no"), c.no)
			e.wantText("CSV yes", e.exportedMembers("officer=yes", who), c.csvYes)
			e.wantText("CSV no", e.exportedMembers("officer=no", who), c.csvNo)
		})
	}
}

// analyticsHosts are the names and links of the event's hosts.
func (e *testEnv) analyticsHosts(who actor) string {
	r, out := e.mustOK(e.get("/api/analytics/events", who)), []string{}
	for i := range r.list("events", 0, "hosts") {
		out = append(out, r.str("events", 0, "hosts", i, "name")+":"+r.str("events", 0, "hosts", i, "id"))
	}
	return strings.Join(out, " ")
}

// A former officer who hosts through Luma isn't named either, however their old address was typed.
func TestAFormerLumaHostStaysUnnamed(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{matchOld, "\u00a0ONE@old.example\u00a0"} {
		e, who := matchEnv(t, matchCase{attendee: matchOld, accounts: []matchAccount{{legacy: raw, off: true}}})
		e.exec(`INSERT INTO event_luma_hosts(event_id,host_id,email) VALUES('ev','lh',?)`, matchOld)
		e.wantText(raw, e.analyticsHosts(who), "A former officer:")
	}
}

// An account that is off keeps its name on past events while any of its emails is a member's, also
// when they are two members' and nobody gets the credit.
func TestAnAmbiguousPastHostKeepsTheirName(t *testing.T) {
	t.Parallel()
	const third = "guest@old.example"
	e, who := matchEnv(t, matchCase{one: [3]string{matchSchool}, two: [3]string{"", "", matchHome}, attendee: third,
		accounts: []matchAccount{{school: matchSchool, personal: matchHome, legacy: third, off: true}}})
	e.exec(`UPDATE users SET title='Robot lead', avatar_url='https://cdn.example/one.png' WHERE id='u-1'`)
	e.exec(`INSERT INTO subteams(id,name) VALUES('team-x','Robots')`)
	e.exec(`INSERT INTO officer_profiles(user_id,phone,birthday) VALUES('u-1','+1 206 555 0100','01-02')`)
	e.exec(`INSERT INTO officer_subteams(user_id,subteam_id) VALUES('u-1','team-x')`)
	e.exec(`UPDATE events SET host_user_id='u-1' WHERE id='ev'`)
	event := func() string {
		r := e.mustOK(e.get("/api/events/ev", who))
		return strings.Join([]string{r.str("event", "host", "name"), r.str("event", "host", "avatarUrl"), r.str("event", "hostProfiles", 0, "name"), r.str("event", "hostProfiles", 0, "title"), r.str("event", "hostProfiles", 0, "teams", 0)}, "|")
	}
	const named = "Officer 1|https://cdn.example/one.png|Officer 1|Robot lead|Robots"
	e.wantText("event", event(), named)
	e.wantText("Analytics", e.analyticsHosts(who), "Officer 1:")
	e.exec(`INSERT INTO event_luma_hosts(event_id,host_id,email) VALUES('ev','lh',?)`, third)
	e.wantText("event, with a Luma host", event(), named)
	e.wantText("Analytics, with a Luma host", e.analyticsHosts(who), "Officer 1: Guest One:a-1")
	// Once neither is a member, the protection of removed members applies as before.
	e.mustOK(e.post("/api/members/m-1/remove", map[string]any{}, who))
	e.wantText("one removed", event(), named)
	e.mustOK(e.post("/api/members/m-2/remove", map[string]any{}, who))
	e.wantText("both removed", event(), "A former officer||A former officer||")
	e.wantText("Analytics, both removed", e.analyticsHosts(who), "A former officer:")
}
