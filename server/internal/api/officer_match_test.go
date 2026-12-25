package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/store"
)

// Which member an officer is. Every place that answers it is asked about the same accounts, so
// that none of them drifts from the rest.

type matchAccount struct {
	school, personal, legacy string
	off                      bool
}

type matchCase struct {
	what string
	// one and two are the records of m-1 and m-2: a UW, a CS and a personal email.
	one, two  [3]string
	accounts  []matchAccount
	confirmed map[string]string // address → member
	attendee  string            // the address of a-1
	link      string            // the member u-1 is linked to
	removed   bool              // m-1 is removed before anybody asks
	both      bool              // and m-2 too
	onAgain   bool              // and the accounts are turned on again
	want      matchAnswers
}

// matchAnswers is what each place says. The first account is asked about, unless both are.
type matchAnswers struct {
	directory string // whose line each account is on; "own" is a line of its own, "-" none
	hosted    string // person_events: who hosted what the accounts hosted
	analytics string // the hosts on the Analytics page
	leftOut   string // who "Leave out officers" leaves out
	profiles  string // the officer accounts on the profiles of m-1, m-2 and a-1
	history   string // which of those profiles have the hosted event
	event     string // what an event calls the first account
}

const matchHome, matchSchool, matchOld = "one@home.example", "one@uw.example", "one@old.example"

const matchOdd = "\u00a0one@home.example\u00a0" // non-breaking spaces, which SQLite doesn't trim

var matchCases = []matchCase{
	{
		what: "the school email is on the record", one: [3]string{matchSchool}, accounts: []matchAccount{{school: matchSchool}},
		want: matchAnswers{"m-1", "m-1", "m-1", "m-1", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "the personal email is on the record", one: [3]string{"", "", matchHome}, accounts: []matchAccount{{personal: matchHome}},
		want: matchAnswers{"m-1", "m-1", "m-1", "m-1", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "the old sign-in email is on the record, as the CS email", one: [3]string{"", matchOld}, accounts: []matchAccount{{school: "x@uw.example", legacy: matchOld}},
		want: matchAnswers{"m-1", "m-1", "m-1", "m-1", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "only a confirmed address", accounts: []matchAccount{{school: "x@uw.example", personal: matchHome}}, confirmed: map[string]string{matchHome: "m-1"},
		want: matchAnswers{"m-1", "m-1", "m-1", "m-1", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "two emails, two members", one: [3]string{matchSchool}, two: [3]string{"", "", matchHome}, accounts: []matchAccount{{school: matchSchool, personal: matchHome}},
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "none", "nobody", "named"},
	},
	{
		what: "an email of one member, a confirmed address of another", one: [3]string{matchSchool}, accounts: []matchAccount{{school: matchSchool, personal: matchHome}}, confirmed: map[string]string{matchHome: "m-2"},
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "none", "nobody", "named"},
	},
	{
		what: "one email on two records", one: [3]string{"", "", matchSchool}, two: [3]string{"", "", matchSchool}, accounts: []matchAccount{{school: matchSchool}},
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "none", "nobody", "named"},
	},
	{
		what: "one email on two records, confirmed for one", one: [3]string{"", "", matchSchool}, two: [3]string{"", "", matchSchool}, accounts: []matchAccount{{school: matchSchool}}, confirmed: map[string]string{matchSchool: "m-1"},
		want: matchAnswers{"m-1", "m-1", "m-1", "m-1", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "a stronger record has the email", one: [3]string{"", "", matchSchool}, two: [3]string{matchSchool}, accounts: []matchAccount{{school: matchSchool}},
		want: matchAnswers{"m-2", "m-2", "m-2", "m-2", "m-2:u-1", "m-2", "named"},
	},
	{
		what: "two accounts, one member", one: [3]string{matchSchool, "", matchHome}, accounts: []matchAccount{{school: matchSchool}, {personal: matchHome}},
		want: matchAnswers{"m-1 m-1", "m-1", "m-1", "m-1", "m-1:u-1 m-1:u-2", "m-1", "named"},
	},
	{
		what: "a member and an attendee", one: [3]string{matchSchool}, accounts: []matchAccount{{school: matchSchool, personal: matchHome}}, attendee: matchHome,
		want: matchAnswers{"m-1", "m-1", "m-1", "a-1 m-1", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "two members and an attendee", one: [3]string{matchSchool}, two: [3]string{matchOld}, accounts: []matchAccount{{school: matchSchool, personal: matchHome, legacy: matchOld}}, attendee: matchHome,
		want: matchAnswers{"own", "nobody", "officer-1", "a-1", "none", "nobody", "named"},
	},
	{
		what: "only an attendee", accounts: []matchAccount{{school: "x@uw.example", personal: matchHome}}, attendee: matchHome,
		want: matchAnswers{"own", "a-1", "a-1", "a-1", "a-1:u-1", "a-1", "named"},
	},
	{
		what: "one email on two records and an attendee", one: [3]string{"", "", matchSchool}, two: [3]string{"", "", matchSchool}, accounts: []matchAccount{{school: matchSchool}}, attendee: matchSchool,
		want: matchAnswers{"own", "a-1", "a-1", "a-1", "a-1:u-1", "a-1", "named"},
	},
	{
		what: "a confirmed address and an attendee", accounts: []matchAccount{{school: matchSchool, personal: matchHome}}, confirmed: map[string]string{matchHome: "m-1"}, attendee: matchSchool,
		want: matchAnswers{"m-1", "m-1", "m-1", "a-1 m-1", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "nobody", accounts: []matchAccount{{school: "x@uw.example"}},
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "none", "nobody", "named"},
	},
	{
		what: "the account is off", one: [3]string{matchSchool}, accounts: []matchAccount{{school: matchSchool, off: true}},
		want: matchAnswers{"-", "m-1", "m-1", "nobody", "none", "m-1", "named"},
	},
	{
		what: "the account is off, only a confirmed address", accounts: []matchAccount{{personal: matchHome, off: true}}, confirmed: map[string]string{matchHome: "m-1"},
		want: matchAnswers{"-", "m-1", "m-1", "nobody", "none", "m-1", "named"},
	},
	{
		what: "the account is off, two members", one: [3]string{matchSchool}, two: [3]string{"", "", matchHome}, accounts: []matchAccount{{school: matchSchool, personal: matchHome, off: true}},
		want: matchAnswers{"-", "nobody", "officer-1", "nobody", "none", "nobody", "named"},
	},
	{
		what: "removed", one: [3]string{matchSchool}, accounts: []matchAccount{{school: matchSchool}}, removed: true,
		want: matchAnswers{"-", "nobody", "a-former-officer", "nobody", "none", "m-1", "former"},
	},
	{
		what: "removed, the account is on again", one: [3]string{matchSchool}, accounts: []matchAccount{{school: matchSchool}}, removed: true, onAgain: true,
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "removed, only a confirmed address", accounts: []matchAccount{{personal: matchHome}}, confirmed: map[string]string{matchHome: "m-1"}, removed: true,
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "removed, and another member has the other email", one: [3]string{matchSchool}, two: [3]string{"", "", matchHome}, accounts: []matchAccount{{school: matchSchool, personal: matchHome}}, removed: true,
		want: matchAnswers{"m-2", "m-2", "m-2", "m-2", "m-2:u-1", "m-2", "named"},
	},
	{
		what: "removed, an attendee has the confirmed address", accounts: []matchAccount{{personal: matchHome}}, confirmed: map[string]string{matchHome: "m-1"}, attendee: matchHome, removed: true,
		want: matchAnswers{"own", "a-1", "a-1", "a-1", "a-1:u-1 m-1:u-1", "a-1 m-1", "named"},
	},
	{
		what: "removed, an attendee has the record's email", one: [3]string{matchSchool}, accounts: []matchAccount{{school: matchSchool}}, attendee: matchSchool, removed: true, onAgain: true,
		want: matchAnswers{"own", "a-1", "a-1", "a-1", "a-1:u-1 m-1:u-1", "a-1 m-1", "named"},
	},
	{
		what: "two removed members", one: [3]string{matchSchool}, two: [3]string{"", "", matchHome}, accounts: []matchAccount{{school: matchSchool, personal: matchHome}}, removed: true, both: true, onAgain: true,
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "none", "nobody", "named"},
	},
	{
		what: "two removed members, one by a confirmed address", one: [3]string{matchSchool}, accounts: []matchAccount{{school: matchSchool, personal: matchHome}}, confirmed: map[string]string{matchHome: "m-2"}, removed: true, both: true, onAgain: true,
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "none", "nobody", "named"},
	},
	{
		what: "two removed members, the account is off", one: [3]string{matchSchool}, two: [3]string{"", "", matchHome}, accounts: []matchAccount{{school: matchSchool, personal: matchHome}}, removed: true, both: true,
		want: matchAnswers{"-", "nobody", "a-former-officer", "nobody", "none", "nobody", "former"},
	},
	{
		what: "removed, the record and the account have the same odd spaces", one: [3]string{"", "", matchOdd}, accounts: []matchAccount{{legacy: matchOdd}}, removed: true, onAgain: true,
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "removed, only the record has odd spaces", one: [3]string{"", "", matchOdd}, accounts: []matchAccount{{personal: matchHome}}, removed: true, onAgain: true,
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "none", "nobody", "named"},
	},
	{
		what: "linked", accounts: []matchAccount{{school: "x@uw.example"}}, link: "m-1",
		want: matchAnswers{"m-1", "m-1", "m-1", "m-1", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "linked, beside an account with the member's email", one: [3]string{matchSchool}, accounts: []matchAccount{{personal: matchHome}, {school: matchSchool}}, link: "m-1",
		want: matchAnswers{"m-1 m-1", "m-1", "m-1", "m-1", "m-1:u-1 m-1:u-2", "m-1", "named"},
	},
	{
		what: "linked, an attendee has the email", accounts: []matchAccount{{personal: matchHome}}, attendee: matchHome, link: "m-1",
		want: matchAnswers{"m-1", "m-1", "m-1", "a-1 m-1", "m-1:u-1", "m-1", "named"},
	},
	{
		what: "linked, another member has the email", two: [3]string{matchSchool}, accounts: []matchAccount{{school: matchSchool}}, link: "m-1",
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "none", "nobody", "named"},
	},
	{
		what: "linked, the account is off", accounts: []matchAccount{{school: "x@uw.example", off: true}}, link: "m-1", // an event names a host whose account is off only by an email, as before
		want: matchAnswers{"-", "m-1", "a-former-officer", "nobody", "none", "m-1", "former"},
	},
	{
		what: "linked, the member is removed", accounts: []matchAccount{{school: "x@uw.example"}}, link: "m-1", removed: true,
		want: matchAnswers{"own", "nobody", "officer-1", "nobody", "none", "nobody", "named"},
	},
}

func matchEnv(t *testing.T, c matchCase) (*testEnv, actor) {
	e, owner := newBareEnv(t)
	d1 := withD1(t, e)
	for i, m := range [][3]string{c.one, c.two} {
		d1.exec(`INSERT INTO People(person_id,uw_email,cs_email,personal_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES(?,nullif(?,''),nullif(?,''),nullif(?,''),?,'Sample','2026-01-04',1)`,
			fmt.Sprint("m-", i+1), m[0], m[1], m[2], []string{"First", "Second"}[i])
	}
	syncMembers(t, e)
	e.clock = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		return q.InsertEvent(context.Background(), store.Event{ID: "ev", Name: "Evening", StartsAt: "2026-10-20T18:00:00-07:00", Status: "completed"})
	}); err != nil {
		t.Fatal(err)
	}
	who := e.as(owner)
	null := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	for i, a := range c.accounts {
		id := fmt.Sprint("u-", i+1)
		if err := e.db.Write(context.Background(), func(q *store.Queries) error {
			return q.InsertUser(context.Background(), store.User{ID: id, DiscordID: fmt.Sprint("90000000000000001", i), Name: fmt.Sprint("Officer ", i+1), SchoolEmail: null(a.school), PersonalEmail: null(a.personal), Email: null(a.legacy), Role: "officer", Active: !a.off})
		}); err != nil {
			t.Fatal(err)
		}
		e.exec(`INSERT INTO event_host_officers(event_id,user_id,position) VALUES('ev',?,?)`, id, i)
	}
	for email, member := range c.confirmed {
		e.exec(`INSERT INTO member_emails(email,person_id,confirmed_at) VALUES(?,?,1)`, email, member)
	}
	if c.link != "" {
		e.linkOfficer("u-1", c.link)
	}
	guest := func(id string, member, attendee any) {
		e.exec(`INSERT INTO event_guests(id,event_id,email,name,approval_status,checked_in_at,member_id,attendee_id,created_at) VALUES('g-'||?1,'ev',?1||'@guest.example',?1,'approved',1792544700000,?2,?3,1)`, id, member, attendee)
	}
	guest("m-1", "m-1", nil)
	guest("m-2", "m-2", nil)
	if c.attendee != "" {
		e.exec(`INSERT INTO attendees(id,email,name,first_seen_at,created_at) VALUES('a-1',?,'Guest One',1,1)`, c.attendee)
		guest("a-1", nil, "a-1")
	}
	if c.removed {
		e.mustOK(e.post("/api/members/m-1/remove", map[string]any{}, who))
		if c.both {
			e.mustOK(e.post("/api/members/m-2/remove", map[string]any{}, who))
		}
		if c.onAgain {
			e.exec(`UPDATE users SET active=1 WHERE id LIKE 'u-%'`)
		}
	}
	return e, who
}

func (e *testEnv) matchAnswers(c matchCase, who actor) matchAnswers {
	t := e.t
	t.Helper()
	or := func(s []string, none string) string {
		slices.Sort(s)
		if len(s) == 0 {
			return none
		}
		return strings.Join(s, " ")
	}
	var a matchAnswers

	r := e.mustOK(e.get("/api/members", who))
	lines := []string{}
	for n := range c.accounts {
		line := "-"
		for i := range r.list("officers") {
			if r.str("officers", i, "id") == fmt.Sprint("u-", n+1) {
				if line = r.str("officers", i, "memberId"); line == "" {
					line = "own"
				}
			}
		}
		lines = append(lines, line)
	}
	a.directory = strings.Join(lines, " ")

	a.hosted = fmt.Sprint(e.scalar(`SELECT coalesce(group_concat(person_id,' '),'nobody') FROM (SELECT person_id FROM person_events WHERE event_id='ev' AND hosted ORDER BY person_id)`))

	r = e.mustOK(e.get("/api/analytics/events", who))
	hosts := []string{}
	for i := range r.list("events", 0, "hosts") {
		id := r.str("events", 0, "hosts", i, "id")
		if id == "" {
			id = strings.ToLower(strings.ReplaceAll(r.str("events", 0, "hosts", i, "name"), " ", "-"))
		}
		hosts = append(hosts, id)
	}
	a.analytics = or(hosts, "nobody")

	r = e.mustOK(e.get("/api/analytics/people?list=event-attended&event=ev&officers=out", who))
	out := []string{"m-1", "m-2"}
	if c.attendee != "" {
		out = append(out, "a-1")
	}
	for i := range r.list("items") {
		id := r.str("items", i, "id")
		out = slices.DeleteFunc(out, func(o string) bool { return o == id })
	}
	for i := range int(r.num("removed")) { // counted, never named
		out = slices.DeleteFunc(out, func(o string) bool { return o == fmt.Sprint("m-", i+1) })
	}
	a.leftOut = or(out, "nobody")

	profiles, history := []string{}, []string{}
	people := []string{"m-1", "m-2"}
	if c.attendee != "" {
		people = append(people, "a-1")
	}
	for _, m := range people {
		r := e.mustOK(e.get("/api/people/"+m, who))
		for i := range r.list("officers") {
			profiles = append(profiles, m+":"+r.str("officers", i, "id"))
		}
		for i := range r.list("events") {
			if r.at("events", i, "hosted") == true {
				history = append(history, m)
			}
		}
	}
	a.profiles, a.history = or(profiles, "none"), or(history, "nobody")

	users, err := e.db.Read().Users(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	former, err := e.db.Read().FormerOfficers(context.Background(), users)
	if err != nil {
		t.Fatal(err)
	}
	if a.event = "named"; former["u-1"] {
		a.event = "former"
	}
	return a
}

func TestEveryPlaceKnowsWhichMemberAnOfficerIs(t *testing.T) {
	t.Parallel()
	for _, c := range matchCases {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			e, who := matchEnv(t, c)
			if got := e.matchAnswers(c, who); got != c.want {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

// Remove and Delete turn off an account only for an address the member's own record has, whatever
// the officer is matched by.
func TestRemoveAndDeleteGoByTheExactEmail(t *testing.T) {
	t.Parallel()
	for _, c := range append(slices.Clone(matchCases), linkedToo()...) {
		for _, action := range []string{"remove", "delete"} {
			if c.removed {
				continue
			}
			t.Run(c.what+c.link+"/"+action, func(t *testing.T) {
				t.Parallel()
				e, who := matchEnv(t, c)
				r := e.mustOK(e.get("/api/members/m-1", who))
				listed := []string{}
				for i := range r.list("accounts") {
					listed = append(listed, r.str("accounts", i, "name")+" "+r.str("accounts", i, "state"))
				}
				e.mustOK(e.act("m-1", action, map[string]any{"confirmName": "First Sample"}, who))
				on := e.scalar(`SELECT coalesce(group_concat(id,' '),'none') FROM (SELECT id FROM users WHERE active AND id LIKE 'u-%' ORDER BY id)`)
				if got := fmt.Sprintf("%s; still on: %v", strings.Join(listed, ", "), on); got != exactEmail[c.what] {
					t.Errorf("%q: %q,", c.what, got)
				}
			})
		}
	}
}

// linkedToo is every case again with the first account linked to m-1. It changes nothing here.
func linkedToo() (out []matchCase) {
	for _, c := range matchCases {
		if c.link == "" {
			c.link = "m-1"
			out = append(out, c)
		}
	}
	return out
}

// exactEmail is what the preview lists for m-1, and which accounts are on afterwards.
var exactEmail = map[string]string{
	"the school email is on the record":                       "Officer 1 on; still on: none",
	"the personal email is on the record":                     "Officer 1 on; still on: none",
	"the old sign-in email is on the record, as the CS email": "Officer 1 on; still on: none",
	"only a confirmed address":                                "; still on: u-1",
	"two emails, two members":                                 "Officer 1 shared; still on: u-1",
	"an email of one member, a confirmed address of another":  "Officer 1 on; still on: none",
	"one email on two records":                                "Officer 1 shared; still on: u-1",
	"one email on two records, confirmed for one":             "Officer 1 shared; still on: u-1",
	"a stronger record has the email":                         "Officer 1 shared; still on: u-1",
	"two accounts, one member":                                "Officer 1 on, Officer 2 on; still on: none",
	"a member and an attendee":                                "Officer 1 on; still on: none",
	"two members and an attendee":                             "Officer 1 shared; still on: u-1",
	"only an attendee":                                        "; still on: u-1",
	"one email on two records and an attendee":                "Officer 1 shared; still on: u-1",
	"a confirmed address and an attendee":                     "; still on: u-1",
	"nobody":                                                  "; still on: u-1",
	"the account is off":                                      "; still on: none",
	"the account is off, only a confirmed address":            "; still on: none",
	"the account is off, two members":                         "; still on: none",
	"linked":                                                  "; still on: u-1",
	"linked, beside an account with the member's email":       "Officer 2 on; still on: u-1",
	"linked, an attendee has the email":                       "; still on: u-1",
	"linked, another member has the email":                    "; still on: u-1",
	"linked, the account is off":                              "; still on: none",
}
